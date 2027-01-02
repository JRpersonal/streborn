// Package webui provides the config web interface on port 8888.
// Contains the HTML UI plus a REST API that is later also used by the
// Wails desktop app.
package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/dlna"
	"github.com/JRpersonal/streborn/internal/alarm"
	"github.com/JRpersonal/streborn/internal/autopair"
	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/groupkeys"
	"github.com/JRpersonal/streborn/internal/keyactions"
	"github.com/JRpersonal/streborn/internal/mediaservers"
	"github.com/JRpersonal/streborn/internal/netutil"
	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recent"
	"github.com/JRpersonal/streborn/internal/region"
	"github.com/JRpersonal/streborn/internal/standbyclock"
	"github.com/JRpersonal/streborn/internal/streamproxy"
	"github.com/JRpersonal/streborn/internal/upnp"
	"github.com/JRpersonal/streborn/internal/webhooks"
	"github.com/JRpersonal/streborn/internal/zones"
)

// Server kapselt den Webui HTTP Server.
type Server struct {
	addr    string
	boxHost string
	// standbyClockKeeper keeps the firmware's standby clock as the owner set
	// it (standbyclock_http.go); handed over by the agent.
	standbyClockMu     sync.Mutex
	standbyClockKeeper *standbyclock.Keeper
	// selfUpd runs the speaker's own update from GitHub (selfupdate.go).
	selfUpd selfUpdater
	// resumeBeforeRestart is what the speaker played before it restarted to
	// have the memory for an update (selfupdate_again.go).
	resumeBeforeRestart atomic.Pointer[updateResumeMarker]
	// fleet is the phone's "update all speakers" plan or run (selfupdate_fleet.go).
	fleet fleetState
	// ota is the agent update's state (otarestart.go); nil = processOTAState,
	// the one of this process. Tests install their own.
	ota *otaState
	// otaEffects is the update's outside world: restart, helper, exit, clock,
	// paths (otarestart.go); nil = productionOTAEffects.
	otaEffects *otaEffects
	// restart is the phone page's "Restart speaker" (boxrestart.go).
	restart speakerRestart
	// wlanClear is what "forget the Wi-Fi" reads off the speaker and does to
	// it (wlanclear.go); nil = productionWLANClearEffects.
	wlanClear *wlanClearEffects
	// phoneRun is the claim of the phone that walks such a run itself
	// (selfupdate_phone.go).
	phoneRun phoneRun
	// The firmware's own US services, Pandora and iHeartRadio
	// (usservices.go). nativeBoxOverride is a test seam.
	native            NativeServicesBackend
	nativeBoxOverride nativeBoxAPI
	// sourcesStoreGlob, when set, replaces boseSourcesGlob for the account
	// removal's read of the firmware's own source store (a test seam).
	sourcesStoreGlob string
	// deezer is the stand-in's side of the kept Deezer login (deezer.go);
	// deezerRecreateMu keeps one recreate running at a time and guards
	// deezerRecreateAt, when the last one ran; deezerRecreating is set while
	// its account call is out; deezerHTTP is the test seam for the link and
	// title lookups (deezerplay.go).
	deezer           DeezerBackend
	deezerRecreateMu sync.Mutex
	deezerRecreateAt time.Time
	deezerRecreating atomic.Bool
	deezerHTTP       *http.Client
	// deezerShare is the sending side of copying a kept login to the
	// other speakers of the home (deezershare.go); deezerShareHTTP is its
	// test seam for the agent-to-agent calls; knownPeerFn says whether an
	// address is in the agent's peer roster (see WithKnownPeer).
	deezerShare     deezerShareSender
	deezerShareHTTP *http.Client
	knownPeerFn     func(ip string) bool
	// pandoraStations is the last station list read from the speaker, so a
	// play can hand back the exact item it listed (pandorastations.go).
	pandoraMu       sync.Mutex
	pandoraStations []boxapi.ServiceStation
	// regionRes combines the wizard region with the firmware's countryCode
	// (internal/region); nil on builds that do not wire it.
	regionRes *region.Resolver
	// Group volume step bookkeeping (zoneVolumeStep): the levels the last
	// step wrote per member IP, and when, guarded by groupBaseMu.
	// groupStepMu serialises the steps themselves.
	groupStepMu   sync.Mutex
	groupBaseMu   sync.Mutex
	groupStepBase map[string]int
	groupStepAt   time.Time
	// groupWake is the quiet-wake bookkeeping: the level a member wake for a
	// group join muted from, the settling window of that operation and the
	// last firmware-reported zone change (quietwakestate.go, own mutex).
	groupWake quietWakeState
	// groupFollow passes the volume keys of a permanent group's main speaker
	// on to its members (groupvolumefollow.go, own mutex). groupFollowT is the
	// test clock (nil = production); volumeKeyTraceHealthyFn the key trace's
	// liveness (nil = no trace, exclusion decides).
	groupFollow  groupFollowState
	groupFollowT *groupFollowTiming
	// consoleIn follows a home theater console's own input (LOCAL, PRODUCT):
	// whether this speaker has one, and which one STR's playback took the
	// speaker away from, so Stop can hand it back (consoleinput.go).
	consoleIn consoleInputState
	// tvWake follows a soundbar the TV wakes right after the radio was
	// switched off (tvwake.go). keySinceFn is the key trace's word on a
	// person at the keys, activitySinceFn the bus's userActivityUpdate frames,
	// ownWriteFn a test seam (nil = ownBoxWriteSince).
	tvWake          tvWake
	keySinceFn      func(since time.Time) (key string, known bool)
	activitySinceFn func(since time.Time) []time.Time
	ownWriteFn      func(offAt, since time.Time) string
	// stationVol learns and applies a per-station volume offset
	// (stationvolume.go, own mutex). stationVolumePath overrides its NAND
	// file and stationVolT its clock for the tests (empty / nil =
	// production).
	stationVol              stationVolumeState
	stationVolumePath       string
	stationVolT             *stationVolumeTiming
	volumeKeyTraceHealthyFn func() bool
	logger                  *slog.Logger
	presets                 *presets.Store
	// snapshotPath is the NAND file where the agent persisted the box's
	// pre-takeover presets + sources (internal/boxsnapshot). Served verbatim
	// by GET /api/box/snapshot so the app can warn about account-linked cloud
	// sources (Deezer, ...) STR cannot carry over. Empty = feature off.
	snapshotPath string
	// reflectPath is the reflect-sources file the experimental restore endpoint
	// appends to so the marge stub keeps advertising restored cloud sources.
	reflectPath string
	// zones persists this box's multiroom membership so a zone auto-reforms
	// after reboot/standby (#70). nil when not wired; zone write endpoints
	// then still drive the box but do not persist.
	zones *zones.Store
	// zoneFormSerial serializes zone form/dissolve drives so two member
	// changes never interleave against the firmware; zoneFormSeq stamps each
	// arriving form request so a request that waited behind a newer one can
	// stand down and let the newest full member list win (rapid successive
	// taps then cost one drive, not N).
	zoneFormSerial sync.Mutex
	zoneFormSeq    atomic.Uint64
	// zonePermanentUndo is the last change of the group lock, for its undo
	// (zones_permanent.go). Guarded by zoneFormSerial.
	zonePermanentUndo *zonePermanentUndo
	// zoneDocDoubt holds the fingerprint of the stored group document that the
	// speaker's own firmware has already contradicted once (see boxInZone). It
	// is the FIRST of the two observations needed before that document is
	// dropped, and it is deliberately NOT persisted: losing it in a crash or a
	// restart costs one more observation, whereas persisting it could carry a
	// wrong verdict across a restart. Only the resulting clear reaches NAND.
	zoneDocDoubt   string
	zoneDocDoubtMu sync.Mutex
	// dissolveSweepBusy marks a straggler sweep scheduled by a firmware
	// zone-dissolve frame (dissolvesweep.go) so repeated frames for the same
	// collapse schedule one sweep, not one per frame.
	dissolveSweepBusy atomic.Bool
	// memberIDs remembers, per member IP, the SoundTouch deviceID that
	// speaker's own firmware reported. Zone forming corrects the caller's
	// deviceID from a live /info read, because a two-chip chassis announces
	// its wlan0 MAC over mDNS and that is not the ID /setZone keys on. When
	// that read times out (a member waking, or busy right after an OTA) the
	// correction used to be skipped and the wrong ID went into the group, so
	// a phantom member was enrolled that never joined. This cache carries the
	// answer from the last successful read across such a moment.
	memberIDs   map[string]string
	memberIDsMu sync.RWMutex
	// memberTypes remembers, per member IP, the model its firmware /info
	// reported (guarded by memberIDsMu). Only a SoundTouch 10 can be half of a
	// stereo pair, and /getGroup hangs on the scm/BCO chassis, so the pair
	// read of a group member is asked of the speakers that can pair at all
	// (zoneformpairs.go).
	memberTypes map[string]string
	// mediaServers remembers which DLNA/UPnP media servers the user turned into
	// native music sources, because the speaker forgets them on reboot. nil when
	// not wired; the endpoints then still drive the box but nothing is restored
	// after a restart.
	mediaServers *mediaservers.Store
	// queueHostAnswers and queueHealResolve are the two network steps of the
	// folder-key heal (queuepresetheal.go), swapped out in tests. nil = the real
	// TCP probe and the real media-server resolve.
	queueHostAnswers func(ctx context.Context, rawURL string) bool
	queueHealResolve func(ctx context.Context, serverID string) (location string, ok bool)
	// libraryURLServes and libraryServerResolve are the network steps of the
	// library key re-resolve (libraryreresolve.go, #919), swapped out in
	// tests. nil = the real ranged GET and the real media-server resolve.
	libraryURLServes     func(ctx context.Context, rawURL string) bool
	libraryServerResolve func(ctx context.Context, udn string) (dlna.Server, bool)
	// libRefs remembers which media-server object each track URL this agent
	// listed belongs to, so a key saved from the phone's library carries the
	// object id too (libraryreresolve.go). The zero value is ready to use.
	libRefs libraryRefCache
	// mediaLoc remembers, per media server UDN, the device-description URL the
	// last successful discovery resolved. A phone library search whose single
	// M-SEARCH round goes unanswered then re-probes that address directly
	// instead of reporting the server missing, which on the desktop side was
	// #341 and here made a search look like an empty library (#666).
	mediaLoc   map[string]string
	mediaLocMu sync.Mutex
	// publishStoredMusic hands the enabled media servers to the marge account
	// responses so the box picks them up on its own poll. nil when not wired.
	publishStoredMusic func([]StoredMusicSource)
	renderer           *upnp.Renderer
	blockfall          blockfallMusic
	// sleep is the armed sleep timer, if any. See sleeptimer.go.
	sleep sleepState
	// bassKey runs the presses of a key bound to a bass step. See basskey.go.
	bassKey bassKeyState
	// bassLog gathers the slider's bass writes into one log line. See basslog.go.
	bassLog bassLogState
	// playModeKey runs the presses of a key bound to shuffle or repeat. See
	// playmodekey.go.
	playModeKey playModeKeyState
	// likeKey runs the presses of the thumbs up and thumbs down keys on a
	// Spotify song. See likekey.go.
	likeKey likeKeyState
	// savedKey is the thumbs keys' saved-songs state: the last save a
	// Thumbs down may take back, and the press log (savedsongkey.go, #2686).
	savedKey savedSongKeyState
	// savedSongsForwardFn replaces the hand-on of a saved-songs change to
	// the other speakers; a test hook, nil in the agent.
	savedSongsForwardFn func(method, path string, body []byte)
	// radioStep runs the remote's Next/Prev while a radio key plays. See
	// radiostep.go.
	radioStep radioStepState
	// traceSkip pairs the key trace's Next/Prev with the gabbo skip frame on
	// Spotify and the play queue, so a press the frame missed still skips.
	// See traceskip.go.
	traceSkip   traceSkipState
	autoPair    *autopair.Manager
	regionMu    sync.RWMutex
	region      string // ISO 3166-1 alpha-2 from the setup wizard, empty if unknown
	regionFile  string // path for persistent storage
	streamProxy *streamproxy.Server
	// webhooks holds the user-configured HTTP requests (thumbs trigger). nil
	// when not wired; endpoints then report unavailable.
	webhooks *webhooks.Store
	// groupKeys holds the saved groups bound to the remote's thumbs keys
	// (#863). nil when not wired; the endpoint then reports unavailable.
	groupKeys *groupkeys.Store
	// keyActions holds the built-in actions bound to the thumbs keys and AUX
	// (the sleep timer, snooze, the bass steps). nil when not wired; the endpoint then reports
	// unavailable. See keyactions_http.go.
	keyActions *keyactions.Store
	// alarms holds the alarm clock document, and alarmState what has already
	// been fired. nil when not wired; the endpoint then reports unavailable and
	// no scheduler runs. See alarms.go.
	alarms     *alarm.Store
	alarmState *alarm.StateStore
	// alarmNow is the scheduler's test clock, nil = time.Now.
	alarmNow func() time.Time
	// alarmReload wakes the scheduler when an editor saves the document.
	alarmReload chan struct{}
	// alarmZoneWarned rate-limits the unknown-zone warning. Touched only by the
	// scheduler goroutine.
	alarmZoneWarned bool
	// alarmSeen is the document the scheduler evaluated last time, so it can
	// tell which alarms an editor just added, re-enabled or moved (see
	// acknowledgeAlarmEdits). alarmSeeded is whether it has been taken at all:
	// the first evaluation after a start records the document as the baseline
	// rather than treating every stored alarm as new. Scheduler goroutine only.
	alarmSeen   alarm.Document
	alarmSeeded bool
	// alarmMu guards the clock-trust bookkeeping, which the status endpoint
	// reads from another goroutine.
	alarmMu sync.Mutex
	// alarmClockBad is whether the last evaluation found the clock implausible.
	alarmClockBad bool
	// alarmBackground tracks the wake-and-recall and its verify, which outlive
	// the evaluation that started them. The tests wait on it; nothing in
	// production does yet, but a graceful shutdown would.
	alarmBackground sync.WaitGroup
	// keyLabelWrites tracks the store write of a label recovered at a key
	// recall (storeKeyTrackLabel), which runs after the recall answered. Same
	// role as alarmBackground: the tests wait on it before their TempDir goes.
	keyLabelWrites sync.WaitGroup
	// ring is the alarm that is ringing (or snoozed) right now, if any. RAM
	// only: see alarmsnooze.go.
	ring alarmRing
	// alarmFadeGen moves on whenever an alarm's fade-in must stop for a
	// newer one (the fire's retry wakes the speaker again): a fade that sees
	// another generation ends (alarmfade.go).
	alarmFadeGen atomic.Uint64
	// spotifySwitchedAway tells the Spotify manager the box was pointed at a
	// non-Spotify source, so its #14 auto-attach does not yank the box back.
	// nil when Spotify is not configured.
	spotifySwitchedAway func(ctx context.Context)
	// spotifyUserStopped tells the Spotify manager the user stopped or paused
	// the speaker, so the engine is paused and cannot bring the speaker back by
	// itself at the next track boundary. nil when Spotify is not configured.
	spotifyUserStopped func(ctx context.Context, reason string)
	// spotifyPauseForUser, spotifySpeakerPaused and spotifyResumeForUser keep
	// the song's place across a pause and resume from STR
	// (spotify_pausekeep.go). nil: a pause only stops the speaker, as before.
	spotifyPauseForUser  func(ctx context.Context)
	spotifySpeakerPaused func(at time.Time)
	spotifyResumeForUser func(ctx context.Context) bool
	// spotifyPauseStands reports whether STR's own pause of the Spotify stream
	// stands (a skip during it keeps the speaker paused). nil: never.
	spotifyPauseStands func() bool
	// spotifyStream serves the live Ogg from the go-librespot manager to
	// the box over HTTP (registered at /spotify/stream). nil when Spotify
	// is not configured. Injected as a handler so webui need not import
	// the spotify package.
	spotifyStream http.HandlerFunc
	// spotifyPlay tells go-librespot to play a Spotify URI on the given
	// account (the control side of a Spotify preset recall). The account is
	// the username the preset was saved under; an empty account plays with
	// go-librespot's current login (see manager PlayAccount / SwitchAccount).
	// nil when Spotify is not configured. Injected as a func for decoupling.
	// shuffle selects a fresh random start vs the default resume-where-left-off.
	spotifyPlay func(ctx context.Context, uri, account string, shuffle, repeat bool) error
	// recallYielded is the generation of the newest recall whose session was
	// left to another device: its silence says nothing about the speaker.
	recallYielded atomic.Uint64
	// spotifyKeyAccountRefusedSince reports a key account switch Spotify
	// refused at or after t, after which the key played with the speaker's
	// current account, with the key account's display name (keyoutcome.go).
	spotifyKeyAccountRefusedSince func(t time.Time) (name string, ok bool)
	// spotifyKeyAccountWithoutLogin reports a key that holds its account's own
	// list while the speaker holds no login of that account (the recall gate
	// refuses it). nil = no such check (engines.go SpotifyKeyAccountLogin).
	spotifyKeyAccountWithoutLogin func(account, uri string) (name string, missing bool)
	// spotifyKeyNeedsItsLogin reports a key whose account has no login here
	// while no account on the speaker is known to play it instead. nil = no
	// such check (engines.go SpotifyKeyAccountLogin).
	spotifyKeyNeedsItsLogin func(account, uri string) (name string, missing bool)
	// spotifyKeyAccountBusySince reports a key press at or after t that played
	// with another household account because the key's account was playing
	// elsewhere, with both display names (keyoutcome.go).
	spotifyKeyAccountBusySince func(t time.Time) (busyName, playsName string, ok bool)
	// spotifyAccountTakenOverSince reports a start that played with an account
	// although another device was playing it; spotifyElsewhere whether one is
	// now (spotifyelsewhere_http.go). nil without Spotify.
	spotifyAccountTakenOverSince func(t time.Time) (why string, ok bool)
	spotifyElsewhere             func(ctx context.Context) SpotifyElsewhere
	// spotifyBusyCheckEnabled / spotifySetBusyCheck read and switch the
	// busy-account check (/api/debug/spotify-busy-check). nil without Spotify.
	spotifyBusyCheckEnabled func() bool
	spotifySetBusyCheck     func(on bool) error
	// peerSeedFn accepts speakers pushed from the desktop app (see WithPeerSeed).
	peerSeedFn func([]PeerSeed)
	// peerForgetFn removes one sticky-picker entry (see WithPeerForget).
	peerForgetFn func(host string) bool
	// peersFn lists the other STR speakers on the LAN for the on-box page's
	// "Other speakers" section. nil hides the section.
	peersFn func(ctx context.Context) []PeerLink
	// The zone test seams and clock: nil means production (see zoneTimes,
	// fetchZone and fetchDeviceID).
	zoneTiming      *zoneTiming
	fetchZoneFn     func(ctx context.Context, host string) (boxapi.Zone, error)
	fetchDeviceIDFn func(ctx context.Context, host string) string
	// fetchGroupFn reads a speaker's stereo pair (/getGroup); nil is
	// production (fetchGroup in zoneformpairs.go).
	fetchGroupFn func(ctx context.Context, host string) (boxapi.Group, error)
	// The phone page's stereo pair (phonestereo.go): one pairing at a time,
	// what each peer's own /info said, and the test seams for that read and
	// for the form itself (nil is production).
	phoneStereoMu     sync.Mutex
	phoneStereoInfoMu sync.Mutex
	phoneStereoInfo   map[string]phoneStereoSeen
	fetchInfoFn       func(ctx context.Context, host string) (boxapi.Info, error)
	formZoneFn        func(ctx context.Context, req zoneFormReq) *zoneFormAnswer
	// The zone member seams: the box calls the join-volume match, the member
	// takeover, the group wake, the pair standby, the dissolve sweeps and the
	// default-group rejoin make. Every real implementation reaches a speaker
	// on a fixed port (:8090), which a test server on a random port can never
	// be, so a test installs these on its own Server and nothing is shared or
	// restored. nil means production (see the method of the same name without
	// the Fn suffix in zonejoinvolume.go, zones_stereo.go, zoneformwoken.go,
	// dissolvestragglers.go, dissolvesweep.go and zones_default_group.go).
	readMemberVolumeFn func(ctx context.Context, host string) (boxapi.Volume, error)
	setMemberVolumeFn  setMemberVolumeFunc
	writeFollowerFn    func(ctx context.Context, addr netip.Addr, pct int, peer string) (int, error)
	// agentPort, ownInfoFn and peerVolumeHTTP: see agentport.go.
	agentPort               agentPortMemory
	ownInfoFn               func(ctx context.Context) (boxapi.Info, error)
	peerVolumeHTTP          *http.Client
	writeBosePortFn         func(ctx context.Context, ip string, level int) error // zonevolume.go
	memberNowPlayingFn      func(ctx context.Context, host string) nowPlayingSnapshot
	groupWakeNowPlayingFn   func(ctx context.Context, host string) nowPlayingSnapshot
	groupWakeStopFn         func(ctx context.Context, host string) error
	pairStandbySendFn       func(ctx context.Context, host string) error
	playingStateFn          func(ctx context.Context, host string) playingState
	stopKeyFn               func(ctx context.Context, host string) error
	firmwareZoneFn          func(ctx context.Context, host string) (boxapi.Zone, error)
	dissolveSweepSleepFn    func(d time.Duration)
	leaveZoneAtFollowerFn   func(ctx context.Context, followerIP string, master, follower boxapi.ZoneMember) error
	rejoinReadNowPlayingFn  func(ctx context.Context, ip string) nowPlayingSnapshot
	rejoinReadZoneMasterFn  func(ctx context.Context, ip string) string
	rejoinWakeMemberFn      func(ctx context.Context, ip string, logger *slog.Logger)
	rejoinLiveZoneFn        func(ctx context.Context, host string) (boxapi.Zone, error)
	rejoinReadAgentUptimeFn func(ctx context.Context, ip string) int
	rejoinSetZoneFn         func(ctx context.Context, host string, master boxapi.ZoneMember, slaves []boxapi.ZoneMember) error
	rejoinSelfDeviceIDFn    func(ctx context.Context) string
	// groupKeyNoticeFn and memberStartedNoticeFn replace the peer posts of
	// groupremotekey.go and zones_member_started.go in the tests.
	groupKeyNoticeFn      func(ctx context.Context, ip string, body []byte) bool
	memberStartedNoticeFn func(ctx context.Context, ip string, body []byte) (member, ok bool)
	// pressMemberMuteFn and zoneMuteWaitFn replace the MUTE key press on a
	// member's Bose port and the pause before the second look of a group mute
	// (zonemute.go).
	pressMemberMuteFn func(ctx context.Context, host string) error
	zoneMuteWaitFn    func()
	// groupPanelNoticeFn replaces the post of the main speaker's track to a
	// member's agent (grouppanel.go) in the tests.
	groupPanelNoticeFn func(ctx context.Context, ip string, body []byte) bool
	// groupShare is the main speaker's side of grouppanel.go.
	groupShare groupPanelShare
	// networkChangedFn is the post-switch state refresh, fired after a
	// CONFIRMED live Wi-Fi switch (see SetNetworkChangedFn). nil = no refresh.
	networkChangedFn func(reason string)
	// spotifyUser returns go-librespot's currently logged-in account, used to
	// stamp the account onto a newly saved Spotify preset. nil when Spotify
	// is not configured.
	spotifyUser func(ctx context.Context) string
	// spotifyStartingAccount is the account the engine logs in with, answered
	// without asking it: the last login it reported, or the one it restarts
	// from. The save path falls back to it while spotifyUser says nobody,
	// which is the case for the seconds the engine spends logging back in
	// after the Spotify app moved playback away (#2254). nil = unknown.
	spotifyStartingAccount func() string
	// spotifyKeySaveBlock says why a Spotify key saved under account and
	// holding uri would stay silent ("login-rejected", "refused", "free",
	// "open"), "" when it plays. A save of what plays is refused on it
	// (spotifysavegate.go, #2434). nil = never refused for this.
	spotifyKeySaveBlock func(account, uri string) string
	// pairPartnerGone names the missing half of a restored stereo pair, so
	// the zone answer can say why a speaker refuses to play.
	pairPartnerGone func() (ip, deviceID string)
	// pairPartnerRecheck re-asks a partner recorded as gone and returns the
	// verdict afterwards (rate-limited, free when nothing is recorded). nil
	// falls back to pairPartnerGone.
	pairPartnerRecheck func() (ip, deviceID string)
	// stereoFollowerFn reports whether this speaker follows a stereo pair and
	// who leads it (see WithStereoFollower). nil: never a follower.
	stereoFollowerFn func() StereoFollower
	// cachedPeersFn lists the agent's known peers from its cache, without an
	// mDNS browse (see WithCachedPeers). nil: no peer names on refusals.
	cachedPeersFn func() []PeerLink
	// stereoSeen is the pair document from the last /getGroup read that got an
	// answer (nil when the speaker answered with no pair), and when it was read.
	// The play path checks it instead of asking the firmware again: that read
	// hangs on some chassis, and a recall must not wait on it. See
	// incompletePairReason.
	stereoSeenMu sync.Mutex
	stereoSeen   *boxapi.Group
	stereoSeenAt time.Time
	// spotifyContext returns the Spotify context URI go-librespot is currently
	// playing, used by the preset-save path to stamp the LIVE account when the
	// saved preset is the content that is playing right now (so a preset saved
	// from another household member's session gets that member's account, not a
	// stale one). nil when Spotify is not configured.
	spotifyContext func() string
	// playingKeyAcct is the engine's login as last read for the playing-key
	// header, reused for playingKeyAccountTTL (spotify_playing_key.go).
	playingKeyAcctMu sync.Mutex
	// keyMoves are the keys that moved since the last play (presetswap.go).
	keyMoves         keyMoves
	playingKeyAcct   string
	playingKeyAcctAt time.Time
	// spotifyShuffle reports go-librespot's live shuffle state, used by the
	// preset-save path to stamp the shuffle flag onto a Spotify preset saved
	// from the running playback. nil when Spotify is not configured.
	spotifyShuffle func(ctx context.Context) bool
	// spotifyRepeat reports go-librespot's live repeat state, used by the
	// preset-save path the same way spotifyShuffle is. nil when Spotify is not
	// configured, and a nil resolver simply leaves the preset's repeat alone.
	spotifyRepeat func(ctx context.Context) bool
	// spotifyMeta resolves a stable cover image URL and the human title for a
	// Spotify context URI (the playlist image + name), stamped onto a newly
	// saved Spotify preset so its tile has a steady logo and a real name (not a
	// bare "Spotify"). nil when Spotify is not configured.
	spotifyMeta func(ctx context.Context, uri string) (cover, title string)
	// spotifyMetaRetry is spotifyMeta plus whether a missing title is worth a
	// later try (spotify_meta_retry.go). nil when the engine cannot tell; the
	// lookup is then final, as before.
	spotifyMetaRetry func(ctx context.Context, uri string) (cover, title string, retry bool)
	// spotifyStreaming reports whether the box is currently pulling the Ogg
	// stream, the definitive "Spotify is playing" signal for verifyRecall.
	// nil when Spotify is not configured.
	spotifyStreaming func() bool
	// spotifyHoldsContext reports whether the engine already has this
	// playlist loaded with a track in it. The recall verify skips its
	// last-resort re-Play then and keeps the song. Nil means unknown: the
	// re-Play runs as before.
	spotifyHoldsContext func(ctx context.Context, uri string) bool
	// spotifySkip advances go-librespot to the next/previous track for the phone
	// remote's Previous/Next controls (forward = next), the same skip the hardware
	// remote keys perform during Spotify playback (the box cannot skip a UPnP
	// source itself). nil when Spotify is not configured; the transport handler
	// then falls back to skipping the STR play queue.
	spotifySkip func(ctx context.Context, forward bool) error
	// spotifySkipCh/spotifySkipOnce back the async skip queue: presses are
	// acknowledged immediately and drained back-to-back by one worker, so a
	// slow go-librespot ack can never stack button presses into a minute-long
	// serial wait (live Portable, 2026-07-31). See enqueueSpotifySkip.
	spotifySkipCh chan spotifySkipReq
	// spotifySkipSeq counts the Spotify skips handed to the queue, so a skip's
	// recovery (spotifyRecoverAfterSkip) can tell that a newer press came in
	// while it waited.
	spotifySkipSeq atomic.Uint64
	// spotifySkipsOpen counts the skips still under way: waiting for the
	// worker, or issued and not yet checked by their recovery
	// (spotifyRecoverAfterSkip). The drop recovery keeps off meanwhile.
	spotifySkipsOpen atomic.Int32
	spotifySkipOnce  sync.Once
	// spotifyHeardPrev is Back on a Spotify playlist, from the remote and
	// the apps alike: the song before inside the first seconds heard, a
	// restart later (#1678, #1797, spotify HeardPrev). nil falls back to
	// spotifySkip.
	spotifyHeardPrev func(ctx context.Context) (back bool, err error)
	// spotifyToggleShuffle and spotifyCycleRepeat are the shuffle and repeat
	// key actions (#1679, playmodekey.go). nil when the engine has no such
	// switches; the keys then do nothing.
	spotifyToggleShuffle func(ctx context.Context) (on bool, err error)
	spotifyCycleRepeat   func(ctx context.Context) (mode string, err error)
	// spotifyPlayModes reads the live shuffle and repeat for the app's
	// buttons (#2058, spotifyplaymode_http.go). nil: the answer carries only
	// the mode a press changed.
	spotifyPlayModes func(ctx context.Context) (shuffle bool, repeat string, err error)
	// spotifyTrackClock is where the room is inside the Spotify song and how
	// long the song is, for GET /api/position (#2253, position.go). nil: the
	// playing time is not shown while STR's Spotify plays.
	spotifyTrackClock func(ctx context.Context) (heard, dur time.Duration, ok bool)
	// spotifyLikeCurrent saves the playing song to Liked Songs and
	// spotifyUnlikeCurrent removes it, for the remote's thumbs up and thumbs
	// down keys (#1165, likekey.go). nil when the engine cannot; the keys
	// then do nothing.
	spotifyLikeCurrent   func(ctx context.Context) (SpotifyLikedTrack, error)
	spotifyUnlikeCurrent func(ctx context.Context) (SpotifyLikedTrack, error)
	// spotifyCurrentLiked asks whether the playing song is in Liked Songs.
	spotifyCurrentLiked func(ctx context.Context) (SpotifyLikedTrack, bool, error)
	// skipRepushMu guards the skip re-attach bookkeeping: hwSkipAt marks a
	// recent hardware skip (whose flow re-attaches the box itself), and
	// lastSkipRepushAt debounces the soft-skip re-push so a burst of presses
	// tears the box's stream down at most once. See reattachAfterSoftSkip.
	skipRepushMu     sync.Mutex
	hwSkipAt         time.Time
	lastSkipRepushAt time.Time
	// spotifySkipBoundary reports when a user skip's track boundary last
	// reached the forwarded stream; the soft-skip re-push waits for it so the
	// box's buffer is only dropped once the new track is actually flowing.
	// nil when Spotify is not configured (the re-push then stays on a fixed
	// short delay).
	spotifySkipBoundary func() time.Time
	// spotifyArmRecallCut arms the engine's boundary cut for a preset recall,
	// so the box's fresh attachment is never fed the OLD track's audio while
	// the new context loads. Armed before PlayURLMime, next to
	// spotifySetRecalling. nil when Spotify is not configured.
	spotifyArmRecallCut func()
	// spotifyBoundaryStaleKB reports how many stale (pre-boundary) KB the
	// box's current attachment was fed before the last cut boundary. The
	// recall re-push reads it: ~0 means the cut kept the box clean and no
	// buffer-dropping re-push is needed. nil when Spotify is not configured.
	spotifyBoundaryStaleKB func() int64
	// recallReattachWait overrides reattachAfterRecall's boundary-wait budget.
	// Test seam only; zero means the production 12s.
	recallReattachWait time.Duration
	// spotifyReady reports whether go-librespot has finished authenticating, so
	// a soft Spotify recall can wait out a cold start instead of pointing the box
	// at a not-yet-flowing stream (which starves and detaches). nil when Spotify
	// is not configured.
	spotifyReady func() bool
	// spotifyCanRecall reports whether a Spotify recall can proceed: go-librespot
	// holds a live session right now OR a reusable credential is persisted (so it
	// can re-auth from it). Gating on a persisted credential ALONE wrongly refused
	// recall on a box with a live-but-never-persisted zeroconf session that played
	// Spotify fine (Patrick, ST10, 2026-06-24). Only when this is false does the
	// handler return the "log this speaker into Spotify first" hint instead of
	// optimistically reporting "playing" and failing silently (#45 Pierre). nil
	// until wired.
	spotifyCanRecall func(ctx context.Context) bool
	// spotifyPremiumRequired reports whether a recall of a key saved under the
	// given account would play under a free/open account and so cannot do the
	// autonomous recall playback (#45). Another account's key the speaker can
	// switch to is not judged by the logged-in account (#1947). nil until
	// wired; the recall handler uses it to return a clear "needs Premium" error.
	// A key whose account cannot stream on (STR) is judged by the account it
	// will play with instead (spotify keyaccount.go); uri is the key's list,
	// because a key holding its account's own Liked Songs never falls back.
	// why goes into the gate's log line and nowhere else.
	spotifyPremiumRequired func(account, uri string) (required bool, why string)

	// phoneLangSeen counts the Accept-Language values the remote page was asked
	// for, so a diagnostic shows what the phones actually claim rather than what
	// we assume they claim. See notePhoneLanguage.
	phoneLangMu   sync.Mutex
	phoneLangSeen map[string]int
	// spotifyExportCred / spotifyImportCred move the go-librespot login between
	// speakers so a user logs into Spotify ONCE and STR copies the credential to
	// the other boxes (#45 root cause: account=""). nil until wired.
	spotifyExportCred func() ([]byte, error)
	spotifyImportCred func(ctx context.Context, data []byte) error
	// spotifyForgetLogins removes every Spotify login from this speaker
	// (DELETE /spotify/credential, #2533). nil until wired.
	spotifyForgetLogins func() (accounts int, engineRestarted bool, err error)
	// spotifyForgetLogin removes one account's login (POST
	// /api/spotify/forget-login, #2584). nil until wired.
	spotifyForgetLogin func(account string) (removed, engineRestarted bool, err error)
	// spotifyCredStore lists and stores every login a speaker holds
	// (SpotifyCredentialStore); nil on an engine without it.
	spotifyCredStore SpotifyCredentialStore
	// margeGroupGet/Set/Clear bridge the marge stereo-pair record so the
	// pairing flow can install the SAME canonical pair document on both
	// members' marges (each box's firmware otherwise re-creates the record
	// from its own point of view and the RIGHT box stores itself as master).
	// The desktop app relays the document to the partner because agent-to-
	// agent HTTP is blocked between series-I boxes. nil until wired.
	margeGroupGet   func() (xmlDoc string, canonical bool, ok bool)
	margeGroupSet   func(xmlDoc string) error
	margeGroupClear func(reason string)
	// stereoVerifyFetch / stereoVerifyTiming are test seams for the
	// both-halves check after a pairing (stereoverify.go). nil = production.
	stereoVerifyFetch  groupFetch
	stereoVerifyTiming *stereoVerifyTiming
	margeGroupRename   func(name string) error
	// margeGroupName returns the stored pair's display name so the phone remote
	// can show a pair under its own name instead of a member box name (#775).
	margeGroupName func() string
	// margeForward registers (or clears) a developer machine the box's cloud
	// conversation is relayed to. nil disables the endpoint. See margelab.go.
	margeForward func(target string) error
	// spotifySetRecalling marks an in-flight recall so ServeOgg drives the new
	// track from its start instead of resuming mid-position. nil when Spotify is
	// not configured.
	spotifySetRecalling func()

	// spotifyHoldKeyRefusal: see SpotifyEngine.HoldKeyRefusal. nil when
	// Spotify is not configured.
	spotifyHoldKeyRefusal func(account, uri string) (release func())
	// spotifySuppressActivate holds go-librespot's auto-repoint (maybeActivate/
	// repointBox) off for the given window. The hardware-skip recovery calls it so
	// the competing #14 auto-attach cannot race the clean slot recall while the box
	// is tearing its UPnP source down. nil when Spotify is not configured.
	spotifySuppressActivate func(time.Duration)
	// spotifyExpectReattach marks the next Ogg re-attach as deliberate (an
	// STR re-push), keeping it out of the engine's storm damping.
	spotifyExpectReattach func(time.Duration)
	// spotifyHoldSpeaker keeps the engine from taking the speaker while an
	// announcement or the game has it. nil when Spotify is not configured.
	spotifyHoldSpeaker func(time.Duration) (release func())
	// clipHolds counts the announcements and game rounds that have the speaker
	// right now (cliphold.go).
	clipHolds atomic.Int32
	// spotifyInfo answers GET /spotify/info with the live Spotify state
	// (ready, measured bitrate, device name) the UI reads to show the real
	// stream bitrate on a Spotify preset tile. nil when not configured.
	spotifyInfo http.HandlerFunc
	// spotifyQuality answers GET/POST /spotify/quality: the engine's
	// preferred streaming bitrate (#728). nil when not configured.
	spotifyQuality http.HandlerFunc
	// spotifyReload restarts the supervised go-librespot so it re-execs from its
	// (just-overwritten) binary path, activating a freshly OTA-delivered engine
	// WITHOUT a box reboot. Called from handleAgentSidecar after the sidecar
	// write; returns whether a running engine was restarted. nil when Spotify is
	// not configured. See Manager.ReloadBinary (#240).
	spotifyReload func() bool
	// spotifyLowDisk reports whether the engine is held back for lack of NAND
	// space (SpotifyEngineSpace); nil when Spotify is not configured.
	spotifyLowDisk func() (bool, int64)
	// spotifyStop stops the supervised go-librespot and waits for it to exit, so
	// the space-pressed OTA write can actually free the engine's NAND blocks before
	// dropping it (a running binary's blocks stay pinned through an unlink). nil
	// when Spotify is not configured. See Manager.StopEngine (#119).
	spotifyStop func() bool
	// wifiSignalFn returns the latest Wi-Fi signal class observed on the
	// gabbo WebSocket (set from cmd/agent's boxws client). Used to fill
	// the signal for BCO boxes, whose /networkInfo reports none.
	wifiSignalFn func() string

	// boxNameFn returns the box display name and model the agent currently
	// knows (from its mDNS announcer cache). Exposed through the version
	// endpoint so the desktop app can read a flashed speaker's name straight
	// from the running agent, instead of falling back to "str-<ip>" whenever
	// the cross-LAN /info probe is slow right after an OTA restart (#108).
	// nil until wired by cmd/agent.
	boxNameFn func() (name, model string)
	// nameSink hears every name the speaker is known to store, so the Spotify
	// entry follows a rename (Ideas #2894). nil without the engine.
	nameSink func(name string)

	// speakerName tracks whether the speaker's stored name breaks the
	// firmware's UPnP renderer (speakername.go, #1582). Zero value is ready.
	speakerName speakerNameHealth

	// nativePresetLocator decides whether a preset can be stored as a native
	// LOCAL_INTERNET_RADIO station (returning its orion location) instead of a
	// UPnP stream that the box refuses to activate on its own. nil until wired
	// by cmd/agent, and nil on the desktop side, where "" keeps the UPnP form.
	nativePresetLocator func(name, streamURL, art string) string

	// now_playing micro-cache. The Bose firmware app (:8090) on BCO
	// speakers cannot sustain a high request rate, so /api/status caches
	// the last good now_playing body for statusCacheTTL and serves repeat
	// polls from it. This caps how often the box itself is hit no matter
	// how fast or how many clients poll: defense in depth behind the
	// desktop app's adaptive poll cadence.
	statusMu   sync.Mutex
	statusBody []byte
	statusCode int
	statusAt   time.Time
	// statusStaleWarned dedupes the "serving a stale status" WARN so a box
	// that stays unreachable logs once per outage, not once per client poll.
	// Guarded by statusMu; reset whenever a fresh body is cached.
	statusStaleWarned bool

	// indexPages caches the phone remote page rendered per speaker name
	// (plain and gzip bytes plus their ETags), see handleIndex.
	indexPages indexPageCache

	// boxCmdMu serializes state-changing commands sent to the speaker
	// (play, volume, pause, stop, source, bass). The Bose firmware's tiny
	// HTTP/UPnP server mishandles concurrent commands: a volume PUT landing
	// during the wake+play of a station made the play itself fail (reported
	// live: rapid volume slides right before a preset press killed the
	// start). Serializing the writes makes a volume wait for the play to
	// finish instead of colliding with it. Reads (now_playing/info) are not
	// gated; they have their own micro-cache.
	boxCmdMu sync.Mutex

	// wlanMu serializes the background Wi-Fi change so two PUT /api/box/wlan
	// requests cannot run applyWLANChange concurrently and interleave their
	// writes to wlan-creds / wpa_supplicant.conf.
	wlanMu sync.Mutex
	// presetCopyMu keeps one phone-driven preset copy at a time (presetcopy.go).
	presetCopyMu sync.Mutex
	// Test seams of PUT /api/box/wlan, nil in production: which Wi-Fi stack
	// the chassis has (detectWlanMechanism), whether the supplicant is
	// associated to a network (wpaAssociatedTo), and the background switch
	// itself (applyWLANChange).
	wlanMechFn       func() (iface, mech string)
	wlanAssociatedFn func(iface, ssid string) bool
	wlanApplyFn      func(iface, mech, ssid, password string, hidden, forgetOthers bool)
	// wlanCopyFactsFn stands in for what PUT /api/box/wlan/copy reads off the
	// speaker (wlancopy.go), nil in production.
	wlanCopyFactsFn func() wlanCopyFacts

	// boxNowReadFn is THE test seam for "what does this speaker play right
	// now": every own-box now_playing read in this package goes through
	// readBoxNow (boxread.go), which calls this when set. nil = the real
	// :8090 read via boxapi. Tests script it with scriptNowPlaying.
	boxNowReadFn func(ctx context.Context) (*boxapi.NowPlaying, error)
	// Quiet-wake seams: the state read and the STOP a quiet wake sends, and
	// the pause before the second read in WakeSilentlyForPlay. nil / zero =
	// production (quietWakeNowPlaying, quietWakeStop, wakeForPlayRetry).
	quietWakeNowPlayingFn func(ctx context.Context, host string) nowPlayingSnapshot
	quietWakeStopFn       func(ctx context.Context, host string) error
	// quietWakeWakeFn is the standby wake of a quiet wake (quietWakeWake);
	// nil = boxcli.WakeAndWait, or WakeAndWaitRequested when joinFollows.
	quietWakeWakeFn      func(ctx context.Context, joinFollows bool) error
	wakeForPlayReadRetry time.Duration
	// wokenStop is set when a quiet wake left the speaker paused instead of
	// stopped (a Pandora station, #1629); /api/status then reports it stopped.
	wokenStop wokenStop
	// Woken-stop seams (wokenstop.go): how a master check or the fallback
	// reads after a zone join are run, and the read of the master agent's
	// /api/status. nil = production (a goroutine, peerAgentStatus).
	wokenRunFn        func(func())
	peerAgentStatusFn func(ctx context.Context, ip string) []byte
	// New-play wake seams (newplaywake.go): the standby wake, the level read,
	// the level write and the stream proxy gate. nil = production
	// (boxcli.WakeAndWait, boxapi, s.streamProxy). ownLevelSetFn is also what
	// setVolumeOnFirstLife writes through.
	newPlayWakeFn func(ctx context.Context) error
	// plainWakeFn seams the plain standby wake of ensureBoxReady, the one that
	// does not mute. nil = production (boxcli.WakeAndWait).
	plainWakeFn     func(ctx context.Context) error
	ownVolumeFn     func(ctx context.Context) (boxapi.Volume, error)
	ownLevelSetFn   func(ctx context.Context, vol int) error
	newPlayGateFn   newPlayGater
	newPlayRestoreT *newPlayRestoreTiming
	// newPlayLevel follows the level around a muted wake for a new play.
	newPlayLevel newPlayLevelState
	// nativeGuard watches for the speaker's own Bose Spotify grabbing the
	// speaker back right after a key press (nativespotifyguard.go).
	nativeGuard nativeSpotifyGuard
	// Test seams for nativespotifyguard.go: the PAUSE key and the replay of a
	// key's preset. nil = the real speaker and PlaySlotForKey.
	nativePauseKeyFn func(ctx context.Context) error
	nativeReplayFn   func(ctx context.Context, slot int) error
	// boxMute is the speaker's mute flag as its own frames last reported it,
	// handed to the phone remote on /api/status (mute.go, #1748).
	boxMute boxMuteState
	// battery is the Portable's battery as last read (battery.go).
	battery batteryState
	// faults are the speaker faults STR is certain of (speakerfaults.go).
	faults speakerFaults
	// keyOutcomes are the last background outcomes of Spotify key presses,
	// per slot (keyoutcome.go, #2318).
	keyOutcomes keyOutcomes
	// groupAudio is the evidence of the group-audio fault (groupaudiofault.go).
	groupAudio groupAudioState
	// bootStuck is the evidence of the bose-not-started fault (bootstuck.go).
	bootStuck bootStuckState
	// holdSaveTestFn is the agent's test-only switch that lets keys sent over
	// :8090/key count for the hold-to-save (POST /api/debug/hold-save-test).
	holdSaveTestFn func(on bool, d time.Duration) time.Time
	// nativeStopFn seams the speaker's own STOP key that ends a native
	// station before a UPnP push (stopNativeStation), for the tests.
	nativeStopFn func(context.Context) bool
	// nativeResumeFn seams the speaker's own PLAY key that brings the native
	// station back after a handover the speaker refused, for the tests.
	nativeResumeFn func(context.Context) bool
	// ownBoxKeyFn seams ownBoxKey, stopFollowTiming and stopFollowFollowerFn
	// the watch after a stop or pause (stopfollow.go), for the tests.
	ownBoxKeyFn          func(ctx context.Context, key string) error
	stopFollowTiming     *stopFollowTiming
	stopFollowFollowerFn func() (bool, string)
	// ownKeyHook tells the gabbo classifier that STR itself is about to press
	// a key on the speaker (boxws.NoteOwnKeyPress), so the userActivityUpdate
	// the firmware answers with is not read as a person (#1394).
	ownKeyHook func()
	// ownKeyEchoHook marks STR's other key presses on its own speaker (UI
	// transport keys, mute, the quiet wake's STOP) as STR's echo for the
	// thumb heuristic only (boxws.NoteOwnKeyEcho).
	ownKeyEchoHook func()
	// selectFn seams the speaker's own /select (postSelect), for the tests.
	// It gets the ContentItem body. nil = the real :8090 call.
	selectFn func(ctx context.Context, body string) error
	// boxSettingsFn seams the settings read the Input switch checks a source
	// against (contentItemForSource), and sourceSelectFn that switch's own
	// /select, which answers the status and body of the speaker's reply. For
	// the tests; nil = the real :8090 calls.
	boxSettingsFn  func(ctx context.Context) (boxapi.Settings, error)
	sourceSelectFn func(ctx context.Context, body string) (int, []byte, error)
	// ownPresetWriteFn reports whether STR wrote a preset key on the speaker
	// a moment ago (startvolume.go). nil = the box-write ledger.
	ownPresetWriteFn func() bool
	// speakerSourcesFn seams the speaker's GET :8090/sources the native
	// service items read (speakerNativeItem), for the tests. nil = the real
	// call, which needs a box host.
	speakerSourcesFn func(ctx context.Context) ([]byte, error)
	// announceVolumeFn and announceSetVolumeFn seam the volume read and the
	// volume write of an announcement (announce.go), for the tests. nil =
	// the real box. The now_playing read goes through boxNowReadFn.
	announceVolumeFn    func(ctx context.Context) int
	announceSetVolumeFn func(ctx context.Context, vol int) error
	// ownSelectionFn seams "is this preset frame the echo of STR's own
	// command" (NoteKeyPress), for the tests. nil = boxwrites.
	ownSelectionFn func(slot int) bool
	// announcePowerFn sends the power toggle that puts a speaker woken for an
	// announcement back to standby; nil = the TAP CLI.
	announcePowerFn func(ctx context.Context) error
	// announceWakeFn seams the wake before an announcement; nil = the TAP CLI.
	announceWakeFn func(ctx context.Context) error
	// announcePushFn replaces the push of a group announcement's clip to
	// another speaker's agent (announce_group.go), for the tests. nil = the
	// real POST /api/announce/clip on either agent port.
	announcePushFn func(ctx context.Context, ip string, clip announceClip, group bool) announcePushResult
	// announcePeerHTTP replaces announcePeerClient, for the tests; nil = production.
	announcePeerHTTP *http.Client
	// announceTiming is the announcement clock; nil = production (see
	// announceTimes).
	announceTiming *announceTiming
	// deferred holds a resume waiting for the user to switch the box on; STR
	// never powers a speaker on by itself (#487). Guarded by deferredMu.
	deferredMu sync.Mutex
	deferred   *deferredResume
	// deferredDrops counts dropDeferredResume, so a resume that was taken is
	// not put back after the user switched the speaker off.
	deferredDrops uint64
	// deferredEnteredAt is when the bus last reported the speaker going to
	// standby, deferredStirredAt the last source change. Guarded by deferredMu.
	deferredEnteredAt, deferredStirredAt time.Time
	// resumedAt is when the power-on resume or the reconnect recovery last
	// started the station, so that only one of them does per wake. In memory
	// only: the clock jumps after a power cut, and a saved stamp would not
	// survive that. Guarded by boxCmdMu.
	resumedAt time.Time
	// deferredTimes is the clock of the push; nil = production.
	deferredTimes *deferredTiming
	// standbyTransport carries boxStandby's request; nil = the default one.
	standbyTransport http.RoundTripper

	// trackLens remembers the lengths of the library files played directly, so
	// a key saved or recalled without a stored length can still end on time
	// (#978). See librarykey.go.
	trackLens trackLengths
	// lengthHints holds estimated lengths of upcoming queue tracks that were
	// too uncertain to hand to the box as a length (an MP3 bitrate x size
	// guess). The queue watcher only uses them to confirm an end sooner. See
	// queueprearm.go.
	lengthHints trackLengths
	// prearmProbeFn overrides the MP3 length read of prearmNextLength for
	// tests. nil means the real range reads against the media server.
	prearmProbeFn func(ctx context.Context, url string) (d time.Duration, exact bool)
	// fileProbes caches, per URL, whether a custom URL preset is a finite
	// file the speaker can be handed directly (#830). See customfile.go.
	fileProbes fileProbes
	// fileLens caches, per URL, the size and length last read from a file a
	// key plays directly, so a press reads the length again only when the
	// file changed. See keyRecallLength in librarykey.go.
	fileLens fileLengths
	// keyLengthClientFn overrides the HTTP client of that check for tests.
	// nil means defaultKeyLengthClient; a nil client skips the check.
	keyLengthClientFn func() *http.Client
	// fileServeProbes caches, per URL, how a media server serves a library
	// file: with a length (handed over directly) or without one (played
	// through the agent's file relay, #2563). See filerelay.go.
	fileServeProbes fileServeProbes
	// fileServeClientFn overrides the HTTP client of that probe for tests.
	// nil means defaultFileServeProbeClient; a nil client skips the probe.
	fileServeClientFn func() *http.Client
	// listedSizes remembers the res@size of every track URL this agent
	// listed, for a play whose client sends no size (filerelay.go).
	listedSizes listedSizeCache
	// fileRelays are the files the relay may serve, by token; relayNoJump
	// the relayed files whose server serves no byte ranges (filerelay.go).
	fileRelays  fileRelayTable
	relayNoJump urlSet
	// relaySizeWrong holds the relayed files whose server sent another
	// number of bytes than the size the relay promised.
	relaySizeWrong urlSet

	// play is the stream STR last told the box to play and the bookkeeping
	// that travels with it: recall generation, re-push latch, stuck-buffer
	// rescue stamp, auto-resume guard, live ICY title, display-push debounce.
	// See playsession.go; it has its own mutex.
	play playSession
	// stuckBufWait overrides the rescue's two waits for tests (0 = real).
	stuckBufWait time.Duration
	// playStateDetailFn overrides boxPlayStateDetail for tests. nil = the
	// real :8090 probe (or playStateFn when only that one is set).
	playStateDetailFn func() (standby, busy, buffering bool)
	// playStatusLog is the speaker's recent play states as its own bus
	// reported them, so a recovery can tell whether the speaker ever played
	// a Spotify start it dropped (spotify_unheard.go). Own mutex.
	playStatusLog boxPlayStatusLog
	// pairWait is the early signal of a stereo pair or group master that
	// waits for its partner on a Spotify start (spotify_pair_wait.go). Own
	// mutex. pairMasterFn overrides the role check for tests (nil = the
	// zone reads).
	pairWait     pairWaitState
	pairMasterFn func() (master bool, why string)
	// pairWaitRescueTest turns the early rescue on for a test server; the
	// production switch is the pairWaitRescue constant.
	pairWaitRescueTest bool
	// spotifyLastAttach (SpotifyAttachClock) is when the speaker last
	// attached the Spotify stream and whether it still holds it.
	spotifyLastAttach func() (at time.Time, attached bool)
	// lastPlayPath is the NAND file the last-played stream is persisted to, so
	// the power-on resume survives an agent restart across a long/overnight
	// standby (in-RAM only lost the station and the box fell back to its native
	// "Preset not assigned", #119 Klaus). Empty disables persistence (tests).
	lastPlayPath string
	// postOTAResumeSuppressUntil arms the post-OTA resume suppression: set once
	// in New() by consumeOTARebootMarker() when the last reboot was our own
	// maintenance OTA, read-only afterwards (no lock). See resume_standby.go.
	postOTAResumeSuppressUntil time.Time

	// mirrorSkips remembers, per zone member, why the last mirror reconcile
	// tick skipped it, so the skip is logged at INFO only on a state change
	// (#342). Touched only by the single reconcile goroutine — no lock.
	mirrorSkips map[string]string

	// mirrorKick asks the reconcile goroutine for an out-of-turn round right
	// after a fresh play, so a group re-forms in seconds instead of on the next
	// 5-minute tick. Capacity 1 and non-blocking sends: several plays in quick
	// succession collapse into one round. Going through the SAME goroutine is
	// deliberate — it keeps mirrorSkips lock-free and makes two mirror pushes
	// at once impossible.
	mirrorKick chan struct{}
	// mirrorKickPending is true between scheduling a kick and sending it, so a
	// burst of plays produces one reconcile rather than one per play.
	mirrorKickPending atomic.Bool
	// groupFormHushUntil suppresses the play-triggered group re-form until this
	// instant (unix nanos, 0 = not hushed). The alarm arms it: an alarm is per
	// speaker and must not wake the rest of the house. See hushGroupForm in
	// zones_default_group.go.
	groupFormHushUntil atomic.Int64
	// clipKick holds the play-triggered re-form while an announcement or the
	// game has a speaker that was not playing (clipkick.go).
	clipKick clipKick
	// defaultFormRound counts the play-triggered rounds (putWokenMembersBack).
	defaultFormRound atomic.Uint64
	// defaultFormMu/lastDefaultFormAt rate-limit the play-triggered re-form of
	// the persisted default group (zones_default_group.go), so preset zapping
	// does not drive the firmware with back-to-back setZone rounds.
	defaultFormMu     sync.Mutex
	lastDefaultFormAt time.Time
	// zoneLossMu guards the firmware-dissolve bookkeeping the tick reads to
	// take a just-rebooted member back into a permanent group whose zone died
	// with it (reformAfterMemberReboot): when the speaker last reported its
	// zone gone, and when that path last drove a setZone.
	zoneLossMu            sync.Mutex
	zoneDissolvedAt       time.Time
	zoneLossRejoinTriedAt time.Time
	// memberStartedKick asks the reconcile goroutine for one tick-style round
	// when a stored member's agent reports that it just started
	// (zones_member_started.go). Capacity 1 and non-blocking sends, like
	// mirrorKick.
	memberStartedKick chan struct{}
	// memberStartedAt is when each address last sent a start notice that
	// asked for a round (zones_member_started.go). Guarded by zoneLossMu.
	memberStartedAt map[string]time.Time
	// memberSwitchedOffAt is when each address was switched off during a wake
	// for the permanent group (memberStaysOff). Guarded by zoneLossMu.
	memberSwitchedOffAt map[string]time.Time
	// playEdgeKickPending is mirrorKickPending for the native permanent
	// group's kick from the firmware's own play edge (KickDefaultGroup), which
	// waits less than the app's kick (zoneTiming.playEdgeKickDelay).
	playEdgeKickPending atomic.Bool
	// masterKey is the newest remote press the main speaker of this speaker's
	// permanent group reported here (groupremotekey.go).
	masterKeyMu sync.Mutex
	masterKey   masterKeyNote

	// wedge tracks the "box accepts transport pushes but never plays" state
	// that only a power-cycle clears; streamActivityFn (the stream proxy's
	// LastActivity) tells it apart from a failing station. See wedge.go.
	wedge            wedgeState
	streamActivityFn func() (lastFetch, lastFailure time.Time)
	// boxPlayFailureFn reports whether the firmware logged a playback failure
	// of its own (BAD_URL, no first frame, no decoded data, ...) within the
	// last d, and whether its log is being read at all. A library track the
	// speaker dropped WITHOUT such a line was never tried: that is the
	// speaker refusing STR's push, not a file it cannot decode (#1634). nil
	// when the agent has no log reader. See singletrackrefusal.go.
	boxPlayFailureFn func(d time.Duration) (failed, logLive bool)

	// lastStationResolve is when the box last resolved a native station
	// through the LIR/orion descriptor endpoints (unix nanos, 0 = never). The
	// agent's first-press rescue reads it to tell a press the firmware never
	// acted on from one whose station was already on its way. See
	// LastStationResolve.
	lastStationResolve atomic.Int64

	// refusal tracks the silent variant of the not-logged-in refusal family:
	// recalls that exhaust while the box drops its source to STANDBY on its
	// own, without ever sending a 1036. See wedge.go / RecallRefusal.
	refusal refusalState

	// loginErr tracks the last time the box rejected a source as not-logged-in
	// (errorUpdate 1036), so verifyRecall stands its retry down while a forced
	// re-login runs instead of thrashing the box. See wedge.go / NoteBoxLoginError.
	loginErr loginErrState

	// boxSetup counts the firmware's own setup episodes, so the desktop app can
	// say "the speaker was finishing its own setup" for a window it could not
	// see at all. See boxsetup.go.
	boxSetup boxSetupState

	// lastUserStop is when the user last DELIBERATELY stopped playback, so the
	// auto-re-push does not fight a wanted stop (v0.7.0: a single Stop
	// did not hold because the proxy disconnect that a stop causes looks
	// identical to a box-side drop). Set from the STR Stop/Pause endpoints
	// (definite intent) and from a gabbo STOP_STATE frame (the physical
	// remote / box button). maybeRePush suppresses a resume within
	// userStopWindow of this.
	lastUserStopMu sync.Mutex
	lastUserStop   time.Time

	// slotPressAt is when a preset recall last ARRIVED at playSlot (monotonic),
	// before its gate checks and its wake. The recall generation only moves
	// once a press has pushed its stream, a second or more later, so a recall
	// giving up in that gap took the newer press for nothing newer and
	// stopped the speaker under it (#2300). See spotifynosession.go.
	slotPressAt atomic.Pointer[time.Time]
	// requestedPlayAt is when a play last arrived from outside the speaker
	// (the app, the phone page, Home Assistant, an alarm, the second row of
	// a double press), stamped before it waits for boxCmdMu. Unlike
	// NoteUserPlay it is never set by a preset frame from the speaker, which
	// the firmware's own power-on resume sends too, nor by STR's own
	// recoveries going through playSlot. See requestedplay.go.
	requestedPlayAt atomic.Pointer[time.Time]
	// playWaitingAt is when a play that may still be refused began to wait for
	// boxCmdMu. See requestedplay.go.
	playWaitingAt atomic.Pointer[time.Time]

	// lastExplicitStop is the narrower signal: a stop or pause that came in as a
	// REQUEST (the app, the phone remote, a webhook), never the box's own
	// STOP_STATE. The two must be told apart, because a speaker that collapses
	// while resuming emits a STOP_STATE on the way down, and lastUserStop
	// therefore says "the user stopped this" exactly when the user did not. Any
	// recovery that reads lastUserStop as intent stands down at the moment it is
	// needed, which is how the paused library track stayed silent (2026-08-11).
	lastExplicitStopMu sync.Mutex
	lastExplicitStop   time.Time

	// pausePos is how far into the track the speaker was when the user paused,
	// read before the pause is issued. It is what lets a resume that has to
	// re-push the file continue where the listener stopped instead of starting
	// the track over. Zero for radio and for anything the box reports no
	// position for.
	pausePosMu sync.Mutex
	pausePos   time.Duration
	// pausePosFromLog says pausePos came from the speaker's syslog play
	// clock (audioPathOffsetFn) rather than from GetPositionInfo, which may
	// stand on an older pause after a resume the speaker did by itself (#830,
	// not measured, see resumefile.go). A resume then trusts it over RelTime.
	pausePosFromLog bool
	// pauseReqAt is when the app last asked for a pause. The lone-file end
	// watch reads it to tell a pause (keep watching, the track continues
	// later) from a stop (end the watch). See resumefile.go.
	pauseReqAt time.Time
	// pausedNote is what the app last paused (notePausedItem), guarded by
	// pausePosMu. A resume falls back on it when the speaker no longer names
	// an item of its own. See resume_veto.go (#2253).
	pausedNote pausedItem

	// activeFile is the lone finite file the end watch is following, and
	// fileRestartUntil the quiet window while STR restarts it at its paused
	// position. See resumefile.go (#830).
	activeFileMu     sync.Mutex
	activeFile       *activeDirectFile
	fileRestartUntil time.Time

	// userSeek is the listener's last jump inside the playing file, which the
	// two end watches pick up (seek.go, own mutex).
	userSeek userSeekState
	// seekBlocked is the media servers that failed a jump; their tracks are
	// not seekable for the agent's lifetime (seekfail.go, own mutex).
	seekBlocked unseekableHosts
	// boxErrLast is the speaker's newest <errorUpdate>, for the log line of a
	// failed jump (seekfail.go).
	boxErrMu   sync.Mutex
	boxErrLast boxErrorNote

	// standbyStop is the power-off bookkeeping: the #197 standby-bounce
	// stamps and rate limits, the last user play and the spontaneous-off
	// recovery single-flight (standbystopstate.go, own mutex).
	standbyStop standbyStopState
	// userActivityFn reports when the box last emitted a userActivityUpdate
	// frame (a physical key press, box or IR remote); zero = none seen. Wired to
	// boxws.LastUserActivity. HandleEnterStandby uses it to recognise the
	// firmware spontaneously powering off STR's UPnP source with no user input
	// (#419). nil or all-zero (a firmware that never sends the frame) falls back
	// to the conservative power-off handling.
	userActivityFn func() time.Time
	// lastUserCommand is when the last request arrived that asked something
	// of the speaker (lastaction.go).
	lastUserCommand atomic.Pointer[time.Time]

	// Alarm snooze seams (alarmsnooze.go): nil means production, the tests
	// set a faster clock and box-free implementations on their own server.
	snoozeTiming       *snoozeTiming
	alarmLiveStateFn   func(ctx context.Context) (source string, playing bool)
	alarmSilenceFn     func(ctx context.Context)
	alarmKeyActivityFn func() time.Time
	showSnoozeNoticeFn func(until string)
	// Alarm scheduler seams (alarms.go): nil means production, the tests set
	// a faster clock and box-free wake, recall and playing checks on their own
	// server (see alarmTimes, alarmWakeBox, alarmRecallSlot, alarmPlayingCheck).
	alarmTiming         *alarmTiming
	alarmWakeBoxFn      func(ctx context.Context, vol int)
	alarmRecallSlotFn   func(ctx context.Context, slot int) int
	alarmPlayingCheckFn func(slot int, since time.Time) bool
	// alarmAlreadyPlayingFn replaces the stream proxy's "this key is playing
	// right now" in tests; nil means the proxy.
	alarmAlreadyPlayingFn func(slot int) bool

	// storm1036Fn reports whether the box is currently rejecting essentially
	// every recall (1036), how many rejections are in the window and since
	// when. Wired to boxws.Storm1036. Surfaced on the version envelope so the
	// desktop app and the phone remote can offer a SOFT reboot: the remedy
	// users reach for on their own, pulling the plug, resets the box clock and
	// poisons the next boot, while a soft reboot clears the state (#419
	// Finding 4). nil = not wired (no storm reported).
	storm1036Fn func() (bool, int, time.Time)
	// heldRefusalFn reports the last hold-to-store gesture STR had no preset
	// form for: when, which slot, and what the box was playing. A long press
	// while Spotify runs is the common one, and until now it left no trace the
	// owner could see, so the key simply snapped back.
	heldRefusalFn func() (HeldRefusal, bool)
	// weakWifi is the "playback dropped out while the Wi-Fi signal was weak"
	// marker (weakwifidropout.go). Zero value ready.
	weakWifi weakWifiDropout
	// wifiQ is the history of the firmware's once-a-minute Wi-Fi readings,
	// each with what the speaker was doing then (wifiquality.go). Zero value
	// ready.
	wifiQ wifiQuality

	// The last Wi-Fi reading per speaker for GET /api/wifi (wifipeers.go):
	// wifiPeersMu guards the map, wifiPeersFlight lets one round of reads run
	// at a time. wifiDocFn replaces the HTTP read of one document in tests.
	wifiPeersMu     sync.Mutex
	wifiPeersFlight sync.Mutex
	wifiPeers       map[string]wifiPeerReading
	wifiDocFn       func(ctx context.Context, url string) ([]byte, error)
	// heldRefusalClearFn forgets that refusal once the slot it names has been
	// stored or deleted through the app, so the banner does not outlive the
	// save that fixed it (#1217). nil = not wired.
	heldRefusalClearFn func(slot int)
	// startVolumePath overrides the NAND file holding the per-box start
	// level, so a test can point it at a temp tree.
	startVolumePath string

	// balanceWriteFn sends a stereo-balance write on the box WebSocket (see
	// SetBalanceWriteFn). nil means no socket is available, and the balance
	// endpoint then reports itself as not settable instead of failing a write.
	balanceWriteFn func(deviceID string, target int) error

	// suppress1036Fn stands the 1036 storm COUNTER down until the given time.
	// Wired to boxws.Suppress1036Until. Used where STR itself provokes the
	// rejection it would otherwise count as a symptom (a zone teardown kills
	// every member's in-flight UPnP session). nil = not wired; every rejection
	// counts, which is the pre-existing behaviour.
	suppress1036Fn func(time.Time)

	// ownTransportCmdFn reports when STR itself last issued a transport-
	// mutating SOAP command; zero = never. Wired to
	// boxws.LastOwnTransportCommand. HandleEnterStandby uses it to excuse a
	// source flip that answers STR's own push. nil-safe.
	ownTransportCmdFn func() time.Time

	// playStateFn overrides boxPlayState for tests. nil = the real :8090 probe.
	playStateFn func() (standby, busy bool)
	// Resume and start volume test knobs; nil = production (see resumeTimes,
	// startVolumeTimes, resumeReadNowPlaying and resumeRepair).
	resumeTiming           *resumeTiming
	startVolumeTiming      *startVolumeTiming
	resumeReadNowPlayingFn func(ctx context.Context, host string) nowPlayingSnapshot
	resumeRepairFn         func(ctx context.Context)
	// resumeNetProbeFn is the network readiness check of the automatic
	// resumes (resumenet.go); nil = defaultResumeNetProbe.
	resumeNetProbeFn resumeNetProbeFunc
	// File resume, native handover, native account removal, exhausted recall
	// and upload hush seams; nil = production (see fileResumeTimes,
	// nativeHandoverTimes, nativeRemoveTimes, exhaustedStandbySend,
	// hushReadNowPlaying and hushStop).
	fileResumeTiming       *fileResumeTiming
	nativeHandoverTiming   *nativeHandoverTiming
	nativeRemoveTiming     *nativeRemoveTiming
	exhaustedStandbySendFn func(ctx context.Context, host string) error
	hushReadNowPlayingFn   func(ctx context.Context, host string) nowPlayingSnapshot
	hushStopFn             func(ctx context.Context) error
	// Carrying on after an agent update (resume_update.go): the in-memory
	// state, the engine transfers under way, and the marker path, clock and
	// effects the tests replace (empty / nil = production).
	updResume          updateResumeState
	engineUploads      atomic.Int32
	updateResumePath   string
	updateResumeTiming *updateResumeTiming
	updateResumeFx     *updateResumeFx
	// nativeRemoveMu guards nativeRemoveFlights, the account removal running
	// per service (usservices.go). A DELETE that arrives while one runs
	// waits for it and gets its answer instead of sending a second removal.
	nativeRemoveMu      sync.Mutex
	nativeRemoveFlights map[string]*nativeRemoveFlight
	// setVolumeFn overrides the start-volume write for tests. nil = the box.
	setVolumeFn func(ctx context.Context, vol int) error
	// startVolumeMu guards startVolumeAt, when the start level was last
	// scheduled, so one power-on sets it once however many paths notice it.
	startVolumeMu sync.Mutex
	startVolumeAt time.Time
	// startVolumeWatching is set while a power-on watch runs, and
	// startVolumeKick is how the gabbo source edges make it look at once
	// (startvolume.go). Guarded by startVolumeMu.
	startVolumeWatching bool
	startVolumeKick     chan struct{}
	// startVolumeEdgeAt is when the box ws last reported the speaker leaving
	// standby, the moment a power-on's sinceWakeMs counts from. Guarded by
	// startVolumeMu.
	startVolumeEdgeAt time.Time
	// startVolumeEdgeTo is the source of that edge: a console waking into
	// its TV input gets no start level (startVolumeConsoleWake). Guarded by
	// startVolumeMu.
	startVolumeEdgeTo string
	// updateLevel is the level the desktop app handed over after an STR
	// update restarted this speaker while it was in standby, for the next
	// power-on to set (updatelevel.go); updateLevelSet whether there is one.
	// Guarded by startVolumeMu.
	updateLevel    int
	updateLevelSet bool
	// maxVolumePath overrides the NAND file holding the per-box ceiling, so a
	// test can point it at a temp tree (maxvolume.go).
	maxVolumePath string
	// maxVolumeMu guards the turn-down loop: maxVolumeBusy while a write is in
	// flight, maxVolumeLast the newest level the speaker reported.
	maxVolumeMu      sync.Mutex
	maxVolumeBusy    bool
	maxVolumeLast    int
	maxVolumeRecheck time.Duration // 0 = maxVolumeRecheck; tests shrink it
	// wokenLevelTurn makes the turn-down's writes and the restore of a muted
	// wake (restoreWokenLevel) take turns. Taken before maxVolumeMu.
	wokenLevelTurn turnLock

	// nowPlayingFn overrides pollNowPlaying for tests. The end detection is a
	// state machine over what the box reports, so it is only testable if the
	// reports can be scripted.
	nowPlayingFn func() (status string, pos, total time.Duration, standby bool)
	// nowPlayingSourceFn scripts the now_playing source attribute next to
	// nowPlayingFn. nil means "", which the queue watcher reads as unknown,
	// never as another source.
	nowPlayingSourceFn func() string
	// nowPlayingLocationFn scripts the now_playing ContentItem location next
	// to nowPlayingFn. nil means "", which the single-track end watch reads as
	// unknown, never as another file.
	nowPlayingLocationFn func() string
	// nowPlayingTornDownFn scripts the torn-down verdict (INVALID_SOURCE)
	// next to nowPlayingFn. nil means never torn down.
	nowPlayingTornDownFn func() bool
	// relPositionFn scripts the renderer's own position (GetPositionInfo
	// RelTime) that confirms a frozen file resume before it is repaired
	// (resumefile.go). nil reads the renderer.
	relPositionFn func() (time.Duration, bool)
	// audioPathOffsetFn is the speaker's own play clock from its syslog
	// (boxlog.Reader.AudioPathOffset: seconds into the track and when the line
	// was read), and staleURLIDSinceFn the frozen resume's syslog signature
	// (boxlog.Reader.StaleURLIDSince). Both tell a resume the speaker did by
	// itself from the real freeze (resumefile.go). nil, as in tests and on a
	// host without the reader, falls back to the renderer's position alone.
	audioPathOffsetFn func() (int, time.Time, bool)
	staleURLIDSinceFn func(time.Time) bool
	// stalePlayRunFn is the audio path's once-a-second PLAYING status under a
	// stale URL id (boxlog.Reader.StalePlayRun): how long the speaker has
	// played on while RelTime and the offset stood still, which is where a
	// restart of that resume continues (resumefile.go). nil restarts at the
	// paused position, as before.
	stalePlayRunFn func() (first, last time.Time, lines int, stalled bool)
	// queueInZoneFn overrides the queue watcher's zone check for tests (the real
	// one, boxInZone, reads the persisted zone document and the speaker's
	// /getZone).
	queueInZoneFn func() bool
	queueTiming   *queueTiming // nil = productionQueueTiming; tests install a faster clock
	// The sleep timer seams: the box reads and writes fireSleep makes, and
	// the countdown push to the group members. The two box calls reach the
	// firmware on a fixed port (:8090), so a test server on a random port can
	// never be reached through them: without these, every test would silently
	// take the "cannot read it, stand down" path and prove nothing about the
	// decision it claims to test. A test installs them on its own Server. nil
	// means production (see sleepReadSource, sleepStandby, goSleepPush and
	// sleepPushPeer).
	sleepReadSourceFn func(ctx context.Context, host string) string
	sleepStandbyFn    func(ctx context.Context, host string) error
	goSleepPushFn     func(f func())
	sleepPushPeerFn   func(ctx context.Context, ip string, msg sleepPeerMsg) error
	// The fade-out before the switch-off (sleepfade.go): the level read and
	// write on this speaker and the group members, and how often the restore
	// after the switch-off looks for standby (0 = a second).
	sleepVolumeFn    func(ctx context.Context, host string) (int, error)
	sleepSetVolumeFn func(ctx context.Context, host string, level int) error
	sleepFadePoll    time.Duration
	// The bass key seams (basskey.go): the speaker's bass read and write, and
	// the panel notice. Same reason as above, the real calls reach the
	// firmware on its fixed port. nil means production.
	bassReadFn       func(ctx context.Context) (boxapi.Bass, error)
	bassWriteFn      func(ctx context.Context, v int) error
	showBassNoticeFn func(level, lo, hi int)
	// radioStepPlayFn replaces the recall a radio step makes (radiostep.go),
	// and playModeShowFn the panel notice of the shuffle and repeat keys
	// (playmodekey.go). nil means production.
	radioStepPlayFn func(ctx context.Context, slot int) error
	playModeShowFn  func(n oled.Notice)
	// groupFollowerFn replaces the zone read that tells whether this speaker
	// follows a group (zonePushWouldFightGroup), and traceSkipWait how long a
	// traced Next/Prev waits for its gabbo frame (traceskip.go). Zero values
	// mean production.
	groupFollowerFn func() (bool, string)
	traceSkipWait   time.Duration
	// skipRecoverWaits replaces the two looks of a skip's recovery
	// (spotifyRecoverAfterSkip, 5 s and 4 s). Zero means production.
	skipRecoverWaits [2]time.Duration

	// resumeOnPowerOnPath persists the per-box opt-out for "resume the last
	// station when the speaker is switched on" (default on; file absent or "1").
	// Empty falls back to defaultResumeOnPowerOnPath.
	resumeOnPowerOnPath string
	// folderKeysFromTopPath persists the per-box switch that starts every
	// folder key at track 1 (default off, folderkeysfromtop.go). Empty falls
	// back to defaultFolderKeysFromTopPath.
	folderKeysFromTopPath string

	// playModePath persists the sticky queue play mode (shuffle/repeat), see
	// playmode.go. Empty falls back to defaultPlayModePath.
	playModePath string

	// displayTrackPath persists the per-box "show the live radio track on the
	// speaker's display" setting. Absent means on where STR draws on the panel
	// itself and off elsewhere: there, pushing the ICY title re-issues
	// SetAVTransportURI, which makes the box re-buffer (a brief audio gap on
	// each track change, verified on a Portable), so it stays off unless the
	// user turns it on. Empty falls back to defaultDisplayTrackPath.
	displayTrackPath string
	ledPath          string
	// trackPanel draws the track on the speaker's own panel where STR can
	// (displaytrack_panel.go); nil means the real one (internal/oled). Tests
	// swap it.
	trackPanel trackPanelSink
	// panelState is what the panel shows during playback and the speaker's
	// clock format (displaytrack_panel.go).
	panelState

	// displayMsg is the bookkeeping for the short messages on the speaker
	// display when a key cannot play (displaymsg.go).
	displayMsg displayMsgState
	// onlineFn reports whether the speaker can reach the internet, asked once
	// per failed key press to tell "station down" from "no internet". nil
	// reads as online.
	onlineFn func() bool

	// announceAudio holds the most recently fetched announcement audio (#125), the
	// cloud-free replacement for the firmware's /speaker TTS endpoint. It is served
	// once to the box at /announce/audio WITH a Content-Length so the player stops
	// at the end, instead of the radio stream proxy's reconnect-on-EOF behaviour
	// (which looped a finite TTS clip ~60x, verified on a Portable). Guarded by
	// announceMu.
	announceMu    sync.Mutex
	announceAudio []byte
	announceMime  string
	// announceHTTP replaces announceFetchClient in tests: the real one refuses
	// loopback, and a test server is loopback. nil in production.
	announceHTTP *http.Client

	// spotifyAPIPlay is the last Spotify start of POST /api/spotify/play and
	// how it ended, for its GET (spotifyplay_http.go).
	spotifyAPIPlay spotifyAPIPlayState

	// recent is the capped, debounced recently-played ring (#135). nil when not
	// wired (dev builds / Spotify-less boxes still work): the /api/recent
	// endpoint then serves an empty list and the play handlers skip recording.
	// recentRadioCard / recentSpotifyCard remember the active source card so the
	// live track callbacks (HandleStreamTitle for radio ICY, NoteRecentSpotifyTrack
	// for Spotify) can attribute tracks to them without re-deriving the card.
	recent            *recent.Store
	recentMu          sync.Mutex
	recentRadioCard   recentCardCtx
	recentSpotifyCard recentCardCtx
	// recentSpotifyMetaCache remembers a playlist's resolved title and cover
	// per context URI, so a session started in the Spotify app asks the oEmbed
	// endpoint once per playlist, not once per song (recent_spotify.go). Under
	// recentMu; bounded by recentSpotifyMetaCacheMax.
	recentSpotifyMetaCache map[string]recentSpotifyMeta
	// recentSpotifyMetaTimeout bounds one oEmbed lookup; the zero value means
	// the default. Tests shorten it.
	recentSpotifyMetaTimeout time.Duration
	// spotifySongCtx / spotifySongCover are the normalised context and the
	// album cover of the song the engine announced last, and
	// spotifyKeyMetaTried the playlists whose name and cover were already
	// looked up for a key in this agent run (spotify_key_label.go). All under
	// recentMu.
	spotifySongCtx   string
	spotifySongCover string
	// spotifySongNow is the song the engine announced last (title, artist,
	// cover), for a thumbs up that saves it: the speaker's own now_playing names
	// no song on STR's Spotify stream (savedsongkey.go). Under recentMu.
	spotifySongNow      SpotifyNowPlaying
	spotifyKeyMetaTried map[string]struct{}
	// spotifyMetaRetried holds the contexts whose name lookup got no answer
	// and were handed to the background retry in this agent run, so a
	// context gets one round of later tries at most (spotify_meta_retry.go).
	// Under recentMu; bounded by spotifyKeyMetaTriedMax.
	spotifyMetaRetried map[string]struct{}
	// spotifyMetaRetryDelays are the waits before each later try; nil means
	// the default. Tests shorten them.
	spotifyMetaRetryDelays []time.Duration
	// recentRadioLastTrack is the last ICY title recorded under the CURRENT
	// radio card, and recentRadioStaleTrack is the PREVIOUS card's last title,
	// carried across a station change so the first ICY title after the switch is
	// suppressed when the box's now-playing text still lags on the old song
	// (#755: KLove's "This is Our God" showed under Exclusively Rush because its
	// ICY arrived a beat after the station change). Spotify already had this
	// de-dup; radio did not.
	recentRadioLastTrack  string
	recentRadioStaleTrack string
	// recentPandoraCard is the Pandora station (or Shuffle) last recorded as a
	// Recently-played card, so the songs the speaker's own Pandora client
	// announces on the bus are hung under it (#2384, recent_pandora.go).
	// recentPandoraLastTrack / recentPandoraStaleTrack are the radio pair above
	// for it. All under recentMu.
	recentPandoraCard       recentCardCtx
	recentPandoraLastTrack  string
	recentPandoraStaleTrack string
	// recentQueueCard remembers the DLNA folder currently playing as an
	// auto-advancing queue, so each track the queue pushes is recorded under one
	// "library" card (#220: folder plays were never added to Recently played).
	// Cleared when the queue stops (a single play, a stop, or running out).
	recentQueueCard recentCardCtx

	// boxPresets is the box's OWN preset list as last reported over the gabbo
	// presetsUpdated frame, including foreign sources (DEEZER etc.) STR did not
	// set. Lets the app show/preserve/recall them (Option C). Guarded by boxPresetsMu.
	boxPresetsMu sync.Mutex
	boxPresets   []BoxPreset
	// boxPresetsSeen is true once the box's own list has been reported at
	// least once, so "not in the list" can be told from "list not known".
	boxPresetsSeen bool
	// deletedBoxSlots tombstones slots the user just deleted, so a presetsUpdated
	// burst the box emits right after the removal does not resurrect the slot in
	// the app's merged view before the box-side RemovePreset has settled (a user
	// reported a deleted preset reappearing as a UPNP entry after an app restart).
	// Keyed slot -> deletion time; entries older than boxPresetTombstoneTTL are
	// ignored/pruned. Guarded by boxPresetsMu.
	deletedBoxSlots map[int]time.Time
	// presetsReadLast rate-limits the GET /api/presets read log per client
	// (presets_readlog.go); presetsReadNow is a test clock, nil = time.Now.
	presetsReadMu   sync.Mutex
	presetsReadLast map[string]*presetsReadMark
	presetsReadNow  func() time.Time
	// libSweep* gate the background library-key sweep a preset read starts
	// (librarykeysweep.go): at most one at a time, and not more often than
	// libraryKeySweepEvery. libSweepDone is a test hook, nil in production.
	libSweepMu      sync.Mutex
	libSweepRunning bool
	libSweepLast    time.Time
	libSweepDone    func()

	// The stereo /getGroup hang tracker (see handleZoneGet): consecutive
	// timeouts and the pause window they earn. Guarded by groupReadMu.
	groupReadMu        sync.Mutex
	groupReadFails     int
	groupReadSkipUntil time.Time

	// boseapp is the :8090 outage tracker (boseapp_health.go), fed by every
	// read of the speaker's own firmware webserver.
	boseapp boseappTracker

	// queue is the agent-side DLNA library play queue (#202 follow-up). It
	// auto-advances on track end so a NAS/FRITZ!Box folder plays through like the
	// original SoundTouch box-side queue, even with the desktop app closed. A
	// watcher goroutine polls now_playing while a queue is active; queueGen
	// invalidates the per-track timing when a new track is pushed. queueMu guards
	// the watcher lifecycle and timing fields; the playQueue has its own lock.
	queue       *playQueue
	queueMu     sync.Mutex
	queueCancel context.CancelFunc
	// queueWatcherID names the watcher queueCancel belongs to, so a watcher
	// that ends by itself frees the slot only when it is still its own (a
	// newer watcher may have taken it after a cancel). queueStopWhy is the
	// reason the last stopQueue gave, for the start that finds its queue
	// cleared under it.
	queueWatcherID uint64
	queueStopWhy   string
	// queueLastEnd is the queue end the app and the phone page explain to
	// the listener (queueserver.go), under queueMu.
	queueLastEnd    queueEndNote
	queueGen        int
	queueTrackStart time.Time
	queueTrackDur   time.Duration
	// queueRecallSlot binds the active play queue to the preset slot it was
	// recalled from; queueRecallAt marks when. QueueLiveURL uses them so the
	// box-native /stream/<slot> fetch of a queue preset serves the right queue's
	// current track, and only holds while a recall is genuinely in flight.
	// Guarded by queueMu.
	queueRecallSlot int
	queueRecallAt   time.Time
	// queueStandIn is the silence of a folder key's own station while the
	// folder is being started (queuestandin.go): the slot, the channel that
	// closes when it ends, and the bound on how long it may last. Guarded by
	// queueMu.
	queueStandInSlot  int
	queueStandInDone  chan struct{}
	queueStandInTimer *time.Timer
	// queueFolder is the folder identity (card key, name, media server) of the
	// queue started last, so a key saved while it plays stores the same folder
	// preset the Library star button would (#1030). Guarded by queueMu.
	queueFolder recentCardCtx
	// queueSavedSlot is the key the running queue was saved on while it
	// played, 0 when none; a new queue start clears it. Kept apart from
	// queueFolder.key, which Library and Recently-played match on (#1217).
	// Guarded by queueMu.
	queueSavedSlot int
	// queueStarting is true while a queue start runs, from the moment the
	// folder is loaded until its first track was handed to the speaker (or the
	// start gave up). A selection of the folder's key in that time is the same
	// request, never a second press (folderkeypress.go). queueResumedAt is
	// when the running queue was started by a power-on resume, zero for a
	// queue started any other way. queueSkipPressAt is the key trace press the
	// last folder-key skip was taken for, so one press skips one track.
	// Guarded by queueMu.
	queueStarting    bool
	queueResumedAt   time.Time
	queueSkipPressAt time.Time
	// queueResume is the folder a standby ended, kept so the power-on resume
	// can start it again where it stopped instead of replaying its one track
	// (#1765, queueresume.go). queueResumeOnNAND: a copy of it is on NAND.
	// Guarded by queueResumeMu, which is taken alone.
	queueResumeMu     sync.Mutex
	queueResume       *queueResume
	queueResumeOnNAND bool
	// folderPlaces is where each folder key's folder stopped, so a press of
	// the key continues there (#1745, folderplace.go). Guarded by placeMu,
	// which is taken alone.
	placeMu      sync.Mutex
	folderPlaces map[int]folderPlace
	// badURL is the evidence that the queue track pushed last cannot be
	// fetched (the stream proxy's 404/410, the box's AUDIO_ERROR_BAD_URL), the
	// addresses a media server just answered 404/410 for, and the last folder
	// key found pointing at files the server no longer has (queuebadurl.go).
	// It has its own lock, taken alone.
	badURL queueBadURLState
	// trackProbeFn replaces the one-shot HTTP probe of a track address in
	// tests (queuebadurl.go). nil = a real GET.
	trackProbeFn func(ctx context.Context, url string) (code int, err error)
	// linkChange is the agent's record of the speaker's Wi-Fi carrier
	// (SetWifiLinkChange, queuemiddrop.go); nil when none is bound.
	linkChange atomic.Pointer[func() time.Time]
	// queueDropAt is when the queue watcher last saw the speaker drop a
	// library track, in Unix nanoseconds (LibraryQueueBusy).
	queueDropAt atomic.Int64
	// relayDialWindow and relayDialStep replace how long and how often the
	// file relay tries a media server it cannot reach (filerelay.go) in
	// tests. Zero means the production values.
	relayDialWindow, relayDialStep time.Duration
	// trackProbeClient replaces the guarded client of probeTrackStatus in
	// tests whose media server is an httptest server on loopback, which the
	// production guard refuses. nil means the guarded trackProbeClient.
	trackProbeClient *http.Client
	// streamSourceHTTPClient replaces the guarded client of the phone page's
	// stream source calls in tests whose stream server is an httptest server
	// on loopback, which the production guard refuses. nil means
	// streamSourceClient (streamsource.go).
	streamSourceHTTPClient *http.Client
	// staleKeyNoticeFn replaces the speaker-display notice of a stale folder
	// key in tests. nil = oled.Show.
	staleKeyNoticeFn func(slot int)
	// queueEp is the play-queue episode running right now and queueEpPast the
	// last few that ended, with the reason each one ended (#960). queueLogMu
	// guards both; it is taken alone, never while boxCmdMu or queueMu is held,
	// so it cannot join an existing lock order.
	queueLogMu  sync.Mutex
	queueEp     *queueEpisode
	queueEpPast []queueEpisode
	// baseCtx is the server-lifetime context (set in Run), the parent for the
	// long-lived queue watcher so it outlives the request that started the queue.
	baseCtx context.Context
	// usb is the music stick this speaker serves, or none (usbmusic.go).
	usb usbMusicState
}

