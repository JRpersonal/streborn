package webui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// The bus sequence of #2591 (CineMate 120, 2026-12-17): the television
// switches the console on, STR's radio takes over, Stop is pressed. The input
// STR took over is the one handed back; anything the listener does in
// between makes it forget.
func TestConsoleInputRemembersWhatSTRTookOver(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 8, 25, 46, 0, time.UTC)
	cases := []struct {
		name  string
		steps [][3]string // from, fromAccount, to
		want  string      // source/account handed back, "" for none
	}{
		{"television, then STR's radio", [][3]string{
			{"STANDBY", "", "LOCAL"}, {"LOCAL", "", "LOCAL_INTERNET_RADIO"},
		}, "LOCAL/"},
		{"television, then STR's stream", [][3]string{
			{"STANDBY", "", "LOCAL"}, {"LOCAL", "", "UPNP"},
		}, "LOCAL/"},
		{"STR moves between its own sources", [][3]string{
			{"LOCAL", "", "UPNP"}, {"UPNP", "", "INVALID_SOURCE"}, {"INVALID_SOURCE", "", "LOCAL_INTERNET_RADIO"}, {"LOCAL_INTERNET_RADIO", "", "UPNP"},
		}, "LOCAL/"},
		{"by way of a moment without a source", [][3]string{
			{"LOCAL", "", "INVALID_SOURCE"}, {"INVALID_SOURCE", "", "UPNP"},
		}, "LOCAL/"},
		{"a soundbar socket keeps its account", [][3]string{
			{"PRODUCT", "HDMI_1", "UPNP"},
		}, "PRODUCT/HDMI_1"},
		{"switched off in between", [][3]string{
			{"LOCAL", "", "LOCAL_INTERNET_RADIO"}, {"LOCAL_INTERNET_RADIO", "", "STANDBY"}, {"STANDBY", "", "LOCAL_INTERNET_RADIO"},
		}, ""},
		{"the listener picked Bluetooth", [][3]string{
			{"LOCAL", "", "UPNP"}, {"UPNP", "", "BLUETOOTH"},
		}, ""},
		{"back on the television by itself", [][3]string{
			{"LOCAL", "", "UPNP"}, {"UPNP", "", "LOCAL"},
		}, ""},
		{"STR started from Bluetooth, not from an input", [][3]string{
			{"BLUETOOTH", "", "UPNP"},
		}, ""},
		{"STR started from standby", [][3]string{
			{"STANDBY", "", "LOCAL_INTERNET_RADIO"},
		}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c consoleInputState
			at := t0
			for _, st := range tc.steps {
				c.note(st[0], st[1], st[2], at)
				at = at.Add(time.Second)
			}
			in, ok := c.take(at)
			got := ""
			if ok {
				got = in.source + "/" + in.account
			}
			if got != tc.want {
				t.Fatalf("handed back %q, want %q", got, tc.want)
			}
			if _, again := c.take(at); again {
				t.Fatal("the input is handed back once, not on every Stop")
			}
		})
	}
}

// A takeover too far back is not handed back: the television went off long
// ago, or the speaker would have reported a standby.
func TestConsoleInputExpires(t *testing.T) {
	var c consoleInputState
	t0 := time.Date(2026, 12, 17, 8, 25, 46, 0, time.UTC)
	c.note("LOCAL", "", "LOCAL_INTERNET_RADIO", t0)
	if _, ok := c.take(t0.Add(consoleInputBackTTL + time.Minute)); ok {
		t.Fatal("a takeover older than the TTL was handed back")
	}
	c.note("LOCAL", "", "LOCAL_INTERNET_RADIO", t0)
	c.forget()
	if _, ok := c.take(t0); ok {
		t.Fatal("forget did not forget")
	}
}

