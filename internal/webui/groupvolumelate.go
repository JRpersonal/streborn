package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// groupvolumelate.go: the main speaker of a permanent group is turned down
// while the others are still waking up. They join 14 to 26 s after it, and the
// steps made until then reached nobody.
//
// The main speaker adds up the steps of its volume keys as long as nobody
// follows it, and right before it takes the members into the group it tells
// each of them the NUMBER of steps, never a level. The member's wake still
// holds it muted then. It takes the steps off the level that wake puts back,
// in that one write (restoreWokenLevel).
//
// That is the only place they count, so a member never ends louder than it
// would without them: nothing is written once it plays, by hand or by its
// firmware. A member that no wake holds keeps its level, and so does one a
// person turned meanwhile, one whose group does not come together, and one on
// an STR version without this path.
//
// Only the way down is passed on. With the others still silent a person turns
// the one speaker up to fill the room, and all of them would join that loud.

const (
	lateStepsPath = "/api/box/group-steps"
	// lateStepsFor is how long after the main speaker was switched on its
	// steps are kept for the members.
	lateStepsFor = time.Minute
	// lateStepsBudget bounds how long the join waits for the members' answers.
	lateStepsBudget = 2 * time.Second

	// followLiveMembers' two ways to say that this speaker leads the group
	// and nobody is in it.
	whyNoZoneYet   = "the group is not playing together right now (the members are asleep or out)"
	whyNoMemberYet = "no stored member is in the live group right now (asleep, taken out, or playing on its own)"
)

// lateSteps is what the main speaker tells a member. ID names the main
// speaker's power-on: the steps of one count once, however often they are sent.
type lateSteps struct {
	Down int   `json:"down"`
	ID   int64 `json:"id"`
}

// countLateLocked keeps the steps of a gesture that found nobody following
// (why, from followLiveMembers). Anything else forgets them all: they reached a
// member, this speaker follows another one, or the level was not moved by its
// volume keys alone. Caller holds f.mu.
func (f *groupFollowState) countLateLocked(g *groupFollowGesture, why string) {
	alone := why == whyNoZoneYet || why == whyNoMemberYet
	if alone && !g.app && !g.far && !g.ended && !f.inStandby && g.lastAt.After(f.leftStandbyAt) {
		f.late += g.keySteps
		return
	}
	f.late = 0
}

// passLateSteps tells the members about to join how far down this speaker was
// turned since it was switched on.
func (s *Server) passLateSteps(ctx context.Context, members []boxapi.ZoneMember) {
	f := &s.groupFollow
	f.mu.Lock()
	late, on := f.late, f.leftStandbyAt
	f.mu.Unlock()
	if late == 0 {
		return
	}
	if _, why, _ := s.followDoc(); why != "" || late > 0 || time.Since(on) > lateStepsFor {
		s.logger.Info("group volume: the steps from before the members joined are not passed on, only a recent turn-down is",
			"steps", late, "why", why)
		return
	}
	body, _ := json.Marshal(lateSteps{Down: min(-late, 100), ID: on.UnixNano()})
	ctx, cancel := context.WithTimeout(ctx, lateStepsBudget)
	defer cancel()
	var wg sync.WaitGroup
	for _, m := range members {
		addr, ok := lanPeerAddr(m.IP)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			taken, err := s.sendLateSteps(ctx, addr, body)
			s.logger.Info("group volume: told a joining member how far this speaker was turned down before",
				"member", m.IP, "steps", late, "taken", taken, "err", err)
		}()
	}
	wg.Wait()
}

// sendLateSteps asks the member's agent on either port. An older version
// answers the unknown path with its phone page, so only the JSON answer counts.
func (s *Server) sendLateSteps(ctx context.Context, addr netip.Addr, body []byte) (taken bool, err error) {
	for _, port := range s.agentPorts(addr.String()) {
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, http.MethodPost,
			"http://"+net.JoinHostPort(addr.String(), port)+lateStepsPath, bytes.NewReader(body))
		if err != nil {
			return false, err
		}
		req.Header.Set("Content-Type", "application/json")
		var resp *http.Response
		if resp, err = s.peerVolumeClient().Do(req); err != nil {
			continue
		}
		var a struct {
			Taken *bool `json:"taken"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 256)).Decode(&a)
		_ = resp.Body.Close()
		if err == nil && a.Taken != nil {
			return *a.Taken, nil
		}
		err = fmt.Errorf("no STR version that takes them (status %d)", resp.StatusCode)
	}
	return false, err
}

// handleLateSteps is the member's side: POST {"down":N,"id":N}.
func (s *Server) handleLateSteps(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req lateSteps
	if !decodeJSONRequest(w, r, 256, &req) {
		return
	}
	if req.Down < 1 || req.Down > 100 {
		http.Error(w, "down must be 1 to 100", http.StatusBadRequest)
		return
	}
	taken := s.groupWake.offerLate(req.Down, req.ID)
	s.logger.Info("group volume: the main speaker was turned down while this one was waking up",
		"steps", req.Down, "taken", taken)
	writeJSON(w, http.StatusOK, map[string]bool{"taken": taken})
}

// lateLevel takes the main speaker's steps off vol, the level the zone join
// brings back, never below 1. A level a person set since the wake began stays.
func (s *Server) lateLevel(vol int, since time.Time) int {
	steps := s.groupWake.takeLate()
	if steps == 0 || s.newPlayLevel.userChangedSince(since) || s.groupWake.levelAskedFor() {
		return vol
	}
	level := max(1, vol-steps)
	s.logger.Info("group volume: joining lower, the main speaker was turned down meanwhile",
		"steps", steps, "from", vol, "to", level)
	return level
}

// offerLate keeps the steps for the restore of the wake that holds the speaker
// and reports whether there is one they count for.
func (q *quietWakeState) offerLate(down int, id int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.until.IsZero() || id == q.lateDone {
		return false
	}
	q.late, q.lateID = down, id
	return true
}

// takeLate hands the steps to the restore, once.
func (q *quietWakeState) takeLate() (steps int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if steps, q.late = q.late, 0; steps > 0 {
		q.lateDone = q.lateID
	}
	return steps
}
