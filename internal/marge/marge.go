// Package marge emulates the Bose Marge server (streaming.bose.com).
// Marge is the internal codename for the Bose cloud server that
// manages presets, account data and multiroom control.
//
// This implementation runs in two modes at the same time:
//
//  1. Spy: every incoming request is recorded in the logs with method, path,
//     headers and body. This lets us learn what the box actually
//     requests once the DNS redirection is in place.
//
//  2. Stub: for the most likely endpoints we return sensible
//     defaults. The responses are constructed so that the box, when in
//     doubt, interprets "all ok, no account, no presets".
package marge

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxsnapshot"
	"github.com/JRpersonal/streborn/internal/netutil"
)

// Server holds the configuration and the HTTP handler for the Marge emulation.
type Server struct {
	logger   *slog.Logger
	mu       sync.RWMutex
	account  *AccountInfo
	presets  []Preset
	sources  []SourceItem
	deviceID string

	// partnerGoneIP/ID name the OTHER half of a restored stereo pair when it did
	// not answer at agent start. The firmware refuses every source activation
	// while a pair is incomplete, so a speaker in this state cannot play at all
	// and the owner otherwise sees only "the speaker is not responding"
	// (measured 2026-09-29, partner absent eighteen days). Recorded, never acted
	// on: dissolving a pair on one missed probe would take a working setup away
	// from somebody whose partner was merely restarting.
	partnerGoneIP string
	partnerGoneID string
	// partnerCheckedAt is when the partner was last probed and
	// partnerRechecking marks a RecheckPartner probe in flight; together they
	// rate-limit the on-demand re-probe (see partnerprobe.go).
	partnerCheckedAt  time.Time
	partnerRechecking bool
	// partnerProbe, partnerAttempts, partnerInterval and partnerRecheckEvery
	// override the probe and its budget in tests. Zero values use the
	// defaults (HTTP GET /info, partnerProbeAttempts, partnerProbeInterval,
	// partnerRecheckEvery).
	partnerProbe        func(ip string, timeout time.Duration) error
	partnerAttempts     int
	partnerInterval     time.Duration
	partnerRecheckEvery time.Duration

	// presetSource, when set, provides the preset list live on every request
	// (wired to the stick preset store). See WithPresetSource.
	presetSource func() []Preset

	// presetKeeper stores what the firmware's own hold-to-store gesture PUTs
	// to a preset slot (see presetstore.go). nil keeps the pre-existing answer.
	// presetRefusalLogged rate-limits the refusal log per slot.
	presetKeeper PresetKeeper
	// lastHeldRefusal is the most recent hold-to-store gesture STR had no
	// preset form for, so the agent can tell the owner instead of leaving the
	// key to snap back without a word.
	lastHeldRefusal     HeldRefusal
	lastHeldOnKey       func() int // nil: refused for another reason
	presetRefusalLogged map[int]time.Time

	// recentSeq numbers the recents records the firmware POSTs, so each answer
	// can carry the id the real cloud assigned (see respondRecentAdded).
	recentSeq int64

	// reflectPath points at the reflect-sources file (internal/boxsnapshot).
	// Account-linked cloud sources listed there (e.g. Deezer) are re-advertised
	// to the box in the source-provider + account responses so the box keeps
	// the source and plays it via its own cached token ("Path A"). Empty or
	// missing file = no reflection (the safe default).
	reflectPath string

	// deezerLoginPath is the file the speaker's own Deezer login is kept in
	// (deezerlogin.go). Empty = feature off; a missing file = nothing kept.
	deezerLoginPath string

	// keptLoginsPath is the file the speaker's own logins of the other
	// account-linked services (Pandora, iHeartRadio, ...) are kept in
	// (keptlogins.go). Empty = feature off. keptLoginsMu serialises its
	// read-modify-write between the start-up capture and a registration.
	keptLoginsPath string
	keptLoginsMu   sync.Mutex

	// deezerAttempt is the last Deezer account step (a recreate of the kept
	// login, or a removal) STR handed to the firmware, with what the
	// firmware did next (deezernewlogin.go). In memory only: the question is
	// what happened since the agent started. deezerRetry reads the
	// firmware's last Deezer relogin retry code from its syslog.
	deezerMu      sync.Mutex
	deezerAttempt *DeezerAttempt
	deezerRetry   func() (code string, at time.Time, ok bool)
	// deezerShare is copying a kept login between the speakers of one home
	// on the owner's press (deezershare.go): this agent's share key, held in
	// RAM for one run, and the last copies sent and received.
	deezerShare deezerShareState

	// requestLog stores the last N requests for debug purposes
	// (accessible via /__spy/log on the same listener).
	requestLog    []SpyEntry
	requestLogMax int

	// registryFetches / lastRegistryFetch count the box's own requests for the
	// BMX service list (see spy.go).
	registryFetches   int
	lastRegistryFetch time.Time
	// statsPosts / lastStatsPost count the firmware's usage statistics, which
	// are answered but never recorded (stats.go).
	statsPosts    int
	lastStatsPost time.Time

	// group holds the stereo-pair (L/R) record the ST10 firmware created "on
	// marge" via POST /streaming/account/<acct>/group/, the cloud half of the
	// box's /addGroup. nil means no pair.
	//
	// groupCanonical marks a record installed by STR (the app/agent pairing
	// flow) rather than by the box's own POST. The real Bose cloud held ONE
	// group document per account that both members polled; with one marge per
	// box, each firmware instead re-creates the record from its own point of
	// view, and the RIGHT box then stores a self-centered document naming
	// ITSELF as master/LEFT (live: Rolf's pair, 2026-07-31). While a canonical
	// record is set, firmware posts that disagree on the master are answered
	// with the canonical document instead of being stored, so the pair view
	// can no longer diverge. Persisted to groupPath so it survives an agent
	// restart (the firmware polls the group and must keep getting the same
	// answer, not a "not grouped" fallback).
	group          *groupRecord
	groupCanonical bool
	groupPath      string
	// deviceIDPath persists the device id the box confirmed about itself, so
	// the first account request of the next boot is already answered with it
	// rather than with the interface-MAC guess. See deviceid_persist.go.
	deviceIDPath string
	// groupRestored marks a record restored from NAND that no live signal has
	// confirmed yet (no firmware post, no canonical install this run). A Bose
	// factory reset wipes the firmware's own pairing but not /mnt/nv/streborn,
	// so a restored record can describe a pair that no longer exists; the
	// agent clears it when the firmware reports no group after startup.
	groupRestored bool

	// registered holds the source accounts the box registered through its
	// addSource callback this run (see respondAddSource).
	registered []registeredSource

	// storedMusic holds the DLNA/UPnP media servers the user enabled, published
	// into every account response so the box picks them up on its own poll
	// instead of being pushed to. Seeded at startup from the agent's persisted
	// store; see SetStoredMusicSources.
	storedMusic []registeredSource

	// forward relays the box's cloud traffic to a developer machine when set
	// (see forward.go). Empty = answer locally. Never persisted.
	forward string

	// groupProbe reads the firmware's own /getGroup so a pair the firmware
	// already holds is adopted instead of answered away (see groupadopt.go).
	groupProbe FirmwareGroupProbe
	adopt      adoptState

	// The firmware's own US music services (usservices.go). nativeMarker is
	// the opt-in file that enables them anywhere; nativeStores maps a source
	// type (PANDORA, IHEART) to the file that persists the source the
	// firmware registered; region reports the speaker's country, and a US
	// speaker gets the services without the opt-in. nativePosts is the
	// recent registration history for the diagnostic bundle (in memory).
	nativeMarker string
	nativeStores map[string]string
	region       func() string
	nativeMu     sync.Mutex
	nativePosts  []NativePost

	// accountFetched, when set, is told about every account document
	// (GET .../account/<id>/full) the firmware reads. See WithAccountFetchHook.
	accountFetched func()
}