// fakeConsole is a speaker for the Stop hand-back: what it reports, what it
// was asked to select and which keys were pressed.
type fakeConsole struct {
	mu       sync.Mutex
	source   string
	selected []string
	keys     []string
	// takesSelect: /select of the input switches the speaker; refuses:
	// /select answers an error; takesKey: the AUX key switches it.
	takesSelect, refuses, takesKey bool
	// blip: the AUX key gives LOCAL for this many reads only, then
	// INVALID_SOURCE, the CineMate 120 of #2591 (2026-12-19).
	blip, blipLeft int
}

func (f *fakeConsole) read(context.Context) (*boxapi.NowPlaying, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	src := f.source
	if f.blip > 0 && src == "LOCAL" {
		if f.blipLeft <= 0 {
			f.source = "INVALID_SOURCE"
		}
		f.blipLeft--
	}
	return boxapi.ParseNowPlaying([]byte(nowPlayingXML(src, "STOP_STATE", "", ""))), nil
}

func (f *fakeConsole) sel(_ context.Context, item string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.selected = append(f.selected, item)
	if f.refuses {
		return errors.New("box /select: 1005 UNKNOWN_SOURCE_ERROR")
	}
	if f.takesSelect {
		f.source = attrOf(item, "source")
	}
	return nil
}

func (f *fakeConsole) key(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	if (f.takesKey || f.blip > 0) && key == "AUX_INPUT" {
		f.source = "LOCAL"
		f.blipLeft = f.blip
	}
	return nil
}

func attrOf(s, attr string) string {
	_, rest, ok := strings.Cut(s, attr+`="`)
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, `"`)
	return v
}

func consoleTestServer(f *fakeConsole) (*Server, *bytes.Buffer) {
	var logs bytes.Buffer
	s := &Server{logger: slog.New(slog.NewTextHandler(&logs, nil))}
	s.boxNowReadFn = f.read
	s.consoleIn.selectFn = f.sel
	s.consoleIn.keyFn = f.key
	s.consoleIn.verifyEvery = time.Millisecond
	s.consoleIn.verifyFor = 20 * time.Millisecond
	s.consoleIn.holdFor = 20 * time.Millisecond
	if f.blip > 0 {
		// The moment of LOCAL ends by the count of reads, not by the clock: on
		// a busy machine a single read can take 20 ms, and the hold would be
		// over before the speaker shows INVALID_SOURCE.
		s.consoleIn.holdFor = 10 * time.Second
	}
	return s, &logs
}

func TestStopHandsTheTelevisionBack(t *testing.T) {
	f := &fakeConsole{source: "LOCAL_INTERNET_RADIO", takesSelect: true}
	s, logs := consoleTestServer(f)
	s.returnToConsoleInput(consoleInput{source: "LOCAL", at: time.Now()})
	if len(f.selected) != 1 || f.selected[0] != `<ContentItem source="LOCAL"></ContentItem>` {
		t.Fatalf("selected %q, want the CineMate's own LOCAL form", f.selected)
	}
	if len(f.keys) != 0 {
		t.Fatalf("no key is needed when /select took it: %q", f.keys)
	}
	if got := strings.Count(logs.String(), "put the speaker back on the input it was on before STR played"); got != 1 {
		t.Fatalf("want exactly one INFO line, got %d:\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), "reached=true") || !strings.Contains(logs.String(), "via=select") {
		t.Fatalf("the line must say how and whether it got there:\n%s", logs.String())
	}
}

func TestStopFallsBackToTheAuxKeyForLocal(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    *fakeConsole
	}{
		{"select refused", &fakeConsole{source: "LOCAL_INTERNET_RADIO", refuses: true, takesKey: true}},
		{"select accepted but nothing happened", &fakeConsole{source: "UPNP", takesKey: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, logs := consoleTestServer(tc.f)
			s.returnToConsoleInput(consoleInput{source: "LOCAL", at: time.Now()})
			if len(tc.f.keys) != 1 || tc.f.keys[0] != "AUX_INPUT" {
				t.Fatalf("keys %q, want the AUX key once", tc.f.keys)
			}
			if !strings.Contains(logs.String(), "reached=true") || !strings.Contains(logs.String(), "AUX key") {
				t.Fatalf("the line must name the key:\n%s", logs.String())
			}
		})
	}
}

