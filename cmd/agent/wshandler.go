// presetWsHandler reacts to events on the Bose WebSocket (gabbo) bus:
// hardware preset recall, playback verification, and standby bookkeeping.

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
	"github.com/JRpersonal/streborn/internal/autopair"
	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/boxws"
	"github.com/JRpersonal/streborn/internal/groupkeys"
	"github.com/JRpersonal/streborn/internal/keyactions"
	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recallintent"
	"github.com/JRpersonal/streborn/internal/spotify"
	"github.com/JRpersonal/streborn/internal/upnp"
	"github.com/JRpersonal/streborn/internal/webhooks"
	"github.com/JRpersonal/streborn/internal/webui"
)

// presetWsHandler implements boxws.Handler and, on a hardware preset
// button press, calls the UPnP renderer with the stream URL from the preset store.
type presetWsHandler struct {
	logger   *slog.Logger
	store    *presets.Store
	renderer *upnp.Renderer
	autoPair *autopair.Manager
	boxHost  string
	// resync is the reconciler's ask scheduler: where a dead key, a re-login
	// or a wake asks for a full re-sync of the hardware keys. Nil in tests
	// that do not look at the ask, which then goes nowhere.
	resync *resyncAsks
	// firstPress tracks the last native preset activation so a playback
	// failure just after it can be answered with one more press.
	firstPress firstPressRescue
	// playingNow answers whether the speaker is producing audio right now, so
	// a rescue press stands down when the box found its feet by itself.
	playingNow func(context.Context) bool
	// sourceAndPlaying reads the active source and whether audio flows, for
	// the rescue of a press that fell back to Bluetooth/AUX: music on that
	// input is not the speaker having found its feet. nil falls back to
	// playingNow.
	sourceAndPlaying func(context.Context) (src string, playing, ok bool)
	// stationActivity reports the latest moment a native station was resolved
	// (webui LastStationResolve) or its stream fetched (stream proxy), so the
	// first-press rescue can tell a press the firmware never acted on. nil
	// means "never seen".
	stationActivity func() time.Time
	// wokenForClipSince reports whether an announcement or the game that woke
	// the speaker had it after t (webui.WokenForClipSince); the first press
	// rescue stands down then.
	wokenForClipSince func(t time.Time) bool
	spotify           *spotify.Manager
	// onUserStop is invoked when the box reports a deliberate playback stop
	// over gabbo (STOP_STATE). Wired to webui.NoteUserStop so the auto-re-push
	// does not fight a wanted stop. nil-safe.
	onUserStop func()
	// lastUserActivity reports when the box last emitted a userActivityUpdate
	// (any physical key on the box or IR remote). Wired to
	// boxws.Client.LastUserActivity; nil-safe. The volume restore consults it
	// so a level the user chose BY HAND during a recall recovery is never
	// overridden.
	lastUserActivity func() time.Time
	// lastUserStop is when OnUserStop last fired (guarded by lastUserStopMu).
	// The hardware recall verifies (verifyPlayURL / verifySpotifyPlaying)
	// compare it against their recall start so a deliberate stop DURING the
	// verify window stands the re-push down instead of being overridden --
	// stop-after-recall-start, mirroring the webui side's stand-down, not a
	// rolling window (an older stop must not suppress a recall the user just
	// asked for).
	lastUserStopMu sync.Mutex
	lastUserStop   time.Time
	// lastSourceReject is when the box last rejected STR's UPnP source with a 1036
	// UpnpRcvdContentItemInWrongState (a preset->preset switch racing the previous
	// source's teardown). verifySpotifyPlaying consults it so it re-points instead
	// of standing down on the box's "attached + buffering" appearance while the box
	// is actually stuck on that rejection and never plays (ST30 4->5, 2026-07-14).
	sourceRejectMu   sync.Mutex
	lastSourceReject time.Time
	// lastOwnWake reports when STR itself last sent `sys power` to wake the
	// speaker out of standby (boxcli.LastWakeToggle). OnSourceRejected reads it
	// to tell the firmware's own power-on resume 1036 from a lost Bose session.
	// nil-safe: without it every 1036 is treated as a lost session.
	lastOwnWake func() time.Time
	// onRemoteSkip advances playback on a hardware remote Next/Prev key, source-
	// aware (Spotify or the STR play queue). Wired to webui.TransportSkip so the
	// hardware keys use the same skip logic as the phone remote; without it a
	// folder skip stalled until the current track ended naturally (#300). nil-safe.
	onRemoteSkip func(ctx context.Context, forward bool) (string, error)
	// webhooks fires the user-configured HTTP request on a "thumb" trigger (a
	// lone userActivityUpdate, see OnThumbActivity). nil-safe.
	webhooks *webhooks.Store
	// groupKeys holds the saved groups bound to the thumbs keys (#863). A
	// physical press of a bound key toggles its group instead of firing the
	// key's webhook. nil-safe.
	groupKeys *groupkeys.Store
	// keyActions holds the built-in actions bound to the thumbs keys and AUX
	// (the sleep timer, snooze, the bass steps). A physical press of a bound key runs its
	// action instead of firing the key's webhook. nil-safe.
	keyActions *keyactions.Store
	// onSleepKey steps the sleep timer (webui.SleepKeyPress). nil-safe.
	onSleepKey func()
	// onBassKey moves the bass one step (webui.BassKeyPress), for a thumbs
	// key bound to bassUp or bassDown. nil-safe.
	onBassKey func(action string)
	// onSleepFixedKey arms the sleep timer for a fixed length or switches it
	// off (webui.SleepFixedKeyPress, #1242). nil-safe.
	onSleepFixedKey func(minutes int)
	// onPlayModeKey switches shuffle or steps repeat on a Spotify playlist
	// (webui.PlayModeKeyPress, #1679). nil-safe.
	onPlayModeKey func(action string)
	// onLikeKey saves the playing Spotify song to Liked Songs
	// (webui.LikeKeyPress, #1165): thumbs up with nothing else on the key.
	// onUnlikeKey removes it (webui.UnlikeKeyPress): thumbs down with
	// nothing else on the key. Both nil-safe.
	onLikeKey   func()
	onUnlikeKey func()
	// onThumbKey answers a thumbs key the key trace named
	// (webui.ThumbsKeyPress): on radio and library songs it saves the song
	// or takes the last save back (#2686), on Spotify it likes or unlikes
	// (#1165). bound says the key carries something else too, which then
	// runs as well. When set it takes the place of onLikeKey/onUnlikeKey.
	// nil-safe.
	onThumbKey func(up, bound bool, origin string)
	// onThumbFrame counts a bare gabbo frame the key trace did not explain,
	// for the saved-songs diagnostic (webui.NoteThumbFrame). nil-safe.
	onThumbFrame func()
	// onTrackKey answers Next or Previous as the key trace reports them
	// (webui.RemoteTrackKey): a radio key steps to the next one (#1619), and
	// a Spotify or queue press the gabbo skip frame missed still skips.
	// nil-safe.
	onTrackKey func(forward bool)
	// onRemoteKey tells the members of this speaker's permanent group about a
	// remote press here (webui.NotifyMembersOfRemoteKey, groupoverride.go).
	// Blocking; called off the key reader. nil-safe.
	onRemoteKey func(key string)
	// onSnoozeKey snoozes a ringing alarm (webui.AlarmSnoozePress), for a
	// thumbs key bound to snooze. AUX reaches it through onAlarmSource.
	// nil-safe.
	onSnoozeKey func(key string)
	// onAuxSnoozeKey is the AUX key named by the key trace (AUX_INPUT) while
	// AUX carries snooze (webui.AlarmAuxKeyPress). nil-safe.
	onAuxSnoozeKey func()
	// onAlarmSource hands every source change to the alarm clock
	// (webui.AlarmSourceChanged): STANDBY ends a ringing alarm, and the switch
	// to AUX is the AUX key, which snoozes when it carries snooze. nil-safe.
	onAlarmSource func(from, to string)
	// onBoxSource and onBoxVolume hand the source edges and the volume
	// frames to the webui's muted wake for a new play
	// (webui.NoteBoxSourceChanged / NoteBoxVolumeLevel, #1557). Must not
	// block. nil-safe.
	onBoxSource func(from, to string)
	// onUserActivity hands the arrival time of every key frame to the webui,
	// which tells a switch-off during the deferred resume's push by it
	// (webui.NoteUserActivity, #487). Must not block. nil-safe.
	onUserActivity func(at time.Time)
	onBoxVolume    func(level int)
	// onBoxSourceLeft hands every source change, with the sourceAccount of
	// the source left, to the webui, which remembers the console input
	// (a CineMate's TV) STR's playback took over and hands it back on Stop
	// (webui.NoteBoxSourceLeft, #2591). Must not block. nil-safe.
	onBoxSourceLeft func(from, fromAccount, to string)
	// onBoxMute hands the mute flag of a volume frame to the webui, which
	// serves it to the phone remote on /api/status (webui.NoteBoxMute,
	// #1748). Must not block. nil-safe.
	onBoxMute func(muted bool)
	// onAudioPlaying hands the play-state edge on any source to the webui's
	// Wi-Fi signal history (webui.NoteWifiAudioPlaying, #1587). Must not
	// block. nil-safe.
	onAudioPlaying func(playing bool)
	// onVolumeKey hands a volume key a person pressed on the speaker or its
	// remote, as the key trace decoded it, to the webui
	// (webui.NoteBoxVolumeKey): in a permanent group the main speaker's volume
	// keys move the members, and where the trace names the key it is the
	// proof that a person pressed it. Must not block. nil-safe.
	onVolumeKey func(name string, released, hasRelease bool, at time.Time)
	// keyTrace follows the speaker's own key trace (internal/boxlog). When it
	// runs, the per-key webhooks fire from its decoded events (OnKeyEvent) and
	// the bare-frame thumb heuristic stands down. nil-safe.
	keyTrace *boxlog.Reader
	// holdSaver turns a held preset key into a save of what STR plays, for
	// the UPnP pushes the firmware refuses to store itself (holdsave.go).
	// nil-safe.
	holdSaver *holdSaver
	// powerGate dedupes the standby/wake transitions between the gabbo bus
	// and the syslog ring (powergate.go). Zero value ready.
	powerGate powerGate
	// strSourceRecently reports whether STR's own UPnP source is, or moments
	// ago was, the box's active source: the dispatcher's own gate for a
	// standby entry, applied to a standby read from the syslog ring. Wired
	// to boxws.Client.UPnPActiveRecently. nil means "assume yes".
	strSourceRecently func() bool
	// busLive reports whether the gabbo WebSocket is up, in which case a
	// standby read from the syslog ring waits for the bus's own report before
	// it is acted on (powergate.go). Wired to boxws.Client.Connected. nil
	// means "assume down": the ring delivers at once.
	busLive func() bool
	// busAwakeFor reports whether the bus has had the speaker on (a real
	// source, no standby flap) for at least the given time, and the source
	// it last named. A wake the syslog ring logs without a standby before
	// it is ignored while this holds (powergate.go). Wired to
	// boxws.Client.AwakeFor. nil means "do not know": the ring's wake is
	// delivered as before.
	busAwakeFor func(d time.Duration) (string, bool)
	// seedBusSource hands the bus's source tracker the source the reconnect
	// probe read, for as long as no frame has named one (an agent restart
	// starts it empty). Wired to boxws.Client.SeedSource. nil = not seeded.
	seedBusSource func(src string) bool
	// wakeChecks carries the check of a switch out of standby from the
	// source hook to the standby-exit hook of the same frame (phantomwake.go).
	// Zero value ready.
	wakeChecks wakeChecks
	// margeGroupClear drops STR's stereo-pair record for this speaker. Called
	// when the BOX itself reports its pair torn down, which is how a teardown
	// done in the Bose app (or one that reached only the other member) reaches
	// STR at all. nil-safe.
	margeGroupClear func(reason string)
	// zoneChanged tells the webui what the BOX itself just announced about its
	// zone (the master, empty when the zone is gone). A dissolve records the
	// contradiction against STR's stored group document, which is only dropped
	// once a live /getZone on a resume path agrees; a frame that names a master
	// withdraws that doubt again, because the firmware also emits a dissolve on
	// its way through a group change. See webui.NoteBoxZoneState. nil-safe.
	zoneChanged func(master string)
	// zoneMembers hands the same frame on with the members it lists, so the
	// main speaker of a group can tell them what plays and a member knows
	// whose track to show (webui.NoteBoxZoneMembers, #1465).
	zoneMembers func(master string, members []boxapi.ZoneMember)
	// noteLastPlay records a hardware-preset recall as the webui's lastPlay so
	// the auto-re-push and the wake-resume know what to resume (the hardware path
	// plays straight through the renderer, bypassing the webui's own lastPlay).
	// Returns the new recall generation for the supersession check below.
	// Wired to webui.NoteLastPlay. nil-safe.
	noteLastPlay func(boxURL, title, art, mime string) uint64
	// noteNativeLastPlay records a station the FIRMWARE activated by itself
	// (a native radio preset). Same record as noteLastPlay, marked as not
	// started through STR, so a group wake can tell the speaker's power-on
	// resume apart from music the user chose. Wired to
	// webui.NoteNativeLastPlay; falls back to noteLastPlay when nil.
	noteNativeLastPlay func(boxURL, title, art, mime string) uint64
	// recallGenFn reads the webui's current recall generation. A hardware
	// verify captures the generation its own noteLastPlay returned and stands
	// down as soon as the live value moves on: a newer play (second hardware
	// press or an app recall) supersedes the old loop, which otherwise kept
	// re-pushing its stale URL over the user's newest choice for up to ~26s
	// ("pressed 2, got 1"). The soft path has had exactly this guard
	// (verifyRecall's recallGen) all along. Wired to webui.RecallGeneration.
	// nil-safe.
	recallGenFn func() uint64
	// slotPressSinceFn reports whether an app recall (POST /api/play/<slot>,
	// Home Assistant, an alarm) arrived after a given moment, before it has
	// moved the recall generation. Wired to webui.SlotPressSince. nil-safe.
	slotPressSinceFn func(time.Time) bool
	// pressSeq orders the hardware presses themselves. It is bumped on the
	// gabbo read loop (strictly in press order) before the slow recall work is
	// handed to a goroutine, so a stale recall goroutine can recognise that a
	// newer press exists even before either has reached noteLastPlay.
	pressSeq atomic.Uint64
	// keyRecall is the Spotify key recall that is loading right now
	// (keyrecall.go). Zero value ready.
	keyRecall keyRecallState
	// Wedge detection hooks (webui.NoteRecallExhausted / NoteBoxHealthy): the
	// hardware recall path reports exhausted/successful verifies so the
	// power-cycle hint also fires when the user only uses the preset keys.
	noteRecallExhausted func()
	// showDisplayMessage puts a short message on the speaker display when a
	// key cannot play (webui.ShowKeyMessage; it applies every guard itself:
	// display model, standby, something playing, repeat limit). nil = off.
	showDisplayMessage func(kind webui.DisplayMsgKind)
	noteBoxHealthy     func()
	appStoppedSince    func(time.Time) bool // pause or stop in the app or on the phone page
	switchedOffSince   func(time.Time) bool // switched off in the app, on the phone page or by the sleep timer
	ringOff            ringPowerOff         // newest standby the system log reported (pressovertaken.go)
	// noteSpeakerRefusal counts a Spotify key the speaker refused (1036) and
	// never played toward the restart hint (webui.NoteSpeakerRefusedStream,
	// #2451). nil-safe.
	noteSpeakerRefusal func(kind string)
	// noteRecentPreset records a hardware-preset press into the recently-played
	// ring (#135). Wired to webui.NoteRecentPreset. nil-safe.
	noteRecentPreset func(presets.Preset)
	// repushAfterRecall re-pushes the slot's Spotify stream once a hardware
	// recall's track boundary lands, and only when stale pre-boundary audio
	// reached the box's attachment despite the armed cut (the app path runs
	// the identical gate). Blocking; called in a goroutine. Wired to
	// webui.ReattachAfterSpotifyRecall. nil-safe.
	repushAfterRecall func(gen uint64, started time.Time, slot int, armedAt time.Time)
	// onPowerWake is invoked when the box leaves standby on a power press: a
	// powerStateUpdated on firmware that sends it, or the DO_NOT_RESUME selection
	// restore on firmware that does not (Portable/taigan). Resumes the last
	// station, the Bose-style power-on preset. Wired to webui.ResumeLastPlay, which
	// is gated by the per-box opt-out and a zone-membership self-wake guard.
	// nil-safe.
	onPowerWake func()
	// onBoxReconnect fires after the gabbo WS (re)connects. After a deep/overnight
	// standby the box wakes and emits its first preset/now-selection frame before
	// STR has reconnected, so the press is lost and nothing plays until a second
	// press (#183). This recovers that stuck wake. Wired to
	// webui.RecoverAfterReconnect, which reuses the power-on resume guards. nil-safe.
	onBoxReconnect func()
	// onStandbyExit fires when the box leaves STANDBY (the user switched it on).
	// Wired to webui.Server.RunDeferredResume so a stream the firmware dropped
	// while the box was off comes back on the user's own wake. nil-safe.
	onStandbyExit func()
	// onEnterStandby fires when STR's UPnP source drops to STANDBY (a power-off
	// seen over gabbo). It clears the box transport so ST20 (scm) firmware that
	// oscillates UPNP<->STANDBY does not switch the speaker back on (#197). Wired to
	// webui.HandleEnterStandby, which is zone-guarded and debounced. nil-safe.
	onEnterStandby func()
	// onSourcePlaying fires when the box switches to a streaming source (any
	// music start, hardware key and Spotify Connect included). Wired to
	// webui.KickDefaultGroup so a persisted default group re-forms the moment
	// its master starts music (#70). nil-safe; the webui side debounces.
	onSourcePlaying func()
	// onSetupAPRaised fires when the firmware raises its own setup access
	// point (<setupAPUpdated>true</>), the firmware's own unambiguous word
	// that the speaker is about to leave the LAN (#873). Wired at the
	// composition root to record the episode and clear the SETUP source at
	// once. nil-safe.
	onSetupAPRaised func()
	// recentlyPoweredOff reports whether STR saw this box drop UPNP->STANDBY within
	// the bounce window. The hardware-preset recall verify (verifyPlayURL) checks it
	// so it does NOT re-push the stream when the user powered the box off mid-recall
	// (the box reads "not playing" because it is in standby), which on scm ST20
	// firmware switched the speaker back on (#197). Wired to webui.RecentlyPoweredOff.
	// nil-safe.
	recentlyPoweredOff func() bool
	// standbyStopAfter is the absolute variant of recentlyPoweredOff: it reports
	// a power-off strictly AFTER the given time (the press). The rolling 6s
	// window could expire between two verify ticks and let a re-push wake the
	// powered-off box after all; the absolute stamp cannot. Preferred when
	// wired; recentlyPoweredOff stays as the fallback. Wired to
	// webui.StandbyStoppedAfter. nil-safe.
	standbyStopAfter func(t time.Time) bool
	// noteBoxPresets records the box's OWN preset list (gabbo presetsUpdated),
	// including foreign sources like Deezer that STR did not set, into the webui
	// so the app can show and preserve them (Option C). Wired to
	// webui.NoteBoxPresets. nil-safe.
	noteBoxPresets func([]boxws.BoxPreset)
	// recallSlot lets the webui claim a hardware preset press for a queue preset
	// (a saved DLNA folder): it returns true and starts the play-queue when the
	// slot is a queue preset, false otherwise so the single-track recall below
	// still runs. The queue lives in webui, so the queue start happens there.
	// press carries when the selection arrived and the key trace that tells a
	// person pressing the key from the speaker selecting it by itself, which
	// decides whether a press on the key of the folder that plays skips a
	// track. Wired to webui.Server.RecallSlotPress. nil-safe.
	recallSlot func(ctx context.Context, slot int, press webui.SlotPress) bool
	// noteUserPlay records a hardware preset press as an explicit user play in
	// the webui: it clears the deliberate-stop latches (a press outranks any
	// earlier stop, #419) and anchors the standby-flip discriminator. Wired to
	// webui.Server.NoteUserPlay. nil-safe.
	noteUserPlay func()
	// noteKeyPress tells the webui which slot a preset key press plays, so a
	// grab-back by the speaker's own Bose Spotify right after it is undone
	// (webui nativespotifyguard.go). Wired to webui.Server.NoteKeyPress.
	// nil-safe.
	noteKeyPress func(slot int, arrived time.Time)
	// noteSpotifyKeyOutcome and noteSpotifyKeyNoLogin tell the apps what a
	// Spotify key press ended with, since a hardware press has no app answer
	// of its own (webui keyoutcome.go, #2318). Wired to
	// webui.Server.NoteSpotifyKeyOutcome and NoteSpotifyKeyNoLogin. nil-safe.
	noteSpotifyKeyOutcome func(slot int, playErr error, since time.Time)
	noteSpotifyKeyNoLogin func(slot int)
	// Test seams over the box CLI / now_playing probes. nil = the real
	// implementations (boxcli.WakeAndWait, boxcli.PowerOn, boxPlayingURL,
	// boxNowPlayingSource); the verify tests stub them so wake ordering and
	// the stuck-source nudge are assertable without hardware.
	wakeBox      func(ctx context.Context, host string) error
	sysPowerFn   func(ctx context.Context, host string) error
	boxPlayingFn func(url string) bool
	boxSourceFn  func() string
	// boxSummaryFn seams the now_playing settle probe (boxNowPlayingSummary)
	// the verify logs on success/exhaustion. nil = real :8090 fetch.
	boxSummaryFn func() (source, itemName, playStatus string)
	// boxOnSpotifyFn seams the "is the box on STR's Spotify stream" probe
	// (boxPlayingSpotify) the Spotify wrong-state repair reads. nil = real
	// :8090 fetch.
	boxOnSpotifyFn func() bool
	// Seams of startsAfterReject (spotifysettle.go); nil in production.
	sinkFirstAudioFn func() (opened, audio time.Time, attached bool)
	settleReadFn     func() (*boxapi.NowPlaying, bool)

	// slotPulled reports whether the box is credibly playing THIS slot's
	// proxied stream for a recall anchored at the given time. It is the recall
	// verify's ground truth: the box pulling THIS slot's audio through the
	// proxy proves it plays what this recall pushed, whereas now_playing lags
	// and can still name the PREVIOUS preset seconds after the box switched.
	// Slot-scoped AND liveness-aware on purpose: the old global stamp let any
	// proxied fetch certify a failed recall, and even the slot stamp alone let
	// a 36ms fetch that died in the box's re-login bounce count as success
	// (#252 field bundles). Wired to streamproxy.Server.SlotPulledSince.
	// nil-safe.
	slotPulled func(slot int, since time.Time) bool
	// slotFetchLive reports whether the box currently holds an OPEN connection to
	// the slot's proxied stream (streamproxy.Server.SlotFetchLive). Unlike
	// slotPulled it makes no sustained-duration call on a closed fetch, so the
	// recall verify can tell "still pulling audio" from a login error's brief
	// source bounce that opened the stream and closed. nil-safe.
	slotFetchLive func(slot int) bool
	// withholdSlot makes the stream proxy refuse the speaker's own fetch of a
	// key's station for a moment (streamproxy.Server.WithholdSlot). A
	// replace-mode press calls it: the speaker starts a key that holds a
	// station by itself, so holding back STR's recall alone let the station
	// play anyway. nil-safe.
	withholdSlot func(slot int)
	// takeover holds the webhook of a replace-mode press back until the
	// speaker has given up its own start of the key (takeoversettle.go).
	takeover takeoverSettle
	// loginErrorSinceFn reports whether the box rejected a source as
	// NOT_LOGGED_IN (1036) after t (webui.Server.LoginErrorSince). Wired so the
	// recall verify does not trust a now-closed short slot pull as success while
	// a login error is in flight for this recall. nil-safe.
	loginErrorSinceFn func(t time.Time) bool
	// staleFolderKeySince reports whether the folder key on slot was found
	// pointing at files the media server no longer has at or after t
	// (webui.Server.StaleFolderKeySince). That press already put its own,
	// specific notice on the display. nil-safe.
	staleFolderKeySince func(slot int, t time.Time) bool

	// doublePress pairs selection frames into double presses, group tracks
	// whether the speaker is in a zone or pair (doublepress.go, #1110).
	doublePress doublePressDetector
	group       groupMembership
	// row2Single remembers the single press that played a key's second row
	// because the key has nothing on row 1 (#1910), so the second half of a
	// double press of that key does not start the same station again.
	row2Single row2SinglePress
	// playSlotFn recalls a preset slot through the app's path (webui
	// PlaySlotForKey): how a double press plays the second row. nil = off.
	playSlotFn func(ctx context.Context, slot int) (string, error)
	// Test seams for the double-press detector. nil = the real ones:
	// ownSelection, the key trace's PhysicalPressesBetween, a /getZone read.
	ownSelectionFn func(key int) bool
	tracePressesFn func(key int, since, until time.Time) int
	zoneProbe      func(ctx context.Context) (bool, error)

	// nowPlaying keeps the bus's last now-playing documents, and snapshotFn
	// turns one into what a save of it would store (webui SnapshotPlaying):
	// what played before a tap, for the tap+hold save (tapholdsave.go).
	nowPlaying nowPlayingHistory
	snapshotFn func(doc []byte) webui.PlayingSnapshot
	// onNowPlaying hands every now-playing document the bus carries to the
	// webui (webui.NoteBoxNowPlaying), so a quiet wake's woken-stop mark
	// follows a group member onto the master's item without waiting for an
	// app to poll (#1629). Must not block. nil-safe.
	onNowPlaying func(raw []byte)
}

