// Package discovery announces the stick agent via mDNS / DNS-SD on
// the local network so the desktop app and other clients find it
// without the user having to enter an IP. It also browses for stock
// Bose SoundTouch speakers that do not yet run STR, so the desktop
// app can offer to flash them.
//
// Service types:
//
//	_streborn._tcp.local         current STR service
//	_soundtouchstick._tcp.local  legacy STR pre-rename, still in use
//	                             on speakers that have not been
//	                             OTA-updated yet
//	_soundtouch._tcp.local       stock Bose speakers, primary name
//	                             observed in the wild (ST10/20/30)
//	_bose-soundtouch._tcp.local  alternate stock spelling seen on
//	                             some firmware variants
//
// Multiple speakers on the same network are supported. The desktop
// app lists every announced stick via DNS-SD browse plus every
// detected stock speaker.
package discovery

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/JRpersonal/streborn/internal/netutil"
	"github.com/grandcat/zeroconf"
)

const (
	// ServiceType is the current DNS-SD service identifier. New agents
	// announce as _streborn._tcp; clients browse the same.
	ServiceType = "_streborn._tcp"

	// LegacyServiceType is the pre-rename service identifier. NAND-
	// installed agents from earlier releases still announce under this
	// name and cannot be reached by clients that only browse the new
	// one. Browse() and Announce() handle both so a mixed-version
	// network still discovers every box.
	LegacyServiceType = "_soundtouchstick._tcp"

	// StockServiceType is the primary mDNS service that stock Bose
	// SoundTouch firmware advertises out of the box (observed on
	// ST10/20/30 with firmware 27.0.6). Browse() scans for it so the
	// desktop app can show "needs STR install" speakers next to
	// already-flashed ones. STR itself does not announce under it.
	StockServiceType = "_soundtouch._tcp"

	Domain = "local."
)

// StockServiceTypeAliases lists additional mDNS service names that
// some Bose SoundTouch firmware variants use instead of (or in
// addition to) StockServiceType. Browse() iterates over all of them
// so we do not depend on a single spelling being correct everywhere.
var StockServiceTypeAliases = []string{
	"_bose-soundtouch._tcp",
}

// Kind enumerates how a discovered speaker reports itself.
//   - KindSTR:   announces an STR agent (current or legacy service)
//   - KindStock: stock Bose firmware, no STR yet
type Kind string

const (
	KindSTR   Kind = "str"
	KindStock Kind = "stock"
)

// Announcer holds the active mDNS servers. We announce on both the
// current and the legacy service type so clients running either
// vintage can discover this stick. FriendlyName can be changed at
// runtime (UpdateFriendlyName).
type Announcer struct {
	logger       *slog.Logger
	mu           sync.Mutex
	server       *zeroconf.Server // current ServiceType
	legacyServer *zeroconf.Server // LegacyServiceType
	cfg          Config
	// addrs are the LAN addresses the current registration was made with,
	// nil while none is registered. WatchAddresses compares against them.
	addrs []string
}

// The announcer's view of the machine, as variables so a test can stand in for
// the real interfaces and for zeroconf without touching the network.
var (
	registerIfaces  = pickRegisterIfaces
	currentLANAddrs = lanAddrStrings
	registerService = func(a *Announcer, service string, txt []string, ifaces []net.Interface) (*zeroconf.Server, error) {
		// Register the service under a name that resolves. See
		// Config.HostName: with an empty HostName this is the plain Register
		// the library has always done, so a speaker that cannot answer for a
		// name of its own keeps exactly today's behaviour.
		if a.cfg.HostName != "" {
			return zeroconf.RegisterProxy(a.cfg.InstanceName, service, Domain, a.cfg.Port,
				a.cfg.HostName, nil, txt, ifaces)
		}
		return zeroconf.Register(a.cfg.InstanceName, service, Domain, a.cfg.Port, txt, ifaces)
	}
)

