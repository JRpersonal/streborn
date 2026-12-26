// busyaccount.go: a Spotify key no longer takes an account's single stream
// away from a person who is listening on another device, in both directions.
//
// Spotify lets an account stream on ONE device at a time. In a household the
// speaker's keys are saved under the accounts of the people who live there, so
// a key of person A pressed at home took A's session over and stopped A's
// phone; and when A started Spotify on the phone, Spotify took the session off
// the speaker and the music at home stopped (Jens, 2026-12-12).
//
// Forward (a key press, from the speaker, the app or the phone page): before
// the recall switches the engine to the key's account, the speaker asks whether
// that account is PLAYING on another device right now. If it is, and the key's
// list is one every account can play, the key plays with another household
// account the speaker holds a working login for and that is itself not playing
// anywhere: the logged-in account first (no switch, no restart), otherwise the
// first stored one in name order. A paused account is not busy.
//
// Reverse (the session moves away): when Spotify takes the session off the
// speaker because another device of the same account started playing (the
// owner's phone, a laptop, a car), and the speaker was playing a key, the
// speaker goes on with another such account from where the room was (same
// song, about the same place). It never takes the session back from the
// owner's device: recallReclaim, which repeats a recall that lost its session
// while starting, now does that only when nothing plays on the other device.
//
// How "playing elsewhere" is found out:
//
//   - for the account the engine is logged in as: the engine's own Connect
//     cluster (GET /connect/devices, fork and upstream since 2026-10), which
//     Spotify pushes to every device of the account. Local, no Web API, no
//     rate limit. Falls back to the Web API with the engine's own token when
//     the engine has no cluster yet.
//   - for another stored account: the Web API (GET /v1/me/player) with a token
//     the engine mints from that account's stored login without switching to
//     it (POST /token/account, JRpersonal/go-librespot "token_for_account").
//     Nothing is connected or registered for that account, so its phone sees
//     nothing. An engine without the endpoint answers nothing here, and the
//     key then switches to its account exactly as before.
//
// What a key's list allows: albums, artists, tracks, shows and episodes play
// with any account; a playlist only when Spotify's public oEmbed knows it (a
// private playlist of A may not play under B); Liked Songs and any collection
// never (under B it is B's list). Anything not confirmed keeps today's
// behaviour.
//
// Everything that cannot be confirmed (an engine without the endpoint, the Web
// API rate-limiting, no free household account) keeps today's behaviour: the
// key switches to its own account, the session moves, nothing is reclaimed.
// The check is on by default and can be turned off per speaker
// (SetBusyCheckEnabled, /api/debug/spotify-busy-check).

package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// engineFeatureTokenForAccount: POST /token/account mints an access token for
// another stored login without switching the engine (JRpersonal/go-librespot,
// feat/token-for-account).
const engineFeatureTokenForAccount = "token_for_account"

// busyCheckOffFile, in the per-account store, turns the check off on this
// speaker. Not a .json file, so it is never read as a stored login.
const busyCheckOffFile = "busy-account-check-off"

// spotifyPlayerURL is the Web API answer about an account's current playback.
var spotifyPlayerURL = "https://api.spotify.com/v1/me/player"

// busyOEmbedURL is the public endpoint a playlist is confirmed public with.
var busyOEmbedURL = spotifyOEmbedURL

// Timing. Vars so the tests can shorten them.
var (
	// busyCheckBudget bounds the whole forward decision on a key press: the
	// check of the key's account, the list check and the candidates. Past it
	// the key switches to its own account as before.
	busyCheckBudget = 8 * time.Second
	// takeoverSettle is how long the reverse path waits after the engine
	// reported the transfer before it reads who took the session: long enough
	// for the cluster update to land and for a running recall's own check
	// (recallReclaim) to claim the transfer first.
	takeoverSettle = 1500 * time.Millisecond
	// takeoverBudget bounds the reverse continuation (checks, account switch,
	// load).
	takeoverBudget = 45 * time.Second
)

// The cases the forward choice is logged under, beside keyaccount.go's.
const (
	// keyAcctBusyUseLoggedIn: the key's account plays on another device, the
	// logged-in account is free, the key plays with it without a switch.
	keyAcctBusyUseLoggedIn = "busy-elsewhere-uses-logged-in-account"
	// keyAcctBusyUseStored: as above with another stored account, switched to.
	keyAcctBusyUseStored = "busy-elsewhere-uses-stored-account"
)

