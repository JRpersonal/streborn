package webui

// The Portable's battery (discussion #2165): the charge on /api/status and
// /api/box/battery, a battery in the display's top line while the speaker runs
// on it, and a warning at 20 % and at 10 %: a notice on the display and a
// short chime through the speaker.
//
// The firmware cannot be asked: its /powerManagement answers a fixed 50 %
// since Bose's BatteryMonitor hangs at start (internal/battery). The agent
// reads the battery itself, every batteryWatchEvery, and only on a Portable.
// Nothing is written to NAND but the one switch the user sets.

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/battery"
	"github.com/JRpersonal/streborn/internal/oled"
)

const (
	// batteryHeader carries the charge on /api/status, "<percent>,<state>"
	// with state battery, charging or mains. A header for the reason the mute
	// flag is one: the body stays the speaker's own XML. Absent on every
	// speaker without a battery.
	batteryHeader = "X-STR-Battery"

	// batteryWatchEvery is how often the watch reads the battery. A charge
	// moves by a percent in minutes, so this is plenty and costs the speaker
	// six two-byte transfers.
	batteryWatchEvery = 2 * time.Minute
	// batteryFirstRead lets the speaker finish starting before the first read.
	batteryFirstRead = 20 * time.Second
	// batteryMaxAge is how old a reading a status poll may be handed.
	batteryMaxAge = time.Minute
	// batteryRearm is how far above a warning's level the charge has to
	// climb before that warning may come again.
	batteryRearm = 5
)

// batteryWarnAt are the charges that warn, highest first.
var batteryWarnAt = [...]int{20, 10}

// batteryToneFlagPath is the per-speaker switch for the chime. Absent means
// on. A var so tests can redirect it.
var batteryToneFlagPath = "/mnt/nv/streborn/battery-tone"

// The speaker fault "battery-no-answer" (speakerfaults.go): the battery gauge
// does not acknowledge its address on the bus. On a Portable that commonly
// means a worn-out pack, and the speaker can then stay silent while its
// display works (field case 2026-12-06, every read since boot answered
// "remote I/O error"; a healthy Portable reads at its first try).
//
// The rule, all of it at once:
//
//   - at least batteryFaultReads reads in a row went unanswered
//     (battery.ErrNoAnswer: EREMOTEIO or ENXIO; a busy or garbled bus does
//     not count and breaks the run),
//   - the run spans at least batteryFaultSpan from its first read to its
//     latest, so a burst of status polls inside a minute cannot make it, and
//   - no read has succeeded since the agent started.
//
// Why these numbers: the watch reads every batteryWatchEvery (2 min), so
// 6 minutes is three watch intervals and the run holds at least four
// separate attempts minutes apart; the earliest the fault can rise is about
// six and a half minutes after the agent starts. A single glitch can never
// meet it (one success anywhere since boot rules the fault out), and neither
// can a battery that is merely slow to wake: the field case failed its very
// first read in each of five boots and never answered, while the two healthy
// Portables of the test fleet answered their first read after every boot and
// logged no failed read at all. A successful read clears the fault at once.
// Reads come only from the watch and the status polls that already exist; the
// rule adds no read of its own.
const (
	batteryFaultReads = 4
	batteryFaultSpan  = 6 * time.Minute
	batteryFaultRule  = "the battery left 4+ reads in a row unanswered over 6+ minutes, none answered since the agent started"
)

// Seams for tests.
var (
	batterySupported = battery.Supported
	batteryRead      = battery.Read
	batteryClock     = time.Now
)

// batteryFaultEvidence is what the no-answer rule has seen since the agent
// started.
type batteryFaultEvidence struct {
	// answered is set by the first successful read since the agent started.
	answered bool
	// run counts the unanswered reads in a row; runStart and runLast are the
	// first and the latest of them.
	run      int
	runStart time.Time
	runLast  time.Time
	// unanswered counts every unanswered read since the start.
	unanswered int
}

// batteryFaultStep feeds one read's outcome to the rule (err nil: the read
// succeeded) and says whether the fault holds now and whether this read
// clears it.
func batteryFaultStep(ev *batteryFaultEvidence, err error, now time.Time) (holds, clears bool) {
	switch {
	case err == nil:
		ev.answered = true
		ev.run = 0
		return false, true
	case errors.Is(err, battery.ErrNoAnswer):
		if ev.run == 0 {
			ev.runStart = now
		}
		ev.run++
		ev.runLast = now
		ev.unanswered++
	default:
		// A failure that is not "nobody answers" says nothing about the pack
		// and ends the run. An active fault stays: the battery has still not
		// answered; only an answer clears it.
		ev.run = 0
		return false, false
	}
	return !ev.answered && ev.run >= batteryFaultReads && ev.runLast.Sub(ev.runStart) >= batteryFaultSpan, false
}

