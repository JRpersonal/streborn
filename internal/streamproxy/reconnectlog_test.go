package streamproxy

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func newTestReconnectLog() (*reconnectLog, *bytes.Buffer, *fakeClock) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	clk := &fakeClock{t: time.Date(2026, 12, 20, 10, 55, 4, 0, time.UTC)}
	l := newReconnectLog(logger, "slot", 1)
	l.now = clk.now
	return l, &buf, clk
}

func lines(buf *bytes.Buffer) []string {
	s := strings.TrimSpace(buf.String())
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// The storm from Helmut's ST10 bundle: forty attempts in twenty-two seconds,
// each after a DNS failure and a growing audio gap. It used to write eighty
// lines; now the first three attempts stay in full and the rest become one
// summary when the handler returns.
func TestReconnectStormIsBounded(t *testing.T) {
	l, buf, clk := newTestReconnectLog()
	dnsErr := errors.New("dial tcp: lookup stream.example.com: no such host")
	for attempt := 1; attempt <= 40; attempt++ {
		clk.t = clk.t.Add(550 * time.Millisecond)
		l.attempt(attempt, time.Duration(attempt)*600*time.Millisecond, dnsErr)
	}
	l.flush()
	got := lines(buf)
	// attempt 1 has a 600 ms gap (no gap line), attempts 2 and 3 have one each.
	if len(got) != 3+2+1 {
		t.Fatalf("want 6 lines, got %d:\n%s", len(got), buf.String())
	}
	if !strings.Contains(got[0], "no such host") {
		t.Errorf("the first attempt must keep the error: %s", got[0])
	}
	last := got[len(got)-1]
	for _, want := range []string{"notLogged=37", "lastAttempt=40", "no such host"} {
		if !strings.Contains(last, want) {
			t.Errorf("summary misses %q: %s", want, last)
		}
	}
}

func TestReconnectLongStormSummarisesPeriodically(t *testing.T) {
	l, buf, clk := newTestReconnectLog()
	err := errors.New("EOF")
	for attempt := 1; attempt <= 200; attempt++ {
		clk.t = clk.t.Add(time.Second)
		l.attempt(attempt, 0, err)
	}
	l.flush()
	got := lines(buf)
	summaries := 0
	for _, line := range got {
		if strings.Contains(line, "still failing") || strings.Contains(line, "not logged one by one") {
			summaries++
		}
	}
	// 197 suppressed attempts over 197 s: a summary every 30 s plus the flush.
	if summaries < 6 || summaries > 8 {
		t.Fatalf("want about 7 summaries, got %d:\n%s", summaries, buf.String())
	}
	if len(got) != 3+summaries {
		t.Fatalf("unexpected extra lines:\n%s", buf.String())
	}
}

func TestReconnectEpisodeResetsAfterAudio(t *testing.T) {
	l, buf, clk := newTestReconnectLog()
	err := errors.New("EOF")
	for attempt := 1; attempt <= 5; attempt++ {
		clk.t = clk.t.Add(time.Second)
		l.attempt(attempt, 0, err)
	}
	l.productive()
	if !strings.Contains(buf.String(), "recovered") || !strings.Contains(buf.String(), "notLogged=2") {
		t.Fatalf("recovery must summarise the pending attempts:\n%s", buf.String())
	}
	buf.Reset()
	// A new episode logs its first attempts in full again.
	l.attempt(6, 0, err)
	if !strings.Contains(buf.String(), `msg="stream proxy reconnect"`) {
		t.Fatalf("a new episode must log in full:\n%s", buf.String())
	}
	buf.Reset()
	l.flush()
	if buf.Len() != 0 {
		t.Fatalf("nothing pending, flush must stay quiet: %s", buf.String())
	}
}