// boxPresetTombstoneTTL is how long a just-deleted slot is filtered out of the
// box's reported preset list. It covers the box's post-change presetsUpdated
// burst and the RemovePreset round-trip; after it expires a slot the box still
// reports is shown again (it genuinely still exists on the box).
const boxPresetTombstoneTTL = 90 * time.Second

// BoxPreset is one of the box's own presets (incl. foreign sources like DEEZER),
// served by GET /api/box/presets so the app can show and preserve them. Mirrors
// boxws.BoxPreset; the agent maps the gabbo frame into this via NoteBoxPresets.
type BoxPreset struct {
	Slot          int    `json:"slot"`
	Source        string `json:"source"`
	Type          string `json:"type"`
	Location      string `json:"location"`
	SourceAccount string `json:"sourceAccount"`
	Name          string `json:"name"`
	// StrOrigin marks a slot STR itself wrote (its proxy or native station
	// form). The desktop shows such a slot as a key STR no longer backs when
	// the store has nothing on it, instead of as a playable speaker-side
	// preset: after a removal and reinstall the firmware keeps the old keys,
	// and the app drew six playable stations on a speaker whose store was
	// empty (#882). Set by the agent at the composition root, never dropped
	// here: the desktop is the place to explain a dead key, not to hide it.
	StrOrigin bool `json:"strOrigin"`
	// Lost is the agent's verdict on a StrOrigin slot: the store has nothing
	// on it AND no placeholder key claims it, so a press plays nothing. The
	// second condition is why the verdict is made here and not on the
	// desktop: a key with only a webhook (#536) or only a second-row station
	// (#1910) carries a placeholder in STR's own form and is kept out of the
	// store's first row on purpose, and the desktop sees
	// neither the store nor the webhook slots. Stamped alongside StrOrigin
	// at the composition root.
	Lost bool `json:"lost"`
	// Row2Key marks a StrOrigin slot as the placeholder the agent keeps on a
	// key with nothing on its single press but a station on its double press
	// (#1910): the firmware refuses an empty key and never reports its press,
	// so the slot holds STR's own form, and a single press plays the second
	// row. The desktop shows such a key's single press as empty, not as a
	// station on the speaker. Stamped alongside Lost.
	Row2Key bool `json:"row2Key"`
}

