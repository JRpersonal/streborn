package spotify

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// An account's display name from Spotify's own client service.
//
// /v1/me belongs to the public Web API, whose quota every engine with this
// client id shares: it answers 429 for days, and an account with a random id
// then has no name. The profile view is what Spotify's own apps read. It takes
// the engine's session token, and it names any account, so one token serves
// every login stored here (docs/streaming/spotify.md has the evidence).
//
// Asked by the plan round, a minute after a login (accountplanlearn.go), and
// before a due /v1/me retry; never while music starts. /v1/me stays as it was.
//
// Written small on purpose, the agent has little room left on flash.

// profileViewURL is a variable only so the tests ask nobody outside.
var profileViewURL = "https://spclient.wg.spotify.com/user-profile-view/v3/profile/"

// profileNameSettle is the wait between two looks at whether music starts, at
// most profileNameLooks of them.
var profileNameSettle = 5 * time.Second

const profileNameLooks = 12

// profileNameEvery is the least time between two questions about one account.
const profileNameEvery = 6 * time.Hour

// profileNameTimeout bounds one question, the engine's token included.
const profileNameTimeout = 10 * time.Second

// musicStarting: a start is under way, or a song was loaded moments ago.
func (m *Manager) musicStarting() bool {
	m.mu.Lock()
	until, loaded := m.recallUntil, m.lastLoadCommitAt
	m.mu.Unlock()
	return time.Until(until) > 0 || time.Since(loaded) < 15*time.Second
}

// learnProfileNames asks once for each stored account without a name. A
// caller that comes while another one asks leaves it to that one.
func (m *Manager) learnProfileNames() {
	if !m.profileNameMu.TryLock() {
		return
	}
	defer m.profileNameMu.Unlock()
	gen := m.loginGeneration()
	names := m.AccountNames()
	token := ""
	for _, account := range m.storedAccounts() {
		m.mu.Lock()
		at := m.planLearn.nameAsks[account]
		m.mu.Unlock()
		if names[account] != "" || time.Since(at) < profileNameEvery {
			continue
		}
		for n := 0; m.musicStarting(); n++ {
			if n == profileNameLooks {
				return
			}
			time.Sleep(profileNameSettle)
		}
		source, answer := "engine-token", ""
		ctx, cancel := context.WithTimeout(context.Background(), profileNameTimeout)
		var data []byte
		var err error
		if token == "" {
			token, err = m.engineAccessToken(ctx)
		}
		if err == nil {
			source = "profile-view"
			m.mu.Lock()
			if m.planLearn.nameAsks == nil {
				m.planLearn.nameAsks = map[string]time.Time{}
			}
			m.planLearn.nameAsks[account] = time.Now()
			m.mu.Unlock()
			data, err = m.spotifyWebGetWith(ctx, profileViewURL+url.PathEscape(account)+"?playlist_limit=0&artist_limit=0&episode_limit=0", token)
		}
		cancel()
		if err != nil {
			// The end of it only: before that stands the address, with the
			// account's id in it.
			answer = planSourceWhy(source, err)
			answer = strings.TrimSpace(answer[strings.LastIndex(answer, ": ")+1:])
		} else {
			answer = m.keepProfileName(gen, account, data)
		}
		m.logger.Info("spotify: asked for an account's name", "source", source, "answer", answer)
		if err != nil && answer != "profile-view-404" {
			return // the next account would hear the same
		}
	}
}

// keepProfileName remembers the name in a profile view of account, unless it
// is another account's, none, or only the id again. Says which it was.
func (m *Manager) keepProfileName(gen uint64, account string, data []byte) string {
	var p struct{ URI, Name string }
	_ = json.Unmarshal(data, &p)
	id, _ := url.PathUnescape(strings.TrimPrefix(p.URI, "spotify:user:"))
	if !strings.EqualFold(id, account) {
		return "200, not this account"
	}
	if name := cleanAccountName(p.Name); name != "" && !strings.EqualFold(name, account) {
		// No plan in it; the name is kept unless the login was removed.
		m.keepLearnedPlan(gen, account, "", name)
		return "200"
	}
	return "200, no name"
}
