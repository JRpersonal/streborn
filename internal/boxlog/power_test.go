package boxlog

import (
	"sync"
	"testing"
	"time"
)

// The measured lines of one standby and one wake, fed at their real spacing,
// yield exactly one event per transition.
func TestPowerEventsOnePerTransition(t *testing.T) {
	r := New(nil, nil, nil)
	var mu sync.Mutex
	var got []PowerEvent
	r.SetPowerHandler(func(ev PowerEvent) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	base := time.Date(2026, 9, 6, 18, 20, 1, 0, time.UTC)
	// Standby: HSM first, scmmond four seconds later, then the sleep stage
	// and the clock line one second after that.
	r.InjectLine(lineStandby, base)
	r.InjectLine(lineLowPower, base.Add(4*time.Second))
	r.InjectLine(lineSleepStage, base.Add(5*time.Second))
	r.InjectLine(lineClock, base.Add(5*time.Second))
	// Wake eleven minutes later: scmmond first, HSM one second after, and
	// the follow-up state change that is not a standby transition at all.
	wake := base.Add(11*time.Minute + 13*time.Second)
	r.InjectLine(lineLowPowerWake, wake)
	r.InjectLine(lineWake, wake.Add(time.Second))
	r.InjectLine(lineSrcChange, wake.Add(2*time.Second))

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("want exactly one standby and one wake event, got %d: %+v", len(got), got)
	}
	if got[0].Kind != PowerStandby || got[0].Source != PowerSourceHSM || got[0].Class != ClassStandby || !got[0].At.Equal(base) {
		t.Fatalf("standby event: %+v", got[0])
	}
	if got[1].Kind != PowerWake || got[1].Source != PowerSourceScmmond || got[1].Class != ClassPowerEvent || !got[1].At.Equal(wake) {
		t.Fatalf("wake event: %+v", got[1])
	}
	snap := r.EventsSnapshot()["powerSignal"].(map[string]any)
	// The sleep-stage line carries no direction, so it is neither a
	// transition nor a duplicate: two duplicates remain (the second HSM
	// standby line and the HSM wake line after the scmmond wake).
	if snap["transitions"] != uint64(2) || snap["duplicates"] != uint64(2) {
		t.Fatalf("snapshot counters: %+v", snap)
	}
	if snap["lastKind"] != "wake" || snap["lastSource"] != "scmmond" {
		t.Fatalf("snapshot last: %+v", snap)
	}
}

// A quick off/on inside the dedupe window is two transitions, not one: the
// direction change always breaks the fold.
func TestPowerEventsQuickOffOn(t *testing.T) {
	r := New(nil, nil, nil)
	var kinds []PowerKind
	r.SetPowerHandler(func(ev PowerEvent) { kinds = append(kinds, ev.Kind) })
	base := time.Date(2026, 9, 6, 18, 20, 1, 0, time.UTC)
	r.InjectLine(lineStandby, base)
	r.InjectLine(lineLowPowerWake, base.Add(2*time.Second))
	r.InjectLine(lineWake, base.Add(3*time.Second))
	r.InjectLine(lineStandby, base.Add(6*time.Second))
	r.InjectLine(lineLowPower, base.Add(9*time.Second))
	want := []PowerKind{PowerStandby, PowerWake, PowerStandby}
	if len(kinds) != len(want) {
		t.Fatalf("want %v, got %v", want, kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("want %v, got %v", want, kinds)
		}
	}
}

// Lines without a direction never produce an event, and a reader without a
// handler still counts the transition.
func TestPowerEventsNoDirection(t *testing.T) {
	for _, line := range []string{lineClock, lineSrcChange, lineWiFiStatus, lineBadURL} {
		l, ok := ParseLine(line)
		if !ok {
			t.Fatalf("parse %q", line)
		}
		class, _ := Classify(l)
		if _, _, ok := powerTransition(Event{Class: class, Message: l.Message}); ok {
			t.Fatalf("%q must not be a transition", line)
		}
	}
	r := New(nil, nil, nil)
	r.InjectLine(lineWake, time.Now())
	snap := r.EventsSnapshot()["powerSignal"].(map[string]any)
	if snap["transitions"] != uint64(1) {
		t.Fatalf("handlerless reader must still count: %+v", snap)
	}
}