// SpyEntry is a single logged HTTP request.
type SpyEntry struct {
	When   time.Time
	Method string
	// Host is the name the box asked for. Several cloud hosts land on the same
	// listener (streaming.bose.com, content.api.bose.io, the TuneIn partner
	// host), and the path alone cannot always say which one was meant.
	Host    string
	Path    string
	Headers http.Header
	Body    string
}

// Option is a functional option pattern for the configuration.
type Option func(*Server)

// SetDeviceID replaces the deviceID used in responses, and reports whether the
// value actually changed.
//
// This has to be mutable, and the reason is worth stating: the id is what the
// firmware looks for in the <devices> block of the account payload, and when it
// does not find ITSELF there it discards the whole payload - including the
// <sources> block that registers the radio source, which is what makes the
// hardware preset keys work. The startup value is a guess derived from a
// network interface MAC, and on a speaker with two interfaces (measured on an
// ST10: SCM 94E3..., SMSC 10CE...) the guess picks the wrong one. The box knows
// its own id and states it twice - in GET /info and in the addDevice POST it
// sends seconds before it asks for the account - so both of those correct us.
func (s *Server) SetDeviceID(id string) bool {
	id = strings.ToUpper(strings.TrimSpace(id))
	if id == "" {
		return false
	}
	s.mu.Lock()
	changed := s.deviceID != id
	s.deviceID = id
	s.mu.Unlock()
	if changed {
		// Only on an actual change: this is a NAND write, and a speaker's
		// standby countdown restarts on every write to it.
		s.persistDeviceID(id)
	}
	return changed
}

