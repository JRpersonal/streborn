package boxcli

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBox stands in for the speaker on its two fixed local ports: the BoseApp
// REST API on :8090 (/now_playing) and the TAP CLI on :17000 (sys power). The
// ports are hardcoded in boxcli, so the test binds them on the loopback host;
// if they are unavailable it skips rather than failing CI.
//
// /now_playing reports STANDBY while the box is asleep, and reports a normal
// source once it has either woken on its own (selfWoke) or received a `sys
// power` toggle (powerCmd > 0) — mirroring the toggle semantics of the real CLI.
type fakeBox struct {
	httpLn   net.Listener
	cliLn    net.Listener
	selfWoke atomic.Bool  // the box left standby on its own (user button press)
	powerCmd atomic.Int32 // number of `sys power` commands received
	frozen   atomic.Bool  // BoseApp wedge: :8090 accepts TCP but never answers
}

func (b *fakeBox) awake() bool { return b.selfWoke.Load() || b.powerCmd.Load() > 0 }

func startFakeBox(t *testing.T) *fakeBox {
	t.Helper()
	httpLn, err := net.Listen("tcp", "127.0.0.1:8090")
	if err != nil {
		t.Skipf("cannot bind 127.0.0.1:8090 (in use?): %v", err)
	}
	cliLn, err := net.Listen("tcp", "127.0.0.1:17000")
	if err != nil {
		_ = httpLn.Close()
		t.Skipf("cannot bind 127.0.0.1:17000 (in use?): %v", err)
	}
	b := &fakeBox{httpLn: httpLn, cliLn: cliLn}

	mux := http.NewServeMux()
	mux.HandleFunc("/now_playing", func(w http.ResponseWriter, r *http.Request) {
		if b.frozen.Load() {
			<-r.Context().Done() // hold the reply until the client gives up
			return
		}
		src := "STANDBY"
		if b.awake() {
			src = "UPNP"
		}
		_, _ = w.Write([]byte(`<nowPlaying source="` + src + `"></nowPlaying>`))
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(httpLn) }()

	go func() {
		for {
			conn, err := cliLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if line, _ := bufio.NewReader(c).ReadString('\n'); line != "" {
					b.powerCmd.Add(1)
				}
			}(conn)
		}
	}()

	t.Cleanup(func() {
		_ = srv.Close()
		_ = cliLn.Close()
	})
	return b
}

