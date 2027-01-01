// Standby handling and resume-after-power-on / reconnect logic.

package webui

import (
	"context"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/boxwrites"
	"github.com/JRpersonal/streborn/internal/zones"
)

// resumeTiming is the resume clock: every sleep and window the power-on resume,
// the spontaneous-off recovery and the resume watcher wait on. The tests install
// a faster copy on the Server instead of mutating package state, so they can run
// in parallel.
type resumeTiming struct {
	// wakeSettle is the settle sleep inside ResumeLastPlay's goroutine, the
	// 2 s the standbyBounceWakeWindow is sized against.
	wakeSettle time.Duration
	// spontaneousOffSettle is how long the spontaneous-off recovery lets the
	// flip settle before it decides.
	spontaneousOffSettle time.Duration
	// settleWindow and settleStep are how long the speaker gets to come back
	// after a resume before STR puts the content back itself, and how often
	// watchResume looks. Long enough to cover a slow re-attach and the lag in
	// now_playing (it trails the real state by a second or so), short enough
	// that a listener who pressed play is not left in silence wondering.
	settleWindow time.Duration
	settleStep   time.Duration
	// handoverGrace is how much longer watchResume waits when its last read
	// caught the speaker between two items (a source, no play state), before
	// it judges the resume (#2253).
	handoverGrace time.Duration
	// netWaitCap and netWaitStep are how long the power-on resume and the
	// reconnect recovery wait at most for the network after a cold start
	// (resumenet.go), and how often they look again meanwhile. A speaker
	// back from a power cut has its Wi-Fi and DHCP lease within about a
	// minute.
	netWaitCap  time.Duration
	netWaitStep time.Duration
	// netStableGap and netLinkQuiet are what the drop repairs take for a
	// network that holds (queuemiddrop.go): two answers of the media server
	// netStableGap apart, and no carrier change of the speaker's Wi-Fi in
	// the last netLinkQuiet.
	netStableGap time.Duration
	netLinkQuiet time.Duration
}

// productionResumeTiming holds the real values; the tests shrink copies of it.
var productionResumeTiming = resumeTiming{
	wakeSettle:           2 * time.Second,
	spontaneousOffSettle: 3 * time.Second,
	settleWindow:         6 * time.Second,
	settleStep:           750 * time.Millisecond,
	handoverGrace:        4500 * time.Millisecond,
	netWaitCap:           90 * time.Second,
	netWaitStep:          2 * time.Second,
	netStableGap:         3 * time.Second,
	netLinkQuiet:         5 * time.Second,
}

// resumeTimes is the resume clock: the production values unless a test
// installed a faster one.
func (s *Server) resumeTimes() *resumeTiming {
	if s.resumeTiming != nil {
		return s.resumeTiming
	}
	return &productionResumeTiming
}

// ResumeLastPlay re-pushes the last stream STR played: the power-on resume. On
// the SoundTouch firmware a power press emits NO powerStateUpdated frame; the box
// only reports a source change out of STANDBY and, because it can no longer play
// its UPNP selection itself, restores it as INVALID_SOURCE + DO_NOT_RESUME. boxws
// surfaces that as OnPowerWake (verified live on a Portable/taigan 2026-06-13:
// powerStateUpdated never appears, a real power press = STANDBY -> INVALID_SOURCE
// + DO_NOT_RESUME). Power-on is an explicit "play it again", so this overrides
// the user-stop the power-off STOP_STATE set and clears the failed/attempt state
// so even a previously dead stream gets one fresh try.
//
// The same DO_NOT_RESUME wake is also what a SELF-wake produces (a box pulled out
// of standby by its stereo pair / zone, which made Klaus' box start playing on
// its own, 2026-06-12). The two are indistinguishable on the wire, so the guard
// is zone membership: a standalone box can only leave standby by a user press, so
// it resumes; a box that is part of a zone does NOT (see boxInZone). Plus the
// per-box opt-out below.
func (s *Server) ResumeLastPlay() {
	if s.renderer == nil {
		return
	}
	// Per-box opt-out (default on). The few users who want silence on power-on
	// turn this off; everyone else gets the last station back, like Bose did.
	if !s.resumeOnPowerOnEnabled() {
		s.logger.Info("wake resume: power-on resume disabled for this box, not resuming")
		return
	}
	// The last station would start after the clip, on a speaker that is back in
	// standby by then.
	if s.wokenForClip() {
		s.logger.Info("wake resume: STR woke this speaker for an announcement or the game, not resuming")
		return
	}
	// Crash-loop guard (#381): when the last attempts all ended in a reboot
	// before playback stabilised, the persisted stream itself is the prime
	// suspect for crashing the box. Stand down BEFORE the wake call below so a
	// guarded box is not even woken. A manual play re-arms via setLastPlay.
	if s.autoResumeBlocked() {
		s.logger.Warn("wake resume: standing down, the last automatic resumes each ended in a reboot before playback stabilised (crash-loop guard, #381); press a preset key or start playback from the app to re-enable")
		return
	}
	if s.resumeSuppressedPostOTA() {
		s.logger.Info("wake resume: box was just rebooted for an agent update, not resuming (post-OTA suppression)")
		return
	}
	// Split the two no-resume reasons so a diagnostic shows which one hit, and
	// allow a much longer age than the old 12h: a power press after an overnight
	// (or weekend) standby still expects the last station back, like Bose did
	// (#119 Klaus). The persisted lastPlay (NAND) survives the agent restart that
	// a long standby often triggers, so this age is what actually gates now.
	lp, tooOld, ok := s.play.rearmForResume(resumeMaxAge)
	if !ok {
		if tooOld {
			age := time.Since(lp.ts)
			s.logger.Info("wake resume: last station too old to resume", "ageHours", int(age.Hours()), "maxHours", int(resumeMaxAge.Hours()))
			return
		}
		s.logger.Info("wake resume: no last station remembered (no resume target on NAND yet)")
		return
	}
	boxURL, title, art, mime, capturedTS := lp.boxURL, lp.title, lp.art, lp.mime, lp.ts

	go func() {
		// What the box reports at the MOMENT of the wake, before the settle
		// sleep below can let it be replaced. A source teardown (the shape this
		// resume cannot tell from a wake) is over in a second or two, so this is
		// the only reading that can still catch a foreign stream in progress.
		// See foreignContentStandDown.
		//
		// Taken CONCURRENTLY with the settle below, never in front of it: the
		// read can block for its full 4 s timeout on a slow box, and the
		// standby-bounce guard right after the settle measures its 6 s window
		// from the power-off. Spending the read serially pushed that budget to
		// 6.2 s and let the guard miss, which is the #197 regression this
		// resume must not reintroduce. What does not arrive within the settle
		// is simply not used.
		priorCh := make(chan boxReading, 1)
		go func() { priorCh <- s.readBox() }()
		// Let the power transition settle so the box's reported state is
		// unambiguous before we decide. The DO_NOT_RESUME wake that triggers this
		// fires on a power-on, but the box can also reach standby again right
		// after, so settle then read the real state.
		time.Sleep(s.resumeTimes().wakeSettle)
		var priorRead boxReading
		select {
		case priorRead = <-priorCh:
		default:
		}

		// scm power-off bounce guard (#197). Some ST20 (scm) firmware oscillates
		// UPNP->STANDBY->UPNP on a power-off, and the STANDBY->UPNP restore arrives
		// as the SAME DO_NOT_RESUME frame a genuine power-ON does, so this
		// OnPowerWake can fire from a power-OFF. If HandleEnterStandby just cleared
		// the transport for this box (a UPNP->STANDBY we saw moments ago), this
		// "wake" is that bounce, not a user switching the box on: stand down and,
		// crucially, leave the user-stop HandleEnterStandby set intact (do NOT fall
		// through to the clear below) so neither this resume nor the parallel auto
		// re-push pulls the box back up. Without this, a power-off taken while the
		// stream was still buffering left the box briefly reporting BUFFERING/PLAY
		// at this settle point, so the standby && !busy guard below missed and STR
		// woke the box back on (deqw, ST20 #197: "turns back on and continues
		// playing music").
		if s.standbyStoppedRecently() {
			s.logger.Info("wake resume: standby bounce detected (box just powered off STR's source), not resuming (#197)")
			return
		}

		// Foreign-content guard: the wake frame is also what a UPnP source
		// teardown looks like, and a teardown happens while somebody else is
		// streaming to this speaker (a failed remote skip on a Music Assistant
		// stream, discussion #827). A speaker that is PLAYING content STR does
		// not serve belongs to whoever put it there, and that outranks anything
		// the frame claimed. A merely restored foreign selection does not: see
		// foreignContentStandDown.
		if s.foreignContentStandDown(priorRead, boxURL) {
			return
		}

		// Klaus guard: a box pulled out of standby by its stereo pair / zone emits
		// the SAME DO_NOT_RESUME wake as a user power press, so the frame cannot
		// tell them apart. But a STANDALONE box can only leave standby by a user
		// pressing power, so it is safe to resume; a box that is part of a zone is
		// not (the pair may have woken it), so stand down. This is what lets the
		// resume default to ON without bringing back Klaus' spontaneous playback.
		// Checked live (authoritative) rather than from cached zone events.
		if s.boxInZone() {
			s.logger.Info("wake resume: box is in a zone / stereo pair, not auto-resuming (self-wake guard)")
			return
		}
		// The same self-wake guard, one step earlier in time: STR wakes a
		// standby master to form a group, and at that moment there is no zone
		// yet for boxInZone to find (#900). A quiet wake is STR's own doing by
		// definition, so a power-on frame arriving inside its window is not a
		// user pressing power.
		if s.wokenForGroup() {
			s.logger.Info("wake resume: STR woke this speaker for a group operation, not auto-resuming (self-wake guard)")
			return
		}

		// Power-off bounce guard for boxes where the UPnP-source standby did not
		// arm standbyStoppedRecently above. A rhino ST10 reports a power-off as a
		// gabbo STOP_STATE (-> NoteUserStop) rather than the UPNP->STANDBY that
		// HandleEnterStandby keys on, so the #197 guard missed it and this wake
		// resumed a box the user had just switched off (Svagerka, ST10: "off does
		// not stick, playback resumes within seconds"). Discriminator: a power-OFF
		// is preceded by a deliberate stop within the last few seconds (the box was
		// playing when off was pressed), whereas a genuine power-ON follows a box
		// that was already stopped/off, so no fresh stop precedes it. If a user stop
		// landed within userStopWindow, treat this wake as the power-off bounce and
		// stand down, keeping the user-stop intact so the parallel auto re-push does
		// not pull the box back up either. A real power-on hours later has no recent
		// stop, so it still resumes.
		if s.userStoppedRecently() {
			s.logger.Info("wake resume: a deliberate stop immediately preceded this wake (power-off bounce), not resuming")
			return
		}

		// Discriminate a power-OFF from a power-ON wake (#105): after the user
		// presses power OFF the box settles in standby; after a wake it has
		// already left standby (the DO_NOT_RESUME we are reacting to is the box
		// restoring its selection while awake). Never wake a box the user just
		// turned off, and leave the user-stop suppression intact so the parallel
		// auto-re-push does not pull it back up either.
		if standby, busy := s.boxPlayState(); standby && !busy {
			s.logger.Info("wake resume: box is in standby (deliberate power-off), not resuming")
			return
		}

		// After a power cut the wake comes seconds after boot, before the
		// Wi-Fi and DNS are up, and a push then only earns a decoder error
		// (resumenet.go). Wait for the network first; a wait long enough to
		// let the listener act re-asks the guards that could have changed.
		if waited, _ := s.waitResumeNetwork("wake resume", boxURL); waited > 0 {
			if s.resumeOvertakenWhileWaiting("wake resume", time.Now().Add(-waited)) {
				return
			}
		}

		// Genuine power-on: an explicit "play it again", so drop the recent
		// user-stop (the power-off emitted STOP_STATE) that would otherwise
		// suppress this resume and the auto-re-push.
		s.lastUserStopMu.Lock()
		s.lastUserStop = time.Time{}
		s.lastUserStopMu.Unlock()

		if s.boxHost != "" {
			wctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			_ = boxcli.WakeAndWait(wctx, s.boxHost, 6*time.Second, s.logger)
			cancel()
		}
		// Box already playing? Then this DO_NOT_RESUME came from STR waking the
		// box for a preset press (not a bare power-on), and that press already
		// started playback. Skip so we do not re-push the same stream and cause a
		// double-start hiccup.
		if _, busy := s.boxPlayState(); busy {
			s.logger.Info("wake resume: box already playing, no resume needed")
			return
		}
		s.boxCmdMu.Lock()
		defer s.boxCmdMu.Unlock()
		// A play/recall that raced this resume may have been holding boxCmdMu
		// while the checks above ran: it is the very request whose ensureBoxReady
		// wake fired this DO_NOT_RESUME, and its stream had not started when the
		// busy check above looked (so the check missed it). By the time we get
		// the lock that recall has updated lastPlay, and pushing the target we
		// captured at entry would replace the user's NEW station with the
		// PREVIOUS one (#252: recall slot 5 right after a wake ended up back on
		// slot 4). Re-read lastPlay under the lock and stand down when it moved.
		cur := s.play.current()
		if resumeIsStale(boxURL, capturedTS, cur) {
			s.logger.Info("wake resume: a newer play started while this resume waited, standing down",
				"captured", boxURL, "current", lastPlayURL(cur))
			return
		}
		// Count the attempt and persist BEFORE the push: if this stream crashes
		// the box, the incremented count is what the next boot loads (#381).
		s.noteAutoResumeAttempt()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// A folder the power-off ended plays on from its track (#1765).
		folder, err := s.resumePushLocked(ctx, "wake resume", true, boxURL, title, art, mime, capturedTS)
		if err != nil {
			s.logger.Warn("wake resume: play failed", "err", err, "url", boxURL)
			return
		}
		if folder {
			s.logger.Info("wake resume: continued the folder after power-on", "url", boxURL, "title", title)
		} else {
			s.logger.Info("wake resume: resumed last stream after power-on", "url", boxURL, "title", title)
		}
		// The per-box start level, when the owner set one. Only here, on the
		// automatic resume: a level the user chose while the music plays is
		// theirs and is never overwritten.
		s.applyStartVolume("wake resume")
	}()
}

