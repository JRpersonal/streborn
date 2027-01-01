package webui

// tvwake.go: a soundbar the TV wakes goes back to the radio by itself (#3004).
//
// A SoundTouch 300 played radio, was switched off, and the television woke it
// within seconds. The bus showed STANDBY -> PRODUCT, and 2.3 to 2.5 s later
// PRODUCT -> LOCAL_INTERNET_RADIO with the station from before: the firmware
// seems to finish its own resume of the last source on top of the TV input.
// Three field bundles held 24 such wakes. Nine, 3.9 to 13.8 s after the
// power-off, went back to the radio; fifteen, 3.7 to 30.4 s after it, stayed on
// the TV. STR had sent nothing and no key was logged at any of them.
//
// STR only WATCHES this and selects nothing. Selecting the TV input again looks
// like the obvious repair, but the same owner did it by hand after such a
// switch, on STR's page and with the Bose remote: the soundbar showed TV, and
// the television lost its picture and reported no signal on the HDMI port the
// soundbar hangs on. Selecting TV while the radio had been playing all along
// kept the picture. STR's page sends the very /select STR would send by itself,
// so doing it unasked can take away a picture that is there. Why the television
// follows is not in the speaker's log (HDMI-CEC is the likely way); whether it
// also does a second after the switch is not measured.
//
// So each such switch gets one INFO line: whether it fits the speaker's own
// resume, with the input it left, or what speaks against that. The checks are
// the ones a repair would need: the gaps (tvWake.source), the same station, no
// key, no play or command of STR's, no group (tvReturnDoubt).
//
// The key trace alone does not prove that nobody pressed: in the same bundles a
// preset key pressed on the TV input left no key line. The bus did send a
// userActivityUpdate for it, 0.1 s after the switch. Every wake by the TV sent
// one too, 56 to 269 ms after the source change, so that one is granted to the
// wake and any other frame counts as a person. Whether the speaker's own switch
// to the radio sends one is NOT known: the log drops a second frame within 3 s.
// The line here tells, by naming the frame or by finding none.

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/boxwrites"
)

const (
	// tvWakeOffMax is how long after the power-off the TV's wake still counts.
	// Measured: 3.9 to 13.8 s.
	tvWakeOffMax = 15 * time.Second
	// tvWakeBackMin and tvWakeBackMax bound the time from the wake to the
	// speaker's own switch to the radio. Measured: 2.3 to 2.5 s.
	tvWakeBackMin = 1500 * time.Millisecond
	tvWakeBackMax = 3500 * time.Millisecond
	// tvWakeLogMax is how long after the wake a switch to the radio is worth a
	// line. Later ones are somebody choosing a station.
	tvWakeLogMax = 10 * time.Second
	// tvRadioStopLag is how long before the standby the radio may have
	// reported its stop and still count as playing at the power-off.
	tvRadioStopLag = 2 * time.Second
	// tvKeyLag is how late the key trace may report a press: about 0.7 s after
	// the source change was measured. It is the wait before deciding, and what
	// is granted to the key that switched the speaker off.
	tvKeyLag = time.Second
	// tvWakeFrameBefore and tvWakeFrameAfter bound the activity frame the wake
	// itself sends. Measured: 56 to 269 ms after the source change; on a source
	// change with the speaker on, about 20 ms before it.
	tvWakeFrameBefore = 100 * time.Millisecond
	tvWakeFrameAfter  = 500 * time.Millisecond
	// tvReturnMax is the latest moment after the switch to judge it. What a
	// speaker that answers slower than that plays says nothing about it.
	tvReturnMax = 5 * time.Second
)

// tvWake follows the sources of one speaker. Zero value ready.
type tvWake struct {
	mu sync.Mutex
	// station is the location of the last radio document, playing whether it
	// said so, and stoppedAt when it stopped saying so.
	station   string
	playing   bool
	stoppedAt time.Time
	// off is the last power-off; its station is empty when no radio played.
	off tvPowerOff
	// wokeAt is when the TV woke the speaker, zero once the input was left:
	// one wake gets one decision. woke is the power-off before it.
	wokeAt time.Time
	woke   tvPowerOff
	// changes counts the source changes, so a decision that is being made
	// notices a newer one.
	changes uint64
}

type tvPowerOff struct {
	at      time.Time
	station string
}

// tvReturn is a speaker that left the TV for the radio by itself, as far as the
// source changes tell.
type tvReturn struct {
	account                 string // the PRODUCT socket it left
	station                 string
	offAt, wokeAt, backAt   time.Time
	changes                 uint64
	offToWake, wakeToSwitch time.Duration
	// keepFromStop: Stop must not hand the TV input back after this switch,
	// because it came when the speaker's own resume does.
	keepFromStop bool
}

