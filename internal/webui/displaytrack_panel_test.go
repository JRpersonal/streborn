package webui

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// fakeTrackPanel records what the setting asked of the speaker's panel.
type fakeTrackPanel struct {
	mu        sync.Mutex
	supported bool
	shown     []oled.TrackText
	cleared   []string
	inputs    []inputClock
	// inputTracks are the ShowSourceTrack calls
	inputTracks []inputClock
	// inputClears are the ClearSourceClock calls, by source
	inputClears []string
}

// inputClock is one ShowSourceClock call.
type inputClock struct {
	source string
	t      oled.TrackText
}

func (f *fakeTrackPanel) Supported() bool { return f.supported }
func (f *fakeTrackPanel) Show(t oled.TrackText) {
	f.mu.Lock()
	f.shown = append(f.shown, t)
	f.mu.Unlock()
}
func (f *fakeTrackPanel) ShowSourceClock(source string, t oled.TrackText) {
	f.mu.Lock()
	f.inputs = append(f.inputs, inputClock{source, t})
	f.mu.Unlock()
}
func (f *fakeTrackPanel) ShowSourceTrack(source string, t oled.TrackText) {
	f.mu.Lock()
	f.inputTracks = append(f.inputTracks, inputClock{source, t})
	f.mu.Unlock()
}
func (f *fakeTrackPanel) inputTrackSnapshot() []inputClock {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]inputClock(nil), f.inputTracks...)
}
func (f *fakeTrackPanel) ClearSourceClock(source, _ string) {
	f.mu.Lock()
	f.inputClears = append(f.inputClears, source)
	f.mu.Unlock()
}
func (f *fakeTrackPanel) inputClearSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.inputClears...)
}
func (f *fakeTrackPanel) inputSnapshot() []inputClock {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]inputClock(nil), f.inputs...)
}
func (f *fakeTrackPanel) Clear(reason string) {
	f.mu.Lock()
	f.cleared = append(f.cleared, reason)
	f.mu.Unlock()
}

func (f *fakeTrackPanel) snapshot() ([]oled.TrackText, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]oled.TrackText(nil), f.shown...), append([]string(nil), f.cleared...)
}

// newTrackServer is a Server with the setting on, a fake panel and a box that
// records every SOAP action it is sent.
func newTrackServer(t *testing.T, panel bool) (*Server, *fakeTrackPanel, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var actions []string
	box := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := r.Header.Get("SOAPAction")
		if i := strings.LastIndex(action, "#"); i >= 0 {
			action = strings.Trim(action[i+1:], `"`)
		}
		mu.Lock()
		actions = append(actions, action)
		mu.Unlock()
	}))
	t.Cleanup(box.Close)
	fp := &fakeTrackPanel{supported: panel}
	s := &Server{
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		queue:            newPlayQueue(),
		renderer:         &upnp.Renderer{ControlURL: box.URL, Client: box.Client()},
		displayTrackPath: filepath.Join(t.TempDir(), "display-track-on-box"),
		trackPanel:       fp,
	}
	if err := writeFlagFile(s.displayTrackPath, "1"); err != nil {
		t.Fatal(err)
	}
	// The clock is on by default on a panel; these tests are about the track
	// and switch it on themselves where they want it.
	if err := writeFlagFile(clockPathFor(s.displayTrackPath), "0"); err != nil {
		t.Fatal(err)
	}
	s.play.last = &lastPlayInfo{boxURL: "http://192.0.2.1:8888/stream/1", title: "Radio Bob", mime: "audio/mpeg"}
	return s, fp, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), actions...)
	}
}

// The point of the change: on a panel STR draws on, a song change reaches the
// panel and the speaker is sent nothing, so it never re-buffers.
func TestStreamTitleGoesToThePanelWithoutTouchingTheStream(t *testing.T) {
	s, fp, actions := newTrackServer(t, true)
	s.HandleStreamTitle("Queen - Under Pressure")
	s.HandleStreamTitle("Queen - Bohemian Rhapsody")
	shown, _ := fp.snapshot()
	want := []oled.TrackText{
		{Station: "Radio Bob", Artist: "Queen", Title: "Under Pressure"},
		{Station: "Radio Bob", Artist: "Queen", Title: "Bohemian Rhapsody"},
	}
	if len(shown) != 2 || shown[0] != want[0] || shown[1] != want[1] {
		t.Fatalf("panel got %+v, want %+v (no rate limit: a change costs no audio)", shown, want)
	}
	if a := actions(); len(a) != 0 {
		t.Fatalf("the speaker was sent %v; the panel path must never re-send the stream", a)
	}
}

