package oled

import (
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLayoutTrack(t *testing.T) {
	// a single word wider than a large line is not split and not shrunk: one
	// large line that scrolls
	l := layoutTrack(TrackText{Station: "Radio Bob", Artist: "AC/DC", Title: "Supercalifragilisticexpialidocious"}.sanitized())
	if !reflect.DeepEqual(l.title, []string{"Supercalifragilisticexpialidocious"}) {
		t.Errorf("a long word must stay whole on one line: %+v", l)
	}
	// a title that fits on two large lines is wrapped and stands, every
	// line within the box
	l = layoutTrack(TrackText{Artist: "Queen", Title: "Under Pressure (Remastered)"}.sanitized())
	if len(l.title) != 2 {
		t.Errorf("two-line title: %+v", l)
	}
	for _, s := range l.title {
		if w := textWidth(s, smoothLarge); w > blockBoxW {
			t.Errorf("title line %q is %d px wide", s, w)
		}
	}
	// long fields are kept whole for the marquee, nothing is cut
	long := TrackText{
		Station: "A station name that is far too long for one line",
		Artist:  "Nick Cave & The Bad Seeds and Friends of the Band and Their Families",
		Title:   "Into My Arms (Live at the Royal Albert Hall, remastered edition 2024)",
	}.sanitized()
	l = layoutTrack(long)
	if !reflect.DeepEqual(l.title, []string{long.Title}) || !reflect.DeepEqual(l.artist, []string{long.Artist}) || l.station != long.Station {
		t.Fatalf("long text: %+v", l)
	}
	// an artist that fits on two small lines is wrapped there, in its own
	// case and with its own ampersand
	l = layoutTrack(TrackText{Artist: "Nick Cave & The Bad Seeds with Warren Ellis", Title: "X"}.sanitized())
	if len(l.artist) != 2 || !strings.HasPrefix(l.artist[0], "Nick Cave & The") {
		t.Errorf("artist %q", l.artist)
	}
}

// litRows reports the first and last row with a lit pixel, and whether any
// pixel is outside 0..15.
func litRows(buf []byte) (first, last int, bad bool) {
	first, last = -1, -1
	for i, v := range buf {
		if v > 15 {
			bad = true
		}
		if v != 0 {
			y := i / Width
			if first < 0 {
				first = y
			}
			last = y
		}
	}
	return first, last, bad
}

func TestRenderTrack(t *testing.T) {
	buf := make([]byte, FrameSize)
	// capitals only in the station, so its first row is the capitals' top
	tt := TrackText{Station: "RTL", Artist: "Queen", Title: "Under Pressure"}.sanitized()
	renderTrack(tt, time.Time{}, trackAnim{}, 0, 0, 0, buf)
	first, last, bad := litRows(buf)
	if bad || first != trackTopY || last >= Height {
		t.Fatalf("rows %d..%d bad=%v", first, last, bad)
	}
	// the title is the brightest text, the artist below it, the station
	// dimmest
	if v := buf[trackTopY*Width+Width/2-20 : (trackTopY+smoothSmall.capH)*Width]; maxByte(v) != lvlTrackStation {
		t.Errorf("station level %d", maxByte(v))
	}
	for _, l := range trackLayout(tt, time.Time{}).lines {
		if l.s != "Queen" {
			continue
		}
		if v := buf[(l.y-smoothSmall.capH)*Width : (l.y+1)*Width]; maxByte(v) != lvlTrackArtist {
			t.Errorf("artist level %d", maxByte(v))
		}
	}
	if maxByte(buf) != lvlTrackTitle {
		t.Errorf("title level %d", maxByte(buf))
	}
	if lvlTrackStation >= lvlTrackArtist || lvlTrackArtist >= lvlTrackTitle {
		t.Error("levels out of rank")
	}
	// the shifted layout is the same picture one pixel to the right and down
	moved := make([]byte, FrameSize)
	renderTrack(tt, time.Time{}, trackAnim{}, 0, 1, 1, moved)
	for y := 0; y < Height-1; y++ {
		for x := 0; x < Width-1; x++ {
			if buf[y*Width+x] != moved[(y+1)*Width+x+1] {
				t.Fatalf("shifted frame differs at %d,%d", x, y)
			}
		}
	}
	// nothing to show draws nothing
	renderTrack(TrackText{}, time.Time{}, trackAnim{}, 0, 0, 0, buf)
	if f, _, _ := litRows(buf); f != -1 {
		t.Errorf("empty text lit row %d", f)
	}
	// the longest layout stays on the panel
	renderTrack(TrackText{Station: strings.Repeat("S", 40), Artist: strings.Repeat("A ", 40), Title: strings.Repeat("T ", 80)}, time.Time{}, trackAnim{}, 0, 1, 1, buf)
	if _, l, _ := litRows(buf); l >= Height-1 {
		t.Errorf("longest layout reaches row %d", l)
	}
}

func maxByte(b []byte) byte {
	var m byte
	for _, v := range b {
		m = max(m, v)
	}
	return m
}

func TestTrackShiftWalks(t *testing.T) {
	seen := map[[2]int]bool{}
	for n := 0; n < 4; n++ {
		dx, dy := trackShift(n)
		if dx < 0 || dx > 1 || dy < 0 || dy > 1 {
			t.Fatalf("shift %d = %d,%d", n, dx, dy)
		}
		seen[[2]int{dx, dy}] = true
	}
	if len(seen) != 4 {
		t.Errorf("shift visits %d corners, want 4", len(seen))
	}
}

// fakePanel stands in for the panel lock and the held flip thread.
type fakePanel struct {
	mu      sync.Mutex
	locked  bool
	holds   atomic.Int32 // holds started
	held    atomic.Bool
	draws   atomic.Int32
	notice  atomic.Bool
	game    atomic.Bool
	fail    atomic.Bool
	lastTxt atomic.Value
	lastMax atomic.Int32 // the brightest byte of the last frame drawn
}

func newFakeTrack() (*trackScreen, *fakePanel) {
	p := &fakePanel{}
	s := newTrackScreen()
	s.supported = func() bool { return true }
	s.ready = func() bool { return true }
	s.gameActive = p.game.Load
	s.noticeBusy = p.notice.Load
	s.tryLock = func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.locked {
			return false
		}
		p.locked = true
		return true
	}
	s.unlock = func() { p.mu.Lock(); p.locked = false; p.mu.Unlock() }
	s.retry = 5 * time.Millisecond
	s.standbyRelease = 0 // the standby wait has its own test
	s.log = func() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
	s.hold = func(draw func([]byte), redraw, quit <-chan struct{}, _ func() time.Duration) error {
		p.holds.Add(1)
		if p.fail.Load() {
			return errors.New("seize: operation not permitted")
		}
		p.held.Store(true)
		defer p.held.Store(false)
		buf := make([]byte, FrameSize)
		for {
			draw(buf)
			p.draws.Add(1)
			p.lastMax.Store(int32(maxByte(buf)))
			s.mu.Lock()
			if s.want != nil {
				p.lastTxt.Store(s.want.Title)
			}
			s.mu.Unlock()
			select {
			case <-quit:
				return nil
			case <-redraw:
			}
		}
	}
	return s, p
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// settleDraws waits until the fake panel has drawn nothing for 30 ms, so a
// redraw that was already signalled is not mistaken for a new one.
func settleDraws(p *fakePanel) {
	deadline := time.Now().Add(2 * time.Second)
	last := p.draws.Load()
	quietSince := time.Now()
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
		if n := p.draws.Load(); n != last {
			last, quietSince = n, time.Now()
			continue
		}
		if time.Since(quietSince) >= 30*time.Millisecond {
			return
		}
	}
}

