package spotify

// A speaker that keeps Spotify logins, none of which can play (#2737).
//
// The one account that played was removed from the speaker. What stayed was
// the login of an account Spotify refuses here, so nobody was signed in, and
// canRecall was still true, because a login is on the speaker. The apps read
// that as "Has an account", and a key of the removed account carried no mark,
// although a press of it could only end in "no Spotify login": a start never
// signs in with a stored login whose audio Spotify refuses (bestStoredLogin).
//
// The answer here is the one such a press would meet, nothing more. It comes
// from refused.json (the refusal Spotify gave on this speaker) and, for the
// word "free", from the plan the speaker read while that account was signed in
// (plans.json). A login whose account is not on record as refused is never
// blocked here, also when its remembered plan is free or its plan is unknown:
// the next start signs in with it and finds out.
//
// It clears without a step of its own. Another account signing in ends the
// signed-out state. A renewed plan shows when its account signs in again or
// one of its keys is pressed: both read the plan afresh, and the first audio
// drops the refusal (accountrefused.go).

// keepsLoginsSignedOut reports whether nobody is signed in, the engine has no
// login to start with, and the speaker still keeps a usable one. False while
// the engine restarts: it has its login then and signs in by itself.
func (m *Manager) keepsLoginsSignedOut(active string) bool {
	return active == "" && !m.engineHasLogin() && m.hasUsableCredential()
}

// savedLoginBlocked says why none of the logins kept on a signed-out speaker
// can play: "free" when one of them is a free account (Premium is the cure),
// "refused" when Spotify refuses them for anything else, "" when somebody is
// signed in, nothing is kept, or a start would sign in with one of them.
func (m *Manager) savedLoginBlocked(active string) string {
	if !m.keepsLoginsSignedOut(active) {
		return ""
	}
	if _, _, ok := m.bestStoredLogin(); ok {
		return ""
	}
	why := ""
	for _, user := range m.storedAccounts() {
		if !m.hasUsableAccountCopy(user) {
			continue
		}
		m.mu.Lock()
		free := planIsFree(m.accountPlanLocked(user, ""))
		m.mu.Unlock()
		if free {
			return keyAcctFree
		}
		why = keyAcctRefused
	}
	return why
}