// Config describes what goes into the mDNS record.
type Config struct {
	// InstanceName is the human-readable name. Default:
	// "STR <deviceID>".
	InstanceName string
	// Port is the TCP port of the webui/REST API (default 8888).
	Port int
	// DeviceID is the Bose box MAC in uppercase without separators. It is the
	// agent's OWN identity, read from its first interface at boot, and it stays
	// put for the life of the announcement: clients store it (the desktop app's
	// group-key templates keep it on NAND) and the peer roster recognises this
	// speaker's own stale announcement by it (#697).
	DeviceID string
	// BoxDeviceID is the SoundTouch deviceID the FIRMWARE reports for this
	// speaker (/info), announced alongside DeviceID because the two are not
	// always the same box-side value, and a client cannot tell in advance which
	// speaker they will disagree on. The speakers key their zone documents on
	// this one, so a client that has to match a speaker against something the
	// firmware said needs it. Empty until the firmware answers (see
	// UpdateBoxDeviceID).
	BoxDeviceID string
	// FriendlyName is the Bose box display name, e.g. "Living Room Bose".
	FriendlyName string
	// Model is the Bose model name, e.g. "SoundTouch 10".
	Model string
	// PiSpeaker marks the STR Raspberry Pi speaker (internal/pispeaker). It
	// has no Spotify engine and is never part of a multiroom group or a stereo
	// pair, so peers announce it and leave it out of their group offers.
	PiSpeaker bool
	// Version is the stick agent version.
	Version string
	// Build is the agent build stamp (YYYY-MM-DD-HHMM). Announced
	// alongside Version so the desktop app's "update available"
	// indicators can detect stamp drift between two binaries that
	// happen to share the same git-describe version string.
	Build string
	// HostName is the bare mDNS label this speaker answers for, e.g.
	// "str-0000b2". Empty means the library falls back to the box's Linux
	// hostname, which on SoundTouch hardware is the Bose chassis codename and
	// is neither unique nor answered by anybody: three SoundTouch 10s on one
	// network all announce themselves as rhino.local. Set this ONLY once
	// something is actually answering address queries for the label, because a
	// name nobody answers is worse than the codename, which at least still
	// sits in some routers' caches.
	HostName string
}

// Announce starts an mDNS server that announces the stick. Stop with
// Close().
func Announce(logger *slog.Logger, cfg Config) (*Announcer, error) {
	if cfg.Port == 0 {
		cfg.Port = 8888
	}
	if cfg.InstanceName == "" {
		if cfg.DeviceID != "" {
			cfg.InstanceName = "STR-" + LastN(cfg.DeviceID, 6)
		} else {
			cfg.InstanceName = "STR"
		}
	}
	a := &Announcer{logger: logger, cfg: cfg}
	if err := a.register(); err != nil {
		return nil, err
	}
	return a, nil
}

// txtRecord builds the TXT key/value list from a.cfg. Separate from register()
// so a test can read what this speaker publishes without a live registration on
// the machine's real interfaces. Caller must hold a.mu except on the first call.
func (a *Announcer) txtRecord() []string {
	txt := []string{
		"version=" + nz(a.cfg.Version, "dev"),
		"build=" + nz(a.cfg.Build, ""),
		"deviceID=" + nz(a.cfg.DeviceID, ""),
		// The firmware's own id, next to (never instead of) deviceID. Clients
		// that match against something a speaker said need it; clients that
		// stored deviceID keep working. See UpdateBoxDeviceID.
		"boxDeviceID=" + nz(a.cfg.BoxDeviceID, ""),
		"model=" + nz(a.cfg.Model, ""),
		"friendlyName=" + nz(a.cfg.FriendlyName, ""),
		"path=/api",
	}
	if a.cfg.PiSpeaker {
		txt = append(txt, "piSpeaker=true")
	}
	return txt
}

// register builds the TXT record from a.cfg and registers both the
// current and legacy service entries. Caller must hold a.mu except on
// the first call.
func (a *Announcer) register() error {
	txt := a.txtRecord()
	ifaces := registerIfaces(a.logger)
	a.addrs = nil
	if len(ifaces) == 0 {
		// Nothing to announce on yet, typically a boot where the agent is up
		// before the Wi-Fi lease, or a speaker sitting in its setup network.
		// Registering anyway used to fall back to every interface, and the
		// library freezes the address records at register time, so the only
		// address published was the USB gadget's (192.0.2.1 on a SoundTouch
		// 30). The desktop app showed that as a third speaker nobody owned,
		// for the whole runtime. WatchAddresses registers once a LAN address
		// appears.
		a.logger.Warn("mDNS phase: announce postponed, no LAN address yet",
			slog.String("instance", a.cfg.InstanceName))
		return nil
	}
	addrs := currentLANAddrs()
	reg := func(service string) (*zeroconf.Server, error) {
		return registerService(a, service, txt, ifaces)
	}

	server, err := reg(ServiceType)
	if err != nil {
		return fmt.Errorf("mDNS register: %w", err)
	}
	a.server = server

	// Legacy announce is best-effort: if it fails we keep the current
	// one running rather than aborting the whole agent startup.
	legacy, lerr := reg(LegacyServiceType)
	if lerr != nil {
		a.logger.Warn("legacy mDNS register failed, continuing with current only",
			slog.String("legacy", LegacyServiceType), slog.Any("err", lerr))
	} else {
		a.legacyServer = legacy
	}

	// Phase marker at WARN so a remote diagnostic bundle pinpoints
	// when each (re-)announce happened. Critical for #60-style
	// "speaker disappeared from STR after standby" investigations:
	// the bundle must show whether mDNS ever announced, and whether
	// it was re-announced around the time the desktop app lost it.
	a.logger.Warn("mDNS phase: announce active",
		slog.String("instance", a.cfg.InstanceName),
		slog.String("friendlyName", a.cfg.FriendlyName),
		slog.String("model", a.cfg.Model),
		slog.String("service", ServiceType),
		slog.String("legacyService", LegacyServiceType),
		slog.Bool("legacyAnnounced", legacy != nil),
		slog.Int("port", a.cfg.Port),
		slog.Int("ifaces", len(ifaces)),
		slog.Int("addrs", len(addrs)),
	)
	a.addrs = addrs
	return nil
}