func TestTrackScreenShowUpdateClear(t *testing.T) {
	s, p := newFakeTrack()
	s.show(TrackText{Station: "Radio", Artist: "Queen", Title: "Under Pressure"})
	waitFor(t, "the panel to be held", p.held.Load)
	// a new song redraws without letting go of the panel
	s.show(TrackText{Station: "Radio", Artist: "Queen", Title: "Bohemian Rhapsody"})
	waitFor(t, "the redraw", func() bool { v, _ := p.lastTxt.Load().(string); return v == "Bohemian Rhapsody" })
	if p.holds.Load() != 1 {
		t.Errorf("a text change took the panel again: %d holds", p.holds.Load())
	}
	// the same text again draws nothing. A redraw signal from the first
	// show can still be pending when the new title lands, and it draws
	// once more; wait for the panel to go quiet before counting.
	settleDraws(p)
	before := p.draws.Load()
	s.show(TrackText{Station: "Radio", Artist: "Queen", Title: "Bohemian Rhapsody"})
	time.Sleep(20 * time.Millisecond)
	if p.draws.Load() != before {
		t.Errorf("identical text was drawn again")
	}
	s.clear("standby")
	if p.held.Load() || TrackShowingOf(s) {
		t.Fatal("clear returned with the panel still held")
	}
	p.mu.Lock()
	locked := p.locked
	p.mu.Unlock()
	if locked {
		t.Error("clear left the panel lock taken")
	}
	// and it stays off
	time.Sleep(20 * time.Millisecond)
	if p.holds.Load() != 1 {
		t.Errorf("panel taken again after clear: %d holds", p.holds.Load())
	}
}