// slotPulledSince reports whether the box is credibly playing THIS slot's
// proxied stream for a recall anchored at t. A preset that plays a direct
// (non-proxied) URL never stamps; the now_playing check decides for it.
func (h *presetWsHandler) slotPulledSince(slot int, t time.Time) bool {
	if h.slotPulled == nil {
		return false
	}
	return h.slotPulled(slot, t)
}

// slotFetchLiveNow reports whether the box currently holds an open pull of the
// slot's proxied stream. nil-safe (false when unwired).
func (h *presetWsHandler) slotFetchLiveNow(slot int) bool {
	if h.slotFetchLive == nil {
		return false
	}
	return h.slotFetchLive(slot)
}

// loginErrorSince reports whether a NOT_LOGGED_IN rejection landed after t.
// nil-safe (false when unwired).
func (h *presetWsHandler) loginErrorSince(t time.Time) bool {
	if h.loginErrorSinceFn == nil {
		return false
	}
	return h.loginErrorSinceFn(t)
}

// recallReachedAudio reports whether a recall anchored at pressAt has credibly
// reached audio: the box is playing this URL, or it pulled the slot's proxied
// stream in a way that counts. The login-error carve-out is the fix's core: a
// NOT_LOGGED_IN rejection for THIS recall makes a now-CLOSED slot pull an
// unreliable success signal, because the box's re-login source bounce opens the
// proxied stream and serves it right around minSustainedFetch (~3s) before
// dropping it WITHOUT audio and powering off (Portable 2026-07-23). In that
// window only a still-live pull or an actual playing state proves audio;
// otherwise the verify loop keeps retrying until the forced re-login lands.
func (h *presetWsHandler) recallReachedAudio(slot int, url string, pressAt time.Time) bool {
	ok, _ := h.recallReachedAudioSignal(slot, url, pressAt)
	return ok
}

// recallReachedAudioSignal is recallReachedAudio plus WHICH signal decided.
// The verify logs the signal on success because the two signals have very
// different reliability: "slot_fetch" is the proxy serving audio since the
// press (ground truth), while "now_playing" is the box's own report, which can
// resurrect a stale same-slot ContentItem after a failed self-activation
// (#419 Finding 1). A success line reading signal=now_playing next to an
// INVALID_SOURCE source is that false positive, made visible in bundles.
func (h *presetWsHandler) recallReachedAudioSignal(slot int, url string, pressAt time.Time) (bool, string) {
	if h.playingURL(url) && !h.staleSameSlotSuspect(slot, url, pressAt) {
		return true, "now_playing"
	}
	if !h.slotPulledSince(slot, pressAt) {
		return false, ""
	}
	// slot pulled since the press. Trust it unless a login error is in flight for
	// this recall AND the pull is no longer live (a closed short login-bounce).
	if h.loginErrorSince(pressAt) && !h.slotFetchLiveNow(slot) {
		return false, ""
	}
	return true, "slot_fetch"
}

// staleSameSlotSuspect flags the #419 Finding-1 false success: on a same-slot
// re-press the box's own FAILED self-activation (1036) resurrects the previous
// play's ContentItem - identical /stream/<slot> path, briefly play-ish state -
// so a bare now_playing match passed at the first tick and the verify exited
// silently while the box sat at INVALID_SOURCE in silence (captured on-site,
// ST30 2026-07-25: press slot 5 after a standby teardown of slot 5 -> 1036 ->
// no fetch, no retry, no sound). Tightly scoped so it cannot regress healthy
// recalls: it only fires for PROXIED streams (where an open proxy fetch is a
// physical precondition for audio, so demanding fetch evidence is exact, not
// heuristic) and only when the box actually refused THIS recall. A same-slot
// re-press over a still-playing stream keeps its open pull (slotFetchLiveNow)
// and stays a success; direct-URL plays and unrefused recalls keep the old
// now_playing trust unchanged.
func (h *presetWsHandler) staleSameSlotSuspect(slot int, url string, pressAt time.Time) bool {
	if streamPath(url) == "" {
		return false // direct URL: no proxy evidence exists, keep trusting now_playing
	}
	if !h.lastSourceRejectTime().After(pressAt) && !h.loginErrorSince(pressAt) {
		return false // the box never refused this recall; its report is trustworthy
	}
	return !h.slotPulledSince(slot, pressAt) && !h.slotFetchLiveNow(slot)
}

// superseded reports whether a newer hardware press (pressSeq moved past seq)
// or a newer play of any kind (the webui recall generation moved past gen)
// exists. Verify/re-push loops of an older recall stand down on it instead of
// fighting the newest recall for the transport. gen==0 means the generation
// was never captured (no webui wired); only the press sequence decides then.
func (h *presetWsHandler) superseded(seq, gen uint64) bool {
	if h.pressSeq.Load() != seq {
		return true
	}
	if gen != 0 && h.recallGenFn != nil && h.recallGenFn() != gen {
		return true
	}
	return false
}

// wake brings the box out of standby (no-op without a configured box host or
// when the box is already awake). Seam-aware for the verify tests.
//
// abort (nil = never) is consulted by the wake helper immediately before it
// would send the `sys power` toggle: the verify paths pass their stand-down
// predicate so a user power press that lands AFTER the caller's loop-top check
// but BEFORE the toggle still keeps the box off - the standby classifier
// stamps the latch within milliseconds of the flip, while the wake's own
// self-wake grace is 2.5s, so by toggle time the stamp is reliably visible.
func (h *presetWsHandler) wake(ctx context.Context, abort func() bool) error {
	if h.boxHost == "" {
		return nil
	}
	if h.wakeBox != nil {
		if abort != nil && abort() {
			return nil
		}
		return h.wakeBox(ctx, h.boxHost)
	}
	return boxcli.WakeAndWaitAbort(ctx, h.boxHost, 6*time.Second, h.logger, abort)
}

// triggerPairAsync fires one fire-and-forget pair cycle (9a9b0c7): the :8090
// pair POST hangs for seconds on several firmwares, so it must never sit
// between a button press and playback (#270). timeout bounds the cycle (press
// paths use a short budget; wake/reconnect paths can afford a longer one).
func (h *presetWsHandler) triggerPairAsync(timeout time.Duration) {
	if h.autoPair == nil {
		return
	}
	go func() {
		pairCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		h.autoPair.TriggerNow(pairCtx)
	}()
}

// recallStandDown reports whether an in-flight hardware recall must leave the
// box alone: a newer press/play owns the transport, the user powered the box
// off, or the user deliberately stopped playback since the press. Re-checked
// not only at each verify tick but immediately before every escalation (wake,
// sys-power nudge, re-push): those run seconds after the loop-top check, and a
// power press inside that gap used to be reversed by the very wake that was
// meant to recover the box's own give-up (#197).
func (h *presetWsHandler) recallStandDown(seq, gen uint64, pressAt time.Time) bool {
	return h.superseded(seq, gen) || h.poweredOffSince(pressAt) || h.userStoppedSince(pressAt)
}

// sessionlessStandDown is recallStandDown for a Spotify recall about to give
// up without a session: an app or Home Assistant press that has arrived since
// this one counts as newer too, before it has bumped the recall generation
// (#2300: the give-up stopped the speaker 100 ms after the next press came
// in).
func (h *presetWsHandler) sessionlessStandDown(seq, gen uint64, pressAt time.Time) bool {
	if h.recallStandDown(seq, gen, pressAt) {
		return true
	}
	return h.slotPressSinceFn != nil && h.slotPressSinceFn(pressAt)
}