type batteryState struct {
	mu      sync.Mutex
	last    battery.Reading
	ok      bool
	lastErr string
	// errAt is when the last read failed: a status poll inside maxAge of it
	// does not ask the bus again (a battery that does not answer would
	// otherwise be asked on every status poll).
	errAt time.Time
	fault batteryFaultEvidence
	// warned[i] is set once batteryWarnAt[i] has warned, until the charge
	// climbs batteryRearm above it or the charger is plugged in.
	warned      [len(batteryWarnAt)]bool
	lastWarnAt  time.Time
	lastWarnPct int
	lastTone    string
}

func batteryToneEnabled() bool {
	b, err := os.ReadFile(batteryToneFlagPath)
	if err != nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(string(b))) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// batteryNow returns the battery reading, read fresh when the last one is
// older than maxAge. False on a speaker without a battery or when the read
// failed and nothing recent is known.
func (s *Server) batteryNow(maxAge time.Duration) (battery.Reading, bool) {
	if !batterySupported() {
		return battery.Reading{}, false
	}
	s.battery.mu.Lock()
	if s.battery.ok && time.Since(s.battery.last.At) < maxAge {
		r := s.battery.last
		s.battery.mu.Unlock()
		return r, true
	}
	// Nothing known and the last read failed moments ago: asking again now
	// would cost the bus a transfer for the same answer.
	if !s.battery.ok && maxAge > 0 && !s.battery.errAt.IsZero() && time.Since(s.battery.errAt) < maxAge {
		s.battery.mu.Unlock()
		return battery.Reading{}, false
	}
	s.battery.mu.Unlock()
	r, err := batteryRead()
	now := batteryClock()
	s.battery.mu.Lock()
	defer s.battery.mu.Unlock()
	holds, clears := batteryFaultStep(&s.battery.fault, err, now)
	switch {
	case holds:
		ev := s.battery.fault
		s.raiseFault(SpeakerFault{
			Code: FaultBatteryNoAnswer, Rule: batteryFaultRule,
			FirstSeen: ev.runStart, LastSeen: ev.runLast, RaisedAt: now,
			Evidence: map[string]int{
				"unansweredInARow": ev.run,
				"unansweredTotal":  ev.unanswered,
				"minutes":          int(ev.runLast.Sub(ev.runStart).Minutes()),
			},
		})
	case clears:
		s.clearFault(FaultBatteryNoAnswer, "the battery answered", now)
	}
	if err != nil {
		if s.battery.lastErr != err.Error() {
			s.logger.Warn("battery: read failed", "err", err)
		}
		s.battery.lastErr = err.Error()
		s.battery.errAt = time.Now()
		// An old reading is better than none for a few minutes; after that
		// the page shows nothing rather than a charge that may be long gone.
		if s.battery.ok && time.Since(s.battery.last.At) < 3*batteryWatchEvery {
			return s.battery.last, true
		}
		s.battery.ok = false
		return battery.Reading{}, false
	}
	if s.battery.lastErr != "" || !s.battery.ok {
		s.logger.Info("battery: reading", "percent", r.Percent, "state", r.State(), "mV", r.VoltageMV, "mA", r.CurrentMA)
	}
	s.battery.last, s.battery.ok, s.battery.lastErr, s.battery.errAt = r, true, "", time.Time{}
	return r, true
}

// setBatteryHeader puts the charge on a status answer.
func (s *Server) setBatteryHeader(w http.ResponseWriter) {
	if r, ok := s.batteryNow(batteryMaxAge); ok {
		w.Header().Set(batteryHeader, strconv.Itoa(r.Percent)+","+r.State())
	}
}

// batteryWarnStep decides whether reading r warns, given which levels have
// warned already, and updates those. It returns true once per level on the
// way down: at 20 %, then at 10 %. A speaker switched on at 8 % warns once,
// not twice. On the charger everything re-arms.
func batteryWarnStep(r battery.Reading, warned *[len(batteryWarnAt)]bool) bool {
	if !r.OnBattery {
		*warned = [len(batteryWarnAt)]bool{}
		return false
	}
	warn := false
	for i, at := range batteryWarnAt {
		switch {
		case r.Percent >= at+batteryRearm:
			warned[i] = false
		case r.Percent <= at && !warned[i]:
			warned[i] = true
			warn = true
		}
	}
	return warn
}

