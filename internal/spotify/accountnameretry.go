package spotify

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// Asking for an account's display name again after Spotify did not answer.
//
// On an engine that reports the plan itself, /v1/me is asked only for the
// display name (accountProductAt, nameOnly), and the plan check that makes the
// call runs once per engine process: once the engine's plan is in hand,
// PremiumRequired has no reason to read again. So a single 429 meant no name
// until the engine restarted, and the apps showed "an account without a known
// name" for days (#2318: three speakers, every try answered 429).
//
// A try that gets no answer therefore schedules one more, a few minutes, then
// longer, later, and never sooner than Spotify's own quiet window
// (productQuietUntil, which honours Retry-After). Nothing runs on a timer: the
// retry is started by the next /spotify/info read once it is due (the apps
// read that anyway while they show Spotify), so a speaker nobody looks at asks
// nobody. After the last retry the name waits for the next engine process.

// nameRetryBackoff are the waits before the retries of one engine process, in
// order. Its length is the number of retries.
var nameRetryBackoff = []time.Duration{2 * time.Minute, 10 * time.Minute, time.Hour}

// nameRetryMeURL is where a scheduled retry asks; a variable only so a test
// can answer as Spotify.
var nameRetryMeURL = spotifyMeURL

// scheduleNameRetry plans the next try for user's display name after one that
// got no answer. A no-op when the engine process changed since the try began
// (gen), which resets the schedule anyway. why goes into the log line.
func (m *Manager) scheduleNameRetry(user string, gen uint64, why string) {
	m.mu.Lock()
	if m.productGen != gen {
		m.mu.Unlock()
		return
	}
	if m.nameRetries >= len(nameRetryBackoff) {
		m.nameRetryAt = time.Time{}
		m.mu.Unlock()
		m.logger.Info("spotify: no more tries for the account name in this engine process",
			"tries", len(nameRetryBackoff)+1, "why", why, "user", anonymise.MaskAccount(user))
		return
	}
	wait := nameRetryBackoff[m.nameRetries]
	if quiet := time.Until(m.productQuietUntil); quiet > wait {
		wait = quiet
	}
	m.nameRetries++
	m.nameRetryAt = time.Now().Add(wait)
	n := m.nameRetries
	m.mu.Unlock()
	m.logger.Info("spotify: will ask Spotify for the account name again",
		"in", wait.Round(time.Second), "retry", n, "of", len(nameRetryBackoff), "why", why, "user", anonymise.MaskAccount(user))
}

// takeNameRetryDue reports whether a scheduled name retry is due now, and
// consumes it, so two reads at the same moment start one try.
func (m *Manager) takeNameRetryDue(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.nameRetryAt.IsZero() || now.Before(m.nameRetryAt) {
		return false
	}
	m.nameRetryAt = time.Time{}
	return true
}

// retryAccountName is one scheduled try: the plan check without its five
// minute cache, which would otherwise answer from the engine's plan and ask
// Spotify nothing.
func (m *Manager) retryAccountName(ctx context.Context, meURL string) {
	if !m.musicStarting() {
		m.learnProfileNames() // a name found there ends the question
	}
	m.accountProductRead(ctx, meURL, readNameRetry)
}

// The short burst after the engine had no access token.
//
// The retries above are minutes apart because they wait out Spotify. A try
// that never reached Spotify because the engine handed out no token is a
// different case: the engine was still busy logging in, typically right after
// another account connected from the Spotify app (an ST30, 2026-12-12: the
// token call ran into its deadline four seconds after the new login). The
// token comes within seconds there, so the account's name is asked for again
// after 5, 15 and 45 seconds, once per engine process. This is the one place a
// goroutine waits on its own instead of the next /spotify/info read: the apps
// showed "an account whose name is not known yet" right after the person
// connected, which is exactly when they look. When the burst ends without a
// name, the minutes-apart schedule above takes over.

// nameTokenBurst are the waits before each try of the burst; a variable only
// so a test can shorten them.
var nameTokenBurst = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}

// startNameTokenBurst starts the burst for user's name in engine process gen,
// and reports whether it did: false when one already ran or runs in this
// engine process, or the process changed since the read began.
func (m *Manager) startNameTokenBurst(user string, gen uint64, meURL string) bool {
	if user == "" {
		return false
	}
	m.mu.Lock()
	if m.productGen != gen || m.nameBurstStarted {
		m.mu.Unlock()
		return false
	}
	m.nameBurstStarted = true
	m.mu.Unlock()
	m.logger.Info("spotify: the engine had no access token for the account name, asking again shortly",
		"in", nameTokenBurst[0], "tries", len(nameTokenBurst), "user", anonymise.MaskAccount(user))
	go m.runNameTokenBurst(user, gen, meURL)
	return true
}

// runNameTokenBurst is the burst itself. It stops as soon as the name is known
// or the question was answered, and when the engine process changes (a new
// process starts its own reads).
func (m *Manager) runNameTokenBurst(user string, gen uint64, meURL string) {
	for i, wait := range nameTokenBurst {
		time.Sleep(wait)
		m.mu.Lock()
		// Another account in the same process gets its own tries.
		same := m.productGen == gen && (m.productUser == "" || m.productUser == user)
		m.mu.Unlock()
		if !same || !m.wantsAccountName(user) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		m.accountProductRead(ctx, meURL, readNameBurst)
		cancel()
		if m.AccountNames()[user] != "" {
			m.logger.Info("spotify: learned the account name on a later try, the engine had no access token for the first",
				"try", i+1, "user", anonymise.MaskAccount(user))
			return
		}
		if !m.wantsAccountName(user) {
			// Spotify answered without a name (a token without the scope).
			return
		}
	}
	m.scheduleNameRetry(user, gen, "no access token from the engine")
}