// WatchAddresses registers again whenever the speaker's LAN addresses differ
// from the ones the current registration was made with: the first lease after
// a boot, leaving the setup network, a DHCP renumbering. Before this only a
// rename or a confirmed Wi-Fi switch in STR re-announced, so a speaker that
// came up without an address kept announcing none (or the wrong one) until it
// rebooted. onChange, when set, runs after each such re-announce with the new
// addresses. Blocks until ctx is done.
//
// A tick that finds no address at all changes nothing: tearing the
// registration down then would leave the speaker announcing nothing, which is
// worse than a stale record.
func (a *Announcer) WatchAddresses(ctx context.Context, every time.Duration, onChange func(addrs []string)) {
	if a == nil {
		return
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if cur, changed := a.checkAddresses(); changed && onChange != nil {
			onChange(cur)
		}
	}
}

// checkAddresses is one WatchAddresses tick: re-announce when the LAN
// addresses moved. Reports the addresses and whether it re-announced.
func (a *Announcer) checkAddresses() ([]string, bool) {
	cur := currentLANAddrs()
	if len(cur) == 0 {
		return nil, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.Equal(cur, a.addrs) {
		return cur, false
	}
	old := strings.Join(a.addrs, ",")
	if err := a.reannounceLocked("lan address changed", old, strings.Join(cur, ",")); err != nil {
		a.logger.Warn("mDNS re-announce after an address change failed, retrying on the next check", slog.Any("err", err))
		return cur, false
	}
	return cur, true
}

// shutdownServersLocked stops both mDNS servers and reports whether any was
// running. Caller must hold a.mu.
func (a *Announcer) shutdownServersLocked() bool {
	stopped := false
	if a.server != nil {
		a.server.Shutdown()
		a.server = nil
		stopped = true
	}
	if a.legacyServer != nil {
		a.legacyServer.Shutdown()
		a.legacyServer = nil
		stopped = true
	}
	return stopped
}

// reannounceLocked logs the trigger, tears both servers down, and registers
// again with the (already mutated) config. Caller must hold a.mu.
func (a *Announcer) reannounceLocked(reason, oldV, newV string) error {
	a.logger.Warn("mDNS phase: re-announce trigger",
		slog.String("reason", reason),
		slog.String("old", oldV),
		slog.String("new", newV))
	a.shutdownServersLocked()
	return a.register()
}

// Reannounce tears the registration down and registers again with freshly
// picked interfaces and addresses. UpdateFriendlyName/UpdateModel re-announce
// only when their VALUE changes; this is the address-triggered entry point
// for a live network move (#697): registration freezes the A records at
// register time, so a speaker that changed subnet keeps announcing its old
// address, and the roster then adopts that stale self-announcement as a peer,
// until someone calls this.
func (a *Announcer) Reannounce(reason string) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reannounceLocked(reason, "", "")
}

// UpdateFriendlyName updates the display name in the TXT record and
// re-announces both service types. No-op if the name has not changed.
func (a *Announcer) UpdateFriendlyName(name string) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if name == a.cfg.FriendlyName {
		return nil
	}
	old := a.cfg.FriendlyName
	a.cfg.FriendlyName = name
	return a.reannounceLocked("friendlyName change", old, name)
}