// recentCardCtx is the current source card for a source, retained so the live
// track callbacks (radio ICY title, Spotify track change) can hang their tracks
// under it (#135). homepage is the station website, carried so each ICY-title
// track entry keeps the "website" link target. source is the media server a
// library folder came from (its friendly name), carried for a queue so a key
// saved from the live queue says "from <server>" like a star-button save.
type recentCardCtx struct {
	key, name, art, url, account, homepage, mime, source string
	// recentKey is the Recently-played card the folder's rows are filed under
	// when it differs from key. A folder started from a key keeps
	// "queue:slot:N" as its queue identity, which lights the key and replays
	// it, but its rows also name the folder ("queue:slot:N:<tag>"), so two
	// folders played from the same key one after the other are two cards
	// (#1744). Empty means key.
	recentKey string
	// durationSec is the length of url when it is a library file, 0 otherwise.
	durationSec int
	// spotifyCtx is the normalised Spotify context (playlist/album URI) the
	// engine announced for the songs filed under a Spotify card: set when the
	// card is opened from the engine's announcement (a session started in the
	// Spotify app), else learned from the first song that arrives under a
	// recall card. A later song under a different context means the user
	// switched playlists in the Spotify app, and it opens a new card
	// (recent_spotify.go).
	spotifyCtx string
	// spotifyArtFromSong marks a Spotify playlist card whose art is the first
	// song's album cover because the playlist's own cover could not be read
	// yet; a later lookup that finds the playlist's cover replaces it
	// (spotify_meta_retry.go).
	spotifyArtFromSong bool
	// itemType is a Pandora station's ContentItem type, carried onto its song
	// rows so a replay from any of them can rebuild the item (#1101).
	itemType string
}

