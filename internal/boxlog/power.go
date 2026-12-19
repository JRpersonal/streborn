package boxlog

import (
	"strings"
	"time"
)

// Wake signal: the firmware writes every standby and wake transition into
// its syslog ring, from two daemons. BoseApp's system controller (HSM) logs
// the state change itself ("ChangeState(On >> Standby)", "ChangeState(Standby
// >> ProductSrcChangeWaiting)"), and on the scm chassis scmmond adds its
// low-power notification ("SCMMOND_NETWORK_STANDBY" going down,
// "SCMMOND_WAKEUP_NETWORK_STANDBY" coming back) plus the sleep stages. That
// makes the ring a wake signal the agent can act on where the gabbo bus is
// silent: some chassis never send a powerStateUpdated frame, and the source
// change frame that stands in for it is lost while the WebSocket is between
// its idle recycles. The classifier below folds the several lines one
// transition produces into ONE PowerEvent; the agent dedupes it against what
// the bus reported (see cmd/agent). No timer, no probe, no NAND.
//
// Measured 2026-09-06 on a Portable/taigan: standby is logged by HSM first
// and by scmmond four seconds later (then the sleep stage); a wake is logged
// by scmmond first and by HSM one second later.
//
// scmmond's WAKEUP line is not always a wake. Field case #2591 (CineMate 120,
// SoundTouch Wireless Adapter, scm chassis): on every power-off scmmond goes
// down, up and down again inside the same second, while the system
// controller stays in Standby the whole time:
//
//	08:32:09 Scmmond  Low power notification from client: SCMMOND_NETWORK_STANDBY
//	08:32:09 Scmmond  Go Sleep stage 4 / sets processor clock to 300000
//	08:32:09 HSM      SysCtlr: HandleMessage(EVT_STANDBY) ... [ChangeState(On >> Standby) ...]
//	08:32:09 Scmmond  Low power notification from client: SCMMOND_WAKEUP_NETWORK_STANDBY
//	08:32:09 Scmmond  Go Sleep stage 5 / sets processor clock to 600000
//	08:32:09 Scmmond  Low power notification from client: SCMMOND_NETWORK_STANDBY
//	08:32:16 HSM      SysCtlr: HandleMessage(EVT_CURRENT_SOURCE) >> Standby
//
// A transition in the other direction is never folded, so the WAKEUP line
// became a wake event and the agent ran its standby-exit hooks against a
// speaker that had just gone to sleep. So a scmmond wake that arrives within
// powerDedupeWindow of a standby is not taken on its own word: it waits for
// the system controller, whose HSM wake line ("ChangeState(Standby >> ...)")
// a real power-on logs one second later on every chassis measured, and which
// then starts the wake transition itself. scmmond going down again is folded
// into the standby it never left. A scmmond wake later than that, the normal
// case, is delivered at once as before.

// PowerKind is the direction of a transition.
type PowerKind string

const (
	// PowerStandby is the speaker going to standby.
	PowerStandby PowerKind = "standby"
	// PowerWake is the speaker leaving standby.
	PowerWake PowerKind = "wake"
)

// PowerSource names the daemon whose line carried the transition.
type PowerSource string

const (
	// PowerSourceHSM is BoseApp's system controller state machine.
	PowerSourceHSM PowerSource = "hsm"
	// PowerSourceScmmond is the scm chassis power daemon.
	PowerSourceScmmond PowerSource = "scmmond"
)

// PowerEvent is one standby or wake transition read from the syslog ring.
type PowerEvent struct {
	Kind   PowerKind
	Source PowerSource
	// At is when the first line of the transition was read.
	At time.Time
	// Class is the raw class of that first line (standby, wake, power_event,
	// power_sleep).
	Class Class
	// AfterWake is set on a wake whose previous transition in the ring was a
	// wake too: no standby was logged in between, so as far as the ring can
	// tell the speaker never went to sleep. The CineMate's adapter logs such
	// a wake when its display controller leaves StandbyNoClock as STR's radio
	// takes over from the television (#2591, 2026-12-17 08:31:47); the
	// agent leaves it alone when the bus agrees the speaker was on.
	AfterWake bool
	// FirstOfRun is set on the first transition this reader delivers: its
	// memory of the ring starts empty with the agent, so it cannot tell
	// whether a standby came before. Right after an agent update the speaker
	// is usually on, and a wake line the CineMate's adapter logged then was
	// acted on as a power-on (#2591, v1.20.1 diagnostic: the start volume set
	// 340 ms after the listener set a level). The agent treats such a wake
	// like an AfterWake one: left alone when the bus says the speaker is on.
	FirstOfRun bool
}

// PowerHandler receives every deduplicated PowerEvent, on the reader's
// goroutine. It must return quickly; anything slow belongs in a goroutine of
// its own.
type PowerHandler func(PowerEvent)

