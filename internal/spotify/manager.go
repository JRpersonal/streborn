// Package spotify runs go-librespot as a persistent Spotify Connect
// receiver on the speaker and exposes its audio so the box can play it
// over UPnP, the audio plane of the Spotify-preset feature (#78, P1).
//
// Why go-librespot (devgianlu) and not librespot-org:
//   - Hardware preset buttons 1..6 must recall a saved Spotify playlist
//     autonomously, with no phone app present. That needs the box to be
//     able to say "play URI X" by itself. librespot-org has no local
//     control API, so its only autonomous path is the Spotify Web API
//     with a refreshable OAuth token stored on the box (a security
//     surface we do not want). go-librespot ships a local HTTP API:
//     POST /player/play {uri} plays a URI using its own cached
//     credential, no token plane. See Play below.
//   - GPL-3.0 is fine here: go-librespot runs as a separate sidecar
//     process (exec + localhost HTTP). STR merely aggregates it; the
//     agent stays Apache-2.0. The binary is built, attested, audited and
//     credited separately.
//
// Audio shape:
//   - go-librespot runs with the STR Ogg-passthrough patch
//     (.github/patches/go-librespot-passthrough.patch) and
//     audio_output_pipe_passthrough. We point audio_output_pipe at
//     /dev/stdout so it writes the raw Ogg/Vorbis to its stdout (it logs
//     to stderr); the manager drains that and ServeOgg streams it to the
//     box, which decodes the Ogg natively over UPnP. This roughly halves
//     CPU on the weak A8 vs streaming decoded PCM (validated live).
//
// Credentials: zeroconf with persist_credentials. The user taps the
// device once in the Spotify app (the natural "connect to a speaker"
// flow); go-librespot persists the reusable credential under configDir
// and auto-logs-in on every later start, so API-driven recall works
// with no controller attached.
//
// Single consumer by design: one box plays one Spotify stream at a time.
// When no HTTP client is attached the audio is discarded so go-librespot
// never blocks on a full pipe.
package spotify

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// Manager supervises one go-librespot process and brokers its PCM output
// (as a live WAV stream) to at most one HTTP consumer (the speaker),
// plus drives playback through go-librespot's local HTTP API.
type Manager struct {
	// bg counts the background plan and name reads PremiumRequired starts
	// and the background records of a refused or playing account, so
	// a test can wait for them before its temp dir goes (they persist into
	// configDir). Production never waits on it.
	bg sync.WaitGroup

	binPath   string
	configDir string
	fallback  string // device name used until the box's friendly name is known
	apiAddr   string // host:port of go-librespot's HTTP API
	logger    *slog.Logger
	// bitr is the bitrate config.yml carries (96/160/320): the explicit choice
	// when there is one, otherwise the plan-dependent default; see quality.go.
	bitr int
	// bitrChoice is the explicit per-speaker choice, bitrateAuto (0) while the
	// default applies. Persisted in sp-bitrate.txt + sp-bitrate.choice.
	bitrChoice int
	// bitrReason says which rule produced bitr (bitrateReason* constants).
	bitrReason string
	// bitrStarted is the bitrate of the engine process last started (before
	// the first start: the one the warm header cache was loaded for), so a
	// start at a different bitrate drops the late-joiner header set.
	bitrStarted int
	// bitrLastUser is the account the engine was last seen logged in as. Unlike
	// productUser it survives an engine start, so the next start can still
	// look up that account's remembered plan when state.json names nobody.
	bitrLastUser string
	// bitrPlanTried is the account|kbps of the last plan-driven bitrate change
	// owed to a restart, so one is never owed twice per agent process.
	bitrPlanTried string
	// bitrPending: a bitrate change arrived while the box was streaming; the
	// config is written, only the engine restart is owed. The box's next
	// detach from the Ogg stream performs it (applyPendingBitrateAfterDetach).
	bitrPending bool
	// stoppedForUpdate marks an engine exit that StopEngine caused on purpose
	// (the OTA write drops the engine to fit a tight agent update), so the
	// supervise loop does not log it as a crash or restart a binary that is
	// about to be unlinked.
	stoppedForUpdate bool
	client           *http.Client   // short ops: pause/resume/volume/info
	webClient        *http.Client   // Spotify's own servers (webAPIDo); client is for the engine next door
	playClient       *http.Client   // /player/play: a cold playlist load can take >5s
	box              *boxapi.Client // box REST: friendly name (device_name) + volume bridge

	// keyAccounts names the accounts the speaker's Spotify keys are saved
	// under, for the keys whose account has no login here
	// (keyloginmissing.go). Wired by the agent from the preset store.
	keyAccounts keyAccountsHook
	credStore   string // per-account credential copies for multi-account swap
	// credMu serialises everything that writes a Spotify login to disk (the
	// active login in state.json, the per-account copies, the refusal backup)
	// with ForgetLogins, and holds the next engine start back while a forget
	// runs, so no login written from an earlier read survives the forget
	// (forgetlogins.go). Lock order: credMu, then storeWriteMu, then mu.
	credMu sync.Mutex
	// loginGen counts ForgetLogins calls. A write of a login read from disk
	// earlier (an account switch, its restore, staging a stored copy) carries
	// the generation of that read and is dropped when a forget came between.
	// Guarded by mu.
	loginGen uint64
	// accountNames maps a Spotify account id to what that account is CALLED,
	// so the apps never have to print the id. Filled from the /v1/me answer the
	// Premium check already fetches, kept on the NAND beside the credential
	// copies, and read back at boot. nil until first use; see accountnames.go.
	accountNames map[string]string
	// accountPlans maps a Spotify account id to the last plan Spotify
	// confirmed for it, so an engine restart does not forget a plan the
	// speaker already knew; see accountplans.go. nil until first use.
	accountPlans map[string]rememberedPlan
	// storeWriteMu serialises the names.json / plans.json / refused.json
	// writers, which share a fixed temp-file name per file and run from
	// concurrent background goroutines. Held across snapshot and write, so the last file renamed into
	// place is always the newest snapshot. Never taken while holding mu.
	storeWriteMu sync.Mutex
	// credReject tracks Spotify refusing the saved login (BadCredentials) and
	// what the supervisor did about it; see credreject.go. Guarded by mu.
	credReject credRejectState
	// keyRefusedSwitch is the last key account switch Spotify refused while
	// the previous login went back in its place; see switchrefused.go.
	// Guarded by mu.
	keyRefusedSwitch refusedKeySwitch
	// pendingSwitch is the key account switch whose login nobody has seen work
	// yet, with the login it replaced (switchrefused.go); nil when there is
	// none. runLoginUser is the account of the saved login the current engine
	// run was started with. Both guarded by mu.
	pendingSwitch *pendingLoginSwitch
	runLoginUser  string
	// stateRepair is the last time a damaged state.json was set aside before an
	// engine start; see staterepair.go. Guarded by mu.
	stateRepair stateRepair
	// MemAvailKB reads the box's MemAvailable in KB, negative when unknown.
	// Wired by the agent from /proc/meminfo before Run; nil in tests. The
	// chain cutter (oggchain.go) reads it a couple of times a minute while a
	// long track streams, to seam the track before the memory guard fires.
	MemAvailKB func() int64
	// EngineRSSKB reads the resident set (KB) of the go-librespot process with
	// that pid, negative when unknown. Wired by the agent; nil in tests. It
	// rides on every seam line: an engine RSS climbing with the audio means
	// the engine holds the memory, flat means the firmware does.
	EngineRSSKB func(pid int) int64

	mu sync.Mutex
	// vs is the box <-> Spotify volume bridge (volumesync.go): echo marks for
	// both directions, the last level known on each side, the push worker.
	vs volSync
	// Connect intent (see SetConnectIntentHooks): hooks into the box-side
	// stop/play latches, plus the stamp that filters the engine's echoes of
	// STR's OWN /player commands out of the intent signal.
	connectPauseFn   func(event string)
	connectPlayFn    func()
	lastOwnPlayerCmd time.Time
	// lastOwnStartCmd is when STR last sent the engine a command that makes it
	// play (play, resume, next, prev), stamped or quiet alike, so appPlayIntent
	// does not take the echo for somebody pressing play in the Spotify app.
	lastOwnStartCmd time.Time
	// lastConnectPauseAt is when a REAL pause/stop/transfer from the Spotify
	// app was last seen (echoes of STR's own commands excluded). ServeOgg's
	// attach-resume gate reads it: the box starved by that pause drains its
	// buffer and re-fetches the stream, and resuming the engine for that fetch
	// restarted the very playback the user just paused (Klaus, 2026-08).
	// Cleared as soon as the engine reports playback started.
	lastConnectPauseAt time.Time
	name               string    // device name currently written to config.yml
	configVol          int       // initial_volume currently written to config.yml
	sink               io.Writer // current HTTP consumer, nil when none
	lastAttachAt       time.Time // when the box last attached to the Ogg stream (re-attach storm detection)
	lastDetachAt       time.Time // when the box last detached; the warm-recall gate's "streaming until a moment ago"
	// expectReattachUntil marks the next re-attach as deliberately caused by
	// STR's own re-push (one-shot, see ExpectReattach), keeping it out of the
	// storm accounting.
	expectReattachUntil time.Time
	cmd                 *exec.Cmd
	// runCancel restarts the current go-librespot process when called: it
	// cancels the per-process context so the supervise loop relaunches it.
	// Used to re-apply a changed device_name (go-librespot reads its name only
	// at start). nil while no process runs.
	runCancel context.CancelFunc
	// startNow cuts the supervise loop's pause between two runs short. runCancel
	// only reaches a running engine (it stays set, stale, between runs), so a
	// caller that needs the engine NOW while the loop sits in a crash backoff of
	// up to a minute had no way to say so (see RestartEngineNow). Buffered 1; a
	// nil channel (a Manager built without New) just never fires.
	startNow chan struct{}
	// captureNow wakes captureLoop when the engine has just accepted a login
	// from the Spotify app, so the speaker names the new account at once
	// instead of at the loop's next look. Buffered 1; nil never fires.
	captureNow chan struct{}
	// actualKbps is the bitrate measured from the live Ogg stream (body bytes
	// per granule second). 0 until enough of a track has streamed.
	actualKbps int
	// curName/curArtist/curCover hold the currently-playing track's metadata,
	// captured from go-librespot's /events so the desktop app (and later the
	// box display) can show the live artist/title/cover during Spotify playback.
	curName, curArtist, curCover string
	// curAlbumURI is the spotify:album: URI of the same track (spotify:show: for
	// a podcast episode), "" when the engine did not name it. Always written
	// together with curCover, so it never belongs to another song's cover.
	curAlbumURI string
	// onTrack fires when the playing Spotify track changes, so the recently-
	// played ring records each song under the active Spotify card (#135). nil
	// until wired; lastNotifiedTrack dedups repeated metadata/status updates.
	onTrack           func(TrackChange)
	lastNotifiedTrack string
	// recallTrackArmed lifts that dedup once, for the first metadata event after
	// a recall: a recall opens a new Recently played card, and a song with the
	// same name as the last one recorded (the same album recalled twice) was
	// otherwise never filed under it, leaving a card with no song and no time
	// (#1592). Only the engine's metadata event consumes it, never a /status
	// poll, so the previous track still cached in curName cannot be filed under
	// the new card.
	recallTrackArmed bool
	// onSinkDetach fires when the box lets go of a Spotify stream it had been
	// playing for a while, so the watchdog that already recovers a dropped
	// internet-radio stream can recover this one too. nil until wired; the
	// decision about which detaches are worth reporting is made here rather
	// than in the callback, so no caller can get it wrong. See ServeOgg.
	onSinkDetach func(attachedMs int64)
	// Spotify account product type, used to warn that preset recall needs Premium
	// (#45). productType is cached from Spotify's /v1/me ("premium"/
	// "free"/"open"); sawFreeAccountLog is set when go-librespot logs that it does
	// not support a free account. Either non-premium signal makes PremiumRequired
	// true. Reset on each go-librespot (re)launch so an account switch re-detects.
	productType      string
	productCheckedAt time.Time
	productTriedAt   time.Time
	// productQuietUntil is set when Spotify rate-limits the plan read. The
	// answer changes about as often as somebody changes their subscription, so
	// being told to wait is a reason to wait a long time, not to try again in
	// half a minute and stay throttled.
	productQuietUntil time.Time
	// productQuietFor is the last wait that was applied, so consecutive refusals
	// grow it instead of asking again the moment the header expires.
	productQuietFor   time.Duration
	sawFreeAccountLog bool
	// freeLogSinceLogin says the free-account line came after the engine's
	// newest login: it is then about that login, also when no /status read has
	// named the account yet (noteEngineAccount).
	freeLogSinceLogin bool
	// audioThisLogin is set once the engine has delivered real audio since the
	// account logged in now was first seen: proof that the account streams,
	// whatever plan is remembered for it (accountPlanLocked).
	audioThisLogin bool
	// productUser is the account the engine was last seen logged in as, the
	// key the remembered plan is looked up by when productType is empty.
	// productFreshLogged / productRememberedLogged keep the two "where did the
	// plan come from" log lines to one each per engine process.
	productUser             string
	productFreshLogged      bool
	productRememberedLogged bool
	// productGen counts engine starts (resetProductStateLocked). A plan read
	// that began under an older engine process must not write its answer into
	// the state of the new one.
	productGen uint64
	// productNameAsked is the account whose display name this engine process
	// has already asked /v1/me for, on an engine that reports the plan itself,
	// so a name Spotify does not send is not asked for every five minutes.
	productNameAsked string
	// nameRetryAt is when the plan check asks /v1/me for the display name
	// once more after a try that got no answer (a 429, an error, Spotify's
	// quiet window); zero when nothing is due. nameRetries counts the retries
	// this engine process has scheduled, bounded by nameRetryBackoff
	// (accountnameretry.go).
	nameRetryAt time.Time
	nameRetries int
	// nameBurstStarted is set once this engine process has started the short
	// burst of name tries after the engine had no access token
	// (accountnameretry.go).
	nameBurstStarted bool
	// nameTriesUser is the account the retries and the burst above were spent
	// on; another account in the same engine process gets its own.
	nameTriesUser string
	// engineFeatures is the optional API behaviour the running engine build
	// reports on GET / (enginefeatures.go); nil until read for this process.
	// engineFeaturesGen counts engine starts, so a read that began under an
	// older process does not land in the new one.
	engineFeatures    map[string]bool
	engineFeaturesGen uint64
	// enginePrevNoSeek is set once the running engine has shown that its
	// /player/prev takes allow_seeking (engineHasPrevNoSeek). Guarded by mu.
	enginePrevNoSeek bool
	// likedURI, likedState and likedAt are the last song written to Liked
	// Songs (saved: true, removed: false) and when, so a repeated press of
	// the same key on the same song writes once (liked.go). Memory only.
	likedURI   string
	likedState bool
	likedAt    time.Time
	// likedKnown is what is known about one song's place in Liked Songs, from
	// the last write or the last read (liked.go). Memory only.
	likedKnown likedKnowledge
	// lastPlayFailLine/-At remember go-librespot's most recent "failed handling
	// request play" stderr line, so a bare /player/play 500 can carry the real
	// reason (e.g. Spotify's audio-key denial on a non-Premium account, #311).
	lastPlayFailLine string
	lastPlayFailAt   time.Time
	lastPlayFailRun  engineRunAccount // the run that said so
	// lastSeekFailAt remembers when go-librespot last reported it could not seek to
	// lastCtxResolveFailAt is when go-librespot last failed to resolve the
	// continuation of a context ("failed resolving station"). That happens when
	// a generated radio playlist runs out, and the engine then STOPS. Without
	// this the stop was indistinguishable from somebody pressing stop in the
	// Spotify app, so STR armed its deliberate-stop latch and the music simply
	// ended, on every speaker of the group at once (live 2026-08-15 16:56 and
	// 2026-08-16 16:58, both times reported as something else).
	lastCtxResolveFailAt time.Time
	// lastTrackLoadFailAt is when go-librespot last failed to LOAD a track
	// ("failed advancing to next track" / "failed loading current track"), a
	// transient Spotify-side failure mid-playlist. The stop that follows must
	// not arm the deliberate-stop latch (live 2026-08-21: a six-speaker group
	// fell silent after six songs), and one bounded auto-advance tries the
	// NEXT track instead. lastAutoAdvanceAt rate-limits that advance so an
	// account whose every track fails (PlayPlay cohort) cannot skip-storm.
	lastTrackLoadFailAt time.Time
	lastAutoAdvanceAt   time.Time
	// lastEngineActiveAt is the last moment the engine demonstrably played:
	// a playing/active event or a fresh Ogg track boundary. The delayed
	// auto-advance below compares it against the stop moment, because the
	// engine frequently RECOVERS from a "failed advancing" on its own a few
	// seconds later (live 2026-08-21 13:33, three times in one playlist);
	// advancing then skips the very track the engine just loaded, heard as
	// "the next song plays two seconds and jumps to the one after".
	lastEngineActiveAt time.Time
	// selfRecoveryWait overrides how long the auto-advance waits for that
	// self-recovery; 0 means the production default. Injected by tests.
	selfRecoveryWait time.Duration

	// zeroconfLabel is the bare mDNS label the engine advertises as its SRV
	// target, empty until the agent's own responder is answering for it.
	zeroconfLabel string

	// Spotify refusing the audio key for track after track. The engine logs one
	// warning per track and gives up after a run of them, which from the sofa
	// looks like a playlist racing past without a note ever playing, with
	// nothing on screen saying why. Two reports so far (#78 and an
	// eleven-speaker fleet on 2026-08-16), both with the native Bose Spotify
	// entry still playing the same account fine, because Bose is a licensed
	// client and this engine is not.
	//
	// Latched with a timestamp rather than a bare flag: a single refusal can be
	// one unavailable track, and a user who fixes the cause must not be told
	// about it forever.
	lastKeyRefusalAt time.Time
	// lastGroupedRefusalAt is when the speaker last refused transport control
	// because it is a member of a group. See groupedrefusal.go.
	lastGroupedRefusalAt time.Time
	keyRefusalRun        int
	keyRefusalGaveUpAt   time.Time
	// engineKeyDeniedAt / engineKeyDeniedMsg: the newer engine's own
	// session-level refusal (playback_error kind key_denied), see keydenied.go.
	// engineStopsOnKeyDenial latches once the engine has shown it stops by
	// itself, which makes the agent's refusal-run pause redundant.
	engineKeyDeniedAt      time.Time
	engineKeyDeniedRun     engineRunAccount // the run that said so
	engineKeyDeniedMsg     string
	engineStopsOnKeyDenial bool
	// keyRefusalClearedAt is when the engine last delivered real audio after a
	// refusal had been noted: the short AudioKeyRefused notice stops at that
	// point instead of running out its ten minutes over a track that plays
	// (discussion #1930). See noteKeyRefusalStreamedLocked in keydenied.go.
	keyRefusalClearedAt time.Time
	// refusalHold is the press whose refusal /spotify/info holds back because
	// another account plays the key, refusalReplayFailedAt when the last such
	// replay came to nothing (refusalhold.go).
	refusalHold           *refusalHold
	refusalReplayFailedAt time.Time
	// refusedAccounts maps each Spotify account id this engine has been refused
	// for (a whole run of audio keys, not one track) to when that was first
	// recorded. Kept on the NAND until the account plays; see accountrefused.go.
	// nil until first use. refusedClearBusy keeps it to one clearing lookup at
	// a time. refusalEpisodeAt is when the last episode was noted, and
	// refusalEpisodeRun in which engineRun, so the two places that detect one
	// cannot make it two.
	refusedAccounts   map[string]time.Time
	refusedClearBusy  bool
	refusalEpisodeAt  time.Time
	refusalEpisodeRun uint64
	// keyAcctLast / keyAcctLastAt: the last recall whose key account was known
	// not to work, and what it played with instead (keyaccount.go), for the
	// spotify_auth debug section.
	keyAcctLast   keyAccountChoice
	keyAcctLastAt time.Time
	// ownAccountRetestAt: when a key's passed-over account was last tried
	// again by a press, per account, for this agent process
	// (keyaccountretest.go).
	ownAccountRetestAt map[string]time.Time
	// the requested resume track (skip_to_uri) because that track is no longer in
	// the context (a volatile Radio/Daily-Mix playlist whose track set drifted).
	// Play uses it to replay the context from the top instead of leaving the box on
	// a stalled, never-loading stream (ST30 intermittent-silence recall, #recall).
	lastSeekFailAt time.Time
	// lastTransferAwayAt is when go-librespot last reported "playback was
	// transferred to ...": Spotify moved this account's playback to another
	// device. A recall that loses its session that way while it is still
	// starting plays nothing (recallReclaim).
	lastTransferAwayAt time.Time
	// lastTransferNamed: that transfer line named the device the session went
	// to ("<unknown>" when the device is not in the account's cluster).
	lastTransferNamed bool
	// lastTransferIntents is busy.intents at that transfer: a choice made since
	// ends the take-back.
	lastTransferIntents uint64
	// engineReadyAt is when the engine last reported playback_ready: it has a
	// session, the account's cluster and can play (waitSessionBack).
	engineReadyAt time.Time
	// busy is the busy-account check's memory (busyaccount.go).
	busy busyState
	// planLearn is the background read of the stored accounts' plans
	// (accountplanlearn.go).
	planLearn planLearnState
	// profileNameMu is held while the accounts' names are asked for
	// (accountnameprofile.go).
	profileNameMu sync.Mutex
	// speakerAccounts asks the other STR speakers about their Spotify accounts
	// (householdspeakers.go); nil without a peer list.
	speakerAccounts func(ctx context.Context) SpeakerAccounts
	// desyncAt collects recent Connect-desync markers from the engine's
	// stderr (put-state failures, dealer receive failures); lastDesyncHeal
	// rate-limits the self-heal restart. See noteDesyncSignature.
	desyncAt       []time.Time
	lastDesyncHeal time.Time
	// taps records taps in the Spotify app that brought no login
	// (taplogin.go). It has its own lock.
	taps tapLogins
	// engineRun counts engine launches; engineStartedAt and engineExitedAt
	// bracket the latest one (runOnce). A run is live while its exit stamp is
	// older than its start. The lost-session heal and ensureSession read them
	// so neither restarts an engine that is already a fresh one.
	engineRun uint64
	// accountSwitches counts the account switches begun, for accountOfRun: a
	// running engine can answer as the new account before the switch is
	// counted as a run of its own (switchInPlace).
	accountSwitches uint64
	engineStartedAt time.Time
	engineExitedAt  time.Time
	// restartAskedAt is when RestartEngineNow was last called. Until an
	// engine starts after it, that restart is still on its way, and
	// ensureSession waits for it instead of asking for a second one.
	restartAskedAt time.Time
	// The lost-session self-heal (sessionlost.go): when the last heal
	// restarted the engine, how many heals in a row there have been (the
	// backoff), and whether a heal is already scheduled.
	sessionLostHealAt     time.Time
	sessionLostHealStreak int
	sessionLostPending    bool
	// onActivate is invoked when go-librespot starts playing while no box is
	// attached to the Ogg stream, i.e. the user pressed play in the Spotify app
	// (selecting this device) but the box is still on another source. The
	// callback points the box's UPnP renderer at the Spotify stream so it
	// actually plays (#14). nil until wired. lastActivate debounces it.
	onActivate   func(context.Context)
	lastActivate time.Time
	// quietActivateAt is the lastActivate stamped without a re-point, by a
	// recall or by a skip on a speaker that had just joined, and
	// beforeQuietActivate the one it replaced: a skip's re-point goes by the
	// latter (lastSkipRepointLocked).
	quietActivateAt, beforeQuietActivate time.Time
	// activateBackoff grows each time the box re-attaches to the Ogg stream in a
	// rapid storm (the INVALID_SOURCE re-point loop: the box keeps dropping and
	// re-fetching, heard as the song restarting every minute). While it is set,
	// suppressActivateUntil holds maybeActivate/repointBox off so STR stops
	// re-pointing the box into the same failing state. A sustained, healthy
	// attach resets it to 0 (#136, #113).
	activateBackoff time.Duration
	// suppressActivateUntil silences maybeActivate/repointBox for a short window
	// after the user deliberately switched the box to a non-Spotify source. Without
	// it, go-librespot keeps the playlist advancing in the background and the #14
	// auto-attach yanked the box back to Spotify a second after a radio recall
	// (reported: hardware preset Spotify->radio played radio ~1s then jumped back).
	suppressActivateUntil time.Time
	// speakerHolds are the holds an announcement or the game has on the
	// speaker (speakerhold.go).
	speakerHolds map[*speakerHold]struct{}
	// switchAwayPausedAt is when SwitchedAway last paused an engine that was
	// playing to the box. The second half of a double press reads it
	// (pausedBySwitchAwaySince): that pause came from its own first half.
	switchAwayPausedAt time.Time
	// recallUntil marks a recall in progress: until this time, ServeOgg must NOT
	// resume go-librespot on a box attach. Otherwise the box's own preset
	// self-activation resumes the OLD track at its paused (mid) position before
	// our Play loads the new shuffled track, so the first song started mid-song.
	// During a recall, Play drives playback (track from its start) instead.
	recallUntil time.Time
	// recallStage is how far the recall in that window got with the song it
	// starts (recallOwnsStreamLocked).
	recallStage recallStage
	// The recall staging gate (recallstaging.go): while a cold recall loads
	// its context paused, the drain drops every page the engine still emits,
	// until the resume's own track start arrives. stagingGen identifies the
	// recall that opened the gate, stagingUntil is its hard bound and
	// stagingResumedAt is when that recall sent /player/resume (zero before).
	// All guarded by mu.
	staging          bool
	stagingGen       uint64
	stagingUntil     time.Time
	stagingResumedAt time.Time
	// recallSeq counts Play calls, so a recall's background resume check
	// (confirmRecallPlaying) can tell that a newer recall took over.
	// lastLoadCommitAt is when go-librespot last logged a committed track load
	// ("loaded track ..."), lastLoadCommitPaused whether it landed paused: the
	// engine loads off its player loop, and this line is the one reliable sign
	// that the recalled track, not the previous one, is in the player. Guarded
	// by mu.
	recallSeq            uint64
	lastLoadCommitAt     time.Time
	lastLoadCommitPaused bool
	// recallStartContext and recallStartTrack are the song the newest recall
	// started on, once its resume check saw the engine play it. A recall of a
	// key whose start the speaker never played begins there again
	// (recallintent.RestartUnheard, #2228). Guarded by mu.
	recallStartContext string
	recallStartTrack   string
	// recallCmdMu makes the resume check's last look and its extra resume
	// one step against AbandonRecall's stand-down and pause (recall.go). Not
	// mu: it is held across one engine call. beforeExtraResume is a test
	// seam that runs between that look and the resume; nil in production.
	recallCmdMu       sync.Mutex
	beforeExtraResume func()
	// recallRestartAt is when a cross-account SwitchAccount last restarted
	// go-librespot. ServeOgg uses it to tell a cross-account recall (which leaves
	// the engine paused in the restart gap and must be resumed on re-attach) apart
	// from a same-account preset switch (where resuming replays the OLD playlist's
	// track for a few seconds until Play loads the new one: the preset-switch audio
	// overlap, ST30 2026-07-14).
	recallRestartAt time.Time
	// engineHotUntil suppresses the drain's "no sink -> pause go-librespot" during
	// a recall. On a HARDWARE Spotify preset press the box first activates its own
	// stored ContentItem, which 1036s and flaps its UPnP source through
	// INVALID_SOURCE for several seconds; each flap drops the Ogg sink, and the
	// drain paused go-librespot the instant the sink went away. The box then
	// settled into a stable attach ~10 s later but the engine was stranded paused
	// and never revived, so it buffered header-only and never played (forwardedKB=0,
	// live .79 v0.9.18 2026-07-24). The soft/app path never hit this because the
	// box does not self-activate there, so the sink stays attached and the engine
	// never pauses. Keeping the engine playing across the flap means the box gets
	// live audio the instant it re-attaches. Guarded by mu.
	engineHotUntil time.Time
	// drainRepause asks the drain to pause the engine again when it plays with
	// no speaker taking the stream. The drain pauses only once per stretch
	// without a speaker, and before this only an attaching speaker re-armed
	// that: a "play" pressed in the Spotify app after the no-audio guard had
	// given up (the speaker held by AirPlay) then played to nobody for good,
	// with the app showing it as playing (#2204). Set when a play gets no
	// speaker at all: the no-audio guard refused the auto-switch, or a stop
	// latch holds the engine off the speaker. Not on an ordinary play: the
	// auto-switch does not keep the engine hot, and pausing it there would
	// make the app flicker until the speaker attaches. Consumed by the drain.
	drainRepause bool
	// The no-audio activation guard (idleguard.go): how many activations
	// (recall marks, auto-switches, re-points) armed the engine since the box
	// last received audio, when the last one was counted, and whether the
	// guard's one WARN for the current trip was written. Guarded by mu.
	idleActivations  int
	idleActivationAt time.Time
	idleGuardWarned  bool
	// appPlayForgivenAt is when a play started in the Spotify app last wiped
	// that count (forgiveForAppPlayLocked). Guarded by mu.
	appPlayForgivenAt time.Time
	// onSpeakerRefusing is told when the guard closes (SetOnSpeakerRefusing).
	// Atomic rather than under mu: one caller of warnIdleGuard holds mu.
	onSpeakerRefusing atomic.Pointer[func()]
	// bosLineLimit keeps the per-track "track boundary (BOS)" line bounded
	// while no box is attached (#1065: a wedged speaker filled the 32 KB NAND
	// log tail in three minutes). Not guarded by mu, it has its own lock; the
	// zero value is ready to use.
	bosLineLimit lineLimiter
	// The user-stop latch (stopintent.go). userStopAt is when the user last
	// stopped or paused the speaker through STR; zero once a real new play
	// intent arrived. engineRunningAtStop says whether the engine was producing
	// at that moment, engineEndedSinceStop whether it has since reported a
	// pause or stop, and engineActive mirrors the last engine state event. All
	// guarded by mu.
	userStopAt           time.Time
	engineRunningAtStop  bool
	engineEndedSinceStop bool
	stopHoldLogged       bool
	engineActive         bool
	// Per-attachment sink counters. They exist to answer the one question a
	// bundle could not answer before: did the box actually RECEIVE audio, or
	// did it sit on an attached-but-silent stream until the Bose transport
	// gave up (field 2026-07-27: a preset that "plays a few seconds", another
	// on the same box that plays fine). Reset on every attach, logged on
	// detach. Guarded by m.mu like the sink itself.
	sinkAttachedAt time.Time
	// skipCutUntil arms the boundary skip-cut: a BOS arriving before this
	// moment was caused by a user skip, so the old track's unsent tail is
	// dropped instead of flushed (NoteSkip / skipCutArmed).
	skipCutUntil     time.Time
	lastSkipBoundary time.Time
	// lastBoundaryStaleBytes snapshots, at the moment a cut boundary was
	// stamped, how much non-header audio the current attachment had already
	// been fed. ~0 means the cut kept the box's buffer clean, so the recall
	// re-push can stand down instead of flapping the stream for nothing
	// (LastBoundaryStaleKB).
	lastBoundaryStaleBytes int64
	sinkBytes              int64
	sinkPages              int64
	sinkFirstAudioAt       time.Time
	sinkLastPageAt         time.Time
	// sinkSeams counts the chain seams (oggchain.go) opened on this
	// attachment; logged on detach. chainSnap is the cutter's published
	// state for the spotify_chain debug section, so a bundle shows the last
	// seam's before/after memory readings even after the NAND log ring has
	// rolled.
	sinkSeams int
	// sinkHeaders is the header set this attachment was sent, nil until it has
	// one (streamheaders.go, skipstart.go).
	sinkHeaders []byte
	// sinkIdent is the identification header of the song this attachment got
	// last, nil until a song reached it (streamheaders.go).
	sinkIdent []byte
	// songStarting is true between a song's first page and its first audio.
	songStarting bool
	chainSnap    chainSnapshot
	// lastContext is the Spotify context (playlist/album) URI go-librespot last
	// announced via will_play. When it changes (the app switched to another
	// playlist) the box is re-pointed at the stream so it drops its buffer and
	// plays the new playlist promptly instead of finishing the old buffer.
	lastContext string
	// engineContext is the context go-librespot itself last announced via
	// will_play. Unlike lastContext, a recall never writes it, so it says what
	// the engine really loaded, not what STR asked for (HoldsContext).
	engineContext string
	// loadedTrackDurMs / streamTrackDurMs feed the app-skip detector. The
	// engine logs "loaded track" for the track it is about to start, always
	// before that track's BOS, so the newest load names the track the NEXT
	// boundary hands over to, and streamTrackDurMs names the duration of the
	// track whose pages are being forwarded right now. A BOS arriving while
	// the forwarded granule is clearly short of that duration is a mid-track
	// cut the agent did not issue (the Spotify app's own Next/Prev), and the
	// box must drop its buffered tail like the STR skip paths do; without
	// that, an app skip only became audible once the box had drained its
	// whole pacing buffer, which a listener clocked at over 20 seconds
	// (field, 2026-08-29).
	//
	// One slot, overwritten, never a queue. A queue pairs durations with
	// boundaries BY POSITION, and every load that produces no boundary (an
	// attach mid-stream, a paused load, an aborted play) shifts that pairing
	// by one for good. In the field that made STR compare each ended track
	// against the duration of the one before it, so a track that had played
	// in full looked cut short and the box lost the last seconds of every
	// other song to a needless re-point (living-room ST30, 2026-09-08:
	// 213 s played against 233 s expected, 198 s against 268 s).
	//
	// The "always before" above does not hold for a load that is not a
	// prefetch. When a shuffle recall replaces a track the engine had already
	// loaded paused, the replacement's "loaded track" line lands a few
	// milliseconds AFTER its own BOS, so the boundary hands over the stale
	// paused track's duration and the replacement's arrives one boundary
	// late. Each song then ended "short" of the wrong length and lost its
	// buffered tail (living-room ST30, 2026-10-08: 156 s played against 198 s
	// expected). boundaryAt / loadSinceBoundary let such a late load claim the
	// boundary it belongs to. Prefetched loads can land late too (0.3 to 0.9 s
	// behind their BOS, living-room ST30, 2026-10-24); one claims its boundary
	// only when that boundary started with no duration, so a prefetch of the
	// NEXT track right behind a boundary still goes to loadedTrackDurMs.
	loadedTrackDurMs  int64
	streamTrackDurMs  int64
	boundaryAt        time.Time
	loadSinceBoundary bool
	// pendingRepointFrom/To hold a context change announced by will_play that
	// has not been acted on yet.
	//
	// will_play says what the engine is going to play NEXT, which on a
	// generated radio playlist arrives while the current song is still
	// running. Re-pointing there tore the box off the stream mid-song, and
	// the engine then started the announced track: the song the listener was
	// hearing was cut off BY the re-point, which reads as the speaker
	// skipping on its own (live 2026-08-15 17:40:52, reported as "the
	// previous track was not over yet"). The re-point now waits for that
	// track to actually start.
	pendingRepointFrom string
	pendingRepointTo   string
	// recallWant and friends gate what /spotify/info reports as the current
	// song while a cold recall is loading a new context. See recalldisplay.go.
	recallWant      string
	recallFromTrack string
	recallFromName  string
	recallCtxSeen   bool
	recallWantUntil time.Time
	// headerPages holds the current track's Ogg header pages (the BOS page
	// with the Vorbis identification header plus the comment/setup pages).
	// The drain captures them as they stream past; ServeOgg replays them to
	// a freshly-attached box before the live data, so a box that joins
	// mid-track still gets the headers it needs to start decoding (the next
	// real BOS is a whole track away). This is the Icecast late-joiner
	// pattern.
	headerPages []byte
	// hdrPath persists one valid header set to NAND; on a cold boot (empty
	// headerPages) it is loaded so ServeOgg can hand a freshly-attaching box
	// valid Ogg immediately and let it buffer, instead of the box getting zero
	// bytes and flashing "service unavailable" before go-librespot's first track
	// loads (the real track BOS resyncs right after). hdrPersisted guards the
	// write to exactly once, so there is no per-track flash wear.
	hdrPath      string
	hdrPersisted bool
	// resume remembers, per context, the last track played from it so a default
	// (non-shuffle) recall can continue where the user left off instead of
	// restarting the context. curTrackURI is the current track's spotify: URI,
	// captured from /status and metadata events to feed the resume store.
	resume      *resumeStore
	curTrackURI string
	// Buffer-lag measurement (boxlag.go): deliveredGran is the continuous audio
	// timeline of the last page the drain HANDED TO the box, lagBaseGran its
	// value when the current attachment received its first audio, boxPositionFn
	// reads the speaker's own clock and lastLag holds the most recent comparison
	// for the debug section. lagRebase is set when a box attaches and consumed
	// by the drain when it takes that baseline, so a reading that arrives in
	// between is skipped instead of being measured against the previous
	// attachment. Not applied to the Spotify app; Back reads it (heardLag). Guarded by mu.
	deliveredGran int64
	lagBaseGran   int64
	lagRebase     bool
	boxPositionFn func(context.Context) (time.Duration, bool)
	lastLag       boxLagMeasurement
	// lagSeq numbers buffer-lag events in the order they are sampled;
	// lastLagSeq is the one behind lastLag. Only a reading from a newer event
	// replaces it, so two measurements in flight cannot store out of order.
	// See readBoxLag.
	lagSeq     uint64
	lastLagSeq uint64
	// loggedBoxLag keeps the buffer-lag line to one INFO per agent run; see
	// measureBoxLag. loggedUsableBoxLag does the same for the first reading
	// that is an actual lag (lagUsable).
	loggedBoxLag       bool
	loggedUsableBoxLag bool
	// lagBaseAt is when the current attachment's baseline was taken (its
	// first audio page), lagAttachGen counts those baselines, so the one
	// settled reading per attachment can tell it is still the attachment it
	// was scheduled for. lagBaseSeq is lagSeq at that baseline: a stored
	// reading with a higher lastLagSeq was sampled during this attachment.
	// lagSettleDelay overrides boxLagSettleDelay (tests).
	lagBaseAt time.Time
	// trackHeardAt is when the box received the first audio of the song it
	// is on, trackHeardLag the audio that was still in flight to the room at
	// that moment (trackheard.go). Guarded by mu.
	trackHeardAt   time.Time
	trackHeardLag  time.Duration
	lagAttachGen   uint64
	lagBaseSeq     uint64
	lagSettleDelay time.Duration
	// leadCap is the realtime lead the running drain keeps (leadCapSec in
	// runOnce, NAND-overridable); zero before the first run or with pacing
	// off, where heardLag falls back to oggLeadCapSec.
	leadCap time.Duration
	// STR's own pause keeps the song's place (pausekeep.go). trackSeq counts
	// the track boundaries the drain has handed on, deliveredTrackGran is the
	// granule (inside its track) of the last page handed to the box and
	// deliveredTrackSeq the track it belongs to. pauseMark is where the room
	// stopped hearing the song at STR's last pause, pauseHoldUntil keeps the
	// drain from reading the engine's pipe while a pause the engine did not
	// take leaves no speaker on the stream, and resumeGate collects the
	// engine's first audio after STR's resume until the speaker is attached
	// again. pauseKeepTimes overrides the deadlines (tests). Guarded by mu.
	trackSeq           uint64
	deliveredTrackGran int64
	deliveredTrackSeq  uint64
	pauseMark          pauseMark
	pauseHoldUntil     time.Time
	resumeGate         *resumeGate
	pauseKeepTimes     *pauseKeepTiming
	// pausedSkipUntil is set by a skip made while STR's pause stands
	// (pauseskip.go): until then the engine's "playing" for the song it
	// skipped to is the skip's own doing, not somebody starting playback.
	pausedSkipUntil time.Time
	// lookAheadReq is the engine's latest announcement of a song change or a
	// jump the drain has not reached yet (lookahead.go).
	lookAheadReq lookAheadReq
	// lowDisk is set when the configDir filesystem is below spotifyMinFreeBytes, so
	// go-librespot is not started (it cannot persist its credential on a full NAND).
	// Surfaced in ServeInfo so the desktop app shows "box NAND full" instead of
	// Spotify silently appearing unavailable. lastLowDiskLogAt throttles the warning.
	lowDisk          bool
	lowDiskFreeKB    int64
	lastLowDiskLogAt time.Time
	// lowDiskReclaim frees regenerable NAND (webui.ReclaimNAND) before a start
	// is refused for space; lastLowDiskReclaimAt throttles it (engine.go).
	lowDiskReclaim       func()
	lastLowDiskReclaimAt time.Time
	// stereoFn reports whether this speaker is half of a stereo pair, and which
	// half. Set by the agent, which owns the zone store. See stereoidentity.go:
	// a pair has to appear in the Spotify app as one device, the way the Bose
	// firmware shows it, not as two halves nobody should pick (#976).
	stereoFn StereoFn
	// renamedTo is a new speaker name the engine does not advertise yet
	// (NoteBoxName, rename.go).
	renamedTo string
}

