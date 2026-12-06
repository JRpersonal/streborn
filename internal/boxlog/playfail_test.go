package boxlog

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// The follower's line of #2300 (a Wireless Link Adapter, and an ST10 behind
// an ST30, losing the group's sound). Host and pid are placeholders.
func slaveFailureLine(stamp time.Time) string {
	return stamp.Format("Jan _2 15:04:05") +
		` rhino local0.err APServer[1877]: [(002107):APAudioControl:ERROR]ElementRequested - PlaybackFailure ERROR_SLAVE_PLAYBACK_FAILURE : session 3`
}

// A failure as it happens reaches the hook with its words; one logread
// replays from the ring at its (re)start reaches it marked as backlog, so a
// rule that counts failures over time can leave it out.
func TestPlayFailureHandlerMarksTheBacklog(t *testing.T) {
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	var got []PlayFailure
	r.SetPlayFailureHandler(func(f PlayFailure) { got = append(got, f) })
	now := time.Now()
	r.InjectLine(slaveFailureLine(now), now)
	r.InjectLine(slaveFailureLine(now.Add(-10*time.Minute)), now)
	if len(got) != 2 {
		t.Fatalf("handler saw %d failures, want 2", len(got))
	}
	if got[0].Class != ClassPlayFailure || got[0].Backlog {
		t.Errorf("live line = %+v, want a play_failure that is not backlog", got[0])
	}
	if want := "ERROR_SLAVE_PLAYBACK_FAILURE"; !strings.Contains(got[0].Message, want) {
		t.Errorf("message %q lost %q", got[0].Message, want)
	}
	if !got[1].Backlog {
		t.Errorf("a replayed line was not marked as backlog: %+v", got[1])
	}
}
