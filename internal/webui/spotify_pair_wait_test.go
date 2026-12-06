package webui

import (
	"strings"
	"testing"
	"time"
)

// The #2228 timing: attach at 0, the first full-buffer line 7 s later, then
// twice a second. The episode is evaluated once, on the first line past both
// thresholds, and a new attachment opens the next one.
func TestPairWaitAdmit(t *testing.T) {
	var p pairWaitState
	attach := time.Now()
	line := func(d time.Duration) bool {
		_, ok := p.admit(attach, attach.Add(d), "RBDecoded", 355538, 352800)
		return ok
	}
	if line(-time.Second) {
		t.Fatal("a line from before the attach was admitted")
	}
	for d := 7 * time.Second; d < 12*time.Second; d += 500 * time.Millisecond {
		if line(d) {
			t.Fatalf("admitted at %v, before %v", d, pairWaitAfterAttach)
		}
	}
	c, ok := p.admit(attach, attach.Add(12*time.Second), "RBDecoded", 355538, 352800)
	if !ok {
		t.Fatal("the line past both thresholds was not admitted")
	}
	if c.lines != 11 || !c.firstFull.Equal(attach.Add(7*time.Second)) {
		t.Errorf("candidate lines=%d firstFull=+%v, want 11 lines from +7s", c.lines, c.firstFull.Sub(attach))
	}
	if line(13 * time.Second) {
		t.Error("an episode was evaluated twice")
	}
	if line(25 * time.Second) {
		t.Error("a line past the window was admitted")
	}

	// A new attachment whose buffer has been full for only a moment.
	attach = attach.Add(time.Minute)
	if line(11*time.Second) || line(13*time.Second) {
		t.Error("admitted before the buffer was full for long enough")
	}
	if !line(15 * time.Second) {
		t.Error("the next attachment's episode never opened")
	}
}

// pairWaitServer is stuckBufServer on a pair master whose speaker attached
// the Spotify stream 12 s ago.
func pairWaitServer(t *testing.T, master bool, states ...[3]bool) (*Server, *soapRecorder, pairWaitCandidate) {
	t.Helper()
	s, rec := stuckBufServer(t, states...)
	s.pairMasterFn = func() (bool, string) {
		if master {
			return true, ""
		}
		return false, "not in a pair or group"
	}
	now := time.Now()
	attach := now.Add(-12 * time.Second)
	s.spotifyLastAttach = func() (time.Time, bool) { return attach, true }
	s.playStatusLog.push(attach.Add(-3*time.Second), "INVALID_SOURCE")
	s.playStatusLog.push(attach.Add(time.Second), "BUFFERING_STATE")
	return s, rec, pairWaitCandidate{
		attachAt: attach, firstFull: attach.Add(7 * time.Second), at: now, lines: 10,
		facility: "RBDecoded", depth: 355538, capSize: 352800,
	}
}

func pairWaitEpisodes(s *Server) []PairWaitEpisode {
	return s.PairWaitSnapshot().(PairWaitSection).Episodes
}

// Off by default: the stuck master is logged and recorded, nothing is sent
// to the speaker.
func TestPairWaitLogsOnlyByDefault(t *testing.T) {
	s, rec, c := pairWaitServer(t, true, stBuffering)
	s.evalPairWait(c)
	if rec.count() != 0 {
		t.Errorf("the log-only signal sent the speaker commands: %v", rec.list())
	}
	eps := pairWaitEpisodes(s)
	if len(eps) != 1 {
		t.Fatalf("episodes = %+v, want one", eps)
	}
	ep := eps[0]
	if ep.Verdict != "waiting-for-partner" || ep.Action != "log-only" || ep.PlayedSinceAttach {
		t.Errorf("episode = %+v, want a log-only wait that never played", ep)
	}
	if ep.SecSinceAttach != 12 || ep.SecBufferFull != 5 || ep.BufferDepth != 355538 || ep.CapSize != 352800 {
		t.Errorf("episode numbers = %+v", ep)
	}
	if s.play.stuckBufRescueAt != (time.Time{}) {
		t.Error("the log-only signal spent the episode's rescue")
	}
	states := s.PairWaitSnapshot().(PairWaitSection).RecentPlayStates
	if len(states) != 2 || !strings.HasSuffix(states[1], " BUFFERING_STATE") {
		t.Errorf("recentPlayStates = %v, want the two states on record", states)
	}
}

