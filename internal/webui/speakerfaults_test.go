package webui

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/battery"
)

// noAnswer is the error a Portable whose battery gauge is dead answers on
// every read (field case 2026-12-06).
var noAnswer = battery.NoAnswer(0x0d, errors.New("remote I/O error"))

// battFaultRig fakes a Portable whose battery answers what out says, on a
// clock the test moves. read() is one read the way the watch makes it.
type battFaultRig struct {
	t   *testing.T
	s   *Server
	now time.Time
	out func() (battery.Reading, error)
}

func newBattFaultRig(t *testing.T) *battFaultRig {
	t.Helper()
	g := &battFaultRig{t: t, s: battServer(), now: time.Date(2026, 12, 6, 14, 0, 0, 0, time.UTC)}
	g.out = func() (battery.Reading, error) { return battery.Reading{}, noAnswer }
	fakeBattery(t, func() (battery.Reading, error) { return g.out() })
	old := batteryClock
	batteryClock = func() time.Time { return g.now }
	t.Cleanup(func() { batteryClock = old })
	return g
}

func (g *battFaultRig) read(after time.Duration) {
	g.now = g.now.Add(after)
	g.s.batteryNow(0)
}

func (g *battFaultRig) faulted() bool {
	for _, f := range g.s.SpeakerFaults() {
		if f.Code == FaultBatteryNoAnswer {
			return true
		}
	}
	return false
}

// The field case: every read since the agent started went unanswered. The
// fault rises once the run holds four reads over six minutes, not before.
func TestBatteryFaultRisesOnASilentBattery(t *testing.T) {
	g := newBattFaultRig(t)
	g.read(20 * time.Second) // the watch's first read
	for i := 0; i < 2; i++ {
		g.read(batteryWatchEvery)
		if g.faulted() {
			t.Fatalf("raised after %d reads over %v: too early", i+2, time.Duration(i+1)*batteryWatchEvery)
		}
	}
	g.read(batteryWatchEvery) // 4 reads over 6 minutes
	if !g.faulted() {
		t.Fatal("four unanswered reads over six minutes and no answer since start must raise the fault")
	}
	f := g.s.SpeakerFaults()[0]
	if f.Rule == "" || f.Evidence["unansweredInARow"] != 4 || f.Evidence["minutes"] != 6 || f.FirstSeen.IsZero() {
		t.Fatalf("fault record = %+v", f)
	}
	// More evidence refreshes the record, it does not raise a second one.
	g.read(batteryWatchEvery)
	if got := g.s.SpeakerFaults(); len(got) != 1 || got[0].Evidence["unansweredInARow"] != 5 || !got[0].RaisedAt.Equal(f.RaisedAt) {
		t.Fatalf("after one more read: %+v", got)
	}
}

// Many unanswered reads inside a minute (status polls right after a boot)
// are one moment, not a pattern: the time span is part of the rule.
func TestBatteryFaultNeedsTheTimeSpan(t *testing.T) {
	g := newBattFaultRig(t)
	for i := 0; i < 20; i++ {
		g.read(3 * time.Second)
	}
	if g.faulted() {
		t.Fatal("twenty reads inside a minute raised the fault")
	}
}

// A glitch never raises it: one good read anywhere since the start rules the
// fault out for the rest of the agent's run.
func TestBatteryFaultIgnoresAGlitch(t *testing.T) {
	g := newBattFaultRig(t)
	good := func() (battery.Reading, error) { return onBattery(80), nil }
	g.out = good
	g.read(20 * time.Second)
	g.out = func() (battery.Reading, error) { return battery.Reading{}, noAnswer }
	for i := 0; i < 10; i++ {
		g.read(batteryWatchEvery)
	}
	if g.faulted() {
		t.Fatal("a battery that answered once since start was reported as not answering")
	}
	// One unanswered read among good ones neither.
	g2 := newBattFaultRig(t)
	g2.out = good
	for i := 0; i < 6; i++ {
		if i == 3 {
			g2.out = func() (battery.Reading, error) { return battery.Reading{}, noAnswer }
		} else {
			g2.out = good
		}
		g2.read(batteryWatchEvery)
	}
	if g2.faulted() {
		t.Fatal("a single unanswered read raised the fault")
	}
}