// The power-off of field case #2591 (CineMate 120, SoundTouch Wireless
// Adapter, scm chassis), lines in the order and at the read times the bundle
// shows. scmmond goes down, up and down again inside one second while the
// system controller stays in Standby; the WAKEUP in the middle is not a wake.
const (
	cmNetStandby  = `Dec 17 08:32:09 soundtouch local0.info scmmond[1201]: [(001201):Scmmond:INFO]operator(): Low power notification from client: SCMMOND_NETWORK_STANDBY`
	cmNetWakeup   = `Dec 17 08:32:09 soundtouch local0.info scmmond[1201]: [(001201):Scmmond:INFO]operator(): Low power notification from client: SCMMOND_WAKEUP_NETWORK_STANDBY`
	cmStage4      = `Dec 17 08:32:09 soundtouch local0.info scmmond[1201]: [(001201):Scmmond:INFO]Go Sleep stage 4`
	cmStage5      = `Dec 17 08:32:09 soundtouch local0.info scmmond[1201]: [(001201):Scmmond:INFO]Go Sleep stage 5`
	cmClockDown   = `Dec 17 08:32:09 soundtouch local0.info scmmond[1201]: [(001201):Scmmond:INFO]SCMMonD sets processor clock to 300000`
	cmClockUp     = `Dec 17 08:32:09 soundtouch local0.info scmmond[1201]: [(001201):Scmmond:INFO]SCMMonD sets processor clock to 600000`
	cmDispStandby = `Dec 17 08:32:09 soundtouch local0.info BoseApp[1959]: [(002001):HSM:INFO]DisplayController: HandleMessage(EVT_SYSTEM_STATUS_STANDBY) >> OnShelby > OnPlayable > Main > Top [ChangeState(OnShelby >> StandbyNoClock), OnShelby(EXIT), OnPlayable(EXIT)] [Standby(ENTER), StandbyNoClock(ENTER), StandbyNoClock(START)]`
	cmDispClock   = `Dec 17 08:32:09 soundtouch local0.info BoseApp[1959]: [(002001):HSM:INFO]DisplayController: HandleMessage(EVT_SYSTEM_STATUS_STANDBY) >> StandbyNoClock > Standby > Main > Top [ChangeState(StandbyNoClock >> StandbyNoClock), StandbyNoClock(EXIT)] [StandbyNoClock(ENTER), StandbyNoClock(START)]`
	cmSysStandby  = `Dec 17 08:32:09 soundtouch local0.info BoseApp[1959]: [(002001):HSM:INFO]SysCtlr: HandleMessage(EVT_STANDBY) >> On > StdOpOn > StdOp [ChangeState(On >> Standby), On(EXIT), StdOpOn(EXIT)] [Standby(ENTER), Standby(START)]`
	cmStillOff    = `Dec 17 08:32:16 soundtouch local0.info BoseApp[1959]: [(002001):HSM:INFO]SysCtlr: HandleMessage(EVT_CURRENT_SOURCE) >> Standby`
	cmDispOn      = `Dec 16 19:41:15 soundtouch local0.info BoseApp[1959]: [(002001):HSM:INFO]DisplayController: HandleMessage(EVT_SYSTEM_STATUS_ON) >> StandbyNoClock > Standby [ChangeState(StandbyNoClock >> OnShelby), StandbyNoClock(EXIT), Standby(EXIT)] [OnPlayable(ENTER), OnShelby(ENTER), OnShelby(START)]`
	cmSysOn       = `Dec 16 19:41:15 soundtouch local0.info BoseApp[1959]: [(002001):HSM:INFO]SysCtlr: HandleMessage(EVT_LOCAL_SOURCE_IS_CURRENT_SOURCE) >> Standby > StdOp [ChangeState(Standby >> SrcDeactivate), Standby(EXIT)] [StdOpOn(ENTER), On(ENTER), SrcSelect(ENTER), SrcDeactivate(ENTER), SrcDeactivate(START)]`
)

type timedLine struct {
	ms   int
	line string
}

func collectPower(t *testing.T) (*Reader, func() []PowerEvent) {
	t.Helper()
	r := New(nil, nil, nil)
	var mu sync.Mutex
	var got []PowerEvent
	r.SetPowerHandler(func(ev PowerEvent) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	return r, func() []PowerEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]PowerEvent(nil), got...)
	}
}

func feed(r *Reader, base time.Time, lines []timedLine) {
	for _, l := range lines {
		r.InjectLine(l.line, base.Add(time.Duration(l.ms)*time.Millisecond))
	}
}

func TestPowerEventsScmmondBounceAtStandbyIsNoWake(t *testing.T) {
	sequences := map[string][]timedLine{
		// 2026-12-17 08:32:09: scmmond first; the agent acted on the WAKEUP
		// 18 ms after the system controller's standby line.
		"scmmond first": {
			{0, cmNetStandby}, {1, cmStage4}, {1, cmClockDown},
			{3, cmDispStandby}, {5, cmDispClock}, {7, cmSysStandby},
			{18, cmNetWakeup}, {19, cmDispClock}, {20, cmStage5}, {20, cmClockUp},
			{21, cmNetStandby}, {22, cmStage4}, {22, cmClockDown},
			{7000, cmStillOff},
		},
		// 2026-12-16 19:28:17: the system controller first, scmmond's
		// down-up-down a second later.
		"HSM first": {
			{0, cmDispStandby}, {1150, cmDispClock}, {1160, cmSysStandby},
			{1168, cmNetStandby}, {1170, cmStage4}, {1170, cmClockDown},
			{1179, cmNetWakeup}, {1180, cmStage5}, {1180, cmClockUp},
			{1185, cmNetStandby}, {1186, cmStage4}, {1186, cmClockDown},
		},
	}
	for name, seq := range sequences {
		r, got := collectPower(t)
		base := time.Date(2026, 12, 17, 8, 32, 9, 0, time.UTC)
		feed(r, base, seq)
		evs := got()
		if len(evs) != 1 || evs[0].Kind != PowerStandby {
			t.Fatalf("%s: want exactly the one standby, got %+v", name, evs)
		}
		snap := r.EventsSnapshot()["powerSignal"].(map[string]any)
		if snap["transitions"] != uint64(1) || snap["unconfirmedWakes"] != uint64(1) || snap["lastKind"] != "standby" {
			t.Fatalf("%s: snapshot %+v", name, snap)
		}
		if snap["lastUnconfirmedWakeAt"] == nil {
			t.Fatalf("%s: the held wake must be stamped for the bundle: %+v", name, snap)
		}

		// The same speaker switched on thirteen minutes later (19:41:15):
		// scmmond first, the system controller 0.6 s after. One wake, at
		// scmmond's line, as on every chassis before.
		on := base.Add(13 * time.Minute)
		feed(r, on, []timedLine{{0, cmNetWakeup}, {1, cmStage5}, {1, cmClockUp}, {617, cmDispOn}, {618, cmSysOn}})
		evs = got()
		if len(evs) != 2 || evs[1].Kind != PowerWake || evs[1].Source != PowerSourceScmmond || !evs[1].At.Equal(on) {
			t.Fatalf("%s: the real power-on must still be one wake, at once: %+v", name, evs)
		}
	}
}

