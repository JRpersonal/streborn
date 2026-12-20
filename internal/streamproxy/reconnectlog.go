package streamproxy

import (
	"log/slog"
	"time"
)

// reconnectLog bounds what one stream handler writes about its reconnects.
//
// Every reconnect used to log two lines (the audio gap and the attempt
// itself). A box shutting down after an OTA, with DNS already gone, ran
// forty attempts in twenty-two seconds and wrote about 30 KB of them into
// agent.log. That pushed the file past run.sh's 128 KB trim at the next boot,
// and the trim cut away the Wi-Fi outage the bundle was sent for. A storm
// carries one fact (the upstream kept failing, with this error); repeating it
// forty times only costs older evidence.
//
// So the first reconnectLogFull attempts of an episode are logged in full,
// which keeps the first failure's details, and the rest are counted and
// summarised at most once per reconnectSummaryEvery, plus once when the
// episode ends. An episode ends when a connection delivers audio again
// (productive) or when the handler returns (flush).
type reconnectLog struct {
	logger *slog.Logger
	attrs  []any
	now    func() time.Time

	logged      int
	suppressed  int
	since       time.Time // first suppressed attempt of the pending summary
	lastSummary time.Time
	lastAttempt int
	lastGap     time.Duration
	lastErr     error
}

const (
	// reconnectLogFull is how many attempts per episode are logged in full.
	reconnectLogFull = 3
	// reconnectSummaryEvery spaces the summaries of a long storm.
	reconnectSummaryEvery = 30 * time.Second
)

func newReconnectLog(logger *slog.Logger, attrs ...any) *reconnectLog {
	return &reconnectLog{logger: logger, attrs: attrs, now: time.Now}
}

func (l *reconnectLog) with(kv ...any) []any {
	out := make([]any, 0, len(l.attrs)+len(kv))
	out = append(out, l.attrs...)
	return append(out, kv...)
}

// attempt records reconnect number attempt, made after an audio gap of gap,
// following the failure lastErr.
func (l *reconnectLog) attempt(attempt int, gap time.Duration, lastErr error) {
	if l.logged < reconnectLogFull {
		l.logged++
		if gap > time.Second {
			l.logger.Warn("stream proxy audio gap before reconnect",
				l.with("attempt", attempt, "gapMs", gap.Milliseconds(), "lastErr", errStr(lastErr))...)
		}
		l.logger.Info("stream proxy reconnect", l.with("attempt", attempt, "lastErr", errStr(lastErr))...)
		return
	}
	now := l.now()
	if l.suppressed == 0 {
		l.since = now
		if l.lastSummary.IsZero() {
			l.lastSummary = now
		}
	}
	l.suppressed++
	l.lastAttempt, l.lastGap, l.lastErr = attempt, gap, lastErr
	if now.Sub(l.lastSummary) >= reconnectSummaryEvery {
		l.summary("stream proxy reconnect: still failing")
	}
}

// productive ends the episode: a connection delivered audio again.
func (l *reconnectLog) productive() {
	l.summary("stream proxy reconnect: recovered")
	l.logged = 0
	l.lastSummary = time.Time{}
}

// flush writes the pending summary when the handler returns.
func (l *reconnectLog) flush() {
	l.summary("stream proxy reconnect: attempts not logged one by one")
}

func (l *reconnectLog) summary(msg string) {
	if l.suppressed == 0 {
		return
	}
	now := l.now()
	l.logger.Info(msg, l.with(
		"notLogged", l.suppressed,
		"overMs", now.Sub(l.since).Milliseconds(),
		"lastAttempt", l.lastAttempt,
		"gapMs", l.lastGap.Milliseconds(),
		"lastErr", errStr(l.lastErr))...)
	l.suppressed = 0
	l.lastSummary = now
}
