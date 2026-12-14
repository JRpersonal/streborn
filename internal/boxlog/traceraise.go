package boxlog

import (
	"context"
	"strings"
)

// Raising the key trace again after BoseApp restarts.
//
// The DEBUG level of the IrDevice/ConsoleButtons facilities lives in
// BoseApp's memory only. The reader raises it when it starts, and a logread
// restart does not reset it, so enableTraceWithRetry skips a round once one
// succeeded. But BoseApp can restart under a running agent: the Bose software
// crashes and its supervisor starts it again, without a reboot and without the
// agent noticing anything but new lines. The new instance logs at its default
// level, the IrDevice lines stop, and with them everything that hangs off the
// trace: Back and Next stepping through the radio keys while the speaker plays
// a station itself (webui radiostep.go), the per-key webhooks, the thumbs
// keys' group and like actions. It stayed that way until the agent restarted.
//
// Every BoseApp line carries the process id ("BoseApp[1943]:"), on every
// chassis and at every level, so a new id is the surest sign of a new
// instance, sooner and more general than any one state-machine line. A change
// clears traceOK and runs the same bounded retry round as at start-up: the new
// instance answers "Command not found" until it has registered its TAP
// commands, which the retry delays were made for. One round per new instance,
// so nothing runs unless BoseApp actually restarted.

// boseAppPID returns the process id in a BoseApp syslog line, ok false for
// every other line.
func boseAppPID(line string) (string, bool) {
	const tag = "BoseApp["
	i := strings.Index(line, tag)
	if i < 0 {
		return "", false
	}
	rest := line[i+len(tag):]
	end := strings.IndexByte(rest, ']')
	if end <= 0 || end > 10 || !strings.HasPrefix(rest[end:], "]:") {
		return "", false
	}
	pid := rest[:end]
	for _, c := range pid {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return pid, true
}

// noteBoseAppPID follows BoseApp's process id and raises the trace again when
// a new instance appears. The first id seen is only recorded: the start-up
// round (Run) covers the instance that was running when the reader started.
func (r *Reader) noteBoseAppPID(line string) {
	pid, ok := boseAppPID(line)
	if !ok {
		return
	}
	r.mu.Lock()
	prev := r.boseAppPID
	if prev == pid {
		r.mu.Unlock()
		return
	}
	r.boseAppPID = pid
	if prev == "" {
		r.mu.Unlock()
		return
	}
	r.boseAppRestarts++
	r.traceOK = false
	ctx := r.runCtx
	r.mu.Unlock()
	r.logger.Info("box log: the speaker's Bose software restarted (new BoseApp process), raising the key trace again",
		"oldPid", prev, "pid", pid)
	if ctx == nil {
		ctx = context.Background()
	}
	r.raiseTrace(ctx)
}

// raiseTrace runs enableTraceWithRetry off the caller's goroutine, one round
// at a time. A request that arrives while a round runs (a new BoseApp seen
// while the start-up round still waits for the old one) runs one more round
// after it, which raises the level on the instance that is current by then.
// Each round is bounded by retryDelays, so this never runs on its own.
func (r *Reader) raiseTrace(ctx context.Context) {
	r.mu.Lock()
	if r.raising {
		r.raiseAgain = true
		r.mu.Unlock()
		return
	}
	r.raising = true
	r.mu.Unlock()
	go func() {
		for {
			r.enableTraceWithRetry(ctx)
			r.mu.Lock()
			if !r.raiseAgain || ctx.Err() != nil {
				r.raising = false
				r.raiseAgain = false
				r.mu.Unlock()
				return
			}
			// The round that just ended may have raised the level on the
			// instance that has since gone, and its OK would make the next
			// round skip: the new instance has not heard it.
			r.raiseAgain = false
			r.traceOK = false
			r.mu.Unlock()
		}
	}()
}