// The v1.20.1 diagnostic of #2591: the AUX key gave the CineMate 120's
// adapter a LOCAL of 16 ms to 2 s, then INVALID_SOURCE. That moment is not the
// switch: Stop reports it as not reached, says so once, and never presses the
// key again in this agent run.
func TestStopDoesNotCountAMomentOfLocalAndStopsTrying(t *testing.T) {
	f := &fakeConsole{source: "LOCAL_INTERNET_RADIO", refuses: true, blip: 1}
	s, logs := consoleTestServer(f)
	s.returnToConsoleInput(consoleInput{source: "LOCAL", at: time.Now()})
	if len(f.keys) != 1 {
		t.Fatalf("keys %q, want the AUX key once", f.keys)
	}
	if !strings.Contains(logs.String(), "reached=false") {
		t.Fatalf("a moment of LOCAL was counted as the switch:\n%s", logs.String())
	}
	f.mu.Lock()
	f.source = "LOCAL_INTERNET_RADIO"
	f.mu.Unlock()
	s.returnToConsoleInput(consoleInput{source: "LOCAL", at: time.Now()})
	s.returnToConsoleInput(consoleInput{source: "LOCAL", at: time.Now()})
	if len(f.keys) != 1 || len(f.selected) != 1 {
		t.Fatalf("after a switch that did not hold, Stop tried again: keys %q, selected %q", f.keys, f.selected)
	}
	if got := strings.Count(logs.String(), "the console does not switch to its TV input for STR"); got != 1 {
		t.Fatalf("want the line once, got %d:\n%s", got, logs.String())
	}
}

// Maintainer decision on #2591: on a console Stop just stops. No /select of
// LOCAL and no AUX key, so the adapter is never left on INVALID_SOURCE.
func TestStopLeavesAConsoleOnItsStoppedSource(t *testing.T) {
	for name, mark := range map[string]func(s *Server){
		"model announced by the agent": func(s *Server) {
			s.boxNameFn = func() (string, string) { return "Living room", "Cinemate" }
		},
		"model read from /info": func(s *Server) { s.consoleIn.noteConsole() },
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeConsole{source: "LOCAL_INTERNET_RADIO", takesSelect: true, takesKey: true}
			s, _ := consoleTestServer(f)
			mark(s)
			s.returnToConsoleInput(consoleInput{source: "LOCAL", at: time.Now()})
			if len(f.selected) != 0 || len(f.keys) != 0 {
				t.Fatalf("selected %q, keys %q; want nothing on a console", f.selected, f.keys)
			}
		})
	}
	// A soundbar socket on such a speaker is still handed back.
	f := &fakeConsole{source: "UPNP", takesSelect: true}
	s, _ := consoleTestServer(f)
	s.consoleIn.noteConsole()
	s.returnToConsoleInput(consoleInput{source: "PRODUCT", account: "HDMI_1", at: time.Now()})
	if len(f.selected) != 1 {
		t.Fatalf("selected %q, want the PRODUCT socket", f.selected)
	}
}

func TestStopHandsASoundbarSocketBackWithItsAccount(t *testing.T) {
	f := &fakeConsole{source: "UPNP", takesSelect: true}
	s, _ := consoleTestServer(f)
	s.returnToConsoleInput(consoleInput{source: "PRODUCT", account: "HDMI_1", at: time.Now()})
	if len(f.selected) != 1 || f.selected[0] != `<ContentItem source="PRODUCT" sourceAccount="HDMI_1"></ContentItem>` {
		t.Fatalf("selected %q", f.selected)
	}
	if len(f.keys) != 0 {
		t.Fatalf("the AUX key is for LOCAL only: %q", f.keys)
	}
}

