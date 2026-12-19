package main

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxws"
)

// newPowerTestHandler returns a handler whose two standby doors count their
// deliveries.
func newPowerTestHandler(strSource func() bool) (h *presetWsHandler, exits, entries *atomic.Int32) {
	exits, entries = new(atomic.Int32), new(atomic.Int32)
	h = &presetWsHandler{
		logger:            slog.Default(),
		resync:            newResyncAsks(),
		onStandbyExit:     func() { exits.Add(1) },
		onEnterStandby:    func() { entries.Add(1) },
		strSourceRecently: strSource,
	}
	return h, exits, entries
}

// waitCount polls an async counter briefly (the wake door runs its action in
// a goroutine).
func waitCount(t *testing.T, c *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for c.Load() < want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// Settle so a wrongly duplicated delivery has had time to land too.
	time.Sleep(30 * time.Millisecond)
	if got := c.Load(); got != want {
		t.Fatalf("want %d deliveries, got %d", want, got)
	}
}

func TestPowerGateSuppressesDuplicateWake(t *testing.T) {
	// Bus first, ring a moment later: one delivery.
	h, exits, _ := newPowerTestHandler(nil)
	h.OnStandbyExit(context.TODO())
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerWake, Source: boxlog.PowerSourceHSM, At: time.Now(), Class: boxlog.ClassWake})
	waitCount(t, exits, 1)
	snap := h.powerGate.snapshot()
	if snap["lastWakeSource"] != "gabbo" || snap["syslogDuplicates"] != uint64(1) {
		t.Fatalf("snapshot after bus-first wake: %+v", snap)
	}

	// Ring first, bus a moment later: still one delivery, credited to syslog.
	h, exits, _ = newPowerTestHandler(nil)
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerWake, Source: boxlog.PowerSourceScmmond, At: time.Now(), Class: boxlog.ClassPowerEvent})
	h.OnStandbyExit(context.TODO())
	waitCount(t, exits, 1)
	snap = h.powerGate.snapshot()
	if snap["lastWakeSource"] != "syslog" || snap["gabboDuplicates"] != uint64(1) || snap["syslogDelivered"] != uint64(1) {
		t.Fatalf("snapshot after ring-first wake: %+v", snap)
	}
}

func TestPowerGateDeliversLoneSyslogWake(t *testing.T) {
	h, exits, _ := newPowerTestHandler(nil)
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerWake, Source: boxlog.PowerSourceHSM, At: time.Now(), Class: boxlog.ClassWake})
	waitCount(t, exits, 1)
	if !h.resync.ask.Load() {
		t.Fatal("a syslog wake must schedule the key re-sync exactly as a bus standby exit does")
	}
	snap := h.powerGate.snapshot()
	if snap["lastWakeSource"] != "syslog" || snap["lastWakeSeen"].(map[string]string)["gabbo"] != "" {
		t.Fatalf("snapshot after lone syslog wake: %+v", snap)
	}
}

func TestPowerGateWindowExpires(t *testing.T) {
	h := &presetWsHandler{logger: slog.Default()}
	now := time.Now()
	if ok, _, _ := h.powerGate.admit(powerSignalWake, originGabbo, now); !ok {
		t.Fatal("first report must pass")
	}
	if ok, prev, _ := h.powerGate.admit(powerSignalWake, originSyslog, now.Add(powerSignalWindow-time.Millisecond)); ok || prev != originGabbo {
		t.Fatalf("report inside the window must be a duplicate of gabbo, ok=%v prev=%q", ok, prev)
	}
	// Same-origin repeats pass (the bus handlers keep their own debounce).
	if ok, _, _ := h.powerGate.admit(powerSignalWake, originGabbo, now.Add(time.Second)); !ok {
		t.Fatal("a same-origin repeat must not be gated")
	}
	if ok, _, _ := h.powerGate.admit(powerSignalWake, originSyslog, now.Add(time.Second+powerSignalWindow)); !ok {
		t.Fatal("report at the window edge is a new transition")
	}
}

