// Thumb-trigger heuristic: treating a lone userActivityUpdate frame as a
// remote thumb press (see the Handler.OnThumbActivity contract).

package boxws

import (
	"context"
	"slices"
	"time"
)

// thumbExplainWindow is how close an explained event (volume/preset/now
// playing) must be to a userActivity for that activity to count as "explained"
// (i.e. NOT a thumb). thumbSettle is how long we wait after a lone userActivity
// before firing, to let any sibling event arrive and cancel it.
const (
	thumbExplainWindow = 600 * time.Millisecond
	thumbSettle        = 500 * time.Millisecond
	thumbDebounce      = 2 * time.Second
	// thumbBacklogMax bounds how long a lone userActivity waits for frames
	// that have arrived but are not handled yet.
	thumbBacklogMax = 30 * time.Second
	// userActivityLogDedup is the minimum gap between INFO log lines for an
	// incoming userActivity frame. A thumb press emits a single frame, so an
	// isolated press is always logged; a volume ramp emits many, which collapse
	// to one line per window so the NAND log does not churn (#187).
	userActivityLogDedup = 3 * time.Second
)

// thumbPress is a lone userActivity that waits to be decided.
type thumbPress struct {
	at    time.Time // when its frame arrived
	timer *time.Timer
}

// noteExplainedActivity records that a concrete, identifiable action just
// happened (volume change, preset/now-selection, now-playing change, power).
// It cancels any pending thumb fire, because that activity explains the
// userActivity ping and it is therefore not a thumb press. at is when the
// action's frame arrived; one that came after the settle window of a pending
// ping explains nothing about it, however late both are handled.
func (c *Client) noteExplainedActivity(at time.Time) {
	c.thumbMu.Lock()
	c.thumbExplained = at
	c.thumbPending = slices.DeleteFunc(c.thumbPending, func(p *thumbPress) bool {
		if at.Sub(p.at) > thumbSettle {
			return false
		}
		p.timer.Stop()
		return true
	})
	c.thumbMu.Unlock()
}

// userActivityFrame is noteUserActivity, and tells a handler that wants to know
// of every key somebody pressed when its frame arrived. Optional, must not
// block. STR's own key presses are left out.
func (c *Client) userActivityFrame(ctx context.Context, raw []byte) {
	c.noteUserActivity(ctx, raw)
	at := FrameTime(ctx, time.Now())
	if h, ok := c.handler.(interface{ OnUserActivity(at time.Time) }); ok && !c.ownKeyEcho(at) {
		h.OnUserActivity(at)
	}
}

// noteUserActivity handles a userActivityUpdate frame. If no explained event
// happened just before it, it arms a short settle timer; if no explained event
// arrives during the settle window either, it fires OnThumbActivity once
// (debounced). Both the before- and after-cases are covered, so a volume key
// (which emits volumeUpdated alongside userActivity, in either order) does not
// misfire. A frame that is the echo of one of STR's own key presses
// (NoteOwnKeyPress, NoteOwnKeyEcho) never arms the fire.
func (c *Client) noteUserActivity(ctx context.Context, raw []byte) {
	at := FrameTime(ctx, time.Now())
	// Read before taking thumbMu: c.mu and thumbMu are never held together.
	own := c.ownKeyEcho(at)
	c.thumbMu.Lock()
	defer c.thumbMu.Unlock()
	c.lastUserActivityOwn = own
	// Every userActivityUpdate is a physical key press (box or IR remote),
	// whether or not it is later explained by a sibling event. Stamp it for
	// LastUserActivity's spontaneous-power-off discriminator (#419). Handling
	// time on purpose: the standby it is compared with is stamped that way too.
	c.lastUserActivityAt = time.Now()
	if len(c.recentActivity) >= recentActivityMax {
		c.recentActivity = append(c.recentActivity[:0], c.recentActivity[1:]...)
	}
	c.recentActivity = append(c.recentActivity, c.lastUserActivityAt)
	// Record that a userActivity frame arrived at INFO (deduped), independent of
	// whether the heuristic ends up firing. A "the thumb key does nothing" report
	// (#187) is otherwise undiagnosable from a bundle: we cannot tell a frame that
	// never arrived (box sends nothing for thumbs on this firmware) from one that
	// arrived and was suppressed. The raw frame is also captured so we can see
	// whether it carries any attribute that distinguishes thumb-up from -down.
	if time.Since(c.lastUserActivityLog) > userActivityLogDedup {
		c.lastUserActivityLog = time.Now()
		c.logger.Info("box ws: user-activity frame received", "frame", preview(raw, 400))
	}
	if at.Sub(c.thumbExplained) < thumbExplainWindow {
		return // explained by a recent volume/preset/now-playing event
	}
	// The firmware answers every key, including the ones STR itself presses
	// over /key (the STOP that ends a native station before a UPnP push, the
	// remote key of a transport button on a source the speaker plays), with
	// the same lone userActivityUpdate a thumbs key makes. That echo is no
	// person: as a thumb it fired the thumb webhook and asked for a "thumb"
	// key re-sync, which expects dead keys and so ran its forced pass into
	// the music STR had just started, minutes later. The teardown classifier
	// already ignored the echo (#1394); the thumb heuristic must too.
	if own {
		c.logger.Info("box ws: user-activity frame is the echo of STR's own key press, ignored for the thumb trigger")
		return
	}
	// The same press again while it waits. A frame from later is a press of
	// its own: behind a slow frame several can wait side by side.
	if slices.ContainsFunc(c.thumbPending, func(p *thumbPress) bool { return at.Sub(p.at) <= thumbSettle }) {
		return
	}
	framePrev := preview(raw, 400) // captured for the fire log below
	deadline := time.Now().Add(thumbBacklogMax)
	p := &thumbPress{at: at}
	p.timer = time.AfterFunc(thumbSettle, func() {
		c.thumbMu.Lock()
		i := slices.Index(c.thumbPending, p)
		if i < 0 {
			// An explained event came in while this fire was on its way.
			c.thumbMu.Unlock()
			return
		}
		// The frame that explains this one may have arrived and still wait
		// behind a slow one. Deciding now read every preset key pressed on a
		// speaker short of memory as a thumbs key too (#3016).
		if c.FramesWaiting(at.Add(thumbSettle)) && time.Now().Before(deadline) {
			p.timer.Reset(thumbSettle)
			c.thumbMu.Unlock()
			return
		}
		c.thumbPending = slices.Delete(c.thumbPending, i, i+1)
		// Two that waited can be decided in either order.
		if !c.thumbLastFire.IsZero() && at.Sub(c.thumbLastFire).Abs() < thumbDebounce {
			c.thumbMu.Unlock()
			// Otherwise invisible, which makes a "the thumb key does nothing"
			// report (#187) impossible to diagnose from a bundle: a missing
			// frame and a suppressed one look the same. Only activity that was
			// not explained at arrival gets here, so it stays rare.
			c.logger.Info("box ws: user-activity debounced, thumb already fired recently")
			return
		}
		c.thumbLastFire = at
		c.thumbMu.Unlock()
		c.logger.Info("box ws: lone user-activity -> thumb trigger", "frame", framePrev)
		if c.handler != nil {
			c.handler.OnThumbActivity(ctx)
		}
	})
	c.thumbPending = append(c.thumbPending, p)
}