// lastPlayInfo is the box-facing URL + metadata of the current stream plus the
// re-push state. rePushes counts consecutive resume attempts on THIS stream and
// drives an exponential backoff; once it hits maxRePushes the stream is marked
// failed and never re-pushed again until a fresh play (setLastPlay) replaces it.
// The drop-coalescing latch lives on the playSession (rePushInFlight), NOT
// here: a per-play latch died with every setLastPlay struct swap and let
// concurrent re-pushers stack (see playsession.go).
type lastPlayInfo struct {
	boxURL, title, art, mime string
	ts                       time.Time
	rePushes                 int
	failed                   bool
	// fromBox marks a station the firmware activated by itself (a native radio
	// preset, which includes its power-on resume), not one STR started. See
	// NoteNativeLastPlay and userPlayedSince.
	fromBox bool
	// homepage, codec and bitrate are what the app or the phone page knew of
	// a radio station when it started it (setLastPlayMeta). A hold that saves
	// what plays stores them with the station, so the key matches what the
	// "+" button would have stored (#1467). Empty for every other play.
	homepage, codec string
	bitrate         int
	// artist and album are what the start of a single library file named
	// for it (a Library play, a key, a favourite). Kept with the record so
	// the label survives what the lone-file end watch does not: an agent
	// restart and the power-on resume after it (#1839). Empty for every
	// other play.
	artist, album string
}

