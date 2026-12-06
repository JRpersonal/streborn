package webui

// The speaker fault "group-audio-lost" (speakerfaults.go): a multiroom
// FOLLOWER that keeps losing the sound its group's main speaker sends it.
//
// Field case #2300 (2026-12-05/06): a Wireless Link Adapter, and on another
// day an ST10 behind an ST30, logged "PlaybackFailure
// ERROR_SLAVE_PLAYBACK_FAILURE" every ~150 s (once every 46 s) while the
// main speaker played on without an error of its own. Both followers sat on
// a different mesh access point than their main speaker; the audio path
// between the two kept breaking. Nothing on screen said so: only the
// follower's own agent sees the line (boxlog classifies it as play_failure
// and the agent hands it to NoteBoxPlayFailure).
//
// The same words are logged by a stereo pair or group MASTER whose partner
// never decodes (#2228, spotify_pair_wait.go). That is a different story, so
// the rule reads the role: it counts only while the speaker's own zone frame
// (NoteBoxZoneState) names a master that is not this speaker.
//
// The rule:
//
//   - at least groupAudioFailures slave failures within groupAudioWindow,
//   - each one logged while this speaker follows another speaker's zone
//     (the zoneUpdated frame names a master, and that master is none of this
//     speaker's own ids; with no id known the role is unknown and nothing
//     counts),
//   - a line logread replays from its ring at a restart is history and does
//     not count.
//
// It clears when the zone dissolves, when this speaker leads it or follows
// another main speaker (a different path), and after groupAudioQuiet without
// a new failure. The quiet clear is evaluated when the fault list is read:
// no timer, no poll, no write (spare the speaker hardware). A notice, not an
// error: the group still plays, the follower drops out of it.

import (
	"strings"
	"sync"
	"time"
)

const (
	// groupAudioFailure is the firmware's word for a follower that lost the
	// stream from its group's main speaker.
	groupAudioFailure = "ERROR_SLAVE_PLAYBACK_FAILURE"
	// groupAudioFailures within groupAudioWindow raise the fault. The field
	// case repeated every 46 to 150 s, so two inside ten minutes is a pattern
	// within minutes of it starting, and one stray failure is never enough.
	groupAudioFailures = 2
	groupAudioWindow   = 10 * time.Minute
	// groupAudioQuiet without a new failure clears the fault: the path has
	// held for longer than the slowest repeat seen in the field, by far.
	groupAudioQuiet = 15 * time.Minute
)

const groupAudioRule = "2 or more ERROR_SLAVE_PLAYBACK_FAILURE within 10 min while this speaker follows " +
	"another speaker's zone; clears when the zone dissolves, the role or the main speaker changes, or after " +
	"15 min without a new failure"

// faultClock is the clock of the group-audio rule and of the lazy quiet
// clear. A var so tests can move it.
var faultClock = time.Now

// groupAudioState is the evidence of the rule. Its lock is taken before the
// fault book's (which is a leaf).
type groupAudioState struct {
	mu sync.Mutex
	// master is the master the speaker's last zone frame named, "" when it
	// said the zone is gone or none has come since the agent started.
	master string
	// recent are the counted failures inside groupAudioWindow.
	recent []time.Time
	// first is the first failure counted under this master, total how many
	// were counted, last the latest.
	first time.Time
	total int
	last  time.Time
	// raised mirrors whether this rule's fault is in the book.
	raised bool
}

// zoneFollower decides this speaker's role from a zone master and its own
// ids. known is false when there is no zone or no own id to compare with.
func zoneFollower(master string, self ...string) (follower, known bool) {
	master = strings.TrimSpace(master)
	if master == "" {
		return false, false
	}
	anyID := false
	for _, id := range self {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		anyID = true
		if strings.EqualFold(id, master) {
			return false, true
		}
	}
	if !anyID {
		return false, false
	}
	return true, true
}

// selfFollows reports whether master names another speaker than this one,
// under every id this speaker answers to.
func selfFollows(master string) bool {
	var id, boxID string
	if agentIdentityFn != nil {
		id, boxID = agentIdentityFn()
	}
	follower, known := zoneFollower(master, id, boxID)
	return known && follower
}

// resetLocked drops the evidence; the caller holds g.mu.
func (g *groupAudioState) resetLocked() {
	g.recent = nil
	g.first = time.Time{}
	g.total = 0
	g.last = time.Time{}
}

// clearGroupAudioLocked ends the fault and the evidence; the caller holds
// s.groupAudio.mu.
func (s *Server) clearGroupAudioLocked(why string, now time.Time) {
	g := &s.groupAudio
	g.resetLocked()
	if g.raised {
		g.raised = false
		s.clearFault(FaultGroupAudioLost, why, now)
	}
}

// noteGroupAudioZone follows the speaker's own zone frame (NoteBoxZoneState).
func (s *Server) noteGroupAudioZone(master string) {
	master = strings.TrimSpace(master)
	now := faultClock()
	g := &s.groupAudio
	g.mu.Lock()
	defer g.mu.Unlock()
	prev := g.master
	g.master = master
	switch {
	case master == "":
		s.clearGroupAudioLocked("the zone dissolved", now)
	case !selfFollows(master):
		s.clearGroupAudioLocked("this speaker is no longer a follower", now)
	case !strings.EqualFold(prev, master):
		s.clearGroupAudioLocked("this speaker follows another main speaker now", now)
	}
}

// NoteBoxPlayFailure takes a playback failure the speaker's own log just
// reported (boxlog's play-failure hook, cmd/agent). Only the slave failure
// of a follower counts; everything else returns at once.
func (s *Server) NoteBoxPlayFailure(message string, backlog bool) {
	if backlog || !strings.Contains(message, groupAudioFailure) {
		return
	}
	now := faultClock()
	g := &s.groupAudio
	g.mu.Lock()
	defer g.mu.Unlock()
	if !selfFollows(g.master) {
		return
	}
	keep := g.recent[:0]
	for _, at := range g.recent {
		if now.Sub(at) < groupAudioWindow {
			keep = append(keep, at)
		}
	}
	gap := 0
	if !g.last.IsZero() {
		gap = int(now.Sub(g.last).Seconds())
	}
	g.recent = append(keep, now)
	if g.first.IsZero() {
		g.first = now
	}
	g.total++
	g.last = now
	if len(g.recent) < groupAudioFailures && !g.raised {
		return
	}
	// FirstSeen is the first failure of the run that raised it; a refresh
	// keeps that one (raiseFault keeps the earlier of the two).
	g.raised = true
	s.raiseFault(SpeakerFault{
		Code: FaultGroupAudioLost, Rule: groupAudioRule,
		FirstSeen: g.recent[0], LastSeen: now, RaisedAt: now,
		Evidence: map[string]int{
			"failures":          g.total,
			"inTenMinutes":      len(g.recent),
			"lastGapSeconds":    gap,
			"minutesSinceFirst": int(now.Sub(g.first).Minutes()),
		},
	})
}

// expireGroupAudio is the lazy half of the quiet clear: called whenever the
// fault list is read, never on a timer.
func (s *Server) expireGroupAudio(now time.Time) {
	g := &s.groupAudio
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.raised {
		return
	}
	if now.Sub(g.last) >= groupAudioQuiet {
		s.clearGroupAudioLocked("no failure for 15 minutes", now)
		return
	}
	// The own id can arrive after the zone frame did (the firmware answers
	// /info a while after a boot): a speaker that turns out to lead the zone
	// was never a follower.
	if !selfFollows(g.master) {
		s.clearGroupAudioLocked("this speaker is no longer a follower", now)
	}
}