// resumeIsStale reports whether a resume target captured at the START of a
// wake-resume / reconnect-recovery has been overtaken by a newer play by the
// time the box command lock was finally acquired. Those paths capture lastPlay,
// then wait (settle sleep, state probes, boxCmdMu); a user play/recall that
// held the lock meanwhile has called setLastPlay, so the capture is the
// PREVIOUS station and pushing it would clobber the one the user just started
// (#252). A same-URL entry with a newer timestamp is stale too: the newer play
// already (re)started that stream, and a second push only causes a
// double-start hiccup.
func resumeIsStale(capturedURL string, capturedTS time.Time, current *lastPlayInfo) bool {
	if current == nil {
		return true // nothing to resume anymore
	}
	return current.boxURL != capturedURL || !current.ts.Equal(capturedTS)
}

// lastPlayURL is a nil-safe accessor for the stand-down log line.
func lastPlayURL(lp *lastPlayInfo) string {
	if lp == nil {
		return ""
	}
	return lp.boxURL
}

// RecoverAfterReconnect re-pushes the last stream when the gabbo WebSocket
// reconnects and finds the box awake but stuck on an STR selection it is not
// playing. This recovers the lost first press after a deep/overnight standby
// (#183): the box wakes and emits the preset/now-selection frame before STR has
// reconnected (the reconnect backoff had grown while the box was unreachable),
// so OnPresetSelected never runs and the display shows "service unavailable"
// until a second press.
//
// It reuses the power-on resume's safeguards so it can only ever resume, never
// surprise: it honours the per-box opt-out, stands down inside a zone (a
// stereo-pair self-wake looks identical on the wire), suppresses a deliberate
// user stop, and acts only when the box is awake-and-idle on an STR source
// (boxSelectionStuck). A routine idle reconnect (box in standby), a box already
// playing, or a box on a native source (AUX/Bluetooth) is a no-op. Unlike
// ResumeLastPlay it does NOT clear the user-stop: a reconnect is not the explicit
// "play it again" a real power press is.
func (s *Server) RecoverAfterReconnect() {
	// A speaker that was playing when an agent update restarted it carries
	// on, whatever the power-on setting says (resume_update.go). That resume
	// owns this reconnect.
	if s.ResumeAfterUpdate() {
		return
	}
	if s.renderer == nil || s.wokenForClip() {
		return
	}
	if !s.resumeOnPowerOnEnabled() {
		return
	}
	// Crash-loop guard (#381). This path is the one a crash-caused REBOOT
	// takes: the agent starts, the gabbo WS connects, the box sits awake with
	// the stuck STR selection the crash left behind, and without this guard
	// the recovery re-pushes the very stream that crashed the box - forever.
	if s.autoResumeBlocked() {
		s.logger.Warn("reconnect recovery: standing down, the last automatic resumes each ended in a reboot before playback stabilised (crash-loop guard, #381); press a preset key or start playback from the app to re-enable")
		return
	}
	if s.resumeSuppressedPostOTA() {
		s.logger.Info("reconnect recovery: box was just rebooted for an agent update, not resuming (post-OTA suppression)")
		return
	}
	// A deliberate user stop must survive a WS reconnect: without this guard a
	// reconnect resumed the last stream the user had stopped.
	if s.userStoppedRecently() {
		s.logger.Info("reconnect recovery: user stopped recently, not resuming")
		return
	}
	// A gabbo reconnect can land mid power-off bounce (a flapping scm box keeps
	// reconnecting). If STR saw this box drop UPNP->STANDBY moments ago, stand down
	// so the reconnect recovery does not re-push a URI the firmware bounces on (#197).
	if s.standbyStoppedRecently() {
		s.logger.Info("reconnect recovery: box just dropped to standby, not resuming (#197)")
		return
	}
	// The strict age gate depends on WHAT the box is stuck on and is applied
	// below once the selection is known (reconnectResumeWindow); here only the
	// generous outer bound shared with the power-on resume applies.
	lp, ok := s.play.snapshot()
	if !ok || time.Since(lp.ts) >= resumeMaxAge {
		return
	}
	boxURL, title, art, mime, capturedTS := lp.boxURL, lp.title, lp.art, lp.mime, lp.ts

	go func() {
		// Let the wake settle so the box's reported state is unambiguous before
		// we decide (the box can flip through transient states right after a
		// reconnect/wake).
		time.Sleep(2 * time.Second)
		// The reconnect after a power cut lands before the network is up
		// (resumenet.go); a push then fails with a decoder error. Wait for it,
		// then let the guards below look at the speaker as it is now.
		if waited, _ := s.waitResumeNetwork("reconnect recovery", boxURL); waited > 0 {
			if s.resumeOvertakenWhileWaiting("reconnect recovery", time.Now().Add(-waited)) {
				return
			}
		}
		if s.boxInZone() {
			s.logger.Info("reconnect recovery: box in a zone / stereo pair, standing down (self-wake guard)")
			return
		}
		if s.wokenForGroup() {
			s.logger.Info("reconnect recovery: STR woke this speaker for a group operation, standing down (self-wake guard)")
			return
		}
		stuck, selLoc := s.boxStuckSelection()
		if !stuck {
			return // asleep, already playing, or on a native source: nothing to recover
		}
		// Only resume when the box is stuck on OUR last stream. A non-empty
		// selection location that does NOT reference lastPlay means the box
		// moved on (e.g. a failed Spotify preset recall left it on a different
		// selection); resurrecting the old stream then surprised the user by
		// starting an unrelated preset (#ST30 preset 1 self-started, 2026-07-10).
		// An empty INVALID_SOURCE (the box restored STR's UPNP source but could
		// not self-activate it, #183) carries no location and is the genuine
		// recovery target, gated by the freshness + user-stop guards above.
		if selLoc != "" && !sameStream(selLoc, boxURL) {
			s.logger.Info("reconnect recovery: box is stuck on a different selection than our last stream, not resuming",
				"selection", selLoc, "lastPlay", boxURL)
			return
		}
		if age := time.Since(capturedTS); age >= reconnectResumeWindow(selLoc) {
			s.logger.Info("reconnect recovery: last stream too old for this recovery, not resuming",
				"age", age, "window", reconnectResumeWindow(selLoc))
			return
		}
		s.boxCmdMu.Lock()
		defer s.boxCmdMu.Unlock()
		// Same anti-clobber guard as the power-on resume (#252): a play/recall
		// that held boxCmdMu while this recovery waited has updated lastPlay, and
		// pushing the entry capture now would replace the user's new stream.
		cur := s.play.current()
		if resumeIsStale(boxURL, capturedTS, cur) {
			s.logger.Info("reconnect recovery: a newer play started while this recovery waited, standing down",
				"captured", boxURL, "current", lastPlayURL(cur))
			return
		}
		// Count the attempt and persist BEFORE the push: if this stream crashes
		// the box, the incremented count is what the next boot loads (#381).
		s.noteAutoResumeAttempt()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := s.resumePushLocked(ctx, "reconnect recovery", true, boxURL, title, art, mime, capturedTS)
		if err != nil {
			s.logger.Warn("reconnect recovery: play failed", "err", err, "url", boxURL)
			return
		}
		s.logger.Info("reconnect recovery: resumed last stream after WS reconnect", "url", boxURL, "title", title)
	}()
}

// boxSelectionStuck reports whether the box is awake with an STR selection it is
// not playing: the state a lost preset-press / power-on wake leaves behind (the
// box restored STR's UPNP source as INVALID_SOURCE and shows "service
// unavailable"). It is the trigger for RecoverAfterReconnect (#183) and is
// deliberately narrow: a box in standby, a box already playing/paused, or a box
// on a native source (AUX, Bluetooth) all return false so the recovery never
// fights them.
func (s *Server) boxSelectionStuck() bool {
	stuck, _ := s.boxStuckSelection()
	return stuck
}

// nowPlayingLocationRe pulls the ContentItem location out of a now_playing body
// (the status proxy and the playing-key header scan the raw body).
var nowPlayingLocationRe = regexp.MustCompile(`location="([^"]*)"`)

// boxStuckSelection reports whether the box is awake with a stuck STR selection
// (see boxSelectionStuck's contract) AND the location of that selection, so the
// caller can tell whether the box is stuck on OUR last stream (resume it) or on
// something else (leave it). An empty location means the box carries no
// ContentItem (a bare INVALID_SOURCE), the #183 recovery target. An unreadable
// box is not stuck: the recovery never acts on a guess.
func (s *Server) boxStuckSelection() (stuck bool, location string) {
	np, err := s.readBoxNowWithin(5 * time.Second)
	if err != nil {
		return false, ""
	}
	if np.IsStandby() {
		return false, "" // box asleep: a routine idle reconnect, nothing to recover
	}
	if np.IsBusy() {
		return false, "" // already playing/paused
	}
	// Only recover an STR-owned selection (UPNP) or the box's failed
	// self-activation of it (INVALID_SOURCE). A native source the user picked
	// (AUX, BLUETOOTH, ...) is left alone. The ContentItem's own source counts
	// too: a torn-down STR stream keeps source="UPNP" on the item.
	if np.Source != "UPNP" && np.ContentItem.Source != "UPNP" && !np.SourceTornDown() {
		return false, ""
	}
	return true, np.Location()
}

// sameStream reports whether two box-facing stream URLs point at the same STR
// stream, comparing by path (the host differs between the master's own loopback
// form http://127.0.0.1:8888/stream/2 and the box-visible :17008 form). Used to
// tell whether the box's stuck selection is our last stream.
func sameStream(a, b string) bool {
	pa, pb := streamPath(a), streamPath(b)
	return pa != "" && pa == pb
}

func streamPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Path
}

// reconnectResumeMaxAge bounds how old the last stream may be when the box is
// stuck on OUR OWN stream location after a WS blip: that shape means the box
// dropped the stream mid-playback, so it only counts as "just playing" for a
// few minutes. Deliberately short - resurrecting an hours-old stopped stream
// surprised users (#ST30 self-start, 2026-07-10).
const reconnectResumeMaxAge = 10 * time.Minute

// reconnectResumeWindow returns how old the last stream may be for the
// reconnect recovery to resume it, depending on the box's stuck selection. A
// bare INVALID_SOURCE with no location is the wake signature (#183): after a
// deep standby the box often reboots, the wake frame beats the rebooted
// agent's first gabbo connect, and this recovery is then the ONLY path that
// brings the last station back - so it keeps the power-on resume's generous
// window ("abends aus, morgens an", #119). A selection stuck on our own stream
// location is a mid-playback drop and only resumes when it happened minutes
// ago (see reconnectResumeMaxAge).
func reconnectResumeWindow(stuckSelectionLocation string) time.Duration {
	if stuckSelectionLocation == "" {
		return resumeMaxAge
	}
	return reconnectResumeMaxAge
}

// defaultResumeOnPowerOnPath is the NAND flag file for the per-box power-on
// resume opt-out. Absent or "1" means on (the default), "0" means off.
const defaultResumeOnPowerOnPath = "/mnt/nv/streborn/resume-on-power-on"

// otaRebootMarkerPath is written by the agent-update handler right before it
// reboots the box for an update, and consumed once at the next agent start. Its
// presence means the reboot that just happened was OUR maintenance OTA, not a
// genuine power outage, so the automatic power-on resume stands down briefly:
// blasting the room right after the user pressed Update is surprising. A power
// outage cannot write the marker, so the legitimate post-outage resume is
// untouched. var (not const) so a test can point it at a temp path.
var otaRebootMarkerPath = "/mnt/nv/streborn/ota-reboot"

// postOTAResumeSuppressWindow is how long after an OTA reboot the automatic
// resume stays down. It only has to outlast the post-boot RecoverAfterReconnect
// (which fires within seconds of the gabbo WS connecting); a real user power
// press later still resumes.
const postOTAResumeSuppressWindow = 5 * time.Minute

// consumeOTARebootMarker runs once at agent start. If the last reboot was our
// OTA it arms a short suppression window and DELETES the marker, so it only ever
// affects the boot right after the update. The window is measured from now
// (agent start), never the marker's stored wall-clock time: these boxes have no
// battery RTC and boot in 2015 until NTP corrects them.
func (s *Server) consumeOTARebootMarker() {
	if _, err := os.Stat(otaRebootMarkerPath); err != nil {
		return
	}
	_ = os.Remove(otaRebootMarkerPath)
	s.postOTAResumeSuppressUntil = time.Now().Add(postOTAResumeSuppressWindow)
	s.logger.Info("power-on resume: last reboot was a maintenance OTA, standing down the automatic resume briefly",
		"forSec", int(postOTAResumeSuppressWindow.Seconds()))
}

// OTARebootPending reports whether the last reboot was an agent update, for
// callers that run before New() consumes the marker (the OLED splash).
func OTARebootPending() bool {
	_, err := os.Stat(otaRebootMarkerPath)
	return err == nil
}

// resumeSuppressedPostOTA reports whether we are still inside the post-OTA
// suppression window. Read-only after New(), so no lock is needed.
func (s *Server) resumeSuppressedPostOTA() bool {
	return !s.postOTAResumeSuppressUntil.IsZero() && time.Now().Before(s.postOTAResumeSuppressUntil)
}

// defaultDisplayTrackPath is the NAND flag file for the per-box "show the live
// radio track on the speaker display" setting. "1" means on, "0" off. Absent
// means the default: on where STR draws on the speaker's panel itself (no
// re-buffering, so nothing to lose), off everywhere else, where each new title
// costs a short audio gap.
const defaultDisplayTrackPath = "/mnt/nv/streborn/display-track-on-box"

// minDisplayPushInterval is the shortest gap between two ICY display pushes. Each
// push re-buffers the box (a brief audio gap), and some stations flip the
// StreamTitle between the song and promo/talk lines every few seconds, so the
// push is rate-limited to keep those gaps occasional rather than constant.
const minDisplayPushInterval = 12 * time.Second

// displayTrackEnabled reports whether "show the live radio track on the speaker
// display" is enabled for this box. Default OFF: the flag file is absent on a
// fresh install and only an explicit "1"/"true"/"on"/"yes" turns it on. The env
// override STR_ICY_DISPLAY=1 still forces it on for dev/testing.
func (s *Server) displayTrackEnabled() bool {
	if icyDisplayPushEnabled() {
		return true
	}
	path := s.displayTrackPath
	if path == "" {
		path = defaultDisplayTrackPath
	}
	// Jens, 2026-11-02: the panel screen (song, station or playlist, clock)
	// is the default wherever STR draws it. A speaker never set keeps no file,
	// and switching off writes "0", so a user's "off" stays off.
	return readBoolFlag(path, s.trackOnPanel())
}