// sysPowerToggle sends one `sys power` toggle over the TAP CLI (the stuck-
// INVALID_SOURCE nudge). Seam-aware for the verify tests.
func (h *presetWsHandler) sysPowerToggle(ctx context.Context) error {
	if h.boxHost == "" {
		return nil
	}
	if h.sysPowerFn != nil {
		return h.sysPowerFn(ctx, h.boxHost)
	}
	return boxcli.PowerOn(ctx, h.boxHost)
}

// playingURL reports whether the box's now_playing points at url in a play
// state. Seam-aware for the verify tests.
func (h *presetWsHandler) playingURL(url string) bool {
	if h.boxPlayingFn != nil {
		return h.boxPlayingFn(url)
	}
	return boxPlayingURL(h.boxHost, url)
}

// currentBoxSource returns the box's now_playing source attribute ("" on any
// error). Seam-aware for the verify tests.
func (h *presetWsHandler) currentBoxSource() string {
	if h.boxSourceFn != nil {
		return h.boxSourceFn()
	}
	return boxNowPlayingSource(h.boxHost)
}

// poweredOffSince reports whether the user powered the box off after t,
// preferring the absolute stamp over the rolling window (see standbyStopAfter).
// The recentlyPoweredOff fallback is unreachable in production (main wires both
// funcs from the same webui server); it exists so a partially-wired test - or a
// future caller that only has the rolling window - still gets the conservative
// answer instead of nil-func false.
func (h *presetWsHandler) poweredOffSince(t time.Time) bool {
	if h.standbyStopAfter != nil {
		return h.standbyStopAfter(t)
	}
	if h.recentlyPoweredOff != nil {
		return h.recentlyPoweredOff()
	}
	return false
}

// OnPresetsChanged forwards the box's own preset list to the webui (Option C).
func (h *presetWsHandler) OnPresetsChanged(_ context.Context, presets []boxws.BoxPreset) {
	if h.noteBoxPresets != nil {
		h.noteBoxPresets(presets)
	}
}

// lastRecallActivity stamps every moment a hardware recall is actively driving
// the box (press entry and each verify attempt), so the preset reconcile can
// hold its full re-sync out of a recall's way. Live ST30 2026-08-19: the
// user's wake-press recall and the box-became-ready full re-sync ran
// interleaved, the six AddPresets and the recall yanked the source back and
// forth (UPNP/LOCAL_INTERNET_RADIO/INVALID_SOURCE), and the recall lost.
var lastRecallActivity atomic.Int64

func noteRecallActivity() { lastRecallActivity.Store(time.Now().UnixNano()) }

// recallActiveWithin reports whether a hardware recall showed activity within
// the last d.
func recallActiveWithin(d time.Duration) bool {
	ns := lastRecallActivity.Load()
	return ns != 0 && time.Since(time.Unix(0, ns)) < d
}

func (h *presetWsHandler) OnPresetSelected(ctx context.Context, slot int, location, title string) {
	noteRecallActivity()
	if h.holdSaver != nil {
		h.holdSaver.NoteSelection()
	}
	// Two times, and they must not be mixed up. arrivedAt is when the speaker's
	// frame came in: whatever reads the key gesture (double press, tap+hold,
	// the same press seen by the main speaker) measures with it, because on a
	// speaker short of memory the frame can wait seconds behind another one
	// (#3016). pressAt is now, when the press takes its turn: the recall's
	// stand-down checks compare it with stops, power-offs and rejections that
	// are stamped when THEY are handled. Anchored to arrivedAt, a stop from
	// before the press but handled after it came in would end its recall. The
	// stops and power-offs that do not come through this queue are stamped at
	// once; pressOvertaken compares those with arrivedAt.
	pressAt := time.Now()
	arrivedAt := boxws.FrameTime(ctx, pressAt)
	// A remote press the group's main speaker got at the same moment was
	// meant for it: STR starts nothing here, and the main speaker's re-form
	// takes this speaker over from whatever its firmware activated
	// (groupoverride.go).
	if h.holdSaver.masterOverridesSelection(arrivedAt) {
		return
	}
	// The frame may be the tap of a tap+hold: note it with what played before
	// it, before this press's recall changes anything (tapholdsave.go).
	h.noteTap(slot, arrivedAt)
	// A second press of the same key moments after the first plays the key's
	// second-row preset (#1110, doublepress.go). The first press has already
	// started row 1 by now; it is never held back waiting for a second one.
	plan, row2, first := h.planPress(slot, arrivedAt)
	// Row 2 notes its own slot when it starts (playRow2). A press that will not
	// play must not arm the watch that undoes a grab-back by Bose Spotify: it
	// would start the key after all.
	if h.noteKeyPress != nil && plan != planRow2 && h.overtakenBy(arrivedAt) == "" {
		h.noteKeyPress(slot, arrivedAt)
	}
	if plan != planSingle && h.row2Single.startedBy(slot, first) {
		// A key with nothing on row 1 played its second row on the first
		// press already (ordinaryPress). Starting it again would only cut the
		// buffering station off and restart it; the webhook stays with the
		// first press as on every double press.
		h.logger.Info("double press on key "+strconv.Itoa(slot)+": row 2 already starting from the first press (nothing on row 1)",
			"key", slot, "slot", row2.Slot, "gapMs", arrivedAt.Sub(first).Milliseconds())
		return
	}
	switch plan {
	case planRow2:
		if h.pressOvertaken(slot, arrivedAt) {
			return
		}
		// Bumped here on the read loop, so the first press's recall stands
		// down from this instant on. The webhook stays with the first press.
		seq := h.pressSeq.Add(1)
		go h.playRow2(row2PressContext(ctx, first), seq, slot, row2, arrivedAt.Sub(first), true, "second press within the window")
		return
	case planConfirm:
		// Inside a group one press can arrive as two frames. The first press's
		// recall keeps running while the key trace is asked; this frame is
		// either row 2 or, as before, an ordinary press of the key.
		go h.confirmDoublePress(ctx, slot, first, pressAt, row2, location, title)
		return
	}
	h.ordinaryPress(ctx, pressAt, slot, location, title, true)
}

// ordinaryPress is a preset key press as it was before the second row existed:
// the per-key webhook, then the recall of the key's own (row 1) preset. A
// frame the double-press detector handed back (a group's echo of one press)
// arrives here with fireHook false, so the webhook still fires once per press.
func (h *presetWsHandler) ordinaryPress(ctx context.Context, pressAt time.Time, slot int, location, title string, fireHook bool) {
	// Per-key webhook (beta): fire the configured "preset<slot>" webhook on a
	// hardware preset press (front panel or remote; app recalls take a different
	// path and never reach here). In replace mode, withhold the preset playback
	// so only the webhook runs (the user has cleared the STR preset for this
	// slot); in additional mode, the preset plays AND the webhook fires. The
	// replace decision is a config read and stays synchronous; the HTTP fire
	// runs in a goroutine because a slow webhook target stalled the read loop
	// for up to 8s per press, delaying every queued frame. Keys 1..6 only: the
	// second row has no triggers of its own.
	if h.webhooks != nil && presets.IsBoxSlot(slot) {
		id := fmt.Sprintf("preset%d", slot)
		replace := h.webhooks.ButtonReplaceEnabled(id)
		if fireHook && replace {
			// Whatever the webhook starts on this speaker has to come after
			// the speaker's own start of the key has failed, or that failure
			// takes it down too (takeoversettle.go).
			settled := h.takeover.arm(slot, location)
			go func() {
				waited, by := h.takeover.waitSettled(settled, ctx.Done())
				if h.webhooks.FireButton(ctx, id) {
					h.logger.Info("preset webhook fired", "slot", slot, "replace", true,
						"waitedMs", waited.Milliseconds(), "speakerGaveUp", speakerGaveUp(by),
						"releasedBy", by)
				}
			}()
		} else if fireHook {
			go func() {
				if h.webhooks.FireButton(ctx, id) {
					h.logger.Info("preset webhook fired", "slot", slot, "replace", false)
				}
			}()
		}
		if replace {
			h.logger.Info("preset webhook replace mode: withholding preset playback", "slot", slot)
			if h.withholdSlot != nil {
				h.withholdSlot(slot)
			}
			return
		}
	}
	// Stopped or switched off while the press waited: the webhook above is the
	// key's own, but nothing starts to play.
	if h.pressOvertaken(slot, boxws.FrameTime(ctx, pressAt)) {
		return
	}
	// A key with nothing on row 1 reports its press only because the
	// reconcile keeps a placeholder on it (placeholderKeys, #1910). The
	// placeholder is never played: there is no station behind it, and its
	// /stream/N would only answer 404 into the verify's retry loop. The second
	// row is all the key has, so a single press plays that; a key with only an
	// additional-mode webhook has fired it above and plays nothing.
	if row2, holder := h.placeholderPress(slot, location); holder {
		if row2 == nil {
			h.logger.Info("preset key holds only a placeholder (webhook key without a station), nothing to play", "slot", slot)
			return
		}
		seq := h.pressSeq.Add(1)
		h.row2Single.note(slot, boxws.FrameTime(ctx, pressAt))
		go h.playRow2(ctx, seq, slot, *row2, 0, false, "nothing on row 1, the key plays its second row")
		return
	}
	// The press sequence orders rapid presses exactly as the user made them.
	// Bumped only for presses that actually recall (i.e. after the replace-mode
	// return above): a webhook-only press starts no recall of its own, so it
	// must not read as "a newer press" to an unrelated in-flight verify.
	seq := h.pressSeq.Add(1)
	// Under STR's track or clock screen the firmware's own preset screen is
	// hidden, so the key and the station show on the panel for a moment
	// before the screen comes back with the new station.
	if oled.TrackShowing() {
		showNotice(oled.PresetPlaying(slot, title))
		go h.notePresetOutcome(ctx, seq, pressAt, slot, title)
	}
	// The press is the user explicitly asking for playback: clear any stale
	// deliberate-stop latch BEFORE the recall so a preceding (or spontaneous,
	// #419) power-off cannot suppress it, and anchor the webui's standby-flip
	// discriminator so a source flip during this recall is not read as a
	// user power-off.
	if h.noteUserPlay != nil {
		h.noteUserPlay()
	}
	// Everything below talks to the box (SOAP, wake, pairing) and takes seconds
	// on a cold or wedged box - exactly the boxes whose presses were failing.
	// It used to run synchronously right here on the gabbo read loop, holding
	// up every queued frame (the teardown STOP_STATE, the press's own trailing
	// userActivityUpdate, 1036 errorUpdates, the user's next press) for up to
	// ~18s. All the teardown windows in boxws and the #419 power-off
	// discriminator in the webui measure at frame-PROCESSING time, so that
	// delay made them read the box's routine teardown as user intent: a
	// phantom user stop killed the verify, and the trailing key frame turned a
	// mid-recall standby flap into a "user power-off" that cleared the
	// transport - the ST20 that "switches itself off on every preset press"
	// and the ST30 whose remote presses never play (#252). The read loop must
	// keep draining; the recall runs beside it.
	go h.recallPreset(ctx, seq, pressAt, slot, location, title)
}

// nativeRecentWait and nativeRecentPoll bound how long a native-service key
// press is watched for the speaker switching to that service before its
// Recently-played card is recorded. Vars so the tests can shorten them.
var (
	nativeRecentWait = 12 * time.Second
	nativeRecentPoll = 1500 * time.Millisecond
)

// noteNativeRecentOnStart records a native-service key press (Pandora) into
// Recently-played, but only once the speaker's now_playing names that
// service: a key whose station the speaker refused (account gone, service
// down) must not leave a card behind. A newer press ends the watch, as does
// the deadline. Blocking; runs on the recall goroutine.
func (h *presetWsHandler) noteNativeRecentOnStart(ctx context.Context, seq uint64, p presets.Preset) {
	if h.noteRecentPreset == nil || p.Native == nil {
		return
	}
	want := presets.NormalizeNativeSource(p.Native.Source)
	deadline := time.Now().Add(nativeRecentWait)
	for {
		src := presets.NormalizeNativeSource(h.currentBoxSource())
		// Checked after the probe: a press that landed while it ran owns
		// whatever the speaker reports now.
		if h.pressSeq.Load() != seq {
			return
		}
		if src == want {
			h.noteRecentPreset(p)
			return
		}
		if !time.Now().Before(deadline) {
			h.logger.Info("hardware preset: the speaker did not switch to the native service, no Recently-played card",
				"slot", p.Slot, "source", p.Native.Source, "name", p.Name)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(nativeRecentPoll):
		}
	}
}

// presetOutcomeAfter is how long a preset press gets to bring sound before the
// panel says it failed: past the recall's own verify and a slow station's
// first buffer. A var so the tests can shorten it.
var presetOutcomeAfter = 15 * time.Second

// notePresetOutcome looks once, presetOutcomeAfter after a press that showed
// its preset notice, whether the press brought sound. If a newer press came
// since, that one answers for itself. If it did not, the panel says so, so a
// station that never started is not shown as if it had.
//
// "Not playing now" alone is not "the press failed": a Portable bundle
// (2026-10-26) had a station play for ten seconds, the remote switch the
// speaker off, and FAILED drawn on the panel of the speaker in standby. So
// the notice stands down when the user switched the speaker off after the
// press, when the speaker is in standby, and when the box pulled the slot's
// stream for real. A firmware recents POST is NOT used: the firmware sends one
// on every source change, before any audio, so it would hide a dead stream.
func (h *presetWsHandler) notePresetOutcome(ctx context.Context, seq uint64, pressAt time.Time, slot int, title string) {
	if h.playingNow == nil && h.sourceAndPlaying == nil {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(presetOutcomeAfter):
	}
	if h.pressSeq.Load() != seq {
		return
	}
	if reason := h.presetOutcomeStandDown(ctx, pressAt, slot); reason != "" {
		if reason != "playing" {
			h.logger.Info("preset press outcome: no failure notice", "slot", slot, "reason", reason)
		}
		return
	}
	if p, ok := h.store.Get(slot); ok && p.Name != "" {
		title = p.Name
	}
	h.logger.Info("preset press did not start playing, saying so on the display", "slot", slot, "name", title)
	showNotice(oled.PresetFailed(slot, title))
}

// presetOutcomeStandDown answers why a preset press must not be called failed,
// or "" when it did fail. The checks that cost nothing come first; the one
// now_playing read comes last.
func (h *presetWsHandler) presetOutcomeStandDown(ctx context.Context, pressAt time.Time, slot int) string {
	if h.poweredOffSince(pressAt) {
		return "switched off after the press"
	}
	if h.slotPulledSince(slot, pressAt) {
		return "the speaker played the station's stream"
	}
	if h.staleFolderKeySince != nil && h.staleFolderKeySince(slot, pressAt) {
		return "the folder key's files are gone, the display already said so"
	}
	if h.sourceAndPlaying != nil {
		src, playing, ok := h.sourceAndPlaying(ctx)
		switch {
		case !ok:
			// No answer is no evidence of a failure: say nothing rather than
			// draw FAILED over a station that may well be playing.
			return "speaker state unknown"
		case src == "STANDBY":
			// Never draw on the panel of a speaker in standby.
			return "speaker in standby"
		case playing:
			return "playing"
		}
		return ""
	}
	if h.playingNow(ctx) {
		return "playing"
	}
	return ""
}

// slotPress describes a selection frame of slot for the webui's folder-key
// recall: when it took its turn, and the key trace's word on whether a person
// pressed the key behind it. waited is how long the frame had been in by then:
// the trace is searched that much further back, or the press of a frame that
// waited behind a slow one would read as nobody's.
func (h *presetWsHandler) slotPress(slot int, pressAt time.Time, waited time.Duration) webui.SlotPress {
	press := webui.SlotPress{At: pressAt}
	if h.keyTrace != nil && presets.IsBoxSlot(slot) {
		press.KeyTrace = searchedEarlier(folderKeyPress(h.keyTrace, slot, keyTraceWait), waited)
	}
	return press
}

// searchedEarlier is ask with its search starting by earlier.
func searchedEarlier(ask func(time.Time) (time.Time, bool, bool), by time.Duration) func(time.Time) (time.Time, bool, bool) {
	return func(since time.Time) (time.Time, bool, bool) { return ask(since.Add(-by)) }
}