// A failure that is not "nobody answers" (a busy bus) ends the run: it says
// nothing about the pack, so the count starts again.
func TestBatteryFaultRunBrokenByAnotherError(t *testing.T) {
	g := newBattFaultRig(t)
	g.read(20 * time.Second)
	g.read(batteryWatchEvery)
	g.out = func() (battery.Reading, error) {
		return battery.Reading{}, errors.New("battery: open bus: device busy")
	}
	g.read(batteryWatchEvery)
	g.out = func() (battery.Reading, error) { return battery.Reading{}, noAnswer }
	g.read(batteryWatchEvery)
	g.read(batteryWatchEvery)
	g.read(batteryWatchEvery)
	if g.faulted() {
		t.Fatal("the run counted across a different failure")
	}
	g.read(batteryWatchEvery)
	if !g.faulted() {
		t.Fatal("a fresh run of four over six minutes must raise it")
	}
}

// The fault clears itself the moment the battery answers, and says so in the
// debug section.
func TestBatteryFaultClearsWhenTheBatteryAnswers(t *testing.T) {
	g := newBattFaultRig(t)
	for i := 0; i < 5; i++ {
		g.read(batteryWatchEvery)
	}
	if !g.faulted() {
		t.Fatal("precondition: fault raised")
	}
	g.out = func() (battery.Reading, error) { return onBattery(64), nil }
	g.read(batteryWatchEvery)
	if g.faulted() {
		t.Fatal("a good read must clear the fault")
	}
	snap, _ := json.Marshal(g.s.SpeakerFaultsSnapshot())
	var got struct {
		Active  []SpeakerFault          `json:"active"`
		Cleared map[string]clearedFault `json:"cleared"`
	}
	if err := json.Unmarshal(snap, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Active) != 0 || got.Cleared[FaultBatteryNoAnswer].Why == "" {
		t.Fatalf("snapshot = %s", snap)
	}
	// And it does not come back on later failures: the battery has answered
	// since the start.
	g.out = func() (battery.Reading, error) { return battery.Reading{}, noAnswer }
	for i := 0; i < 6; i++ {
		g.read(batteryWatchEvery)
	}
	if g.faulted() {
		t.Fatal("the fault came back after the battery had answered")
	}
}

// The codes ride on /api/agent/version for the app and the phone page, and
// only while a fault is active.
func TestTheVersionEnvelopeCarriesSpeakerFaults(t *testing.T) {
	g := newBattFaultRig(t)
	get := func() map[string]string {
		w := httptest.NewRecorder()
		g.s.handleAgentVersion(w, httptest.NewRequest(http.MethodGet, "/api/agent/version", nil))
		var out map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if _, ok := get()["speakerFaults"]; ok {
		t.Fatal("a speaker without a fault reported one")
	}
	for i := 0; i < 5; i++ {
		g.read(batteryWatchEvery)
	}
	if got := get()["speakerFaults"]; got != FaultBatteryNoAnswer {
		t.Fatalf("speakerFaults = %q, want %q", got, FaultBatteryNoAnswer)
	}
}

// A battery that does not answer is not asked again on every status poll:
// inside the status poll's age a failed read stands.
func TestBatteryNotAskedAgainRightAfterAFailedRead(t *testing.T) {
	reads := 0
	fakeBattery(t, func() (battery.Reading, error) {
		reads++
		return battery.Reading{}, noAnswer
	})
	s := battServer()
	for i := 0; i < 10; i++ {
		if _, ok := s.batteryNow(batteryMaxAge); ok {
			t.Fatal("no reading is known")
		}
	}
	if reads != 1 {
		t.Fatalf("ten status polls made %d reads of a battery that does not answer", reads)
	}
	// The watch still reads on its own schedule.
	s.batteryNow(0)
	if reads != 2 {
		t.Fatalf("the watch's read was skipped (%d reads)", reads)
	}
}

// A speaker without a battery has no battery fault, whatever happens.
func TestNoBatteryNoFault(t *testing.T) {
	s := battServer()
	s.batteryNow(0)
	if len(s.SpeakerFaults()) != 0 || s.speakerFaultCodes() != "" {
		t.Fatal("a speaker without a battery reported a fault")
	}
}