// busyVerdict is what the speaker found out about one account.
type busyVerdict int

const (
	busyUnknown busyVerdict = iota // could not be found out: keep today's behaviour
	busyNo                         // nothing plays on another device (paused counts as not playing)
	busyYes                        // another device plays this account right now
)

func (v busyVerdict) String() string {
	switch v {
	case busyNo:
		return "free"
	case busyYes:
		return "playing-elsewhere"
	}
	return "unknown"
}

// busyAnswer is one account's state and where it came from. No device name:
// that is the personal part ("Kim's iPhone"); the type is enough to read by.
type busyAnswer struct {
	verdict    busyVerdict
	source     string // "engine-cluster", "web-api", "web-api-minted"
	deviceType string // the playing device's type, lowercased, "" when unknown
	contextURI string // what the other device plays
	trackURI   string
	why        string // for busyUnknown: why it could not be found out
}

// busyState is the manager's memory of the check. Guarded by m.mu.
type busyState struct {
	// publicPlaylists remembers playlists oEmbed confirmed public, so a key
	// pressed twice asks once.
	publicPlaylists map[string]bool
	// claimedTransfer is the transfer (its log time) a reverse decision was
	// made for, so the recall check and the log hook never both act on one.
	claimedTransfer time.Time
	// lastPlayURI / lastPlayOpts are the newest recall STR started, for the
	// reverse path: it only goes on with a key it started itself.
	lastPlayURI  string
	lastPlayOpts PlayOptions
	// startedSeq / startedAt: the newest recall STR started; confirmedSeq the
	// newest whose resume check saw it play. A transfer while a recall is still
	// starting belongs to that recall's check (recallReclaim).
	startedSeq, confirmedSeq uint64
	startedAt                time.Time
	// keyChoice is the last forward decision that played a key with another
	// account, for the apps' key note (KeyAccountBusySince).
	keyChoice   keyAccountChoice
	keyChoiceAt time.Time
	// continued is the last reverse decision that went on with another account.
	continuedAt                 time.Time
	continuedBusy, continuedAs  string
	continuedURI                string
	lastDecision, lastDecisionW string // the newest decision and why, for the debug section
	lastDecisionAt              time.Time
	// onContinued tells the apps about a reverse continuation.
	onContinued func(uri, busyName, playsName string)
	// activateFiredAt is when the box was last pointed at the stream by the
	// activation callback (maybeActivate, armRepoint, the continuation).
	activateFiredAt time.Time
}

// BusyCheckEnabled reports whether this speaker checks for a busy account
// (default on; a flag file turns it off).
func (m *Manager) BusyCheckEnabled() bool {
	if m == nil || m.credStore == "" {
		return m != nil
	}
	_, err := os.Stat(filepath.Join(m.credStore, busyCheckOffFile))
	return err != nil
}

