package spotify

import (
	"context"
	"testing"
)

// RestartEngineNow must reach both states the engine can be in: a running run
// gets cancelled, and a supervise loop sitting in its pause gets a start token.
// Before #2228 only the first existed, and a press that found the engine in a
// crash backoff waited it out.
func TestRestartEngineNowRestartsAndWakesThePause(t *testing.T) {
	m := &Manager{startNow: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	m.runCancel = cancel

	m.RestartEngineNow()
	if ctx.Err() == nil {
		t.Fatal("the running engine was not restarted")
	}
	select {
	case <-m.startNow:
	default:
		t.Fatal("no start token for a supervise loop waiting between runs")
	}

	// Repeated presses never block, and leave at most one token behind.
	m.RestartEngineNow()
	m.RestartEngineNow()
	if n := len(m.startNow); n != 1 {
		t.Fatalf("want one pending start token, got %d", n)
	}
}

// A Manager built without New has no channel; the call must still not block.
func TestRestartEngineNowWithoutChannel(t *testing.T) {
	(&Manager{}).RestartEngineNow()
}
