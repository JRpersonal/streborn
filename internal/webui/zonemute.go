package webui

// Mute for a whole group (#2113).
//
// Mute was the speaker's own (mute.go): in a group the button silenced the
// speaker whose page was open and left the rest of the room playing, so
// muting a group meant opening every speaker's page in turn (support mail,
// 2026-11-25). The rule (Jens, 2026-12-09): the mute next to the GROUP volume
// mutes every speaker of the group and brings every one of them back; one
// speaker inside a group is muted only with the mute next to that speaker's
// OWN level in the per-speaker list. This endpoint serves both: without an ip
// it acts on the group, with one on that member alone.
//
// Each member is muted with its own MUTE key on its Bose port, the same port
// the group volume writes to, because the agent ports of some chassis do not
// reach each other (zonevolume.go). The key is a TOGGLE, so every member is
// read first and pressed only when it disagrees (muteDecision), and a second
// look a moment later presses once more any member that still disagrees. That
// second look is for a press the speaker did not take, and for a firmware that
// carries a mute across its zone by itself: a member pressed after the zone
// already muted it would otherwise come straight back.

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// zoneMuteSettle is how long after the presses the members are read again.
// A speaker reports its new flag well within it; the page has drawn the
// change optimistically and does not wait on the answer to look right.
const zoneMuteSettle = 700 * time.Millisecond

// zoneMuteMember is one speaker in the answer.
type zoneMuteMember struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
	// IsSelf marks the speaker that answers the request, which the group
	// lists by its loopback address.
	IsSelf bool `json:"isSelf,omitempty"`
	// Muted is the speaker's flag after the request. Answered is false when the
	// speaker could not be read at all; Muted is then meaningless.
	Muted    bool `json:"muted"`
	Answered bool `json:"answered"`
	Changed  bool `json:"changed"`
}

// groupMuteWant decides the state a group request asks for. An explicit state
// is taken as it is. A toggle (want nil) treats the group as one: it unmutes
// when every speaker that answered is muted and mutes otherwise, so a group
// where only one speaker is muted gets muted as a whole rather than every
// speaker flipped to the opposite of what it was.
func groupMuteWant(want *bool, answered []bool) bool {
	if want != nil {
		return *want
	}
	return !allMuted(answered)
}

// allMuted reports whether every flag is set, false for none: a group of
// which no speaker answered is not a muted group.
func allMuted(flags []bool) bool {
	if len(flags) == 0 {
		return false
	}
	for _, m := range flags {
		if !m {
			return false
		}
	}
	return true
}

// handleZoneMute mutes or unmutes the group, or one speaker of it.
//
//	POST {"muted":true|false}            -> every member of the group
//	POST {}                              -> toggle the group as one
//	POST {"ip":"...","muted":true|false} -> that member only
//
// The answer carries every addressed member's flag afterwards, and "muted",
// which is true only when every addressed speaker that answered is muted (the
// state the group's mute button shows).
func (s *Server) handleZoneMute(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		IP    string `json:"ip"`
		Muted *bool  `json:"muted"`
	}
	if r.ContentLength > 0 && !decodeJSONRequest(w, r, 1024, &req) {
		return
	}
	vctx, vcancel := context.WithTimeout(r.Context(), 3*time.Second)
	members, grouped, _ := s.groupView(vctx)
	vcancel()
	if !grouped {
		http.Error(w, "this speaker is not in a group", http.StatusConflict)
		return
	}
	targets := members
	if req.IP != "" {
		targets = nil
		for _, m := range members {
			if m.IP == req.IP {
				targets = append(targets, m)
			}
		}
		if len(targets) == 0 {
			http.Error(w, "that speaker is not in this group", http.StatusBadRequest)
			return
		}
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	out, want := s.muteMembers(ctx, targets, req.Muted)

	var (
		flags  []bool
		failed []string
	)
	for _, m := range out {
		if !m.Answered || m.Muted != want {
			failed = append(failed, m.Name)
		}
		if m.Answered {
			flags = append(flags, m.Muted)
		}
	}
	s.logger.Info("group mute", "want", want, "member", req.IP, "targets", len(targets), "failed", len(failed))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": len(failed) == 0, "muted": allMuted(flags), "members": out, "failed": failed,
	})
}

