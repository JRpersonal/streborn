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
	m.accountProductRead(ctx, meURL, true)
}