// powerDedupeWindow is how long after the first line of a transition the
// other daemon's line about the same transition is folded into it. The
// measured spread is four seconds (HSM standby, then scmmond); the window
// is generous against a loaded box, and a transition in the other direction
// is never folded, so a quick off/on inside the window still yields both
// events.
const powerDedupeWindow = 10 * time.Second

// powerTransition maps a classified event to a transition. ok is false for
// the classes that carry no direction: "sets processor clock" and "Go Sleep
// stage" are logged both ways, and a low power notification with a client
// name that was never measured is left alone rather than guessed.
func powerTransition(ev Event) (kind PowerKind, source PowerSource, ok bool) {
	switch ev.Class {
	case ClassStandby:
		return PowerStandby, PowerSourceHSM, true
	case ClassWake:
		return PowerWake, PowerSourceHSM, true
	case ClassPowerEvent:
		switch {
		case strings.Contains(ev.Message, "SCMMOND_WAKEUP_NETWORK_STANDBY"):
			return PowerWake, PowerSourceScmmond, true
		case strings.Contains(ev.Message, "SCMMOND_NETWORK_STANDBY"):
			return PowerStandby, PowerSourceScmmond, true
		}
	case ClassPowerSleep:
		// "Go Sleep stage N" is logged on the way DOWN and on the way UP (the
		// Portable printed "Go Sleep stage 5" together with the WAKEUP
		// notification, 2026-09-06 22:32), so it carries no direction either.
		return "", "", false
	}
	return "", "", false
}

// powerEvent folds ev into the current transition. It returns the PowerEvent
// to deliver and true when ev is the FIRST line of a new transition; a line
// of the same direction inside powerDedupeWindow of that first line is a
// duplicate and is only counted. unconfirmed is how long after a standby a
// scmmond wake came that is left for the system controller to confirm (see
// the file comment); zero for every other line.
func (f *forensics) powerEvent(ev Event) (pev PowerEvent, deliver bool, unconfirmed time.Duration) {
	kind, source, ok := powerTransition(ev)
	if !ok {
		return PowerEvent{}, false, 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	since := ev.At.Sub(f.lastPower.At)
	if f.lastPower.Kind == kind && since < powerDedupeWindow {
		f.powerDuplicates++
		return PowerEvent{}, false, 0
	}
	if kind == PowerWake && source == PowerSourceScmmond &&
		f.lastPower.Kind == PowerStandby && since < powerDedupeWindow {
		// Not a transition: lastPower stays the standby, so scmmond going
		// down again folds into it, and the HSM wake line of a real power-on
		// still finds the direction changed and starts the wake itself.
		f.powerUnconfirmed++
		f.lastUnconfirmedWake = ev.At
		return PowerEvent{}, false, max(since, time.Nanosecond)
	}
	afterWake := kind == PowerWake && f.lastPower.Kind == PowerWake
	firstOfRun := f.lastPower.Kind == ""
	f.lastPower = PowerEvent{Kind: kind, Source: source, At: ev.At, Class: ev.Class}
	f.powerTransitions++
	pev = f.lastPower
	pev.AfterWake = afterWake
	pev.FirstOfRun = firstOfRun
	return pev, true, 0
}

// powerSnapshot is the wake-signal part of the box_syslog_events section.
func (f *forensics) powerSnapshot() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]any{
		"transitions": f.powerTransitions,
		"duplicates":  f.powerDuplicates,
		// scmmond wakes right after a standby that the system controller
		// never followed (#2591), left alone rather than acted on.
		"unconfirmedWakes": f.powerUnconfirmed,
	}
	if !f.lastUnconfirmedWake.IsZero() {
		out["lastUnconfirmedWakeAt"] = f.lastUnconfirmedWake.Format(time.RFC3339)
	}
	if f.lastPower.Kind != "" {
		out["lastKind"] = string(f.lastPower.Kind)
		out["lastSource"] = string(f.lastPower.Source)
		out["lastClass"] = string(f.lastPower.Class)
		out["lastAt"] = f.lastPower.At.Format(time.RFC3339)
	}
	return out
}

// SetPowerHandler installs the hook that receives one PowerEvent per standby
// or wake transition the firmware logs. Set before Run; a nil handler
// disables the hook.
func (r *Reader) SetPowerHandler(h PowerHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.powerHandler = h
}

// firePower runs the dedupe and hands a new transition to the hook.
func (r *Reader) firePower(ev Event) {
	pev, ok, unconfirmed := r.forensics.powerEvent(ev)
	if unconfirmed > 0 {
		// Once per power-off on the chassis that does this, never chronic.
		r.logger.Info("box power signal: scmmond reported a wake right after the standby, not acting on it unless the system controller logs the wake too",
			"sinceStandbyMs", unconfirmed.Milliseconds())
	}
	if !ok {
		return
	}
	r.mu.Lock()
	h := r.powerHandler
	r.mu.Unlock()
	if h != nil {
		h(pev)
	}
}