// defaultDisplayTrackModePath is the NAND file for WHAT the display push shows:
// "both" (Artist - Title, the default), "title", or "artist".
const defaultDisplayTrackModePath = "/mnt/nv/streborn/display-track-mode"

// displayTrackMode returns the configured display content: "both" | "title" |
// "artist". Default "both" (absent/unrecognized file).
func (s *Server) displayTrackMode() string {
	path := s.displayTrackPath
	if path == "" {
		path = defaultDisplayTrackPath
	}
	b, err := os.ReadFile(modePathFor(path))
	if err != nil {
		return "both"
	}
	switch m := strings.ToLower(strings.TrimSpace(string(b))); m {
	case "title", "artist", "both":
		return m
	default:
		return "both"
	}
}

// modePathFor derives the mode file path next to the enabled-flag file, so a test
// override of displayTrackPath keeps both files together.
func modePathFor(enabledPath string) string {
	if enabledPath == "" || enabledPath == defaultDisplayTrackPath {
		return defaultDisplayTrackModePath
	}
	return enabledPath + ".mode"
}

// splitStreamTitle splits an ICY StreamTitle into (artist, title). The separator
// is the de-facto tell across stations, matching the app's Recently-played view:
// " - " is "Artist - Title", " / " is "Title / Artist" (flipped, SWR3). A dash
// wins over a slash: a slash is also part of artist names ("AC/DC", "Axwell /
// Ingrosso", stylised "Axwell /\ Ingrosso"), and cutting there turned "Axwell
// / Ingrosso - More Than You Know" into artist "Ingrosso - More Than You Know",
// title "Axwell". So " / " only splits a title that has no dash at all. The
// earliest dash splits, so "Artist - Title - Remix" keeps the remix in the
// title. No separator: the whole string is the title, artist empty.
func splitStreamTitle(s string) (artist, title string) {
	s = strings.TrimSpace(s)
	if left, right, ok := cutFirstSep(s, " - ", " – ", " — "); ok {
		return left, right // "Artist - Title"
	}
	if left, right, ok := cutFirstSep(s, " / "); ok {
		return right, left // "Title / Artist"
	}
	return "", s
}

// cutFirstSep cuts s at the earliest occurrence of any of seps. ok is false
// when no separator is found or one side of the cut is empty.
func cutFirstSep(s string, seps ...string) (left, right string, ok bool) {
	best, bestLen := -1, 0
	for _, sep := range seps {
		if i := strings.Index(s, sep); i > 0 && (best < 0 || i < best) {
			best, bestLen = i, len(sep)
		}
	}
	if best < 0 {
		return "", "", false
	}
	left, right = strings.TrimSpace(s[:best]), strings.TrimSpace(s[best+bestLen:])
	if left == "" || right == "" {
		return "", "", false
	}
	return left, right, true
}

// placeholderStreamTitles are ICY StreamTitles that say nothing about the
// song: defaults that stream broadcast software sends until a station fills in
// real metadata (#1305). Compared lower-case after trimming.
var placeholderStreamTitles = map[string]bool{
	"now playing info goes here":     true,
	"unknown":                        true,
	"unknown - unknown":              true,
	"unknown artist":                 true,
	"unknown title":                  true,
	"unknown artist - unknown title": true,
	"n/a":                            true,
	"none":                           true,
	"null":                           true,
	"undefined":                      true,
	"no title":                       true,
	"no name":                        true,
	"untitled":                       true,
	"artist - title":                 true,
}

// isPlaceholderStreamTitle reports whether an ICY StreamTitle carries no song
// and must not be shown as one: empty after trimming, nothing but punctuation
// (a lone "-"), a known broadcast-software placeholder, or just the station's
// own name. Callers treat it as "no title", so the station name shows instead.
func isPlaceholderStreamTitle(title, station string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return true
	}
	if strings.IndexFunc(t, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
		return true
	}
	if placeholderStreamTitles[strings.ToLower(t)] {
		return true
	}
	st := strings.TrimSpace(station)
	return st != "" && strings.EqualFold(t, st)
}

// displayTrackText applies the configured display mode to a raw ICY StreamTitle,
// returning what should appear on the speaker display. "both" keeps the full
// string; "title"/"artist" use the split, falling back to the full string when
// the split has no artist (no separator), so the display is never blank.
func (s *Server) displayTrackText(streamTitle string) string {
	switch s.displayTrackMode() {
	case "title":
		if _, title := splitStreamTitle(streamTitle); title != "" {
			return title
		}
	case "artist":
		if artist, _ := splitStreamTitle(streamTitle); artist != "" {
			return artist
		}
	}
	return strings.TrimSpace(streamTitle)
}

// zoneRoleFromMaster decides this speaker's role in a zone by comparing the
// zone's master against the speaker's own id.
//
// The deviceIDs are compared rather than the firmware's own senderIsMaster
// attribute, and that is deliberate. On the Lifestyle/ST20 pair in the field
// report the attribute reads the opposite way round to its name: the speaker
// that FORMED the zone and leads it logs senderIsMaster=false, and the
// follower logs true. Whatever the firmware means by "sender" there, the
// master's deviceID is unambiguous and every chassis agrees on it.
//
// known is false when the answer cannot be trusted: no zone, or either id
// missing. Callers must decide their own safe direction rather than reading
// an unknown as "standalone".
func zoneRoleFromMaster(masterID, selfID string) (follower, known bool) {
	masterID = strings.TrimSpace(masterID)
	selfID = strings.TrimSpace(selfID)
	if masterID == "" {
		return false, false // not in a zone at all
	}
	if selfID == "" {
		return false, false // in a zone, but we cannot tell which end
	}
	return !strings.EqualFold(masterID, selfID), true
}

// zonePushWouldFightGroup reports whether pushing this speaker a stream of its
// own would fight a group, and why. The policy lives here rather than at the
// call site, because the two failure directions are not symmetrical and the
// choice between them is the whole point.
//
// The distinction boxInZone cannot make: a MASTER that loses its stream still
// has to recover it, and the whole group is listening to that one, so it must
// keep its watchdog. A FOLLOWER must never be handed a stream of its own,
// because the firmware is already playing what the master sends.
//
// Where the answer is uncertain the direction depends on what is uncertain:
//
//   - The zone cannot be read at all: treat as standalone and allow the push.
//     Most speakers are standalone, and a momentary /getZone failure must not
//     quietly disable stream recovery for them. Same reasoning as boxInZone.
//   - The speaker IS in a zone but its own id cannot be established: stand
//     down. Being in a group is already the risky state, and here the choice
//     is only between a station the user restarts and a push that fights a
//     group that is currently playing.
//
// zoneSettleWindow is how long after a zone membership change the re-push
// watchdog holds off. It has to outlast the whole form handshake: in the #900
// bundle the quiet wake's STOP lands 2.7 s before "zone: formed", and the
// firmware's zoneUpdated can trail the drive by a second more. Fifteen seconds
// covers that with room, and the cost of being wrong in this direction is a
// station the user starts again, while the cost the other way is music in a
// room nobody asked.
const zoneSettleWindow = 15 * time.Second

// noteZoneChanged stamps a zone membership change.
func (s *Server) noteZoneChanged() {
	s.groupWake.noteZoneChanged()
}

// zoneJustChanged reports whether the speaker joined, led or left a zone within
// zoneSettleWindow, and how long ago.
func (s *Server) zoneJustChanged() (bool, time.Duration) {
	at := s.groupWake.lastZoneChange()
	if at.IsZero() {
		return false, 0
	}
	age := time.Since(at)
	return age < zoneSettleWindow, age
}

// GroupFollower exposes the zone half of zonePushWouldFightGroup to the
// preset reconcile (cmd/agent): true when the speaker's own zone says it
// follows a group, or is in one and cannot tell which role it has. An
// unreadable zone answers false, so the standalone majority keeps writing.
func (s *Server) GroupFollower() (bool, string) {
	return s.zonePushWouldFightGroup()
}