// New returns a Manager. binPath is the go-librespot binary, configDir
// the config + credential directory (config.yml is written there on
// Run; the persisted zeroconf credential lives there after the first
// Spotify-app tap). box is the Bose REST client: the manager reads the
// speaker's friendly name from it (so the Spotify Connect device and its
// local mDNS advert carry the speaker's own name, not a hardcoded one) and
// bridges Spotify volume changes onto the box. fallbackName is used only
// until the box answers /info.
func New(binPath, configDir, fallbackName string, box *boxapi.Client, logger *slog.Logger) *Manager {
	if fallbackName == "" {
		fallbackName = "ST Reborn"
	}
	m := &Manager{
		binPath:    binPath,
		configDir:  configDir,
		fallback:   fallbackName,
		name:       fallbackName,
		box:        box,
		credStore:  filepath.Join(filepath.Dir(configDir), "sp-accounts"),
		apiAddr:    "127.0.0.1:3678",
		logger:     logger,
		bitrChoice: loadBitrateChoice(configDir),
		client:     &http.Client{Timeout: 5 * time.Second},
		webClient:  &http.Client{Timeout: webAPITimeout},
		playClient: &http.Client{Timeout: 25 * time.Second},
		hdrPath:    filepath.Join(configDir, "stream-headers.ogg"),
		startNow:   make(chan struct{}, 1),
		captureNow: make(chan struct{}, 1),
	}
	// Per-context resume memory lives next to the per-account credential store
	// on NAND (a sibling of configDir), so it survives reboots and OTA agent
	// swaps (which replace only the binary).
	m.resume = newResumeStore(filepath.Join(filepath.Dir(configDir), "sp-resume.json"), logger)
	// The bitrate the first config.yml carries: the choice, or the default for
	// the plan remembered for the account the engine will log in as. Every
	// engine start re-settles it (prepareBitrateForStart).
	m.bitr, m.bitrReason = effectiveBitrate(m.bitrChoice, m.startPlan())
	m.bitrStarted = m.bitr
	// Warm the Ogg header cache from the last session so the very first box
	// attach after a cold boot gets valid Ogg (buffers) instead of nothing
	// (the "service unavailable" flash). Best-effort; absent on a fresh install.
	// Only when the set was captured at the CURRENT bitrate: Vorbis codebooks
	// differ per profile, and a mismatched replay decodes to noise (live on
	// the Portable, 2026-08-26). A set without a marker (pre-marker agent) is
	// discarded once and re-persisted with one on the next play.
	if b, err := os.ReadFile(m.hdrPath); err == nil && len(b) > 0 {
		if kb, kerr := os.ReadFile(m.hdrPath + ".kbps"); kerr == nil &&
			strings.TrimSpace(string(kb)) == strconv.Itoa(m.bitr) {
			m.headerPages = b
			m.hdrPersisted = true
		} else {
			_ = os.Remove(m.hdrPath)
			_ = os.Remove(m.hdrPath + ".kbps")
		}
	}
	return m
}