// TrackShowingOf is TrackShowing for a test instance.
func TrackShowingOf(s *trackScreen) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.holding
}

func TestTrackScreenEmptyTextClears(t *testing.T) {
	s, p := newFakeTrack()
	s.show(TrackText{Title: "Song"})
	waitFor(t, "the panel to be held", p.held.Load)
	// a title the font cannot draw at all is nothing to show
	s.show(TrackText{Title: "♪♪"})
	waitFor(t, "the release", func() bool { return !p.held.Load() })
}

func TestTrackScreenYieldsToNoticesAndReturns(t *testing.T) {
	s, p := newFakeTrack()
	s.show(TrackText{Title: "Song"})
	waitFor(t, "the panel to be held", p.held.Load)
	// a notice asks: the track screen lets go at once and stays off while the
	// notice is showing or waiting
	p.notice.Store(true)
	s.yield("notice")
	if p.held.Load() {
		t.Fatal("yield returned with the panel held")
	}
	time.Sleep(trackYieldPause + 50*time.Millisecond)
	if p.held.Load() {
		t.Fatal("track screen took the panel while a notice was showing")
	}
	// the notice ends: the track screen comes back by itself
	p.notice.Store(false)
	waitFor(t, "the track screen to return", p.held.Load)
	if p.holds.Load() != 2 {
		t.Errorf("holds %d, want 2", p.holds.Load())
	}
	s.clear("test")
}

func TestTrackScreenWaitsForPanelLock(t *testing.T) {
	s, p := newFakeTrack()
	p.mu.Lock()
	p.locked = true // the splash holds the panel
	p.mu.Unlock()
	s.show(TrackText{Title: "Song"})
	time.Sleep(30 * time.Millisecond)
	if p.held.Load() {
		t.Fatal("took a panel that was in use")
	}
	s.unlock()
	waitFor(t, "the panel once free", p.held.Load)
	s.clear("test")
}

func TestTrackScreenGameKeepsItOff(t *testing.T) {
	s, p := newFakeTrack()
	p.game.Store(true)
	s.show(TrackText{Title: "Song"})
	time.Sleep(30 * time.Millisecond)
	if p.holds.Load() != 0 {
		t.Fatal("took the panel during a game round")
	}
	p.game.Store(false)
	waitFor(t, "the panel after the round", p.held.Load)
	s.clear("test")
}

