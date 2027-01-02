package webui

import (
	"sync"
	"time"
)

// bassLogSettle is how long the bass slider has to rest before its writes are
// logged. Dragging it in the desktop app writes several times a second and the
// log is mirrored to the speaker's flash, so a drag becomes one line.
const bassLogSettle = 2 * time.Second

// bassLogState is what a run of bass writes has done so far.
type bassLogState struct {
	mu      sync.Mutex
	settle  time.Duration // 0 means bassLogSettle; a test shortens it
	timer   *time.Timer
	writes  int
	refused int
	asked   int // the last write
	sent    int
	err     error // the last refusal
}

// noteBassWrite adds one write to the run and logs the run once it has come to
// rest: Info with the last level, or Warn if any of its writes failed.
func (s *Server) noteBassWrite(asked, sent int, err error) {
	b := &s.bassLog
	b.mu.Lock()
	defer b.mu.Unlock()
	b.writes++
	b.asked, b.sent = asked, sent
	if err != nil {
		b.refused++
		b.err = err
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
	writes, refused, asked, sent, err := b.writes, b.refused, b.asked, b.sent, b.err
	b.writes, b.refused, b.err, b.timer = 0, 0, nil, nil
	b.mu.Unlock()
	switch {
	case writes == 0:
	case refused > 0:
		s.logger.Warn("bass: the speaker did not take a level", "asked", asked, "sent", sent,
			"writes", writes, "failed", refused, "err", err)
	default:
		s.logger.Info("bass: level sent to the speaker", "asked", asked, "sent", sent, "writes", writes)
	}
}