// RunBatteryWatch reads the Portable's battery until ctx ends: it keeps the
// display's battery current and warns when the charge runs low. Returns at
// once on a speaker without a battery.
func (s *Server) RunBatteryWatch(ctx context.Context) {
	if !batterySupported() {
		return
	}
	s.logger.Info("battery: watching the Portable's battery", "every", batteryWatchEvery.String(), "warnAt", batteryWarnAt[:])
	t := time.NewTimer(batteryFirstRead)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.batteryTick(ctx)
		t.Reset(batteryWatchEvery)
	}
}

func (s *Server) batteryTick(ctx context.Context) {
	r, ok := s.batteryNow(0)
	if !ok {
		oled.SetBattery(0, false)
		return
	}
	oled.SetBattery(r.Percent, r.OnBattery)
	s.battery.mu.Lock()
	was := s.battery.warned
	warn := batteryWarnStep(r, &s.battery.warned)
	if warn {
		s.battery.lastWarnAt, s.battery.lastWarnPct = time.Now(), r.Percent
	}
	s.battery.mu.Unlock()
	if !warn {
		return
	}
	tone := batteryToneEnabled()
	s.logger.Warn("battery: low, warning", "percent", r.Percent, "mV", r.VoltageMV, "mA", r.CurrentMA,
		"minutesLeft", r.MinutesLeft, "warnedBefore", was, "tone", tone)
	s.batteryWarn(ctx, r.Percent, tone)
}

// batteryWarn shows the notice and, with tone, plays the chime. The chime is
// left out while the speaker is in standby: playing it would switch the
// speaker on, which costs the charge the warning is about.
func (s *Server) batteryWarn(ctx context.Context, percent int, tone bool) {
	oled.Show(oled.BatteryLow(percent))
	if !tone {
		s.noteBatteryTone("off")
		return
	}
	if s.renderer == nil || s.boxHost == "" {
		s.noteBatteryTone("no renderer")
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	snap := s.readBoxSnapshot(rctx)
	cancel()
	if src := strings.TrimSpace(snap.Source); src == "" || strings.EqualFold(src, "STANDBY") {
		s.noteBatteryTone("skipped: standby")
		s.logger.Info("battery: no chime, the speaker is in standby")
		return
	}
	audio, durMs := batteryChime()
	go func() {
		s.boxCmdMu.Lock()
		defer s.boxCmdMu.Unlock()
		s.announceMu.Lock()
		s.announceAudio = audio
		s.announceMime = "audio/wav"
		s.announceMu.Unlock()
		actx, acancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer acancel()
		s.noteBatteryTone("played")
		s.runAnnouncement(actx, audio, "audio/wav", "Battery low", 0, durMs)
	}()
}

func (s *Server) noteBatteryTone(what string) {
	s.battery.mu.Lock()
	s.battery.lastTone = what
	s.battery.mu.Unlock()
}

// The chime: three falling notes after a silent lead-in (the amplifier
// unmutes late, see announce_leadin.go). Made here rather than shipped as a
// file or spoken by a speech service: it needs no internet, no language, and
// sends nothing anywhere.
const (
	chimeRate   = 44100
	chimeLeadIn = 700 * time.Millisecond
	chimeTail   = 300 * time.Millisecond
)

var chimeNotes = [...]struct {
	hz  float64
	dur time.Duration
}{{880, 170 * time.Millisecond}, {659.26, 170 * time.Millisecond}, {440, 340 * time.Millisecond}}

// batteryChime is the warning sound as a 44.1 kHz 16-bit stereo WAV, and its
// length in milliseconds.
func batteryChime() ([]byte, int64) {
	samples := func(d time.Duration) int { return int(d * chimeRate / time.Second) }
	total := samples(chimeLeadIn) + samples(chimeTail)
	for _, n := range chimeNotes {
		total += samples(n.dur)
	}
	out := make([]byte, 44+total*4)
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+total*4))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:], 2) // stereo
	binary.LittleEndian.PutUint32(out[24:], chimeRate)
	binary.LittleEndian.PutUint32(out[28:], chimeRate*4)
	binary.LittleEndian.PutUint16(out[32:], 4)
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(total*4))
	pos := 44 + samples(chimeLeadIn)*4
	const amp = 0.32 * 32767
	fade := samples(12 * time.Millisecond)
	for _, n := range chimeNotes {
		cnt := samples(n.dur)
		for i := 0; i < cnt; i++ {
			env := 1.0
			if i < fade {
				env = float64(i) / float64(fade)
			} else if rest := cnt - i; rest < 3*fade {
				env = float64(rest) / float64(3*fade)
			}
			v := int16(amp * env * math.Sin(2*math.Pi*n.hz*float64(i)/chimeRate))
			binary.LittleEndian.PutUint16(out[pos:], uint16(v))
			binary.LittleEndian.PutUint16(out[pos+2:], uint16(v))
			pos += 4
		}
	}
	return out, int64(total) * 1000 / chimeRate
}