func TestTrackScreenPause(t *testing.T) {
	s, p := newFakeTrack()
	s.show(TrackText{Title: "Song"})
	waitFor(t, "the panel to be held", p.held.Load)
	start := time.Now()
	s.pause(60*time.Millisecond, "volume")
	if p.held.Load() {
		t.Fatal("pause returned with the panel held")
	}
	waitFor(t, "the return after the pause", p.held.Load)
	if d := time.Since(start); d < 60*time.Millisecond {
		t.Errorf("back after %v, before the pause ended", d)
	}
	s.clear("test")
}

func TestTrackScreenBacksOffWhenThePanelCannotBeTaken(t *testing.T) {
	s, p := newFakeTrack()
	p.fail.Store(true)
	s.show(TrackText{Title: "Song"})
	waitFor(t, "the first attempt", func() bool { return p.holds.Load() >= 1 })
	time.Sleep(30 * time.Millisecond)
	// retry is 5 ms; the back-off after a failure is ten times that and more
	if n := p.holds.Load(); n > 2 {
		t.Errorf("%d attempts in 30 ms, no back-off", n)
	}
	s.mu.Lock()
	fails, holding := s.failures, s.holding
	s.mu.Unlock()
	if fails < 1 || holding {
		t.Errorf("failures %d holding %v", fails, holding)
	}
	p.mu.Lock()
	locked := p.locked
	p.mu.Unlock()
	if locked {
		t.Error("a failed attempt kept the panel lock")
	}
	s.clear("test")
}

func TestTrackScreenFollowsTheSource(t *testing.T) {
	s, p := newFakeTrack()
	s.show(TrackText{Title: "Song"})
	waitFor(t, "the panel to be held", p.held.Load)
	// the speaker switches to AUX: the track goes, and does not return
	s.setSource("AUX", false)
	waitFor(t, "the release", func() bool { return !p.held.Load() })
	s.show(TrackText{Title: "Late title from the old stream"})
	time.Sleep(30 * time.Millisecond)
	if p.holds.Load() != 1 {
		t.Fatalf("titles reached the panel on a foreign source: %d holds", p.holds.Load())
	}
	// back on STR's source: titles show again
	s.setSource("UPNP", true)
	s.show(TrackText{Title: "Next Song"})
	waitFor(t, "the panel again", p.held.Load)
	s.clear("test")
}

func TestTrackClearWithoutHoldIsQuiet(t *testing.T) {
	s, _ := newFakeTrack()
	s.clear("standby") // nothing wanted, nothing held: no block, no panic
	s.pause(time.Second, "volume")
	s.yield("notice")
}

func TestRenderTrackClock(t *testing.T) {
	at := time.Date(2026, 10, 13, 15, 42, 0, 0, time.Local)
	buf := make([]byte, FrameSize)
	// with a track: the station starts at the left edge, the time ends at the
	// right edge of the top line, both inside the panel
	renderTrack(TrackText{Station: "1LIVE", Artist: "ADELA", Title: "AIN'T IN LA", Clock: true}, at, trackAnim{}, 0, 0, 0, buf)
	top := buf[clockTopY*Width : (clockTopY+smoothLarge.capH)*Width]
	left, right := Width, -1
	for i, v := range top {
		if v != 0 {
			left, right = min(left, i%Width), max(right, i%Width)
		}
	}
	if left > 1+barsW+barsGap+1 || right < Width-3 || right >= Width {
		t.Errorf("top line spans %d..%d", left, right)
	}
	if maxByte(top) != lvlTrackClock {
		t.Errorf("time level %d", maxByte(top))
	}
	// a long station name is cut so the time still fits
	renderTrack(TrackText{Station: strings.Repeat("S", 40), Title: "X", Clock: true, Hour12: true}, at, trackAnim{}, 0, 1, 1, buf)
	if _, l, bad := litRows(buf); bad || l >= Height-1 {
		t.Errorf("long station with clock: last row %d bad=%v", l, bad)
	}
	// without a track: the time is large in the middle
	renderTrack(TrackText{Station: "1LIVE", Clock: true}, at, trackAnim{}, 0, 0, 0, buf)
	first, last, bad := litRows(buf)
	if bad || first != trackTopY || last-plainAreaY() < smoothClock.capH || last >= Height {
		t.Errorf("big clock rows %d..%d bad=%v", first, last, bad)
	}
	if maxByte(buf) != lvlTrackTitle {
		t.Errorf("big clock level %d", maxByte(buf))
	}
	// 12 hours: "3:42" large and "PM" under it, still on the panel
	renderTrack(TrackText{Clock: true, Hour12: true}, at, trackAnim{}, 0, 1, 1, buf)
	if _, l, bad := litRows(buf); bad || l >= Height-1 {
		t.Errorf("12h big clock: last row %d bad=%v", l, bad)
	}
}