// Without a panel STR can draw on, the old path stays exactly as it was.
func TestStreamTitleWithoutPanelKeepsTheRePush(t *testing.T) {
	s, fp, actions := newTrackServer(t, false)
	s.HandleStreamTitle("Queen - Under Pressure")
	if shown, _ := fp.snapshot(); len(shown) != 0 {
		t.Fatalf("panel used on a speaker without one: %+v", shown)
	}
	if a := actions(); len(a) == 0 || a[0] != "SetAVTransportURI" {
		t.Fatalf("speaker got %v, want the metadata re-push", a)
	}
}

func TestStreamTitleSettingOffLeavesThePanelAlone(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	if err := writeFlagFile(s.displayTrackPath, "0"); err != nil {
		t.Fatal(err)
	}
	s.HandleStreamTitle("Queen - Under Pressure")
	if shown, _ := fp.snapshot(); len(shown) != 0 {
		t.Fatalf("setting off, panel got %+v", shown)
	}
}

func TestPanelTrackTextModes(t *testing.T) {
	cases := []struct {
		mode, in string
		want     oled.TrackText
	}{
		{"both", "Queen - Under Pressure", oled.TrackText{Station: "Radio Bob", Artist: "Queen", Title: "Under Pressure"}},
		{"title", "Queen - Under Pressure", oled.TrackText{Station: "Radio Bob", Title: "Under Pressure"}},
		{"artist", "Queen - Under Pressure", oled.TrackText{Station: "Radio Bob", Title: "Queen"}},
		// no separator: the whole text, whatever the mode
		{"both", "Morning Show", oled.TrackText{Station: "Radio Bob", Title: "Morning Show"}},
		{"artist", "Morning Show", oled.TrackText{Station: "Radio Bob", Title: "Morning Show"}},
		{"title", "Morning Show", oled.TrackText{Station: "Radio Bob", Title: "Morning Show"}},
		// 1LIVE, 2026-10-20: the slash in the artist name is not the separator
		{"both", "Axwell / Ingrosso - More Than You Know", oled.TrackText{Station: "Radio Bob", Artist: "Axwell / Ingrosso", Title: "More Than You Know"}},
		{"both", `Axwell /\ Ingrosso - More Than You Know`, oled.TrackText{Station: "Radio Bob", Artist: `Axwell /\ Ingrosso`, Title: "More Than You Know"}},
	}
	for _, c := range cases {
		s, _, _ := newTrackServer(t, true)
		if err := writeFlagFile(modePathFor(s.displayTrackPath), c.mode); err != nil {
			t.Fatal(err)
		}
		s.panelRadioTitle(c.in)
		if got, _ := s.panelText(); got != c.want {
			t.Errorf("mode %s, %q: got %+v, want %+v", c.mode, c.in, got, c.want)
		}
	}
}

// A placeholder StreamTitle is no song (#1305): the station name fills the big
// title area instead, a song before it is cleared, and neither Recently played
// nor the remembered live title keep it.
func TestPlaceholderStreamTitleShowsTheStationName(t *testing.T) {
	for _, in := range []string{"Now playing info goes here", "Unknown - Unknown", " - ", "radio bob"} {
		s, fp, actions := newTrackServer(t, true)
		s.HandleStreamTitle("Queen - Under Pressure")
		s.HandleStreamTitle(in)
		shown, _ := fp.snapshot()
		if want := (oled.TrackText{Title: "Radio Bob"}); len(shown) != 2 || shown[1] != want {
			t.Errorf("%q: panel got %+v, want the station name alone last", in, shown)
		}
		s.play.mu.Lock()
		last := s.play.lastICYTitle
		s.play.mu.Unlock()
		if last != "" {
			t.Errorf("%q: lastICYTitle = %q, want it forgotten", in, last)
		}
		if a := actions(); len(a) != 0 {
			t.Errorf("%q: the speaker was sent %v", in, a)
		}
	}
}

