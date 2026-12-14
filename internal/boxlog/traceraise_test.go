package boxlog

import (
	"context"
	"sync"
	"testing"
	"time"
)

const (
	lineOldBoseApp = `Dec 14 10:00:01 taigan local0.info BoseApp[1959]: [(001234):IrDevice:DEBUG]IR Key event: Key()=4, State()=0, Producer()=2`
	lineNewBoseApp = `Dec 14 10:05:12 taigan local0.info BoseApp[2417]: [(000017):HSM:INFO]SysCtlr: HandleMessage(EVT_SYSTEM_DEVICE_INFO) >> Bootup`
	lineOtherProc  = `Dec 14 10:05:13 taigan daemon.info udhcpc[812]: lease of 192.0.2.10 obtained`
)

// tapRecorder is a TAP client that answers OK and records every command.
type tapRecorder struct {
	mu   sync.Mutex
	sent []string
}

func (t *tapRecorder) cli(_ context.Context, cmd string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sent = append(t.sent, cmd)
	return "->OK\n", nil
}

func (t *tapRecorder) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.sent)
}

// waitFor polls cond for up to two seconds; the re-raise runs on its own
// goroutine.
func waitFor(t *testing.T, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

func TestBoseAppPID(t *testing.T) {
	for line, want := range map[string]string{
		lineOldBoseApp:    "1959",
		lineNewBoseApp:    "2417",
		lineRhinoThumbsUp: "1943",
	} {
		if got, ok := boseAppPID(line); !ok || got != want {
			t.Errorf("boseAppPID(%q) = %q, %v; want %q", line, got, ok, want)
		}
	}
	for _, line := range []string{
		lineOtherProc,
		"",
		"BoseApp[]: empty",
		"BoseApp[12a]: not a number",
		"BoseApp[1943] no colon",
		"the BoseApp[ process never closes",
	} {
		if got, ok := boseAppPID(line); ok {
			t.Errorf("boseAppPID(%q) = %q, want no pid", line, got)
		}
	}
}

// TestKeyTraceRaisedAgainAfterBoseAppRestart: the trace level lives in
// BoseApp's memory, so a restart of the Bose software under the running agent
// silenced the key trace until the agent restarted. A new BoseApp process id
// now clears traceOK and raises the level on the new instance.
func TestKeyTraceRaisedAgainAfterBoseAppRestart(t *testing.T) {
	tap := &tapRecorder{}
	r := New(nil, tap.cli, nil)
	r.retryDelays = []time.Duration{time.Millisecond}
	// The start-up round raised the level on the instance that was running.
	r.enableTraceWithRetry(context.Background())
	if tap.count() != len(traceCommands) {
		t.Fatalf("start-up round sent %d commands", tap.count())
	}
	now := time.Now()
	r.InjectLine(lineOldBoseApp, now)
	r.InjectLine(lineOtherProc, now)
	r.InjectLine(lineOldBoseApp, now)
	time.Sleep(50 * time.Millisecond)
	if n := tap.count(); n != len(traceCommands) {
		t.Fatalf("lines of the same BoseApp instance must not re-raise, sent %d", n)
	}

	r.InjectLine(lineNewBoseApp, now)
	if !waitFor(t, func() bool { return tap.count() == 2*len(traceCommands) }) {
		t.Fatalf("a new BoseApp instance must get the trace level again, sent %d commands", tap.count())
	}
	if !waitFor(t, func() bool { return r.Snapshot()["traceLevelOK"].(bool) }) {
		t.Fatal("traceLevelOK not back after the re-raise")
	}
	snap := r.Snapshot()
	if snap["boseAppPid"] != "2417" || snap["boseAppRestarts"] != 1 {
		t.Fatalf("snapshot pid=%v restarts=%v", snap["boseAppPid"], snap["boseAppRestarts"])
	}

	// More lines from the new instance change nothing.
	r.InjectLine(lineNewBoseApp, now)
	time.Sleep(50 * time.Millisecond)
	if n := tap.count(); n != 2*len(traceCommands) {
		t.Fatalf("the same new instance re-raised again, sent %d", n)
	}
}

// TestKeyTraceRaiseRetriesTheNewInstance: the new BoseApp answers "Command
// not found" until it has registered its TAP commands; the re-raise keeps
// to the bounded retry round until the level is accepted.
func TestKeyTraceRaiseRetriesTheNewInstance(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	r := New(nil, func(_ context.Context, _ string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls < 3 {
			return "->Command not found\n->", nil
		}
		return "->OK\n", nil
	}, nil)
	r.retryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	now := time.Now()
	r.InjectLine(lineOldBoseApp, now)
	r.InjectLine(lineNewBoseApp, now)
	if !waitFor(t, func() bool { return r.Snapshot()["traceLevelOK"].(bool) }) {
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("trace not raised on the new instance after retries, calls=%d", calls)
	}
}

// TestKeyTraceRaiseOneRoundAtATime: a new instance seen while a round still
// runs gets one more round after it, never two rounds side by side.
func TestKeyTraceRaiseOneRoundAtATime(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	inFlight, maxInFlight, calls := 0, 0, 0
	r := New(nil, func(_ context.Context, _ string) (string, error) {
		mu.Lock()
		inFlight++
		calls++
		maxInFlight = max(maxInFlight, inFlight)
		first := calls == 1
		mu.Unlock()
		if first {
			<-release
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		return "->OK\n", nil
	}, nil)
	r.retryDelays = []time.Duration{time.Millisecond}
	r.raiseTrace(context.Background()) // the start-up round, held on its first command
	if !waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return calls == 1 }) {
		t.Fatal("start-up round did not start")
	}
	now := time.Now()
	r.InjectLine(lineOldBoseApp, now)
	r.InjectLine(lineNewBoseApp, now)
	close(release)
	// Round one sends both commands, the queued round both again.
	if !waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return calls == 2*len(traceCommands) }) {
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("calls=%d, want %d", calls, 2*len(traceCommands))
	}
	if !waitFor(t, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return !r.raising }) {
		t.Fatal("raise loop did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	if maxInFlight != 1 {
		t.Fatalf("rounds ran side by side: %d commands in flight", maxInFlight)
	}
}