// Narrow by construction: a speaker that already left STR's source (switched
// off, or onto something the listener picked) is left exactly where it is.
func TestStopLeavesASpeakerAloneThatLeftSTRsSource(t *testing.T) {
	for _, src := range []string{"STANDBY", "BLUETOOTH", "LOCAL", "AIRPLAY"} {
		f := &fakeConsole{source: src, takesSelect: true, takesKey: true}
		s, _ := consoleTestServer(f)
		s.returnToConsoleInput(consoleInput{source: "LOCAL", at: time.Now()})
		if len(f.selected) != 0 || len(f.keys) != 0 {
			t.Fatalf("on %s: selected %q, keys %q; want nothing", src, f.selected, f.keys)
		}
	}
	f := &fakeConsole{source: "UPNP", takesSelect: true}
	s, _ := consoleTestServer(f)
	s.boxNowReadFn = scriptNowPlayingUnreadable()
	s.returnToConsoleInput(consoleInput{source: "LOCAL", at: time.Now()})
	if len(f.selected) != 0 {
		t.Fatal("an unreadable speaker must be left alone")
	}
}

// stoppingBox is a fake AVTransport that stops when told to.
type stoppingBox struct{}

func (stoppingBox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	if strings.Contains(r.Header.Get("SOAPACTION"), "GetTransportInfo") {
		_, _ = w.Write([]byte("<CurrentTransportState>STOPPED</CurrentTransportState>"))
	}
}

