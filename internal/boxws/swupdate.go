package boxws

import (
	"strings"
	"time"
)

// The speaker's own software update reports itself on the bus as a bare
// <SoftwareUpdateStatus> frame:
//
//	<SoftwareUpdateStatus state="idle" progress="0" abort_available="false">
//	  <failure failure="bad_url" failureId="0" />
//	</SoftwareUpdateStatus>
//
// It used to land in the unrecognized-frame capture, which logs the first
// frame of each shape in full and only counts the rest. A CineMate in #2657
// ran into this at every start (source LOCAL -> UPDATE for a second, then
// failure="bad_url"), and the bundle could only show the first occurrence per
// agent run: how often it happened, and what the speaker was doing each time,
// had to be pieced together from source-change lines.
//
// So every frame that carries a failure goes into a small ring together with
// the source change just before it, exposed as a debug-state section. The log
// gets one INFO line per distinct failure per agent run and Debug for the
// rest, which keeps the NAND log as quiet as before.

// SoftwareUpdateEvent is one <SoftwareUpdateStatus> frame that reported a
// failure.
type SoftwareUpdateEvent struct {
	When      string `json:"when"`
	State     string `json:"state,omitempty"`
	Progress  string `json:"progress,omitempty"`
	Failure   string `json:"failure"`
	FailureID string `json:"failureId,omitempty"`
	// The source change closest before the frame, and how long before it.
	SourceFrom          string `json:"sourceFrom,omitempty"`
	SourceTo            string `json:"sourceTo,omitempty"`
	SinceSourceChangeMs int64  `json:"sinceSourceChangeMs,omitempty"`
	// How long before the frame the last zoneUpdated came. A CineMate that
	// joins a group fails its update about a second later (#2755).
	SinceZoneChangeMs int64 `json:"sinceZoneChangeMs,omitempty"`
}

// SoftwareUpdateEvents is the debug-state view: the ring plus totals since the
// agent started.
type SoftwareUpdateEvents struct {
	Frames   int                   `json:"frames"`
	Failures int                   `json:"failures"`
	Recent   []SoftwareUpdateEvent `json:"recent"`
}

// maxSoftwareUpdateEvents bounds the ring. One per start on a speaker that
// fails every time, so a dozen covers several days of a box that is switched
// on and off a few times a day.
const maxSoftwareUpdateEvents = 12

// noteSourceChange records the last source transition for the update ring.
func (c *Client) noteSourceChange(from, to string, at time.Time) {
	c.mu.Lock()
	c.lastSourceFrom, c.lastSourceTo, c.lastSourceAt = from, to, at
	c.mu.Unlock()
}

// noteZoneUpdate records when the speaker last reported its zone.
func (c *Client) noteZoneUpdate(at time.Time) {
	c.mu.Lock()
	c.lastZoneAt = at
	c.mu.Unlock()
}

// noteSoftwareUpdateStatus handles one bare <SoftwareUpdateStatus> frame.
func (c *Client) noteSoftwareUpdateStatus(s string) {
	now := time.Now()
	state := attrValue(s, "state")
	progress := attrValue(s, "progress")
	failure, failureID := "", ""
	if i := strings.Index(s, "<failure"); i >= 0 {
		f := s[i:]
		failure = attrValue(f, "failure")
		failureID = attrValue(f, "failureId")
	}

	c.mu.Lock()
	c.swUpdateFrames++
	if failure == "" {
		c.mu.Unlock()
		c.logger.Debug("box ws: speaker software update status", "state", state, "progress", progress)
		return
	}
	c.swUpdateFailures++
	ev := SoftwareUpdateEvent{
		When:      now.Format(time.RFC3339Nano),
		State:     state,
		Progress:  progress,
		Failure:   failure,
		FailureID: failureID,
	}
	if !c.lastSourceAt.IsZero() {
		ev.SourceFrom, ev.SourceTo = c.lastSourceFrom, c.lastSourceTo
		ev.SinceSourceChangeMs = now.Sub(c.lastSourceAt).Milliseconds()
	}
	if !c.lastZoneAt.IsZero() {
		ev.SinceZoneChangeMs = now.Sub(c.lastZoneAt).Milliseconds()
	}
	c.swUpdates = append(c.swUpdates, ev)
	if len(c.swUpdates) > maxSoftwareUpdateEvents {
		c.swUpdates = c.swUpdates[len(c.swUpdates)-maxSoftwareUpdateEvents:]
	}
	if c.swUpdateLogged == nil {
		c.swUpdateLogged = map[string]bool{}
	}
	first := !c.swUpdateLogged[failure]
	c.swUpdateLogged[failure] = true
	total := c.swUpdateFailures
	c.mu.Unlock()

	attrs := []any{"failure", failure, "failureId", failureID, "state", state,
		"sourceFrom", ev.SourceFrom, "sourceTo", ev.SourceTo, "failuresSinceStart", total}
	if first {
		c.logger.Info("box ws: the speaker's own software update reported a failure (first of this kind, the rest go to software_update_events)", attrs...)
		return
	}
	c.logger.Debug("box ws: the speaker's own software update reported a failure", attrs...)
}

// SoftwareUpdateEvents returns a copy of the recorded update failures, oldest
// first, with the totals since the agent started.
func (c *Client) SoftwareUpdateEvents() SoftwareUpdateEvents {
	c.mu.Lock()
	defer c.mu.Unlock()
	return SoftwareUpdateEvents{
		Frames:   c.swUpdateFrames,
		Failures: c.swUpdateFailures,
		Recent:   append([]SoftwareUpdateEvent{}, c.swUpdates...),
	}
}