// UpdateModel updates the model field in the TXT record and re-announces
// both service types. No-op if the model has not changed. Used to recover
// from the boot-time race where the Bose firmware's :8090 endpoint is
// not yet listening when the agent first tries to read /info — the
// agent then announces with a generic fallback ("SoundTouch") and this
// method is called once the real model can be read so the desktop app's
// box picker shows the proper model name.
func (a *Announcer) UpdateModel(model string) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if model == a.cfg.Model {
		return nil
	}
	old := a.cfg.Model
	a.cfg.Model = model
	return a.reannounceLocked("model change", old, model)
}

// DeviceID returns the deviceID currently held in the TXT record. It is the
// identity every client keys this speaker on, and it never changes for the life
// of the announcement (see UpdateBoxDeviceID for why the firmware id is a
// second key instead of a correction of this one).
func (a *Announcer) DeviceID() string {
	if a == nil {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.DeviceID
}

// BoxDeviceID returns the firmware SoundTouch id currently held in the TXT
// record, so a caller that has just read /info can tell whether announcing it
// would change anything.
func (a *Announcer) BoxDeviceID() string {
	if a == nil {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.BoxDeviceID
}

// UpdateBoxDeviceID publishes the firmware's SoundTouch deviceID as the SECOND
// identity in the TXT record and re-announces both service types. No-op if it
// has not changed.
//
// Why a second key and not a correction of deviceID: the announced deviceID is
// a boot-time guess (the first interface's MAC), and it is not always the
// SoundTouch id the firmware keys its own zone documents on. Matching an
// app-side box record against a speaker's own answer therefore missed: a
// multiroom group whose master the speakers named by the firmware id matched no
// box in the app at all, so the group frame showed a raw hex id instead of the
// speaker's name and its dissolve had nothing to aim at. The bundle that showed
// it was three single-chip SoundTouch 10s, so this is not a property of one
// chassis: whatever the reason the two records drift apart, announcing both
// ends the guessing (field bundle 2026-09-07).
//
// Overwriting deviceID would fix that match and break every other one. The
// announced id is what the app has already stored for this speaker (group-key
// templates keep it on NAND verbatim) and what the agent's own peer roster
// compares a stale self-announcement against after a live subnet move (#697).
// An id that changes under those is a silent data migration nobody asked for.
// So both identities are announced and clients match against either.
//
// The instance name is deliberately NOT rebuilt either: it is the service
// identity clients track across re-announces, and renaming the service to add a
// TXT field would look like the speaker vanished and a new one appeared.
func (a *Announcer) UpdateBoxDeviceID(boxDeviceID string) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if boxDeviceID == a.cfg.BoxDeviceID {
		return nil
	}
	old := a.cfg.BoxDeviceID
	a.cfg.BoxDeviceID = boxDeviceID
	return a.reannounceLocked("boxDeviceID change", old, boxDeviceID)
}

// applyBoxInfoLocked writes the firmware-derived TXT fields that are non-empty
// AND different from what is announced, and reports what it changed as two
// parallel before/after lists for the re-announce log line. An empty argument
// means "the firmware did not answer for this field", never "clear it". Caller
// must hold a.mu.
//
// Split out of UpdateBoxInfo so a test can check the gathering without starting
// a real registration on the machine's interfaces.
func (a *Announcer) applyBoxInfoLocked(model, boxDeviceID, friendlyName string) (was, now []string) {
	set := func(key string, cur *string, next string) {
		if next == "" || next == *cur {
			return
		}
		was = append(was, key+"="+*cur)
		now = append(now, key+"="+next)
		*cur = next
	}
	set("model", &a.cfg.Model, model)
	set("boxDeviceID", &a.cfg.BoxDeviceID, boxDeviceID)
	set("friendlyName", &a.cfg.FriendlyName, friendlyName)
	return was, now
}

// UpdateBoxInfo applies every field the box /info poll can change in ONE
// re-announce. An empty argument leaves that field alone; a value that is
// already announced changes nothing. No-op (and no re-announce) when nothing
// differs.
//
// This exists because a re-announce is not free: it shuts both mDNS servers
// down and registers again, and for that moment the service is simply not
// there. The first successful poll after a boot typically has all three fields
// to report at once (the model was still the generic fallback, the firmware id
// was unknown, the name had never been read), so calling UpdateModel,
// UpdateBoxDeviceID and UpdateFriendlyName in a row withdrew the speaker three
// times in a row while a desktop app may be browsing. Now it withdraws at most
// once per poll round.
//
// The single-field setters stay for their own callers; this one is for the
// poll that learns several things from one answer.
func (a *Announcer) UpdateBoxInfo(model, boxDeviceID, friendlyName string) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	was, now := a.applyBoxInfoLocked(model, boxDeviceID, friendlyName)
	if len(now) == 0 {
		return nil
	}
	return a.reannounceLocked("box info change", strings.Join(was, " "), strings.Join(now, " "))
}