func TestClockText(t *testing.T) {
	at := time.Date(2026, 10, 13, 15, 4, 0, 0, time.Local)
	if hm, ap := clockText(at, false); hm != "15:04" || ap != "" {
		t.Errorf("24h %q %q", hm, ap)
	}
	if hm, ap := clockText(at, true); hm != "3:04" || ap != "PM" {
		t.Errorf("12h %q %q", hm, ap)
	}
}

// The time is drawn in the speaker's own zone, not the agent's: the
// Vancouver report, a standby clock at 4:06 PM (a fixed UTC-7) and STR's
// track screen at 11:06 PM, UTC.
func TestTrackClockInTheSpeakerZone(t *testing.T) {
	at := time.Date(2026, 12, 10, 23, 6, 0, 0, time.UTC)
	vancouver := ClockZone{Loc: time.FixedZone("UTC-07:00", -7*3600)}
	if hm, ap := (TrackText{Hour12: true, Zone: vancouver}).clockText(at); hm != "4:06" || ap != "PM" {
		t.Errorf("fixed zone: %q %q, want 4:06 PM", hm, ap)
	}
	if hm, _ := (TrackText{}).clockText(at); hm != "23:06" {
		t.Errorf("no zone: %q, want the time as given", hm)
	}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err == nil {
		// a named zone plus the firmware's userOffsetMinute on top
		if hm, _ := (TrackText{Zone: ClockZone{Loc: berlin, ShiftMin: 120}}).clockText(at); hm != "02:06" {
			t.Errorf("named zone plus shift: %q, want 02:06", hm)
		}
	}
	hasLine := func(f trackFrame, s string) bool {
		for _, l := range f.lines {
			if l.s == s {
				return true
			}
		}
		return false
	}
	// every layout with a clock: the top line beside a track, the large
	// clock alone, and the small time over an input's name
	for name, tt := range map[string]TrackText{
		"track": {Station: "1LIVE", Title: "X", Clock: true, Hour12: true, Zone: vancouver},
		"big":   {Station: "1LIVE", Clock: true, Hour12: true, Zone: vancouver},
		"input": {Station: "AUX", Clock: true, Hour12: true, Zone: vancouver, still: true},
	} {
		f := trackLayout(tt.sanitized(), at)
		if !hasLine(f, "4:06") && !hasLine(f, "4:06 PM") {
			t.Errorf("%s: no 4:06 in the layout: %+v", name, f.lines)
		}
		if hasLine(f, "11:06") || hasLine(f, "11:06 PM") {
			t.Errorf("%s: the agent's UTC time drawn", name)
		}
	}
	// the marquee cache rebuilds on the zone's minute, not the agent's
	var tc trackCache
	f := tc.prepare(TrackText{Title: "X", Clock: true, Hour12: true, Zone: vancouver}.sanitized(), at, 0, 0)
	if !hasLine(f, "4:06") || tc.hm != "4:06PM" {
		t.Errorf("cache: hm %q, lines %+v", tc.hm, f.lines)
	}
}

