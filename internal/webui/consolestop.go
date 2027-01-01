package webui

// consolestop.go: Stop hands a console's own input back (#2591).
//
// A CineMate stopped by STR used to stay on the adapter's silent, stopped
// source while the television kept running, and its owner reached for the
// Bose remote to get the TV sound back. STR remembers the input its playback
// took the speaker away from (consoleInputState.note, consoleinput.go) and
// selects it again on Stop. Only on Stop: the power button keeps putting the
// speaker into standby, and a power-off or a source the listener picks makes
// STR forget the input.
//
// The CineMate itself turned out not to take its TV input from the adapter at
// all (v1.20.1 diagnostic, 2026-12-19): /select LOCAL is refused with 1005,
// and the AUX key leaves the adapter on INVALID_SOURCE after a moment of
// LOCAL. So a console's LOCAL is not handed back; Stop just stops there. A
// soundbar's PRODUCT socket still is.

import (
	"context"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// forget drops the remembered input: the listener switched the speaker off or
// picked a source themselves.
func (c *consoleInputState) forget() {
	c.mu.Lock()
	c.back = consoleInput{}
	c.mu.Unlock()
}

// forgetLeft drops the remembered input and the one the speaker left last: it
// left that one by itself (tvwake.go). With only the first gone, a moment of
// INVALID_SOURCE within consoleInputViaInvalid of the switch would have note
// take the radio for STR's takeover after all.
func (c *consoleInputState) forgetLeft() {
	c.mu.Lock()
	c.back, c.left = consoleInput{}, consoleInput{}
	c.mu.Unlock()
}

// take hands out the remembered input once, if it is not older than
// consoleInputBackTTL.
func (c *consoleInputState) take(now time.Time) (consoleInput, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	in := c.back
	c.back = consoleInput{}
	if !in.set() || now.Sub(in.at) > consoleInputBackTTL {
		return consoleInput{}, false
	}
	return in, true
}

// consoleInputItem is the /select ContentItem for in. A PRODUCT socket needs
// its account; when the bus frame carried none, the speaker's own list decides,
// and only when it has exactly one such socket. ok is false when it cannot be
// told which socket it was.
func (s *Server) consoleInputItem(ctx context.Context, in consoleInput) (string, bool) {
	if in.source == "LOCAL" {
		// No sourceAccount at all: that is how the speaker reports it (#491).
		return `<ContentItem source="LOCAL"></ContentItem>`, true
	}
	acct := in.account
	if acct == "" {
		if s.boxHost == "" {
			return "", false
		}
		sctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		srcs, err := boxapi.New(s.boxHost).GetSources(sctx)
		cancel()
		if err != nil {
			return "", false
		}
		n := 0
		for _, have := range srcs {
			if strings.EqualFold(have.Source, in.source) && have.SourceAccount != "" {
				acct = have.SourceAccount
				n++
			}
		}
		if n != 1 {
			return "", false
		}
	}
	return `<ContentItem source="` + xmlAttr(in.source) + `" sourceAccount="` + xmlAttr(acct) + `"></ContentItem>`, true
}

// selectConsoleItem hands item to the speaker's /select.
func (s *Server) selectConsoleItem(ctx context.Context, item string) error {
	if s.consoleIn.selectFn != nil {
		return s.consoleIn.selectFn(ctx, item)
	}
	return boxapi.New(s.boxHost).SelectContentItem(ctx, item)
}

// waitForSource polls the speaker until it reports src, for up to the verify
// window. Reports whether it got there.
func (s *Server) waitForSource(ctx context.Context, src string) bool {
	every, within := s.consoleIn.verifyEvery, s.consoleIn.verifyFor
	if every <= 0 {
		every = 500 * time.Millisecond
	}
	if within <= 0 {
		within = 4 * time.Second
	}
	deadline := time.Now().Add(within)
	for {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		np, err := s.readBoxNow(rctx)
		cancel()
		if err == nil && np != nil && strings.EqualFold(np.Source, src) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(every):
		}
	}
}

// localHoldFor is how long LOCAL must stay after the AUX key before the switch
// counts. A CineMate 120's adapter showed LOCAL for 16 ms to 2 s after the
// key, then INVALID_SOURCE: the console had been asked and did not follow
// (#2591, 2026-12-19).
const localHoldFor = 3 * time.Second