// End to end through /api/stop: the television STR took over comes back, and
// only once. The power button is untouched (handleBoxPower forgets instead).
func TestStopEndpointHandsTheTelevisionBack(t *testing.T) {
	box := httptest.NewServer(stoppingBox{})
	t.Cleanup(box.Close)
	f := &fakeConsole{source: "UPNP", takesSelect: true}
	s, _ := consoleTestServer(f)
	s.queue = newPlayQueue()
	s.renderer = &upnp.Renderer{ControlURL: box.URL, Client: box.Client()}
	s.NoteBoxSourceLeft("STANDBY", "", "LOCAL")
	s.NoteBoxSourceLeft("LOCAL", "", "UPNP")

	for range 2 {
		w := httptest.NewRecorder()
		s.handleStop(w, httptest.NewRequest(http.MethodPost, "/api/stop", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("stop answered %d: %s", w.Code, w.Body.String())
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		n := len(f.selected)
		f.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.selected) != 1 || f.source != "LOCAL" {
		t.Fatalf("selected %q, speaker on %s; want LOCAL selected once", f.selected, f.source)
	}
}

// The power button switches the speaker off and nothing else: a Stop after it
// has no input to hand back.
func TestPowerOffForgetsTheConsoleInput(t *testing.T) {
	s := &Server{logger: slog.New(slog.DiscardHandler)}
	s.NoteBoxSourceLeft("LOCAL", "", "LOCAL_INTERNET_RADIO")
	w := httptest.NewRecorder()
	s.handleBoxPower(w, httptest.NewRequest(http.MethodPost, "/api/box/power", strings.NewReader(`{"on":false}`)))
	if _, ok := s.consoleIn.take(time.Now()); ok {
		t.Fatal("a power-off left the input to be handed back on the next Stop")
	}
}

// consoleTVServer is consoleTestServer behind the phone page's Input switch:
// a CineMate whose list leaves LOCAL out and whose /select refuses it with
// 1005, as the v1.20.1 diagnostic of #2591 showed. selects counts the
// /select calls.
func consoleTVServer(f *fakeConsole) (*Server, *bytes.Buffer, *int) {
	s, logs := consoleTestServer(f)
	s.boxSettingsFn = func(context.Context) (boxapi.Settings, error) {
		return boxapi.Settings{Info: boxapi.Info{Type: "Cinemate"}, Sources: cineMate130Sources}, nil
	}
	selects := 0
	s.sourceSelectFn = func(_ context.Context, body string) (int, []byte, error) {
		selects++
		if attrOf(body, "source") == "LOCAL" {
			return http.StatusInternalServerError, []byte(`<errors deviceID="device-id-here"><error value="1005" name="UNKNOWN_SOURCE_ERROR" severity="Unknown">1005</error></errors>`), nil
		}
		return http.StatusOK, []byte(`<status>/select</status>`), nil
	}
	return s, logs, &selects
}

func putSource(s *Server, src string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleBoxSource(w, httptest.NewRequest(http.MethodPut, "/api/box/source", strings.NewReader(`{"source":"`+src+`"}`)))
	return w
}

// The TV press on a CineMate 120 answered 200 {"via":"key"} although the
// console never switched (#2591, 2026-12-19). It now answers what happened:
// a moment of LOCAL after the AUX key is console_input_unreachable, which the
// phone page turns into "switch with the TV or the Bose remote".
func TestTVPressThatDoesNotHoldIsReportedHonestly(t *testing.T) {
	f := &fakeConsole{source: "LOCAL_INTERNET_RADIO", blip: 1}
	s, logs, _ := consoleTVServer(f)
	w := putSource(s, "LOCAL")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"console_input_unreachable"`) {
		t.Fatalf("answered %d %s, want 409 console_input_unreachable", w.Code, w.Body.String())
	}
	if len(f.keys) != 1 || f.keys[0] != "AUX_INPUT" {
		t.Fatalf("keys %q, want the AUX key once", f.keys)
	}
	if !strings.Contains(logs.String(), "the console does not switch to its TV input for STR") {
		t.Fatalf("the failed switch is not logged:\n%s", logs.String())
	}
	if !s.consoleIn.tvWasUnreachable() {
		t.Fatal("a Stop after this would press the AUX key again")
	}
}

// A speaker whose LOCAL does stay after the key still gets its 200.
func TestTVPressThatHoldsStillSucceeds(t *testing.T) {
	f := &fakeConsole{source: "LOCAL_INTERNET_RADIO", takesKey: true}
	s, _, _ := consoleTVServer(f)
	w := putSource(s, "LOCAL")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"via":"key"`) {
		t.Fatalf("answered %d %s, want 200 via the key", w.Code, w.Body.String())
	}
}

// Leaving STR's stream for an input is a deliberate stop: without it the
// re-push watchdog put the radio back two seconds after a TV press ("re-push:
// box dropped the stream while idle, resuming", #2591). Noted before the
// /select, so the drop the switch causes already finds it.
func TestInputSwitchCountsAsADeliberateStop(t *testing.T) {
	for _, src := range []string{"LOCAL", "BLUETOOTH"} {
		f := &fakeConsole{source: "LOCAL_INTERNET_RADIO", blip: 1}
		s, _, _ := consoleTVServer(f)
		inner := s.sourceSelectFn
		stoppedFirst := false
		s.sourceSelectFn = func(ctx context.Context, body string) (int, []byte, error) {
			stoppedFirst = s.userStoppedRecently()
			return inner(ctx, body)
		}
		putSource(s, src)
		if !stoppedFirst {
			t.Fatalf("%s: the /select went out before the deliberate stop was noted", src)
		}
	}
}

// The remote's TV key and STR's page look the same on the speaker's bus, so a
// switch STR was asked for says so in the log, with a soundbar's socket (#3004).
func TestInputSwitchSaysItWasAskedOfSTR(t *testing.T) {
	for _, body := range []string{
		`{"source":"PRODUCT","sourceAccount":"TV"}`,
		// Without an account the speaker's own list names the socket.
		`{"source":"PRODUCT"}`,
	} {
		f := &fakeConsole{source: "LOCAL_INTERNET_RADIO"}
		s, logs, _ := consoleTVServer(f)
		s.boxSettingsFn = func(context.Context) (boxapi.Settings, error) {
			return boxapi.Settings{Sources: []boxapi.Source{{Source: "PRODUCT", SourceAccount: "TV"}}}, nil
		}
		w := httptest.NewRecorder()
		s.handleBoxSource(w, httptest.NewRequest(http.MethodPut, "/api/box/source", strings.NewReader(body)))
		if w.Code != http.StatusOK || !strings.Contains(logs.String(), "source=PRODUCT account=TV") {
			t.Fatalf("%s answered %d, want 200 and a line naming the socket:\n%s", body, w.Code, logs.String())
		}
	}
}
