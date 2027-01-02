package webui

import (
	"sync"
	"time"
)

// bassLogSettle is how long the bass slider has to rest before its writes are
// logged. Dragging it in the desktop app writes several times a second and the
// log is mirrored to the speaker's flash, so a drag becomes one line.
const bassLogSettle = 2 * time.Second

// bassWrite is one write: the level asked for and the level sent.
type bassWrite struct{ asked, sent int }

// bassLogState is what a run of bass writes has done so far.
type bassLogState struct {
	mu      sync.Mutex
	settle  time.Duration // 0 means bassLogSettle; a test shortens it
	timer   *time.Timer
	writes  int
	refused int
	last    bassWrite // the last write
	failed  bassWrite // the last one that failed, and why
	err     error
}

// noteBassWrite adds one write to the run and logs the run once it has come to
// rest: Info with the last level, or Warn with the last failed one.
func (s *Server) noteBassWrite(asked, sent int, err error) {
	b := &s.bassLog
	b.mu.Lock()
	defer b.mu.Unlock()
	b.writes++
	b.last = bassWrite{asked, sent}
	if err != nil {
		b.refused++
		b.failed, b.err = b.last, err
	}
	settle := b.settle
	if settle == 0 {
		settle = bassLogSettle
	}
	if b.timer != nil && b.timer.Stop() {
		b.timer.Reset(settle)
		return
	}
	b.timer = time.AfterFunc(settle, s.logBassWrites)
}

func (s *Server) logBassWrites() {
	b := &s.bassLog
	b.mu.Lock()
	writes, refused, last, failed, err := b.writes, b.refused, b.last, b.failed, b.err
	b.writes, b.refused, b.err, b.timer = 0, 0, nil, nil
	b.mu.Unlock()
	switch {
	case writes == 0:
	case refused > 0:
		s.logger.Warn("bass: the speaker did not take a level", "asked", failed.asked, "sent", failed.sent,
			"writes", writes, "failed", refused, "err", err)
	default:
		s.logger.Info("bass: level sent to the speaker", "asked", last.asked, "sent", last.sent, "writes", writes)
	}
}