func TestPowerGateStandbyFollowsDispatcherGate(t *testing.T) {
	// STR's source was not active: the ring's standby is noted, not acted on.
	h, _, entries := newPowerTestHandler(func() bool { return false })
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerStandby, Source: boxlog.PowerSourceHSM, At: time.Now(), Class: boxlog.ClassStandby})
	waitCount(t, entries, 0)
	snap := h.powerGate.snapshot()
	if snap["lastStandbySource"] != "" || snap["lastStandbySeen"].(map[string]string)["syslog"] == "" {
		t.Fatalf("ungated standby must be seen but not delivered: %+v", snap)
	}

	// STR's source was active: delivered once, and the bus frame that
	// follows is the duplicate.
	h, _, entries = newPowerTestHandler(func() bool { return true })
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerStandby, Source: boxlog.PowerSourceScmmond, At: time.Now(), Class: boxlog.ClassPowerSleep})
	h.OnEnterStandby(context.TODO())
	waitCount(t, entries, 1)
	snap = h.powerGate.snapshot()
	if snap["lastStandbySource"] != "syslog" || snap["gabboDuplicates"] != uint64(1) {
		t.Fatalf("snapshot after ring-first standby: %+v", snap)
	}
}

// newLiveBusHandler is newPowerTestHandler with the gabbo socket reported up
// and the hold shortened so a silent bus is a matter of milliseconds.
func newLiveBusHandler(t *testing.T) (h *presetWsHandler, exits, entries *atomic.Int32) {
	t.Helper()
	prev := standbyHoldForBus
	standbyHoldForBus = 40 * time.Millisecond
	t.Cleanup(func() { standbyHoldForBus = prev })
	h, exits, entries = newPowerTestHandler(func() bool { return true })
	h.busLive = func() bool { return true }
	return h, exits, entries
}

func TestPowerGateHoldsRingStandbyForLiveBus(t *testing.T) {
	// Ring reads the HSM line first, the bus frame lands a moment later: the
	// BUS acts (it carries the key stamp the standby classifier reads) and the
	// ring's copy is the duplicate. Exactly one delivery, credited to gabbo.
	h, _, entries := newLiveBusHandler(t)
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerStandby, Source: boxlog.PowerSourceHSM, At: time.Now(), Class: boxlog.ClassStandby})
	snap := h.powerGate.snapshot()
	if snap["standbyHeld"] != true || snap["lastStandbySource"] != "" || entries.Load() != 0 {
		t.Fatalf("ring standby must be held, not delivered, while the bus is up: %+v entries=%d", snap, entries.Load())
	}
	h.OnEnterStandby(context.TODO())
	waitCount(t, entries, 1)
	snap = h.powerGate.snapshot()
	if snap["lastStandbySource"] != "gabbo" || snap["syslogDuplicates"] != uint64(1) || snap["syslogHeldForBus"] != uint64(1) ||
		snap["standbyHeld"] != false || snap["gabboDuplicates"] != uint64(0) {
		t.Fatalf("snapshot after ring-then-bus standby with a live bus: %+v", snap)
	}
	if snap["lastStandbySeen"].(map[string]string)["syslog"] == "" {
		t.Fatalf("the held ring report must still count as seen: %+v", snap)
	}
}

func TestPowerGateReleasesHeldStandbyWhenBusStaysSilent(t *testing.T) {
	// Socket up, but this chassis never sends the frame: after the hold the
	// ring's report goes through the door on its own.
	h, _, entries := newLiveBusHandler(t)
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerStandby, Source: boxlog.PowerSourceScmmond, At: time.Now(), Class: boxlog.ClassPowerSleep})
	waitCount(t, entries, 1)
	snap := h.powerGate.snapshot()
	if snap["lastStandbySource"] != "syslog" || snap["syslogDelivered"] != uint64(1) || snap["standbyHeld"] != false {
		t.Fatalf("snapshot after a held standby the bus never reported: %+v", snap)
	}
	// The bus frame that arrives late is now the duplicate, as before.
	h.OnEnterStandby(context.TODO())
	waitCount(t, entries, 1)
	if snap = h.powerGate.snapshot(); snap["gabboDuplicates"] != uint64(1) {
		t.Fatalf("late bus frame must be the duplicate: %+v", snap)
	}
}