// resumeMaxAge bounds how stale the last station may be and still come back on a
// power-on press. Generous (a week) because a user expects "abends aus, morgens
// an" to resume, like Bose did; the persisted lastPlay on NAND makes a long age
// reachable across the agent restart a long standby often causes (#119 Klaus).
const resumeMaxAge = 7 * 24 * time.Hour

// maxRePushes is the hard cap on consecutive resume attempts for one stream.
// After this many the stream is declared dead and left alone (no re-arm) until
// the user plays something new. The exponential backoff (capped at 30s) spaces
// the attempts out, so this many spans several minutes, not seconds: a
// SoundTouch 10 was seen to have its long radio stream dropped by the renderer
// after ~11 min and then recover slowly, so a cap of 5 (~30s of attempts) gave
// up far too early and the radio stayed silent. 10 keeps retrying for a few
// minutes while the backoff + the rePushInFlight latch still prevent the
// dozens-per-second runaway the cap originally fixed (v0.7.5).
const maxRePushes = 10

// statusCacheTTL bounds the staleness of a cached now_playing response and
// thus the maximum /now_playing hit rate against the Bose app to about
// 1/TTL per second regardless of client poll frequency.
const statusCacheTTL = 2 * time.Second

// statusStaleAfter is the cached now_playing age past which /api/status marks
// its fallback response as stale (X-STR-Status-Stale) and logs one WARN. The
// body itself keeps being served: clients regex-parse it as the box's XML, so
// blanking or replacing it would break them, but without the marker a box
// whose BoseApp died kept "Playing <station>" on every client forever.
const statusStaleAfter = 30 * time.Second