// A new stream replaces the old track with its own name until its first
// song; the same stream pushed again (a recovery) keeps the track, because
// its title is not reported again.
func TestNewStreamShowsItsNameUntilTheFirstSong(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.HandleStreamTitle("Queen - Under Pressure")
	s.setLastPlay("http://192.0.2.1:8888/stream/1", "Radio Bob", "", "audio/mpeg")
	if shown, _ := fp.snapshot(); len(shown) != 1 {
		t.Fatalf("same stream redrew the panel: %+v", shown)
	}
	s.setLastPlay("http://192.0.2.1:8888/stream/2", "Other", "", "audio/mpeg")
	shown, cleared := fp.snapshot()
	if len(cleared) != 0 || len(shown) != 2 || shown[1] != (oled.TrackText{Title: "Other"}) {
		t.Fatalf("new stream: shown %+v cleared %v, want the station name alone", shown, cleared)
	}
	s.HandleStreamEnded()
	if _, cleared := fp.snapshot(); len(cleared) != 1 || cleared[0] != "stream ended" {
		t.Fatalf("cleared %v, want the stream-ended clear", cleared)
	}
	// ended stays off, even when a setting redraws
	s.refreshTrackPanel()
	if shown, _ := fp.snapshot(); len(shown) != 2 {
		t.Fatalf("an ended stream came back: %+v", shown)
	}
	// until its title arrives again (the speaker reconnected)
	s.HandleStreamTitle("Queen - Under Pressure")
	if shown, _ := fp.snapshot(); len(shown) != 3 || shown[2].Title != "Under Pressure" {
		t.Fatalf("reconnect: %+v", shown)
	}
}

// The four combinations of the two settings.
func TestPanelTrackAndClockCombinations(t *testing.T) {
	cases := []struct {
		track, clock bool
		want         oled.TrackText
		show         bool
	}{
		{true, false, oled.TrackText{Station: "Radio Bob", Artist: "Queen", Title: "Under Pressure"}, true},
		{true, true, oled.TrackText{Station: "Radio Bob", Artist: "Queen", Title: "Under Pressure", Clock: true, Hour12: true}, true},
		{false, true, oled.TrackText{Station: "Radio Bob", Clock: true, Hour12: true}, true},
		{false, false, oled.TrackText{}, false},
	}
	for _, c := range cases {
		s, _, _ := newTrackServer(t, true)
		s.clockRead = func() (speakerClockSetting, bool) { return speakerClockSetting{hour12: true}, true }
		setFlag(t, s.displayTrackPath, c.track)
		setFlag(t, clockPathFor(s.displayTrackPath), c.clock)
		s.panelRadioTitle("Queen - Under Pressure")
		got, ok := s.panelText()
		if ok != c.show || got != c.want {
			t.Errorf("track=%v clock=%v: got %+v %v, want %+v %v", c.track, c.clock, got, ok, c.want, c.show)
		}
	}
}

func setFlag(t *testing.T, path string, on bool) {
	t.Helper()
	v := "0"
	if on {
		v = "1"
	}
	if err := writeFlagFile(path, v); err != nil {
		t.Fatal(err)
	}
}

// Spotify: its songs come from the engine, a radio title arriving late from
// the stream before is dropped, and the radio proxy ending behind it does not
// take Spotify's screen away.
func TestPanelSpotify(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.HandleStreamTitle("Queen - Under Pressure")
	s.PanelSpotifyTrack("Flowers", "Miley Cyrus", "") // engine song while radio plays: kept, not shown
	if shown, _ := fp.snapshot(); len(shown) != 1 {
		t.Fatalf("Spotify song shown over the radio: %+v", shown)
	}
	s.PanelSpotifyActive()
	want := oled.TrackText{Station: "Spotify", Artist: "Miley Cyrus", Title: "Flowers"}
	if shown, _ := fp.snapshot(); len(shown) != 2 || shown[1] != want {
		t.Fatalf("Spotify activation: %+v", shown)
	}
	s.HandleStreamTitle("Queen - Bohemian Rhapsody")
	s.HandleStreamEnded()
	if shown, cleared := fp.snapshot(); len(shown) != 2 || len(cleared) != 0 {
		t.Fatalf("radio leftovers reached Spotify's screen: shown %+v cleared %v", shown, cleared)
	}
	s.PanelSpotifyTrack("Espresso", "Sabrina Carpenter", "")
	if shown, _ := fp.snapshot(); len(shown) != 3 || shown[2].Title != "Espresso" {
		t.Fatalf("next Spotify song: %+v", shown)
	}
	// a Spotify preset from STR names the preset until the first song
	s.setLastPlay("http://192.0.2.1:8888/spotify/slot/5.ogg", "Test Playlist", "", "audio/ogg")
	if shown, _ := fp.snapshot(); shown[len(shown)-1] != (oled.TrackText{Title: "Test Playlist"}) {
		t.Fatalf("Spotify preset: %+v", shown[len(shown)-1])
	}
}