// Switched on: the existing single rescue runs at once, here with a recall
// that does not help, so it ends with the transport stopped; the drop
// recovery's latch is released afterwards.
func TestPairWaitRescueRunsTheSingleRescue(t *testing.T) {
	s, rec, c := pairWaitServer(t, true, stBuffering)
	s.pairWaitRescueTest = true
	s.evalPairWait(c)
	if !rec.has("Stop") {
		t.Fatalf("the early rescue did not run to its end; SOAP: %v", rec.list())
	}
	if eps := pairWaitEpisodes(s); len(eps) != 1 || eps[0].Action != "rescue" {
		t.Errorf("episodes = %+v, want one rescue", eps)
	}
	s.play.mu.Lock()
	held := s.play.rePushInFlight
	s.play.mu.Unlock()
	if held {
		t.Error("the early rescue kept the drop-recovery latch")
	}
}

// A recovery already running owns the speaker.
func TestPairWaitRescueStandsDownForARunningRecovery(t *testing.T) {
	s, rec, c := pairWaitServer(t, true, stBuffering)
	s.pairWaitRescueTest = true
	if !s.play.tryClaimRePush() {
		t.Fatal("could not take the latch")
	}
	s.evalPairWait(c)
	if rec.count() != 0 {
		t.Errorf("the early rescue ran beside another recovery: %v", rec.list())
	}
	if eps := pairWaitEpisodes(s); len(eps) != 1 || eps[0].Action != "stood down: a recovery is already running" {
		t.Errorf("episodes = %+v", eps)
	}
}

func TestPairWaitNotStuck(t *testing.T) {
	cases := []struct {
		name   string
		master bool
		state  [3]bool
		want   string
	}{
		{"a standalone speaker", false, stBuffering, "not in a pair or group"},
		{"a master that plays", true, stPlaying, "playing"},
		{"a master in standby", true, stStandby, "standby"},
	}
	for _, c := range cases {
		s, rec, cand := pairWaitServer(t, c.master, c.state)
		s.pairWaitRescueTest = true
		s.evalPairWait(cand)
		if rec.count() != 0 {
			t.Errorf("%s: commands sent: %v", c.name, rec.list())
		}
		eps := pairWaitEpisodes(s)
		if len(eps) != 1 || eps[0].Verdict != c.want || eps[0].Action != "" {
			t.Errorf("%s: episodes = %+v, want verdict %q and no action", c.name, eps, c.want)
		}
	}
}

// The cheap gates in front of the evaluation: a buffer below its cap, no
// Spotify attach, or no attach clock at all never start one.
func TestNoteBoxBufferFullGates(t *testing.T) {
	s := &Server{}
	s.NoteBoxBufferFull(time.Now(), "RBDecoded", 355538, 352800) // no attach clock: must not panic
	attach := time.Now().Add(-13 * time.Second)
	attached := false
	s.spotifyLastAttach = func() (time.Time, bool) { return attach, attached }
	s.NoteBoxBufferFull(time.Now(), "RBDecoded", 355538, 352800)
	attached = true
	s.NoteBoxBufferFull(time.Now(), "RBDecoded", 100, 352800)
	s.pairWait.mu.Lock()
	lines := s.pairWait.lines
	s.pairWait.mu.Unlock()
	if lines != 0 {
		t.Errorf("%d lines counted through the gates, want 0", lines)
	}
}

func TestPairWaitEpisodesAreBounded(t *testing.T) {
	var p pairWaitState
	for i := 0; i < pairWaitKeep+5; i++ {
		p.record(PairWaitEpisode{FullLines: i})
	}
	if len(p.episodes) != pairWaitKeep || p.episodes[0].FullLines != 5 {
		t.Errorf("kept %d episodes starting at %d", len(p.episodes), p.episodes[0].FullLines)
	}
}