// Snapshot returns the friendlyName and model currently held in the TXT
// record. The agent serves these through its version endpoint so the desktop
// app can read the box display name straight from the running agent. That
// path is independent of the cross-LAN /info probe, which is often slow for a
// few seconds right after an OTA agent restart — exactly the window in which
// a flashed speaker otherwise shows as "str-<ip>" with no name (#108).
func (a *Announcer) Snapshot() (friendlyName, model string) {
	if a == nil {
		return "", ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.FriendlyName, a.cfg.Model
}

// Close stops the mDNS announce on both service types.
func (a *Announcer) Close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.shutdownServersLocked() {
		a.logger.Warn("mDNS phase: announce stopped")
	}
}

// Run blocks until ctx is cancelled and then closes the Announcer.
// Convenience for use in goroutines.
func (a *Announcer) Run(ctx context.Context) {
	<-ctx.Done()
	a.Close()
}

// Instance is the result of a Browse() call. Kind distinguishes
// STR-equipped speakers from stock Bose speakers; for stock entries
// Version and Build are empty.
type Instance struct {
	Name     string
	Host     string
	IPv4     []string
	Port     int
	DeviceID string
	// BoxDeviceID is the SoundTouch id the firmware reports for the speaker,
	// announced by STR agents next to DeviceID (see Config.BoxDeviceID). Empty
	// for stock speakers and for agents older than this key.
	BoxDeviceID  string
	Model        string
	FriendlyName string
	Version      string
	Build        string
	// PiSpeaker is true for the STR Raspberry Pi speaker (TXT key
	// piSpeaker=true). It is never offered for grouping or pairing.
	PiSpeaker bool
	Kind      Kind
}

// Browse searches the LAN for sticks announcing either the current
// or the legacy STR service type and for stock Bose SoundTouch
// speakers, then returns a single merged channel. Duplicate
// speakers (announced under both STR names by a single new agent,
// or surfacing on both STR and Bose service types) are deduplicated
// by instance name. STR announcements win over stock for the same
// speaker so a flashed speaker never shows up as "needs install".
//
// This is the full browse for clients that must see stock speakers too (the
// desktop app offering to install STR). A speaker looking for its STR peers
// uses BrowseSTR instead.
func Browse(ctx context.Context, logger *slog.Logger) (<-chan Instance, error) {
	return browse(ctx, logger, true)
}

// BrowseSTR searches the LAN only for STR agents: it queries the current and
// the legacy STR service types and never the stock Bose ones, so every result
// is KindSTR. Same channel, merge and dedupe semantics as Browse.
//
// The agent's background peer search runs on every STR speaker once a minute.
// Querying the stock Bose service types there made the Bose firmware on every
// SoundTouch on the network answer each round, STR or not, which a user with
// five speakers on one Wi-Fi measured as needless wake-ups. A peer search has
// no use for stock speakers (it dropped them anyway), so it does not ask for
// them.
func BrowseSTR(ctx context.Context, logger *slog.Logger) (<-chan Instance, error) {
	return browse(ctx, logger, false)
}

// strServiceTypes are the service types BrowseSTR queries, current first.
func strServiceTypes() []string {
	return []string{ServiceType, LegacyServiceType}
}

// stockServiceTypes are the stock Bose service types Browse queries on top of
// strServiceTypes, primary spelling first.
func stockServiceTypes() []string {
	return append([]string{StockServiceType}, StockServiceTypeAliases...)
}

// browseService starts one DNS-SD browse for svc on its own short-lived
// resolver. zeroconf closes entries when ctx ends. A variable so a test can
// record which service types a browse asks for without touching the network.
var browseService = func(ctx context.Context, logger *slog.Logger, svc string, entries chan<- *zeroconf.ServiceEntry) error {
	r, err := zeroconf.NewResolver(browseResolverOpts(logger)...)
	if err != nil {
		return fmt.Errorf("resolver: %w", err)
	}
	return r.Browse(ctx, svc, Domain, entries)
}