// recallPreset is the slow half of a hardware preset press: the queue-preset
// claim, the Spotify branch, URL selection, the UPnP push, wake, pairing and
// the background verify. Runs OFF the gabbo read loop; seq/pressAt come from
// the press event and drive supersession and the stand-down anchors.
func (h *presetWsHandler) recallPreset(ctx context.Context, seq uint64, pressAt time.Time, slot int, location, title string) {
	// Any key that is not a Spotify key takes the speaker away from Spotify,
	// so tell the Spotify manager first, whatever the key's type. This used to
	// happen only on the radio path further down, so a library song, a saved
	// folder, a native station or a Pandora key left go-librespot playing to
	// nobody, and at its next track boundary the auto-attach took that for the
	// app starting Spotify and pulled the speaker back to the album (#1065,
	// ST10 bundle 2026-10-14: a song key 6 s after a Spotify key, cut 13 s in).
	// Skipped when a newer press exists, which may itself be a Spotify key.
	if p, ok := h.store.Get(slot); ok && p.Type != "spotify" && h.spotify != nil && h.pressSeq.Load() == seq {
		h.spotify.SwitchedAway(ctx)
	}
	// A queue preset (a saved DLNA folder) is recalled by the webui's play-queue,
	// not the single-track UPnP play below. Let it claim the press; it returns
	// true (and starts the queue) only for a queue preset, so every other preset
	// type falls through to the existing behaviour unchanged.
	if h.recallSlot != nil && h.recallSlot(ctx, slot, h.slotPress(slot, pressAt, pressAt.Sub(boxws.FrameTime(ctx, pressAt)))) {
		if h.noteRecentPreset != nil {
			if p, ok := h.store.Get(slot); ok {
				h.noteRecentPreset(p)
			}
		}
		return
	}
	// A Pandora or iHeartRadio key: the firmware's own client plays it with
	// the account the speaker holds, and there is no stream STR could push.
	// Stand back exactly like for a native radio station, without the radio
	// last-play record (the power-on resume could not replay a service STR
	// does not play). A Pandora key still gets its Recently-played card once
	// the speaker has switched to Pandora: the card replays through the
	// speaker's own client, the same way as a station started from the Find
	// tab (#1101). iHeartRadio has no such replay path, so it gets no card.
	if p, ok := h.store.Get(slot); ok && p.IsNative() {
		h.logger.Info("hardware preset: native service preset, the box plays it itself",
			"slot", slot, "source", p.Native.Source, "name", p.Name, "location", location)
		if presets.NormalizeNativeSource(p.Native.Source) == "PANDORA" {
			h.noteNativeRecentOnStart(ctx, seq, p)
		}
		return
	}
	// The URL stays the proxy URL (location = http://127.0.0.1:8888/stream/N)
	// so the stream proxy handles the reconnect on token expiry. Name + icon
	// come from the stick preset store — the Bose ContentItem metadata has no
	// art entry, so we must actively pack the album art URL into the DIDL-Lite
	// metadata via our PlayURL call, otherwise the display (ST20/30) shows no
	// logo.
	// A NATIVE radio preset needs no help: the box resolves the station through
	// the agent's own BMX adapter and fetches the stream itself, which is the
	// whole point of storing presets on the native source (no 1036, no verify,
	// no re-push). Measured 2026-08-02: 200 ms after the press the box had
	// resolved the station and the stream proxy was serving - and STR then
	// overrode it 0.5 s later with its legacy UPnP recall, because the location
	// is not one of STR's own stream URLs. Stand back instead.
	if isNativeRadioLocation(location) {
		h.logger.Info("hardware preset: native radio preset, the box activates it itself",
			"slot", slot, "location", location)
		// A newer press owns the speaker already: the second half of a double
		// press that plays the key's second row (#1110). Its playRow2 cancels
		// the first-press rescue, but this goroutine can get here a moment
		// after that cancel, and noting the activation then re-armed the rescue
		// for row 1: when the cut-off station reported no first frame, the
		// rescue was one "is it playing" check away from pressing key 1 again
		// over row 2 (live Portable 2026-11-22). Nor may this press's
		// Recently-played card or last-play record land after the newer one.
		// The cancel count is read first: the newer press bumps the sequence
		// before its playRow2 cancels, so a cancel this check misses is still
		// caught by the epoch.
		epoch := h.firstPress.currentEpoch()
		if h.pressSeq.Load() != seq {
			h.logger.Info("hardware preset: native radio preset superseded by a newer press, no rescue and no last-play record", "slot", slot)
			return
		}
		// Standing back is right, and it is not the same as looking away: if
		// the firmware then tells its own log that it got no first frame, this
		// press is the one that failed (see firstpressrescue.go).
		if !h.firstPress.noteNativeActivationIn(epoch, slot, time.Now()) {
			h.logger.Info("hardware preset: native radio preset superseded by a newer press, no rescue and no last-play record", "slot", slot)
			return
		}
		if p, ok := h.store.Get(slot); ok {
			if h.noteRecentPreset != nil {
				h.noteRecentPreset(p)
			}
			// Record it as the last play even though STR does not drive this
			// one. Standing back must not mean forgetting what is playing: the
			// power-on resume and the box-side-drop recovery both read this
			// record, and leaving it on the PREVIOUS station makes them bring
			// that older station back. A user reported exactly that, a rare
			// jump back to the station played before (Portable, v0.9.30).
			note := h.noteNativeLastPlay
			if note == nil {
				note = h.noteLastPlay
			}
			if note != nil {
				note(boxPresetURL(p), p.Name, p.Art,
					upnp.MimeForCodecOrURL(p.Codec, p.StreamURL))
			}
		}
		return
	}
	url := location
	name := title
	icon := ""
	// mime is the DIDL protocolInfo label for the recall. Presets saved from an
	// AAC/HE-AAC station carry their codec; labelling them with the audio/mpeg
	// default made the box decode them as MPEG and play silence (#252).
	mime := ""
	if p, ok := h.store.Get(slot); ok {
		// Recently-played (#135): record the pressed preset (radio or Spotify)
		// from the authoritative store entry, before the source-specific recall.
		if h.noteRecentPreset != nil {
			h.noteRecentPreset(p)
		}
		// Spotify presets do not have a playable HTTP StreamURL. They are
		// recalled by telling go-librespot to play the saved URI and then
		// pointing the box's UPnP renderer at our live /spotify/stream.
		if p.Type == "spotify" && p.URI != "" {
			h.playSpotifyPreset(ctx, seq, pressAt, slot, p)
			return
		}
		if p.Name != "" {
			name = p.Name
		}
		icon = p.Art
		// A preset stored before the codec was recorded has none, and an AAC
		// station then got the audio/mpeg default and played silence (#252). Read
		// the codec off the station URL in that case.
		mime = upnp.MimeForCodecOrURL(p.Codec, p.StreamURL)
		// Fallback: NetManager occasionally fires nowSelectionUpdated
		// with an empty location — observed when Bose's preset cache
		// was populated while BoseApp had not yet fully loaded the
		// NetManager DB at boot. Our own store always has the
		// authoritative URL, so use it whenever the event field is
		// empty. Symmetric with the software-preset code path.
		if url == "" && p.StreamURL != "" {
			url = p.StreamURL
			h.logger.Info("hardware preset location empty, falling back to store URL", "slot", slot)
		}
		// The box's ContentItem location can be a STALE Bose-cloud reference on a
		// preset that predates STR or was never re-synced: e.g. a pre-shutdown
		// TuneIn entry with location="/v1/playback/station/..." source=TUNEIN.
		// Playing that fails with UPnP 402 "No URI supplied" and verifyPlayURL then
		// retries it in a storm, so the button looks dead and the box churns
		// (#45/#105, Brecht 2026-06-20). Our store holds the authoritative STR
		// proxy URL, so prefer it whenever the box handed us something that is not
		// one of STR's own stream URLs.
		if p.StreamURL != "" && url != p.StreamURL && !isSTRStreamURL(url) {
			h.logger.Info("hardware preset: box location is not an STR stream, using store URL",
				"slot", slot, "boxLocation", url, "storeURL", p.StreamURL)
			url = p.StreamURL
		}
	}
	if url == "" {
		h.logger.Info("hardware preset pressed, no mapping", "slot", slot)
		return
	}
	// A stale cloud preset with no STR replacement (a TuneIn/relative location and
	// no store StreamURL) is not playable: the box answers SetAVTransportURI with
	// UPnP 402, and verifyPlayURL below would then hammer it in a retry storm.
	// Stand down with a clear, actionable log instead (re-save fixes it).
	if !isPlayableURL(url) {
		h.logger.Warn("hardware preset is a stale cloud entry (e.g. old TuneIn), not playable; re-save it in the app",
			"slot", slot, "location", url)
		return
	}

	// A radio recall that came from the box's location without a stored slot
	// still switches away from Spotify; a stored slot already did at the top
	// (reported: Spotify->radio played radio ~1s then jumped back to the
	// Spotify preset).
	if _, stored := h.store.Get(slot); !stored && h.spotify != nil {
		h.spotify.SwitchedAway(ctx)
	}

	// Record this hardware recall as the last play BEFORE the push: the returned
	// recall generation is what stands every OLDER verify loop down, and bumping
	// it first means a stale loop cannot clobber this recall while the SetURI is
	// still in flight. The auto-re-push and the power-button wake-resume read
	// the same record to know what to bring back (the webui only tracks its own
	// soft plays otherwise); the mime rides along so re-pushes keep the AAC
	// label too (#252).
	var gen uint64
	if h.noteLastPlay != nil {
		if h.pressSeq.Load() != seq {
			// A newer press exists before this recall even pushed: never let the
			// older goroutine overwrite the newer press's lastPlay or URL.
			h.logger.Info("hardware recall superseded before push, standing down", "slot", slot)
			return
		}
		gen = h.noteLastPlay(url, name, icon, mime)
	}
	// Push the stream FIRST, before the wake and pairing, mirroring the Spotify
	// path. On a hardware/remote press the box is already awake (it just emitted
	// the gabbo frame) and briefly shows its own "Service Unavailable" flash from
	// failing to natively self-activate the UPNP preset; getting STR's SetURI in
	// as early as possible shortens that flash (#383). Pairing is not a
	// precondition for the SetURI, and a cold-standby race (UPnP 1036) is caught
	// by the background verifyPlayURL retry below.
	playCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var playErr error
	if mime != "" {
		playErr = h.renderer.PlayURLMime(playCtx, url, name, icon, mime)
	} else {
		playErr = h.renderer.PlayURL(playCtx, url, name, icon)
	}
	if playErr != nil {
		// A follower in a group refuses transport control outright: the
		// firmware answers "Can't control member of group". Retrying that is
		// pointless by construction, and the verify loop below would send five
		// more identical pushes over ~25 s and then mark the recall exhausted,
		// which is a wedge strike. Two of those latch the speaker as wedged and
		// the user gets a red banner on a speaker that is working perfectly and
		// simply following its group (#528).
		//
		// So stop here and say which speaker to press instead. The lead speaker
		// distributes what it plays to the whole group, which is why the app
		// has retargeted this to the master since #70.
		if webui.IsGroupedRejection(playErr) {
			h.logger.Warn("hardware preset: this speaker is following a group, so it refuses to play on its own; press the key on the group's lead speaker",
				"slot", slot, "name", name)
			return
		}
		h.logger.Warn("upnp play (initial) failed, will verify+retry", "slot", slot, "err", playErr)
	}

	// Wake from standby (fast on a hardware press, the box is already awake) AFTER
	// the display push, so the SetURI is not delayed behind it. No abort: the
	// press itself is the user's most recent intent.
	wakeCtx, wcancel := context.WithTimeout(ctx, 8*time.Second)
	if err := h.wake(wakeCtx, nil); err != nil {
		h.logger.Warn("could not bring box out of STANDBY", "err", err)
	}
	wcancel()
	// Fire-and-forget, mirroring the app-recall path: pairing is not a
	// precondition for the UPnP push above.
	h.triggerPairAsync(6 * time.Second)
	// Verify+retry in the background: the first hardware press after a cold
	// boot can race the box/agent bringup so nothing plays until a second
	// press. This re-issues until the box actually plays. Affects radio too.
	go h.verifyPlayURL(seq, gen, pressAt, slot, url, name, icon, mime)
	h.logger.Info("hardware preset mapped to upnp", "slot", slot, "name", name, "mime", mime)
}

// OnRemoteSkip handles the SoundTouch remote's next/prev track keys. The box
// cannot skip a UPnP source itself (it emits QPLAY_SKIP_*_FAILED), so STR skips
// on its behalf: go-librespot during Spotify, or the STR play queue during
// folder/library playback. It routes through the same source-aware skip as the
// phone remote (webui.TransportSkip). Before this the hardware keys only skipped
// Spotify, so a folder skip stalled until the current track ended naturally,
// which the box surfaced as "Action Unavailable" for the remaining track time
// (#300). A no-op on a non-skippable source (radio, aux) just does nothing.
func (h *presetWsHandler) OnRemoteSkip(ctx context.Context, forward bool) {
	if h.onRemoteSkip == nil {
		return
	}
	// During a round of the hidden game Previous/Skip move the pieces; a queue
	// skip here stopped the game music on the first press.
	if oled.GameActive() {
		return
	}
	// Off the gabbo read loop: a skip against a slow/wedged transport held the
	// loop for up to 8s per press, delaying every queued frame and skewing the
	// processing-time classification windows (#252). The webui skip serializes
	// box commands internally, so concurrent presses do not interleave SOAP.
	go func() {
		sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		src, err := h.onRemoteSkip(sctx, forward)
		if err != nil {
			h.logger.Warn("remote skip failed", "forward", forward, "source", src, "err", err)
			return
		}
		h.logger.Info("remote skip", "forward", forward, "source", src)
	}()
}

// OnUserStop is fired when the box reports a deliberate playback stop over
// gabbo. It tells the webui's auto-re-push to stand down so a wanted stop holds
// (v0.7.0: a single stop did not stick because the resume restarted it), and
// records the stop time so the hardware recall verifies can stand down too.
func (h *presetWsHandler) OnUserStop(_ context.Context) {
	h.lastUserStopMu.Lock()
	h.lastUserStop = time.Now()
	h.lastUserStopMu.Unlock()
	if h.onUserStop != nil {
		h.onUserStop()
	}
}

// userStoppedSince reports whether the box reported a deliberate stop (gabbo
// STOP_STATE -> OnUserStop) after start, or somebody paused or stopped in the
// app or on the phone page.
func (h *presetWsHandler) userStoppedSince(start time.Time) bool {
	if h.appStoppedSince != nil && h.appStoppedSince(start) {
		return true
	}
	h.lastUserStopMu.Lock()
	defer h.lastUserStopMu.Unlock()
	return userStopAbortsVerify(start, h.lastUserStop)
}

// OnSourceRejected records that the box rejected STR's UPnP source with a 1036
// UpnpRcvdContentItemInWrongState (boxws optional hook). The routine preset->
// preset switch race: the box is still tearing down the previous source when
// STR's SetURI lands, refuses it, and can hang attached-but-buffering on the
// Spotify stream without ever playing. verifySpotifyPlaying reads the timestamp
// to re-point in that case instead of trusting the stuck state.
//
// The stamp is kept for every 1036. What the rejection asks of the preset
// re-sync depends on when it lands: see wakeResume1036.
func (h *presetWsHandler) OnSourceRejected(_ context.Context) {
	now := time.Now()
	h.sourceRejectMu.Lock()
	h.lastSourceReject = now
	h.sourceRejectMu.Unlock()
	if h.lastOwnWake != nil {
		if wakeAt := h.lastOwnWake(); wakeResume1036(wakeAt, now) {
			// The firmware's own power-on resume, answering the wake STR just
			// sent: it restarts the source it had before standby and refuses
			// that within about a second (field bundles 2026-12, ST10: 0.2 to
			// 1.4 s after the toggle). Nothing says a key is gone, so this is
			// a routine ask: at the hold ceiling it reads the speaker's key
			// list and writes into the music only if a key is missing. The
			// urgent ask, which writes into the music unread, cut a library
			// folder key off five minutes after every such wake and rewrote
			// six keys the speaker still held (#2269).
			if h.logger != nil {
				h.logger.Info("1036 right after STR's own wake: the speaker's power-on resume, routine preset check instead of a forced rewrite",
					"sinceWake", now.Sub(wakeAt).Round(time.Millisecond).String())
			}
			h.resync.request(h.logger, "1036-wake")
			return
		}
	}
	// Any other 1036 says the speaker lost its Bose session (deep standby, a
	// power-off from the remote, the #435 family). The re-onboarding that
	// follows is when the firmware wipes its hardware-key preset
	// registrations while /presets can still list them (field bundles:
	// "missing=5/6" healed right after it). Schedule the heal proactively;
	// own short budget, so a routine ask cannot starve it.
	h.resync.requestUrgent(h.logger, "1036")
}