// A real quick off/on on the same chassis: the power-on comes inside the
// window, so scmmond's WAKEUP waits for the system controller, whose line
// starts the wake. Exactly standby, wake.
func TestPowerEventsScmmondWakeConfirmedBySystemController(t *testing.T) {
	r, got := collectPower(t)
	base := time.Date(2026, 12, 17, 8, 32, 9, 0, time.UTC)
	feed(r, base, []timedLine{
		{0, cmNetStandby}, {1, cmStage4}, {1, cmClockDown}, {3, cmDispStandby}, {7, cmSysStandby},
		{18, cmNetWakeup}, {20, cmStage5}, {21, cmNetStandby}, {22, cmStage4},
		// the user switches it on again four seconds later
		{4000, cmNetWakeup}, {4001, cmStage5}, {4001, cmClockUp}, {4600, cmDispOn}, {4601, cmSysOn},
	})
	evs := got()
	if len(evs) != 2 || evs[0].Kind != PowerStandby || evs[1].Kind != PowerWake {
		t.Fatalf("want standby then wake, got %+v", evs)
	}
	if evs[1].Source != PowerSourceHSM || !evs[1].At.Equal(base.Add(4600*time.Millisecond)) {
		t.Fatalf("the wake must come from the system controller's line: %+v", evs[1])
	}
	snap := r.EventsSnapshot()["powerSignal"].(map[string]any)
	if snap["unconfirmedWakes"] != uint64(2) || snap["transitions"] != uint64(2) {
		t.Fatalf("snapshot %+v", snap)
	}
}

// A wake with no standby logged since the previous wake is marked AfterWake,
// so the agent can ask the bus whether the speaker was on all along (#2591:
// a CineMate's display leaving StandbyNoClock when STR's radio took over from
// the television). A wake after a standby never is.
func TestPowerEventsWakeAfterWakeIsMarked(t *testing.T) {
	r := New(nil, nil, nil)
	var mu sync.Mutex
	var got []PowerEvent
	r.SetPowerHandler(func(ev PowerEvent) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	base := time.Date(2026, 12, 17, 8, 25, 47, 0, time.UTC)
	r.InjectLine(lineStandby, base.Add(-8*time.Hour))
	r.InjectLine(lineWake, base)
	r.InjectLine(lineWake, base.Add(6*time.Minute))

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("want a standby and two wakes, got %d: %+v", len(got), got)
	}
	if got[1].Kind != PowerWake || got[1].AfterWake {
		t.Fatalf("the wake after a standby must not be marked: %+v", got[1])
	}
	if got[2].Kind != PowerWake || !got[2].AfterWake {
		t.Fatalf("the wake with no standby before it must be marked: %+v", got[2])
	}
}

// The reader's memory of the ring starts with the agent: the first transition
// it delivers is marked FirstOfRun, so the agent can ask the bus whether a
// wake right after an agent update is a power-on at all (#2591). Only the
// first one is.
func TestPowerEventsFirstOfRunIsMarked(t *testing.T) {
	r := New(nil, nil, nil)
	var mu sync.Mutex
	var got []PowerEvent
	r.SetPowerHandler(func(ev PowerEvent) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	base := time.Date(2026, 12, 19, 10, 2, 11, 0, time.UTC)
	r.InjectLine(lineWake, base)
	r.InjectLine(lineStandby, base.Add(time.Hour))
	r.InjectLine(lineWake, base.Add(2*time.Hour))

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("want three transitions, got %d: %+v", len(got), got)
	}
	if !got[0].FirstOfRun || got[0].AfterWake {
		t.Fatalf("the first wake of the run must be marked FirstOfRun only: %+v", got[0])
	}
	if got[1].FirstOfRun || got[2].FirstOfRun {
		t.Fatalf("only the first transition is the first of the run: %+v", got)
	}
}
