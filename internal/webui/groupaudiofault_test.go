package webui

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

// The follower's line of #2300, as boxlog hands it over.
const slaveFailure = "ElementRequested - PlaybackFailure ERROR_SLAVE_PLAYBACK_FAILURE : session 3"

const (
	selfID   = "AABBCCDDEEFF"
	otherID  = "112233445566"
	thirdID  = "665544332211"
	selfBoxI = "A0B1C2D3E4F5"
)

// groupAudioRig fakes a speaker with known ids, its zone frames and its
// syslog failures, on a clock the test moves.
type groupAudioRig struct {
	t   *testing.T
	s   *Server
	now time.Time
}

func newGroupAudioRig(t *testing.T) *groupAudioRig {
	t.Helper()
	g := &groupAudioRig{
		t:   t,
		s:   &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		now: time.Date(2026, 12, 6, 13, 30, 0, 0, time.UTC),
	}
	oldClock := faultClock
	faultClock = func() time.Time { return g.now }
	oldID := agentIdentityFn
	agentIdentityFn = func() (string, string) { return selfID, selfBoxI }
	t.Cleanup(func() {
		faultClock = oldClock
		agentIdentityFn = oldID
	})
	return g
}

func (g *groupAudioRig) zone(master string) { g.s.NoteBoxZoneState(master) }

func (g *groupAudioRig) fail(after time.Duration) {
	g.now = g.now.Add(after)
	g.s.NoteBoxPlayFailure(slaveFailure, false)
}

func (g *groupAudioRig) wait(d time.Duration) { g.now = g.now.Add(d) }

func (g *groupAudioRig) fault() (SpeakerFault, bool) {
	for _, f := range g.s.SpeakerFaults() {
		if f.Code == FaultGroupAudioLost {
			return f, true
		}
	}
	return SpeakerFault{}, false
}

func (g *groupAudioRig) faulted() bool {
	_, ok := g.fault()
	return ok
}

// The field case: a follower losing the stream every ~150 s. The second
// failure inside ten minutes raises the fault, as a notice with its rule.
func TestGroupAudioFaultRisesOnTheSecondFailureAsFollower(t *testing.T) {
	g := newGroupAudioRig(t)
	g.zone(otherID)
	g.fail(4 * time.Minute)
	if g.faulted() {
		t.Fatal("one failure raised the fault")
	}
	g.fail(153 * time.Second)
	f, ok := g.fault()
	if !ok {
		t.Fatal("two slave failures within ten minutes as a follower must raise the fault")
	}
	if f.Rule == "" || f.Evidence["failures"] != 2 || f.Evidence["inTenMinutes"] != 2 || f.Evidence["lastGapSeconds"] != 153 {
		t.Fatalf("fault record = %+v", f)
	}
	if !f.FirstSeen.Equal(f.LastSeen.Add(-153 * time.Second)) {
		t.Fatalf("first seen %v, last seen %v: want the first failure", f.FirstSeen, f.LastSeen)
	}
	if got := g.s.speakerFaultCodes(); got != FaultGroupAudioLost {
		t.Fatalf("speakerFaults = %q", got)
	}
	// A third refreshes the record, it does not raise a second one.
	g.fail(153 * time.Second)
	if got := g.s.SpeakerFaults(); len(got) != 1 || got[0].Evidence["failures"] != 3 || !got[0].RaisedAt.Equal(f.RaisedAt) ||
		!got[0].FirstSeen.Equal(f.FirstSeen) {
		t.Fatalf("after a third failure: %+v", got)
	}
}

// One failure is a glitch, and two that are more than ten minutes apart are
// two glitches.
func TestGroupAudioFaultNeedsTwoWithinTenMinutes(t *testing.T) {
	g := newGroupAudioRig(t)
	g.zone(otherID)
	g.fail(time.Minute)
	g.fail(groupAudioWindow + time.Second)
	if g.faulted() {
		t.Fatal("two failures more than ten minutes apart raised the fault")
	}
	g.fail(time.Minute)
	if !g.faulted() {
		t.Fatal("the next failure inside the window must raise it")
	}
}

// The MASTER of a stereo pair or a group logs the same words when its
// partner never decodes (#2228). That is not this fault.
func TestGroupAudioFaultNotOnTheMaster(t *testing.T) {
	for _, master := range []string{selfID, selfBoxI, "aabbccddeeff"} {
		g := newGroupAudioRig(t)
		g.zone(master)
		for i := 0; i < 5; i++ {
			g.fail(time.Minute)
		}
		if g.faulted() {
			t.Fatalf("zone led by %q (this speaker) raised the fault", master)
		}
	}
}