// TestWakeAndWaitDoesNotToggleSelfWake is the regression guard for the
// overnight-standby "power button does nothing / box switches off again" reports
// (ST30 Klaus, ST20 #197, #183): when the box leaves standby on its own (the
// user pressed the physical button), WakeAndWait must NOT send a `sys power`
// toggle, because that would cancel the user's wake.
func TestWakeAndWaitDoesNotToggleSelfWake(t *testing.T) {
	b := startFakeBox(t)

	// Simulate the box waking itself ~600ms in, well within the self-wake grace.
	go func() {
		time.Sleep(600 * time.Millisecond)
		b.selfWoke.Store(true)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := WakeAndWait(ctx, "127.0.0.1", 6*time.Second, nil); err != nil {
		t.Fatalf("WakeAndWait returned error on a self-waking box: %v", err)
	}
	if n := b.powerCmd.Load(); n != 0 {
		t.Fatalf("WakeAndWait sent %d `sys power` toggle(s) to a self-waking box; want 0 (toggling cancels the user's wake)", n)
	}
}

// TestWakeAndWaitWithholdsToggleOnUnknownState pins the 2026-08-18 field
// failure: an ST20 led a PLAYING 2-box zone, its BoseApp :8090 froze (accepts
// TCP, never answers), and the wake helper — unable to read the state — sent
// the `sys power` toggle anyway, switching the playing master OFF and
// dissolving the group. A state that cannot be read must never be toggled:
// WakeAndWait has to return an error without a single `sys power` going out.
func TestWakeAndWaitWithholdsToggleOnUnknownState(t *testing.T) {
	b := startFakeBox(t)
	b.frozen.Store(true)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := WakeAndWait(ctx, "127.0.0.1", 4*time.Second, nil); err == nil {
		t.Fatalf("WakeAndWait reported success against a frozen :8090; want an unreadable-state error")
	}
	if n := b.powerCmd.Load(); n != 0 {
		t.Fatalf("WakeAndWait sent %d `sys power` toggle(s) while the box state was unreadable; want 0 (a blind toggle switches a playing box off)", n)
	}
}

// TestWakeAndWaitTogglesWhenAsleep confirms a genuinely asleep box (no user
// wake) still gets a `sys power` toggle after the grace, so STR-initiated wakes
// (e.g. an app play on an idle box) keep working. The fake box leaves standby
// only once it receives that toggle.
func TestWakeAndWaitTogglesWhenAsleep(t *testing.T) {
	b := startFakeBox(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := WakeAndWait(ctx, "127.0.0.1", 8*time.Second, nil); err != nil {
		t.Fatalf("WakeAndWait returned error on an asleep box: %v", err)
	}
	if n := b.powerCmd.Load(); n < 1 {
		t.Fatalf("WakeAndWait sent %d `sys power` toggle(s) to an asleep box; want >=1", n)
	}
}

// A wake the group's main speaker requested for a member toggles at once: no
// button on the member is behind it, and the 2.5 s self-wake grace was a
// quarter of the member's join time (2026-11-26).
func TestWakeAndWaitRequestedTogglesWithoutTheGrace(t *testing.T) {
	b := startFakeBox(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	if err := WakeAndWaitRequested(ctx, "127.0.0.1", 8*time.Second, nil, nil); err != nil {
		t.Fatalf("WakeAndWaitRequested returned error on an asleep box: %v", err)
	}
	if n := b.powerCmd.Load(); n != 1 {
		t.Fatalf("WakeAndWaitRequested sent %d `sys power` toggle(s), want exactly 1", n)
	}
	// The agent tells the firmware's power-on resume 1036 from a lost session
	// by this stamp (#2269), so the wake toggle must set it.
	if at := LastWakeToggle(); at.Before(start) || at.After(time.Now()) {
		t.Fatalf("LastWakeToggle = %v, want the toggle just sent (after %v)", at, start)
	}
	// One toggle, then the first 400 ms poll sees it awake.
	if took := time.Since(start); took >= selfWakeGrace {
		t.Fatalf("the requested wake took %s, not shorter than the self-wake grace %s it should skip", took, selfWakeGrace)
	}
}

// Skipping the grace does not skip the read before the toggle: a member that
// is already up is left alone, and one whose state cannot be read is never
// toggled blind.
func TestWakeAndWaitRequestedStillReadsBeforeTheToggle(t *testing.T) {
	b := startFakeBox(t)
	b.selfWoke.Store(true)
	stampBefore := LastWakeToggle()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := WakeAndWaitRequested(ctx, "127.0.0.1", 8*time.Second, nil, nil); err != nil {
		t.Fatalf("WakeAndWaitRequested returned error on an awake box: %v", err)
	}
	if !LastWakeToggle().Equal(stampBefore) {
		t.Fatal("a wake that sent no toggle moved the wake stamp")
	}
	if n := b.powerCmd.Load(); n != 0 {
		t.Fatalf("WakeAndWaitRequested toggled an awake box %d time(s); want 0 (the toggle would switch it off)", n)
	}

	b.selfWoke.Store(false)
	b.frozen.Store(true)
	if err := WakeAndWaitRequested(ctx, "127.0.0.1", 4*time.Second, nil, nil); err == nil {
		t.Fatal("WakeAndWaitRequested reported success against a frozen :8090; want an unreadable-state error")
	}
	if n := b.powerCmd.Load(); n != 0 {
		t.Fatalf("WakeAndWaitRequested sent %d toggle(s) while the state was unreadable; want 0", n)
	}
}

// TestTapLabel covers the names that broke TAP tokenisation in the field:
// quotes inside a station name shifted the argument boundaries so the box
// stored nothing while reporting success (#654, `CFSM 107.5 "2Day FM"`).
func TestTapLabel(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{`CFSM 107.5 "2Day FM" Cranbrook, BC`, `CFSM 107.5 2Day FM Cranbrook, BC`},
		{"Line\nBreak\rName", "Line Break Name"},
		{"  plain name  ", "plain name"},
		{`"`, "Preset 3"},
		{"", "Preset 3"},
		{"   ", "Preset 3"},
	}
	for _, c := range cases {
		if got := tapLabel(c.in, "Preset 3"); got != c.want {
			t.Errorf("tapLabel(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A rejected AddPreset must be reported as a failure, not swallowed.
//
// The TAP CLI answers a refusal with an error line and a clean socket, so
// "no transport error" never meant the slot was written. AddPreset threw the
// reply away entirely, so the firmware's "AddPreset - failed due to invalid
// SourceID" counted as success: the forced reconcile that had just waited five
// minutes for the music to stop believed the hardware keys were registered
// while nothing had been stored, and nothing retried. Six dead keys and a
// preset that keeps coming back as it was (reported 2026-09-25).
//
// The native path learned this in 2026-08. This pins the same lesson one
// function up.
func TestAddPresetReportsAFirmwareRefusal(t *testing.T) {
	cases := []struct {
		name    string
		reply   string
		wantErr bool
	}{
		{"the refusal that was reported", "AddPreset - failed due to invalid SourceID", true},
		{"a usage line", "Usage: ws AddPreset <SOURCE> ...", true},
		{"wrong state", "Command not allowed in wrong state", true},
		{"a plain acknowledgement", "OK", false},
		{"an empty reply", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := nativeAddRejected(c.reply); got != c.wantErr {
				t.Errorf("nativeAddRejected(%q) = %v, want %v", c.reply, got, c.wantErr)
			}
		})
	}
}

// And the call site must actually consult it rather than discarding the reply.
func TestAddPresetDoesNotDiscardTheReply(t *testing.T) {
	src, err := os.ReadFile("boxcli.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	at := strings.Index(s, "ws AddPreset UPNP audio")
	if at < 0 {
		t.Fatal("the UPnP AddPreset command is gone")
	}
	body := s[at:]
	if end := strings.Index(body, "\n}"); end > 0 {
		body = body[:end]
	}
	if strings.Contains(body, "_, err := Send(") {
		t.Error("the reply is being discarded again; a refusal would read as success")
	}
	if !strings.Contains(body, "nativeAddRejected(") {
		t.Error("the reply must be checked for a firmware refusal")
	}
}

// A wake whose reason is gone by the time the toggle is due sends none: the
// user switched the speaker off while it was being woken for a group.
func TestWakeStandsDownBeforeTheToggle(t *testing.T) {
	b := startFakeBox(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	abort := func() bool { return true }
	if err := WakeAndWaitRequested(ctx, "127.0.0.1", 4*time.Second, nil, abort); err != nil {
		t.Fatalf("WakeAndWaitRequested: %v", err)
	}
	if err := WakeAndWaitAbort(ctx, "127.0.0.1", 4*time.Second, nil, abort); err != nil {
		t.Fatalf("WakeAndWaitAbort: %v", err)
	}
	if n := b.powerCmd.Load(); n != 0 {
		t.Fatalf("sent %d `sys power` toggle(s) after the wake was called off; want 0", n)
	}
}
