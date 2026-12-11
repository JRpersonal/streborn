package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/oled"
)

// The brief track (#2230): each new song stands on the panel for the brief
// window, then the panel goes dark (clock off) and the next song comes back.
func TestBriefTrackShowsEachSongOnceThenGoesDark(t *testing.T) {
	s, fp, actions := newTrackServer(t, true)
	setFlag(t, briefPathFor(s.displayTrackPath), true)
	s.briefDur = 40 * time.Millisecond

	s.HandleStreamTitle("Queen - Under Pressure")
	shown, _ := fp.snapshot()
	want := oled.TrackText{Station: "Radio Bob", Artist: "Queen", Title: "Under Pressure"}
	if len(shown) != 1 || shown[0] != want {
		t.Fatalf("first song: panel got %+v, want %+v", shown, want)
	}
	// the window closes: the panel is let go with the brief reason
	waitUntil(t, func() bool { _, cleared := fp.snapshot(); return len(cleared) == 1 })
	if _, cleared := fp.snapshot(); cleared[0] != "brief track shown" {
		t.Fatalf("cleared %v, want the brief reason", cleared)
	}
	// a redraw of the same song (a setting elsewhere, a source coming back)
	// does not open a new window
	s.refreshTrackPanel()
	if shown, _ := fp.snapshot(); len(shown) != 1 {
		t.Fatalf("the same song came back: %+v", shown)
	}
	// the next song does
	s.HandleStreamTitle("Queen - Bohemian Rhapsody")
	shown, _ = fp.snapshot()
	if len(shown) != 2 || shown[1].Title != "Bohemian Rhapsody" {
		t.Fatalf("next song: panel got %+v", shown)
	}
	if a := actions(); len(a) != 0 {
		t.Fatalf("the speaker was sent %v; the brief track must not touch the stream", a)
	}
}

// With the clock on, the end of the window takes only the track away: the
// clock screen stays.
func TestBriefTrackKeepsTheClock(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.clockRead = func() (speakerClockSetting, bool) { return speakerClockSetting{}, true }
	setFlag(t, briefPathFor(s.displayTrackPath), true)
	setFlag(t, clockPathFor(s.displayTrackPath), true)
	s.briefDur = 40 * time.Millisecond

	s.HandleStreamTitle("Queen - Under Pressure")
	waitUntil(t, func() bool { shown, _ := fp.snapshot(); return len(shown) == 2 })
	shown, cleared := fp.snapshot()
	if shown[0].Title != "Under Pressure" || !shown[0].Clock {
		t.Fatalf("first screen %+v, want the song with the clock", shown[0])
	}
	if want := (oled.TrackText{Station: "Radio Bob", Clock: true}); shown[1] != want {
		t.Fatalf("after the window %+v, want %+v", shown[1], want)
	}
	if len(cleared) != 0 {
		t.Fatalf("the panel was let go %v; the clock should stay", cleared)
	}
}

// The clock is on by default where STR draws the panel, but the brief choice
// promises a dark panel after the song: a default clock shows in the corner
// during the window and does not take the panel over afterwards. Only a clock
// switched on by hand stays (TestBriefTrackKeepsTheClock).
func TestBriefTrackDefaultClockGoesDark(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.clockRead = func() (speakerClockSetting, bool) { return speakerClockSetting{}, true }
	setFlag(t, briefPathFor(s.displayTrackPath), true)
	if err := os.Remove(clockPathFor(s.displayTrackPath)); err != nil {
		t.Fatal(err)
	}
	if !s.displayClockEnabled() {
		t.Fatal("precondition: the clock should be on by default on a panel")
	}
	s.briefDur = 40 * time.Millisecond

	s.HandleStreamTitle("Queen - Under Pressure")
	waitUntil(t, func() bool { _, cleared := fp.snapshot(); return len(cleared) == 1 })
	shown, cleared := fp.snapshot()
	if len(shown) != 1 || shown[0].Title != "Under Pressure" || !shown[0].Clock {
		t.Fatalf("screens %+v, want only the song with the clock in the corner", shown)
	}
	if cleared[0] != "brief track shown" {
		t.Fatalf("cleared %v, want the brief reason", cleared)
	}
	if _, ok := s.panelText(); ok {
		t.Fatal("after the window the default clock still holds the panel")
	}
}

// Without the brief choice the default clock behaves as before: in the
// corner with the track, large on its own with the track off.
func TestDefaultClockUnchangedWithoutBrief(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	s.clockRead = func() (speakerClockSetting, bool) { return speakerClockSetting{}, true }
	if err := os.Remove(clockPathFor(s.displayTrackPath)); err != nil {
		t.Fatal(err)
	}
	s.HandleStreamTitle("Queen - Under Pressure")
	if got, ok := s.panelText(); !ok || got.Title != "Under Pressure" || !got.Clock {
		t.Fatalf("track on: %+v %v, want the song with the clock", got, ok)
	}
	setFlag(t, s.displayTrackPath, false)
	want := oled.TrackText{Station: "Radio Bob", Clock: true}
	if got, ok := s.panelText(); !ok || got != want {
		t.Fatalf("track off: %+v %v, want %+v", got, ok, want)
	}
}