func TestTrackNextDraw(t *testing.T) {
	now := time.Date(2026, 10, 13, 15, 42, 20, 0, time.UTC)
	s := newTrackScreen()
	s.now = func() time.Time { return now }
	s.shiftEvery = 3 * time.Minute
	s.paused = true // the playing symbol stands still
	s.want = &TrackText{Title: "X"}
	// no clock: the next layout shift (15:45:00)
	if d := s.nextDraw(); d != 2*time.Minute+40*time.Second {
		t.Errorf("no clock: %v", d)
	}
	// with the clock: just past the next full minute
	s.want = &TrackText{Title: "X", Clock: true}
	if d := s.nextDraw(); d != 40*time.Second+trackClockLate {
		t.Errorf("clock: %v", d)
	}
	// clock only counts while there is something to show
	s.want = nil
	if d := s.nextDraw(); d != 2*time.Minute+40*time.Second {
		t.Errorf("nothing wanted: %v", d)
	}
	// while playing, the symbol moves every frame
	s.paused = false
	s.want = &TrackText{Title: "X", Clock: true}
	if d := s.nextDraw(); d != barsFrame {
		t.Errorf("playing: %v", d)
	}
	// a clock-only screen is not empty
	if (TrackText{Clock: true}).empty() {
		t.Error("clock-only text counts as empty")
	}
}

// Stepping aside for the volume bar and coming back stays out of the INFO
// log (the NAND log on the speaker); the real on and off are in it.
func TestTrackScreenVolumePauseLogsQuietly(t *testing.T) {
	s, p := newFakeTrack()
	var mu sync.Mutex
	var out strings.Builder
	s.log = func() *slog.Logger {
		return slog.New(slog.NewTextHandler(writerFunc(func(b []byte) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			return out.Write(b)
		}), &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	lines := func() string { mu.Lock(); defer mu.Unlock(); return out.String() }
	s.show(TrackText{Title: "Song"})
	waitFor(t, "the panel to be held", p.held.Load)
	waitFor(t, "the on line", func() bool { return strings.Count(lines(), "overlay on") == 1 })
	for range 3 {
		s.pause(20*time.Millisecond, "volume")
		waitFor(t, "the return after the pause", p.held.Load)
	}
	s.clear("test")
	// The off line is written by the holding goroutine as it lets go, which
	// can land just after clear returns.
	waitFor(t, "the off line", func() bool { return strings.Count(lines(), "overlay off") >= 1 })
	if l := lines(); strings.Count(l, "overlay on") != 1 || strings.Count(l, "overlay off") != 1 {
		t.Fatalf("INFO log:\n%s", l)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

func TestPlayingBars(t *testing.T) {
	flat := barHeights(trackAnim{})
	for _, h := range flat {
		if h != 2 {
			t.Fatalf("paused bars %v", flat)
		}
	}
	moved := false
	prev := barHeights(trackAnim{playing: true, frame: 0})
	for f := 1; f < 20; f++ {
		h := barHeights(trackAnim{playing: true, frame: f})
		for _, v := range h {
			if v < 2 || v > barsMaxH {
				t.Fatalf("frame %d heights %v", f, h)
			}
		}
		if h != prev {
			moved = true
		}
		prev = h
	}
	if !moved {
		t.Error("the bars never move")
	}
	// the symbol sits left of the station and inside the panel, on every
	// layout
	buf := make([]byte, FrameSize)
	at := time.Date(2026, 10, 13, 15, 42, 0, 0, time.Local)
	for _, tt := range []TrackText{
		{Station: strings.Repeat("S", 40), Title: "X"},
		{Station: strings.Repeat("S", 40), Title: "X", Clock: true},
		{Station: strings.Repeat("S", 40), Clock: true},
	} {
		renderTrack(tt, at, trackAnim{playing: true, frame: 3}, 0, 1, 1, buf)
		if _, l, bad := litRows(buf); bad || l >= Height-1 {
			t.Errorf("%+v: last row %d bad=%v", tt, l, bad)
		}
		for y := 0; y < 20; y++ {
			if buf[y*Width+1+barsW+1] != 0 {
				t.Errorf("%+v: the station touches the bars at row %d", tt, y)
				break
			}
		}
	}
}
