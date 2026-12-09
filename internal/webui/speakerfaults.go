package webui

// Speaker faults: a condition of the speaker itself (its hardware or its
// firmware) that STR recognises with certainty from evidence it already has,
// said to the owner where they look instead of left for them to find. The
// first one is a Portable whose battery no longer answers (2026-12-06: a
// Portable played a station, the firmware reported PLAY_STATE and bytes
// flowed, the display worked, and it stayed silent; the only trace was a
// battery read error in the agent log).
//
// The rules of the mechanism:
//
//   - Each fault has a stable code. The desktop app and the phone page turn
//     the code into words in the owner's language; a code an older app does
//     not know is shown as nothing, never as raw text.
//   - A detector raises its fault only when its certainty rule is met, and
//     says the rule (Rule) so a diagnostic shows why. A fault that could be a
//     glitch is not a fault: no rule may fire on one bad reading.
//   - Detectors feed on code paths that run anyway. No fault adds a timer, a
//     poll or a write of its own (spare the speaker hardware).
//   - A fault clears itself when its condition goes away; nothing is stored,
//     so a restart of the agent starts every rule from scratch. A fault that
//     clears after a quiet spell (group-audio-lost) is checked when the list
//     is read, never by a timer.
//   - A fault that keeps the speaker from playing is blocking (the app's
//     danger colour); one the speaker plays through is a notice. The app
//     decides that per code (speakerfaults.js).
//
// The second fault is a multiroom follower that keeps losing the group's
// sound (#2300, groupaudiofault.go).
//
// The third is a speaker whose own Bose software never finished starting: its
// system controller stays in Bootup, answers "not ready" and plays nothing
// (#2396, bootstuck.go).
//
// GET /api/agent/version carries the active codes as "speakerFaults"
// (comma-separated, absent when there is none, so the polled answer stays
// small); the debug section "speaker_faults" carries the full records and the
// last clear of each code.

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// Fault codes. Stable: the desktop app and the phone page key their words on
// them.
const (
	// FaultBatteryNoAnswer: the Portable's battery gauge does not acknowledge
	// its address on the bus (battery.go, batteryFaultStep).
	FaultBatteryNoAnswer = "battery-no-answer"
	// FaultGroupAudioLost: a multiroom follower keeps losing the sound its
	// group's main speaker sends it (groupaudiofault.go). A notice: the group
	// plays on.
	FaultGroupAudioLost = "group-audio-lost"
	// FaultBoseNotStarted: the speaker's own Bose software never finished
	// starting; its system controller stays in Bootup and nothing plays
	// (bootstuck.go). Blocking.
	FaultBoseNotStarted = "bose-not-started"
)

// SpeakerFault is one active fault.
type SpeakerFault struct {
	Code string `json:"code"`
	// Rule is the certainty rule that raised it, in words, for the
	// diagnostic file.
	Rule string `json:"rule"`
	// FirstSeen is when the evidence began, LastSeen the latest evidence.
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
	// RaisedAt is when the rule was met.
	RaisedAt time.Time `json:"raisedAt"`
	// Evidence counts what the rule saw (reads, minutes, ...).
	Evidence map[string]int `json:"evidence,omitempty"`
}

type clearedFault struct {
	At  time.Time `json:"at"`
	Why string    `json:"why"`
}

// speakerFaults is the book of active faults. Zero value ready to use. Its
// lock is a leaf: nothing is called while it is held, so a detector may
// raise or clear while holding its own lock.
type speakerFaults struct {
	mu      sync.Mutex
	active  map[string]SpeakerFault
	cleared map[string]clearedFault
}

// raiseFault records f as active, or refreshes its evidence when it already
// is. The first raise is logged; a refresh is not.
func (s *Server) raiseFault(f SpeakerFault) {
	b := &s.faults
	b.mu.Lock()
	if b.active == nil {
		b.active = map[string]SpeakerFault{}
	}
	prev, was := b.active[f.Code]
	if was {
		f.RaisedAt = prev.RaisedAt
		if !prev.FirstSeen.IsZero() && prev.FirstSeen.Before(f.FirstSeen) {
			f.FirstSeen = prev.FirstSeen
		}
	}
	b.active[f.Code] = f
	b.mu.Unlock()
	if !was && s.logger != nil {
		s.logger.Warn("speaker fault: raised", "code", f.Code, "rule", f.Rule,
			"firstSeen", f.FirstSeen.UTC().Format(time.RFC3339), "evidence", f.Evidence)
	}
}

// clearFault ends an active fault; why says what showed the condition gone.
// Clearing a fault that is not active is a no-op.
func (s *Server) clearFault(code, why string, now time.Time) {
	b := &s.faults
	b.mu.Lock()
	_, was := b.active[code]
	if was {
		delete(b.active, code)
		if b.cleared == nil {
			b.cleared = map[string]clearedFault{}
		}
		b.cleared[code] = clearedFault{At: now, Why: why}
	}
	b.mu.Unlock()
	if was && s.logger != nil {
		s.logger.Info("speaker fault: cleared", "code", code, "why", why)
	}
}

// SpeakerFaults lists the active faults, ordered by code. A fault that clears
// after a quiet spell is checked here, when somebody asks, and not on a timer.
func (s *Server) SpeakerFaults() []SpeakerFault {
	now := faultClock()
	s.expireGroupAudio(now)
	s.expireBootStuck(now)
	b := &s.faults
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]SpeakerFault, 0, len(b.active))
	for _, f := range b.active {
		ev := make(map[string]int, len(f.Evidence))
		for k, v := range f.Evidence {
			ev[k] = v
		}
		f.Evidence = ev
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// speakerFaultCodes is the "speakerFaults" field of /api/agent/version:
// the active codes, comma-separated, "" when there is none.
func (s *Server) speakerFaultCodes() string {
	faults := s.SpeakerFaults()
	codes := make([]string, len(faults))
	for i, f := range faults {
		codes[i] = f.Code
	}
	return strings.Join(codes, ",")
}

// SpeakerFaultsSnapshot backs the "speaker_faults" debug section: the
// active faults with their evidence, and the last clear of each code.
func (s *Server) SpeakerFaultsSnapshot() any {
	active := s.SpeakerFaults()
	b := &s.faults
	b.mu.Lock()
	cleared := make(map[string]clearedFault, len(b.cleared))
	for k, v := range b.cleared {
		cleared[k] = v
	}
	b.mu.Unlock()
	out := map[string]any{"active": active}
	if len(cleared) > 0 {
		out["cleared"] = cleared
	}
	// A bose-not-started run that has not (yet) raised the fault: the
	// evidence a bundle taken in the first minutes shows.
	if run := s.bootStuckRun(faultClock()); run != nil {
		out["boseNotStartedRun"] = run
	}
	return out
}
