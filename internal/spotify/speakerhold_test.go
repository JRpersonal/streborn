package spotify

import (
	"context"
	"testing"
	"time"
)

func switchCounter(m *Manager) chan struct{} {
	switched := make(chan struct{}, 8)
	m.SetOnActivate(func(context.Context) { switched <- struct{}{} })
	return switched
}

func didSwitch(ch chan struct{}, wait time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(wait):
		return false
	}
}

// The field case: STR's own resume 3 s ago, the speaker just taken by the next
// announcement, and the engine reports "playing" late.
func TestTheEngineRunningOnDoesNotTakeAHeldSpeaker(t *testing.T) {
	m := newStallTestManager()
	switched := switchCounter(m)
	m.lastOwnStartCmd = time.Now().Add(-3 * time.Second)
	release := m.HoldSpeaker(time.Minute)

	m.handleEnginePlaying(nil)
	m.repointBox("spotify:playlist:a", "spotify:playlist:b")
	m.pointBoxAtStreamIfDetached()
	if didSwitch(switched, 100*time.Millisecond) {
		t.Fatal("the speaker was pointed at Spotify while an announcement held it")
	}
	m.mu.Lock()
	repause := m.drainRepause
	m.mu.Unlock()
	if !repause {
		t.Error("the engine may play on to nobody during the hold")
	}

	release()
	release()
	m.handleEnginePlaying(nil)
	if !didSwitch(switched, 2*time.Second) {
		t.Error("the hold outlived its release")
	}
}

// Somebody presses play in the Spotify app during the clip: the engine had
// stopped and STR sent it nothing.
func TestAPlayFromTheSpotifyAppTakesAHeldSpeaker(t *testing.T) {
	m := newStallTestManager()
	switched := switchCounter(m)
	defer m.HoldSpeaker(time.Minute)()
	m.handleEnginePlaying(nil)
	if !didSwitch(switched, 2*time.Second) {
		t.Error("a play from the Spotify app did not take the speaker")
	}
}

func TestSpeakerHoldsAreCountedAndBounded(t *testing.T) {
	m := newStallTestManager()
	held := func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.speakerHeldLocked(time.Now())
	}
	first, second := m.HoldSpeaker(time.Minute), m.HoldSpeaker(time.Minute)
	first()
	first()
	if !held() {
		t.Error("releasing one hold twice ended the other")
	}
	second()
	if held() {
		t.Error("held after every release")
	}
	m.HoldSpeaker(-time.Second)
	if held() {
		t.Error("a hold outlived its bound")
	}
}