// DeviceID returns the id currently used in responses.
func (s *Server) DeviceID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.deviceID
}

// WithDeviceID sets the deviceID used in responses.
func WithDeviceID(id string) Option {
	return func(s *Server) { s.deviceID = id }
}

// WithSpyLogSize sets how many request snapshots are retained.
func WithSpyLogSize(n int) Option {
	return func(s *Server) { s.requestLogMax = n }
}

// WithPresets initializes the preset list.
func WithPresets(p []Preset) Option {
	return func(s *Server) { s.presets = p }
}

// WithPresetSource wires a live preset provider, read fresh on every request.
// This is what the box's post-setMargeAccount re-onboarding consumes: answering
// it with an empty <presets/> made the firmware WIPE its own hardware-key
// preset registrations after every forced re-login (field bundles 2026-07-22:
// "preset reconcile: missing slots on box, syncing missing=5/6" right after
// each "forced re-login sent", users saw "Preset noch nicht festgelegt"). A
// live source keeps the cloud view identical to the stick store without any
// refresh choreography.
func WithPresetSource(fn func() []Preset) Option {
	return func(s *Server) { s.presetSource = fn }
}

// WithAccountFetchHook wires a callback for every account document the
// firmware reads (GET /streaming/account/<id>/full). The firmware drops its
// hardware-key registrations each time it reads the account, so the agent
// uses this to check the keys once more after the last read of a boot. fn is
// called on the request goroutine and must return at once.
func WithAccountFetchHook(fn func()) Option {
	return func(s *Server) { s.accountFetched = fn }
}

// WithSources initializes the source list.
func WithSources(items []SourceItem) Option {
	return func(s *Server) { s.sources = items }
}

// WithReflectSourcesPath wires the reflect-sources file so the box keeps its
// pre-existing account-linked cloud sources (Deezer "Path A").
func WithReflectSourcesPath(path string) Option {
	return func(s *Server) { s.reflectPath = path }
}

// WithGroupPath wires the file the stereo-pair group record is persisted to,
// so the record survives an agent restart. Empty keeps the record in memory
// only (tests, dev).
func WithGroupPath(path string) Option {
	return func(s *Server) { s.groupPath = path }
}

// reflected returns the cloud sources to re-advertise to the box, read fresh
// from the reflect-sources file each call (cheap; lets the app's restore action
// add entries without restarting the agent).
func (s *Server) reflected() []boxsnapshot.ReflectSource {
	if s.reflectPath == "" {
		return nil
	}
	return boxsnapshot.LoadReflect(s.reflectPath)
}

// xmlEscapeText escapes text/attribute content for the hand-built XML responses.
func xmlEscapeText(in string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(in)
}

// New creates a new Marge server.
func New(logger *slog.Logger, opts ...Option) *Server {
	s := &Server{
		logger:        logger,
		requestLogMax: 200,
	}
	for _, opt := range opts {
		opt(s)
	}
	s.loadGroup()
	// After the options, so a previously confirmed id supersedes the MAC guess
	// passed via WithDeviceID, and before the listener binds, so the first
	// request of this boot is already answered with it.
	s.loadDeviceID()
	return s
}

// Handler returns the HTTP handler for the Marge endpoints.
//
// We use a catchall handler that sends every request through the spy,
// and behind that a pattern matching on known URL schemes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Diagnostic endpoints. Prefix __ so it does not collide with potential
	// real Marge paths.
	mux.HandleFunc("/__spy/log", s.handleSpyLog)
	mux.HandleFunc("/healthz", s.handleHealthz)

	// Catchall, catches everything else.
	mux.HandleFunc("/", s.handleCatchall)

	return s.spyMiddleware(mux)
}

// Run starts an optional standalone listener (for tests).
// In production Handler() is mounted into the central listener.
// Uses SO_REUSEADDR so test runs can rebind a freshly-released port
// without a TIME_WAIT cooldown.
func (s *Server) Run(ctx context.Context, addr string) error {
	srv := &http.Server{Addr: addr, Handler: s.Handler()}
	ln, err := netutil.ListenTCP(ctx, addr)
	if err != nil {
		return err
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		return srv.Close()
	case err := <-errCh:
		return err
	}
}

// SetAccount sets the current Marge account at runtime.
func (s *Server) SetAccount(acc *AccountInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account = acc
}

// SetPresets overwrites the preset list at runtime.
func (s *Server) SetPresets(p []Preset) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presets = p
}

// registeredSource is one source account the box registered via its addSource
// callback, kept so the follow-up GET .../sources can list it back.
type registeredSource struct {
	ID, Username, ProviderID, Name, SourceName string
}