// localHolds waits for the speaker to report LOCAL and then for it to stay
// there for localHoldFor. Any other source read in that time means the switch
// did not hold; an unreadable moment says nothing either way.
func (s *Server) localHolds(ctx context.Context) bool {
	if !s.waitForSource(ctx, "LOCAL") {
		return false
	}
	every, hold := s.consoleIn.verifyEvery, s.consoleIn.holdFor
	if every <= 0 {
		every = 500 * time.Millisecond
	}
	if hold <= 0 {
		hold = localHoldFor
	}
	deadline := time.Now().Add(hold)
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(every):
		}
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		np, err := s.readBoxNow(rctx)
		cancel()
		if err == nil && np != nil && !strings.EqualFold(np.Source, "LOCAL") {
			return false
		}
		if !time.Now().Before(deadline) {
			return true
		}
	}
}

// noteConsoleTVUnreachable records a switch to LOCAL that did not hold, with
// one INFO line per agent run; Stop leaves LOCAL alone from then on.
func (s *Server) noteConsoleTVUnreachable(route string) {
	if s.consoleIn.noteTVUnreachable() {
		s.logger.Info("input: the speaker refused LOCAL through /select and the AUX key did not keep it there; the console does not switch to its TV input for STR, the TV or the Bose remote does",
			"route", route)
		return
	}
	s.logger.Debug("input: the switch to LOCAL did not hold again", "route", route)
}

// handBackConsoleInput is called by Stop once the stop went through: when STR's
// playback took the speaker away from a console input, it goes back there.
func (s *Server) handBackConsoleInput() {
	if in, ok := s.consoleIn.take(time.Now()); ok {
		go s.returnToConsoleInput(in)
	}
}

// returnToConsoleInput is Stop's hand-back: the speaker goes to the input STR's
// playback took it away from. Runs after the stop itself, in its own goroutine.
//
// Safe by construction: it acts only while the speaker still sits on one of
// STR's own sources (a standby, or a source the listener picked meanwhile, is
// left alone), and only with an input the speaker itself reported. /select is
// the way in; the AUX key, which is what the remote sends for the analogue
// input, is the fallback for a LOCAL the speaker does not take that way, and
// it counts only when LOCAL stays. A console's LOCAL is not tried at all: its
// adapter takes it neither way (#2591).
func (s *Server) returnToConsoleInput(in consoleInput) {
	if s.boxHost == "" && s.boxNowReadFn == nil {
		return
	}
	// A console's adapter cannot switch it to the television: the try was
	// /select refused with 1005, then the AUX key into a moment of LOCAL and
	// INVALID_SOURCE after it, so Stop left a CineMate 120 on no source at all
	// (#2591, 2026-12-19). Stop just stops there; the TV or the Bose remote
	// switches the console. Likewise once a switch to LOCAL did not hold on
	// any speaker: one AUX press that did not work is enough.
	if in.source == "LOCAL" && (s.isConsoleSpeaker() || s.consoleIn.tvWasUnreachable()) {
		s.logger.Debug("stop: the speaker was on its TV input before STR played; a console does not take it from STR, left stopped",
			"console", s.isConsoleSpeaker(), "switchDidNotHold", s.consoleIn.tvWasUnreachable())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
	np, err := s.readBoxNow(rctx)
	rcancel()
	if err != nil || np == nil {
		s.logger.Debug("stop: speaker unreadable, not switching back to its input", "input", in.source, "err", err)
		return
	}
	if now := np.Source; !isSTRPlaySource(now) && now != "INVALID_SOURCE" {
		s.logger.Debug("stop: the speaker left STR's source already, not switching back to its input",
			"input", in.source, "source", now)
		return
	}
	item, ok := s.consoleInputItem(ctx, in)
	if !ok {
		s.logger.Info("stop: the speaker was on a console input before STR played, but which socket cannot be told; left stopped",
			"input", in.source)
		return
	}
	via := "select"
	selErr := s.selectConsoleItem(ctx, item)
	reached := selErr == nil && s.waitForSource(ctx, in.source)
	if !reached && in.source == "LOCAL" {
		if err := s.consoleInputKey(ctx, "AUX_INPUT"); err == nil {
			via = "select, then the AUX key"
			// A moment of LOCAL is not the switch (localHoldFor).
			reached = s.localHolds(ctx)
			if !reached {
				s.noteConsoleTVUnreachable("stop")
			}
		}
	}
	args := []any{"input", in.source, "via", via, "reached", reached,
		"tookOverAgo", time.Since(in.at).Round(time.Second).String()}
	if in.account != "" {
		args = append(args, "account", in.account)
	}
	if selErr != nil {
		args = append(args, "selectErr", selErr.Error())
	}
	s.logger.Info("stop: put the speaker back on the input it was on before STR played", args...)
}