// browseResolverOpts are the resolver options every browse uses.
func browseResolverOpts(logger *slog.Logger) []zeroconf.ClientOption {
	// Pick the same interface set we announce on. zeroconf's default
	// (NewResolver(nil)) lets the underlying multicast library choose
	// one interface and on multi-NIC Windows hosts that pick is
	// frequently the wrong one — observed live 2026-05-23 on a laptop
	// with Intel Wi-Fi on the home LAN plus a Realtek USB Wi-Fi dongle
	// on the Bose setup AP: Browse returned 0 instances even though
	// the ST10 on the home LAN was announcing 3 mDNS services on :5353
	// and ARP for it was cached on the right adapter. Filtering on
	// "up, non-loopback, non-usb-gadget, has a non-TEST-NET-3 IPv4"
	// (pickAnnounceIfaces) picks both real interfaces and zeroconf
	// sends the query on each — Bonjour responses come back over
	// whichever interface the speaker is on.
	// IPv4-only: zeroconf's default IPv4AndIPv6 listenOn forces an
	// IPv6 multicast join too. On Windows hosts where IPv6 multicast
	// is funky (Bonjour Service holding the port, no usable v6
	// interface for ff02::fb, etc.) the v6 join can succeed-but-eat-
	// responses or surface as "no suitable IPv6 interface" — observed
	// in a 2026-05-23 agent log (#80). The Bose speakers only announce on IPv4
	// and the desktop app's home LAN is IPv4 in every realistic
	// deployment, so pinning the resolver to v4 removes a class of
	// silent-failure paths without losing any reachable speaker.
	opts := []zeroconf.ClientOption{
		zeroconf.SelectIPTraffic(zeroconf.IPv4),
	}
	ifaces := pickAnnounceIfaces(logger)
	if len(ifaces) > 0 {
		opts = append(opts, zeroconf.SelectIfaces(ifaces))
	}
	return opts
}

// browse is Browse and BrowseSTR. includeStock adds the stock Bose service
// types; without it only the STR ones are queried.
func browse(ctx context.Context, logger *slog.Logger, includeStock bool) (<-chan Instance, error) {
	out := make(chan Instance, 16)

	// One resolver per service type (browseService). zeroconf.NewResolver
	// returns a short-lived resolver tied to a single Browse call.
	strTypes := strServiceTypes()
	curEntries := make(chan *zeroconf.ServiceEntry, 8)
	legacyEntries := make(chan *zeroconf.ServiceEntry, 8)

	if err := browseService(ctx, logger, strTypes[0], curEntries); err != nil {
		return nil, fmt.Errorf("browse current: %w", err)
	}
	if err := browseService(ctx, logger, strTypes[1], legacyEntries); err != nil {
		return nil, fmt.Errorf("browse legacy: %w", err)
	}

	// Stock browse is best-effort across every spelling we know about.
	// Each alias needs its own resolver and its own per-alias entries
	// channel because zeroconf.Browse closes the channel when ctx ends
	// and we cannot have multiple Browse() writing into one channel
	// without risking a double-close panic. We fan them all into
	// stockEntries via forwarder goroutines and close stockEntries
	// when every alias is done. An STR-only browse leaves stockEntries
	// nil, which the merge loop below treats as already drained.
	var stockEntries chan *zeroconf.ServiceEntry
	if includeStock {
		stockEntries = make(chan *zeroconf.ServiceEntry, 16)
		var stockWG sync.WaitGroup
		for _, svc := range stockServiceTypes() {
			per := make(chan *zeroconf.ServiceEntry, 8)
			if err := browseService(ctx, logger, svc, per); err != nil {
				if logger != nil {
					logger.Warn("stock mDNS browse failed, continuing",
						slog.String("service", svc), slog.Any("err", err))
				}
				continue
			}
			stockWG.Add(1)
			go func() {
				defer stockWG.Done()
				for e := range per {
					stockEntries <- e
				}
			}()
		}
		go func() {
			stockWG.Wait()
			close(stockEntries)
		}()
	}

	go func() {
		defer close(out)
		// seen[instanceName] holds the Kind that won. STR wins over
		// stock so an already-flashed speaker is not re-announced
		// as a stock entry from a stale Bose-service record.
		seen := map[string]Kind{}
		emit := func(e *zeroconf.ServiceEntry, kind Kind, legacy bool) {
			key := e.Instance + "|" + e.HostName
			prev, exists := seen[key]
			if exists && prev == KindSTR {
				return // STR wins
			}
			seen[key] = kind
			inst := Instance{
				// The instance name comes out of the same wire-decoder as the
				// TXT values, in DNS presentation form, so "Küche" arrives as
				// "K\195\188che". Left raw it reached the speaker list as
				// escapes and, being the longer string, beat the correct name
				// from /info in pickBoxName (field report 2026-10-20).
				Name: decodeMDNSText(e.Instance),
				Host: e.HostName,
				Port: e.Port,
				Kind: kind,
			}
			for _, ip := range e.AddrIPv4 {
				inst.IPv4 = append(inst.IPv4, ip.String())
			}
			// TXT key handling is case-insensitive. STR uses
			// camelCase, stock Bose firmware tends to use UPPERCASE
			// (MAC, MODEL, NAME, SOFTWAREVERSION) on most variants
			// but we have also seen lowercase on a few. Treat them
			// uniformly so a casing change in a future firmware does
			// not silently break discovery.
			for _, kv := range e.Text {
				k, v, _ := strings.Cut(kv, "=")
				// The mDNS library decodes TXT values into DNS presentation form:
				// any non-printable-ASCII byte arrives as a literal \DDD (decimal)
				// escape, so a raw-UTF-8 name like "Küche" (bytes C3 BC) shows up as
				// "K\195\188che" and, being longer, even wins pickBoxName over the
				// correct name from the live /info probe. Decode it back to bytes
				// here, the single boundary where every TXT value enters STR.
				v = decodeMDNSText(v)
				switch strings.ToLower(k) {
				case "deviceid", "mac":
					if inst.DeviceID == "" {
						inst.DeviceID = strings.ToUpper(strings.ReplaceAll(v, ":", ""))
					}
				case "boxdeviceid":
					if inst.BoxDeviceID == "" {
						inst.BoxDeviceID = strings.ToUpper(strings.ReplaceAll(v, ":", ""))
					}
				case "model":
					if inst.Model == "" {
						inst.Model = stockModelLabel(v)
					}
				case "friendlyname", "name":
					if inst.FriendlyName == "" {
						inst.FriendlyName = v
					}
				case "version", "softwareversion":
					if inst.Version == "" {
						inst.Version = v
					}
				case "build":
					if inst.Build == "" {
						inst.Build = v
					}
				case "pispeaker":
					if strings.EqualFold(v, "true") {
						inst.PiSpeaker = true
					}
				}
			}
			if logger != nil {
				logger.Debug("mDNS discovered",
					slog.String("instance", inst.Name),
					slog.String("kind", string(kind)),
					slog.Bool("legacyServiceType", legacy),
					slog.Any("ipv4", inst.IPv4))
			}
			out <- inst
		}
		for curEntries != nil || legacyEntries != nil || stockEntries != nil {
			select {
			case e, ok := <-curEntries:
				if !ok {
					curEntries = nil
					continue
				}
				emit(e, KindSTR, false)
			case e, ok := <-legacyEntries:
				if !ok {
					legacyEntries = nil
					continue
				}
				emit(e, KindSTR, true)
			case e, ok := <-stockEntries:
				if !ok {
					stockEntries = nil
					continue
				}
				emit(e, KindStock, false)
			}
		}
	}()

	return out, nil
}