// Not in a zone, a role nobody can tell (no own id), another failure kind,
// or a line replayed from the ring: nothing counts.
func TestGroupAudioFaultIgnoresWhatIsNotAFollowerLosingSound(t *testing.T) {
	g := newGroupAudioRig(t)
	for i := 0; i < 3; i++ {
		g.fail(time.Minute)
	}
	if g.faulted() {
		t.Fatal("a speaker in no zone raised the fault")
	}

	g = newGroupAudioRig(t)
	agentIdentityFn = func() (string, string) { return "", "" }
	g.zone(otherID)
	for i := 0; i < 3; i++ {
		g.fail(time.Minute)
	}
	if g.faulted() {
		t.Fatal("a speaker that cannot tell its role raised the fault")
	}

	g = newGroupAudioRig(t)
	g.zone(otherID)
	for i := 0; i < 3; i++ {
		g.now = g.now.Add(time.Minute)
		g.s.NoteBoxPlayFailure("ElementRequested - PlaybackFailure ERROR_NO_DECODED_DATA : session 1", false)
		g.s.NoteBoxPlayFailure(slaveFailure, true)
	}
	if g.faulted() {
		t.Fatal("another failure kind or a replayed line raised the fault")
	}
}

// A failure that arrives right after the zone dissolved (the field log has
// one 100 ms after the dissolve) is not counted as a follower's.
func TestGroupAudioFaultClearsWhenTheZoneDissolves(t *testing.T) {
	g := newGroupAudioRig(t)
	g.zone(otherID)
	g.fail(time.Minute)
	g.fail(time.Minute)
	if !g.faulted() {
		t.Fatal("setup: no fault")
	}
	g.zone("")
	if g.faulted() {
		t.Fatal("the fault outlived the zone")
	}
	g.fail(100 * time.Millisecond)
	g.zone(otherID)
	g.fail(time.Minute)
	if g.faulted() {
		t.Fatal("the evidence outlived the zone: one new failure raised the fault again")
	}
	snap, _ := g.s.SpeakerFaultsSnapshot().(map[string]any)
	cleared, _ := snap["cleared"].(map[string]clearedFault)
	if cleared[FaultGroupAudioLost].Why != "the zone dissolved" {
		t.Fatalf("cleared = %+v", cleared)
	}
}

// Leading the zone now, or following another main speaker (another path):
// the fault ends with the role it was about.
func TestGroupAudioFaultClearsOnRoleChange(t *testing.T) {
	g := newGroupAudioRig(t)
	g.zone(otherID)
	g.fail(time.Minute)
	g.fail(time.Minute)
	g.zone(selfID)
	if g.faulted() {
		t.Fatal("the fault stayed after this speaker became the master")
	}

	g = newGroupAudioRig(t)
	g.zone(otherID)
	g.fail(time.Minute)
	g.fail(time.Minute)
	g.zone(otherID) // a member joined: same master, same path
	if !g.faulted() {
		t.Fatal("a repeated frame naming the same master cleared the fault")
	}
	g.zone(thirdID)
	if g.faulted() {
		t.Fatal("the fault stayed after the speaker followed another main speaker")
	}

	// The own id arrives late: the zone frame named this speaker's firmware
	// id before the agent knew it. Once known, it was never a follower.
	g = newGroupAudioRig(t)
	agentIdentityFn = func() (string, string) { return selfID, "" }
	g.zone(selfBoxI)
	g.fail(time.Minute)
	g.fail(time.Minute)
	if !g.faulted() {
		t.Fatal("setup: no fault with the firmware id unknown")
	}
	agentIdentityFn = func() (string, string) { return selfID, selfBoxI }
	if g.faulted() {
		t.Fatal("the fault stayed once the firmware id showed this speaker leads")
	}
}

// Fifteen minutes without a new failure: the path holds again. Checked when
// the list is read, on the clock it is read at.
func TestGroupAudioFaultClearsAfterFifteenQuietMinutes(t *testing.T) {
	g := newGroupAudioRig(t)
	g.zone(otherID)
	g.fail(time.Minute)
	g.fail(time.Minute)
	g.wait(groupAudioQuiet - time.Second)
	if !g.faulted() {
		t.Fatal("cleared before fifteen quiet minutes")
	}
	// A single failure in between keeps it standing.
	g.fail(time.Second)
	g.wait(groupAudioQuiet - time.Second)
	if !g.faulted() {
		t.Fatal("a failure inside the quiet spell did not keep the fault")
	}
	g.wait(time.Second)
	if g.faulted() {
		t.Fatal("still raised after fifteen minutes without a failure")
	}
	// After the quiet clear one failure is a glitch again.
	g.fail(time.Minute)
	if g.faulted() {
		t.Fatal("one failure after the quiet clear raised the fault again")
	}
}

func TestZoneFollower(t *testing.T) {
	cases := []struct {
		master        string
		self          []string
		follower, kno bool
	}{
		{"", []string{selfID}, false, false},
		{otherID, nil, false, false},
		{otherID, []string{"", " "}, false, false},
		{otherID, []string{selfID}, true, true},
		{selfID, []string{selfID}, false, true},
		{" aabbccddeeff ", []string{"", selfID}, false, true},
		{selfBoxI, []string{selfID, selfBoxI}, false, true},
	}
	for _, c := range cases {
		f, k := zoneFollower(c.master, c.self...)
		if f != c.follower || k != c.kno {
			t.Errorf("zoneFollower(%q, %q) = %v, %v; want %v, %v", c.master, c.self, f, k, c.follower, c.kno)
		}
	}
}
