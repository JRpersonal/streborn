package boxlog

import (
	"strings"
	"time"
)

// The system controller's boot.
//
// BoseApp's system controller (SysCtlr) is an HSM that starts in Bootup and
// leaves it within a minute or two of a power-on, logging the move:
//
//	SysCtlr: HandleMessage(EVT_SYSTEM_SW_UPDATE_VALIDATE_STATUS) >> Bootup [ChangeState(Bootup >> Standby), Bootup(EXIT)] [StdOp(ENTER), Standby(ENTER), Standby(START)]
//
// Field case #2396 (ST10, BCO chassis, wired, box up 12 days): it never did.
// The speaker's web API answered, but /info returned 1037
// DEVICE_UNABLE_TO_RESPOND_NOT_READY, every select 1045, and nothing played,
// AirPlay included. The ring kept repeating
//
//	SYSCTRL-BOOTUP-STATE:ERROR EVT_SYSTEM_DEVICE_INFO cannot be processed, sending DEVICE_UNABLE_TO_RESPOND_NOT_READY
//	SYSCTRL-BOOTUP-STATE:WARNING CSysCtlrBootupState - Unhandled message( returning error ) = EVT_CURRENT_SOURCE
//	HSM:INFO SysCtlr: HandleMessage(EVT_SYSTEM_DEVICE_INFO) >> Bootup
//
// The reader hands each such line to a hook, as "still in Bootup" or "past
// Bootup"; the webui's bose-not-started fault (webui/bootstuck.go) decides
// what a run of them means. A normal boot logs the same Bootup lines for its
// first minute or two, so a single line is never a verdict.

// SysCtlrBoot is one system-controller line read as a boot verdict.
type SysCtlrBoot struct {
	// Stuck is true for a line that shows the controller still in Bootup,
	// false for one that shows it past (or leaving) Bootup.
	Stuck bool
	At    time.Time
	// Backlog is set for a line logread replayed from the ring at its
	// (re)start: history, not the controller's state now.
	Backlog bool
}

// SysCtlrBootHandler receives each one, on the reader's goroutine, so it must
// return quickly.
type SysCtlrBootHandler func(SysCtlrBoot)

// SetSysCtlrBootHandler installs the hook. Set before Run; nil disables it.
func (r *Reader) SetSysCtlrBootHandler(h SysCtlrBootHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sysCtlrBootHandler = h
}

// sysCtlrBootLine reads one ring line. ok is false for every line that says
// nothing about the system controller's boot (the vast majority: two
// substring checks decide that). Works on the raw logread line and on the
// bundle's tail form alike, since both carry the facility and the message
// verbatim.
func sysCtlrBootLine(line string) (stuck, ok bool) {
	if strings.Contains(line, "SYSCTRL-BOOTUP-STATE") {
		// The Bootup state refusing work: the 1037 behind /info, and the
		// messages it has no handler for (now_playing's source, setup).
		if strings.Contains(line, "DEVICE_UNABLE_TO_RESPOND_NOT_READY") ||
			strings.Contains(line, "CSysCtlrBootupState - Unhandled message") {
			return true, true
		}
		return false, false
	}
	i := strings.Index(line, "SysCtlr: HandleMessage(")
	if i < 0 {
		return false, false
	}
	// "SysCtlr" must be the whole word, not the tail of another HSM's name.
	if i > 0 {
		if c := line[i-1]; c != ' ' && c != ']' {
			return false, false
		}
	}
	rest := line[i:]
	if j := strings.Index(rest, "ChangeState(Bootup >> "); j >= 0 {
		to := rest[j+len("ChangeState(Bootup >> "):]
		return strings.HasPrefix(to, "Bootup"), true
	}
	j := strings.Index(rest, ">> ")
	if j < 0 {
		return false, false
	}
	state := strings.TrimSpace(rest[j+3:])
	if state == "" {
		return false, false
	}
	return strings.HasPrefix(state, "Bootup"), true
}

// lineStampBacklog reads busybox's stamp off the front of a line and says
// whether logread replayed it (lineIsBacklog). A line without one is live.
func lineStampBacklog(line string, now time.Time) bool {
	if len(line) > 16 && line[15] == ' ' && line[3] == ' ' {
		return lineIsBacklog(line[:15], now)
	}
	return false
}

// noteSysCtlrLine hands a system-controller boot line to the hook.
func (r *Reader) noteSysCtlrLine(line string, now time.Time) {
	stuck, ok := sysCtlrBootLine(line)
	if !ok {
		return
	}
	r.mu.Lock()
	h := r.sysCtlrBootHandler
	r.mu.Unlock()
	if h == nil {
		return
	}
	h(SysCtlrBoot{Stuck: stuck, At: now, Backlog: lineStampBacklog(line, now)})
}