// nowPlaying keeps the station from a <nowPlaying> document of the bus.
func (w *tvWake) nowPlaying(raw []byte, now time.Time) {
	if !bytes.Contains(raw, []byte("LOCAL_INTERNET_RADIO")) {
		return
	}
	np := boxapi.ParseNowPlaying(raw)
	if np == nil || np.Source != "LOCAL_INTERNET_RADIO" || np.ContentItem.Location == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if np.ContentItem.Location != w.station {
		w.station, w.playing, w.stoppedAt = np.ContentItem.Location, false, time.Time{}
	}
	switch np.PlayStatus {
	case "PLAY_STATE", "BUFFERING_STATE":
		w.playing = true
	case "STOP_STATE", "PAUSE_STATE":
		if w.playing {
			w.playing, w.stoppedAt = false, now
		}
	}
}

// source follows a source change. ok reports a switch from the TV to the radio
// soon after a wake; why then says what does not fit, empty when it all does.
func (w *tvWake) source(from, account, to string, now time.Time) (b tvReturn, why string, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changes++
	off, woke, wokeAt := w.off, w.woke, w.wokeAt
	w.off, w.woke, w.wokeAt = tvPowerOff{}, tvPowerOff{}, time.Time{}
	switch {
	case to == "STANDBY":
		w.off.at = now
		if from == "LOCAL_INTERNET_RADIO" &&
			(w.playing || (!w.stoppedAt.IsZero() && now.Sub(w.stoppedAt) <= tvRadioStopLag)) {
			w.off.station = w.station
		}
		w.playing, w.stoppedAt = false, time.Time{}
		return b, "", false
	case from == "STANDBY" && to == "PRODUCT":
		w.woke, w.wokeAt = off, now
		return b, "", false
	case from != "PRODUCT" || to != "LOCAL_INTERNET_RADIO" || wokeAt.IsZero() || now.Sub(wokeAt) > tvWakeLogMax:
		return b, "", false
	}
	b = tvReturn{account: account, station: woke.station, offAt: woke.at, wokeAt: wokeAt, backAt: now,
		changes: w.changes, wakeToSwitch: now.Sub(wokeAt)}
	inGap := b.wakeToSwitch >= tvWakeBackMin && b.wakeToSwitch <= tvWakeBackMax
	// A power-off too long ago or not seen (the agent restarted) leaves open
	// whose switch it was, and the doubt goes against selecting the TV. Without
	// a radio before the power-off there is nothing the speaker could resume.
	b.keepFromStop = inGap && (woke.at.IsZero() || woke.station != "")
	if woke.at.IsZero() {
		return b, "STR did not see the speaker being switched off", true
	}
	b.offToWake = wokeAt.Sub(woke.at)
	switch {
	case woke.station == "":
		why = "no radio station played when it was switched off"
	case b.offToWake > tvWakeOffMax:
		why = "it was off for longer than before any measured switch of the speaker's own"
	case !inGap:
		why = "the switch did not come when the speaker's own resume does"
	}
	return b, why, true
}

func (w *tvWake) changedSince(n uint64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.changes != n
}

// SetKeySinceFn wires the key trace (boxlog.Reader.KeySince): the newest key it
// reported at or after since, "" for none, and whether it can tell at all.
func (s *Server) SetKeySinceFn(fn func(since time.Time) (key string, known bool)) { s.keySinceFn = fn }

// SetActivitySinceFn wires the bus's userActivityUpdate frames
// (boxws.Client.UserActivitySince).
func (s *Server) SetActivitySinceFn(fn func(since time.Time) []time.Time) { s.activitySinceFn = fn }

// noteTVWakeSource is the source edge of NoteBoxSourceLeft. Runs on the bus
// read loop: the decision gets its own goroutine.
func (s *Server) noteTVWakeSource(from, account, to string) {
	b, why, ok := s.tvWake.source(from, account, to, time.Now())
	if !ok {
		return
	}
	if b.keepFromStop {
		// STR did not take the speaker off the TV, so Stop has no input to hand
		// back: that would be the same selection, with nobody asking for the TV.
		// Done here, so a Stop before the judgement finds it gone too. A station
		// a person starts within that gap loses the hand-back as well: nothing
		// at this moment tells the two apart, and a Stop that only stops is the
		// smaller harm.
		s.consoleIn.forgetLeft()
	}
	if why != "" {
		s.logTVLeftAlone(b, why)
		return
	}
	go s.judgeTVReturn(b)
}

func (b tvReturn) logArgs(more ...any) []any {
	return append([]any{"offToWakeMs", b.offToWake.Milliseconds(), "wakeToRadioMs", b.wakeToSwitch.Milliseconds()}, more...)
}

func (s *Server) logTVLeftAlone(b tvReturn, why string) {
	s.logger.Info("tv wake: the speaker went from the TV to the radio, leaving it there", b.logArgs("reason", why)...)
}