// playDetachTimeout bounds a play/recall push that has been detached from the
// caller's request context (#252): long enough for the standby wake (~6-8s)
// plus the UPnP SetURI+Play on a just-woken box, short enough that an
// abandoned request cannot hold boxCmdMu indefinitely.
const playDetachTimeout = 12 * time.Second

// ensureBoxReady wakes the box from standby (with retry+poll until
// really awake) and ensures the marge account is active.
// Called before every play call.
// handleBoxWake wakes the speaker from standby (the :17000 TAP wake) WITHOUT
// starting any playback. The desktop app calls it on a zone member that a user
// switched off at the speaker before enrolling it: the firmware otherwise adds a
// still-asleep box to the group and it stays silent while STR reports success
// (#70). Waking an already-awake box is a fast no-op.
func (s *Server) handleBoxWake(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if s.boxHost == "" {
		http.Error(w, "box host not configured", http.StatusServiceUnavailable)
		return
	}
	// Above quietWakeBudget: the quiet wake keeps its own deadlines and must not
	// be cut short from out here.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), quietWakeBudget+5*time.Second)
	defer cancel()
	// A quiet wake is for a group join, not for listening to THIS speaker. The
	// firmware's power-on resumes the speaker's own last station at its own
	// level, so for a few seconds every joining member played something else,
	// loudly, before the zone took it over; on one member the join then failed
	// against the still-starting station (Jens, 2026-09-06, Gaestebad). So:
	// mute first, wake, stop whatever the firmware resumed, answer. The level
	// comes back the moment the speaker joins a zone (NoteBoxZoneState) or
	// after a bounded wait.
	// Switched off while the wake runs: no toggle goes out after that, and the
	// caller is told (409), so it leaves this speaker out of its group.
	since := time.Now()
	quiet := wakeQuietRequested(r.URL.Query())
	var err error
	if quiet {
		err = s.quietWakeFor(ctx, wakeJoinFollows(r.URL.Query()), since)
	} else {
		err = boxcli.WakeAndWaitAbort(ctx, s.boxHost, 8*time.Second, s.logger, func() bool { return s.switchedOffSince(since) })
	}
	if s.switchedOffSince(since) {
		s.logger.Info("wake: the speaker was switched off while it was being woken, not joining it to the group", "quiet", quiet)
		http.Error(w, "wake stopped: "+errSwitchedOff.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "wake failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	// woke tells the app this speaker came out of standby for the group, so the
	// master does not take what it plays now (its own power-on resume) for
	// music the group should carry (zoneformwoken.go).
	writeJSON(w, http.StatusOK, map[string]bool{"awake": true, "woke": quiet && s.QuietWakeEpisodeActive()})
}

// wakeQuietRequested reads the quiet flag off a wake request. Two spellings,
// and the second one exists ONLY because of what an OLD agent does with the
// first: v0.9.74 and v0.9.75 honour quiet=1 without the quietWakeNeeded gate
// below, so they mute and STOP a speaker that is happily playing. The app wakes
// the full desired member list on every group edit, and users update the app
// long before they update each speaker, so asking those agents for quiet would
// silence the members of a playing group on the normal update path.
//
//   - quietifasleep=1 is the name only a gated agent knows. An old agent does
//     not recognise the key and does today's plain wake, which is exactly the
//     behaviour it had before the app started asking.
//   - quiet=1 keeps its meaning for everything that already sends it.
//
// Both mean the same thing HERE: the gate lives inside quietWake, so this agent
// leaves an awake speaker alone whichever spelling it was asked with.
func wakeQuietRequested(q url.Values) bool {
	return q.Get("quiet") == "1" || q.Get("quietifasleep") == "1"
}

// wakeJoinFollows reads zonejoin=1 off a quiet wake request: the caller is the
// main speaker of this speaker's permanent group, and it sends its /setZone
// the moment this wake answers (memberWakePath). Two things are true of such
// a wake that are not true of every quiet wake, and quietWakeFor uses both:
//
//   - nothing on this speaker was pressed, so the self-wake grace of the
//     standby wake has no wake of its own to protect (WakeAndWaitRequested);
//   - the zone join replaces whatever the firmware resumed, so the answer does
//     not wait out the 5 s resume watch first.
//
// An agent that does not know the key ignores it and does the full quiet wake,
// and the key means nothing without the quiet flag.
func wakeJoinFollows(q url.Values) bool {
	return q.Get("zonejoin") == "1"
}

// quietWakeNeeded says whether the quiet treatment (mute, wake, stop) has any
// work to do. Only a sleeping speaker does: there is no power-on self-resume to
// mute or stop on one that is already up, and muting a member that is playing
// in the very group being edited silences it for nothing. The app wakes the
// FULL desired member list on a group change, not only the speakers being
// added, so without this every existing member of a playing group was muted and
// stopped when one speaker was added or removed. A state that cannot be read
// (empty source) is treated as asleep, which is what it was before this gate.
func quietWakeNeeded(np nowPlayingSnapshot) bool {
	return np.Source == "" || np.Source == "STANDBY"
}

// quietWakeNowPlaying reads the speaker's state for a quiet wake. The field
// behind it is the seam for the tests: the real read reaches the firmware on
// a fixed port, so a test server on a random port cannot be reached through
// it (same pattern as hushforupload.go and dissolvestragglers.go). Production
// never sets the field and always uses the real implementation.
//
// The real read is the speaker's OWN firmware (s.boxHost, 127.0.0.1 on the
// box), never a peer. It went through the guarded peer read in v0.9.89, which
// refuses loopback by design, so on every speaker this returned an empty
// snapshot: the first-life mute of a quiet wake never fired (only the write
// after the wake muted the speaker) and its STOP of the firmware's resume never
// went out, so the resumed station ran on until the late check after pairing
// (#1495).
func (s *Server) quietWakeNowPlaying(ctx context.Context, host string) nowPlayingSnapshot {
	if s.quietWakeNowPlayingFn != nil {
		return s.quietWakeNowPlayingFn(ctx, host)
	}
	return ownNowPlaying(ctx, s.boxHost)
}

// quietWake wakes the speaker for a group operation, not for listening to
// it: the firmware's power-on resumes the speaker's own last station at its
// own level, so the speaker is muted the moment it shows life, whatever the
// firmware resumed is stopped, and the level comes back when it joins a zone
// or after a bounded wait (armQuietWakeRestore). Used by the app's group-join
// wake (/api/box/wake?quiet=1) and by the zone form for a sleeping master,
// which otherwise started its last station in every room the moment the
// group was created (Jens, 2026-09-06). A speaker that is not in standby is
// left exactly as it is, and so is one the user switched off after since, the
// start of the group operation (errSwitchedOff; a zero since never matches).
func (s *Server) quietWake(ctx context.Context, since time.Time) error {
	return s.quietWakeFor(ctx, false, since)
}

// quietWakeFor is quietWake, told whether a zone join follows the moment it
// returns (wakeJoinFollows: the main speaker of a permanent group waking a
// member). Then the standby wake skips the self-wake grace and the resume
// watch takes one look instead of watching for 5 s: one STOP at most, sent
// before the answer, so none can land after the join. The mute stays as it
// is, and the zone join replaces what the firmware resumed. Should no join
// come, the timeout restore stops that resume before the level comes back
// (stopSelfResumeBeforeRestore). Measured on a SoundTouch 10 member
// (2026-11-26): 2.7 s of grace and 4.4 s of three STOPs the speaker ignored
// while its station sat in BUFFERING_STATE, of a 9.7 s join.
func (s *Server) quietWakeFor(ctx context.Context, joinFollows bool, since time.Time) error {
	if s.switchedOffSince(since) {
		return errSwitchedOff
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), quietWakeBudget)
	defer cancel()
	// Only a sleeping speaker gets the quiet treatment (quietWakeNeeded). The
	// other callers check standby themselves (zones_stereo.go, rejoinDecision),
	// so for them this early return never fires; the app path is the one that
	// wakes speakers that are already playing.
	if !quietWakeNeeded(s.quietWakeNowPlaying(ctx, s.boxHost)) {
		return nil
	}
	// Stamped before the wake, not after it: a wake that fails half way still
	// leaves a speaker that was pulled out of standby, and the preset write
	// would start music on that one just the same.
	s.noteQuietWakeEpisode()
	// What the level comes back to is decided at the release, from the level
	// the speaker reported while awake, its power-on level during this wake,
	// or a non-zero read now; never from a 0 the speaker reports while asleep,
	// which is usually STR's own earlier mute (wakelevel.go). From here until
	// the release, the speaker's volume frames are STR's own business and are
	// not taken for its level (NoteBoxVolumeLevel).
	in := s.wakeLevelInputsNow(ctx)
	onAgain := false // switched off and on again while the wake still ran
	defer func() {
		if onAgain {
			s.unmuteAfterSwitchOff() // after end(): the wake is over
		}
	}()
	s.groupWake.begin()
	defer s.groupWake.end()
	// The mute has to land AFTER the power-on, not before it: a level
	// written while the speaker sleeps is accepted by its API and then
	// overwritten by the firmware's own remembered level the moment it
	// powers on (measured 2026-09-06: set to 0 in standby, woke at 30).
	// So the first sign of life mutes it: the gabbo frame that shows the
	// source leaving STANDBY or the firmware setting its power-on level
	// (NoteBoxSourceChanged, NoteBoxVolumeLevel, #2477), and a watcher
	// polling for it as the backstop for a bus that stays quiet. The poll
	// alone left the power-on level standing for 0.1 to 0.7 s (field
	// tests 2026-12-12, ST10 and Portable), while the frame carrying that
	// level had already arrived: it is what logs powerOn.
	// The wake gets its own deadline and the steps after it get fresh ones.
	// They used to share one 10 s context, and a SoundTouch 10 needs about
	// that long to come out of standby: the wake used the whole budget, the
	// read before the STOP then failed on the expired context, the STOP was
	// never sent, and the firmware's resumed station became audible the
	// moment the zone join lifted the mute (fleet run 2026-10-04).
	start := time.Now()
	s.groupWake.beginMuting()
	wakeCtx, wakeCancel := context.WithTimeout(ctx, quietWakeWakeBudget)
	muteDone := s.setVolumeOnFirstLife(wakeCtx, 0)
	err := s.quietWakeWake(wakeCtx, joinFollows, since)
	if err == nil && s.switchedOffSince(since) && quietWakeNeeded(s.quietWakeNowPlaying(ctx, s.boxHost)) {
		// The wake stood down before its toggle. When the toggle was already
		// out, the speaker is up and gets the usual clean-up below; the caller
		// then ends its group operation.
		err = errSwitchedOff
	}
	wakeCancel()
	<-muteDone
	wakeTook := time.Since(start)
	if err != nil {
		// Closed before the restore below, so its write is not muted again.
		s.groupWake.endMuting()
		// The watcher may have muted a speaker that came up only half way.
		// Released at once: the restore leaves a level that is not 0 alone,
		// so a speaker that never woke is not touched.
		s.groupWake.arm(in, quietWakeRestoreAfter)
		s.restoreQuietWakeVolume("the wake failed")
		return err
	}
	// Belt and braces: the watcher may have raced the firmware's level
	// restore, so the mute is written once more now that the box is up.
	stepCtx, stepCancel := quietWakeStepCtx()
	_ = s.setOwnLevel(stepCtx, 0)
	stepCancel()
	// The wake phase ends with that write: what sets the level from here on
	// is the group being formed or the hold's restore, and neither is muted.
	s.groupWake.endMuting()
	// Whatever the firmware resumed on power-on is stopped, so the zone
	// join meets an idle speaker instead of a station still spinning up.
	// With a join right behind this answer, one look and at most one STOP:
	// the join replaces the resumed station anyway, and a station that is
	// still connecting ignores every STOP it gets (three in 4.4 s on the
	// measured member), so watching it only delayed the join.
	watch := quietWakeResumeWatch
	if joinFollows {
		watch = 0
	}
	watchStart := time.Now()
	s.stopQuietWakeResumeWithin(watch)
	// The speaker is on now, switched on for its group: a configured start
	// volume is the level it comes back to (wakeRestoreTarget). Not on the
	// failed wake above, which may not have switched anything on.
	in.forGroup = true
	// Always armed, whatever is known: the speaker was muted above, and a
	// hold that is not armed is one nothing ever releases.
	s.armQuietWakeRestore(in)
	if s.groupWake.dropIfWentOff() {
		s.logger.Info("wake: the speaker was switched off right after the quiet wake, not holding its level")
		if !quietWakeNeeded(s.quietWakeNowPlaying(ctx, s.boxHost)) {
			onAgain = true
		}
	}
	s.logger.Info("wake: quiet wake done", "zoneJoinFollows", joinFollows,
		"wakeMs", wakeTook.Milliseconds(), "resumeWatchMs", time.Since(watchStart).Milliseconds(),
		"totalMs", time.Since(start).Milliseconds())
	return nil
}

// quietWakeWake is the standby wake of a quiet wake, seamed for the tests.
// joinFollows skips the self-wake grace: the main speaker of the group asked
// for this wake, so no button press on this speaker is behind it. A switch-off
// after since keeps the wake from toggling the speaker back on.
func (s *Server) quietWakeWake(ctx context.Context, joinFollows bool, since time.Time) error {
	if s.quietWakeWakeFn != nil {
		return s.quietWakeWakeFn(ctx, joinFollows)
	}
	abort := func() bool { return s.switchedOffSince(since) }
	if joinFollows {
		return boxcli.WakeAndWaitRequested(ctx, s.boxHost, quietWakeWakeBudget-2*time.Second, s.logger, abort)
	}
	return boxcli.WakeAndWaitAbort(ctx, s.boxHost, quietWakeWakeBudget-2*time.Second, s.logger, abort)
}

// quietWakeBudget bounds a whole quiet wake: the wake itself plus the mute and
// STOP after it. quietWakeWakeBudget is the part the wake may use; a
// SoundTouch 10 out of standby has been measured at about 10 s.
const (
	quietWakeWakeBudget = 15 * time.Second
	quietWakeStepBudget = 4 * time.Second
	quietWakeBudget     = quietWakeWakeBudget + quietWakeResumeWatch + 2*quietWakeStepBudget + 2*time.Second
)

// quietWakeStepCtx is a fresh deadline for one step after the wake, never the
// leftover of the wake's own.
func quietWakeStepCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), quietWakeStepBudget)
}

// quietWakeStop sends the STOP of a quiet wake; seamed for the same reason as
// quietWakeNowPlaying.
func (s *Server) quietWakeStop(ctx context.Context, host string) error {
	if s.quietWakeStopFn != nil {
		return s.quietWakeStopFn(ctx, host)
	}
	if host == s.boxHost {
		s.noteOwnKeyEcho()
	}
	return boxapi.New(host).Key(ctx, "STOP")
}

// quietWakeResumeWatch is how long after the wake the speaker is watched for
// the firmware's own resume. The wake reports "awake" the moment the source
// changes, and the station itself starts a moment later: measured on a
// SoundTouch 10 (fleet run 2026-10-04), the single read right after the wake
// saw the station selected but not yet playing, no STOP went out, and it
// played on muted until the zone join lifted the mute. Bounded and only
// inside a quiet wake, so no standing poll on the speaker.
const (
	quietWakeResumeWatch = 5 * time.Second
	quietWakeResumePoll  = 400 * time.Millisecond
)

// quietWakeRestopGap is how long a STOP is given to take before the watch
// sends another one, and quietWakeMaxStops caps the keys one quiet wake sends.
// A STOP that lands while the resumed station is still connecting is accepted
// and then ignored: on #1495 the zone form's STOP went out at 08:31:54.2, the
// station's first bytes only arrived at 54.6, and it played on (muted) until
// the late check stopped it eight seconds later, by which time the stereo
// partner had joined and was playing it too.
const (
	quietWakeRestopGap = 1200 * time.Millisecond
	quietWakeMaxStops  = 3
)

// stopQuietWakeResume sends STOP once the speaker produces (or is about to
// produce) sound after a quiet wake. It watches for up to quietWakeResumeWatch
// and stops early when there is nothing that could resume: no readable state,
// standby, or no source at all. After a STOP it keeps watching until the
// speaker reports it stopped, and sends the STOP again when the speaker still
// plays quietWakeRestopGap later (at most quietWakeMaxStops keys in all). Every
// read and every key run on fresh deadlines.
//
// The state the watch ends on is logged, and a speaker it leaves paused rather
// than stopped (a Pandora station has no stopped state) is reported stopped by
// /api/status until it plays again (#1629, wokenstop.go).
func (s *Server) stopQuietWakeResume() {
	s.stopQuietWakeResumeWithin(quietWakeResumeWatch)
}

// stopQuietWakeResumeWithin is stopQuietWakeResume with the watch window given.
// A window of 0 is the single look of a wake a zone join follows at once
// (quietWakeFor): one read, at most one STOP, no waiting for it to take.
func (s *Server) stopQuietWakeResumeWithin(window time.Duration) {
	np, stops := s.watchQuietWakeResume(window)
	s.noteQuietWakeEnd(np, stops)
}