// SetZeroconfHost gives the engine the bare mDNS label this speaker answers
// for. The caller must only supply it once its own responder is live: an engine
// pointed at a name nobody answers is worse off than one pointed at the chassis
// codename, because at least the codename is sometimes still in a router's
// cache.
//
// Takes effect at the next engine start. Nothing here restarts it: the engine
// is started once at boot, and forcing an extra restart to apply a name would
// cost audio for a cosmetic-looking reason.
func (m *Manager) SetZeroconfHost(label string) {
	m.mu.Lock()
	m.zeroconfLabel = label
	m.mu.Unlock()
}

func (m *Manager) zeroconfHost() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.zeroconfLabel
}

// newChain builds the chain cutter for one engine run, wired to the agent's
// memory and engine-RSS readers and publishing its state into chainSnap.
func (m *Manager) newChain() *oggChain {
	c := newOggChain(m.MemAvailKB, m.logger)
	c.engineRSS = func() int64 {
		pid := m.EnginePID()
		if pid <= 0 || m.EngineRSSKB == nil {
			return -1
		}
		return m.EngineRSSKB(pid)
	}
	c.publish = func(s chainSnapshot) {
		m.mu.Lock()
		m.chainSnap = s
		m.mu.Unlock()
	}
	c.emit()
	return c
}