// wake1036Window is how long after STR's own wake toggle a 1036 still counts
// as the firmware's answer to that wake. The field rejections landed 0.2 to
// 1.4 s after the toggle; ten seconds leaves room for a slow box without
// reaching into the next minute, where a 1036 is the speaker speaking for
// itself.
const wake1036Window = 10 * time.Second

// wakeResume1036 reports whether a 1036 at now answers STR's own wake toggle
// at wakeAt. Deliberately keyed to STR's own send and not to the bus: the
// source frames around a wake can name a source the speaker was not on
// (field 2026-12: from=PANDORA to=UPNP while it was really in standby).
func wakeResume1036(wakeAt, now time.Time) bool {
	if wakeAt.IsZero() || now.Before(wakeAt) {
		return false
	}
	return now.Sub(wakeAt) <= wake1036Window
}

// lastSourceRejectTime returns when the box last rejected STR's source (zero if
// never), for the verify loop's re-point-on-wrong-state decision.
func (h *presetWsHandler) lastSourceRejectTime() time.Time {
	h.sourceRejectMu.Lock()
	defer h.sourceRejectMu.Unlock()
	return h.lastSourceReject
}

// OnThumbActivity fires the user-configured webhook when the box reports a lone
// userActivityUpdate (the best available signal for a remote thumbs key on this
// firmware; up and down are indistinguishable, so it is a single toggle-style
// trigger). The detection + debounce live in boxws; here we just fire.
func (h *presetWsHandler) OnThumbActivity(ctx context.Context) {
	if oled.GameActive() {
		return // the thumbs keys are the game's controls during a round
	}
	// A lone userActivityUpdate is ALSO the only trace a DEAD hardware preset
	// key leaves: the box's key layer can lose its preset registrations while
	// /presets still lists every slot (#342, display shows "Action
	// unavailable"), and then a press emits no selection frame at all - which
	// is exactly this trigger. The missing-only reconcile never heals that
	// state, so ask it for one forced full re-sync (rate-limited). If the
	// press really was a thumbs key, the extra AddPreset round is harmless.
	//
	// Standby gate: phantom userActivityUpdate frames are field-confirmed
	// (2026-07-25) and this was the one asker with no gate at all, so a 3am
	// phantom frame could schedule a full key sweep. But a REAL press on a
	// DEAD key layer can look identical when the de-registered keys fail to
	// wake the box (#342: lone frame, no selection, source still STANDBY), so
	// repetition is the discriminator: a phantom is a one-off, a human
	// retries. The second frame within a minute schedules the heal and is
	// allowed one gate-exempt write - the user is standing at the box. Off
	// the WS hot path.
	//
	// The speaker's own key trace (internal/boxlog) names the key behind the
	// frame. When it names a transport key, the per-key webhook already fired
	// from OnKeyEvent and the press was no dead preset key: nothing to heal,
	// nothing to fire, so the whole heuristic stands down. The trace line can
	// trail the gabbo frame by more than boxws's settle window (seen live on
	// the Portable 2026-09-06: the frame settled first, the trace line landed
	// a moment later), so the decision waits for it, bounded, and only while
	// the trace is healthy. It stays active when the trace is silent (sm2
	// without the analytics line, or a level not yet raised) and when the
	// trace named a preset key.
	at := boxws.FrameTime(ctx, time.Now())
	go func() {
		if h.waitForKeyTrace(at) {
			h.logger.Debug("bare user-activity explained by the key trace, legacy thumb path stands down")
			return
		}
		if h.onThumbFrame != nil {
			h.onThumbFrame()
		}
		h.legacyThumbFrame(ctx)
	}()
}

// legacyThumbFrame is the pre-trace handling of a bare userActivityUpdate:
// the #342 dead-key-layer re-sync plus the shared legacy thumb action.
func (h *presetWsHandler) legacyThumbFrame(ctx context.Context) {
	// Reaching here with a group on a thumbs key means the press is lost: the
	// bare frame cannot tell thumbs-up from thumbs-down, so Toggle is never
	// called and the group is not touched. Without this line a bundle from a
	// "forming over the key does nothing" report shows no group-key activity
	// at all, which reads like the key was never pressed (#863).
	if h.groupKeys.Bound(groupkeys.KeyThumbsUp) || h.groupKeys.Bound(groupkeys.KeyThumbsDown) {
		h.logger.Info("a thumbs key carries a saved group, but this press could not be told from the other thumbs key (the speaker's key trace named nothing), so no group was formed or dissolved")
	}
	if h.keyActions.Bound(keyactions.KeyThumbsUp) || h.keyActions.Bound(keyactions.KeyThumbsDown) {
		h.logger.Info("a thumbs key carries a key action (sleep timer, snooze, a bass step, shuffle or repeat), but this press could not be told from the other thumbs key (the speaker's key trace named nothing), so the action did not run")
	}
	go func() {
		src, _, status := h.nowPlayingSummary()
		playing := status == "PLAY_STATE" || status == "BUFFERING_STATE"
		if src == "STANDBY" && !playing {
			now := time.Now().Unix()
			if h.resync.standbyThumbRepeat(now) {
				h.logger.Info("repeated thumb frames from a box reading STANDBY: treating as real presses on a dead key layer, scheduling the re-sync (#342)")
				h.resync.grantStandbyOK()
				h.resync.request(h.logger, "thumb-repeat")
				return
			}
			h.logger.Info("thumb frame while the box idles in STANDBY (phantom), not scheduling a key re-sync")
			return
		}
		h.resync.request(h.logger, "thumb")
	}()
	if h.webhooks == nil {
		return
	}
	h.webhooks.FireThumb(ctx)
}

// OnPowerKey fires the configured "power" webhook on a power-off (standby)
// event. Additional-only: STR cannot suppress the firmware power toggle. boxws
// only calls this on the standby transition, which STR never causes itself, so
// the webhook does not false-fire on STR's own wake-for-recall.
func (h *presetWsHandler) OnPowerKey(ctx context.Context) {
	if h.webhooks != nil {
		// Async: the webhook HTTP request must not stall the gabbo read loop.
		go func() {
			if h.webhooks.FireButton(ctx, "power") {
				h.logger.Info("power webhook fired")
			}
		}()
	}
}

// OnPowerWake resumes the last station when the speaker is switched on, the
// Bose-style power-on preset (default on, opt-out per box). boxws fires this on a
// power-on wake: a powerStateUpdated on firmware that sends one, or the
// DO_NOT_RESUME selection restore on firmware that does not. The actual resume
// (webui.ResumeLastPlay) is gated by the per-box setting and a zone-membership
// guard, so a stereo-pair self-wake (which looks identical on the wire) never
// makes the box start playing on its own.
func (h *presetWsHandler) OnPowerWake(_ context.Context) {
	// The firmware loses hardware-key preset registrations across power
	// cycles (field bundles 2026-07-22: the reconcile heals "missing=5/6"
	// slots again and again; users see "preset not assigned" until the next
	// 5-minute reconcile tick, and "after power-on only the first program
	// plays"). Ask for a full re-sync right at the wake so the keys work
	// within seconds instead of minutes. Rate-limited internally.
	h.resync.request(h.logger, "power-wake")
	// The fake marge login decays across the same power cycles: re-check the
	// pairing right at the wake. On a healthy box this is one /info read; on
	// a login-suspect box (a recent 1036 NOT_LOGGED_IN) it re-asserts the
	// account before the user's first press instead of after its failure.
	h.triggerPairAsync(10 * time.Second)
	if h.onPowerWake != nil {
		h.logger.Info("power-on detected, attempting last-station resume")
		h.onPowerWake()
	}
}

// OnConnected fires after the gabbo WebSocket (re)connects (boxws optional
// hook). It recovers the lost-first-press case (#183): when the box wakes from a
// deep/overnight standby it emits the preset/now-selection frame before STR has
// reconnected, so OnPresetSelected never runs and the display shows "service
// unavailable" until a second press. On reconnect STR checks the box and, if it
// is awake but its restored STR selection is not playing, re-pushes the last
// stream through the guarded resume (opt-out, zone, user-stop). A routine idle
// reconnect (box in standby) or a box already playing is a no-op.
func (h *presetWsHandler) OnConnected(_ context.Context) {
	// A gabbo reconnect usually means the box just came back from a standby
	// or reboot - exactly when the firmware tends to have dropped its
	// hardware-key preset registrations (see OnPowerWake). Ask for a full
	// re-sync so the keys are registered again within seconds.
	//
	// UNLESS the box demonstrably idles in STANDBY: the firmware recycles the
	// idle gabbo socket every ~12 minutes, and the unconditional ask here wrote
	// two AddPresets into BoseApp on every recycle, all night - which reset the
	// firmware's deep-standby countdown forever (#119 bundles 2026-07-26:
	// /proc/uptime spanning days; boxes never low-powered since v0.9.17 shipped
	// this path, while v0.9.16 with the same 5-minute READ-ONLY heartbeats deep
	// slept fine - reads are safe, the blind writes are the difference). Every
	// real dead-key moment keeps its own forced trigger: OnPowerWake (power
	// press), OnThumbActivity (dead-press evidence), the urgent 1036/re-pair
	// asks, and the boot-time force-all. Probe errors fall back to the old
	// unconditional ask, so unknown states never lose the heal.
	go h.resyncUnlessIdleStandby()
	// Re-check the fake login too (see OnPowerWake): the reconnect moments
	// are when the MargeHSM state decays on fresh-install boxes.
	h.triggerPairAsync(10 * time.Second)
	// Log-only probe for the deep-standby missed-first-press race (#435): a
	// gabbo reconnect follows a wake/reboot, and if the box activated a preset
	// while our WS was still down, it now sits on that preset's ContentItem but
	// never got the SetURI, so it is not playing. Confirm the signature in field
	// logs before wiring a post-wake reconciliation push. Best-effort, off the
	// hot path.
	go h.logStandbyRaceSignature()
	// One zone read per connect, so the double-press detector knows whether
	// this speaker is grouped before the first zone frame says so.
	go h.refreshGroupMembership(context.Background())
	if h.onBoxReconnect != nil {
		h.onBoxReconnect()
	}
}

// OnUserActivity is the boxws hook for a key somebody pressed.
func (h *presetWsHandler) OnUserActivity(at time.Time) {
	if h.onUserActivity != nil {
		h.onUserActivity(at)
	}
}

// OnStandbyExit fires when the box's source leaves STANDBY for anything else
// (boxws optional hook). It re-registers the hardware keys the moment the
// user is back at the box: the wake write cannot touch the deep-standby
// countdown (the box is awake), and it is the guaranteed heal for firmware
// that silently de-registered the key layer during standby (#487, where dead
// presses emit no frame and no other trigger ever fires).
func (h *presetWsHandler) OnStandbyExit(_ context.Context) {
	// A switch onto STR's source can be the speaker answering STR's own
	// transport commands without ever leaving standby (phantomwake.go). Such
	// a frame is checked against the speaker's own word first: acting on it
	// would cancel a held standby, record a wake that never happened and ask
	// for a key re-sync of a sleeping speaker. A real wake answers the first
	// read, so it acts after one now_playing read; a speaker that does not
	// answer at all is taken at the frame's word, as before.
	if w := h.wakeChecks.take(); w != nil {
		go func() {
			if w.settled() == wakeStandby {
				return // settleWakeCheck logs it
			}
			h.actOnStandbyExit()
		}()
		return
	}
	h.actOnStandbyExit()
}

// actOnStandbyExit is OnStandbyExit for a frame that is a wake.
func (h *presetWsHandler) actOnStandbyExit() {
	// A ring standby still waiting for the bus is stale now: the box is on
	// again (powergate.go).
	if h.powerGate.cancelHeldStandby(false) {
		h.logger.Debug("box power signal: held standby superseded by a wake, dropped", "source", "gabbo")
	}
	// Dedupe against the syslog ring's report of the same wake (powergate.go).
	if !h.admitPower(powerSignalWake, originGabbo) {
		return
	}
	h.standbyExit()
}

// standbyExit is what a standby exit does, whichever origin reported it.
func (h *presetWsHandler) standbyExit() {
	h.resync.noteSourceChange()
	h.resync.request(h.logger, "standby-exit")
	// A chassis whose syslog ring is not read still gets the clock check
	// here; the keeper's rate limit drops the twin of a ring wake.
	standbyClockOnPower("wake")
	// The user just switched the box on. If the firmware had dropped a stream
	// while the box was off, STR replays it NOW - on the user's own action -
	// instead of powering the speaker on by itself (#487).
	if h.onStandbyExit != nil {
		go h.onStandbyExit()
	}
}

// resyncUnlessIdleStandby is OnConnected's re-sync decision, off the WS hot
// path. One now_playing read: a box sitting in STANDBY and not playing gets no
// forced AddPreset sweep (the deep-standby fix, #119); anything else - another
// source, an active play state, or a failed probe - still asks. Since the
// execution-site standby gate exists, the ask is re-checked (and possibly
// deferred to the wake) right before the write, so a failed probe here no
// longer guarantees a write - it only forwards the decision.
func (h *presetWsHandler) resyncUnlessIdleStandby() {
	if h.boxHost != "" {
		// Let a mid-transition source settle so a wake in progress is not
		// misread as idle standby (the wake also fires OnPowerWake's own ask).
		time.Sleep(1500 * time.Millisecond)
		src, _, status := h.nowPlayingSummary()
		playing := status == "PLAY_STATE" || status == "BUFFERING_STATE"
		if src == "STANDBY" && !playing {
			h.logger.Info("preset self-heal: reconnect while the box idles in STANDBY, skipping the forced key re-sync so deep standby can engage (#119)")
			return
		}
	}
	h.resync.request(h.logger, "reconnect")
}

// logStandbyRaceSignature records (log-only) whether, shortly after a gabbo
// reconnect, the box is parked on one of STR's own preset streams without
// playing it - the tell-tale of a deep-standby first press that arrived while
// our WebSocket was still reconnecting (#435). It changes no behaviour; it
// exists so a field diagnostic proves the race before a reconciliation push is
// added. One now_playing read after a short settle.
func (h *presetWsHandler) logStandbyRaceSignature() {
	if h.boxHost == "" {
		return
	}
	// Let the reconnect and the box's own (failing) self-activation settle.
	time.Sleep(4 * time.Second)
	readAt := time.Now()
	np, ok := fetchNowPlaying(h.boxHost)
	if !ok {
		return
	}
	// The same read tells a tap soon after the reconnect what played, until
	// the bus carries its own now-playing frame (tapholdsave.go).
	h.nowPlaying.seed(np.Raw, readAt)
	source, location, playing := np.Source, np.Location(), np.IsPlaying()
	// And the bus's source tracker, which an agent restart left empty: a
	// CineMate sitting on its TV input sends no source frame until STR's
	// radio takes over, which then read as a change from "" and was not
	// remembered as a takeover from the TV (#2591, v1.20.1 diagnostic). It
	// also lets the power gate tell after a restart that the speaker is on.
	h.seedProbeSource(source)
	if isSTRStreamURL(location) && !playing {
		h.logger.Warn("standby-race probe: box parked on an STR preset stream but NOT playing after a gabbo reconnect; candidate missed first-press (#435)",
			"location", location, "source", source)
		return
	}
	h.logger.Info("standby-race probe: box state after gabbo reconnect",
		"source", source, "playing", playing, "onSTRPreset", isSTRStreamURL(location))
}

// seedProbeSource hands the reconnect probe's source to the bus's tracker
// (seedBusSource), which keeps it only while no frame has named one.
func (h *presetWsHandler) seedProbeSource(source string) {
	if h.seedBusSource != nil && h.seedBusSource(source) {
		h.logger.Debug("standby-race probe: seeded the bus's source after the reconnect", "source", source)
	}
}

// OnEnterStandby fires when the box's UPnP (STR) source drops to STANDBY on a
// power-off. It clears the transport so ST20 (scm) firmware that oscillates
// UPNP<->STANDBY does not switch the speaker back on (#197). boxws calls this via
// an optional interface, so only handlers that wire it (this one) react.
func (h *presetWsHandler) OnEnterStandby(_ context.Context) {
	// The ring may have read the same power-off first and be holding it for
	// exactly this frame: the bus carries the fresh key stamp the standby
	// classifier needs, so the bus report acts and the ring's copy is the
	// duplicate (powergate.go).
	if h.powerGate.cancelHeldStandby(true) {
		h.logger.Debug("box power signal: the bus reported the standby the ring was holding, ring copy dropped")
	}
	// Dedupe against a ring report that already went through the door.
	if !h.admitPower(powerSignalStandby, originGabbo) {
		return
	}
	h.enterStandby()
}

