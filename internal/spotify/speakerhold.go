package spotify

import "time"

// speakerhold.go: STR has the speaker for something short of its own (an
// announcement, the built-in game) and puts back what played by itself.
//
// Live on a Portable (2026-12-26): two announcements back to back over a
// Spotify key. The first one's resume told the engine to play; the engine
// reported "playing" 2.7 s later, when the second clip had just taken the
// speaker. That read as "app playback with the box on another source", the
// auto-switch pushed the plain Spotify stream over the clip, and the clip was
// gone after 0.4 s.
//
// While a hold stands nothing the engine does by itself may point the speaker
// at the stream. A play started in the Spotify app still wins: appPlayIntent
// tells it from the engine running on and from the echo of STR's own resume.
// Within ownEngineCmdIntentWindow of such a resume the two look the same, and
// then the hold wins and the clip plays out.

// HoldSpeaker starts a hold and returns its release, which may be called more
// than once. max bounds a hold whose release never comes.
func (m *Manager) HoldSpeaker(max time.Duration) (release func()) {
	if m == nil {
		return func() {}
	}
	h := &speakerHold{until: time.Now().Add(max)}
	m.mu.Lock()
	if m.speakerHolds == nil {
		m.speakerHolds = map[*speakerHold]struct{}{}
	}
	m.speakerHolds[h] = struct{}{}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.speakerHolds, h)
		m.mu.Unlock()
	}
}

// speakerHold is one hold; its address tells it from the others.
type speakerHold struct{ until time.Time }

// speakerHeldLocked reports whether any hold stands (mu held).
func (m *Manager) speakerHeldLocked(now time.Time) bool {
	for h := range m.speakerHolds {
		if now.Before(h.until) {
			return true
		}
	}
	return false
}
