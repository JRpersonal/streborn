package webui

// The speaker fault "bose-not-started" (speakerfaults.go): the speaker's own
// Bose software never finished starting.
//
// Field case #2396 (2026-12-09, ST10, BCO chassis, wired, agent v1.14.0, box
// up 12 days): BoseApp's system controller never left its Bootup state. The
// web API on :8090 answered, so the reachability verdict
// (boseapp_health.go) saw nothing wrong, but /info came back as 1037
// DEVICE_UNABLE_TO_RESPOND_NOT_READY ("Device not ready"), /now_playing had
// no source, every select was refused with 1045 SELECT_ITEM_IN_WRONG_STATE,
// and nothing played, AirPlay included. The ring kept repeating
// "SYSCTRL-BOOTUP-STATE:ERROR EVT_SYSTEM_DEVICE_INFO cannot be processed,
// sending DEVICE_UNABLE_TO_RESPOND_NOT_READY". A healthy speaker logs
// "SysCtlr: ... ChangeState(Bootup >> Standby)" within a minute or two of a
// power-on. The bundle's speaker_faults section was empty, and the owner had
// installed several updates without hearing a note.
//
// Two kinds of evidence, both from code paths that run anyway (no timer, no
// poll, no write):
//
//   - every /info answer the agent gets (boxapi.ObserveInfoReadiness: the
//     autopair heartbeat, boxapi's GetInfo callers): 1037 is "stuck", a
//     normal <info> document is "started";
//   - the system controller's own syslog lines (boxlog, sysctlrboot.go):
//     the Bootup state refusing work is "stuck", SysCtlr in or moving to any
//     other state is "started". A line logread replays from its ring at a
//     restart is history and does not count.
//
// The rule:
//
//   - only evidence seen once the speaker itself has been up for
//     bootStuckBoxSettle counts, so the Bootup of a normal power-on, and of
//     the reboot that ends every agent update, is never evidence;
//   - the evidence has said "stuck" for bootStuckAfter, at least
//     bootStuckMinEvidence times, without a single "started" in between (one
//     clears it at once);
//   - the latest evidence is no older than bootStuckStale, so a run is never
//     kept alive by readings that stopped long ago (a gap restarts it);
//   - not while a Bose firmware image is being flashed
//     (boseappFirmwareFlashQuiet).
//
// A BoseApp that restarts by itself on a long-running speaker passes through
// Bootup again and leaves it within the same minute or two, well inside
// bootStuckAfter. A blocking fault: the speaker plays nothing. The advice is a
// power cycle, and if that does not help, hours without power.

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// bootStuckBoxSettle is how long the speaker must have been up before a
	// "stuck" reading counts. A normal boot leaves Bootup within one to two
	// minutes; the margin covers a slow one.
	bootStuckBoxSettle = 5 * time.Minute
	// bootStuckAfter is how long the readings must have said "stuck" without
	// a break. Together with the settle time the earliest verdict comes ten
	// minutes after a power-on.
	bootStuckAfter = 5 * time.Minute
	// bootStuckMinEvidence is how many "stuck" readings the run must hold: a
	// duration spanned by one or two readings is not evidence.
	bootStuckMinEvidence = 3
	// bootStuckStale bounds the gap between two readings of one run, and how
	// long a raised fault outlives its latest reading. Longer than the
	// autopair heartbeat's steady five minutes plus its read deadline, so
	// that cadence alone keeps a real case reported.
	bootStuckStale = 11 * time.Minute
)

const bootStuckRule = "the speaker's system controller still in Bootup (/info answers 1037 DEVICE_UNABLE_TO_RESPOND_NOT_READY " +
	"or the syslog shows SYSCTRL-BOOTUP-STATE refusing work) for 5 min or more, 3 or more readings, none normal in between, " +
	"counted only once the speaker has been up 5 min, never within 45 min of a Bose firmware flash; clears on a normal " +
	"/info answer or a SysCtlr line past Bootup, or 11 min without a reading"

// bootStuckUptime is the speaker's own uptime (the agent runs on it), or a
// negative duration when it cannot be read. A var so tests can set it.
var bootStuckUptime = readBoxUptime

// readBoxUptime reads /proc/uptime.
func readBoxUptime() time.Duration {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return -1
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return -1
	}
	secs, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return -1
	}
	return time.Duration(secs * float64(time.Second))
}