func TestPowerGateWakeSupersedesHeldStandby(t *testing.T) {
	// Quick off/on: a wake inside the hold means the box is on again, so the
	// held standby must never be delivered late against a running box.
	for _, wakeVia := range []string{"syslog", "gabbo"} {
		h, exits, entries := newLiveBusHandler(t)
		h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerStandby, Source: boxlog.PowerSourceHSM, At: time.Now(), Class: boxlog.ClassStandby})
		if wakeVia == "syslog" {
			h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerWake, Source: boxlog.PowerSourceHSM, At: time.Now(), Class: boxlog.ClassWake})
		} else {
			h.OnStandbyExit(context.TODO())
		}
		waitCount(t, exits, 1)
		time.Sleep(3 * standbyHoldForBus)
		if entries.Load() != 0 {
			t.Fatalf("wake via %s: held standby delivered after the box woke", wakeVia)
		}
		snap := h.powerGate.snapshot()
		if snap["standbyHeld"] != false || snap["syslogDuplicates"] != uint64(0) || snap["lastStandbySource"] != "" {
			t.Fatalf("wake via %s: superseded hold must be dropped, not counted as a duplicate: %+v", wakeVia, snap)
		}
	}
}

func TestPowerGateRingStandbyDeliversAtOnceWhileBusDown(t *testing.T) {
	// Socket between its idle recycles: nothing else will report, so the ring
	// acts immediately, exactly as with no bus wired at all.
	h, _, entries := newPowerTestHandler(func() bool { return true })
	h.busLive = func() bool { return false }
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerStandby, Source: boxlog.PowerSourceHSM, At: time.Now(), Class: boxlog.ClassStandby})
	waitCount(t, entries, 1)
	if snap := h.powerGate.snapshot(); snap["lastStandbySource"] != "syslog" || snap["syslogHeldForBus"] != uint64(0) {
		t.Fatalf("bus down: ring standby must deliver without a hold: %+v", snap)
	}
}

// Field case #2591 end to end: the CineMate's power-off lines, read by the
// real ring reader and handed to the real door. scmmond's WAKEUP between its
// two NETWORK_STANDBY lines used to reach the wake door 18 ms after the
// standby (preset self-heal scheduled, wake hooks run against a sleeping
// speaker) and to cut the standby in two. Now: no standby exit, and the one
// standby goes through the door once.
func TestPowerGateCineMateStandbyBounceIsNoWake(t *testing.T) {
	h, exits, entries := newLiveBusHandler(t)
	r := boxlog.New(slog.Default(), nil, nil)
	r.SetPowerHandler(h.OnBoxPowerEvent)
	const host = "Dec 17 08:32:09 soundtouch local0.info "
	lines := []string{
		host + `scmmond[1201]: [(001201):Scmmond:INFO]operator(): Low power notification from client: SCMMOND_NETWORK_STANDBY`,
		host + `scmmond[1201]: [(001201):Scmmond:INFO]Go Sleep stage 4`,
		host + `BoseApp[1959]: [(002001):HSM:INFO]DisplayController: HandleMessage(EVT_SYSTEM_STATUS_STANDBY) >> OnShelby > OnPlayable > Main > Top [ChangeState(OnShelby >> StandbyNoClock), OnShelby(EXIT), OnPlayable(EXIT)] [Standby(ENTER), StandbyNoClock(ENTER), StandbyNoClock(START)]`,
		host + `BoseApp[1959]: [(002001):HSM:INFO]SysCtlr: HandleMessage(EVT_STANDBY) >> On > StdOpOn > StdOp [ChangeState(On >> Standby), On(EXIT), StdOpOn(EXIT)] [Standby(ENTER), Standby(START)]`,
		host + `scmmond[1201]: [(001201):Scmmond:INFO]operator(): Low power notification from client: SCMMOND_WAKEUP_NETWORK_STANDBY`,
		host + `scmmond[1201]: [(001201):Scmmond:INFO]Go Sleep stage 5`,
		host + `scmmond[1201]: [(001201):Scmmond:INFO]SCMMonD sets processor clock to 600000`,
		host + `scmmond[1201]: [(001201):Scmmond:INFO]operator(): Low power notification from client: SCMMOND_NETWORK_STANDBY`,
		host + `scmmond[1201]: [(001201):Scmmond:INFO]Go Sleep stage 4`,
	}
	for _, l := range lines {
		r.InjectLine(l, time.Now())
	}
	waitCount(t, entries, 1)
	time.Sleep(3 * standbyHoldForBus)
	if got := exits.Load(); got != 0 {
		t.Fatalf("scmmond's bounce at standby reached the wake door %d times", got)
	}
	if got := entries.Load(); got != 1 {
		t.Fatalf("the one standby must go through the door once, got %d", got)
	}
	if h.resync.ask.Load() {
		t.Fatal("no key re-sync may be asked of a speaker that just went to standby")
	}
	snap := h.powerGate.snapshot()
	if snap["lastWakeSource"] != "" || snap["syslogHeldForBus"] != uint64(1) {
		t.Fatalf("snapshot after the CineMate power-off: %+v", snap)
	}
}