// watchQuietWakeResume is the loop of stopQuietWakeResume. It returns the last
// state it read and how many STOP keys it sent. The loop body always runs
// once, so a window of 0 still reads the speaker and stops a resume it sees.
func (s *Server) watchQuietWakeResume(window time.Duration) (nowPlayingSnapshot, int) {
	deadline := time.Now().Add(window)
	stops := 0
	var lastStop time.Time
	// resumed is the first playing read: what the firmware resumed on its own.
	// A later read that shows something else means the speaker has moved on,
	// most often because the app's group form landed while this watch still
	// ran (it gives each wake only a few seconds), and the speaker now plays
	// the group's audio. A STOP then silences the group member instead of the
	// resume (#2385: three STOPs, the third to a ST30 already on its group's
	// BLUETOOTH). So the watch ends there and leaves that play alone.
	var resumed nowPlayingSnapshot
	haveResumed := false
	for {
		ctx, cancel := quietWakeStepCtx()
		np := s.quietWakeNowPlaying(ctx, s.boxHost)
		cancel()
		switch {
		case np.Source == "" || np.Source == "STANDBY" || np.Source == "INVALID_SOURCE":
			return np, stops
		case np.PlayStatus == "PLAY_STATE" || np.PlayStatus == "BUFFERING_STATE":
			if !haveResumed {
				resumed, haveResumed = np, true
			} else if movedOnFrom(np, resumed) {
				s.logger.Info("wake: the speaker moved on from what it resumed (a group join or a new play), leaving it playing",
					"stops", stops, "resumedSource", resumed.Source, "source", np.Source, "playStatus", np.PlayStatus)
				return np, stops
			}
			if stops >= quietWakeMaxStops {
				s.logger.Warn("wake: the speaker kept playing what it resumed after the quiet wake", "stops", stops, "source", np.Source, "playStatus", np.PlayStatus)
				return np, stops
			}
			if stops > 0 && time.Since(lastStop) < quietWakeRestopGap {
				break // the last STOP is still taking effect
			}
			ctx, cancel = quietWakeStepCtx()
			err := s.quietWakeStop(ctx, s.boxHost)
			cancel()
			if err != nil {
				s.logger.Warn("wake: could not stop what the speaker resumed after the quiet wake", "err", err, "stops", stops)
				return np, stops
			}
			stops++
			lastStop = time.Now()
			if stops == 1 {
				s.logger.Info("wake: stopped what the speaker resumed after the quiet wake", "source", np.Source, "playStatus", np.PlayStatus)
			} else {
				s.logger.Info("wake: the speaker ignored the STOP and played on, stopped it again", "stops", stops, "source", np.Source, "playStatus", np.PlayStatus)
			}
		case stops > 0:
			// A STOP went out and the speaker no longer plays: done.
			return np, stops
		}
		if !time.Now().Before(deadline) {
			return np, stops
		}
		time.Sleep(quietWakeResumePoll)
	}
}

// setVolumeOnFirstLife starts a watcher that writes vol the moment the speaker
// shows its first sign of life, and returns a channel closed when the watcher
// is done. It exists because a level written while the speaker is in standby is
// accepted by its API and then overwritten by the firmware's own remembered
// level on power-on (measured 2026-09-06: set to 0 in standby, woke at 30), so
// the write has to be raced into the resume rather than made before it.
//
// Shared by the quiet wake (which writes a mute) and the alarm (which writes
// the level you want to wake up to).
func (s *Server) setVolumeOnFirstLife(ctx context.Context, vol int) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if np := s.quietWakeNowPlaying(ctx, s.boxHost); np.Source != "" && np.Source != "STANDBY" {
				_ = s.setOwnLevel(ctx, vol)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
		}
	}()
	return done
}

// quietWakeEpisodeWindow is how long after a group wake the speaker is treated
// as still settling. It has to outlast the whole sequence, not just the mute:
// the wake takes about four seconds, the zone forms two or three after that,
// and the preset re-sync the wake scheduled starts writing right behind it.
const quietWakeEpisodeWindow = 30 * time.Second

// noteQuietWakeEpisode stamps the settling window. Called by the quiet wake
// itself, so every group wake is covered whichever caller made it.
func (s *Server) noteQuietWakeEpisode() {
	s.groupWake.noteEpisode(quietWakeEpisodeWindow)
}

// QuietWakeEpisodeActive reports whether STR woke this speaker for a group
// operation moments ago and the operation has not settled yet.
//
// The preset reconcile asks this before a forced pass. Writing the six native
// preset elements makes the firmware select LOCAL_INTERNET_RADIO and start
// playing, which is invisible on a speaker that was already idle and left
// alone, and very audible on one that was just woken and un-muted by a zone
// join (#900, re-confirmed on v0.9.79 with the write and the source change 168
// ms apart). The forced pass already stands down in front of live audio for
// the mirror-image reason.
func (s *Server) QuietWakeEpisodeActive() bool {
	return s.groupWake.episodeActive()
}

// quietWakeActive reports whether a quiet wake is still holding this speaker
// down, i.e. STR itself pulled the box out of standby for a group operation
// moments ago.
//
// The power-on resume needs this. Its own self-wake guard asks whether the box
// is in a zone, on the reasoning that a standalone box can only have been woken
// by a user pressing power. That is true right up until STR wakes the box in
// order to form a zone: at that instant the zone does not exist yet, the guard
// sees a standalone box and the last station starts playing. Reported on #900,
// a group formed while nothing was playing and music started (2026-09-08):
//
//	17:23:50 power-on detected, attempting last-station resume
//	17:23:51 wake: quiet wake for a group operation  mutedFrom=32
//	17:23:53 wake resume: resumed last stream after power-on
//	17:23:54 zone: forming (beta)
//
// The mute did not save it either: the zone join lifts the mute a second later
// and the resumed stream becomes audible at full level.
func (s *Server) quietWakeActive() bool {
	return s.groupWake.active()
}

// wokenForGroup is the self-wake guard of the power-on resume: either a quiet
// wake still holds the speaker muted, or STR woke it for a group inside the
// episode window. The second half matters because the restore is armed only at
// the END of the quiet wake, and a wake out of standby takes about ten seconds;
// a power-on frame inside those ten seconds found nothing armed and resumed the
// last station. That play then also read as the user's own (lastPlay is newer
// than the wake), so the zone form carried it into every room instead of
// stopping it (fleet run 2026-10-04).
func (s *Server) wokenForGroup() bool {
	return s.quietWakeActive() || s.QuietWakeEpisodeActive()
}

// quietWakeRestoreAfter bounds how long a member stays muted after a quiet
// wake when no zone join arrives.
const quietWakeRestoreAfter = 20 * time.Second

// armQuietWakeRestore remembers what is known about the level a quiet wake
// muted from and starts the bounded fallback that restores it if no zone join
// does.
func (s *Server) armQuietWakeRestore(in wakeLevelInputs) {
	// A repeat arming inside the window keeps what the first one knew and
	// only pushes the deadline out (see quietWakeState.arm).
	s.groupWake.arm(in, quietWakeRestoreAfter)
	held, powerOn, _ := s.groupWake.armed()
	vol, from := s.wakeRestoreTarget(held, powerOn)
	s.logger.Info("wake: quiet wake for a group operation, level held", "restoreTo", vol, "from", from,
		"remembered", held.remembered, "powerOn", powerOn, "standbyRead", held.standby,
		"holdFor", quietWakeRestoreAfter)
	time.AfterFunc(quietWakeRestoreAfter, func() { s.restoreQuietWakeVolume("timeout") })
}

// restoreQuietWakeVolume puts the level back that a quiet wake muted, once.
// The timer of an earlier wake stands down while a later one still holds
// the speaker (see quietWakeState.release); a zone join always restores. A
// level set since the mute (the group volume of the pair being formed) is
// left as it is, and a 0 is never put back (restoreWokenLevel).
func (s *Server) restoreQuietWakeVolume(why string) {
	in, powerOn, restore := s.groupWake.release(why == "timeout")
	if !restore || s.boxHost == "" {
		return
	}
	if why == "timeout" {
		s.stopSelfResumeBeforeRestore()
	}
	s.restoreWokenLevel("quiet wake", why, in, powerOn)
}

// offMutedLook is how long after the power-on the level is looked at
// (unmuteAfterSwitchOff): the firmware sets its own about half a second in.
const offMutedLook = time.Second

// unmuteAfterSwitchOff looks once at the level of a speaker that was switched
// off while a quiet wake held it muted and is switched on again, however much
// later. The firmware normally brings its own level, and a start volume is set
// by its own watch (ownWakeForPlay); only a speaker that came up at the mute
// STR left in it gets its level back here. Nothing is written while the speaker
// sleeps: on some chassis that wakes it.
func (s *Server) unmuteAfterSwitchOff() {
	in, powerOn, ok := s.groupWake.muteLeftBehind()
	if !ok || s.boxHost == "" {
		return
	}
	in.forGroup = false // no longer a wake for the group
	time.AfterFunc(offMutedLook, func() {
		if why := s.ownWakeForPlay(); s.groupWake.mustStayMuted() || (why != "" && !s.alarmLeavesLevel(why)) {
			return // a wake of STR's own or an alarm sets the level
		}
		ctx, cancel := quietWakeStepCtx()
		defer cancel()
		if quietWakeNeeded(s.quietWakeNowPlaying(ctx, s.boxHost)) {
			return // off again: the next power-on looks
		}
		if v, err := s.ownVolume(ctx); err != nil || v.Actual != 0 {
			return
		}
		_, _, left := s.groupWake.muteLeftBehind()
		if !s.wokenForClip() {
			// A clip puts back the 0 it found: the next power-on looks again.
			left = s.groupWake.forgetMuteLeft()
		}
		if left {
			s.restoreWokenLevel("quiet wake", "switched off and on again", in, powerOn)
		}
	})
}

// stopSelfResumeBeforeRestore stops the firmware's own power-on resume when a
// quiet wake's hold runs out without the zone join it was made for. The
// member's resume watch takes a single look when the join follows at once
// (quietWakeFor), so a station that started after that look plays on muted,
// and the join was what was going to replace it. When the join never came,
// putting the level back would make that station audible. By now (20 s on)
// it has left BUFFERING_STATE, the state in which it ignored every STOP, so one
// STOP takes.
//
// It runs on the restore timer that already exists, and only acts when the
// play is the firmware's own: STR woke the speaker for a group inside the
// episode window, nobody started anything through STR since (isSelfResume),
// and the speaker is not in a zone, where a STOP would stop the whole group.
// One read of the state and of the zone, at most one key.
func (s *Server) stopSelfResumeBeforeRestore() {
	active, since := s.groupWakeEpisode()
	if !active {
		return
	}
	if s.groupWake.lastZoneChange().After(since) {
		return
	}
	ctx, cancel := quietWakeStepCtx()
	defer cancel()
	np := s.quietWakeNowPlaying(ctx, s.boxHost)
	if !isSelfResume(true, s.userPlayedSince(since), np) {
		return
	}
	if master := s.rejoinReadZoneMaster(ctx, s.boxHost); master != "" {
		return
	}
	if err := s.quietWakeStop(ctx, s.boxHost); err != nil {
		s.logger.Warn("wake: no zone join came after the quiet wake, and the STOP of what the speaker resumed failed",
			"err", err, "source", np.Source, "playStatus", np.PlayStatus)
		return
	}
	s.logger.Info("wake: no zone join came after the quiet wake, stopped what the speaker resumed before its level comes back",
		"source", np.Source, "playStatus", np.PlayStatus)
}

func (s *Server) ensureBoxReady(ctx context.Context) { _ = s.ensureBoxReadyErr(ctx, time.Time{}) }

// ensureBoxReadyErr is ensureBoxReady for the callers that must know whether
// the box actually came back, rather than driving on into a speaker that is not
// answering. Forming a group is the case that pays for this: the wake failing
// is the earliest honest sign that the rest of the drive will fail too. since
// is when that group operation began: a speaker the user switched off after it
// gets no wake toggle. Zero for a play, which always wakes.
func (s *Server) ensureBoxReadyErr(ctx context.Context, since time.Time) error {
	var wakeErr error
	if s.boxHost != "" {
		// Detach from the caller's request context: a slow wake must not be
		// cancellable by the app giving up on the play POST, because the very
		// same r.Context() then drives the SetURI that follows. When the wake
		// (or the pair below) blocked past the app's request timeout, the app
		// cancelled the request and the recall's own PlayURL then ran on an
		// already-cancelled context and failed instantly with "context
		// cancelled" - every preset recall dead on ST20/ST30 (bernd, #252).
		wakeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		wake := func(ctx context.Context) error {
			return boxcli.WakeAndWaitAbort(ctx, s.boxHost, 6*time.Second, s.logger, func() bool { return s.switchedOffSince(since) })
		}
		if s.plainWakeFn != nil {
			wake = s.plainWakeFn
		}
		if err := wake(wakeCtx); err != nil {
			s.logger.Warn("Box could not be woken from STANDBY", "err", err)
			wakeErr = err
		}
		cancel()
	}
	s.refreshPairingInBackground()
	return wakeErr
}

// refreshPairingInBackground is the marge-account half of ensureBoxReady.
func (s *Server) refreshPairingInBackground() {
	if s.autoPair != nil {
		// Fire-and-forget. The marge-account refresh is NOT needed for the
		// UPnP playback that follows, yet the box's :8090 setMargeAccount POST
		// can hang for seconds on some firmwares. Running it inline blocked the
		// recall past the app's request timeout (see above), so run it in the
		// background on its own context and never delay the play on it.
		go func() {
			pairCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			s.autoPair.TriggerNow(pairCtx)
		}()
	}
}

// New creates a new webui server.
func New(addr string, logger *slog.Logger, opts ...Option) *Server {
	s := &Server{addr: addr, logger: logger, queue: newPlayQueue(),
		mirrorKick: make(chan struct{}, 1), memberStartedKick: make(chan struct{}, 1),
		alarmReload: make(chan struct{}, 1)}
	for _, o := range opts {
		o(s)
	}
	s.loadLastPlay()
	// A speaker that was refusing STR's stream before an agent restart still
	// is: the restart hint must not start counting from zero (#2451).
	s.loadRefusal()
	// The folder a standby ended comes back with the track it played (#1765).
	s.loadQueueResume()
	// Where each folder key's folder stopped (#1745).
	s.loadFolderPlaces()
	// If STR itself rebooted the box for an update, stand the automatic power-on
	// resume down briefly so it does not blast the room right after the update
	// (a genuine power outage leaves no marker and resumes as before).
	s.consumeOTARebootMarker()
	// ... unless it was playing when the update arrived: then it carries on
	// once the firmware is back (resume_update.go).
	s.loadUpdateResume()
	// Finish a self-update that rebooted into this agent (selfupdate.go).
	s.resumeSelfUpdate()
	// The hidden game's remote code starts a round through this server, which
	// owns the playback state it has to restore afterwards.
	oled.SetGameStarter(s.startGame)
	return s
}

// Run starts the server and blocks until ctx is cancelled.
//
// Every step that can fail or block emits a phase-marker log at WARN
// level so that even on a `--log-level warn` deployment (or with the
// diagnostic capturing only the tail of /tmp/streborn-agent.log) the
// bundle shows which step the agent reached. Without these markers an
// agent that bound :8090 but silently failed :8888 looked identical
// in the bundle to one that crashed mid-init.
const (
	// See the construction inside Run for why these two and no others.
	agentReadHeaderTimeout = 10 * time.Second
	agentIdleTimeout       = 120 * time.Second
)