// handleBattery answers /api/box/battery.
//
//	GET            the charge, or {"supported":false} without a battery
//	PUT/POST       {"warnTone":true|false} switches the chime (LAN only)
//	               {"test":true} shows the notice and plays the chime now
func (s *Server) handleBattery(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.batteryAnswer())
	case http.MethodPut, http.MethodPost:
		if !isLocalRequest(r) {
			http.Error(w, "only allowed from LAN", http.StatusForbidden)
			return
		}
		if !batterySupported() {
			writeJSON(w, http.StatusOK, s.batteryAnswer())
			return
		}
		var body struct {
			WarnTone *bool `json:"warnTone"`
			Test     bool  `json:"test"`
		}
		if !decodeJSONRequest(w, r, 1<<10, &body) {
			return
		}
		if body.WarnTone == nil && !body.Test {
			http.Error(w, "expected {\"warnTone\": true|false} or {\"test\": true}", http.StatusBadRequest)
			return
		}
		if body.WarnTone != nil {
			val := "0"
			if *body.WarnTone {
				val = "1"
			}
			if err := persistFlagFile(batteryToneFlagPath, val); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_ = exec.Command("sync").Run()
			s.logger.Info("battery: chime set", "enabled", *body.WarnTone)
		}
		if body.Test {
			pct := batteryWarnAt[0]
			if rd, ok := s.batteryNow(batteryMaxAge); ok {
				pct = rd.Percent
			}
			s.logger.Info("battery: warning test requested", "percent", pct)
			s.batteryWarn(context.Background(), pct, true)
		}
		writeJSON(w, http.StatusOK, s.batteryAnswer())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) batteryAnswer() map[string]any {
	if !batterySupported() {
		return map[string]any{"supported": false}
	}
	out := map[string]any{"supported": true, "warnTone": batteryToneEnabled(), "warnAt": batteryWarnAt[:]}
	r, ok := s.batteryNow(batteryMaxAge)
	out["known"] = ok
	if !ok {
		return out
	}
	out["percent"] = r.Percent
	out["state"] = r.State()
	out["onBattery"] = r.OnBattery
	out["charging"] = r.Charging
	out["full"] = r.Full
	if r.MinutesLeft > 0 {
		out["minutesLeft"] = r.MinutesLeft
	}
	return out
}

// BatterySnapshot is the "battery" section of the diagnostic file: the last
// reading with its raw values, and what the warning did. The charger pin is
// in it only so its polarity can be learned from the field; nothing decides
// by it.
func (s *Server) BatterySnapshot() any {
	if !batterySupported() {
		return map[string]any{"supported": false}
	}
	s.battery.mu.Lock()
	defer s.battery.mu.Unlock()
	out := map[string]any{
		"supported": true,
		"known":     s.battery.ok,
		"warnTone":  batteryToneEnabled(),
		"warned":    s.battery.warned,
		"lastTone":  s.battery.lastTone,
	}
	if s.battery.ok {
		out["reading"] = s.battery.last
		out["ageSec"] = int(time.Since(s.battery.last.At).Seconds())
	}
	if s.battery.lastErr != "" {
		out["lastErr"] = s.battery.lastErr
	}
	// What the no-answer rule has seen since the agent started (the fault
	// itself is in the speaker_faults section).
	if ev := s.battery.fault; ev.unanswered > 0 || ev.answered {
		na := map[string]any{"answeredSinceStart": ev.answered, "unansweredInARow": ev.run, "unansweredTotal": ev.unanswered}
		if ev.run > 0 {
			na["runStart"] = ev.runStart.UTC().Format(time.RFC3339)
			na["runLast"] = ev.runLast.UTC().Format(time.RFC3339)
		}
		out["noAnswer"] = na
	}
	if !s.battery.lastWarnAt.IsZero() {
		out["lastWarnAt"] = s.battery.lastWarnAt.UTC().Format(time.RFC3339)
		out["lastWarnPercent"] = s.battery.lastWarnPct
	}
	if b, err := os.ReadFile("/sys/class/gpio/gpio27/value"); err == nil {
		out["dcPresentPin"] = strings.TrimSpace(string(b))
	}
	return out
}