// enterStandby is what a standby entry does, whichever origin reported it.
func (h *presetWsHandler) enterStandby() {
	// Same as standbyExit: the bus-only path still gets its clock check.
	standbyClockOnPower("standby")
	if h.onEnterStandby != nil {
		h.onEnterStandby()
	}
}

// OnSetupAPRaised reacts to the firmware raising its own setup access point
// (boxws optional hook, #873): the speaker is about to leave the home Wi-Fi.
//
// Two things happen, and neither of them tries to stop the firmware. The
// episode is recorded so the desktop app can afterwards say what the speaker
// was doing during a window in which it answered nothing at all, and the
// SETUP source is cleared NOW instead of at the watcher's next tick, which on
// the reporter's box could be up to five minutes away.
func (h *presetWsHandler) OnSetupAPRaised(_ context.Context) {
	if h.onSetupAPRaised != nil {
		h.onSetupAPRaised()
	}
}

// OnSourcePlaying reacts to the box switching onto a streaming source: the
// moment a persisted default group re-forms around its master (#70). boxws
// calls this via an optional interface, so only handlers that wire it react.
func (h *presetWsHandler) OnSourcePlaying(_ context.Context, _ string) {
	if h.onSourcePlaying != nil {
		h.onSourcePlaying()
	}
}

// OnSourceAux fires the configured "aux" webhook when the box switches to the
// AUX input. Additional-only.
func (h *presetWsHandler) OnSourceAux(ctx context.Context) {
	// A key action on AUX (snooze) wins over its webhook, as on the thumbs
	// keys: one thing per key. The alarm clock sees the press through
	// OnSourceChanged.
	if h.keyActions.Bound(keyactions.KeyAux) {
		h.logger.Debug("aux carries a key action, its webhook does not fire", "action", h.keyActions.Action(keyactions.KeyAux))
		return
	}
	if h.webhooks != nil {
		// Async: the webhook HTTP request must not stall the gabbo read loop.
		go func() {
			if h.webhooks.FireButton(ctx, "aux") {
				h.logger.Info("aux webhook fired")
			}
		}()
	}
}

// OnZoneChanged records the box's live multiroom/stereo-pair membership. A zone
// being FORMED is still log-only on purpose: the box may have formed it itself
// (AfterTouch / Bose app), and STR must NOT feed a box-native group into the
// reconcile store, or PeriodicZoneReconcile would try to re-form it via /setZone
// and fight the firmware's own pairing. The desktop multiroom tab already reads
// the live zone via /getZone polling and can dissolve it; this typed log makes
// box-formed groups visible in a diagnostic bundle instead of an "unrecognized
// frame".
//
// What IS handed on either way is the bare fact of what the firmware just said,
// because nothing acted on a DISSOLVE before: when the firmware dropped a zone
// by itself STR's own group document stayed on NAND for good and silently
// disabled the power-on resume (ST20, 2026-08-22: dissolved at 14:08, still
// standing down as "in a zone" at 20:55). It only records the contradiction; the
// document is dropped by the resume path once a live read agrees with the frame.
// The forming frame is passed on for the same accounting, and only for that: it
// withdraws a doubt the firmware's own mid-change dissolve had recorded against
// a group that then formed fine. Neither call writes to the reconcile store.
func (h *presetWsHandler) OnZoneChanged(_ context.Context, z boxws.ZoneState) {
	// The double-press detector needs to know: inside a zone one press can
	// arrive as two selection frames (doublepress.go).
	h.group.zone.Store(membership(z.Master != ""))
	if z.Master == "" {
		h.logger.Info("zone changed: dissolved")
	} else {
		h.logger.Info("zone changed", "master", z.Master, "senderIsMaster", z.SenderIsMaster, "members", len(z.Members))
	}
	if h.zoneChanged != nil {
		h.zoneChanged(z.Master)
	}
	if h.zoneMembers != nil {
		members := make([]boxapi.ZoneMember, 0, len(z.Members))
		for _, m := range z.Members {
			members = append(members, boxapi.ZoneMember{DeviceID: m.DeviceID, IP: m.IP, Role: m.Role})
		}
		h.zoneMembers(z.Master, members)
	}
}

// OnGroupChanged reacts to the box's stereo pair changing. The one action taken
// is on a TEARDOWN: drop STR's own pair record for this speaker.
//
// Every speaker in a pair keeps a copy of the pair document in STR's cloud
// stand-in, and until now only the speaker the teardown was issued THROUGH ever
// cleared it. Undo the pair in the Bose app and the other speaker kept its copy
// indefinitely; the same happened when a dissolve reached only one member. A
// speaker that still believes it is half of a pair is not offered for pairing
// again, which is how a user with three SoundTouch 10s ended up unable to pair
// at all (field, 2026-08-04).
//
// The frame is emitted by each member's own firmware about itself, so acting on
// it needs no reachability between the speakers - which is exactly what is
// missing between series-I boxes.
//
// Only the teardown is acted on. A pair being FORMED must not write a record
// here: the master installs one canonical document on both speakers, and
// letting the right-hand speaker write its own view is the divergence that
// desynced pairs in the first place.
func (h *presetWsHandler) OnGroupChanged(_ context.Context, g boxws.GroupState) {
	h.group.pair.Store(membership(g.Paired()))
	if g.Paired() {
		h.logger.Info("stereo pair changed on the box", "id", g.ID, "master", g.Master, "members", len(g.Members))
		return
	}
	if h.margeGroupClear == nil {
		h.logger.Info("stereo pair dissolved on the box (no marge record to clear)")
		return
	}
	h.margeGroupClear("the box reported its stereo pair dissolved")
}

// spotifyStreamURL is the agent-local URL the box's UPnP renderer fetches for
// ad-hoc Spotify audio (see boxurl.SpotifyDefault for the .ogg-suffix rationale).
var spotifyStreamURL = boxurl.SpotifyDefault()

// spotifyEngineMissing is a var so the tests can stand in for the NAND.
var spotifyEngineMissing = webui.SpotifyEngineMissing

// playSpotifyPreset recalls a Spotify preset: wake + pair the box, tell
// go-librespot to play the saved URI (autonomous, no app), then point the
// box at the live /spotify/stream so it plays the audio over UPnP.
func (h *presetWsHandler) playSpotifyPreset(ctx context.Context, seq uint64, pressAt time.Time, slot int, p presets.Preset) {
	// Log the inputs up front so a remote "recall does nothing" report (e.g.
	// ST20 #45) shows immediately which precondition failed: no Spotify
	// manager, no stored account/URI on the preset, or go-librespot not ready.
	h.logger.Info("spotify preset recall start", "slot", slot,
		"hasURI", p.URI != "", "account", anonymise.MaskAccount(p.Account), "type", p.Type, "spotifyMgr", h.spotify != nil)
	defer h.keyRecall.begin(slot, seq)()
	if h.spotify == nil {
		h.logger.Warn("spotify preset recall: no Spotify manager on this box", "slot", slot)
		return
	}
	if p.URI == "" {
		h.logger.Warn("spotify preset recall: preset has no Spotify URI, cannot autoplay", "slot", slot, "name", p.Name)
		return
	}
	// The engine binary is not on the speaker: no press can play until the
	// speaker update brings it back, so say it now instead of waiting out a
	// cold start and two logins (#2694). Mirror of the app path's gate
	// (webui recallgate.go).
	if spotifyEngineMissing() {
		h.logger.Warn("spotify preset recall: the Spotify engine is not on this speaker; the speaker update brings it back", "slot", slot, "name", p.Name)
		h.displayMessage(webui.DisplayMsgSpotifyEngine)
		if h.noteSpotifyKeyNoLogin != nil {
			// Recorded as engine-missing: NoteSpotifyKeyNoLogin asks for the
			// engine itself.
			h.noteSpotifyKeyNoLogin(slot)
		}
		return
	}
	// No live session AND no persisted Spotify login means go-librespot has no way
	// to start playback on its own, so a hardware press would do nothing but thrash
	// the box. Skip with a clear log instead of the silent retry loop (#45 Pierre).
	// Gate on CanRecall (live session OR persisted credential), NOT a persisted
	// credential alone: a box with a live-but-never-persisted zeroconf session
	// plays Spotify fine yet LoggedIn() is false, and gating on the credential
	// alone wrongly skipped its recall (Patrick, ST10, 2026-06-24). Mirror of the
	// soft/app path in internal/webui (the two recall paths must stay in sync).
	if !h.spotify.CanRecall(ctx) {
		h.logger.Warn("spotify preset recall: speaker not logged into Spotify and no live session; log it into Spotify once first", "slot", slot, "name", p.Name)
		h.displayMessage(webui.DisplayMsgSpotifyLogin)
		if h.noteSpotifyKeyNoLogin != nil {
			h.noteSpotifyKeyNoLogin(slot)
		}
		return
	}
	// The apps hear of a refusal of the signed-in account only when no other
	// one plays the key (spotify refusalhold.go).
	release := h.spotify.HoldKeyRefusal(p.Account, p.URI)
	defer release()
	if !h.spotify.Ready() {
		// Cold start: pressed right after boot, before go-librespot finished
		// authenticating. Wait briefly instead of doing nothing (which left the
		// box on the idle "select a preset" screen and forced a second press
		// once go-librespot was ready). Bounded so a genuinely unconfigured
		// manager does not hang the handler forever.
		h.logger.Info("spotify preset pressed before manager ready, waiting", "slot", slot)
		for i := 0; i < 24 && !h.spotify.Ready(); i++ {
			time.Sleep(500 * time.Millisecond)
		}
		if !h.spotify.Ready() {
			h.logger.Warn("spotify preset pressed but manager not ready after wait", "slot", slot)
			h.displayMessage(webui.DisplayMsgIfOffline)
			return
		}
	}
	// The key's account has no login here, the account logged in is known not
	// to stream and no other stored one is known to: no play is started, and
	// the apps ask for the login (spotify keywithoutlogin.go, #1587). Before
	// the plan gate, which would judge the logged-in account and say nothing
	// about the key's. Mirror of the app path's gate (webui recallgate.go).
	if _, missing := h.spotify.KeyNeedsItsLogin(p.Account, p.URI); missing {
		h.logger.Warn("spotify preset recall: the key's account has no login on this speaker and no account on it can play the key; a tap on the speaker in the Spotify app from the key's account brings it back",
			"slot", slot, "name", p.Name, "account", anonymise.MaskAccount(p.Account))
		h.displayMessage(webui.DisplayMsgSpotifyLogin)
		if h.noteSpotifyKeyOutcome != nil {
			h.noteSpotifyKeyOutcome(slot, h.spotify.NewKeyLoginMissingError(p.Account, nil), time.Now())
		}
		return
	}
	// A free/open Spotify account cannot autonomously play a saved context, so a
	// hardware-button recall would silently produce no audio. Skip it and log the
	// reason rather than thrashing the box (#45). The desktop app surfaces the
	// "needs Premium" note; the hardware press has no UI to show it. Asked for
	// the key's own account, like the app path: a key another account saved
	// switches to it in PlayAccount, so the logged-in plan does not decide (#1947).
	if required, why := h.spotify.PremiumRequiredForKeyWhy(p.Account, p.URI); required {
		// account and why: whose plan the verdict was about (#1947).
		h.logger.Warn("spotify preset recall: account is free/open, recall needs Premium; skipping", "slot", slot, "name", p.Name,
			"account", anonymise.MaskAccount(p.Account), "why", why)
		return
	}

	// A key holding its account's own list (Liked Songs) whose account has no
	// login here would play the logged-in person's list: it does not play,
	// and the apps say whose login is missing (spotify keyaccountnologin.go,
	// discussion #1077). Mirror of the app path's gate (webui recallgate.go).
	if name, missing := h.spotify.KeyAccountWithoutLogin(p.Account, p.URI); missing {
		h.logger.Warn("spotify preset recall: the key holds its account's own list and the speaker has no login of that account; not playing it with another account",
			"slot", slot, "name", p.Name, "account", anonymise.MaskAccount(p.Account))
		h.displayMessage(webui.DisplayMsgSpotifyLogin)
		if h.noteSpotifyKeyOutcome != nil {
			h.noteSpotifyKeyOutcome(slot, spotify.NewKeyAccountNoLoginError(name), time.Now())
		}
		return
	}

	// Mark a recall BEFORE the box attaches (PlayURLMime below / the box's own
	// self-activation) so ServeOgg does not resume the old mid-position track;
	// Play drives the new shuffled track from its start. Arm the boundary cut
	// in the same breath: the fresh attachment must never be fed the OLD
	// track's audio while the new context loads (the 20+s same-preset
	// re-press, live Portable 2026-08-21).
	//
	// Not for a press a newer one has replaced: the first half of a double
	// press would count as asked for after row 2's start, and that one would
	// stand down for it.
	if h.pressSeq.Load() != seq {
		h.logger.Info("spotify recall superseded before it began, standing down", "slot", slot)
		return
	}
	h.spotify.SetRecalling()
	h.spotify.ArmRecallCut()
	armedAt := time.Now()
	playCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	// Show the preset on the box display IMMEDIATELY: point the box at this
	// slot's stream first so now_playing shows the name and a buffering state
	// right away. Without this the box flashes its own "service unavailable /
	// select a preset" while we load, and the user, seeing no feedback, presses
	// another preset and causes chaos. The box buffers until go-librespot
	// produces audio just below. Uses the per-slot URL the box already
	// self-activated, so this re-confirms it rather than switching URLs.
	slotURL := boxurl.SpotifySlot(slot)
	if err := h.renderer.PlayURLMime(playCtx, slotURL, p.Name, p.Art, "audio/ogg"); err != nil {
		h.logger.Warn("spotify upnp play (display) failed, will verify+retry", "slot", slot, "err", err)
	}
	// Record this hardware recall as the last play so the power-button
	// wake-resume can bring the Spotify stream back. The returned recall
	// generation feeds the verify's supersession check below.
	var gen uint64
	if h.noteLastPlay != nil {
		if h.pressSeq.Load() != seq {
			h.logger.Info("spotify recall superseded before push, standing down", "slot", slot)
			return
		}
		gen = h.noteLastPlay(slotURL, p.Name, p.Art, "audio/ogg")
		h.keyRecall.setGen(seq, gen)
	}
	// The box answers a Spotify key with its own self-activation, which it
	// refuses (1036) and tears down to INVALID_SOURCE, taking the push above
	// with it. Put the box back on the stream as soon as that settles instead
	// of at the first verify tick, see rePointSpotifyAfterSourceReject.
	go h.rePointSpotifyAfterSourceReject(seq, gen, pressAt, slot, p)
	// Wake from standby + ensure pairing (the box is awake on a hardware press,
	// so these return fast); kept AFTER the display push so the buffering state
	// shows without waiting on them.
	if h.boxHost != "" {
		wakeCtx, c := context.WithTimeout(ctx, 8*time.Second)
		if err := boxcli.WakeAndWait(wakeCtx, h.boxHost, 6*time.Second, h.logger); err != nil {
			h.logger.Warn("could not bring box out of STANDBY", "err", err)
		}
		c()
	}
	h.triggerPairAsync(6 * time.Second)
	// A newer press owns the engine now. This matters most for a second press
	// of the same key that plays row 2 (#1110): loading this context again
	// would take the "re-press of the playing key = next track" fast path and
	// skip a song the listener is about to leave anyway.
	if h.pressSeq.Load() != seq {
		h.logger.Info("spotify recall superseded before the context load, standing down", "slot", slot)
		return
	}
	// Load the playlist (audio): a default preset resumes where the user left off
	// (shuffle off, in-order); a shuffle preset starts on a fresh random track.
	playAt := time.Now()
	err := h.spotify.PlayAccount(playCtx, p.URI, p.Account, spotify.PlayOptions{Shuffle: p.Shuffle, Repeat: p.Repeat})
	release()
	if errors.Is(err, spotify.ErrSpotifyNotReachable) && !h.sessionlessStandDown(seq, gen, pressAt) {
		// A login is there, Spotify was not reachable yet (a network still
		// settling after a boot, an engine slow to log in). One more go,
		// with a budget of its own, usually finds it up (#2300: the engine
		// logged in six seconds after the press gave up).
		h.logger.Warn("spotify recall: Spotify is not reachable yet although the speaker has a login, trying once more", "slot", slot)
		retryCtx, retryCancel := context.WithTimeout(ctx, 25*time.Second)
		err = h.spotify.PlayAccount(retryCtx, p.URI, p.Account, spotify.PlayOptions{Shuffle: p.Shuffle, Repeat: p.Repeat})
		retryCancel()
	}
	if errors.Is(err, spotify.ErrStartSuperseded) {
		h.logger.Info("spotify recall: something newer was asked for before the context load, standing down", "slot", slot)
		return
	}
	if err != nil {
		if notReachable := errors.Is(err, spotify.ErrSpotifyNotReachable); notReachable || errors.Is(err, spotify.ErrNoSpotifySession) ||
			errors.Is(err, spotify.ErrKeyAccountNoLogin) || errors.Is(err, spotify.ErrKeyLoginMissing) {
			// No session: a retry only re-points the speaker at a stream that
			// never carries audio until it gives up on "no source". Stop it and
			// end the recall, unless a newer press or play owns the speaker by
			// now. Without a login the next press meets the CanRecall gate
			// above; with one that could not reach Spotify, the next press
			// simply tries again.
			if h.sessionlessStandDown(seq, gen, pressAt) {
				h.logger.Info("spotify recall: no Spotify session, and a newer action already took over; leaving the speaker alone", "slot", slot, "notReachable", notReachable)
				return
			}
			msg := webui.DisplayMsgSpotifyLogin
			switch {
			case notReachable:
				msg = webui.DisplayMsgSpotifyUnreachable
				h.logger.Warn("spotify recall: Spotify is not reachable yet although the speaker has a login, stopping instead of retrying further; press the key again in a moment", "slot", slot)
			case errors.Is(err, spotify.ErrKeyLoginMissing):
				// A tap from the key's account is what brings the key back;
				// the display's "tap this speaker once in the Spotify app"
				// says exactly that.
				h.logger.Warn("spotify recall: the key's account has no login on this speaker and the logged-in account cannot open the key's list, stopping instead of retrying; a tap on the speaker in the Spotify app from the key's account brings it back", "slot", slot)
			default:
				h.logger.Warn("spotify recall: the speaker has no Spotify login it can use, stopping instead of retrying; pick this speaker in the Spotify app once", "slot", slot)
			}
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if serr := h.renderer.Stop(stopCtx); serr != nil {
				h.logger.Warn("spotify recall: stopping the speaker after the failed recall did not work", "slot", slot, "err", serr)
			}
			cancel()
			h.displayMessage(msg)
			if h.noteSpotifyKeyOutcome != nil {
				h.noteSpotifyKeyOutcome(slot, err, playAt)
			}
			return
		}
		h.logger.Warn("spotify play (initial) failed, will verify+retry", "slot", slot, "err", err)
	} else if h.repushAfterRecall != nil {
		// The context loaded: mirror the app path's conditional post-boundary
		// re-push, which drops the box's buffer only when stale pre-boundary
		// audio reached it despite the armed cut. gen lives in the same
		// generation space as the webui's recalls (NoteLastPlay).
		go h.repushAfterRecall(gen, pressAt, slot, armedAt)
	}
	// A refused audio key, or a key that played with the speaker's current
	// account because Spotify refused its own: said to the apps, unless a
	// newer press or play owns the speaker by now.
	if h.noteSpotifyKeyOutcome != nil && !h.sessionlessStandDown(seq, gen, pressAt) {
		h.noteSpotifyKeyOutcome(slot, err, playAt)
	}
	// Verify+retry in the background: the first press after a cold boot races
	// go-librespot's auth, so the box gets no audio and the user had to press
	// twice. This retries until the box actually plays, with no latency on the
	// happy path (the initial attempt above already played).
	go h.verifySpotifyPlaying(seq, gen, pressAt, slot, p)
	h.logger.Info("spotify preset recalled", "slot", slot, "name", p.Name, "account", anonymise.MaskAccount(p.Account))
}