func (s *Server) zonePushWouldFightGroup() (standDown bool, reason string) {
	if s.boxHost == "" {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	c := boxapi.New(s.boxHost)
	z, err := c.GetZone(ctx)
	if err != nil {
		return false, "" // unreadable: the standalone majority keeps recovery
	}
	follower, known := zoneRoleFromMaster(z.Master, s.localDeviceID(ctx, c, ""))
	switch {
	case !known && strings.TrimSpace(z.Master) != "":
		return true, "in a group but cannot tell whether this speaker leads or follows"
	case follower:
		return true, "this speaker is a group follower, its audio comes from the master"
	default:
		return false, ""
	}
}

// boxInZone reports whether the speaker is currently part of a multiroom zone or
// stereo pair. It is the power-on resume's self-wake guard: a standalone box can
// only leave standby by a user power press (safe to resume), but a zone member
// may have been woken by its pair (Klaus' spontaneous playback), so it must not
// auto-resume.
//
// Both sources are consulted, because neither alone is right. STR's persisted
// document is the only record a mirror group or a stereo pair has, and it also
// covers a native zone that is still forming (a live /getZone legitimately reads
// empty mid-handshake). The speaker's own firmware, on the other hand, is the
// only thing that knows when a native zone went away without STR writing the
// file. On a read error with no document it still treats the box as standalone:
// a missing zone read must not silently disable the feature for the standalone
// majority, and the per-box opt-out is the backstop for the rare paired box that
// also fails the read.
func (s *Server) boxInZone() bool {
	if s.boxHost == "" {
		return false
	}
	var (
		doc    zones.Zone
		hasDoc bool
	)
	if s.zones != nil {
		doc, hasDoc = s.zones.Get()
	}
	// A stereo pair and a mirror group stay persisted-first, unconditionally.
	// Neither of them is a firmware ZONE: a pair lives in /getGroup (a healthy
	// L/R pair answers <zone /> on every chassis, which is why groupView
	// short-circuits on Stereo too), and a mirror group is STR's own construct
	// that the firmware never hears about at all. An empty /getZone is therefore
	// no evidence against either, and judging them by it would delete the only
	// record those groups have.
	if hasDoc && (doc.Stereo || doc.Mirror()) {
		return true
	}
	// A PERMANENT group is a firmware zone, unlike the two above, but the user
	// opted it in to outlive the standby/reboot that dissolves that zone, so it can
	// re-form on the master's next play (#70). An empty /getZone is therefore the
	// EXPECTED resting state of a permanent group, not evidence to forget it by.
	// Dropping the document here would delete the only thing the play-reform
	// (kickMirrorAfterPlay -> formDefaultGroupOnPlay) has to rebuild from, so the
	// group would never come back. Live: Portable master, standby then radio,
	// played alone because the standby had already cleared the document
	// (2026-08-30). A non-permanent native group still falls through to the clear
	// below, so power-on resume for the ordinary case is unchanged.
	if hasDoc && doc.Permanent {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	z, err := s.fetchZone(ctx, s.boxHost)
	if err != nil {
		// Unreadable is not evidence the group is gone. A speaker that is asleep,
		// busy, or still refusing :8090 right after the agent started (field
		// 19:34:20, two seconds after start, /info still "connection refused")
		// must keep its document, or a temporary read error would turn into a
		// resume that fights the group master. Without a document the standalone
		// majority keeps its resume, as before.
		if hasDoc {
			return true
		}
		s.logger.Info("wake resume: zone read failed, treating box as standalone", "err", err)
		return false
	}
	if z.Master != "" || len(z.Members) > 0 {
		s.forgetZoneDocDoubt() // the speaker confirms the group; any earlier doubt is void
		return true
	}
	if !hasDoc {
		return false
	}

	// Here is the bug this whole block exists for. The speaker answered, and it
	// answered that it is in no zone, while STR still holds a native group
	// document for it. Nothing acted on that contradiction: boxInZone trusted the
	// document, so power-on resume and the reconnect recovery stood down forever,
	// invisibly. Field evidence (ST20, 2026-08-22): the firmware dropped the zone
	// by itself at 14:08 ("box ws: zoneUpdated -> zone dissolved"), the phone page
	// then logged "the stored group is not on the speaker any more" fifteen times
	// that evening, and at 20:55:26 the wake still logged "box is in a zone /
	// stereo pair, not auto-resuming" with a valid last-play waiting.
	//
	// CLEARING the document is deliberate, over an in-memory "ignore it" override.
	// An override evaporates on the next agent restart and the speaker silently
	// goes back to never resuming; it also leaves every OTHER reader of the
	// document (the sleep timer, the mirror reconcile, the phone's group card, the
	// zone volume writes) believing in a group that does not exist. Clearing fixes
	// the state itself, and the corrected state is what survives a crash or a
	// restart.
	//
	// Two observations, not one, and they must be about the SAME document (see
	// zoneDocFingerprint). One successful empty read is exactly what a zone still
	// forming produces mid-handshake, and that race is the reason this function
	// was persisted-first in the first place. So the first contradiction changes
	// nothing at all: today's fail-safe answer is returned unchanged and only a
	// mark is left behind. The mark is in-memory ON PURPOSE: losing it in a crash
	// costs one more observation, while only the clear itself, which is the
	// CORRECT state, is ever written to NAND.
	if !s.noteZoneDocDoubt() {
		s.logger.Info("wake resume: the speaker reports no zone but a group document is stored, standing down once more before dropping it",
			"master", doc.Master, "slaves", len(doc.Slaves))
		return true
	}
	if err := s.clearZoneDoc(); err != nil {
		s.logger.Warn("zone: could not drop the stored group the speaker no longer has", "err", err)
		return true // the document is still there, so keep answering as before
	}
	s.forgetZoneDocDoubt()
	s.logger.Warn("zone: the speaker confirmed twice it is not in the stored group, dropped the document so power-on resume works again",
		"master", doc.Master, "slaves", len(doc.Slaves))
	// A permanent group that was set aside for the dropped one is current again,
	// and a permanent group is answered as above.
	if back, ok := s.zones.Get(); ok && back.Permanent {
		return true
	}
	return false
}

// zoneDocFingerprint identifies the stored group document, so a doubt recorded
// about one group is never spent on a different one. Without it, a doubt armed
// against a group that was then torn down and replaced would let the FIRST empty
// read of the fresh group delete it, which is precisely the mid-handshake race
// the two-observation rule protects.
func zoneDocFingerprint(z zones.Zone) string {
	ids := make([]string, 0, len(z.Slaves))
	for _, m := range z.Slaves {
		ids = append(ids, strings.ToUpper(strings.TrimSpace(m.DeviceID)))
	}
	sort.Strings(ids) // membership, not the order it happens to be stored in
	return strings.ToUpper(strings.TrimSpace(z.Master)) + "|" + z.Mode +
		"|" + strconv.FormatBool(z.Stereo) + "|" + strings.Join(ids, ",")
}

// noteZoneDocDoubt records that something contradicted the stored group document
// and reports whether the SAME document had already been contradicted before,
// i.e. whether this is the second observation and the document may be dropped.
//
// Stereo and mirror documents are never doubted here: nothing that reads
// /getZone can speak for them (see boxInZone).
func (s *Server) noteZoneDocDoubt() bool {
	if s.zones == nil {
		return false
	}
	z, ok := s.zones.Get()
	if !ok || z.Stereo || z.Mirror() {
		return false
	}
	fp := zoneDocFingerprint(z)
	s.zoneDocDoubtMu.Lock()
	defer s.zoneDocDoubtMu.Unlock()
	already := s.zoneDocDoubt != "" && s.zoneDocDoubt == fp
	s.zoneDocDoubt = fp
	return already
}

// forgetZoneDocDoubt drops any recorded doubt. Called when the speaker itself
// reports a zone, and whenever STR writes a group document, so a freshly formed
// group always starts from a clean slate.
func (s *Server) forgetZoneDocDoubt() {
	s.zoneDocDoubtMu.Lock()
	s.zoneDocDoubt = ""
	s.zoneDocDoubtMu.Unlock()
}

// NoteBoxZoneState records what the speaker's own firmware just announced about
// its zone (the gabbo zoneUpdated frame); master is empty when the frame says
// the zone is gone.
//
// A DISSOLVE is the firmware contradicting the stored document first hand, so it
// counts as one observation, but it never clears anything by itself: the
// document is only dropped once a live /getZone read on a resume path agrees
// with it. The frame also fires when STR dissolves the group itself, in which
// case the document is cleared by that path anyway and there is nothing left to
// doubt.
//
// A frame that NAMES a master withdraws the doubt again, and that half is not
// cosmetic. The firmware emits a dissolve on its way THROUGH a group change as
// well: /setZone tears the previous zone down before building the new one, and a
// freshly formed zone self-dissolves ~300 ms after reporting ok when the master
// wakes into a stale UPnP item (#70, observed live). Both of those frames arrive
// AFTER handleZoneForm has already persisted the new document (it persists
// first, on purpose), so the doubt would be left armed against a group that then
// formed perfectly well, and the next empty /getZone anywhere would delete a
// live group's document on a single observation. That is exactly the
// mid-handshake race the two-observation rule exists to survive.
func (s *Server) NoteBoxZoneState(master string) {
	// Stamp every membership change, joining and leaving alike. The re-push
	// watchdog reads it to tell a dropped stream from one that ended because the
	// group changed (#900). Free: this hook already fires on exactly these
	// events, so it costs no timer, no poll and no write to the speaker.
	s.noteZoneChanged()
	s.noteStationVolumeZone(master)
	// The group-audio fault counts slave failures only while this speaker
	// follows, and ends with the zone or the role (groupaudiofault.go).
	s.noteGroupAudioZone(master)
	if strings.TrimSpace(master) != "" {
		// Joined a zone: a level muted for a quiet group wake comes back now.
		s.restoreQuietWakeVolume(zoneJoined)
		// A member switches to the master's item about two seconds from now;
		// when the master reports that item as a woken stop, the member's
		// mark follows it there (#1629). On the master the item does not
		// change and the window simply runs out.
		s.noteWokenStopJoin()
	}
	if s.zones == nil {
		return
	}
	if strings.TrimSpace(master) != "" {
		s.forgetZoneDocDoubt()
		return
	}
	z, ok := s.zones.Get()
	if !ok || z.Stereo || z.Mirror() {
		return
	}
	s.noteZoneDissolved()
	s.noteZoneDocDoubt()
	s.logger.Info("zone: the speaker reported its zone dissolved while a group document is still stored",
		"master", z.Master, "slaves", len(z.Slaves))
	s.scheduleStragglerSweepAfterFirmwareDissolve(z)
}

// resumeOnPowerOnEnabled reports whether "resume the last station on power-on"
// is enabled for this box. Default ON: the flag file is absent on a fresh
// install, and only an explicit opt-out ("0" / "false" / "off" / "no") disables
// it. An unreadable file also defaults to on (fallback-first).
func (s *Server) resumeOnPowerOnEnabled() bool {
	path := s.resumeOnPowerOnPath
	if path == "" {
		path = defaultResumeOnPowerOnPath
	}
	return readBoolFlag(path, true)
}

// userStopWindow is how long after a deliberate user stop the auto-re-push
// stays suppressed. A stop causes a proxy disconnect, and maybeRePush waits 2s
// before deciding; this window comfortably covers that gap plus the lag of a
// gabbo STOP_STATE frame, while being short enough that a genuine box-side drop
// later in the session is still resumed.
const userStopWindow = 6 * time.Second

// NoteUserStop records that the user deliberately stopped (or paused) playback.
// The auto-re-push checks this so a wanted stop is not immediately undone.
// Called from the STR Stop/Pause endpoints and from the gabbo STOP_STATE hook.
func (s *Server) NoteUserStop() {
	s.lastUserStopMu.Lock()
	s.lastUserStop = time.Now()
	s.lastUserStopMu.Unlock()
	// The next station starts from the listener's level, without the
	// stopped station's share (stationvolume.go).
	s.noteStationVolumeStopped()
}

// NoteExplicitStop records a stop or pause that arrived as a REQUEST. Callers
// that infer a stop from the box's own state must not call it; see the
// lastExplicitStop field for why the distinction exists.
func (s *Server) NoteExplicitStop() {
	s.lastExplicitStopMu.Lock()
	s.lastExplicitStop = time.Now()
	s.lastExplicitStopMu.Unlock()
	s.noteStationVolumeStopped()
	// Stopped in the minute before a memory restart reaches the speaker:
	// the speaker stays silent after it (resume_restart.go).
	s.CancelRestartResume("playback was stopped or paused before the restart")
	// A stop or pause asked for in the app or on the phone ends a ringing
	// alarm and cancels its pending snooze (alarmsnooze.go).
	s.endRing(0, "playback was stopped or paused in the app or on the phone")
}

// explicitStopAfter reports whether the user asked for a pause or a stop after
// t. Absolute rather than a rolling window, so a caller that waits does not see
// its own answer expire.
func (s *Server) explicitStopAfter(t time.Time) bool {
	s.lastExplicitStopMu.Lock()
	defer s.lastExplicitStopMu.Unlock()
	return !s.lastExplicitStop.IsZero() && s.lastExplicitStop.After(t)
}

// AppStoppedSince is explicitStopAfter for the hardware recall's checks: the
// speaker reports such a stop as STR's own command, so they cannot see it.
func (s *Server) AppStoppedSince(t time.Time) bool { return s.explicitStopAfter(t) }

// ClearUserStop cancels a recorded user-stop so a manual resume re-enables the
// guarded auto-re-push immediately instead of staying suppressed for the
// userStopWindow.
func (s *Server) ClearUserStop() {
	s.lastUserStopMu.Lock()
	s.lastUserStop = time.Time{}
	s.lastUserStopMu.Unlock()
}

// userStoppedRecently reports whether a deliberate stop happened within
// userStopWindow.
func (s *Server) userStoppedRecently() bool {
	s.lastUserStopMu.Lock()
	defer s.lastUserStopMu.Unlock()
	return !s.lastUserStop.IsZero() && time.Since(s.lastUserStop) < userStopWindow
}

// userStoppedAfter reports whether a deliberate stop happened strictly after t
// (absolute, so a long wait cannot expire it out of the rolling window).
func (s *Server) userStoppedAfter(t time.Time) bool {
	s.lastUserStopMu.Lock()
	defer s.lastUserStopMu.Unlock()
	return !s.lastUserStop.IsZero() && s.lastUserStop.After(t)
}

// standbyBounceWakeWindow is how long after HandleEnterStandby cleared the
// transport (a power-off STR saw as UPNP->STANDBY) a following DO_NOT_RESUME
// "wake" is treated as the scm power-off BOUNCE rather than a genuine power-on.
// On the ST20 (scm) the STANDBY->UPNP restore arrives within ~200 ms of the
// power-off and ResumeLastPlay then settles for 2 s before it decides, so the
// window must comfortably exceed that settle. See standbyStoppedRecently.
const standbyBounceWakeWindow = 6 * time.Second

// standbyStoppedRecently reports whether STR saw this box's UPnP source drop to
// STANDBY (a power-off) within standbyBounceWakeWindow. ResumeLastPlay, maybeRePush
// and RecoverAfterReconnect use it to stand down on the scm power-off bounce (a
// DO_NOT_RESUME / reconnect / stream-drop that follows a power-OFF) instead of
// re-waking a box the user just switched off.
func (s *Server) standbyStoppedRecently() bool {
	return s.standbyStop.stoppedWithin(standbyBounceWakeWindow)
}

// RecentlyPoweredOff reports whether STR saw this box's UPnP source drop to
// STANDBY within the bounce window. Exported for the agent's hardware-preset
// recall verify (cmd/agent), which must abort its re-push retries when the user
// powered the box off mid-recall instead of treating standby as "not playing yet"
// and re-pushing the stream (#197).
func (s *Server) RecentlyPoweredOff() bool { return s.standbyStoppedRecently() }

// noteStandbyStop arms the power-off suppression seen on a UPNP->STANDBY drop: it
// refreshes lastStandbyStop (the #197 standbyStoppedRecently window) and records a
// user-stop, independent of whether the caller then clears the transport. This
// decoupling is deliberate: the zone / disabled guards in HandleEnterStandby
// govern only the transport-clear, but the suppression must stay armed for all
// three wake paths (ResumeLastPlay, maybeRePush, RecoverAfterReconnect) regardless.
func (s *Server) noteStandbyStop() {
	s.standbyStop.noteStop()
	s.NoteUserStop()
	s.CancelRestartResume("the speaker was switched off before the restart")
	// Switched off at the speaker: an engine kept running by a recall window
	// must not decode on to nobody and bring the speaker back.
	s.tellSpotifyUserStopped("power-off")
}

// standbyStopDebounce bounds the resume-suppression burst detection for the rapid
// UPNP<->STANDBY oscillation a power-off produces on some ST20 (scm) firmware.
const standbyStopDebounce = 4 * time.Second

// standbyClearMinGap rate-limits the transport clear during a power-off bounce so
// the ~170 ms UPNP<->STANDBY oscillation re-clears the transport a few times
// (covering a clear that lost the race) without flooding the box with SOAP calls.
const standbyClearMinGap = 500 * time.Millisecond

// zoneStandbyLogGap bounds the zoned-box power-off line to one per episode.
const zoneStandbyLogGap = 30 * time.Second

// standbyBounceFixEnabled gates the #197 mitigation. Default on; set
// STR_STANDBY_STOP=0 on the box to disable it if it ever regresses, without an
// OTA (run.sh exports the agent's environment).
func standbyBounceFixEnabled() bool {
	return os.Getenv("STR_STANDBY_STOP") != "0"
}

// spontaneousResumeEnabled gates the #419 spontaneous-power-off recovery.
// Default on; set STR_SPONT_RESUME=0 on the box to disable it without an OTA.
func spontaneousResumeEnabled() bool {
	return os.Getenv("STR_SPONT_RESUME") != "0"
}

// Discriminator windows for HandleEnterStandby (#419).
const (
	// userPlayGuardWindow is how long after a user-initiated play a
	// UPNP->STANDBY flip is still considered part of that recall settling
	// (the hardware verify retries for ~30s; the box can flip mid-verify).
	userPlayGuardWindow = 35 * time.Second
	// userPlayActivityEpsilon separates the userActivityUpdate that belongs to
	// the preset press that STARTED the recall (it can trail the
	// nowSelectionUpdated by a moment) from a genuinely NEW key press during
	// the recall (e.g. the user pressing power to stop it, the original #197).
	userPlayActivityEpsilon = 2 * time.Second
	// ownPushFlipWindow: a UPNP->STANDBY flip this soon after one of STR's OWN
	// transport commands (SetURI/Play of a wake-resume or recall) is the
	// firmware answering that push, not a user power-off - provided no key
	// press arrived after the push.
	ownPushFlipWindow = 3 * time.Second
	// powerKeyAdjacencyWindow: for a key press during a recall to count as the
	// user powering the box off, the UPNP->STANDBY flip must follow the key
	// within this window (a power press flips the source near-instantly). A key
	// press that is merely SOMEWHERE in the recall window - a volume tweak, a
	// thumbs key - used to reclassify a later firmware flap as a user power-off,
	// which cleared the transport and latched every recovery off, so "press
	// preset, touch volume, box dies" (#252: the ST20 switching itself off).
	powerKeyAdjacencyWindow = 3 * time.Second
	// spontaneousOffWindow: a UPNP->STANDBY drop with no physical key press
	// this recent is the firmware powering the source off on its own (#419:
	// observed correlating with Wi-Fi instability, 40 min into stable playback).
	spontaneousOffWindow = 12 * time.Second
	// loginGiveupStandbyWindow: a UPNP->STANDBY drop this soon after the box
	// refused a source as NOT_LOGGED_IN (1036) is the box giving up on its own
	// failed self-activation (it flaps INVALID_SOURCE -> STANDBY ~4s after the
	// press), NOT a user power-off. That drop lands in a dead zone - a hardware
	// press never stamps lastUserPlayStart so recallActive is false, and 4s is
	// inside spontaneousOffWindow - so it fell through to the #197 power-off
	// clear, which stood the recall-verify down before the forced re-login could
	// land: the first hardware press after a standby-cleared login died silently
	// (field: Portable 2026-07-23). Kept tight so a real power press that happens
	// to follow a login error is still handled conservatively.
	loginGiveupStandbyWindow = 6 * time.Second
	// spontResumeMinGap single-flights the spontaneous recovery.
	spontResumeMinGap = 30 * time.Second
	// spontResumeStreamWindow: the recovery only fires when the box was
	// actively pulling a stream this recently, so STR only ever resumes music
	// the drop actually interrupted, never long-idle boxes.
	spontResumeStreamWindow = 60 * time.Second
	// clockJumpAgeFloor: an "age" beyond this cannot be a real gap between a
	// stream fetch and a source drop within one agent run; it means the wall
	// clock moved under us (no battery RTC: these boxes boot in 2015 until
	// NTP lands). Used only to log the honest reason.
	clockJumpAgeFloor = 24 * time.Hour
)

// recallOwnsRetryWindow is how long after a user-started play the recall's own
// verify owns the retry, so maybeRePush does not push on top of it. It spans
// the press, the wrong-state re-push and the first verify ticks, which is where
// the two used to collide; after it the verify's own pacing is 5 s apart, far
// from a storm.
const recallOwnsRetryWindow = 12 * time.Second

// userPlayedRecently reports whether the user started a play (hardware preset
// press or app play) within recallOwnsRetryWindow. A stream drop inside that
// window is almost always the PREVIOUS stream being torn down by the new
// selection, not a box-side dropout worth resuming.
func (s *Server) userPlayedRecently() bool {
	return s.standbyStop.userPlayedWithin(recallOwnsRetryWindow)
}

// SetUserActivityFn wires boxws.LastUserActivity so HandleEnterStandby can tell
// a physical power-off from a spontaneous firmware source power-off (#419).
func (s *Server) SetUserActivityFn(fn func() time.Time) {
	s.userActivityFn = fn
}

// SetStorm1036Fn wires boxws.Storm1036 so the version envelope can report an
// ongoing "the box refuses every recall" state to the app.
func (s *Server) SetStorm1036Fn(fn func() (bool, int, time.Time)) {
	s.storm1036Fn = fn
}

// SetHeldRefusalFn wires the marge stub's record of the last hold-to-store
// gesture STR could not keep, so the version envelope can report it.
func (s *Server) SetHeldRefusalFn(fn func() (time.Time, int, string, string, bool)) {
	s.heldRefusalFn = fn
}

// SetHeldRefusalClearFn wires the marge stub's ClearHeldRefusal, called when
// the agent stores or deletes a slot, so a refusal reported for that slot
// ends with the save that settled it.
func (s *Server) SetHeldRefusalClearFn(fn func(slot int)) {
	s.heldRefusalClearFn = fn
}

// clearHeldRefusal drops a reported hold refusal for this slot, if any.
func (s *Server) clearHeldRefusal(slot int) {
	if s.heldRefusalClearFn != nil {
		s.heldRefusalClearFn(slot)
	}
}

// SetSuppress1036Fn wires boxws.Suppress1036Until so the paths that PROVOKE a
// 1036 can say so, instead of the storm detector reading STR's own footprints
// as a box that refuses everything (see suppress1036For).
func (s *Server) SetSuppress1036Fn(fn func(time.Time)) {
	s.suppress1036Fn = fn
}

// suppress1036For stands the 1036 storm counter down for d. Call it where STR
// is about to make the box reject something: the rejection is expected, it is
// STR's own doing, and it says nothing about the box's health. Only the storm
// COUNT is affected - the per-frame WARN and the boxErrors entry a diagnostic
// bundle carries are written before the counter is consulted. nil-safe.
func (s *Server) suppress1036For(d time.Duration, why string) {
	if s.suppress1036Fn == nil {
		return
	}
	s.suppress1036Fn(time.Now().Add(d))
	s.logger.Debug("1036: storm counting stood down for a self-inflicted rejection", "why", why, "for", d.String())
}

// SetOwnTransportCmdFn wires boxws.LastOwnTransportCommand so HandleEnterStandby
// can recognise a source flip that answers STR's OWN transport push (the
// firmware rejecting a wake-resume or recall SetURI) instead of classifying it
// as a user power-off. Field signature: power-on key press, STR's resume push
// ~2s later, flip 200ms after the push - the key press satisfied the adjacency
// check and the flip latched "user stopped deliberately", so the resume the
// user asked for was suppressed.
func (s *Server) SetOwnTransportCmdFn(fn func() time.Time) {
	s.ownTransportCmdFn = fn
}

// NoteUserPlay records that the user explicitly asked for playback (hardware
// preset press or app play). It clears the deliberate-stop latches: the press
// is newer intent than any earlier stop, so a stand-down armed by a previous
// power-off must not suppress the recall the user just asked for (#419: after
// a source bounce every preset press died against the stale latch until a
// power pull). It also stamps lastUserPlayStart for HandleEnterStandby's
// mid-recall discriminator.
func (s *Server) NoteUserPlay() {
	s.standbyStop.noteUserPlay()
	s.ClearUserStop()
}

// LastUserPlayStart is when a user last explicitly asked for playback, zero
// when never. The agent's preset reconcile reads it so a forced key write does
// not land on a play that is still starting (#1322).
func (s *Server) LastUserPlayStart() time.Time {
	return s.standbyStop.userPlayStart()
}

// HandleEnterStandby reacts to the box's own UPnP source dropping to STANDBY
// (a power-off), seen over gabbo. On some ST20 (scm) firmware the box then
// oscillates STANDBY->UPNP and switches itself back on because STR's UPnP
// transport still has a URI loaded and is treated as the active source, so the
// speaker "cannot be switched off" until several presses (#197, confirmed in a
// diagnostic: UPNP->STANDBY->UPNP within ~170 ms, repeated). STR clears the
// transport so the firmware has nothing to bounce back to.
//
// Conservative by design: it only runs when STR's own source (UPNP) was active,
// never when the box is in a zone (a mirror/slave legitimately re-selects UPNP),
// and is debounced so the flip does not issue a burst of Stops. Stopping a box
// the user just powered off matches their intent, so the blast radius is small.
func (s *Server) HandleEnterStandby() {
	if !standbyBounceFixEnabled() || s.renderer == nil {
		return
	}

	// Classify the drop before treating it as a user power-off (#419). Two
	// non-user cases must NOT arm the deliberate-stop latches, which suppress
	// every recovery path (wake resume, auto-re-push, recall verify) and left
	// both of the reporter's boxes silent until a power pull:
	//
	//  1. The flip lands moments after the user explicitly asked for playback
	//     and no NEW key was pressed since: the box is settling/oscillating
	//     during STR's own recall. Latching here killed the very recall the
	//     user just requested, and clearing the transport yanked the URI out
	//     from under the in-flight verify retries (1036 wrong-state loop).
	//  2. The flip arrives with no physical key press anywhere near it: the
	//     firmware powered STR's source off on its own (observed correlating
	//     with Wi-Fi instability). That is a box-side drop, not a user stop,
	//     so STR may recover the stream instead of standing down.
	//
	// A firmware that never emits userActivityUpdate yields a zero lastKey and
	// falls through to the conservative power-off handling, so #197 behaviour
	// is unchanged wherever the discriminator has no signal.
	now := time.Now()
	playStart := s.standbyStop.userPlayStart()
	var lastKey time.Time
	if s.userActivityFn != nil {
		lastKey = s.userActivityFn()
	}
	// A deliberate stop STR itself initiated (app/phone-remote Stop, Pause or
	// Standby call NoteUserStop) produces no gabbo key frame, so the activity
	// discriminator alone would misread the resulting source drop as
	// spontaneous and wake the box right back up. A fresh user-stop always
	// means deliberate: keep the conservative handling.
	deliberateStop := s.userStoppedRecently()
	recallActive := !playStart.IsZero() && now.Sub(playStart) < userPlayGuardWindow
	// A key press only reads as "the user powered the box off mid-recall" when
	// it is BOTH newer than the press that started the recall (outside the
	// trailing-frame epsilon) AND immediately adjacent to the flip - a power
	// press flips the source within a moment. Requiring only "any key since
	// recall start" made a volume tweak seconds earlier reclassify a routine
	// firmware flap as a power-off, clearing the transport and latching every
	// recovery off mid-recall (#252).
	newKeySinceRecall := lastKey.After(playStart.Add(userPlayActivityEpsilon))
	keyAdjacentToFlip := !lastKey.IsZero() && now.Sub(lastKey) <= powerKeyAdjacencyWindow
	// A standby right after a NOT_LOGGED_IN rejection is the box giving up on its
	// own failed source self-activation, not a user power-off (see
	// loginGiveupStandbyWindow). Latching the deliberate-stop signals and clearing
	// the transport here stood the recall-verify loop down before the forced
	// re-login landed, so the first hardware press after a standby-cleared login
	// played nothing (Portable 2026-07-23). Leave the transport and latches alone
	// so the verify loop can wake the box and re-push once the re-login completes.
	// A real user power-off carries no recent 1036, so it is unaffected.
	//
	// EXCEPT when a user power press accompanies the flip (#517: quick on -> quick
	// off re-powered the box because this exemption fired before the key was
	// examined and never armed the stop latches, and the recall-retry wake then
	// turned the speaker back on). A genuine login give-up drops to STANDBY on its
	// own with no adjacent key, so gating on the same power-press signal used below
	// keeps the give-up recovery armed while letting a real power-off fall through
	// to noteStandbyStop(). On firmware that emits no key press this is vacuously
	// the old behavior (still exempt), the documented conservative fall-through.
	userPowerPress := newKeySinceRecall && keyAdjacentToFlip
	if !deliberateStop && !userPowerPress && s.loginErrorRecentWithin(loginGiveupStandbyWindow) {
		s.logger.Info("standby bounce: box dropped to standby right after a NOT_LOGGED_IN rejection, treating as a login give-up, not a user power-off (recovery stays armed)")
		return
	}
	// A flip right after STR's OWN transport push, with no key press SINCE that
	// push, is the firmware rejecting/settling OUR command - not a user
	// power-off, even when a key press sits just before the push (field case:
	// power-ON key, STR's wake-resume push 2s later, flip 200ms after the
	// push; the key satisfied the adjacency check and the flip latched "user
	// stopped deliberately", suppressing the very resume the key asked for).
	// A real power-off is unaffected: its key press comes AFTER our last push.
	//
	// The excusal requires an actual key signal (a nonzero lastKey): on
	// firmware that never emits userActivityUpdate the "push after key"
	// comparison is vacuously true for EVERY push, and STR pushes on a ~5s
	// cadence while a recall struggles - so a genuine power press within 3s of
	// any push would be excused, nothing would latch, and the verify's wake
	// would power the box back on (#197). With no key signal we keep the
	// documented conservative fall-through above; the field case that
	// motivated the excusal had a real key press and still passes.
	var lastOwnCmd time.Time
	if s.ownTransportCmdFn != nil {
		lastOwnCmd = s.ownTransportCmdFn()
	}
	ownPushAnswered := !lastOwnCmd.IsZero() && now.Sub(lastOwnCmd) <= ownPushFlipWindow &&
		!lastKey.IsZero() && lastOwnCmd.After(lastKey)
	if ownPushAnswered && !deliberateStop {
		s.logger.Info("standby bounce: source flipped right after STR's own transport push, treating as the firmware answering the push, not a user power-off")
		return
	}
	if recallActive && (!newKeySinceRecall || !keyAdjacentToFlip) && !deliberateStop {
		// Feed the refusal accounting: this drop is NOT a user power-off, so
		// an exhausted verify seeing STANDBY must not excuse itself with "the
		// user switched it off" (silent-refusal family, see wedge.go).
		s.NoteNonUserStandbyDrop()
		s.logger.Info("standby bounce: source dropped during the user's own recall with no adjacent new key press, leaving transport and latches alone (#419)")
		return
	}
	if !recallActive && !deliberateStop && !lastKey.IsZero() && now.Sub(lastKey) > spontaneousOffWindow {
		s.handleSpontaneousSourceOff(now.Sub(lastKey))
		return
	}

	// Arm the suppression signal on EVERY observed power-off, BEFORE the zone guard
	// that only governs the transport-clear. The stamp (read by ResumeLastPlay's
	// standbyStoppedRecently #197 guard) and the user-stop (read by maybeRePush /
	// RecoverAfterReconnect) must stay armed even when we go on to skip the clear
	// (a zoned box), or all three wake paths would be free to re-wake a box the
	// user just powered off. Refreshed on every flip so a rapid second press keeps
	// the window alive (the reporter's "needs multiple presses").
	s.noteStandbyStop()

	if s.boxInZone() {
		// One line per power-off episode (the flap can re-fire within a second):
		// on a zone master this is also where a firmware end-of-file standby lands
		// (#1190), so the log must show the power-off reading was taken.
		if s.standbyStop.claimZoneLog(now, zoneStandbyLogGap) {
			sinceKey := -1 // no key press seen
			if !lastKey.IsZero() {
				sinceKey = int(now.Sub(lastKey).Seconds())
			}
			s.logger.Info("standby bounce: speaker in a group or stereo pair went to standby, treated as a power-off; recovery stays off, transport left alone",
				"sinceLastKeySec", sinceKey, "deliberateStop", deliberateStop,
				"queueActive", s.queue != nil && s.queue.isActive())
		}
		return // a zone slave/master mirror re-selects UPNP on purpose; leave its transport
	}

	// Re-issue the clear on each flip of the oscillation, not just the first: a
	// single Stop loses the ~170 ms STANDBY->UPNP race and the firmware re-selects
	// STR's still-loaded URI. A short min-gap keeps a fast flap from flooding the
	// box with SOAP calls.
	if !s.standbyStop.claimClear(standbyClearMinGap) {
		return
	}

	// A power-off is a deliberate stop: drop any queue so it does not fight the
	// standby, then Stop and EMPTY the transport URI so the firmware has nothing to
	// bounce back to (Stop alone leaves the URI loaded and the box re-selects it).
	// The SOAP calls run in a goroutine: HandleEnterStandby is invoked
	// synchronously from the gabbo read loop, and up to ~5s of SOAP blocked
	// every queued frame - which is exactly what skewed the processing-time
	// stamps the teardown classification depends on (#252). The min-gap above
	// already bounds how many of these can be in flight.
	//
	// The goroutine re-checks user intent before EACH SOAP call: moving the
	// clear off the read loop also un-serialized it from the next queued frame,
	// so a preset press right after the power-off (the routine power-on-via-
	// preset flow) could have its fresh SetURI overtaken by this straggler's
	// ClearURI - a Stop can block for seconds against a box that is shutting
	// down, and the ClearURI then wiped the transport the new recall had just
	// armed. A user play newer than this clear means the clear no longer
	// represents current intent, so it stands down.
	s.stopQueueForStandby("the box was powered off")
	s.logger.Info("standby bounce: box powered off STR's UPnP source, stopping + clearing the transport URI so it stays off (#197)")
	clearArmedAt := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(s.queueCtx(), 5*time.Second)
		defer cancel()
		staleClear := func() bool {
			return s.standbyStop.userPlayedAfter(clearArmedAt)
		}
		if staleClear() {
			s.logger.Info("standby bounce: a newer user play superseded the transport clear, leaving the fresh recall alone")
			return
		}
		if err := s.renderer.Stop(ctx); err != nil {
			s.logger.Debug("standby bounce: transport stop returned (expected if already off)", "err", err)
		}
		if staleClear() {
			s.logger.Info("standby bounce: a newer user play superseded the transport clear, leaving the fresh recall alone")
			return
		}
		// Empty the transport URI so the firmware has nothing to bounce back to
		// after a deliberate power-off (#197: an ST20-scm re-selected its
		// still-loaded URI and woke itself back on). NOTE: this clear is NOT the
		// cause of the dead preset-after-standby 1036 - live-tested 2026-07-23 on
		// the Portable, leaving the URI loaded did not stop the hardware press
		// from provoking the box's own login-gated UPNP activation, which the
		// firmware still refused 1036 UpnpRcvdContentItemInWrongState. The 1036 is
		// inherent to the box's cloud-gated source activation and independent of
		// STR's transport state; the recovery band-aid (login give-up standby
		// discriminator) is what carries the press back to audio.
		if err := s.renderer.ClearURI(ctx); err != nil {
			s.logger.Debug("standby bounce: transport clear returned (expected if already off)", "err", err)
		}
	}()
}

// handleSpontaneousSourceOff handles a UPNP->STANDBY drop with no physical key
// press anywhere near it: the firmware powered STR's source off on its own
// (#419, observed on ST10+ST30 correlating with Wi-Fi/router instability, e.g.
// 40 min into stable playback). It deliberately does NOT arm the user-stop
// latches (nobody stopped anything), and when the drop interrupted an actively
// playing stream it wakes the box and re-pushes it, so the music survives the
// firmware hiccup instead of staying dead until a power pull.
func (s *Server) handleSpontaneousSourceOff(sinceKey time.Duration) {
	s.logger.Info("standby bounce: firmware powered off STR's source with no user input, not treating as a user stop (#419)",
		"lastKeyAgoS", int(sinceKey.Seconds()))
	if !spontaneousResumeEnabled() {
		s.logger.Info("spontaneous-off recovery: disabled by setting, standing down")
		return
	}
	// Only recover music the drop actually interrupted: the stream proxy must
	// have served the box this recently. A long-idle box that drifts to standby
	// on its own is left alone.
	if s.streamActivityFn == nil {
		s.logger.Info("spontaneous-off recovery: no stream-activity signal wired, standing down")
		return
	}
	fetch, _ := s.streamActivityFn()
	if age := time.Since(fetch); fetch.IsZero() || age > spontResumeStreamWindow {
		// An age far beyond any plausible uptime means the stamp was taken
		// before the box corrected its clock, not that the stream is old:
		// these speakers have no battery RTC and boot in 2015 until NTP
		// lands, which produced a "did not serve recently" stand-down with
		// lastFetchAgoS of about twenty years (field: ST10, 2026-08-02).
		// The verdict stays the same - a stand-down never wakes a box, and
		// deep standby is sacred - but the log must not blame the stream for
		// what is a clock jump, or the next bundle gets read wrong.
		if age > clockJumpAgeFloor {
			s.logger.Info("spontaneous-off recovery: stream-activity stamp predates a clock correction, standing down (not a stale stream)",
				"lastFetchAgoS", int(age.Seconds()))
			return
		}
		s.logger.Info("spontaneous-off recovery: the stream proxy did not serve this box recently, standing down",
			"lastFetchAgoS", int(age.Seconds()), "windowS", int(spontResumeStreamWindow.Seconds()))
		return
	}
	// Single-flight + crash-loop guard. The #381 attempt counter caps a
	// firmware that re-drops the source on every recovery at
	// maxAutoResumeAttempts per window instead of a wake/drop tug-of-war.
	tooSoon := s.standbyStop.claimSpontResume(spontResumeMinGap)
	if tooSoon || s.autoResumeBlocked() {
		s.logger.Info("spontaneous-off recovery: standing down",
			"reason", map[bool]string{true: "another recovery ran just now", false: "auto-resume blocked (crash-loop guard or opt-out)"}[tooSoon])
		return
	}
	var boxURL, title, art, mime string
	var capturedTS time.Time
	if lp, ok := s.play.snapshot(); ok {
		boxURL, title, art, mime, capturedTS = lp.boxURL, lp.title, lp.art, lp.mime, lp.ts
	}
	if boxURL == "" {
		s.logger.Info("spontaneous-off recovery: no last-play to restore, standing down")
		return
	}
	go func() {
		// Let the flip settle; a genuine user power-off that the activity
		// discriminator somehow missed reaches stable STANDBY here and the
		// user-stop latch check below (armed by a STOP_STATE on some models)
		// still gets a chance to hold it.
		time.Sleep(s.resumeTimes().spontaneousOffSettle)
		if s.userStoppedRecently() || s.standbyStoppedRecently() {
			s.logger.Info("spontaneous-off recovery: a deliberate stop arrived while settling, standing down")
			return
		}
		if s.boxInZone() {
			s.logger.Info("spontaneous-off recovery: box is in a zone, standing down")
			return
		}
		s.noteAutoResumeAttempt()
		// NEVER power a box on from an automatic path (#487 field capture,
		// 2026-07-27): the Wave emits no userActivityUpdate for its power key,
		// so a real user power-off is indistinguishable here from a firmware
		// drop, and the wake that used to sit at this line switched the
		// speaker back on 6 s after its owner had switched it off. A box that
		// is genuinely still in STANDBY is therefore left alone, and the
		// resume is DEFERRED: armDeferredResume hands it to the standby-exit
		// path, so the stream comes back the moment the user turns the box on
		// themselves. The #419 case this function exists for is unaffected -
		// there the firmware drops the SOURCE while the box stays awake, and
		// the re-push below still runs immediately.
		// An unknown source (probe failed) counts as "possibly off" and defers
		// too: pushing a transport into a box that is actually off can switch
		// scm firmware back on, which is the same harm by another route.
		if src := s.boxSourceNow(); src == "STANDBY" || src == "" {
			s.armDeferredResume(boxURL, title, art, mime, capturedTS)
			s.logger.Info("spontaneous-off recovery: box is in standby, NOT powering it on; resume deferred to the next user wake",
				"source", src, "url", boxURL)
			return
		}
		s.boxCmdMu.Lock()
		defer s.boxCmdMu.Unlock()
		// A newer user play may have raced this recovery; never clobber it (#252).
		cur := s.play.current()
		if resumeIsStale(boxURL, capturedTS, cur) {
			s.logger.Info("spontaneous-off recovery: a newer play started while settling, standing down")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := s.resumePushLocked(ctx, "spontaneous-off recovery", true, boxURL, title, art, mime, capturedTS)
		if err != nil {
			s.logger.Warn("spontaneous-off recovery: re-push failed", "err", err, "url", boxURL)
			return
		}
		s.logger.Info("spontaneous-off recovery: resumed the stream the firmware dropped (#419)", "url", boxURL, "title", title)
	}()
}

// recallBoxInert reports the one state a power nudge is right for: the box says
// INVALID_SOURCE, i.e. it has no source selected at all, and the stream proxy
// has served nothing since this recall began. Anything else, including a box
// that is merely slow or genuinely in STANDBY, must be left alone.
func (s *Server) recallBoxInert(started time.Time) bool {
	if s.boxSourceNow() != "INVALID_SOURCE" {
		return false
	}
	if s.streamActivityFn == nil {
		return false // no evidence available: never nudge on a guess
	}
	fetch, _ := s.streamActivityFn()
	return fetch.Before(started)
}

// nudgeDeadSource sends a single `sys power` toggle to shake a box out of the
// dead-source state. Bounded and fire-and-forget: the caller re-pushes right
// after, and a nudge that does nothing costs one CLI call.
func (s *Server) nudgeDeadSource() {
	if s.boxHost == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := boxcli.PowerOn(ctx, s.boxHost); err != nil {
		s.logger.Warn("recall verify: power nudge failed", "err", err)
	}
}

// resumeSafeSource reports whether STR may push a dropped stream back while the
// box reports this source.
//
// An ALLOWLIST, never a list of sources to avoid, for the same reason the
// preset reconcile uses one (see resyncSafeSource in cmd/agent): input sources
// are named differently per model and we do not know them all. A Wave calls its
// tuner LOCAL, a CineMate calls its TV input LOCAL too, an SA-5 answers AUX with
// three different sourceAccounts, and a Wave's CD is invisible to STR entirely.
// With an allowlist an unrecognised name counts as "the user chose this", and
// the cost is one station the user restarts himself. A denylist would silently
// override every source name we forgot.
//
// The empty string is safe on purpose: it means the probe failed, and a failed
// probe must not disable the recovery. See the call site.
func resumeSafeSource(src string) bool {
	switch src {
	case "", "UPNP", "INVALID_SOURCE", "STANDBY", "LOCAL_INTERNET_RADIO":
		return true
	default:
		return false
	}
}

// boxSourceNow reads the box's current source attribute ("" on any error).
// Used by the spontaneous-off recovery to tell "the firmware dropped the
// source while the box stayed awake" (recoverable right now) from "the box is
// off" (must never be powered on automatically, #487).
func (s *Server) boxSourceNow() string {
	np, err := s.readBoxNowWithin(4 * time.Second)
	if err != nil {
		return ""
	}
	return np.Source
}

// deferredResume is a stream the firmware dropped while the box was (or went)
// off. STR refuses to power a speaker on by itself, so the recovery waits here
// until the user switches the box on and the gabbo standby-exit arrives.
type deferredResume struct {
	boxURL, title, art, mime string
	capturedTS               time.Time
	armedAt                  time.Time
}

// deferredResumeTTL bounds how long a deferred resume stays armed. Long enough
// to cover "switched off in the evening, on again next morning" without
// resurrecting a stream from days ago.
const deferredResumeTTL = 18 * time.Hour

// armDeferredResume stores the resume for the next user wake. A newer arm
// replaces an older one: the most recent interrupted stream is what the user
// expects back.
func (s *Server) armDeferredResume(boxURL, title, art, mime string, capturedTS time.Time) {
	s.deferredMu.Lock()
	s.deferred = &deferredResume{boxURL: boxURL, title: title, art: art, mime: mime, capturedTS: capturedTS, armedAt: time.Now()}
	s.deferredMu.Unlock()
}

// RunDeferredResume replays a stream armed by armDeferredResume, if any. Wired
// to the gabbo standby-exit (the box just left STANDBY, i.e. the user turned it
// on), so the music the firmware dropped comes back on the user's own action
// instead of STR waking the speaker. All the usual guards still apply: a
// deliberate stop, a zone, a newer play, an opt-out or an expired arm cancel it.
func (s *Server) RunDeferredResume() {
	// the speaker was switched on: its start level applies once it plays,
	// also when it resumes its station by itself and nothing below runs
	s.applyStartVolumeAfterPowerOn()
	if s.wokenForClip() {
		s.logger.Debug("deferred resume: STR woke this speaker for a clip, keeping the resume for the user's own wake")
		return
	}
	s.deferredMu.Lock()
	d := s.deferred
	s.deferred = nil
	s.deferredMu.Unlock()
	if d == nil {
		return
	}
	if time.Since(d.armedAt) > deferredResumeTTL {
		s.logger.Info("deferred resume: too old, dropping", "ageMin", int(time.Since(d.armedAt).Minutes()))
		return
	}
	if !spontaneousResumeEnabled() || s.autoResumeBlocked() {
		s.logger.Info("deferred resume: auto-resume disabled or blocked, standing down")
		return
	}
	if s.resumeSuppressedPostOTA() {
		s.logger.Info("deferred resume: box was just rebooted for an agent update, not resuming (post-OTA suppression)")
		return
	}
	if s.userStoppedRecently() || s.standbyStoppedRecently() || s.boxInZone() {
		s.logger.Info("deferred resume: a deliberate stop or a zone is in play, standing down")
		return
	}
	cur := s.play.current()
	if resumeIsStale(d.boxURL, d.capturedTS, cur) {
		s.logger.Info("deferred resume: a newer play took over, standing down")
		return
	}
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Ledger: the one autonomous UPnP push the agent performs (all other
	// pushes are user actions). Source is by definition just-out-of-standby.
	boxwrites.Note("upnp-resume", "standby-exit")
	_, err := s.resumePushLocked(ctx, "deferred resume", true, d.boxURL, d.title, d.art, d.mime, d.capturedTS)
	if err != nil {
		s.logger.Warn("deferred resume: re-push failed", "err", err, "url", d.boxURL)
		return
	}
	s.logger.Info("deferred resume: restored the stream the firmware had dropped, on the user's own wake (#487)",
		"url", d.boxURL, "title", d.title)
}

// HandleStreamDisconnect is called by the stream proxy when the Bose renderer
// closes a stream. When the upstream was healthy (so the box dropped it, not
// the source) it conservatively tries to resume, which fixes the renderer
// dropping a long stream on its own (radio stops after ~11 min, no STR error).
func (s *Server) HandleStreamDisconnect(upstreamErr error) {
	if upstreamErr != nil {
		return // upstream failed; not a box-side drop, leave it alone
	}
	if s.clipHoldsSpeaker() {
		return // an announcement or the game took the speaker (cliphold.go)
	}
	// Coalesce. Skip when there is no recent stream, the stream was already
	// declared dead, or a resume is already in flight (see tryClaimRePush for
	// the v0.7.5 runaway the latch exists for).
	if !s.play.tryClaimRePush() {
		return
	}
	go s.maybeRePush()
}

// HandleSpotifyStreamDetach is the Spotify twin of HandleStreamDisconnect: the
// box let go of a Spotify stream it had been playing, and nothing was going to
// bring it back.
//
// Internet radio has had this recovery since v0.7.5; the Spotify audio path
// never did, so a two-second Wi-Fi dropout ended playback for the rest of the
// night (field report 2026-09-09: the router deregistered the speaker at
// 01:39:07 and registered it again at 01:39:09, the stream was gone at
// 01:39:08.259 after nearly two hours of playing, and the box sat silent until
// it went to standby at 01:57).
//
// It runs the SAME maybeRePush the radio path runs, on purpose: that function
// carries every guard this needs (the backoff, the deliberate-stop and
// power-off holds, the ownership window a user's own recall owns, the group
// stand-down, the attempt cap) and a parallel path would be a second watchdog
// to keep in step with the first. The Spotify-specific part is one branch
// inside it, which recalls the preset cleanly instead of re-pointing the box at
// a live Ogg. Which detaches are worth reporting is decided in the Spotify
// manager, not here.
func (s *Server) HandleSpotifyStreamDetach(attachedMs int64) {
	// Not every detach is a dropout: a power-off, a stop, a switch to AUX or
	// Bluetooth and a fresh preset press all end the stream too. maybeRePush
	// tells those apart and reports the real ones to the weak-signal check
	// (weakwifidropout.go) once its guards have passed.
	//
	// The start this drop ends is noted first, whoever recovers it: a
	// recovery restarts a key whose start the speaker never played from its
	// beginning (spotify_unheard.go, #2228).
	now := time.Now()
	s.playStatusLog.noteDetach(now.Add(-time.Duration(attachedMs)*time.Millisecond), now)
	if s.clipHoldsSpeaker() {
		s.logger.Info("spotify: an announcement or the game took the speaker off the stream, no dropout", "playedForSec", attachedMs/1000)
		return
	}
	if !s.play.tryClaimRePush() {
		return
	}
	s.logger.Info("spotify: the speaker dropped the stream, checking whether to bring it back", "playedForSec", attachedMs/1000)
	go s.maybeRePush()
}

// maybeRePush resumes the last stream, but only when it is safe: it waits a
// moment (a user power-off reaches STANDBY within ~1-2 s, so this tells "user
// turned it off" from "renderer dropped the stream while the box stays on"),
// then re-pushes only if the box is on and idle (not standby, not playing, not
// paused). A windowed counter caps retries so a genuinely failing stream is not
// looped forever.
func (s *Server) maybeRePush() {
	// Release the in-flight latch on exit so a later genuine drop can re-arm
	// (HandleStreamDisconnect refuses to spawn a second goroutine until then).
	// The latch is a Server field, so this release cannot land on the wrong
	// struct after setLastPlay swapped lastPlay mid-run.
	defer s.play.releaseRePush()
	for look := 0; s.rePushLook(look); look++ {
	}
}

// rePushLook is one look of maybeRePush: wait, run every guard, and resume the
// stream when it is really gone. again asks for another look from the start,
// because the speaker is just being brought back (spotifyComingBack).
func (s *Server) rePushLook(look int) (again bool) {
	// Exponential backoff keyed on how many attempts this stream already took:
	// 2s, 2s, 4s, 8s, 16s (capped at 30s). A dead/moved URL drops the moment it
	// is re-pushed, so without this the resume loop spun dozens of times per
	// second; the backoff spaces the (few) attempts out instead. The first wait
	// also serves the original purpose of telling a user power-off (box reaches
	// STANDBY in ~1-2s) from a renderer drop while the box stays on.
	attempt, ok := s.play.rePushAttempt()
	if !ok {
		return false
	}
	backoff := rePushSettle
	if attempt > 1 {
		backoff = time.Duration(1<<uint(attempt)) * time.Second
	}
	if backoff > 30*time.Second {
		backoff = 30 * time.Second
	}
	time.Sleep(backoff)
	if !s.waitClipHold() {
		s.logger.Info("re-push: something else has the speaker, not resuming")
		return false
	}

	// A deliberate user stop (STR Stop/Pause, or the box/remote stop button seen
	// over gabbo) must hold. Genuine box-side drops carry no such stop and resume.
	if s.userStoppedRecently() {
		s.logger.Info("re-push: user stopped deliberately, not resuming")
		return false
	}
	// A power-off STR saw as UPNP->STANDBY (HandleEnterStandby) must also hold the
	// re-push: on the scm bounce the box is flipping STANDBY<->UPNP and a re-push
	// here would hand the firmware a fresh URI to switch back on with (#197).
	if s.standbyStoppedRecently() {
		s.logger.Info("re-push: box just powered off (standby bounce), not resuming (#197)")
		return false
	}
	if s.userPlayedRecently() {
		// A recall the user just started owns its own retry: its verify
		// re-pushes every 5 s until the box really plays that stream.
		// Re-pushing here as well makes the two fight, and each push tears the
		// other's stream down, which arms yet another disconnect. A Wave
		// diagnostic caught the resulting storm: four stream starts and two
		// re-pushes inside 1.7 s, because the drop being "recovered" was just
		// the PREVIOUS preset being torn down by the new press.
		//
		// But the verify is only alive for so long. A stream drop 5-12s after
		// a user play used to be orphaned: the verify had already exited on
		// its first success, this path returned permanently, and the music
		// stayed off with a clean log (field bundle: slot-6 drop at +5.5s,
		// box off, zero recovery). Wait out the remainder of the window and
		// re-evaluate. A NEWER play started while waiting hands ownership to
		// that recall's verify; a stop or power-off that arrived while
		// waiting is compared against absolute stamps so it cannot expire out
		// of a rolling window during the wait.
		s.logger.Info("re-push: a preset/play the user just started owns the retry; re-checking once the ownership window ends")
		waitStart := time.Now()
		playStart := s.standbyStop.userPlayStart()
		if remain := recallOwnsRetryWindow - time.Since(playStart) + time.Second; remain > 0 {
			time.Sleep(remain)
		}
		if s.userPlayedRecently() {
			s.logger.Info("re-push: a newer play started while waiting, standing down")
			return false
		}
		if s.userStoppedAfter(waitStart) {
			s.logger.Info("re-push: user stopped while waiting out the ownership window, not resuming")
			return false
		}
		if s.StandbyStoppedAfter(waitStart) {
			s.logger.Info("re-push: box powered off while waiting out the ownership window, not resuming (#197)")
			return false
		}
	}
	// From here on the decision is made, on readings that take more than a
	// second on a slow speaker. What comes in meanwhile is compared with this
	// moment right before the push.
	decideAt := s.skipOriginNow()
	// This look may have been armed by an older drop, one whose ownership
	// window it waited out above. When the speaker let go again just now, that
	// is a drop of its own (a remote key tears the stream down before STR hears
	// of the key) and gets the same wait.
	if _, at := s.playStatusLog.lastDetach(); !at.IsZero() {
		if remain := rePushSettle - time.Since(at); remain > 0 && remain <= rePushSettle {
			time.Sleep(remain)
		}
	}
	standby, busy, buffering := s.boxPlayStateDetail()
	if standby {
		s.logger.Info("re-push: box went to standby, not resuming (treated as user power-off)")
		return false
	}
	if busy {
		// Playing or paused again, or the user switched: this is a recovery, so
		// the attempt counter resets and a later genuine drop starts a fresh
		// backoff window.
		//
		// BUFFERING is NOT a recovery, and counting it as one is why the hard
		// stop below never engaged. A library file the box cannot read has it
		// retrying every five seconds, each retry reads as busy, and each reset
		// put the counter back to zero: six re-pushes of the same track in two
		// minutes, every one of them logged attempt=1 max=10, so the cap was
		// decorative (#844). A box that is buffering has not recovered, it is
		// still trying.
		if !buffering {
			s.play.resetRePushes()
			return false
		}
		// A box that let go of the stream but still shows BUFFERING used to
		// end here without a word. A stereo pair whose follower could not
		// decode the first frame sat in BUFFERING (white blinking "Loading")
		// for good, with nothing in the log saying why (#1077). Say so, and
		// give a Spotify key one bounded rescue.
		s.logger.Warn("re-push: the speaker dropped the stream but is still buffering, not playing",
			"standby", standby, "busy", busy, "buffering", buffering)
		s.rescueStuckSpotifyBuffering()
		return false
	}

	// The user switching to one of the speaker's OWN sources looks exactly like
	// a dropped stream too, and busy above does not catch it: a Wave's built-in
	// tuner (source LOCAL) reports no PLAY_STATE at all, because it is not a
	// transport the firmware exposes. So the watchdog read "the stream died
	// while the box sat idle" and pushed the station back on top of the radio
	// the user had just tuned to.
	//
	// Reported as "I switch from SoundTouch to FM and it jumps straight back,
	// the second press sticks", and his diagnostic has the whole sequence
	// (Wave, 2026-08-23):
	//
	//   17:59:13.454  source changed  LOCAL_INTERNET_RADIO -> LOCAL
	//   17:59:15.539  re-push: box dropped the stream while idle, resuming
	//   17:59:15.674  source changed  LOCAL -> UPNP
	//
	// Two seconds, and he is back on the station he was leaving. Whether it
	// happened at all depended on a race: the same log shows an earlier switch
	// where the box's STOP_STATE was read as a deliberate stop and the push
	// correctly stood down. That is the "sometimes it sticks" he described.
	//
	// An unreadable source deliberately does NOT stand down. This must only
	// suppress a recovery when the box positively names a source the user
	// chose; a probe that failed says nothing, and treating silence as "leave
	// it alone" would quietly disable the recovery this whole path exists for.
	if src := s.boxSourceNow(); !resumeSafeSource(src) {
		s.logger.Info("re-push: not resuming, the speaker is on a source the user chose", "source", src)
		return false
	}

	// A speaker that has just JOINED a group looks exactly like one whose
	// stream dropped: it leaves its own source, the proxy connection ends, and
	// this watchdog arms. It is not a drop. The follower's audio now comes from
	// the master, and pushing it its own previous station fights the group. The
	// firmware says so plainly, and a field report caught it a second after the
	// group formed (Lifestyle 535 with an ST20, 2026-08-14):
	//
	//   source changed  LOCAL_INTERNET_RADIO -> UPNP
	//   re-push: box dropped the stream while idle, resuming  url=.../stream/3
	//   re-push failed: SetURI: soap SetAVTransportURI status 500
	//
	// Only the FOLLOWER stands down. A master that loses its stream still has
	// to recover it, and the whole group is listening to that one. An
	// indeterminate answer also stands down: this runs on a speaker that is
	// idle, so the cost of not pushing is a station the user restarts, while
	// the cost of pushing into a group is the fight above.
	// A zone that changed a moment ago is not a dropped stream. Forming a group
	// wakes the master, and the quiet wake's own STOP tears down whatever the
	// firmware had just restored, which arms this watchdog; 0.14 s after the
	// group formed it then pushed back a station the user had switched off two
	// minutes earlier, and the whole group played it (#900, traced on v0.9.79).
	//
	// This covers the MASTER, which the role check below deliberately does not:
	// a master that really loses its stream still has to recover it, because the
	// group is listening to that one. What separates the two cases is not the
	// role, it is whether a zone edit just happened.
	//
	// The rule is the one the form path already follows: never start audio that
	// was not playing before the user's action. A master that WAS playing keeps
	// its recovery, because zones_stereo.go carries that stream forward itself
	// rather than leaving it to this watchdog.
	if changed, age := s.zoneJustChanged(); changed {
		s.logger.Info("re-push: not resuming, the speaker's group changed a moment ago (that is not a dropped stream)",
			"ago", age.Round(time.Millisecond).String())
		return false
	}
	if standDown, why := s.zonePushWouldFightGroup(); standDown {
		s.logger.Info("re-push: not resuming, " + why)
		return false
	}

	// The readings above are old by now: a skip re-attached a Portable 20 ms
	// after the play state was read as idle, and the recall 1.2 s later took
	// the song that had just begun away again (2027-01-01, two of eight skips).
	// A key on the speaker only stamps its play at the press; the stream is on
	// record later.
	if s.playedOver(decideAt) || s.standbyStop.userPlayedAfter(decideAt.at) ||
		s.userStoppedAfter(decideAt.at) || s.StandbyStoppedAfter(decideAt.at) {
		s.logger.Info("re-push: something newer came in while checking the speaker, not resuming")
		return false
	}
	// A skip during STR's pause tears the source down, so the speaker reads as
	// idle and no longer as paused. Any start of the music ends this pause.
	if s.spotifyPauseStands != nil && s.spotifyPauseStands() && strings.Contains(s.play.currentURL(), "spotify/stream") {
		s.logger.Info("re-push: the speaker is paused on purpose, leaving it paused")
		return false
	}
	if why := s.spotifyComingBack(look); why != "" {
		s.logger.Info("re-push: not recalling now, looking again shortly", "why", why, "look", look+1)
		return true
	}

	lp, gaveUp, ok := s.play.nextRePush()
	if !ok {
		return false
	}
	// Every guard above has passed: no deliberate stop, no power-off, no fresh
	// play, the speaker is on and idle on a source STR serves, and no group
	// just changed. So the speaker really lost the stream, which is the moment
	// to look at its Wi-Fi signal (weakwifidropout.go). Doing this at the top
	// of HandleSpotifyStreamDetach instead told an owner who switched a
	// MARGINAL_SIGNAL speaker off for the night that the music had dropped out.
	//
	// Spotify only. A radio stream the renderer let go of while the station
	// was healthy is the firmware ending it, not the link; the station-side
	// breaks are reported by the stream proxy itself.
	if strings.Contains(lp.boxURL, "spotify/stream") {
		s.NotePlaybackDropout("spotify")
	}
	if gaveUp {
		// Hard stop. The stream keeps dropping (a dead/moved radio-browser URL,
		// 503, etc.). nextRePush marked it dead so no further disconnect
		// re-arms it; only a fresh play (setLastPlay) clears this. This is the
		// fix for the runaway that re-armed forever and starved the control port.
		s.logger.Warn("re-push: stream keeps dropping, giving up for good (likely a dead/moved URL); not retrying until a new play",
			"url", lp.boxURL, "attempts", maxRePushes)
		return false
	}
	boxURL, title, art, mime, n := lp.boxURL, lp.title, lp.art, lp.mime, lp.rePushes

	// The media server answered 404/410 for this very address a moment ago
	// (queuebadurl.go). Pushing it again only buys another BAD_URL: a folder
	// key whose files moved had its dead first track re-pushed 12 s after the
	// 404, in the middle of the queue's own handling (field bundle
	// 2026-10-26). Declared dead like a stream that kept dropping; a fresh
	// play clears it.
	if code, gone := s.urlRecentlyGone(boxURL); gone {
		s.play.markFailed()
		s.logger.Info("re-push: not resuming, the media server answered this address with an error a moment ago",
			"url", boxURL, "status", code)
		return false
	}

	// A Spotify preset goes back through the clean slot recall, not through the
	// bare re-point below. Re-pointing the box at a live Ogg mid-stream hands
	// it a stream with no headers where it expects a track boundary, which is
	// the wedge repairResume already documents and avoids the same way.
	//
	// BEFORE boxCmdMu, deliberately: recallSlotClean runs the playSlot service,
	// which takes that mutex itself, so calling it under the lock below would
	// deadlock the agent. repairResume orders it the same way.
	if slot := slotFromSpotifyStreamURL(boxURL); slot > 0 && strings.Contains(boxURL, "spotify/stream") {
		s.logger.Info("re-push: box dropped the Spotify stream while idle, recalling the preset cleanly", "slot", slot, "attempt", n, "max", maxRePushes)
		rctx, rcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer rcancel()
		// A start the speaker never played is begun again from its start,
		// not resumed where the engine streamed it to (#2228).
		s.recallSlotClean(s.restartIfUnheardAfterDetach(rctx, slot, "re-push"), slot)
		return false
	}
	// A Spotify stream with no preset behind it is app-driven Connect playback.
	// The Spotify app owns that session and knows where it was; STR pushing a
	// slot it does not have would be a guess.
	if strings.Contains(boxURL, "spotify/stream") {
		s.logger.Info("re-push: box dropped an app-driven Spotify session, leaving it to the Spotify app", "attempt", n)
		return false
	}

	s.logger.Info("re-push: box dropped the stream while idle, resuming", "url", boxURL, "attempt", n, "max", maxRePushes)
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	// Re-check under the command mutex, mirroring the spontaneous-off path: a
	// verify push or app play that held boxCmdMu while we waited may have
	// started the box, and re-pushing over it would re-buffer a stream that is
	// already playing.
	if _, busy := s.boxPlayState(); busy {
		s.logger.Info("re-push: box started playing while waiting for the command slot, standing down")
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var err error
	if mime != "" {
		err = s.renderer.PlayURLMime(ctx, boxURL, title, art, mime)
	} else {
		err = s.renderer.PlayURL(ctx, boxURL, title, art)
	}
	if err != nil {
		s.logger.Warn("re-push failed", "err", err, "url", boxURL)
	}
	return false
}

const (
	// rePushSettle is how long a drop is left alone before the first look.
	rePushSettle = 2 * time.Second
	// rePushAttachGrace is how long a speaker that holds the Spotify stream
	// again gets to start playing it. The engine can take several seconds to
	// fetch the song, and the speaker reads as idle until then.
	rePushAttachGrace = 10 * time.Second
	// rePushMaxLooks bounds the looks of one drop, whatever keeps coming back.
	rePushMaxLooks = 15
)

// spotifyComingBack says why a speaker that reads as idle needs no recall of
// its Spotify stream yet, or "" when nothing is bringing it back:
//
//   - a skip is under way: it re-attaches the speaker itself, and its own
//     recovery recalls the key, on the song skipped to, if that fails. A
//     recall on top of it catches the engine between two songs, falls back to a
//     full reload and made one skip take 27 s (v1.20.1 release test);
//   - the speaker holds the stream again and has not had the time to play.
//
// Both only put the recovery off: the next look finds the speaker playing, or
// brings back one that stayed silent.
func (s *Server) spotifyComingBack(look int) string {
	if look >= rePushMaxLooks || !strings.Contains(s.play.currentURL(), "spotify/stream") {
		return ""
	}
	if s.spotifySkipsOpen.Load() > 0 {
		return "a skip is under way"
	}
	if s.spotifyLastAttach != nil {
		if at, attached := s.spotifyLastAttach(); attached && time.Since(at) < rePushAttachGrace {
			return "the speaker holds the stream again"
		}
	}
	return ""
}

// icyDisplayPushEnabled is the dev/test override for the display-track
// setting: STR_ICY_DISPLAY=1 forces displayTrackEnabled() on regardless of the
// NAND flag file. It is not the gate itself; the user's choice in the app
// (/api/box/display-track, persisted as a flag file) is.
func icyDisplayPushEnabled() bool {
	return os.Getenv("STR_ICY_DISPLAY") == "1"
}

// HandleStreamTitle pushes a freshly parsed radio StreamTitle to the box so it
// appears in now-playing / on the display, by re-issuing the stream STR last
// told the box to play with the new title as DIDL metadata. The URL stays the
// stable proxy URL, only the title changes.
//
// Two paths, decided here: on a speaker whose panel STR draws on itself
// (trackOnPanel) the title goes to the panel and the stream is never re-sent.
// Elsewhere the re-send runs only when the user switched the display-track
// setting on (displayTrackEnabled, a NAND flag file set from the app; the env
// override STR_ICY_DISPLAY=1 merely forces it on for dev/testing), because a
// URI re-set costs an audio gap on some renderers. With the setting off the
// title still reaches the app (via /api/stream/title) and Recently played.
// Wired from the stream proxy.
func (s *Server) HandleStreamTitle(title string) {
	// A placeholder ("Now playing info goes here", "Unknown", the station's
	// own name) is no song: it must not reach the display, Recently played or
	// the remembered live title (#1305). It counts as "no title".
	placeholder := false
	if title != "" {
		station := ""
		if lp := s.play.current(); lp != nil {
			station = lp.title
		}
		if isPlaceholderStreamTitle(title, station) {
			s.logger.Debug("stream title dropped as placeholder", "title", title, "station", station)
			title, placeholder = "", true
		}
	}
	// Recently-played (#135): record the live radio track under the current
	// source card, regardless of whether the on-box ICY display push is enabled
	// (this callback fires on every ICY title change either way).
	s.recentNoteRadioTrack(title)
	// Remember the live title so enabling the push / changing its mode can show
	// the CURRENT track immediately (see pushDisplayNow), not only the next one.
	// A placeholder forgets the song before it: that one is no longer playing.
	if title != "" || placeholder {
		s.play.setICYTitle(title)
	}
	enabled := s.displayTrackEnabled()
	// Where STR can draw on the panel itself, the track goes there and the
	// stream is never re-sent: no re-buffering, no audio gap
	// (displaytrack_panel.go). The panel model takes every title, setting on
	// or off: the clock screen and a later switch-on need to know what plays.
	if s.trackOnPanel() {
		// A dropped placeholder clears the song before it, so the station
		// name takes the big title area again.
		if title != "" || placeholder {
			s.panelRadioTitle(title)
		}
		return
	}
	// No panel of its own to draw on, but the model still takes the song: the
	// members of a group this speaker leads draw it on theirs (#1465).
	if title != "" || placeholder {
		s.panelRadioTitle(title)
	}
	if !enabled || s.renderer == nil || title == "" {
		// Log the silent skip so a "title missing on model X" report shows which
		// leg was taken (feature off vs no renderer vs empty title) instead of
		// leaving every skip invisible in the bundle.
		s.logger.Info("display title not pushed", "enabled", enabled, "haveRenderer", s.renderer != nil, "title", title)
		return
	}
	// Rate-limit: re-buffering the box on every StreamTitle flip (song <-> promo)
	// would gap the audio constantly. Skip if we pushed within the last window.
	if s.play.displayPushThrottled(minDisplayPushInterval) {
		s.logger.Debug("display title push throttled", "title", title)
		return
	}
	// The display already shows this text for this play: a push would re-buffer
	// the box (an audible gap) and change nothing on screen.
	if shown := s.displayTrackText(title); s.displayAlreadyShows(shown) {
		s.logger.Info("display title not pushed: already shown", "shown", shown)
		return
	}
	s.pushDisplayTitle(title)
}

// setDisplayText re-issues the current stream's now-playing metadata with shown
// as the on-display title, keeping the stream URL / art / mime. It is the shared
// box write behind both the ICY title push and the revert-to-default path. This
// re-buffers the box (a brief audio gap), so callers gate it. Updates the
// debounce stamp. No-op if nothing is playing, and on a Wave, whose segment
// display never shows the title (#1305): there it would only gap the audio.
func (s *Server) setDisplayText(shown string) {
	if s.renderer == nil || shown == "" {
		return
	}
	if s.segmentDisplayOnly() {
		s.logger.Info("display title not pushed: the segment display cannot show it", "shown", shown)
		return
	}
	lp := s.play.claimDisplayPush()
	if lp == nil {
		s.logger.Info("display push skipped: no active stream", "shown", shown)
		return
	}
	boxURL, art, mime := lp.boxURL, lp.art, lp.mime
	if boxURL == "" {
		s.logger.Info("display push skipped: empty box URL", "shown", shown)
		return
	}
	// Serialise against other box commands (re-push, play) so a title update
	// cannot interleave with a stream switch mid-SOAP.
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var err error
	if mime != "" {
		err = s.renderer.SetURIMime(ctx, boxURL, shown, art, mime)
	} else {
		err = s.renderer.SetURI(ctx, boxURL, shown, art)
	}
	if err != nil {
		s.logger.Warn("display push failed", "err", err, "shown", shown)
		return
	}
	// boxURL + mime prove the exact write reached the box, so a "sent but not
	// shown" firmware case (title pushed, home-cinema display ignores dc:title)
	// is distinguishable from "never sent" in the bundle.
	s.logger.Info("display push", "shown", shown, "boxURL", boxURL, "mime", mime)
	s.noteDisplayShown(lp, shown)
}

// noteDisplayShown records that shown is on the display for play lp, so an
// identical follow-up push can be skipped (see displayAlreadyShows).
func (s *Server) noteDisplayShown(lp *lastPlayInfo, shown string) {
	s.play.noteDisplayShown(lp, shown)
}

// displayAlreadyShows reports whether the last successful display push for the
// CURRENT play put exactly shown on screen. A new play (a new lastPlay record)
// never counts as shown, so a station switch always gets its first push.
func (s *Server) displayAlreadyShows(shown string) bool {
	return s.play.displayAlreadyShows(shown)
}

// pushDisplayTitle re-issues the now-playing metadata so the configured display
// text (artist / title / both, applied to rawTitle) appears on the speaker.
// Callers gate it: HandleStreamTitle debounces, the enable / mode-change path
// pushes once immediately.
func (s *Server) pushDisplayTitle(rawTitle string) {
	shown := s.displayTrackText(rawTitle)
	// raw vs shown reveals when the artist/title/both transform emptied a title
	// the box would otherwise have shown.
	s.logger.Info("display title computed", "raw", rawTitle, "mode", s.displayTrackMode(), "shown", shown)
	if shown == "" {
		return
	}
	s.setDisplayText(shown)
}

// pushDisplayNow immediately shows the current track on the speaker display,
// bypassing the debounce. Used right after the user enables the feature or
// switches the artist/title/both mode, so the display updates at once instead of
// waiting for the next song change. No-op when disabled or nothing is playing.
func (s *Server) pushDisplayNow() {
	if !s.displayTrackEnabled() {
		return
	}
	if cur := s.play.icyTitle(); cur != "" {
		s.pushDisplayTitle(cur)
	}
}

// pushDisplayDefault reverts the speaker display to its normal text (the station
// name STR set when it started playing) right after the user turns the artist/
// title push OFF, instead of leaving the last custom text on screen until the
// next song change. Gated on the box actually playing so a SetURI never wakes an
// idle speaker; the display only carries our custom text during radio playback.
func (s *Server) pushDisplayDefault() {
	if standby, busy := s.boxPlayState(); standby || !busy {
		return
	}
	title := ""
	if lp := s.play.current(); lp != nil {
		title = lp.title
	}
	if title != "" {
		s.setDisplayText(title)
	}
}

// boxPlayState reads now_playing and reports whether the box is in standby and
// whether it is busy (playing, buffering or paused). It FAILS CLOSED: when the
// box host is unknown or the query keeps erroring it reports standby=true, so a
// caller that would otherwise wake or re-push the box stands down when it cannot
// confirm the box is awake. A SoundTouch 10 sends no power event on a standby
// press, so the only guard against STR resuming over a deliberate standby is
// this state check; a transient /now_playing error must not be read as "awake
// and idle" and trigger a resume. One quick retry first so a single hiccup does
// not abort a legitimate stream recovery (where the box really is awake+idle).
func (s *Server) boxPlayState() (standby, busy bool) {
	standby, busy, _ = s.boxPlayStateDetail()
	return standby, busy
}

// boxPlayStateDetail is boxPlayState plus whether the box is merely BUFFERING.
//
// The two are not the same question. For "may I push to this box" buffering
// counts as busy and always has. For "has this box recovered" it does not: a box
// retrying a file it cannot read buffers forever, and treating that as recovery
// is what kept the re-push hard stop from ever engaging (#844).
func (s *Server) boxPlayStateDetail() (standby, busy, buffering bool) {
	if s.playStateDetailFn != nil {
		return s.playStateDetailFn()
	}
	if s.playStateFn != nil {
		standby, busy = s.playStateFn()
		return standby, busy, false
	}
	if s.boxHost == "" {
		return true, false, false
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(400 * time.Millisecond)
		}
		np, err := s.readBoxNowWithin(5 * time.Second)
		if err != nil {
			lastErr = err
			continue
		}
		return np.IsStandby(), np.IsBusy(), np.IsBuffering()
	}
	// Could not read the box state: assume standby so we never resume/wake on an
	// uncertain state (silence beats spontaneous playback).
	s.logger.Warn("box play-state query failed, assuming standby (will not resume/re-push)", "err", lastErr)
	return true, false, false
}