// judgeTVReturn says in one line whether b fits the speaker's own resume, once a
// late key report had its chance. It only reads: see the file comment for why
// the TV input is not selected.
func (s *Server) judgeTVReturn(b tvReturn) {
	time.Sleep(tvKeyLag)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	why := s.tvReturnDoubt(ctx, b)
	if why == "" {
		// The reads took a moment in which somebody may have acted.
		why = s.tvReturnBusy(b)
	}
	if why != "" {
		s.logTVLeftAlone(b, why)
		return
	}
	s.logger.Info("tv wake: the speaker went from the TV back to the radio by itself, leaving it there because selecting the TV input can take the TV's picture away",
		b.logArgs("account", b.account, "afterSwitchMs", time.Since(b.backAt).Milliseconds())...)
}

// tvReturnDoubt says what speaks against the speaker's own resume, "" for
// nothing. The checks without a request to the speaker come first.
func (s *Server) tvReturnDoubt(ctx context.Context, b tvReturn) string {
	if why := s.tvReturnBusy(b); why != "" {
		return why
	}
	if s.zones != nil {
		if _, grouped := s.zones.Get(); grouped {
			return "the speaker belongs to a group"
		}
	}
	if changed, _ := s.zoneJustChanged(); changed {
		return "its group changed a moment ago"
	}
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	z, err := s.fetchZone(rctx, s.boxHost)
	if err != nil {
		return "whether it is in a group cannot be read"
	}
	if z.Master != "" || len(z.Members) > 0 {
		return "the speaker is in a group"
	}
	np, err := s.readBoxNow(rctx)
	if err != nil || np == nil {
		return "what it plays cannot be read"
	}
	if np.Source != "LOCAL_INTERNET_RADIO" {
		return "it is not on the radio any more"
	}
	if np.ContentItem.Location != b.station {
		return "it is not the station that played before"
	}
	return ""
}

// tvReturnBusy says which person or which part of STR may be behind the switch,
// "" for none. Asks nothing of the speaker.
func (s *Server) tvReturnBusy(b tvReturn) string {
	// From here on a key or a command is no longer part of the power-off.
	since := b.offAt.Add(tvKeyLag)
	if since.After(b.wokeAt) {
		since = b.offAt
	}
	if s.tvWake.changedSince(b.changes) {
		return "the source changed again"
	}
	if time.Since(b.backAt) > tvReturnMax {
		return "the decision took too long"
	}
	if s.keySinceFn == nil {
		return "the speaker's keys cannot be read"
	}
	key, known := s.keySinceFn(since)
	switch {
	case key != "":
		return "a key was reported: " + key
	case !known:
		return "the speaker's keys cannot be read"
	}
	if why := s.tvReturnActivity(b, since); why != "" {
		return why
	}
	switch {
	case s.requestedPlaySince(b.offAt), s.SlotPressSince(b.offAt), s.play.userPlayedSince(since):
		return "a play was asked for"
	case s.explicitStopAfter(since):
		return "a stop or pause was asked for"
	case s.newPlayLevel.held(), s.groupWake.episodeActive():
		return "STR is waking the speaker"
	case s.queue != nil && s.queue.isActive():
		return "a folder plays"
	case s.ownTransportCmdFn != nil && s.ownTransportCmdFn().After(since):
		return "STR sent the speaker a playback command"
	}
	if s.ownWriteFn != nil {
		return s.ownWriteFn(b.offAt, since)
	}
	return ownBoxWriteSince(b.offAt, since)
}

// tvReturnActivity looks for a userActivityUpdate since since that is not the
// one the wake itself sends, "" for none. The reason gives its distance to the
// switch, so a bundle shows whether the speaker's own switch sends it.
func (s *Server) tvReturnActivity(b tvReturn, since time.Time) string {
	if s.activitySinceFn == nil {
		return "the speaker's activity frames cannot be read"
	}
	ofWake := false
	for _, at := range s.activitySinceFn(since) {
		if d := at.Sub(b.wokeAt); !ofWake && d >= -tvWakeFrameBefore && d <= tvWakeFrameAfter {
			ofWake = true
			continue
		}
		return fmt.Sprintf("an activity frame that the wake does not explain, %d ms after the wake and %d ms after the switch to the radio",
			at.Sub(b.wokeAt).Milliseconds(), at.Sub(b.backAt).Milliseconds())
	}
	return ""
}

// ownBoxWriteSince names what STR itself did to the speaker: a wake since the
// power-off, a selection, a preset key or a preset write since since. Any of
// them can switch the source.
func ownBoxWriteSince(offAt, since time.Time) string {
	d := time.Since(since)
	if boxcli.LastWakeToggle().After(offAt) {
		return "STR woke the speaker"
	}
	for slot := 1; slot <= 6; slot++ {
		if boxwrites.OwnSelectionWithin(slot, d) {
			return "STR selected something on the speaker"
		}
	}
	if boxwrites.PresetWrittenWithin(d) {
		return "STR wrote a preset key"
	}
	return ""
}