// The same station started again is a change: its name shows again.
func TestBriefTrackSameStationAgainIsAChange(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	setFlag(t, briefPathFor(s.displayTrackPath), true)
	s.briefDur = time.Hour
	s.panelNewStream("http://192.0.2.1:8888/stream/1", "Radio Bob")
	if _, ok := s.panelText(); !ok {
		t.Fatal("a new stream shows nothing")
	}
	s.panelMu.Lock()
	s.briefUntil = time.Now().Add(-time.Second)
	s.panelMu.Unlock()
	if _, ok := s.panelText(); ok {
		t.Fatal("still shown after the window closed")
	}
	s.panelSameStreamAgain("http://192.0.2.1:8888/stream/1", "Radio Bob", "")
	if _, ok := s.panelText(); !ok {
		t.Fatal("the same station started again stays dark")
	}
}

// The phone's song on Bluetooth follows the brief choice too: the firmware's
// screen (clock off) once the window closed.
func TestBriefTrackOnBluetooth(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	setFlag(t, briefPathFor(s.displayTrackPath), true)
	s.briefDur = time.Hour
	s.panelMu.Lock()
	s.boxSource, s.btNow = bluetoothSource, [2]string{"Queen", "Under Pressure"}
	s.panelMu.Unlock()
	if kind, _, _, _ := s.inputPanelKind(bluetoothSource); kind != onInputTrack {
		t.Fatalf("new Bluetooth song: %v, want the track", kind)
	}
	s.panelMu.Lock()
	s.briefUntil = time.Now().Add(-time.Second)
	s.panelMu.Unlock()
	if kind, _, _, _ := s.inputPanelKind(bluetoothSource); kind != onInputFirmware {
		t.Fatalf("after the window: %v, want the firmware's screen", kind)
	}
}

// On Bluetooth too: after the window a default clock gives the panel back
// to the firmware, a clock switched on by hand puts the input clock up.
func TestBriefTrackOnBluetoothClock(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	setFlag(t, briefPathFor(s.displayTrackPath), true)
	s.briefDur = time.Hour
	s.panelMu.Lock()
	s.boxSource, s.btNow = bluetoothSource, [2]string{"Queen", "Under Pressure"}
	s.panelMu.Unlock()
	closeWindow := func() {
		s.panelMu.Lock()
		s.briefUntil = time.Now().Add(-time.Second)
		s.panelMu.Unlock()
	}
	if err := os.Remove(clockPathFor(s.displayTrackPath)); err != nil {
		t.Fatal(err)
	}
	if kind, _, _, clockOn := s.inputPanelKind(bluetoothSource); kind != onInputTrack || !clockOn {
		t.Fatalf("new Bluetooth song: %v clock %v, want the track with the clock", kind, clockOn)
	}
	closeWindow()
	if kind, _, _, _ := s.inputPanelKind(bluetoothSource); kind != onInputFirmware {
		t.Fatalf("default clock after the window: %v, want the firmware's screen", kind)
	}
	setFlag(t, clockPathFor(s.displayTrackPath), true)
	if kind, _, _, _ := s.inputPanelKind(bluetoothSource); kind != onInputClock {
		t.Fatalf("clock on by hand after the window: %v, want the input clock", kind)
	}
}

// The clock endpoint reports what the panel does: in brief mode a clock that
// is only on by default reads off, a clock switched on by hand reads on, and
// outside brief mode the default reads on as before.
func TestDisplayClockEndpointInBriefMode(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	get := func() bool {
		t.Helper()
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/box/display-clock", nil)
		req.RemoteAddr = "127.0.0.1:1234"
		s.handleDisplayClock(rr, req)
		var got struct{ Enabled bool }
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got.Enabled
	}
	if err := os.Remove(clockPathFor(s.displayTrackPath)); err != nil {
		t.Fatal(err)
	}
	if !get() {
		t.Fatal("not brief, default clock: GET says off, want on")
	}
	setFlag(t, briefPathFor(s.displayTrackPath), true)
	if get() {
		t.Fatal("brief, default clock: GET says on, want off")
	}
	setFlag(t, s.displayTrackPath, false)
	if !get() {
		t.Fatal("brief stored but the track off: GET says off, want the default on")
	}
	setFlag(t, s.displayTrackPath, true)
	setFlag(t, clockPathFor(s.displayTrackPath), true)
	if !get() {
		t.Fatal("brief, clock on by hand: GET says off, want on")
	}
}

// The endpoint: GET reports brief, a POST with brief alone keeps the track
// switched on, and the stored choice survives the next on/off write.
func TestDisplayTrackEndpointBrief(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	get := func() map[string]any {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/box/display-track", nil)
		req.RemoteAddr = "127.0.0.1:1234"
		s.handleDisplayTrack(rr, req)
		var got map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	post := func(body string) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/box/display-track", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		s.handleDisplayTrack(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("POST %s: %d %s", body, rr.Code, rr.Body.String())
		}
	}
	if g := get(); g["brief"] != false || g["enabled"] != true {
		t.Fatalf("GET = %v, want brief false, enabled true", g)
	}
	s.HandleStreamTitle("Queen - Under Pressure")
	post(`{"brief":true}`)
	if g := get(); g["brief"] != true || g["enabled"] != true {
		t.Fatalf("after brief alone GET = %v, want brief and enabled true", g)
	}
	// switching it shows the song once at once, though the song is the same
	waitUntil(t, func() bool { shown, _ := fp.snapshot(); return len(shown) == 2 })
	post(`{"enabled":false,"mode":"title"}`)
	post(`{"enabled":true,"mode":"title"}`)
	if g := get(); g["brief"] != true || g["mode"] != "title" {
		t.Fatalf("on/off lost the brief choice: %v", g)
	}
	post(`{"brief":false}`)
	if s.displayTrackBrief() {
		t.Fatal("brief still on")
	}
}
