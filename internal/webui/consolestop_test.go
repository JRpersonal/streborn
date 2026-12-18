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
}

func (f *fakeConsole) read(context.Context) (*boxapi.NowPlaying, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return boxapi.ParseNowPlaying([]byte(nowPlayingXML(f.source, "STOP_STATE", "", ""))), nil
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
	if f.takesKey && key == "AUX_INPUT" {
		f.source = "LOCAL"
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