// stockModelLabel turns Bose's short product code from the stock
// mDNS TXT record into a human-readable label that matches what STR
// already shows for flashed speakers ("SoundTouch 10", etc.).
// Falls back to the raw code if no mapping is known.
func stockModelLabel(code string) string {
	switch strings.ToLower(code) {
	case "soundtouch_10", "st10":
		return "SoundTouch 10"
	case "soundtouch_20", "st20":
		return "SoundTouch 20"
	case "soundtouch_30", "st30":
		return "SoundTouch 30"
	case "soundtouch_portable", "stp":
		return "SoundTouch Portable"
	default:
		return code
	}
}

// pickAnnounceIfaces filters net.Interfaces down to the interfaces we
// want to announce on. Excludes loopback, down, usb0 (Bose USB gadget
// with TEST-NET-3 IP).
func pickAnnounceIfaces(logger *slog.Logger) []net.Interface {
	all, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []net.Interface
	for _, iface := range all {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		if netutil.IsGadgetIface(iface.Name) {
			logger.Debug("mDNS skip USB gadget interface", slog.String("iface", iface.Name))
			continue
		}
		// Extra safety: check whether only TEST-NET-3 IPs are assigned
		addrs, _ := iface.Addrs()
		hasUsable := false
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if !netutil.UsableLANIPv4(ipnet.IP) {
				continue
			}
			hasUsable = true
		}
		if !hasUsable {
			// Debug, not Info: macOS hosts have a long list of virtual
			// interfaces (awdl0, llw0, p2p0, utunN) with no usable IPv4,
			// and this fires for each of them on every discovery cycle.
			// At Info it floods str.log (the dominant source of log
			// growth reported by users).
			logger.Debug("mDNS skip interface without usable IP", slog.String("iface", iface.Name))
			continue
		}
		out = append(out, iface)
	}
	if len(out) == 0 {
		// Fallback: zeroconf default with all interfaces
		return nil
	}
	return out
}