// SetBusyCheckEnabled turns the check on or off on this speaker. It survives a
// restart; an agent update keeps the per-account store.
func (m *Manager) SetBusyCheckEnabled(on bool) error {
	if m == nil || m.credStore == "" {
		return errors.New("spotify: no account store on this speaker")
	}
	path := filepath.Join(m.credStore, busyCheckOffFile)
	if on {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		if err := os.MkdirAll(m.credStore, 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(path, []byte("off\n"), 0o644); err != nil {
			return err
		}
	}
	m.logger.Info("spotify: busy-account check switched", "enabled", on)
	return nil
}

// noteBusyDecision keeps the newest decision for the debug section.
func (m *Manager) noteBusyDecision(decision, why string) {
	m.mu.Lock()
	m.busy.lastDecision, m.busy.lastDecisionW, m.busy.lastDecisionAt = decision, why, time.Now()
	m.mu.Unlock()
}

// ---- Finding out whether an account plays elsewhere ----

// accountBusyElsewhere reports whether account plays on another device right
// now. active is the account the engine is logged in as. For that account the
// engine's cluster answers; webFallback lets the Web API answer when the engine
// has no cluster yet. A key press passes false: the cluster is local and
// instant, while the Web API costs the speaker a TLS handshake on every press,
// and a press must not wait seconds for a check that changes nothing in the
// usual case. An engine that has no cluster then simply plays as before.
func (m *Manager) accountBusyElsewhere(ctx context.Context, account, active string, webFallback bool) busyAnswer {
	account = strings.TrimSpace(account)
	if account == "" {
		return busyAnswer{why: "no-account"}
	}
	if account == active {
		if a, ok := m.clusterBusy(ctx); ok {
			return a
		}
		if !webFallback {
			return busyAnswer{why: "engine-has-no-cluster"}
		}
		tok, err := m.engineAccessToken(ctx)
		if err != nil {
			return busyAnswer{why: "no-engine-token"}
		}
		a := m.webPlayerBusy(ctx, tok, m.deviceName())
		a.source = "web-api"
		return a
	}
	if !m.engineSupports(ctx, engineFeatureTokenForAccount) {
		return busyAnswer{why: "engine-cannot-mint-tokens"}
	}
	cred, found, err := m.readAccountCredential(account)
	if !found || err != nil || m.isRejectedCredential(cred) {
		return busyAnswer{why: "no-usable-login"}
	}
	tok, err := m.mintAccountToken(ctx, cred)
	if err != nil {
		return busyAnswer{why: "mint-failed: " + err.Error()}
	}
	// The engine is not logged in as this account, so no device of it can be
	// this speaker: no self check.
	a := m.webPlayerBusy(ctx, tok, "")
	a.source = "web-api-minted"
	return a
}

// clusterBusy reads the engine's Connect cluster of the logged-in account.
// ok is false when the engine has none (an older build, no cluster received
// yet, not reachable): the caller asks the Web API instead.
func (m *Manager) clusterBusy(ctx context.Context) (busyAnswer, bool) {
	status, data, err := m.apiGetStatus(ctx, "/connect/devices")
	if err != nil || status != http.StatusOK {
		return busyAnswer{}, false
	}
	var c struct {
		ActiveDeviceID string `json:"active_device_id"`
		Devices        []struct {
			ID        string `json:"id"`
			Type      string `json:"type"`
			IsSelf    bool   `json:"is_self"`
			IsOffline bool   `json:"is_offline"`
		} `json:"devices"`
		NowPlaying *struct {
			ContextURI string `json:"context_uri"`
			TrackURI   string `json:"track_uri"`
			Playing    bool   `json:"playing"`
		} `json:"now_playing"`
	}
	if json.Unmarshal(data, &c) != nil {
		return busyAnswer{}, false
	}
	a := busyAnswer{verdict: busyNo, source: "engine-cluster"}
	if c.NowPlaying == nil || !c.NowPlaying.Playing || c.ActiveDeviceID == "" {
		return a, true
	}
	a.contextURI, a.trackURI = c.NowPlaying.ContextURI, c.NowPlaying.TrackURI
	for _, d := range c.Devices {
		if d.ID != c.ActiveDeviceID {
			continue
		}
		if d.IsSelf || d.IsOffline {
			// This speaker plays it, or the device that did is gone.
			return a, true
		}
		a.deviceType = strings.ToLower(d.Type)
		a.verdict = busyYes
		return a, true
	}
	// The active device is not in the account's cluster: the case the engine
	// logs as "transferred to <unknown>", a session that went astray when
	// another speaker let go of it (2026-10-16). Nobody listens there, and
	// recallReclaim must still take such a session back.
	a.why = "active device not in the cluster"
	return a, true
}

// webPlayerBusy asks the Web API with token whether the account plays
// somewhere. self is this speaker's Connect name ("" when the account cannot
// be on this speaker): a device of that name is not "elsewhere".
func (m *Manager) webPlayerBusy(ctx context.Context, token, self string) busyAnswer {
	m.mu.Lock()
	quiet := m.productQuietUntil
	m.mu.Unlock()
	if time.Now().Before(quiet) {
		return busyAnswer{why: "web-api-quiet-window"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spotifyPlayerURL, nil)
	if err != nil {
		return busyAnswer{why: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := m.client.Do(req)
	if err != nil {
		return busyAnswer{why: "web-api: " + err.Error()}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return busyAnswer{verdict: busyNo}
	case http.StatusOK:
	case http.StatusTooManyRequests:
		// The same client id the plan read uses: its quiet window is this one.
		wait := parseRetryAfter(resp.Header.Get("Retry-After"))
		m.mu.Lock()
		if t := time.Now().Add(wait); t.After(m.productQuietUntil) {
			m.productQuietUntil = t
		}
		m.mu.Unlock()
		return busyAnswer{why: "web-api-429"}
	default:
		return busyAnswer{why: fmt.Sprintf("web-api-%d", resp.StatusCode)}
	}
	var p struct {
		IsPlaying bool `json:"is_playing"`
		Device    *struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"device"`
		Context *struct {
			URI string `json:"uri"`
		} `json:"context"`
		Item *struct {
			URI string `json:"uri"`
		} `json:"item"`
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if len(bytes.TrimSpace(body)) == 0 {
		return busyAnswer{verdict: busyNo}
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return busyAnswer{why: "web-api-unparsable"}
	}
	if !p.IsPlaying {
		return busyAnswer{verdict: busyNo}
	}
	a := busyAnswer{verdict: busyYes, deviceType: "unknown"}
	if p.Device != nil {
		if self != "" && p.Device.Name == self {
			return busyAnswer{verdict: busyNo}
		}
		a.deviceType = strings.ToLower(p.Device.Type)
	}
	if p.Context != nil {
		a.contextURI = p.Context.URI
	}
	if p.Item != nil {
		a.trackURI = p.Item.URI
	}
	return a
}

// engineAccessToken is the engine's token for its own session (POST /token).
func (m *Manager) engineAccessToken(ctx context.Context) (string, error) {
	raw, err := m.apiPostJSON(ctx, "/token")
	if err != nil {
		return "", err
	}
	var tok struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &tok) != nil || tok.Token == "" {
		return "", errors.New("the engine returned no usable access token")
	}
	return tok.Token, nil
}

// mintAccountToken asks the engine for an access token of cred's account
// without switching to it (POST /token/account).
func (m *Manager) mintAccountToken(ctx context.Context, cred storedCredential) (string, error) {
	body, err := json.Marshal(cred)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+m.apiAddr+"/token/account", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("engine answered %d", resp.StatusCode)
	}
	var tok struct {
		Token string `json:"token"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&tok) != nil || tok.Token == "" {
		return "", errors.New("no token in the answer")
	}
	return tok.Token, nil
}

// apiGetStatus is apiGet with the status code.
func (m *Manager) apiGetStatus(ctx context.Context, path string) (int, []byte, error) {
	if m.client == nil {
		return 0, nil, errors.New("no engine client")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+m.apiAddr+path, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, data, err
}

// deviceName is the name this speaker has in the Spotify apps.
func (m *Manager) deviceName() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.name
}

// ---- What a key's list allows ----

// contextPlaysForAnyone reports whether uri plays the same under any account,
// so a key holding it may play with another household account. why names the
// reason either way, for the log.
func (m *Manager) contextPlaysForAnyone(ctx context.Context, uri string) (bool, string) {
	u := normalizeContextURI(uri)
	if accountBoundKeyURI(u) {
		return false, "the account's own list (Liked Songs)"
	}
	parts := strings.Split(u, ":")
	if len(parts) < 3 || parts[0] != "spotify" {
		return false, "not a Spotify context"
	}
	switch parts[1] {
	case "album", "artist", "track", "show", "episode":
		return true, "catalogue " + parts[1]
	case "list":
		if metaPageURI(u) != u {
			return true, "artist list"
		}
	case "playlist":
		if len(parts) == 3 {
			return m.playlistIsPublic(ctx, parts[2])
		}
	case "user":
		if len(parts) == 5 && parts[3] == "playlist" {
			return m.playlistIsPublic(ctx, parts[4])
		}
	}
	return false, "a context of a kind not known to play for every account"
}

// playlistIsPublic asks Spotify's public oEmbed whether the playlist is public
// (it answers for public playlists only). A private playlist of one account may
// not play under another, so only a confirmed public one counts.
func (m *Manager) playlistIsPublic(ctx context.Context, id string) (bool, string) {
	if !isSpotifyID(id) {
		return false, "unrecognised playlist id"
	}
	m.mu.Lock()
	known := m.busy.publicPlaylists[id]
	m.mu.Unlock()
	if known {
		return true, "public playlist"
	}
	if m.client == nil {
		return false, "playlist not confirmed public"
	}
	_, title := m.oembedMeta(ctx, "spotify:playlist:"+id, busyOEmbedURL)
	if strings.TrimSpace(title) == "" {
		return false, "playlist not confirmed public (private, or Spotify did not answer)"
	}
	m.mu.Lock()
	if m.busy.publicPlaylists == nil {
		m.busy.publicPlaylists = map[string]bool{}
	}
	m.busy.publicPlaylists[id] = true
	m.mu.Unlock()
	return true, "public playlist"
}

// ---- Which other account may play ----

// freeHouseholdAccount picks another account that can play instead: known to
// work (keyaccount.go: not refused, a plan known and not free), a usable login,
// and confirmed not playing anywhere. The logged-in account first (no switch),
// then the stored ones in name order, so the choice is stable. exclude are the
// accounts that must not be picked (the busy one, the key's own).
func (m *Manager) freeHouseholdAccount(ctx context.Context, active string, webFallback bool, exclude ...string) (string, bool) {
	skip := func(a string) bool {
		for _, e := range exclude {
			if a == e {
				return true
			}
		}
		return false
	}
	if active != "" && !skip(active) {
		if ok, _ := m.accountWorks(active, active); ok {
			if a := m.accountBusyElsewhere(ctx, active, active, webFallback); a.verdict == busyNo {
				return active, true
			}
		}
	}
	for _, other := range m.storedAccounts() {
		if ctx.Err() != nil {
			break
		}
		if other == active || skip(other) {
			continue
		}
		if ok, _ := m.accountWorks(other, active); !ok {
			continue
		}
		cred, found, err := m.readAccountCredential(other)
		if !found || err != nil || m.isRejectedCredential(cred) {
			continue
		}
		if a := m.accountBusyElsewhere(ctx, other, active, webFallback); a.verdict != busyNo {
			continue
		}
		return other, false
	}
	return "", false
}

// ---- Forward: a key press ----

// avoidBusyKeyAccount is the forward half: when the account a key is about to
// play with plays on another device, the key plays with a free household
// account instead, where the key's list allows it. Anything it cannot confirm
// returns choice unchanged.
func (m *Manager) avoidBusyKeyAccount(ctx context.Context, choice keyAccountChoice, uri string) keyAccountChoice {
	if !m.BusyCheckEnabled() || choice.plays == "" {
		return choice
	}
	switch choice.kase {
	case keyAcctOwn, keyAcctUseLoggedIn, keyAcctUseStored:
	default:
		return choice
	}
	bctx, cancel := context.WithTimeout(ctx, busyCheckBudget)
	defer cancel()
	target := choice.plays
	ans := m.accountBusyElsewhere(bctx, target, choice.active, false)
	if ans.verdict != busyYes {
		if ans.verdict == busyUnknown {
			m.logger.Debug("spotify: could not tell whether the key's account plays elsewhere; playing it as before",
				"account", anonymise.MaskAccount(target), "why", ans.why)
		}
		return choice
	}
	base := []any{"account", anonymise.MaskAccount(target), "keyAccount", anonymise.MaskAccount(choice.key),
		"otherDevice", ans.deviceType, "source", ans.source, "uri", uri}
	if ok, why := m.contextPlaysForAnyone(bctx, uri); !ok {
		m.noteBusyDecision("key-own-list", why)
		m.logger.Info("spotify: the key's account is playing on another device, but the key holds a list only that account can play; switching to it as before",
			append(base, "why", why)...)
		return choice
	}
	other, loggedIn := m.freeHouseholdAccount(bctx, choice.active, false, target, choice.key)
	if other == "" {
		m.noteBusyDecision("no-free-account", "")
		m.logger.Info("spotify: the key's account is playing on another device, and no other household account is free to play the key; switching to it as before",
			base...)
		return choice
	}
	c := choice
	c.busy, c.plays = target, other
	if loggedIn {
		c.kase, c.switchTo = keyAcctBusyUseLoggedIn, ""
	} else {
		c.kase, c.switchTo = keyAcctBusyUseStored, other
	}
	m.mu.Lock()
	m.busy.keyChoice, m.busy.keyChoiceAt = c, time.Now()
	m.mu.Unlock()
	m.noteBusyDecision(c.kase, "")
	m.logger.Info("spotify: the key's account is playing on another device; the key plays with another household account so that device keeps playing",
		append(base, "case", c.kase, "playsAs", anonymise.MaskAccount(other), "loggedIn", anonymise.MaskAccount(choice.active))...)
	return c
}

// KeyAccountBusySince reports whether a key press at or after t played with
// another household account because the key's account was playing elsewhere.
// busyName and playsName are what the two accounts are called (accountnames.go),
// "" when unknown; account ids never leave the package this way.
func (m *Manager) KeyAccountBusySince(t time.Time) (busyName, playsName string, ok bool) {
	m.mu.Lock()
	c, at := m.busy.keyChoice, m.busy.keyChoiceAt
	m.mu.Unlock()
	if at.IsZero() || at.Before(t) {
		return "", "", false
	}
	names := m.AccountNames()
	return names[c.busy], names[c.plays], true
}

// ---- Reverse: the session moves away ----

// takeoverSnapshot is what the speaker played when Spotify took the session.
type takeoverSnapshot struct {
	account    string // the account the engine was logged in as
	uri        string // the key's context STR started
	opts       PlayOptions
	track      string
	fromRecall bool // the context is a recall STR started, not one picked in the Spotify app
	playing    bool // the speaker was playing it (audio reached the box moments ago)
}

// noteTransferAway is called with the engine's "playback was transferred to
// <name>" line: it stamps the transfer and starts the reverse decision.
func (m *Manager) noteTransferAway(line string) {
	now := time.Now()
	named := transferTargetNamed(line)
	m.mu.Lock()
	m.lastTransferAwayAt = now
	m.lastTransferNamed = named
	snap := m.takeoverSnapshotLocked(now)
	m.mu.Unlock()
	if !m.BusyCheckEnabled() {
		return
	}
	go m.onTransferredAway(now, snap)
}

// transferTargetNamed reports whether the transfer line names the device the
// session went to. The engine writes "<unknown>" when the device is not in the
// account's cluster (a speaker that let go of the session, 2026-10-16).
func transferTargetNamed(line string) bool {
	lc := strings.ToLower(line)
	i := strings.Index(lc, "playback was transferred to ")
	if i < 0 {
		return false
	}
	rest := strings.TrimSpace(line[i+len("playback was transferred to "):])
	rest = strings.TrimSpace(strings.TrimRight(rest, `"\`))
	return rest != "" && !strings.EqualFold(rest, "<unknown>")
}

// takeoverSnapshotLocked captures what played at now. Caller holds m.mu.
func (m *Manager) takeoverSnapshotLocked(now time.Time) takeoverSnapshot {
	s := takeoverSnapshot{
		account: m.productUser,
		uri:     m.busy.lastPlayURI,
		opts:    m.busy.lastPlayOpts,
		track:   m.curTrackURI,
	}
	s.fromRecall = s.uri != "" && normalizeContextURI(m.lastContext) == s.uri
	s.playing = m.sink != nil && !m.sinkLastPageAt.IsZero() && now.Sub(m.sinkLastPageAt) < switchAwayPlayingWithin
	return s
}

// claimTransfer makes the caller the one that decides about the transfer at
// at. False when that transfer was decided already.
func (m *Manager) claimTransfer(at time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.busy.claimedTransfer.Before(at) {
		return false
	}
	m.busy.claimedTransfer = at
	return true
}

// onTransferredAway is the reverse decision for a transfer outside a recall's
// start: the speaker was playing a key, and the account's owner started it on
// another device.
func (m *Manager) onTransferredAway(at time.Time, snap takeoverSnapshot) {
	ctx, cancel := context.WithTimeout(context.Background(), takeoverBudget)
	defer cancel()
	// Where the room was, read now while the drain still knows (the box plays
	// its buffer on for a few seconds, so this is about where the music stops).
	var posMs int64
	if delivered, lag, ok := m.clockLag(ctx, time.Now()); ok && delivered > lag {
		posMs = (delivered - lag).Milliseconds()
	}
	time.Sleep(takeoverSettle)
	if m.recallStillStarting() {
		return // the recall's own check decides (recallReclaim)
	}
	if !m.claimTransfer(at) {
		return // a recall's own check decided already
	}
	if !snap.playing || !snap.fromRecall || snap.account == "" {
		// Not a key the speaker was playing: a session the Spotify app moved,
		// a paused speaker, a context picked in the app. As before.
		return
	}
	m.mu.Lock()
	stale := m.lastTransferAwayAt.After(at) || m.userStopAt.After(at)
	m.mu.Unlock()
	if stale {
		return
	}
	ans := m.accountBusyElsewhere(ctx, snap.account, snap.account, true)
	m.continueWithOtherAccount(ctx, snap, ans, posMs)
}

// personalDeviceTypes are the device kinds a person listens on (Connect device
// types, lowercased, underscores dropped). A transfer to another speaker, a TV
// or a cast device is somebody MOVING the music, and the speaker lets it go.
var personalDeviceTypes = map[string]bool{
	"smartphone": true, "computer": true, "tablet": true, "automobile": true,
	"smartwatch": true, "chromebook": true, "carthing": true,
}

// continueWithOtherAccount goes on playing snap's key with another free
// household account after the account's owner started playing on one of their
// own devices. It reports whether it went on; false leaves the speaker stopped
// as before. It never touches the busy account's session.
func (m *Manager) continueWithOtherAccount(ctx context.Context, snap takeoverSnapshot, ans busyAnswer, posMs int64) bool {
	base := []any{"account", anonymise.MaskAccount(snap.account), "otherDevice", ans.deviceType, "source", ans.source, "uri", snap.uri}
	switch {
	case !m.BusyCheckEnabled():
		return false
	case ans.verdict != busyYes:
		m.noteBusyDecision("takeover-nothing-plays-elsewhere", ans.why)
		m.logger.Info("spotify: Spotify moved the session away, and nothing plays on another device; the speaker stays stopped as before",
			append(base, "verdict", ans.verdict.String(), "why", ans.why)...)
		return false
	case snap.opts.continued:
		m.noteBusyDecision("takeover-again", "")
		m.logger.Info("spotify: the account this speaker went on with is now playing elsewhere too; stopping as before", base...)
		return false
	case !personalDeviceTypes[strings.ReplaceAll(ans.deviceType, "_", "")]:
		m.noteBusyDecision("takeover-moved-to-a-speaker", ans.deviceType)
		m.logger.Info("spotify: the session moved to another speaker or a TV, which is somebody moving the music; the speaker stays stopped as before", base...)
		return false
	}
	if ok, why := m.contextPlaysForAnyone(ctx, snap.uri); !ok {
		m.noteBusyDecision("takeover-own-list", why)
		m.logger.Info("spotify: the key's account started playing on another device, and the key holds a list only that account can play; the speaker stays stopped as before",
			append(base, "why", why)...)
		return false
	}
	other, _ := m.freeHouseholdAccount(ctx, snap.account, true, snap.account)
	if other == "" {
		m.noteBusyDecision("takeover-no-free-account", "")
		m.logger.Info("spotify: the key's account started playing on another device, and no other household account is free; the speaker stays stopped as before", base...)
		return false
	}
	m.noteBusyDecision("takeover-continues", "")
	m.logger.Info("spotify: the key's account started playing on another device; the speaker goes on with another household account from where it was",
		append(base, "playsAs", anonymise.MaskAccount(other), "track", snap.track, "positionMs", posMs)...)
	m.mu.Lock()
	m.busy.continuedAt, m.busy.continuedBusy, m.busy.continuedAs, m.busy.continuedURI = time.Now(), snap.account, other, snap.uri
	fn := m.busy.onContinued
	m.mu.Unlock()
	began := time.Now()
	if _, err := m.switchAccountFrom(ctx, snap.account, other); err != nil {
		m.logger.Warn("spotify: switching to the other household account failed; the speaker stays stopped",
			"playsAs", anonymise.MaskAccount(other), "err", err)
		return true
	}
	if err := m.ensureSessionWith(ctx, "", began); err != nil {
		m.logger.Warn("spotify: the other household account got no session; the speaker stays stopped",
			"playsAs", anonymise.MaskAccount(other), "err", err)
		return true
	}
	opts := snap.opts
	opts.reclaimed, opts.continued = false, true
	opts.startTrack, opts.startPosMs = snap.track, posMs
	m.ArmRecallCut()
	if err := m.Play(ctx, snap.uri, opts); err != nil {
		m.logger.Warn("spotify: playing on with the other household account failed", "uri", snap.uri, "err", err)
		return true
	}
	m.pointBoxAtStreamIfDetached()
	if fn != nil {
		names := m.AccountNames()
		fn(snap.uri, names[snap.account], names[other])
	}
	return true
}

// pointBoxAtStreamIfDetached points the box back at the Spotify stream when it
// holds none: the transfer's stop made STR stop the box transport, and the
// engine's own "playing" event may have come inside maybeActivate's debounce.
func (m *Manager) pointBoxAtStreamIfDetached() {
	m.mu.Lock()
	cb := m.onActivate
	skip := cb == nil || m.sink != nil || m.speakerHeldLocked(time.Now()) || time.Since(m.busy.activateFiredAt) < 5*time.Second
	if !skip {
		m.lastActivate = time.Now()
		m.busy.activateFiredAt = m.lastActivate
	}
	m.mu.Unlock()
	if skip {
		return
	}
	m.logger.Info("spotify: pointing the speaker back at the Spotify stream for the other household account")
	go cb(context.Background())
}

// SetOnAccountContinued wires the apps' note for a reverse continuation: uri is
// the key's context, the names are the display names ("" when unknown).
func (m *Manager) SetOnAccountContinued(fn func(uri, busyName, playsName string)) {
	m.mu.Lock()
	m.busy.onContinued = fn
	m.mu.Unlock()
}

// notePlayStarted records a recall STR starts, for the reverse path.
func (m *Manager) notePlayStarted(uri string, opts PlayOptions, seq uint64) {
	m.mu.Lock()
	m.busy.lastPlayURI, m.busy.lastPlayOpts = uri, opts
	m.busy.startedSeq, m.busy.startedAt = seq, time.Now()
	m.mu.Unlock()
}

// noteRecallConfirmed records that recall seq was seen playing.
func (m *Manager) noteRecallConfirmed(seq uint64) {
	m.mu.Lock()
	if seq > m.busy.confirmedSeq {
		m.busy.confirmedSeq = seq
	}
	m.mu.Unlock()
}

// recallStillStarting reports whether the newest recall has not been seen
// playing yet and its resume check may still be running: a transfer now is
// that check's to decide (recallReclaim). Bounded, so a recall that failed
// before its check started does not hold the reverse path off for good.
func (m *Manager) recallStillStarting() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.busy
	return b.startedSeq != 0 && b.startedSeq == m.recallSeq && b.confirmedSeq < b.startedSeq &&
		time.Since(b.startedAt) < recallWindowMax+recallConfirmWindow
}

// forgetBusyKeyChoice drops the forward note when the switch it chose failed.
func (m *Manager) forgetBusyKeyChoice() {
	m.mu.Lock()
	m.busy.keyChoice, m.busy.keyChoiceAt = keyAccountChoice{}, time.Time{}
	m.mu.Unlock()
}

// reclaimIsSafe decides, for recallReclaim, whether the transfer that took a
// starting recall's session was somebody starting to play elsewhere (then the
// recall must not take it back) or the session merely going astray (the
// 2026-10-16 case: another speaker let go of it, nothing plays). ans is the
// account's state now; named whether the engine named the device.
func reclaimIsSafe(ans busyAnswer, named bool) bool {
	switch ans.verdict {
	case busyYes:
		return false
	case busyNo:
		return true
	}
	// Nobody could be asked: a named device is a person's device, so leave it.
	return !named
}

// busySnapshot is the busy-check part of the spotify_auth debug section.
func (m *Manager) busySnapshot() map[string]any {
	enabled := m.BusyCheckEnabled()
	m.mu.Lock()
	defer m.mu.Unlock()
	return map[string]any{
		"busyCheckEnabled":        enabled,
		"busyCheckDecision":       m.busy.lastDecision,
		"busyCheckDecisionWhy":    m.busy.lastDecisionW,
		"busyCheckDecisionAt":     fmtTime(m.busy.lastDecisionAt),
		"busyKeyChoiceAt":         fmtTime(m.busy.keyChoiceAt),
		"busyKeyChoiceAccount":    anonymise.MaskAccount(m.busy.keyChoice.busy),
		"busyKeyChoicePlaysAs":    anonymise.MaskAccount(m.busy.keyChoice.plays),
		"busyContinuedAt":         fmtTime(m.busy.continuedAt),
		"busyContinuedAccount":    anonymise.MaskAccount(m.busy.continuedBusy),
		"busyContinuedPlaysAs":    anonymise.MaskAccount(m.busy.continuedAs),
		"busyPublicPlaylistsSeen": len(m.busy.publicPlaylists),
	}
}
