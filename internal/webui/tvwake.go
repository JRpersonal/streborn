package webui

// tvwake.go: a soundbar the TV wakes stays on the TV (#3004).
//
// A SoundTouch 300 played radio, was switched off, and the television woke it
// within seconds. The bus showed STANDBY -> PRODUCT, and 2.3 to 2.5 s later
// PRODUCT -> LOCAL_INTERNET_RADIO with the station from before: the firmware
// finishes its own resume of the last source on top of the TV input. Two field
// bundles held ten such wakes. Five, 3.9 to about 11 s after the power-off,
// went back to the radio; five others, 4.6 to 30 s after it, stayed on the TV.
// STR had sent nothing and no key was logged at any of them.
//
// So STR selects the TV input again, once per wake, and only when everything
// fits that picture: the gaps (tvWake.source), the same station, no key, no
// play or command of STR's, no group (tvReturnStandDown). A person choosing the
// station looks the same on the bus, so every doubt leaves the radio playing.
// Each decision is one INFO line, the ones to do nothing included.

import (
	"bytes"
	"context"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/boxwrites"
)

const (
	// tvWakeOffMax is how long after the power-off the TV's wake still counts.
	// Measured: 3.9 to about 11 s.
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
	// tvReturnMax is the latest moment after the switch to step in. A speaker
	// that answers slower than that is left alone.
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
	if woke.at.IsZero() {
		return b, "STR did not see the speaker being switched off", true
	}
	b.offToWake = wokeAt.Sub(woke.at)
	switch {
	case woke.station == "":
		why = "no radio station played when it was switched off"
	case b.offToWake > tvWakeOffMax:
		why = "it was off for longer than the speaker's own resume explains"
	case b.wakeToSwitch < tvWakeBackMin || b.wakeToSwitch > tvWakeBackMax:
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

// SetTVReturnHook wires what the agent drops when STR puts the speaker back on
// the TV: the first-press rescue, which would press the station's key again.
func (s *Server) SetTVReturnHook(fn func()) { s.tvReturnHook = fn }

// noteTVWakeSource is the source edge of NoteBoxSourceLeft. Runs on the bus
// read loop: the decision gets its own goroutine.
func (s *Server) noteTVWakeSource(from, account, to string) {
	b, why, ok := s.tvWake.source(from, account, to, time.Now())
	if !ok {
		return
	}
	if why != "" {
		s.logTVLeftAlone(b, why)
		return
	}
	go s.returnToTV(b)
}

func (b tvReturn) logArgs(more ...any) []any {
	return append([]any{"offToWakeMs", b.offToWake.Milliseconds(), "wakeToRadioMs", b.wakeToSwitch.Milliseconds()}, more...)
}

func (s *Server) logTVLeftAlone(b tvReturn, why string) {
	s.logger.Info("tv wake: the speaker went from the TV to the radio, leaving it there", b.logArgs("reason", why)...)
}

// returnToTV decides about b once a late key report had its chance, and selects
// the TV input again when nothing speaks against it.
func (s *Server) returnToTV(b tvReturn) {
	time.Sleep(tvKeyLag)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	why := s.tvReturnStandDown(ctx, b)
	if why != "" {
		s.logTVLeftAlone(b, why)
		return
	}
	item, ok := s.consoleInputItem(ctx, consoleInput{source: "PRODUCT", account: b.account})
	if !ok {
		s.logTVLeftAlone(b, "which TV input it was on cannot be told")
		return
	}
	// A play holds this lock while it pushes. Taken only for the last look and
	// the /select, so a play asked for now comes after it and wins.
	if !s.boxCmdMu.TryLock() {
		s.logTVLeftAlone(b, "STR is starting something on the speaker")
		return
	}
	if why = s.tvReturnBusy(b); why != "" {
		s.boxCmdMu.Unlock()
		s.logTVLeftAlone(b, why)
		return
	}
	// As when the listener picks an input (handleBoxSource): the station that
	// ends now is not one to bring back.
	s.NoteUserStop()
	if s.tvReturnHook != nil {
		s.tvReturnHook()
	}
	err := s.selectConsoleItem(ctx, item)
	s.boxCmdMu.Unlock()
	args := b.logArgs("account", b.account, "afterSwitchMs", time.Since(b.backAt).Milliseconds(),
		// Not a reason to stand down: whether a wake by the TV raises it too
		// is not known.
		"activityFrameSinceWake", s.userActivityFn != nil && s.userActivityFn().After(b.wokeAt))
	if err != nil {
		s.logger.Warn("tv wake: the speaker went from the TV back to the radio by itself and refused the TV input", append(args, "err", err)...)
		return
	}
	s.logger.Info("tv wake: the speaker went from the TV back to the radio by itself, selected the TV input again",
		append(args, "reached", s.waitForSource(ctx, "PRODUCT"))...)
}

// tvReturnStandDown says why the speaker must be left on the radio, "" when it
// must not. The checks without a request to the speaker come first.
func (s *Server) tvReturnStandDown(ctx context.Context, b tvReturn) string {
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