func (s *Server) Run(ctx context.Context) error {
	s.logger.Warn("webui phase: Run entered", "addr", s.addr)
	s.baseCtx = ctx
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/manifest.webmanifest", s.handleManifest)
	mux.HandleFunc("/icon.png", s.handleIcon)
	mux.HandleFunc("/share.json", s.handleShare)
	mux.HandleFunc("/api/mobile-beta", s.handleMobileBeta)
	mux.HandleFunc("/icon-large.png", s.handleIconLarge)
	mux.HandleFunc("/api/peers", s.handlePeers)
	mux.HandleFunc("/api/wifi", s.handleWifi)
	mux.HandleFunc("/api/peers/seed", s.handlePeerSeed)
	mux.HandleFunc("/api/peers/forget", s.handlePeerForget)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	// REST API
	mux.HandleFunc("/api/presets", s.handlePresets)
	// Deliberately OUTSIDE the "/api/presets/" prefix. An agent older than this
	// endpoint registers only the prefix, so a move request sent there reaches
	// the per-slot handler, which parses "move" as a slot number and answers
	// 400 "invalid slot, must be 1-6" (1-12 since #1110). The new endpoint answers exactly that
	// sentence for a genuinely out-of-range slot, so the app could not tell an
	// old agent from a real refusal, and guessing wrong runs a destructive
	// two-step fallback. Off the prefix, an old agent has no handler at all and
	// answers a plain 404, which cannot be confused with anything.
	mux.HandleFunc("/api/box/preset-move", s.handlePresetMove)
	mux.HandleFunc("/api/box/preset-swap", s.handlePresetSwap)
	mux.HandleFunc(presetCopyAPIPath, s.handlePresetCopy)
	mux.HandleFunc("/api/box/save-playing", s.handleSavePlaying)
	mux.HandleFunc("/api/presets/", s.handlePresetSlot)
	mux.HandleFunc("/api/play", s.handlePlay)
	mux.HandleFunc("/api/play/", s.handlePlaySlot)
	mux.HandleFunc("/api/pause", s.handlePause)
	mux.HandleFunc("/api/resume", s.handleResume)
	mux.HandleFunc("/api/stop", s.handleStop)
	// Source-aware skip for the phone remote's Previous/Next controls: skips
	// Spotify when it is the live source, otherwise advances the STR play queue.
	mux.HandleFunc("/api/next", s.handleTransportNext)
	mux.HandleFunc("/api/prev", s.handleTransportPrev)
	mux.HandleFunc("/api/queue", s.handleQueue)
	mux.HandleFunc("/api/queue/next", s.handleQueueNext)
	mux.HandleFunc("/api/queue/prev", s.handleQueuePrev)
	mux.HandleFunc("/api/queue/shuffle", s.handleQueueShuffle)
	mux.HandleFunc("/api/queue/repeat", s.handleQueueRepeat)
	mux.HandleFunc("/api/queue/mode", s.handleQueueMode)
	mux.HandleFunc("/api/queue/save-slot", s.handleQueueSaveSlot)
	mux.HandleFunc("/api/queue/server-alive", s.handleQueueServerAlive)
	mux.HandleFunc("/api/status", s.handleStatus)
	// The same answer as JSON, for integrations (nowplaying_json.go).
	mux.HandleFunc("/api/nowplaying", s.handleNowPlaying)
	mux.HandleFunc("/api/position", s.handlePosition)
	mux.HandleFunc("/api/seek", s.handleSeek)
	// Registered on every speaker, also one without a Spotify engine (it
	// answers 409 there): an unregistered path falls through to the index,
	// whose 200 + HTML would read as success.
	mux.HandleFunc("/api/spotify/liked", s.handleSpotifyLiked)
	// Same rule: the app's shuffle and repeat buttons for a Spotify playlist
	// (#2058) get a 409 from a speaker without the engine, never the index.
	mux.HandleFunc("/api/spotify/playmode", s.handleSpotifyPlayMode)
	// Same rule: an app's start of a Spotify playlist, album or artist
	// without a key (#2016) gets a 503 spotify-no-engine, never the index.
	mux.HandleFunc("/api/spotify/play", s.handleSpotifyPlay)
	// Same rule: 409 without the engine.
	mux.HandleFunc("/api/spotify/elsewhere", s.handleSpotifyElsewhere)
	mux.HandleFunc("/api/recent", s.handleRecent)
	// Radio search/browse moved app-side (the app queries radio-browser
	// directly; see the app-first direction). The box no longer serves
	// /api/radio/* and no longer compiles in the radiobrowser package.
	mux.HandleFunc("/api/agent/version", s.handleAgentVersion)
	mux.HandleFunc("/api/agent/update", s.handleAgentUpdate)
	mux.HandleFunc("/api/agent/sidecar", s.handleAgentSidecar)
	mux.HandleFunc("/api/agent/enable-ssh", s.handleAgentEnableSSH)
	mux.HandleFunc("/api/agent/bose-firmware", s.handleBoseFirmware)
	mux.HandleFunc("/api/agent/self-update", s.handleSelfUpdate)
	mux.HandleFunc("/api/agent/ssh", s.handleAgentSSH)
	mux.HandleFunc("/api/us-services", s.handleUSServices)
	mux.HandleFunc("/api/pandora", s.handleUSServices)
	mux.HandleFunc("/api/pandora/account", s.handleNativeAccount("PANDORA"))
	mux.HandleFunc("/api/iheart/account", s.handleNativeAccount("IHEART"))
	mux.HandleFunc("/api/pandora/stations", s.handlePandoraStations)
	mux.HandleFunc("/api/pandora/play", s.handlePandoraPlay)
	// The phone page's stream source browsing (streamsource.go): a SiriusXM
	// server in the home network, the same contract the desktop app reads.
	mux.HandleFunc("/api/streamsource/stations", s.handleStreamSourceStations)
	mux.HandleFunc("/api/streamsource/playback", s.handleStreamSourcePlayback)
	mux.HandleFunc("/api/deezer/account", s.handleDeezerAccount)
	mux.HandleFunc("/api/deezer/recheck", s.handleDeezerRecheck)
	mux.HandleFunc("/api/deezer/play", s.handleDeezerPlay)
	mux.HandleFunc("/api/deezer/household", s.handleDeezerHousehold)
	mux.HandleFunc("/api/deezer/copy", s.handleDeezerCopy)
	mux.HandleFunc("/api/deezer/use-older", s.handleDeezerUseOlder)
	mux.HandleFunc("/api/deezer/login-summary", s.handleDeezerLoginSummary)
	mux.HandleFunc("/api/deezer/kept-login", s.handleDeezerKeptLogin)
	mux.HandleFunc("/api/box/settings", s.handleBoxSettings)
	mux.HandleFunc("/api/box/language", s.handleBoxLanguage)
	mux.HandleFunc("/api/box/name", s.handleBoxName)
	mux.HandleFunc("/api/box/name/repair", s.handleBoxNameRepair)
	mux.HandleFunc("/api/box/volume", s.handleBoxVolume)
	mux.HandleFunc("/api/box/mute", s.handleBoxMute)
	mux.HandleFunc("/api/box/bass", s.handleBoxBass)
	mux.HandleFunc("/api/box/levels", s.handleBoxSpeakerLevels)
	mux.HandleFunc("/api/box/source", s.handleBoxSource)
	mux.HandleFunc("/api/box/power", s.handleBoxPower)
	mux.HandleFunc("/api/region", s.handleRegion)
	mux.HandleFunc("/api/box/wlan", s.handleBoxWLAN)
	mux.HandleFunc("/api/box/wlan/scan", s.handleBoxWLANScan)
	mux.HandleFunc("/api/box/wlan/copy", s.handleBoxWLANCopy)
	mux.HandleFunc("/api/box/wlan/networks", s.handleBoxWLANNetworks)
	mux.HandleFunc("/api/box/wlan/forget-others", s.handleBoxWLANForgetOthers)
	mux.HandleFunc("/api/box/reboot", s.handleBoxReboot)
	mux.HandleFunc("/api/box/restart", s.handleSpeakerRestart)
	mux.HandleFunc("/api/box/remove-conflicting-mod", s.handleRemoveConflictingMod)
	mux.HandleFunc("/api/box/restore-cloud-url", s.handleRestoreCloudURL)
	mux.HandleFunc("/api/box/start-volume", s.handleStartVolume)
	mux.HandleFunc("/api/box/max-volume", s.handleMaxVolume)
	mux.HandleFunc("/api/box/station-volume", s.handleStationVolume)
	mux.HandleFunc("/api/favorites", s.handleFavorites)
	// The household's saved songs (#2686): a thumbs up on radio or a
	// library song keeps artist and title (savedsongs.go).
	mux.HandleFunc("/api/saved-songs", s.handleSavedSongs)
	mux.HandleFunc("/api/favorites/order", s.handleFavoriteOrder)
	mux.HandleFunc("/api/stream/title-swap", s.handleTitleSwap)
	mux.HandleFunc("/api/box/foreign-influence", s.handleForeignInfluence)
	mux.HandleFunc("/api/box/wake", s.handleBoxWake)
	mux.HandleFunc("/api/box/airplay-opt", s.handleBoxAirplayOpt)
	mux.HandleFunc("/api/box/resume-on-power-on", s.handleResumeOnPowerOn)
	mux.HandleFunc("/api/box/folder-keys-from-top", s.handleFolderKeysFromTop)
	mux.HandleFunc("/api/box/display-track", s.handleDisplayTrack)
	mux.HandleFunc("/api/box/display-cover", s.handleDisplayCover)
	mux.HandleFunc("/api/box/led", s.handleBoxLed)
	mux.HandleFunc("/api/box/display-clock", s.handleDisplayClock)
	mux.HandleFunc("/api/box/standby-clock", s.handleStandbyClock)
	mux.HandleFunc("/api/box/display-messages", s.handleDisplayMessages)
	mux.HandleFunc("/api/box/display-splash", s.handleDisplaySplash)
	mux.HandleFunc("/api/box/display-notices", s.handleDisplayNotices)
	mux.HandleFunc("/api/box/identify", s.handleIdentify)
	mux.HandleFunc("/api/box/blockfall", s.handleBlockfallScores)
	mux.HandleFunc("/api/box/blockfall/screenshot.png", s.handleBlockfallScreenshot)
	mux.HandleFunc("/api/box/arcade", s.handleArcade)
	mux.HandleFunc("/api/box/arcade/screenshot.png", s.handleArcadeScreenshot)
	mux.HandleFunc(displayMsgAudioPath, s.handleDisplayMessageAudio)
	mux.HandleFunc("/api/box/mediaservers", s.handleMediaServers)
	mux.HandleFunc("/api/library/search", s.handleLibrarySearch)
	mux.HandleFunc("/api/library/servers", s.handleLibraryServers)
	mux.HandleFunc("/api/library/browse", s.handleLibraryBrowse)
	mux.HandleFunc("/api/library/locate", s.handleLibraryLocate)
	mux.HandleFunc("/api/queue/replay-card", s.handleQueueReplayCard)
	mux.HandleFunc("/api/library/play-folder", s.handleLibraryPlayFolder)
	// A music stick in the speaker, served as a ContentDirectory (usbmusic.go).
	mux.HandleFunc("/usb/", s.handleUSB)
	// A library file whose media server sends no length, served to the
	// speaker with one (filerelay.go, #2563).
	mux.HandleFunc(fileRelayPath, s.handleFileRelay)
	mux.HandleFunc("/api/box/presets", s.handleBoxPresets)
	mux.HandleFunc("/api/box/presets/recall", s.handleBoxPresetRecall)
	mux.HandleFunc("/api/box/snapshot", s.handleBoxSnapshot)
	mux.HandleFunc("/api/box/snapshot/restore", s.handleBoxSnapshotRestore)
	mux.HandleFunc("/api/announce", s.handleAnnounce)
	// The clip in the body instead of behind a URL: how a group
	// announcement reaches the other speakers, and an app's upload (#2007).
	mux.HandleFunc("/api/announce/clip", s.handleAnnounceClip)
	mux.HandleFunc("/announce/audio", s.handleAnnounceAudio)
	mux.HandleFunc("/api/box/battery", s.handleBattery)
	for _, g := range oled.Games {
		mux.HandleFunc("/game/"+g.ID+".wav", s.handleBlockfallMusic)
		mux.HandleFunc("/game/"+g.ID+"-over.wav", s.handleBlockfallMusic)
	}
	mux.HandleFunc("/api/box/sync-presets", s.handleBoxSyncPresets)
	mux.HandleFunc("/api/box/zone", s.handleBoxZone)
	mux.HandleFunc("/api/box/balance", s.handleBoxBalance)
	mux.HandleFunc("/api/box/zone/volume", s.handleZoneVolume)
	mux.HandleFunc("/api/box/zone/mute", s.handleZoneMute)
	mux.HandleFunc("/api/box/sleep", s.handleSleep)
	mux.HandleFunc("/api/box/zone/member", s.handleZoneMember)
	mux.HandleFunc("/api/box/zone/purge", s.handleZonePurge)
	mux.HandleFunc("/api/box/zone/permanent", s.handleZonePermanent)
	mux.HandleFunc("/api/group/master-key", s.handleGroupMasterKey)
	mux.HandleFunc("/api/group/member-started", s.handleGroupMemberStarted)
	mux.HandleFunc("/api/group/now-playing", s.handleGroupNowPlaying)
	mux.HandleFunc("/api/box/zone/stereo-name", s.handleStereoName)
	mux.HandleFunc(phoneStereoPath, s.handlePhoneStereo)
	mux.HandleFunc("/api/box/group", s.handleBoxGroup)
	mux.HandleFunc("/api/marge/group", s.handleMargeGroupDoc)
	mux.HandleFunc("/api/webhooks", s.handleWebhooks)
	mux.HandleFunc("/api/webhooks/test", s.handleWebhooksTest)
	mux.HandleFunc("/api/groupkeys", s.handleGroupKeys)
	mux.HandleFunc("/api/groupkeys/run", s.handleGroupRun)
	mux.HandleFunc("/api/groupkeys/autostart", s.handleGroupAutostart)
	mux.HandleFunc("/api/keyactions", s.handleKeyActions)
	mux.HandleFunc("/api/display/sleep", s.handleDisplaySleep)
	mux.HandleFunc("/api/alarms", s.handleAlarms)
	mux.HandleFunc("/api/stick/status", s.handleStickStatus)
	mux.HandleFunc("/api/debug/state", s.handleDebugState)

	// LOCAL_INTERNET_RADIO: the adapter endpoints the BMX service registry
	// points at, so the box can resolve and play a native radio ContentItem
	// (see lir.go).
	mux.HandleFunc("/lir/", s.handleLIRStation)
	mux.HandleFunc("/core02/svc-bmx-adapter-orion/prod/orion/station", s.handleOrionStation)
	mux.HandleFunc("/core02/svc-bmx-adapter-orion/prod/orion/token", s.handleOrionToken)
	mux.HandleFunc("/api/debug/marge-lab", s.handleMargeLab)
	mux.HandleFunc("/api/debug/native-preset-probe", s.handleNativeProbe)
	mux.HandleFunc("/api/debug/hold-save-test", s.handleHoldSaveTest)
	// Radio service icons the BMX registry points the speaker at. Must be a
	// real route: without it these fall through to the catchall and the speaker
	// receives an HTML page where it asked for an image.
	mux.HandleFunc(bmxIconPrefix, s.handleBMXIcon)
	// BMX adapter paths outside orion (TuneIn and anything the speaker asks
	// for that is not implemented): logged, and answered in JSON, never with
	// the index page (see bmxforensic.go).
	mux.HandleFunc(bmxPrefix, s.handleBMX)
	// Station artwork over plain HTTP: the speaker cannot fetch https itself.
	mux.HandleFunc(artProxyPath, s.handleArt)
	mux.HandleFunc("/api/debug/probe", s.handleDebugProbe)
	mux.HandleFunc("/api/debug/spotify-busy-check", s.handleSpotifyBusyCheck)

	// Stream proxy: stable URLs for radio streams with token expiry.
	// See internal/streamproxy for details.
	if s.streamProxy != nil {
		s.streamProxy.Register(mux)
	}
	if s.spotifyStream != nil {
		// .ogg suffix matters: the Bose UPnP renderer keys playability off
		// the URL extension and rejects an extensionless Ogg stream
		// (INVALID_SOURCE) even with audio/ogg Content-Type + protocolInfo.
		mux.HandleFunc("/spotify/stream.ogg", s.spotifyStream)
		// Per-slot aliases (same single stream, distinct URLs) so the box can
		// store a UNIQUE location per Spotify preset. Without this, two Spotify
		// presets share the identical location and the box drops one of them
		// (observed: slot 1 vanished when 1 and 6 both used /spotify/stream.ogg).
		// Row-2 slots (7..12, #1110) never reach the box's list, but an app
		// recall or a double press plays them through the same per-slot URL.
		for slot := 1; slot <= presets.MaxSlot; slot++ {
			mux.HandleFunc(fmt.Sprintf("/spotify/stream-%d.ogg", slot), s.spotifyStream)
		}
	}
	if s.spotifyInfo != nil {
		mux.HandleFunc("/spotify/info", s.spotifyInfo)
	}
	if s.spotifyQuality != nil {
		mux.HandleFunc("/spotify/quality", s.spotifyQuality)
	}
	if s.spotifyExportCred != nil || s.spotifyImportCred != nil || s.spotifyForgetLogins != nil {
		mux.HandleFunc("/spotify/credential", s.handleSpotifyCredential)
		// Alias: the desktop app's preset-copy flow called this spelling for
		// weeks while only /spotify/credential was served; the catch-all index
		// answered it with 200 + HTML, which read as success and silently
		// transferred nothing (the "Spotify preset needs the app once" field
		// reports). Serve both so no client generation can fall through to the
		// index again.
		mux.HandleFunc("/api/spotify/credential", s.handleSpotifyCredential)
	}
	if s.spotifyForgetLogin != nil {
		mux.HandleFunc("/api/spotify/forget-login", s.handleSpotifyForgetLogin)
	}

	// Bound the two phases a peer can stall in, and only those two (#434).
	//
	// Without a header timeout, a peer that accepts the connection and then
	// says nothing holds a handler goroutine for as long as it likes. On a
	// whitelisted chassis the firmware REDIRECT can leave exactly that kind of
	// half open connection behind, and the symptom is nasty: the port still
	// accepts, so the speaker looks reachable, while nothing is served, the
	// hardware keys stop working, and no diagnostic can be captured because
	// capturing one needs this very server. The marge servers have had a
	// header timeout since they were written; this one never did.
	//
	// ReadTimeout and WriteTimeout are deliberately NOT set. This server also
	// carries the radio stream proxy and the Spotify audio passthrough, which
	// are meant to run for hours, and it receives the agent and engine uploads,
	// which are 13 and 16 MB over a speaker Wi-Fi link. Either timeout would
	// cut the music or fail an update, so the fix is limited to the phases that
	// are genuinely bounded: reading the request head, and sitting idle between
	// keep alive requests.
	srv := &http.Server{
		Addr:              s.addr,
		Handler:           corsMiddleware(newCrossOriginGuard(s.logger).handler(s.noteUserCommands(mux))),
		ReadHeaderTimeout: agentReadHeaderTimeout,
		IdleTimeout:       agentIdleTimeout,
	}
	s.logger.Warn("webui phase: mux ready, calling ListenTCP", "addr", s.addr)
	// SO_REUSEADDR so the agent can rebind after a watchdog respawn
	// while the previous listener is still in TIME_WAIT.
	ln, err := netutil.ListenTCP(ctx, s.addr)
	if err != nil {
		s.logger.Error("webui phase: ListenTCP failed", "addr", s.addr, "err", err)
		return fmt.Errorf("webui listen %s: %w", s.addr, err)
	}
	s.logger.Warn("webui phase: ListenTCP succeeded, starting Serve", "addr", s.addr, "local", ln.Addr().String())
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()
	// The alarm scheduler outlives every request, so it hangs off the server's
	// context rather than any one of them. It returns on ctx.Done.
	go s.runAlarms(ctx)
	go s.keepLedIntensity(ctx)

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("webui server: %w", err)
	}
}

// allowedCORSOrigins are the browser origins permitted to READ this agent's
// answers. Only the desktop app's webview is in it: Wails serves the frontend
// from wails://wails on macOS and Linux and from http://wails.localhost on
// Windows (WebView2).
//
// The phone remote is deliberately absent, and needs to be: it is served BY
// this agent and fetches relative paths, so it is same-origin and CORS never
// enters into it.
var allowedCORSOrigins = map[string]bool{
	"wails://wails":           true,
	"http://wails.localhost":  true,
	"https://wails.localhost": true,
	// `wails dev` serves the frontend from its own dev server on this fixed
	// port (desktop-app/README.md), so leaving it out would break the
	// maintainer's own build the moment this shipped. One exact port, not
	// localhost in general: a page served from any other local port is as
	// foreign as one on the open web.
	"http://localhost:34115": true,
	"http://127.0.0.1:34115": true,
	// Inside the `wails dev` WINDOW (not a browser tab on the dev server)
	// Wails appends the dev-server port to the webview host, so the window's
	// origin is wails.localhost:34115 (WebView2) or wails://wails.localhost:34115
	// (WKWebView, WebKitGTK). Without these the dev window's direct writes to a
	// speaker (mute, zone mute, every boxFetch POST/PUT) answer 403.
	"http://wails.localhost:34115":  true,
	"wails://wails.localhost:34115": true,
}

// corsMiddleware lets the desktop app's webview read this agent's answers, and
// nobody else.
//
// It used to answer every request with "Access-Control-Allow-Origin: *", which
// is the agent telling the browser that ANY page may read the body. That is not
// a theoretical grant. A user opens some website; its JavaScript runs in their
// browser, which sits on their own LAN; it fetches http://<speaker>:17008/... ;
// the request passes every LAN check because it genuinely comes from the LAN;
// and the star then hands the page the answer. The same-origin policy exists to
// stop exactly that, and the star switched it off.
//
// Measured on a live speaker 2026-09-15: GET /spotify/credential with a foreign
// Origin answered 200 with the reusable Spotify Connect login.
//
// So: a request with NO Origin is not a browser cross-origin read at all (a Go
// client, curl, a same-origin page load) and is served as before. A request
// whose Origin we know gets permission. Any other origin is still SERVED, it
// simply gets no permission header, so the browser refuses to hand the body to
// the page. Nothing that worked stops working; only the reading stops.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Two endpoints also answer another speaker's page: the self-update,
		// so the phone can update every speaker from one page
		// (selfupdate_phone.go), and the stereo pair, whose two halves cannot
		// reach each other's agents (phonestereo.go). Every other path keeps
		// the rule below.
		if (r.URL.Path == selfUpdateAPIPath || r.URL.Path == phoneStereoPath) && selfUpdateCORS(w, r) {
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" && allowedCORSOrigins[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			// Vary, because the answer now differs per origin and a cache that
			// forgot this would hand one origin's permission to another.
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			// A preflight from an origin we do not know is refused here rather
			// than answered with a silent 204: without the permission headers
			// the browser blocks it anyway, and 403 says why in a network log.
			if origin != "" && !allowedCORSOrigins[origin] {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireMethod responds 405 and returns false unless the request method is one
// of the allowed ones, so a handler can guard the method in a single line.
func requireMethod(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for _, m := range allowed {
		if r.Method == m {
			return true
		}
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

// decodeJSONRequest decodes a JSON request body (bounded by maxBytes) into v,
// responding 400 with the parse error on failure. Returns false when the caller
// should stop handling the request.
func decodeJSONRequest[T any](w http.ResponseWriter, r *http.Request, maxBytes int64, v *T) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes)).Decode(v); err != nil {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}
