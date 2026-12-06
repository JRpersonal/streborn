// sessionlost.go: the engine logged in, then dropped its session, and waits
// for a phone tap that nobody is going to make.

package spotify

import (
	"context"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// go-librespot opens two connections after a login: the access point (that
// is the "authenticated AP" / "authenticated Login5" pair) and the dealer, the
// websocket Spotify Connect runs over. When the FIRST dealer connect fails,
// AppPlayer.Run logs "failed connecting to dealer", closes the session and
// returns. The process stays up, its API answers, and in zeroconf mode it then
// sits without a session until somebody picks the speaker in the Spotify app.
// The saved login is never tried again on its own.
//
// Field (#2300, a Wireless Link Adapter): right after a box boot the network
// was slow, the dealer handshake timed out ten seconds after a good login, and
// the engine stayed without a session for 96 minutes. Nothing in STR noticed
// until a key was pressed, and that press then spent its whole budget getting
// the engine back. A restart reloads the saved login and dials the dealer
// again, which is all it takes once the network has settled.
//
// The same holds for "failed restoring session after logout": the engine
// tried to get back onto the saved login after a logout and could not.
//
// Event-driven on purpose: the engine says it out loud, so no timer or poll
// watches for it. Each line schedules at most one restart, a few seconds later
// (the network that just failed gets a moment), and heals back to back are
// spaced out by sessionLostGap so a speaker whose dealer stays unreachable is
// not restarted in a loop.

// sessionLostRestartDelay is how long after the line the engine is
// restarted. A var so tests can shorten it.
var sessionLostRestartDelay = 5 * time.Second

const (
	// sessionLostFirstGap is the spacing after the first heal; it doubles
	// with each further heal in a row, up to sessionLostMaxGap.
	sessionLostFirstGap = time.Minute
	sessionLostMaxGap   = 15 * time.Minute
	// sessionLostStreakReset: a heal this long after the previous one starts
	// a new streak, with no wait.
	sessionLostStreakReset = 30 * time.Minute
)

// isSessionLostLine reports whether a lowercased engine log line says the
// engine has given up on its session.
func isSessionLostLine(lc string) bool {
	return strings.Contains(lc, "failed connecting to dealer") ||
		strings.Contains(lc, "failed restoring session after logout")
}

// sessionLostGap is the minimum spacing before the next heal, given how many
// heals in a row came before it: none for the first, then 1, 2, 4, 8 and at
// most 15 minutes.
func sessionLostGap(streak int) time.Duration {
	if streak <= 0 {
		return 0
	}
	gap := sessionLostFirstGap
	for i := 1; i < streak; i++ {
		gap *= 2
		if gap >= sessionLostMaxGap {
			return sessionLostMaxGap
		}
	}
	return gap
}

// noteSessionLost schedules one engine restart after a lost-session line,
// when the speaker holds a login the restart can use and the backoff allows
// it.
func (m *Manager) noteSessionLost(line string) {
	now := time.Now()
	m.mu.Lock()
	if m.sessionLostPending {
		m.mu.Unlock()
		return
	}
	if !m.sessionLostHealAt.IsZero() && now.Sub(m.sessionLostHealAt) >= sessionLostStreakReset {
		m.sessionLostHealStreak = 0
	}
	gap := sessionLostGap(m.sessionLostHealStreak)
	if !m.sessionLostHealAt.IsZero() && now.Sub(m.sessionLostHealAt) < gap {
		wait := gap - now.Sub(m.sessionLostHealAt)
		streak := m.sessionLostHealStreak
		m.mu.Unlock()
		m.logger.Warn("spotify: the engine lost its Spotify session again; not restarting it this time, the next key press or a later attempt brings it back",
			"healsInARow", streak, "nextAttemptInS", int(wait.Seconds()), "line", line)
		return
	}
	run := m.engineRun
	m.sessionLostPending = true
	m.mu.Unlock()
	if !m.hasUsableCredential() {
		m.mu.Lock()
		m.sessionLostPending = false
		m.mu.Unlock()
		m.logger.Info("spotify: the engine lost its Spotify session and the speaker has no saved login to restart it with; waiting for the speaker to be picked in the Spotify app")
		return
	}
	m.logger.Warn("spotify: the engine could not open its Spotify Connect link and dropped its session; restarting it shortly so it logs back in by itself",
		"inS", sessionLostRestartDelay.Seconds())
	time.AfterFunc(sessionLostRestartDelay, func() { m.healLostSession(run) })
}

// healLostSession is the delayed half of noteSessionLost: it restarts the
// engine, unless that engine has been replaced or ended in the meantime (the
// supervise loop or a key press already started a fresh one), the session
// came back (a phone picked the speaker), or the login is gone.
func (m *Manager) healLostSession(run uint64) {
	m.mu.Lock()
	m.sessionLostPending = false
	sameRun := m.engineRun == run && m.engineStartedAt.After(m.engineExitedAt)
	m.mu.Unlock()
	if !sameRun {
		m.logger.Info("spotify: the engine that lost its session has been restarted already, nothing to heal")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	user := m.currentUsername(ctx)
	cancel()
	if user != "" {
		m.logger.Info("spotify: the engine has a session again, no restart needed", "user", anonymise.MaskAccount(user))
		return
	}
	if !m.hasUsableCredential() {
		return
	}
	m.mu.Lock()
	m.sessionLostHealAt = time.Now()
	m.sessionLostHealStreak++
	streak := m.sessionLostHealStreak
	m.mu.Unlock()
	m.logger.Warn("spotify: restarting the engine to get its lost Spotify session back", "healsInARow", streak)
	m.RestartEngineNow()
}