// muteRead is one member's flag as read, or not.
type muteRead struct {
	muted bool
	ok    bool
}

// muteMembers brings every target to the state want asks for (nil toggles the
// group as one, groupMuteWant) and returns each target's flag afterwards, with
// the state that was aimed at.
func (s *Server) muteMembers(ctx context.Context, targets []zoneMemberVolume, want *bool) ([]zoneMuteMember, bool) {
	before := s.readMutes(ctx, targets)
	var answered []bool
	for _, b := range before {
		if b.ok {
			answered = append(answered, b.muted)
		}
	}
	target := groupMuteWant(want, answered)

	changed := make([]bool, len(targets))
	pressed := s.pressMutes(ctx, targets, before, target, changed)

	final := before
	if pressed {
		s.zoneMuteWait()
		final = s.readMutes(ctx, targets)
		// One more press for a member that still disagrees: the press did not
		// land, or the zone carried a mute to it in between and the press
		// flipped it back. Not read again: a third answer would only be
		// another guess, and the page reads the group on its next poll.
		again := make([]bool, len(targets))
		if s.pressMutes(ctx, targets, final, target, again) {
			for i := range targets {
				if again[i] {
					final[i] = muteRead{muted: target, ok: true}
					changed[i] = true
				}
			}
		}
	}

	out := make([]zoneMuteMember, len(targets))
	for i, m := range targets {
		out[i] = zoneMuteMember{Name: m.Name, IP: m.IP, IsSelf: s.isSelfMember(m), Muted: final[i].muted, Answered: final[i].ok, Changed: changed[i]}
		if final[i].ok && s.isSelfMember(m) {
			s.NoteBoxMute(final[i].muted)
		}
	}
	return out, target
}

// readMutes reads every target's flag at once: serially a speaker that does
// not answer would cost its full timeout before the next is even asked.
func (s *Server) readMutes(ctx context.Context, targets []zoneMemberVolume) []muteRead {
	out := make([]muteRead, len(targets))
	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if v, err := s.readMemberVolume(rctx, targets[i].IP); err == nil {
				out[i] = muteRead{muted: v.Muted, ok: true}
			}
		}(i)
	}
	wg.Wait()
	return out
}

// pressMutes presses MUTE on every target that answered and disagrees with
// want, and marks the ones whose key went out in pressed. Reports whether any
// key went out. A member that did not answer is left alone: its state is
// unknown, and the key is a toggle.
func (s *Server) pressMutes(ctx context.Context, targets []zoneMemberVolume, now []muteRead, want bool, pressed []bool) bool {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		sent bool
	)
	for i := range targets {
		if !now[i].ok {
			continue
		}
		cur := now[i].muted
		if _, press := muteDecision(cur, &want); !press {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m := targets[i]
			if s.isSelfMember(m) {
				// This speaker's own key goes out under its command lock, as
				// every other write to it does (handleBoxMute).
				s.boxCmdMu.Lock()
				defer s.boxCmdMu.Unlock()
			}
			pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			if err := s.pressMemberMute(pctx, m.IP); err != nil {
				s.logger.Info("group mute: member did not take the key", "member", m.Name, "ip", m.IP, "err", err)
				return
			}
			mu.Lock()
			pressed[i], sent = true, true
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	return sent
}

// isSelfMember reports whether m is this speaker.
func (s *Server) isSelfMember(m zoneMemberVolume) bool {
	return m.IsSelf || (s.boxHost != "" && m.IP == s.boxHost)
}

// pressMemberMute presses a member's MUTE key on its Bose port.
func (s *Server) pressMemberMute(ctx context.Context, host string) error {
	if s.pressMemberMuteFn != nil {
		return s.pressMemberMuteFn(ctx, host)
	}
	return boxapi.New(host).Key(ctx, "MUTE")
}

// zoneMuteWait is the pause before the second look (zoneMuteSettle).
func (s *Server) zoneMuteWait() {
	if s.zoneMuteWaitFn != nil {
		s.zoneMuteWaitFn()
		return
	}
	time.Sleep(zoneMuteSettle)
}