// pickRegisterIfaces is pickAnnounceIfaces for the speaker's own registration,
// without the "every interface" fallback: an empty answer means there is no
// address worth announcing yet. A link-local address still counts, so two
// devices on a network without DHCP keep finding each other, but the USB
// gadget never does.
func pickRegisterIfaces(logger *slog.Logger) []net.Interface {
	if ifaces := pickAnnounceIfaces(logger); len(ifaces) > 0 {
		return ifaces
	}
	all, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []net.Interface
	for _, iface := range all {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 || netutil.IsGadgetIface(iface.Name) {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil && ipnet.IP.IsLinkLocalUnicast() {
				out = append(out, iface)
				break
			}
		}
	}
	return out
}

// lanAddrStrings lists the speaker's usable LAN addresses, sorted, for
// comparing one moment with the next.
func lanAddrStrings() []string {
	var out []string
	for _, c := range netutil.LANIfaceAddrs(false) {
		out = append(out, c.IP.String())
	}
	slices.Sort(out)
	return out
}

// LastN returns the last n bytes of s, or s itself when it is shorter. Used
// for the "STR-xxxxxx" / "stock-xxxxxx" instance names built from the tail
// of a device id, and by the desktop app to trim log excerpts.
func LastN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func nz(s, dflt string) string {
	if s == "" {
		return dflt
	}
	return s
}

// decodeMDNSText turns an mDNS name or TXT value as the wire-decoder hands it
// over back into the text the speaker meant: the presentation escapes are
// undone, and a name that was UTF-8 encoded twice somewhere on its way (the
// bytes of "ü" read as Latin-1 and encoded again, "Ã¼") is folded back once.
func decodeMDNSText(s string) string {
	return undoDoubleUTF8(unescapeTXT(s))
}

// undoDoubleUTF8 reverses one round of UTF-8 encoding applied to text that was
// already UTF-8. It only acts when every rune fits in a byte, at least one is
// outside ASCII, and the bytes those runes make are valid UTF-8 themselves, so
// a plain "Café" (é alone is not a valid UTF-8 sequence) is left as it is.
func undoDoubleUTF8(s string) string {
	if !utf8.ValidString(s) {
		return s
	}
	b := make([]byte, 0, len(s))
	high := false
	for _, r := range s {
		if r > 0xFF {
			return s
		}
		if r >= 0x80 {
			high = true
		}
		b = append(b, byte(r))
	}
	if !high || !utf8.Valid(b) {
		return s
	}
	return string(b)
}

// unescapeTXT reverses the DNS presentation escaping the mDNS wire-decoder
// applies to TXT values: a byte outside printable ASCII is returned as a literal
// \DDD (decimal) sequence, and '\' and '"' as \\ and \". Raw UTF-8 multi-byte
// names (e.g. "Küche") therefore arrive as "K\195\188che"; decoding the escapes
// back to bytes restores the original UTF-8. Idempotent: a value with no
// backslash is returned unchanged, so already-correct ASCII names are untouched.
// A lone high byte (e.g. Latin-1 "\252") is preserved so the existing
// ensureUTF8/toValidUTF8 widening downstream still handles it.
func unescapeTXT(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		// \DDD decimal byte escape.
		if i+3 < len(s) &&
			s[i+1] >= '0' && s[i+1] <= '9' &&
			s[i+2] >= '0' && s[i+2] <= '9' &&
			s[i+3] >= '0' && s[i+3] <= '9' {
			n := int(s[i+1]-'0')*100 + int(s[i+2]-'0')*10 + int(s[i+3]-'0')
			if n <= 255 {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		// \\ or \" or any other escaped literal: emit the next byte.
		b.WriteByte(s[i+1])
		i++
	}
	return b.String()
}

// AnnounceIfaceNames returns the interfaces STR announces on, by name.
//
// It exists so the Spotify engine can be pinned to the SAME set. Measured on a
// SoundTouch 30 on 2026-08-17: STR's own service answered four browses out of
// four while the engine's Spotify entry answered none, on the same box, through
// the same library, in the same second. The only difference was the interface
// list: this selection, against a single name picked as "the first one with a
// routable address". Interface names on these speakers are not to be reasoned
// about, a wireless speaker can carry its radio as eth0, so the honest answer
// is to advertise everywhere rather than to guess which one counts.
func AnnounceIfaceNames(logger *slog.Logger) []string {
	ifaces := pickAnnounceIfaces(logger)
	out := make([]string, 0, len(ifaces))
	for _, i := range ifaces {
		out = append(out, i.Name)
	}
	return out
}