// Field case #2591, 2026-12-17: the television switched the CineMate on at
// 08:25 (a real wake, logged by scmmond and the system controller), and at
// 08:31 STR's radio took over from the television. The adapter's display
// controller then left StandbyNoClock, which the ring reads as a wake,
// although the speaker had been on LOCAL for six minutes. Acting on it ran the
// standby-exit hooks: the start volume was set again as for a power-on and
// overruled the station's learned level. With the bus saying the speaker was
// on, that second wake is no power-on.
func TestPowerGateCineMateDisplayWakeWhileOnIsNoWake(t *testing.T) {
	const host = "Dec 17 08:25:47 soundtouch local0.info "
	realWake := []string{
		host + `scmmond[1201]: [(001201):Scmmond:INFO]operator(): Low power notification from client: SCMMOND_WAKEUP_NETWORK_STANDBY`,
		host + `BoseApp[2016]: [(002001):HSM:INFO]SysCtlr: HandleMessage(EVT_LOCAL_SOURCE_IS_CURRENT_SOURCE) >> Standby > StdOp [ChangeState(Standby >> SrcDeactivate), Standby(EXIT)] [StdOpOn(ENTER), On(ENTER), SrcSelect(ENTER), SrcDeactivate(ENTER), SrcDeactivate(START)]`,
	}
	const later = "Dec 17 08:31:47 soundtouch local0.info "
	displayWake := later + `BoseApp[2016]: [(002001):HSM:INFO]DisplayController: HandleMessage(EVT_NOW_PLAYING_UPDATED) >> StandbyNoClock > Standby [ChangeState(StandbyNoClock >> LoadingPleaseWait), StandbyNoClock(EXIT), Standby(EXIT)] [OnPlayable(ENTER), LoadingPleaseWait(ENTER), LoadingPleaseWait(START)]`

	for _, tc := range []struct {
		name      string
		busAwake  func(time.Duration) (string, bool)
		wantExits int32
	}{
		{"bus has the speaker on LOCAL", func(time.Duration) (string, bool) { return "LOCAL_INTERNET_RADIO", true }, 1},
		{"bus does not know", nil, 2},
		{"bus saw a standby flap moments ago", func(time.Duration) (string, bool) { return "LOCAL", false }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, exits, _ := newLiveBusHandler(t)
			if tc.busAwake != nil {
				// The television's real power-on at 08:25 came with the bus's
				// own STANDBY -> LOCAL flap, so the bus did not report the
				// speaker as on for it (AwakeFor's flap window); only later.
				h.busAwakeFor = func(d time.Duration) (string, bool) {
					src, on := tc.busAwake(d)
					return src, on && exits.Load() > 0
				}
			}
			r := boxlog.New(slog.Default(), nil, nil)
			r.SetPowerHandler(h.OnBoxPowerEvent)
			t0 := time.Now().Add(-6 * time.Minute)
			for _, l := range realWake {
				r.InjectLine(l, t0)
			}
			waitCount(t, exits, 1)
			// Past the bus/ring duplicate window, so only the new check can
			// hold the second one back.
			h.powerGate.mu.Lock()
			h.powerGate.entries[powerSignalWake].deliveredAt = time.Now().Add(-time.Minute)
			h.powerGate.mu.Unlock()
			r.InjectLine(displayWake, time.Now())
			waitCount(t, exits, tc.wantExits)
		})
	}
}