// bootStuckState is the evidence of the rule. Its lock is taken before the
// fault book's and the boseapp tracker's, which both are leaves here.
type bootStuckState struct {
	mu sync.Mutex
	// since is the first "stuck" reading of the current run, last the
	// latest; zero while there is no run.
	since, last time.Time
	// info and syslog count the run's readings by source.
	info, syslog int
	// raised mirrors whether this rule's fault is in the book.
	raised bool
}

// resetLocked drops the run; the caller holds b.mu.
func (b *bootStuckState) resetLocked() {
	b.since, b.last = time.Time{}, time.Time{}
	b.info, b.syslog = 0, 0
}

// clearBootStuckLocked ends the run and the fault; the caller holds
// s.bootStuck.mu.
func (s *Server) clearBootStuckLocked(why string, now time.Time) {
	b := &s.bootStuck
	b.resetLocked()
	if b.raised {
		b.raised = false
		s.clearFault(FaultBoseNotStarted, why, now)
	}
}

// firmwareFlashQuiet reports whether a Bose firmware image was handed to the
// speaker recently enough that its software is down on purpose.
func (s *Server) firmwareFlashQuiet(now time.Time) bool {
	s.boseapp.mu.Lock()
	at := s.boseapp.firmwareHandoverAt
	s.boseapp.mu.Unlock()
	return !at.IsZero() && now.Sub(at) < boseappFirmwareFlashQuiet
}

// NoteBoseInfoReady takes one /info answer's verdict (boxapi's readiness
// observer, wired in cmd/agent): false for 1037 "not ready", true for a
// normal answer.
func (s *Server) NoteBoseInfoReady(ready bool) {
	s.noteBootReading(!ready, "a normal /info answer", false)
}

// NoteSysCtlrBoot takes one system-controller syslog line's verdict (boxlog's
// hook, wired in cmd/agent): stuck for the Bootup state refusing work, not
// stuck for the controller past Bootup. backlog lines are history.
func (s *Server) NoteSysCtlrBoot(stuck, backlog bool) {
	if backlog {
		return
	}
	s.noteBootReading(stuck, "the system controller left Bootup", true)
}

func (s *Server) noteBootReading(stuck bool, startedWhy string, fromSyslog bool) {
	now := faultClock()
	b := &s.bootStuck
	b.mu.Lock()
	defer b.mu.Unlock()
	if !stuck {
		if !b.since.IsZero() || b.raised {
			s.clearBootStuckLocked(startedWhy, now)
		}
		return
	}
	up := bootStuckUptime()
	if up < bootStuckBoxSettle {
		// A speaker still booting (or one whose uptime cannot be read, a dev
		// host) is never judged.
		return
	}
	if s.firmwareFlashQuiet(now) {
		return
	}
	if !b.last.IsZero() && now.Sub(b.last) >= bootStuckStale {
		// The readings stopped for a while: what came before is not the
		// same run any more.
		s.clearBootStuckLocked("no reading for 11 minutes", now)
	}
	if b.since.IsZero() {
		b.since = now
	}
	b.last = now
	if fromSyslog {
		b.syslog++
	} else {
		b.info++
	}
	if !b.raised && (b.info+b.syslog < bootStuckMinEvidence || now.Sub(b.since) < bootStuckAfter) {
		return
	}
	b.raised = true
	s.raiseFault(SpeakerFault{
		Code: FaultBoseNotStarted, Rule: bootStuckRule,
		FirstSeen: b.since, LastSeen: now, RaisedAt: now,
		Evidence: map[string]int{
			"infoNotReady":    b.info,
			"syslogBootup":    b.syslog,
			"minutesStuck":    int(now.Sub(b.since).Minutes()),
			"boxUptimeMinute": int(up.Minutes()),
		},
	})
}

// expireBootStuck is the lazy half of the stale clear: called whenever the
// fault list is read, never on a timer.
func (s *Server) expireBootStuck(now time.Time) {
	b := &s.bootStuck
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.raised && now.Sub(b.last) >= bootStuckStale {
		s.clearBootStuckLocked("no reading for 11 minutes", now)
	}
}

// bootStuckRun is the current run for the diagnostic, nil when there is
// none: a run that has not raised the fault yet is still worth seeing.
func (s *Server) bootStuckRun(now time.Time) map[string]any {
	b := &s.bootStuck
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.since.IsZero() {
		return nil
	}
	return map[string]any{
		"since":        b.since.UTC().Format(time.RFC3339),
		"lastSec":      int(now.Sub(b.last).Seconds()),
		"infoNotReady": b.info,
		"syslogBootup": b.syslog,
		"raised":       b.raised,
	}
}