// EnginePID returns the pid of the supervised go-librespot process, 0 when
// none has been started. The process may already have exited: callers read
// /proc and tolerate an absent entry.
func (m *Manager) EnginePID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil || m.cmd.Process == nil {
		return 0
	}
	return m.cmd.Process.Pid
}

// SeamsTotal reports how many chain seams the current engine run has opened.
func (m *Manager) SeamsTotal() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.chainSnap.SeamsTotal
}

// ChainSnapshot is the spotify_chain debug section: the cutter's published
// state plus the live pid and memory reading. The agent adds the engine RSS.
func (m *Manager) ChainSnapshot() map[string]any {
	m.mu.Lock()
	s := m.chainSnap
	lag := m.lastLag
	m.mu.Unlock()
	out := map[string]any{
		"enabled":         s.Enabled,
		"periodMB":        s.PeriodMB,
		"overridden":      s.Overridden,
		"seamsTotal":      s.SeamsTotal,
		"lastSeamAt":      s.LastSeamAt,
		"lastReason":      s.LastReason,
		"lastLinkKB":      s.LastLinkKB,
		"lastMemBeforeKB": s.LastMemBeforeKB,
		"lastMemAfterKB":  s.LastMemAfterKB,
		"lastFreedKB":     s.LastFreedKB,
		"latched":         s.Latched,
		"liveSerial":      s.LiveSerial,
		"enginePID":       m.EnginePID(),
		"memAvailKB":      int64(-1),
		// The last buffer-lag measurement (boxlag.go). It rides in this section
		// because it is the same subject: how much audio sits between the engine
		// and the room. Zero values mean none has been taken yet.
		"lastLagAt":           lag.At,
		"lastLagReason":       lag.Reason,
		"lastLagDeliveredSec": lag.DeliveredSec,
		"lastLagBoxRelSec":    lag.BoxRelSec,
		"lastLagDiffSec":      lag.DiffSec,
	}
	if m.MemAvailKB != nil {
		out["memAvailKB"] = m.MemAvailKB()
	}
	return out
}
