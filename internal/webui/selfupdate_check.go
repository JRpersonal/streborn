package webui

// One release check at a time, shared by everybody who asks for one.
//
// The phone page looks for a new version by itself once a day (#2796), so a
// check can be running when somebody else taps Update, or while another phone
// walks the speakers and asks this one. Neither may be refused for it: an
// install does not wait for a check at all, and a second check takes the
// result of the first.

import (
	"context"
	"time"
)

var (
	selfUpdateCheckBudget = 45 * time.Second
	// selfUpdateQuietBudget is shorter: whoever joins a quiet check that fails
	// then runs their own, and both have to fit into the 75 s a phone or the
	// speaker driving an "update all" waits for the answer.
	selfUpdateQuietBudget = 20 * time.Second
)

// selfUpdateCheckRun is one "check" action in progress. err is set before done
// is closed.
type selfUpdateCheckRun struct {
	done  chan struct{}
	err   error
	quiet bool
}

// joinCheck returns the check to wait for, and whether the caller has to run
// it. Nil while an install or an engine fetch runs.
func (u *selfUpdater) joinCheck(quiet bool) (run *selfUpdateCheckRun, lead bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.busy {
		return nil, false
	}
	if u.check != nil {
		return u.check, false
	}
	u.check = &selfUpdateCheckRun{done: make(chan struct{}), quiet: quiet}
	return u.check, true
}

// sharedCheck answers the "check" action. ran is false when an install holds
// the updater.
func (s *Server) sharedCheck(ctx context.Context, quiet bool) (ran bool, err error) {
	for {
		run, lead := s.selfUpd.joinCheck(quiet)
		if run == nil {
			return false, nil
		}
		if lead {
			return true, s.leadCheck(ctx, run)
		}
		select {
		case <-run.done:
		case <-ctx.Done():
			return true, ctx.Err()
		}
		if quiet || !run.quiet {
			return true, run.err
		}
		if run.err == nil {
			// The quiet check left the state alone; for the one who asked, a
			// check that went well clears an old failure as always.
			if s.selfUpd.beginCheck() {
				s.selfUpd.endCheck(nil)
			}
			return true, nil
		}
		// A quiet check gives up early and says nothing: run a real one.
	}
}

// leadCheck runs the check. It goes on when the phone that asked is gone,
// because others may be waiting for it.
func (s *Server) leadCheck(ctx context.Context, run *selfUpdateCheckRun) error {
	budget := selfUpdateCheckBudget
	if run.quiet {
		budget = selfUpdateQuietBudget
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()
	defer func() {
		s.selfUpd.mu.Lock()
		s.selfUpd.check = nil
		s.selfUpd.mu.Unlock()
		close(run.done)
	}()
	_, run.err = s.selfUpdateCheckAs(ctx, run.quiet)
	return run.err
}
