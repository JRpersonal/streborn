package boxlog

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

// The lines of the #2228 bundle (ST10 stereo pair, the first speaker waiting
// for its partner). Host and pid are placeholders.
func pairWaitLine(stamp time.Time, facility, depth, capSize string) string {
	return stamp.Format("Jan _2 15:04:05") + ` rhino local0.info APServer[1877]: [(002107):` + facility +
		`:INFO]ReadyToWrite Interrupted, bufferDepth: ` + depth + `, capSize: ` + capSize + `, totalSize: 1572864, minBufferDepth: 1.500000, need: 4096`
}

func TestUnderrunHandlerGetsTheNumbers(t *testing.T) {
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	var got []Underrun
	r.SetUnderrunHandler(func(u Underrun) { got = append(got, u) })
	now := time.Now()
	r.InjectLine(pairWaitLine(now, "RBDecoded", "355538", "352800"), now)
	r.InjectLine(pairWaitLine(now, "RBEncoded", "1000", "1048576"), now)
	if len(got) != 2 {
		t.Fatalf("handler saw %d lines, want 2", len(got))
	}
	if u := got[0]; u.Facility != "RBDecoded" || u.BufferDepth != 355538 || u.CapSize != 352800 || !u.Full() {
		t.Errorf("first line = %+v, want a full RBDecoded buffer", u)
	}
	if got[1].Full() {
		t.Errorf("a buffer below its cap is not full: %+v", got[1])
	}
}

// A line logread replays from the ring at its (re)start is history.
func TestUnderrunHandlerSkipsTheBacklog(t *testing.T) {
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	n := 0
	r.SetUnderrunHandler(func(Underrun) { n++ })
	now := time.Now()
	r.InjectLine(pairWaitLine(now.Add(-10*time.Minute), "RBDecoded", "355538", "352800"), now)
	if n != 0 {
		t.Fatalf("a replayed line reached the handler")
	}
}

func TestParseUnderrun(t *testing.T) {
	if _, _, ok := parseUnderrun("ReadyToWrite Interrupted"); ok {
		t.Fatal("a line without numbers parsed")
	}
	d, c, ok := parseUnderrun("ReadyToWrite Interrupted, bufferDepth: 0, capSize: 262144, totalSize: 262144")
	if !ok || d != 0 || c != 262144 {
		t.Fatalf("parseUnderrun = %d, %d, %v", d, c, ok)
	}
}