// userAdjustedSince reports whether the box saw a physical key press (any
// userActivityUpdate) after anchor plus a small epsilon. The epsilon exists
// because the anchoring press ITSELF emits a userActivityUpdate; anything
// later means the user interacted with the box again. nil-safe: without the
// boxws wiring (tests, exotic firmware) it reads as "no interaction".
func (h *presetWsHandler) userAdjustedSince(anchor time.Time) bool {
	if h.lastUserActivity == nil {
		return false
	}
	return h.lastUserActivity().After(anchor.Add(2 * time.Second))
}

// readBoxVolume returns the box's current target volume (0 on any error / no box
// host). Best-effort, used to remember the user's level across a recall.
func (h *presetWsHandler) readBoxVolume() int {
	if h.boxHost == "" {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if v, err := boxapi.New(h.boxHost).GetVolume(ctx); err == nil {
		return v.Target
	}
	return 0
}

// restorePreRecallVolume no longer changes the volume. It observes and records
// what the box did across a recall recovery, and nothing more.
//
// It used to re-apply the level the box had before the recall, because a
// 1036-standby recovery brings some speakers back at their own default (~30)
// and a recovered preset could blast the room (v0.9.18, reported on a
// Portable). To avoid fighting a level the user had just chosen, it stood down
// whenever a userActivityUpdate arrived after the press.
//
// That guard cannot be trusted. On 2026-08-05 a field bundle showed the box
// emitting userActivityUpdate as a consequence of STR's OWN write into it, and
// phantom frames with nobody near the speaker were already on file from
// 2026-07-25 (see project_autoresume_stop_discriminator). The signal that was
// supposed to distinguish "the user chose this level" from "the box defaulted
// to it" does neither reliably, and the same bundle class already caught the
// restore pushing a level DOWN over a user's correction ("from=34 to=10",
// twice).
//
// A control that cannot tell whose intent it is enforcing should not enforce
// one. The speaker's own volume behaviour now stands, which is also what a
// Bose speaker did before STR existed. The observation stays because it is the
// only way to see from a diagnostic bundle whether loud wake-ups return.
func (h *presetWsHandler) restorePreRecallVolume(pressAt time.Time, preVol int) {
	if preVol <= 0 || h.boxHost == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cur, err := boxapi.New(h.boxHost).GetVolume(ctx)
	if err != nil || cur.Target == preVol {
		return
	}
	h.logger.Info("volume changed across a recall recovery; leaving the speaker's own level alone",
		"before", preVol, "after", cur.Target, "userActivitySincePress", h.userAdjustedSince(pressAt))
}

// verifyPlayURL confirms the box started playing a UPnP (radio) recall and
// re-issues it a few times if not, fixing the "first hardware press after
// reboot does nothing" race for radio presets too. mime is the DIDL label of
// the initial play ("" = audio/mpeg default); the retries must re-issue with
// the SAME label or an AAC station recovered here would fall back to silence
// (#252).
func (h *presetWsHandler) verifyPlayURL(seq, gen uint64, pressAt time.Time, slot int, url, name, icon, mime string) {
	// All stand-down checks anchor to pressAt, the moment the user pressed the
	// key (stamped on the gabbo read loop). The old anchor - verify-start,
	// i.e. after the initial SOAP push and wake - meant a user stop or a 1036
	// rejection that landed DURING a slow push was invisible to the loop.
	// Fast recovery for the wrong-state race, before the 5 s loop below: on a
	// Wave the box answers every hardware press with 1036
	// UpnpRcvdContentItemInWrongState about 0.8 s in, because it first tries to
	// activate its OWN stored ContentItem (which no longer works without the
	// Bose cloud) and STR's push lands while that teardown is still running.
	// Waiting a full verify tick to react leaves the user in silence for five
	// seconds; re-pushing as soon as the rejection is visible is the automatic
	// version of the second press users learned to do by hand.
	// Capture the user's volume before any recovery runs: the box FORGETS its
	// volume across a 1036-standby and comes back at its own default (~30) after
	// STR wakes it, so a recovered preset would otherwise blast the room (field:
	// scm/taigan remote-preset -> reattach + volume reset). Restored at the
	// success below, only if it actually changed.
	preVol := h.readBoxVolume()
	h.rePushAfterSourceReject(seq, gen, pressAt, slot, url, name, icon, mime)
	// Up to 5 attempts (~25s): a box waking from a deep/overnight standby can
	// take longer than the old 3-attempt (~15s) window to finish bringing its
	// network and playback subsystem back up before it accepts the stream (#183).
	nudged := false
	for attempt := 1; attempt <= 5; attempt++ {
		noteRecallActivity()
		time.Sleep(5 * time.Second)
		// A newer press or app recall owns the transport now: this loop's URL is
		// stale, and re-pushing it would flip the box back to the previous
		// station ("pressed 2, got 1"). The soft path has had this guard all
		// along (verifyRecall's recallGen); the hardware loop lacked it.
		if h.superseded(seq, gen) {
			h.logger.Info("hardware recall superseded by a newer play, standing down", "slot", slot)
			return
		}
		// Success means the box is playing THIS recall, not merely "some play
		// state". A bare play-state check silently passed the exact failure the
		// verify exists for: on a Wave every hardware press is rejected with 1036
		// UpnpRcvdContentItemInWrongState, the box then flips UPNP -> INVALID_SOURCE
		// -> UPNP while still reporting a stale PLAY/BUFFERING state from the
		// previous stream, and it never fetches the new URL. boxIsPlaying read that
		// as success at the first tick, so the recall returned silently: the display
		// showed the station, no audio ever came, no retry ran and no wedge strike
		// was recorded. The Spotify verify already keys off the now_playing location
		// for this very reason (see boxPlayingSpotify); radio now does too.
		// The box pulling THIS SLOT's proxied stream since the press is proof it
		// is playing what we pushed, and it is checked FIRST because now_playing
		// lags: a Portable kept naming the PREVIOUS preset for seconds after it
		// had already opened the new stream, so a location check alone declared a
		// healthy recall dead and the "repair" tore the working stream down.
		if ok, signal := h.recallReachedAudioSignal(slot, url, pressAt); ok {
			// The verify used to exit success SILENTLY, which hid the #419
			// Finding-1 false positive (a stale same-slot now_playing passing
			// the check) from every bundle. Log the deciding signal plus the
			// box's own view: signal=now_playing with source=INVALID_SOURCE or
			// an empty itemName IS that false success, now visible.
			src, item, status := h.nowPlayingSummary()
			h.logger.Info("hardware recall: verify success", "slot", slot,
				"attempt", attempt, "signal", signal,
				"source", src, "itemName", item, "playStatus", status)
			h.restorePreRecallVolume(pressAt, preVol)
			if h.noteBoxHealthy != nil {
				h.noteBoxHealthy()
			}
			return
		}
		// The user powered the box off during the recall: the box reads "not
		// playing" only because it is in standby. Re-pushing here re-arms the
		// transport the power-off cleared, which on scm ST20 firmware bounces the
		// speaker back on (#197, the "start via preset then power off" trigger). A
		// genuine deep-standby wake (#183) carries no recent power-off, so the
		// legitimate retry still runs.
		if h.poweredOffSince(pressAt) {
			h.logger.Info("hardware recall: box powered off mid-recall, not re-pushing (#197)", "slot", slot)
			return
		}
		// The user deliberately stopped playback (gabbo STOP_STATE, e.g. the Bose
		// remote's stop key) after this press: the stop must hold, like the webui
		// side's stand-down, instead of being overridden by a re-push.
		if h.userStoppedSince(pressAt) {
			h.logger.Info("hardware recall: user stopped playback mid-recall, not re-pushing", "slot", slot)
			return
		}
		h.logger.Warn("hardware recall not playing yet, retrying", "slot", slot, "attempt", attempt)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		// standDown re-checks the loop-top conditions right before every
		// escalation below: the currentBoxSource probe, the nudge settle and
		// the wake together stretch several seconds past the loop-top check,
		// and a user power press inside that gap was correctly classified and
		// stamped - but the already-running iteration then toggled the box
		// straight back on (#197 check-then-act).
		standDown := func() bool { return h.recallStandDown(seq, gen, pressAt) }
		// A box stuck in INVALID_SOURCE ignores wake (WakeAndWait only toggles
		// out of STANDBY) and inertly ACKs every SetURI+Play without ever
		// fetching audio; in the mojo/ST30 field bundle the ONLY successful
		// source activation of the day followed a real sys-power toggle. If the
		// box still reports INVALID_SOURCE by the third attempt, send one
		// bounded nudge before pushing again. The source probe (an up-to-4s
		// :8090 read) only runs on the attempt that can consume it.
		if attempt == 3 && !nudged {
			if src := h.currentBoxSource(); nudgeStuckSource(attempt, nudged, src) || h.inertAckNudge(src, slot, url, pressAt) {
				nudged = true
				if standDown() {
					h.logger.Info("hardware recall: stand-down while preparing the sys-power nudge, leaving the box alone", "slot", slot)
					cancel()
					return
				}
				h.logger.Warn("hardware recall: box inert (stuck source or ACKing without fetching), sending one sys-power nudge", "slot", slot, "source", src)
				if err := h.sysPowerToggle(ctx); err != nil {
					h.logger.Warn("hardware recall: sys-power nudge failed", "slot", slot, "err", err)
				}
				time.Sleep(1500 * time.Millisecond)
			}
		}
		// Wake the box first: after the 1036 wrong-state rejection the firmware
		// often gives up on its failed self-activation and powers the source off
		// through INVALID_SOURCE -> STANDBY (field bundles 2026-07-22, all
		// models: the box "switches itself off" after the press). Every retry
		// then pushed SetURI+Play into a sleeping box and the recall never
		// converged, even though the forced re-login had already landed. A
		// user power-off stands the loop down above AND aborts the wake's
		// toggle via the predicate, so waking here only ever reverses the
		// box's own give-up. No-op when the box is awake.
		if err := h.wake(ctx, standDown); err != nil {
			h.logger.Warn("hardware recall retry: could not wake box", "slot", slot, "err", err)
		}
		// The box reset its volume to the box default when it dropped to standby;
		// restore the user's level right after the wake so the recovered preset
		// does not play the room loud for the seconds until the loop-top success
		// check would otherwise restore it. Idempotent (no-op when unchanged).
		h.restorePreRecallVolume(pressAt, preVol)
		// Final gate before the push: the wake can take seconds, and a stop or
		// power press during it must hold.
		if standDown() {
			h.logger.Info("hardware recall: stand-down after wake, not re-pushing", "slot", slot)
			cancel()
			return
		}
		if mime != "" {
			_ = h.renderer.PlayURLMime(ctx, url, name, icon, mime)
		} else {
			_ = h.renderer.PlayURL(ctx, url, name, icon)
		}
		cancel()
	}
	src, item, status := h.nowPlayingSummary()
	h.logger.Warn("hardware recall still not playing after retries", append([]any{"slot", slot,
		"source", src, "itemName", item, "playStatus", status}, h.boxFailureAttrs()...)...)
	if h.noteRecallExhausted != nil {
		h.noteRecallExhausted()
	}
	// The station never answered (or the speaker has no internet; the webui
	// tells the two apart with one reachability check).
	h.displayMessage(webui.DisplayMsgStationDown)
}

// displayMessage forwards to the webui's display message, nil-safe.
func (h *presetWsHandler) displayMessage(kind webui.DisplayMsgKind) {
	if h.showDisplayMessage != nil {
		h.showDisplayMessage(kind)
	}
}

// sourceRejectProbeDelay is how long verifyPlayURL waits before looking for a
// wrong-state rejection of the recall it just pushed. The box reports the 1036
// about 0.8 s after a hardware press and its source flap settles within ~50 ms
// of that, so this both catches the rejection and lets the teardown finish; a
// recall that simply started normally is already playing by now and is left
// alone.
var sourceRejectProbeDelay = 1500 * time.Millisecond

// rePushAfterSourceReject re-issues a recall the box refused with 1036
// UpnpRcvdContentItemInWrongState, without waiting for the first 5 s verify
// tick. The rejection means the box positively declined this stream, so
// pushing it again is a repair rather than a guess; a recall that is already
// playing, a box the user powered off, a deliberate stop, and a recall a newer
// press superseded are all left alone. Fires at most once per recall: the
// verify loop owns everything after it.
func (h *presetWsHandler) rePushAfterSourceReject(seq, gen uint64, pressAt time.Time, slot int, url, name, icon, mime string) {
	time.Sleep(sourceRejectProbeDelay)
	if !h.lastSourceRejectTime().After(pressAt) {
		return // the box did not refuse this recall; the normal verify governs
	}
	if h.superseded(seq, gen) {
		// A newer press/recall owns the transport: clearing it and re-pushing
		// THIS press's URL would actively tear the newer recall down.
		return
	}
	if h.recallReachedAudio(slot, url, pressAt) {
		return // refused once, then started anyway
	}
	if h.poweredOffSince(pressAt) {
		return // #197: never push into a box the user just switched off
	}
	if h.userStoppedSince(pressAt) {
		return
	}
	h.logger.Warn("hardware recall: box refused the stream (wrong state), clearing the transport and pushing again", "slot", slot)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// The rejection's INVALID_SOURCE flap can end in STANDBY within ~1s of the
	// press (the box gives up on its failed self-activation and powers off);
	// re-pushing into that sleeping box did nothing. Wake it first - a no-op
	// when it is awake. The stand-down predicate covers the check-then-act
	// gap: a user power press between the checks above and the wake's toggle
	// must keep the box off (#197).
	standDown := func() bool { return h.recallStandDown(seq, gen, pressAt) }
	if err := h.wake(ctx, standDown); err != nil {
		h.logger.Warn("wrong-state repair: could not wake box", "slot", slot, "err", err)
	}
	if standDown() {
		h.logger.Info("wrong-state repair: stand-down after wake, not re-pushing", "slot", slot)
		return
	}
	// The box refused the stream because its transport is stuck in the wrong
	// state: it is still holding its own dead-cloud ContentItem active (the box
	// answers with name=UNABLE_TO_PROCESS_NOT_LOGGED_IN detail=WrongState). Pushing
	// the IDENTICAL SetURI onto that stuck state is what the box just rejected, so a
	// blind re-push is rejected again and again until a power pull (bundle 55/56
	// ST30, 59/60 Wave, all v0.9.15). Force the transport out of the wrong state
	// first - Stop + ClearURI - then set the URI and Play from a clean slate. This
	// mirrors the proven clean-slot recall that fixed the analogous hardware-skip
	// INVALID_SOURCE wedge on Spotify (HardwareSkip, 59da772). The re-login
	// self-heal fired in parallel from the boxws NOT_LOGGED_IN routing.
	h.clearTransportForRePush(ctx, slot)
	if mime != "" {
		_ = h.renderer.PlayURLMime(ctx, url, name, icon, mime)
	} else {
		_ = h.renderer.PlayURL(ctx, url, name, icon)
	}
}

// clearTransportForRePush forces the box's UPnP transport out of a stuck
// wrong-state before a re-push: a Stop followed by an empty SetAVTransportURI
// (ClearURI) so the firmware releases the dead ContentItem it keeps trying to
// self-activate. Best-effort - both calls are advisory and a wedged renderer may
// ACK them without acting - but starting the re-push from an emptied transport is
// what turns the persistent 1036 loop into a recoverable one. Kept tiny and
// side-effect-free on the happy path: it only runs on the wrong-state repair.
func (h *presetWsHandler) clearTransportForRePush(ctx context.Context, slot int) {
	if h.renderer == nil {
		return
	}
	if err := h.renderer.Stop(ctx); err != nil {
		h.logger.Debug("wrong-state repair: transport stop returned (expected if already stopped)", "slot", slot, "err", err)
	}
	if err := h.renderer.ClearURI(ctx); err != nil {
		h.logger.Debug("wrong-state repair: clear transport URI returned", "slot", slot, "err", err)
	}
}

// rePointSpotifyAfterSourceReject is the Spotify counterpart of
// rePushAfterSourceReject. A Spotify key is stored on the box as a UPNP
// ContentItem, so every press makes the firmware try to activate it itself;
// it refuses that (1036 UpnpRcvdContentItemInWrongState) and tears the source
// down to INVALID_SOURCE, which is what puts its own "not available" message
// on the display. STR's display push lands inside that teardown and is lost
// with it, and the box then sits on INVALID_SOURCE until the first verify tick
// five seconds later re-points it.
//
// That gap is what pressing the key of the playlist that already plays looked
// like (live Portable, 2026-10-22, on v1.0.18 and on main alike): about seven
// seconds of the firmware's message, and because the re-pressed key moves on
// to the next track while nobody listens, the box re-attached after that
// track's start had gone by and buffered for another twenty seconds until the
// track after it began.
//
// So once the refusal has settled, put a box that is NOT on the Spotify stream
// back on it. A box that is on the stream (playing or buffering) is left to
// the verify loop, which owns everything after this single re-point.
func (h *presetWsHandler) rePointSpotifyAfterSourceReject(seq, gen uint64, pressAt time.Time, slot int, p presets.Preset) {
	time.Sleep(sourceRejectProbeDelay)
	if !h.lastSourceRejectTime().After(pressAt) {
		return // the box did not refuse this press; the verify governs
	}
	if h.recallStandDown(seq, gen, pressAt) {
		return // newer press, power-off (#197) or a deliberate stop
	}
	if h.spotify != nil && h.spotify.Streaming() {
		return
	}
	if h.boxOnSpotifyStream() {
		return
	}
	h.logger.Info("spotify recall: the box refused its own copy of the key and dropped the stream, putting it back on the stream now", "slot", slot)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.renderer.PlayURLMime(ctx, boxurl.SpotifySlot(slot), p.Name, p.Art, "audio/ogg"); err != nil {
		h.logger.Warn("spotify recall: re-point after the box's refusal failed, the verify retries", "slot", slot, "err", err)
	}
}

// boxOnSpotifyStream reports whether the box is on STR's Spotify stream in a
// play or buffering state. Seam-aware for the tests.
func (h *presetWsHandler) boxOnSpotifyStream() bool {
	if h.boxOnSpotifyFn != nil {
		return h.boxOnSpotifyFn()
	}
	return boxPlayingSpotify(h.boxHost)
}

// verifySpotifyPlaying confirms the box reached a playing state after a Spotify
// recall and re-issues the recall a few times if not, fixing the "first press
// after reboot does nothing" race without needing a second press.
func (h *presetWsHandler) verifySpotifyPlaying(seq, gen uint64, pressAt time.Time, slot int, p presets.Preset) {
	// Anchors mirror verifyPlayURL: pressAt (the moment of the key press) for
	// the user-stop / power-off stand-downs, seq/gen for supersession.
	// Track the box's 1036 wrong-state rejections so a fresh one within a verify
	// tick forces a re-point instead of trusting the box's playing-looking state.
	lastRejectSeen := pressAt
	for attempt := 1; attempt <= 3; attempt++ {
		noteRecallActivity()
		time.Sleep(5 * time.Second)
		// A newer press or app recall owns the transport: re-pointing at this
		// Spotify slot now would yank the user's newest choice (e.g. a radio
		// press made during this loop's 15s window used to bounce back to
		// Spotify). Stand down.
		if h.superseded(seq, gen) {
			h.logger.Info("spotify recall superseded by a newer play, standing down", "slot", slot)
			return
		}
		// A box that just rejected STR's source (1036 UpnpRcvdContentItemInWrongState,
		// the preset->preset switch race) can report attached + BUFFERING on the
		// Spotify location without ever reaching audio, then detach ~30s later with no
		// music (ST30 4->5, 2026-07-14: "loaded 30s, never played, second press worked").
		// So if a NEW rejection landed since the last tick, do not stand down on the
		// playing-check; fall through to re-point, the automatic version of the user's
		// second press.
		rej := h.lastSourceRejectTime()
		freshReject := rej.After(lastRejectSeen)
		if rej.After(lastRejectSeen) {
			lastRejectSeen = rej
		}
		// Success = the box is actually on the Spotify stream. Use the
		// location-aware check, not a bare play-state: a bounce-to-radio reads
		// as playing (would skip recovery -> double-tap) and a bare Streaming()
		// flaps to false even while Spotify plays (re-pointing on that flap
		// re-attaches and restarts the track). boxPlayingSpotify keys off the
		// now_playing location, so it is true only when Spotify really plays.
		//
		// A fresh 1036 wrong-state normally forces a re-point (the box can hang
		// attached+buffering after it). But if the box has ALREADY reached real
		// PLAY_STATE despite that transient flap, re-pointing would only knock the
		// already-playing box back into buffering (ST30 4->5: "right song plays a
		// few seconds, then stops to the buffering logo"). So on a fresh reject,
		// still stand down when the box is GENUINELY playing (PLAY_STATE, not merely
		// BUFFERING); only re-point a box that is stuck.
		if (h.spotify.Streaming() || boxPlayingSpotify(h.boxHost)) &&
			(!freshReject || boxReallyPlayingSpotify(h.boxHost)) {
			// The speaker plays STR's stream: a restart hint from earlier
			// refusals no longer stands (the radio verify and the app path
			// have always said so; this one did not).
			if h.noteBoxHealthy != nil {
				h.noteBoxHealthy()
			}
			return
		}
		if freshReject {
			switch h.settleAfterReject(slot, func() bool { return h.recallStandDown(seq, gen, pressAt) }) {
			case settlePlays:
				if h.noteBoxHealthy != nil {
					h.noteBoxHealthy()
				}
				return
			case settleElsewhere:
				h.logger.Info("spotify recall: the speaker was paused or put on another source meanwhile, not re-pointing", "slot", slot)
				return
			}
			// A refusal that came during the wait is answered by the
			// re-point below, not once more on the next round.
			lastRejectSeen = h.lastSourceRejectTime()
		}
		if h.superseded(seq, gen) {
			h.logger.Info("spotify recall superseded by a newer play, standing down", "slot", slot)
			return
		}
		// Stand down if the user powered the box off mid-recall, so the re-point
		// below does not re-wake a box the user just switched off (#197).
		if h.poweredOffSince(pressAt) {
			h.logger.Info("spotify recall: box powered off mid-recall, not re-pointing (#197)", "slot", slot)
			return
		}
		// A deliberate stop (gabbo STOP_STATE) after this press must hold; do
		// not re-point the box over the user's stop.
		if h.userStoppedSince(pressAt) {
			h.logger.Info("spotify recall: user stopped playback mid-recall, not re-pointing", "slot", slot)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		// Re-point the box at the stream WITHOUT re-Play: ServeOgg resumes
		// go-librespot on attach, so this re-attaches the box without
		// reshuffling/restarting the track. A re-Play here was the cause of the
		// "same song restarts a few seconds in" the user saw. Only the final
		// attempt does a full re-Play, to recover a genuine cold-boot auth race
		// where the playlist never loaded at all. A playlist that DID load keeps
		// its song: a re-Play there picks a new random song of a shuffle preset,
		// and the Spotify app shows the first one skipped (ST30, 2026-11-02).
		if attempt == 3 && h.spotify.HoldsContext(ctx, p.URI) {
			h.logger.Warn("spotify recall not playing, the engine holds the playlist; re-pointing the box and keeping the loaded song (no re-Play)", "slot", slot)
		} else if attempt == 3 {
			h.logger.Warn("spotify recall not playing, full re-Play (last resort)", "slot", slot)
			if err := h.spotify.PlayAccount(recallintent.WithLastResort(ctx), p.URI, p.Account, spotify.PlayOptions{Shuffle: p.Shuffle, Repeat: p.Repeat}); errors.Is(err, spotify.ErrStartSuperseded) {
				cancel()
				return
			}
		} else {
			h.logger.Warn("spotify recall not playing yet, re-pointing box", "slot", slot, "attempt", attempt)
		}
		// Re-point at the PER-SLOT Ogg URL (not the default), matching the initial
		// recall and the soft path: each Spotify preset gets a unique box-side
		// location so two Spotify presets do not collide on one URL (#22).
		_ = h.renderer.PlayURLMime(ctx, boxurl.SpotifySlot(slot), p.Name, p.Art, "audio/ogg")
		cancel()
	}
	// Give-up teardown: with the box never having attached, a still-"playing"
	// engine has NO consumer, and its passthrough then chews through the whole
	// playlist at download speed while the auto-attach re-fires every few
	// seconds (live ST30 2026-08-19: 30+ tracks skipped in 25 minutes after a
	// refused recall, forwardedKB frozen throughout). Pause the engine so the
	// storm ends with the recall; the next press or app play un-pauses it via
	// PlayAccount. Only when the box really fetched nothing: if it holds an
	// open pull, audio may be seconds away and pausing would kill it.
	if h.spotify != nil && !h.slotFetchLiveNow(slot) {
		pctx, pcancel := context.WithTimeout(context.Background(), 10*time.Second)
		if perr := h.spotify.AbandonRecall(pctx); perr == nil {
			h.logger.Warn("spotify recall still not playing after retries; pausing the engine so it does not skip through the playlist with no listener", "slot", slot)
		} else {
			h.logger.Warn("spotify recall still not playing after retries (engine pause failed)", "slot", slot, "err", perr)
		}
		pcancel()
		h.noteSpotifyRecallRefused(slot, pressAt)
		// Only worth a word on the display when the cause is the connection.
		h.displayMessage(webui.DisplayMsgIfOffline)
		return
	}
	h.logger.Warn("spotify recall still not playing after retries", append([]any{"slot", slot}, h.boxFailureAttrs()...)...)
}

// noteSpotifyRecallRefused counts a Spotify key that ran out of retries toward
// the restart hint when the speaker itself refused it: it answered the press
// with a 1036 and took nothing since. Until now this exhaustion counted nowhere,
// so a speaker refusing every Spotify key never got the hint (#2451: the 1036
// storm built up instead, and an agent update wiped it before anyone saw it).
//
// A key Spotify refused (the account, not the speaker) is not counted: the
// restart would not help, and the Spotify notice already says what does.
func (h *presetWsHandler) noteSpotifyRecallRefused(slot int, pressAt time.Time) {
	if h.noteSpeakerRefusal == nil {
		return
	}
	accountRefused := false
	if h.spotify != nil {
		_, keyAccountRefused := h.spotify.KeyAccountRefusedSince(pressAt)
		accountRefused = keyAccountRefused || h.spotify.AudioKeyRefused() || h.spotify.GroupedRefusal()
	}
	if !spotifyRecallRefusedBySpeaker(h.lastSourceRejectTime().After(pressAt), accountRefused) {
		return
	}
	h.logger.Warn("spotify recall: the speaker refused the key (1036) and took no audio after every retry; counting it toward the restart hint", "slot", slot)
	h.noteSpeakerRefusal(webui.RefusalKindSpotifyRecall)
}

// spotifyRecallRefusedBySpeaker decides whether an exhausted Spotify recall the
// box fetched nothing for was the SPEAKER refusing it: the box rejected the
// press (1036) and neither Spotify nor a group refused it on the engine side.
// Without a 1036 the cause is unknown, and telling someone to restart a speaker
// that did nothing wrong is the worse mistake.
func spotifyRecallRefusedBySpeaker(boxRejected, engineRefused bool) bool {
	return boxRejected && !engineRefused
}

// nowPlayingSummary is the seam-aware wrapper over boxNowPlayingSummary.
func (h *presetWsHandler) nowPlayingSummary() (string, string, string) {
	if h.boxSummaryFn != nil {
		return h.boxSummaryFn()
	}
	return boxNowPlayingSummary(h.boxHost)
}

// inertAckNudge is the second sys-power-nudge trigger (#419 Finding 2): the
// box reports source=UPNP and ACKs every SetURI+Play, yet has not fetched a
// single byte of THIS recall's proxied stream by the third attempt - the
// "ACKs everything, fetches nothing" freeze the INVALID_SOURCE-only condition
// missed (on-site ST30 capture 2026-07-25: five honest attempts, source=UPNP
// throughout, zero fetches, nudge never ran; the same box's field bundle shows
// the ONLY successful source activation of the day followed a real sys-power
// toggle). Tightly scoped so it can never interrupt real audio: proxied
// streams only (open proxy fetch = physical precondition for audio, so zero
// fetch evidence at attempt 3 proves silence), and any other source string
// (AUX, BLUETOOTH, a user-started session) never nudges.
func (h *presetWsHandler) inertAckNudge(source string, slot int, url string, pressAt time.Time) bool {
	return source == "UPNP" && streamPath(url) != "" &&
		!h.slotPulledSince(slot, pressAt) && !h.slotFetchLiveNow(slot)
}

// isNativeRadioLocation reports whether a box ContentItem location points at
// the agent's own BMX radio adapter (see internal/webui/lir.go). Such a preset
// is activated and fetched by the BOX; STR must not push a competing UPnP
// recall on top of it.
func isNativeRadioLocation(loc string) bool {
	return strings.HasPrefix(loc, "/station?data=") ||
		strings.Contains(loc, "/svc-bmx-adapter-orion/prod/orion/station")
}