func TestPanelLibrary(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.panelLibraryTrack("Best of 80s", "a-ha", "Take On Me")
	want := oled.TrackText{Station: "Best of 80s", Artist: "a-ha", Title: "Take On Me"}
	if shown, _ := fp.snapshot(); len(shown) != 1 || shown[0] != want {
		t.Fatalf("library: %+v", shown)
	}
	s.HandleStreamEnded()
	if _, cleared := fp.snapshot(); len(cleared) != 0 {
		t.Fatalf("radio end cleared the library screen: %v", cleared)
	}
}

func TestParseClockDisplayFormat(t *testing.T) {
	for _, c := range []struct {
		body    string
		h12, ok bool
	}{
		{`<?xml version="1.0" encoding="UTF-8" ?><clockDisplay><clockConfig timezoneInfo="Europe/Berlin" userEnable="true" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, false, true},
		{`<clockDisplay><clockConfig timeFormat="TIME_FORMAT_12HOUR_ID" /></clockDisplay>`, true, true},
		{`<clockDisplay/>`, false, false},
		{`garbage`, false, false},
	} {
		if got, ok := parseClockDisplay([]byte(c.body)); got.hour12 != c.h12 || ok != c.ok {
			t.Errorf("%s: %v %v", c.body, got.hour12, ok)
		}
	}
}

// The zone the track screen's time is drawn in is the one the speaker's own
// standby clock shows (the Vancouver report: the standby clock said 4:06 PM,
// STR's track screen 11:06 PM, the agent's UTC).
func TestParseClockDisplayZone(t *testing.T) {
	at := time.Date(2026, 12, 10, 0, 6, 0, 0, time.UTC) // 4:06 PM on the 9th in UTC-8, 5:06 PM in UTC-7
	wall := func(body string) (string, bool) {
		c, ok := parseClockDisplay([]byte(body))
		if !ok {
			return "", false
		}
		if c.zone.Loc == nil {
			return "local", true
		}
		return c.zone.Wall(at).Format("15:04"), true
	}
	for _, c := range []struct {
		name, body, want string
	}{
		// STR's standby clock keeper's stand-in for Vancouver's permanent UTC-7
		{"NOT_SET with an offset", `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="true" userOffsetMinute="-420" timeFormat="TIME_FORMAT_12HOUR_ID" brightnessLevel="70" /></clockDisplay>`, "17:06"},
		{"NOT_SET with an offset, clock off", `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="false" userOffsetMinute="-420" timeFormat="TIME_FORMAT_12HOUR_ID" /></clockDisplay>`, "17:06"},
		{"NOT_SET, UTC on purpose", `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="true" userOffsetMinute="0" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "00:06"},
		{"a half-hour offset", `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="true" userOffsetMinute="330" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "05:36"},
		{"a real zone", `<clockDisplay><clockConfig timezoneInfo="Europe/Berlin" userEnable="true" userOffsetMinute="0" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "01:06"},
		{"a real zone with daylight saving", `<clockDisplay><clockConfig timezoneInfo="America/New_York" userEnable="true" userOffsetMinute="0" timeFormat="TIME_FORMAT_12HOUR_ID" /></clockDisplay>`, "19:06"},
		// the firmware adds the offset on top of a named zone (live 2026-06-01)
		{"a real zone plus an offset", `<clockDisplay><clockConfig timezoneInfo="Europe/Berlin" userEnable="true" userOffsetMinute="120" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "03:06"},
		{"the out-of-box state", `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="false" userOffsetMinute="0" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "local"},
		{"an unknown zone", `<clockDisplay><clockConfig timezoneInfo="Mars/Olympus_Mons" userEnable="true" userOffsetMinute="0" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "local"},
		{"a garbage offset", `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="true" userOffsetMinute="soon" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "local"},
		{"an implausible offset", `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="true" userOffsetMinute="9000" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "local"},
		{"no zone attributes", `<clockDisplay><clockConfig userEnable="true" timeFormat="TIME_FORMAT_24HOUR_ID" /></clockDisplay>`, "local"},
	} {
		got, ok := wall(c.body)
		if !ok || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, ok, c.want)
		}
	}
	if _, ok := parseClockDisplay([]byte(`garbage`)); ok {
		t.Error("garbage parsed")
	}
}

// The zone reaches the panel with the clock, on STR's own sources and on the
// speaker's inputs.
func TestPanelClockCarriesTheSpeakerZone(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	body := `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="true" userOffsetMinute="-420" timeFormat="TIME_FORMAT_12HOUR_ID" /></clockDisplay>`
	s.clockRead = func() (speakerClockSetting, bool) { return parseClockDisplay([]byte(body)) }
	setFlag(t, s.displayTrackPath, true)
	setFlag(t, clockPathFor(s.displayTrackPath), true)
	s.panelRadioTitle("Queen - Under Pressure")
	got, ok := s.panelText()
	if !ok || !got.Clock || !got.Hour12 || got.Zone.Loc == nil {
		t.Fatalf("panel text without the speaker's zone: %+v %v", got, ok)
	}
	at := time.Date(2026, 12, 11, 0, 6, 0, 0, time.UTC)
	if w := got.Zone.Wall(at).Format("3:04 PM"); w != "5:06 PM" {
		t.Fatalf("wall time %s, want 5:06 PM", w)
	}
	if _, in := s.inputPanelText("AUX", "AUX"); in.Zone != got.Zone {
		t.Fatalf("input screen zone %+v, want %+v", in.Zone, got.Zone)
	}
}

// A failed read is retried after a pause, not on every draw; a known setting
// is kept, and an unchanged re-read keeps the same zone.
func TestSpeakerClockReadsOnce(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	reads := 0
	s.clockRead = func() (speakerClockSetting, bool) { reads++; return speakerClockSetting{}, false }
	s.speakerClock()
	s.speakerClock()
	if reads != 1 {
		t.Fatalf("failed read retried at once: %d reads", reads)
	}
	body := `<clockDisplay><clockConfig timezoneInfo="NOT_SET" userEnable="true" userOffsetMinute="-420" timeFormat="TIME_FORMAT_12HOUR_ID" /></clockDisplay>`
	s.clockRead = func() (speakerClockSetting, bool) { reads++; return parseClockDisplay([]byte(body)) }
	s.forgetSpeakerClock()
	first, second := s.speakerClock(), s.speakerClock()
	if !first.hour12 || !second.hour12 || reads != 2 {
		t.Fatalf("reads %d", reads)
	}
	// an hour on, the setting is read again; the same zone stays the same value
	s.clockMu.Lock()
	s.clockAt = s.clockAt.Add(-clockReread)
	s.clockTried = s.clockAt
	s.clockMu.Unlock()
	third := s.speakerClock()
	if reads != 3 || third.zone != first.zone {
		t.Fatalf("re-read: reads %d, zone %+v vs %+v", reads, third.zone, first.zone)
	}
}
func TestDisplayClockEndpoint(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.clockRead = func() (speakerClockSetting, bool) { return speakerClockSetting{}, true }
	s.playStateDetailFn = func() (bool, bool, bool) { return false, true, false }
	s.HandleStreamTitle("Queen - Under Pressure")
	call := func(method, body string) map[string]any {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/box/display-clock", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		s.handleDisplayClock(rr, req)
		var got map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &got)
		return got
	}
	if got := call(http.MethodGet, ""); got["supported"] != true || got["enabled"] != false {
		t.Fatalf("GET %v", got)
	}
	call(http.MethodPost, `{"enabled":true}`)
	waitUntil(t, func() bool { shown, _ := fp.snapshot(); return len(shown) == 2 })
	if shown, _ := fp.snapshot(); !shown[1].Clock || shown[1].Title != "Under Pressure" {
		t.Fatalf("clock on: %+v", shown[1])
	}
	// the track off with the clock on keeps the panel, now with the clock alone
	setFlag(t, s.displayTrackPath, false)
	s.applyPanelSetting()
	waitUntil(t, func() bool { shown, _ := fp.snapshot(); return len(shown) == 3 })
	if shown, _ := fp.snapshot(); shown[2] != (oled.TrackText{Station: "Radio Bob", Clock: true}) {
		t.Fatalf("clock alone: %+v", shown[2])
	}
	// both off hands the panel back
	call(http.MethodPost, `{"enabled":false}`)
	waitUntil(t, func() bool { _, cleared := fp.snapshot(); return len(cleared) == 1 })
	if got := call(http.MethodGet, ""); got["enabled"] != false {
		t.Fatalf("GET after off %v", got)
	}
}

// A broken or missing body on the two display toggles is refused: it used to
// decode to enabled=false and switch the setting off behind the user's back.
func TestDisplayTogglesRejectABrokenBody(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	setFlag(t, s.displayTrackPath, true)
	setFlag(t, clockPathFor(s.displayTrackPath), true)
	for _, c := range []struct {
		path string
		fn   func(http.ResponseWriter, *http.Request)
	}{
		{"/api/box/display-track", s.handleDisplayTrack},
		{"/api/box/display-clock", s.handleDisplayClock},
	} {
		for _, body := range []string{`{"enabled":`, `enabled=false`, ``} {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(body))
			req.RemoteAddr = "127.0.0.1:1234"
			c.fn(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("%s with body %q: %d, want 400", c.path, body, rr.Code)
			}
		}
	}
	if !s.displayTrackEnabled() || !s.displayClockEnabled() {
		t.Fatalf("a refused post changed a setting: track %v clock %v", s.displayTrackEnabled(), s.displayClockEnabled())
	}
}

func TestClearIsANoOpWithoutPanel(t *testing.T) {
	s, fp, _ := newTrackServer(t, false)
	s.HandleStreamEnded()
	s.ClearTrackPanel("source AUX")
	if _, cleared := fp.snapshot(); len(cleared) != 0 {
		t.Fatalf("cleared %v on a speaker without a panel", cleared)
	}
}

func TestDisplayTrackEndpointOnPanel(t *testing.T) {
	s, fp, actions := newTrackServer(t, true)
	s.playStateDetailFn = func() (bool, bool, bool) { return false, true, false }
	// the song is known while the setting is off
	setFlag(t, s.displayTrackPath, false)
	s.HandleStreamTitle("Queen - Under Pressure")

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/box/display-track", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	s.handleDisplayTrack(rr, req)
	var got map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["onPanel"] != true {
		t.Fatalf("GET = %v, want onPanel true", got)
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
	// switching it on shows the current song at once
	post(`{"enabled":true,"mode":"title"}`)
	waitUntil(t, func() bool { shown, _ := fp.snapshot(); return len(shown) == 1 })
	if shown, _ := fp.snapshot(); shown[0].Title != "Under Pressure" || shown[0].Artist != "" {
		t.Fatalf("shown %+v", shown[0])
	}
	// switching it off clears the panel, and neither touched the stream
	post(`{"enabled":false}`)
	// (the title that arrived with the setting off already let it go once)
	waitUntil(t, func() bool { _, cleared := fp.snapshot(); return len(cleared) == 2 })
	if _, cleared := fp.snapshot(); cleared[1] != "setting off" {
		t.Fatalf("cleared %v", cleared)
	}
	if a := actions(); len(a) != 0 {
		t.Fatalf("the speaker was sent %v", a)
	}
}

// The Wave's front is a segment display (#1305): the firmware reports a panel
// and a display, but neither STR's track screen nor a re-pushed title ever
// shows. The setting is not offered there, and a title is never re-pushed
// (it would only gap the audio).
func TestDisplayTrackNotOfferedOnWave(t *testing.T) {
	s, _, actions := newTrackServer(t, false)
	s.SetBoxNameFn(func() (string, string) { return "Kitchen", "Wave SoundTouch music system IV" })

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/box/display-track", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	s.handleDisplayTrack(rr, req)
	var got map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["supported"] != false || got["onPanel"] != false {
		t.Fatalf("GET on a Wave = %v, want supported and onPanel false", got)
	}

	s.setDisplayText("Queen - Under Pressure")
	if a := actions(); len(a) != 0 {
		t.Fatalf("a title was re-pushed to a Wave: %v", a)
	}

	// the same server as an ST20 without the panel path does re-push
	s.SetBoxNameFn(func() (string, string) { return "Kitchen", "SoundTouch 20" })
	s.setDisplayText("Queen - Under Pressure")
	if a := actions(); len(a) == 0 {
		t.Fatal("control: an ST20 should have re-pushed the title")
	}
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The clock setting on Bluetooth and AUX: the clock with the input's name on
// top instead of the firmware's picture; a firmware service or standby is
// left alone; back on STR's source the normal screen returns.
func TestPanelClockOnSpeakerInputs(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.clockRead = func() (speakerClockSetting, bool) { return speakerClockSetting{}, true }
	setFlag(t, clockPathFor(s.displayTrackPath), true)
	s.panelRadioTitle("Queen - Under Pressure")
	shownBefore, _ := fp.snapshot()

	s.PanelSourceChanged("BLUETOOTH")
	waitUntil(t, func() bool { return len(fp.inputSnapshot()) == 1 })
	want := inputClock{"BLUETOOTH", oled.TrackText{Station: "Bluetooth", Clock: true}}
	if got := fp.inputSnapshot()[0]; got != want {
		t.Fatalf("bluetooth: %+v, want %+v", got, want)
	}
	s.PanelSourceChanged("AUX")
	waitUntil(t, func() bool { return len(fp.inputSnapshot()) == 2 })
	if got := fp.inputSnapshot()[1]; got.source != "AUX" || got.t.Station != "AUX" || !got.t.Clock {
		t.Fatalf("aux: %+v", got)
	}
	// a title from the radio stream still running behind AUX redraws the
	// input clock, never the track
	s.panelRadioTitle("Queen - Bohemian Rhapsody")
	if shown, _ := fp.snapshot(); len(shown) != len(shownBefore) {
		t.Fatalf("a radio title reached the panel on AUX: %+v", shown)
	}
	// the radio stream ending behind AUX does not take the clock away
	s.HandleStreamEnded()
	if _, cleared := fp.snapshot(); len(cleared) != 0 {
		t.Fatalf("stream end cleared the input clock: %v", cleared)
	}

	// firmware services and standby: nothing put up by the source change
	n := len(fp.inputSnapshot())
	for _, src := range []string{"TUNEIN", "SPOTIFY", "AMAZON", "AIRPLAY", "PRODUCT", "LOCAL", "STANDBY"} {
		s.PanelSourceChanged(src)
	}
	time.Sleep(50 * time.Millisecond)
	if got := fp.inputSnapshot(); len(got) != n {
		t.Fatalf("input clock on a firmware source: %+v", got[n:])
	}

	// back on STR's source: the normal track screen
	s.PanelSourceChanged("UPNP")
	s.panelRadioTitle("Queen - Somebody to Love")
	shown, _ := fp.snapshot()
	if last := shown[len(shown)-1]; last.Title != "Somebody to Love" || last.Station != "Radio Bob" {
		t.Fatalf("back on STR: %+v", last)
	}
	if got := fp.inputSnapshot(); len(got) != n {
		t.Fatalf("input clock after the return: %+v", got[n:])
	}
}

// With the clock off, Bluetooth and AUX keep the firmware's picture: the
// source change itself does nothing here (the panel side already let go on
// the switch), the track setting alone does not reach them. The clock
// switched on there shows at once; switched off it ends the input clock for
// that input only, never with a plain Clear.
func TestPanelInputsWithClockOff(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	setFlag(t, clockPathFor(s.displayTrackPath), false)
	s.panelRadioTitle("Queen - Under Pressure")
	shownBefore, clearedBefore := fp.snapshot()
	s.PanelSourceChanged("BLUETOOTH")
	time.Sleep(50 * time.Millisecond)
	shown, cleared := fp.snapshot()
	if len(fp.inputSnapshot())+len(fp.inputClearSnapshot()) != 0 || len(shown) != len(shownBefore) || len(cleared) != len(clearedBefore) {
		t.Fatalf("clock off, a switch to Bluetooth touched the panel: inputs %+v input clears %v shown %+v cleared %v",
			fp.inputSnapshot(), fp.inputClearSnapshot(), shown, cleared)
	}
	setFlag(t, clockPathFor(s.displayTrackPath), true)
	s.applyPanelSetting()
	waitUntil(t, func() bool { return len(fp.inputSnapshot()) == 1 })
	setFlag(t, clockPathFor(s.displayTrackPath), false)
	s.applyPanelSetting()
	waitUntil(t, func() bool { return len(fp.inputClearSnapshot()) == 1 })
	if got := fp.inputClearSnapshot()[0]; got != "BLUETOOTH" {
		t.Fatalf("input clock cleared for %q, want BLUETOOTH", got)
	}
	if _, c := fp.snapshot(); len(c) != len(clearedBefore) {
		t.Fatalf("the input branch cleared the whole panel: %v", c)
	}
}

// Clock off, a quick Bluetooth and back (a preset recalled right after
// picking Bluetooth, or a flap): the radio screen that came back must stay.
// It used to be wiped by the Bluetooth refresh still running behind it.
func TestPanelQuickInputFlapKeepsTheRadioScreen(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	setFlag(t, clockPathFor(s.displayTrackPath), false)
	s.panelRadioTitle("Queen - Under Pressure")
	_, clearedBefore := fp.snapshot()
	s.PanelSourceChanged("BLUETOOTH")
	s.PanelSourceChanged("UPNP")
	s.RefreshTrackPanel()
	time.Sleep(50 * time.Millisecond)
	shown, cleared := fp.snapshot()
	if len(cleared) != len(clearedBefore) || len(fp.inputClearSnapshot()) != 0 {
		t.Fatalf("the radio screen was cleared after the flap: cleared %v input clears %v", cleared, fp.inputClearSnapshot())
	}
	if last := shown[len(shown)-1]; last.Title != "Under Pressure" || last.Station != "Radio Bob" {
		t.Fatalf("last screen %+v, want the radio track", last)
	}
}

// A speaker without a panel STR draws on is not touched.
func TestPanelInputsWithoutPanel(t *testing.T) {
	s, fp, _ := newTrackServer(t, false)
	setFlag(t, clockPathFor(s.displayTrackPath), true)
	s.PanelSourceChanged("AUX")
	time.Sleep(30 * time.Millisecond)
	if shown, cleared := fp.snapshot(); len(shown)+len(cleared)+len(fp.inputSnapshot()) != 0 {
		t.Fatalf("panel touched without a panel: %+v %v", shown, cleared)
	}
}

// A speaker without a display (an ST10) is not offered the setting while it
// is off; one switched on there stays offered so it can be switched off.
func TestDisplayTrackNotOfferedWithoutADisplay(t *testing.T) {
	s, _, _ := newTrackServer(t, false)
	s.displayMsg.hasDisplayFn = func() (bool, bool) { return false, true }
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
	if got := get(); got["supported"] != true {
		t.Fatalf("switched on without a display: %v, want it still offered", got)
	}
	if err := writeFlagFile(s.displayTrackPath, "0"); err != nil {
		t.Fatal(err)
	}
	if got := get(); got["supported"] != false {
		t.Fatalf("off without a display: %v, want not offered", got)
	}
	s.displayMsg.hasDisplayFn = func() (bool, bool) { return true, true }
	if got := get(); got["supported"] != true {
		t.Fatalf("off with a display: %v, want offered", got)
	}
}

// The panel screen is the default where STR draws on the panel: a speaker
// never set shows track and clock, a speaker without such a panel keeps both
// off (there a title costs an audio gap), and a user's "off" stays off.
func TestDisplayDefaultsOnWhereSTRDrawsThePanel(t *testing.T) {
	for _, panel := range []bool{true, false} {
		s := &Server{
			logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
			displayTrackPath: filepath.Join(t.TempDir(), "display-track-on-box"),
			trackPanel:       &fakeTrackPanel{supported: panel},
		}
		if got := s.displayTrackEnabled(); got != panel {
			t.Fatalf("panel=%v: track default %v, want %v", panel, got, panel)
		}
		if got := s.displayClockEnabled(); got != panel {
			t.Fatalf("panel=%v: clock default %v, want %v", panel, got, panel)
		}
		if err := writeFlagFile(s.displayTrackPath, "0"); err != nil {
			t.Fatal(err)
		}
		if err := writeFlagFile(clockPathFor(s.displayTrackPath), "0"); err != nil {
			t.Fatal(err)
		}
		if s.displayTrackEnabled() || s.displayClockEnabled() {
			t.Fatalf("panel=%v: a stored off was overridden by the default", panel)
		}
	}
}

// The same station played again after its stream ended (the speaker was
// switched off and back on to the same preset) shows its name and the song
// still known at once. The stream proxy reports a title only when it changes,
// so waiting for it meant a dark panel until the next song (live Portable,
// 2026-11-02).
func TestSameStationAgainAfterItEndedComesBack(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.HandleStreamTitle("Queen - Under Pressure")
	s.HandleStreamEnded()
	s.setLastPlay("http://192.0.2.1:8888/stream/1", "Radio Bob", "", "audio/mpeg")
	shown, _ := fp.snapshot()
	want := oled.TrackText{Station: "Radio Bob", Artist: "Queen", Title: "Under Pressure"}
	if len(shown) != 2 || shown[1] != want {
		t.Fatalf("panel got %+v, want %+v last", shown, want)
	}
}

// After an agent restart the record of the last station comes back from NAND,
// and playing that station again is not a new stream. The panel knew nothing
// yet and stayed dark until the first song title (live ST20, 2026-11-02): it
// now shows the station's name at once.
func TestSameStationAfterRestartShowsItsName(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.setLastPlay("http://192.0.2.1:8888/stream/1", "Radio Bob", "", "audio/mpeg")
	shown, _ := fp.snapshot()
	if len(shown) != 1 || shown[0] != (oled.TrackText{Title: "Radio Bob"}) {
		t.Fatalf("panel got %+v, want the station name", shown)
	}
	// once it shows, the same stream pushed again keeps the screen as it is
	s.HandleStreamTitle("Queen - Under Pressure")
	s.setLastPlay("http://192.0.2.1:8888/stream/1", "Radio Bob", "", "audio/mpeg")
	if shown, _ := fp.snapshot(); len(shown) != 2 {
		t.Fatalf("a re-push of a playing stream redrew the panel: %+v", shown)
	}
}