// A wake after a logged standby is a power-on whatever the bus last said: the
// bus misses frames between its recycles, so a stale "on" must not swallow it.
func TestPowerGateWakeAfterStandbyIsAlwaysDelivered(t *testing.T) {
	h, exits, _ := newLiveBusHandler(t)
	h.busAwakeFor = func(time.Duration) (string, bool) { return "LOCAL", true }
	h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerWake, Source: boxlog.PowerSourceHSM, At: time.Now(), Class: boxlog.ClassWake})
	waitCount(t, exits, 1)
}

// The first wake of an agent run has no ring memory before it (#2591, v1.20.1
// diagnostic: right after an agent update the adapter logged a wake, the
// power-on watch set the start volume 340 ms after the listener set a
// level). It is left alone when the bus has the speaker on, and delivered
// when the bus does not say so.
func TestPowerGateFirstWakeOfARunAsksTheBus(t *testing.T) {
	const host = "Dec 19 10:02:11 soundtouch local0.info "
	displayWake := host + `BoseApp[2016]: [(002001):HSM:INFO]DisplayController: HandleMessage(EVT_NOW_PLAYING_UPDATED) >> StandbyNoClock > Standby [ChangeState(StandbyNoClock >> LoadingPleaseWait), StandbyNoClock(EXIT), Standby(EXIT)] [OnPlayable(ENTER), LoadingPleaseWait(ENTER), LoadingPleaseWait(START)]`
	for _, tc := range []struct {
		name      string
		busAwake  func(time.Duration) (string, bool)
		wantExits int32
	}{
		{"bus has the speaker on", func(time.Duration) (string, bool) { return "LOCAL_INTERNET_RADIO", true }, 0},
		{"bus does not know yet", func(time.Duration) (string, bool) { return "", false }, 1},
		{"bus not wired", nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, exits, _ := newLiveBusHandler(t)
			h.busAwakeFor = tc.busAwake
			r := boxlog.New(slog.Default(), nil, nil)
			r.SetPowerHandler(h.OnBoxPowerEvent)
			r.InjectLine(displayWake, time.Now())
			waitCount(t, exits, tc.wantExits)
		})
	}
}

// The reconnect probe's /now_playing read seeds the bus's source tracker,
// which an agent restart left empty (#2591). The real tracker takes the seed
// once and keeps it over a later seed; an unwired handler does nothing.
func TestReconnectProbeSeedsTheBusSource(t *testing.T) {
	c := boxws.New(slog.New(slog.DiscardHandler), "ws://192.0.2.1:8080/", &presetWsHandler{logger: slog.Default()})
	var seeded []string
	h := &presetWsHandler{logger: slog.Default(), seedBusSource: func(src string) bool {
		seeded = append(seeded, src)
		return c.SeedSource(src)
	}}
	h.seedProbeSource("LOCAL")
	h.seedProbeSource("STANDBY")
	if len(seeded) != 2 || seeded[0] != "LOCAL" {
		t.Fatalf("seeded %q, want the probe's sources handed on", seeded)
	}
	if c.SeedSource("UPNP") {
		t.Fatal("the tracker did not keep the probe's first seed")
	}
	(&presetWsHandler{logger: slog.Default()}).seedProbeSource("LOCAL")
}
