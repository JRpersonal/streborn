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
// first stored one in name order. A paused account is not busy. When none is
// confirmed free, a working account whose state could not be read (Spotify's
// 429, a timeout) is taken before the one that is KNOWN to be playing: the
// first may disturb nobody, the second certainly does.
//
// A start that names no account (POST /api/spotify/play, a key saved without
// one) asks the same for the account the engine is logged in as
// (avoidBusyLoggedIn): that one would be taken away from its owner just as well.
//
// Reverse (the session moves away): when Spotify takes the session off the
// speaker because another device of the same account started playing (the
// owner's phone, a laptop, a car), and the speaker was playing a key, the
// speaker goes on with another such account from where the room was (same
// song, about the same place). It never takes the session back from the
// owner's device: recallReclaim, which repeats a recall that lost its session
// while starting, now does that only when nothing plays on the other device.
// The engine often signs in again at that very moment and cannot say who took
// the session; it is then asked again for a few seconds (whoTookTheSession).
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
// Beside Spotify, the other STR speakers are asked over the LAN whether one of
// them plays the account (householdspeakers.go): the Web API is rate-limited so
// often that its answer is missing most of the time.
//
// What a key's list allows: albums, artists, tracks, shows and episodes play
// with any account; a playlist only when Spotify's public oEmbed knows it (a
// private playlist of A may not play under B); Liked Songs and any collection
// never (under B it is B's list). Anything not confirmed keeps today's
// behaviour.
//
// Everything else that cannot be confirmed (an engine without the endpoint, no
// household account that qualifies) keeps today's behaviour: the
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
	// clusterStartTimeout bounds the one local question of a start, which
	// normally takes milliseconds.
	clusterStartTimeout = 1500 * time.Millisecond
	// asideCheckBudget bounds what a start asks before the speaker goes back
	// to the account set aside.
	asideCheckBudget = 4 * time.Second
	// listCheckBudget bounds the question whether anyone can play the list,
	// which such a start asks first and apart from asideCheckBudget: a Web API
	// that hangs must not make a public playlist look private.
	listCheckBudget = 3 * time.Second
	// takeoverSettle is how long the reverse path waits after the engine
	// reported the transfer before it reads who took the session: long enough
	// for the cluster update to land and for a running recall's own check
	// (recallReclaim) to claim the transfer first.
	takeoverSettle = 1500 * time.Millisecond
	// takeoverBudget bounds the reverse continuation (checks, account switch,
	// load).
	takeoverBudget = 45 * time.Second
	// takeoverAskWindow / takeoverAskEvery: how long, and how often, the engine
	// is asked again who took the session when it could not say. It drops and
	// renews its own login around a transfer (about 2 s, field 2026-12-26), and
	// has neither a cluster nor a token until that is through.
	takeoverAskWindow = 10 * time.Second
	takeoverAskEvery  = time.Second
	// takeoverAfterWeb: how long the engine is still asked after a Web API
	// question that ran out.
	takeoverAfterWeb = 3 * time.Second
	// takeoverClusterTries is how many more times the engine's cluster is asked
	// after the Web API said that nothing plays. A renewed login has a token
	// before it has its cluster, and the Web API trails a playback that just
	// started, so its "nothing" is only taken when the cluster stays away.
	takeoverClusterTries = 3
)

// The cases the forward choice is logged under, beside keyaccount.go's.
const (
	// keyAcctBusyUseLoggedIn: the key's account plays on another device, the
	// logged-in account is free, the key plays with it without a switch.
	keyAcctBusyUseLoggedIn = "busy-elsewhere-uses-logged-in-account"
	// keyAcctBusyUseStored: as above with another stored account, switched to.
	keyAcctBusyUseStored = "busy-elsewhere-uses-stored-account"
	// keyAcctBusyUseUnread: no household account is confirmed free, but one
	// that works could not be asked (429, timeout). The key plays with it
	// rather than with the account that is known to be playing.
	keyAcctBusyUseUnread = "busy-elsewhere-uses-account-of-unknown-state"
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
	source     string // "engine-cluster", "web-api", "web-api-minted", "str-speaker"
	deviceType string // the playing device's type, lowercased, "" when unknown
	contextURI string // what the other device plays
	trackURI   string
	why        string // for busyUnknown: why it could not be found out
	// unread, for busyUnknown: the account's login is good as far as anybody
	// can tell, only its playing state could not be read just now.
	unread bool
	// loaded, for busyNo from the cluster: another device is the active one and
	// does not play. A speaker that is starting looks like that until its song
	// has loaded (recallReclaim).
	loaded bool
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
	// yieldedSeq is the newest recall that left its session to another device
	// (recallReclaim); STR's own repeat of it must not take the session.
	// yieldedAccount is the account that session belongs to.
	yieldedSeq     uint64
	yieldedAccount string
	// keyChoice is the last forward decision that played a key with another
	// account, for the apps' key note (KeyAccountBusySince).
	keyChoice   keyAccountChoice
	keyChoiceAt time.Time
	// tookOverAt / tookOverWhy: the last forward decision that started with an
	// account although it was playing on another device, and why
	// (AccountTakenOverSince).
	tookOverAt  time.Time
	tookOverWhy string
	// asked counts what somebody asked the speaker for (startwanted.go);
	// keyChoiceFor / tookOverFor are the start those notes belong to.
	asked, keyChoiceFor, tookOverFor uint64
	// starts is asked for Spotify starts alone (standDown).
	starts uint64
	// aside is the account another one stands in for (accountaside.go), read
	// from its file once.
	aside       accountAside
	asideLoaded bool
	// continued is the last reverse decision that went on with another account.
	continuedAt                 time.Time
	continuedBusy, continuedAs  string
	continuedURI                string
	lastDecision, lastDecisionW string // the newest decision and why, for the debug section
	lastDecisionAt              time.Time
	// onContinued tells the apps about a reverse continuation.
	onContinued func(uri, busyName, playsName string)
	// intents counts what the user chose on the speaker
	// (noteUserIntentLocked), for a reverse decision that takes a while.
	intents uint64
	// choice names the newest of intents, askedBy the newest of asked, for the
	// line of a start they end (standDown).
	choice, askedBy string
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
		cctx, cancel := ctx, context.CancelFunc(func() {})
		if !webFallback {
			// Somebody waits for the music: an engine that hangs says nothing.
			cctx, cancel = context.WithTimeout(ctx, clusterStartTimeout)
		}
		a, ok := m.clusterBusy(cctx)
		cancel()
		if ok {
			return a
		}
		if !webFallback {
			return busyAnswer{why: whyNoCluster, unread: true}
		}
		tok, err := m.engineAccessToken(ctx)
		if err != nil {
			return busyAnswer{why: whyNoEngineToken, unread: true}
		}
		a = m.webPlayerBusy(ctx, tok, m.deviceName())
		a.source = "web-api"
		return a
	}
	tok, failed := m.storedAccountToken(ctx, account)
	if tok == "" {
		return failed
	}
	return m.storedAccountBusy(ctx, tok)
}

// Why the engine could not answer for the account it is logged in as.
const (
	whyNoCluster     = "engine-has-no-cluster"
	whyNoEngineToken = "no-engine-token"
	whyCannotMint    = "engine-cannot-mint-tokens"
)

// storedAccountToken is an access token for a stored account the engine is not
// logged in as. "" comes with the answer that says why there is none.
func (m *Manager) storedAccountToken(ctx context.Context, account string) (string, busyAnswer) {
	if !m.engineSupports(ctx, engineFeatureTokenForAccount) {
		return "", busyAnswer{why: whyCannotMint}
	}
	cred, ok := m.usableAccountCredential(account)
	if !ok {
		return "", busyAnswer{why: whyNoUsableLogin}
	}
	tok, err := m.mintAccountToken(ctx, cred)
	if err != nil {
		// A 4xx is Spotify refusing the login (or an engine without the
		// call): that account is not one to fall back to. Anything else is a
		// moment's failure and says nothing against it.
		var status mintStatusError
		refused := errors.As(err, &status) && status.code >= 400 && status.code < 500
		return "", busyAnswer{why: "mint-failed: " + err.Error(), unread: !refused}
	}
	return tok, busyAnswer{}
}

// storedAccountBusy asks the Web API, with a token storedAccountToken minted,
// whether that account plays somewhere.
func (m *Manager) storedAccountBusy(ctx context.Context, tok string) busyAnswer {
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
	if c.ActiveDeviceID == "" {
		return a, true
	}
	playing := c.NowPlaying != nil && c.NowPlaying.Playing
	if playing {
		a.contextURI, a.trackURI = c.NowPlaying.ContextURI, c.NowPlaying.TrackURI
	}
	for _, d := range c.Devices {
		if d.ID != c.ActiveDeviceID {
			continue
		}
		if d.IsSelf || d.IsOffline {
			// This speaker plays it, or the device that did is gone.
			return a, true
		}
		if !playing {
			a.loaded = true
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
	a := m.askWebPlayer(ctx, token, self)
	a.unread = a.verdict == busyUnknown
	return a
}

// webAPIQuiet reports whether Spotify asked the speaker to leave its Web API
// alone for now.
func (m *Manager) webAPIQuiet() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Now().Before(m.productQuietUntil)
}

// webPlayerTimeout bounds one "does this account play somewhere" question:
// long enough for the TLS handshake on a slow speaker. A variable for the tests.
var webPlayerTimeout = 12 * time.Second

// webPlayerReserve is what one question leaves of the caller's time for the
// next: another account on a key press, whose token may have to be fetched
// first, or the engine's cluster after a takeover.
const webPlayerReserve = 3 * time.Second

// webPlayerLimit is how long one question may take under ctx.
func webPlayerLimit(ctx context.Context) time.Duration {
	limit := webPlayerTimeout
	if end, ok := ctx.Deadline(); ok {
		left := time.Until(end)
		limit = min(limit, max(left-webPlayerReserve, left/2))
	}
	return limit
}

type patientWebPlayerKey struct{}

// patientWebPlayer lifts webPlayerTimeout for a caller that puts no further
// question without this answer and acts on "unknown" as if nobody played: a slow answer is
// worth waiting for there, up to the caller's own deadline.
func patientWebPlayer(ctx context.Context) context.Context {
	return context.WithValue(ctx, patientWebPlayerKey{}, true)
}

// askWebPlayer is the call of webPlayerBusy.
func (m *Manager) askWebPlayer(ctx context.Context, token, self string) busyAnswer {
	if m.webAPIQuiet() {
		return busyAnswer{why: whyWebQuiet}
	}
	// Its own limit: most callers have further questions to put within a few
	// seconds, and one hanging call must not use up their time.
	if patient, _ := ctx.Value(patientWebPlayerKey{}).(bool); !patient {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, webPlayerLimit(ctx))
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spotifyPlayerURL, nil)
	if err != nil {
		return busyAnswer{why: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := m.webAPIDo(req)
	if err != nil {
		return busyAnswer{why: "web-api: " + err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		m.mu.Lock()
		m.productQuietFor = 0 // the Web API answered
		m.mu.Unlock()
	}
	switch resp.StatusCode {
	case http.StatusNoContent:
		return busyAnswer{verdict: busyNo}
	case http.StatusOK:
	case http.StatusTooManyRequests:
		// The same client id the plan read uses: its quiet window is this one.
		m.notePlanThrottled(parseRetryAfter(resp.Header.Get("Retry-After")))
		return busyAnswer{why: whyWeb429}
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		// Cut off after the header: not an empty answer, which means "nothing
		// plays" and would let the speaker take the account.
		return busyAnswer{why: "web-api: " + err.Error()}
	}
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
		return "", mintStatusError{code: resp.StatusCode}
	}
	var tok struct {
		Token string `json:"token"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&tok) != nil || tok.Token == "" {
		return "", errors.New("no token in the answer")
	}
	return tok.Token, nil
}

// mintStatusError is the engine's answer to a mint other than 200: a 403 when
// Spotify refuses the login or it belongs to another account, a 5xx or 204 when
// the engine could not ask just now.
type mintStatusError struct{ code int }

func (e mintStatusError) Error() string { return fmt.Sprintf("engine answered %d", e.code) }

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

// Why an account was passed over, beside keyaccount.go's reasons and the
// reasons a busyAnswer carries.
const (
	whyNoUsableLogin = "no-usable-login"
	whyWebQuiet      = "web-api-quiet-window"
	whyWeb429        = "web-api-429"
	whyNoTimeLeft    = "no-time-left-to-ask"
)

// householdPick is which other account may play instead.
type householdPick struct {
	// free is the account confirmed not playing anywhere, "" when there is none.
	free string
	// unread is the first account that works but whose playing state could not
	// be read, and unreadWhy why. Only filled in while free is "".
	unread, unreadWhy string
	// skipped says why each account that was looked at was passed over, masked
	// ("<masked>=plan-unknown"), for the log and the debug section.
	skipped []string
}

func (p *householdPick) skip(account, why string) {
	p.skipped = append(p.skipped, anonymise.MaskAccount(account)+"="+why)
}

// consider takes one working account's answer. It reports whether the account
// is confirmed free, which ends the search.
func (p *householdPick) consider(account string, ans busyAnswer) bool {
	switch ans.verdict {
	case busyNo:
		p.free, p.unread, p.unreadWhy = account, "", ""
		return true
	case busyYes:
		p.skip(account, busyYes.String())
	default:
		if ans.unread && p.unread == "" {
			p.unread, p.unreadWhy = account, ans.why
		}
		p.skip(account, "state-unknown ("+ans.why+")")
	}
	return false
}

// skippedText is skipped as one value for the log.
func (p householdPick) skippedText() string {
	if len(p.skipped) == 0 {
		return "no other account stored"
	}
	return strings.Join(p.skipped, ", ")
}

// freeHouseholdAccount looks for another account that can play instead: known
// to work (keyaccount.go: not refused, a plan known and not free), a usable
// login, and confirmed not playing anywhere. The logged-in account first (no
// switch), then the stored ones in name order, so the choice is stable. exclude
// are the accounts that must not be picked (the busy one, the key's own).
//
// A stored account whose plan the speaker never read, typically a login copied
// from another speaker that never played here, comes after those it knows: its
// plan is read on the spot with the token its state is asked with
// (accountplanlearn.go). While that gives no answer it is never picked, because
// it may be a free account.
//
// speakers answers for the other STR speakers (householdspeakers.go): an account
// one of them plays right now is busy, whatever Spotify says or does not say.
func (m *Manager) freeHouseholdAccount(ctx context.Context, active string, webFallback bool, speakers *speakersLook, exclude ...string) householdPick {
	var p householdPick
	excluded := func(a string) bool {
		for _, e := range exclude {
			if a == e {
				return true
			}
		}
		return false
	}
	if active != "" && !excluded(active) {
		if ok, why := m.accountWorks(active, active); !ok {
			p.skip(active, why)
		} else {
			ans := m.accountBusyElsewhere(ctx, active, active, webFallback)
			if ans.verdict == busyUnknown && speakers.get(ctx).playing[accountKey(active)] {
				ans = busyOnSpeaker
			}
			if p.consider(active, ans) {
				return p
			}
		}
	}
	var known, unknown []string
	for _, other := range m.storedAccounts() {
		if other == active || excluded(other) {
			continue
		}
		if !m.hasUsableAccountCopy(other) {
			p.skip(other, whyNoUsableLogin)
			continue
		}
		switch ok, why := m.accountWorks(other, active); {
		case ok:
			known = append(known, other)
		case why == keyAcctPlanUnknown:
			unknown = append(unknown, other)
		default:
			p.skip(other, why)
		}
	}
	for _, other := range known {
		ans := busyAnswer{why: whyNoTimeLeft, unread: true}
		if speakers.get(ctx).playing[accountKey(other)] {
			ans = busyOnSpeaker
		} else if ctx.Err() == nil {
			ans = m.accountBusyElsewhere(ctx, other, active, webFallback)
		}
		if p.consider(other, ans) {
			return p
		}
	}
	for _, other := range unknown {
		if ctx.Err() != nil {
			p.skip(other, keyAcctPlanUnknown+" ("+whyNoTimeLeft+")")
			continue
		}
		if speakers.get(ctx).playing[accountKey(other)] {
			p.consider(other, busyOnSpeaker)
			continue
		}
		learned := m.learnStoredPlan(ctx, other, currentPlanURLs(), speakers)
		if ok, reason := m.accountWorks(other, active); !ok {
			if reason == keyAcctPlanUnknown && learned.why != "" {
				reason += " (" + learned.why + ")"
			}
			p.skip(other, reason)
			continue
		}
		var ans busyAnswer
		switch {
		case learned.token != "":
			ans = m.storedAccountBusy(ctx, learned.token)
		case ctx.Err() == nil: // the plan came from another speaker
			ans = m.accountBusyElsewhere(ctx, other, active, webFallback)
		default:
			ans = busyAnswer{why: whyNoTimeLeft, unread: true}
		}
		if p.consider(other, ans) {
			return p
		}
	}
	return p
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
	case keyAcctOwn, keyAcctUseLoggedIn, keyAcctUseStored, keyAcctNoLoginUseStored:
	default:
		return choice
	}
	bctx, cancel := context.WithTimeout(ctx, busyCheckBudget)
	defer cancel()
	target := choice.plays
	speakers := m.newSpeakersLook(speakersPressTimeout)
	// Patient: without an answer here there is no next question.
	ans := m.accountBusyElsewhere(patientWebPlayer(bctx), target, choice.active, false)
	if ans.verdict == busyUnknown && target != choice.active && speakers.get(bctx).playing[accountKey(target)] {
		// Spotify could not be asked, but the speaker in the other room says it
		// plays this account. Only for an account that needs a switch: a press
		// under the logged-in one must not wait for anybody.
		ans = busyOnSpeaker
	}
	choice.verdict = ans.verdict
	if ans.verdict != busyYes {
		if ans.verdict == busyUnknown {
			m.logger.Debug("spotify: could not tell whether the key's account plays elsewhere; playing it as before",
				"account", anonymise.MaskAccount(target), "why", ans.why)
		}
		return choice
	}
	// What the log calls the account and what is started.
	whose, what := "the key's account", "the key"
	if choice.key == "" {
		whose, what = "the logged-in account", "the start"
		if target != choice.active {
			whose = "the account this speaker is usually logged in as"
		}
	}
	base := []any{"account", anonymise.MaskAccount(target), "keyAccount", anonymise.MaskAccount(choice.key),
		"otherDevice", ans.deviceType, "source", ans.source, "uri", uri}
	if ok, why := m.contextPlaysForAnyone(bctx, uri); !ok {
		m.noteBusyDecision("key-own-list", why)
		m.noteTookOver(ctx, TookOverOwnList)
		m.logger.Info("spotify: "+whose+" is playing on another device, but "+what+" holds a list only that account can play; playing with it as before",
			append(base, "why", why)...)
		return choice
	}
	pick := m.freeHouseholdAccount(bctx, choice.active, false, speakers, target, choice.key)
	other, why := pick.free, ""
	if other == "" {
		other, why = pick.unread, pick.unreadWhy
	}
	if other == "" {
		m.noteBusyDecision("no-free-account", pick.skippedText())
		m.noteTookOver(ctx, TookOverNoFreeAccount)
		m.logger.Info("spotify: "+whose+" is playing on another device, and no other household account is free for "+what+"; playing with it as before",
			append(base, "skipped", pick.skippedText())...)
		return choice
	}
	c := choice
	c.busy, c.plays, c.switchTo = target, other, other
	c.kase = keyAcctBusyUseStored
	if other == choice.active {
		c.kase, c.switchTo = keyAcctBusyUseLoggedIn, ""
	}
	msg := "spotify: " + whose + " is playing on another device; " + what + " plays with another household account so that device keeps playing"
	if pick.free == "" {
		c.kase = keyAcctBusyUseUnread
		msg = "spotify: " + whose + " is playing on another device; no other household account is confirmed free, so " + what + " plays with one whose state could not be read"
		base = append(base, "why", why, "skipped", pick.skippedText())
	}
	m.mu.Lock()
	m.busy.keyChoice, m.busy.keyChoiceAt, m.busy.keyChoiceFor = c, time.Now(), m.startOfLocked(ctx)
	m.mu.Unlock()
	m.noteBusyDecision(c.kase, why)
	m.logger.Info(msg,
		append(base, "case", c.kase, "playsAs", anonymise.MaskAccount(other), "loggedIn", anonymise.MaskAccount(choice.active))...)
	return c
}

// avoidBusyLoggedIn is avoidBusyKeyAccount for a start that names no account:
// the account logged in now stands in for the key's, or the one that was set
// aside for it (accountaside.go). It runs once the engine has a session, because
// only then is there an account (and its cluster) to ask about, and switches the
// engine when another account is to play. cur is the account the start's first
// /status named. Costs one local call when nothing plays elsewhere and no
// account is set aside. The error is ErrStartSuperseded, that of a switch that
// left the engine without a session, or that of an own list (Liked Songs) whose
// account cannot be logged in: under another one it would be another list.
func (m *Manager) avoidBusyLoggedIn(ctx context.Context, cur, uri string) error {
	active := cur
	if active == "" {
		active = m.activeAccount()
	}
	owner, err := m.ownListAside(uri, active)
	if err != nil {
		return err
	}
	choice := m.chooseLoggedIn(ctx, uri, active)
	if m.startOvertaken(ctx) {
		return m.standDown(ctx, uri)
	}
	if choice.switchTo == "" {
		return nil
	}
	if choice.busy != "" {
		// Before the switch: an engine that ends up on the other account
		// after all must not make that one the speaker's own.
		m.setAccountAside(choice.busy, choice.switchTo, true)
	}
	began := time.Now()
	switched, err := m.switchAccountFrom(ctx, active, choice.switchTo)
	if err != nil {
		m.logger.Warn("spotify: account switch failed, playing with current account", "account", anonymise.MaskAccount(choice.switchTo), "err", err)
	}
	if serr := m.ensureSessionWith(ctx, choice.switchTo, began); serr != nil {
		return serr
	}
	if owner != "" {
		if m.startOvertaken(ctx) {
			return m.standDown(ctx, uri)
		}
		if err := m.ownListReady(ctx, owner, uri); err != nil {
			return err
		}
	}
	switch {
	case choice.busy == "" && err == nil && switched:
		m.dropAccountAside("the speaker is back on it")
	case choice.busy != "" && (err != nil || !switched):
		m.settleFailedBusySwitch(ctx, choice)
	}
	return nil
}

// settleFailedBusySwitch corrects the note after the switch away from a busy
// account did not go through: "played with <other account>" would be wrong, and
// when the engine is still on the busy account, that device loses it.
func (m *Manager) settleFailedBusySwitch(ctx context.Context, choice keyAccountChoice) {
	user := m.currentUsername(ctx)
	if user == choice.switchTo {
		return // it got there late
	}
	m.forgetBusyKeyChoice()
	if user == choice.busy {
		m.dropAccountAside("the switch away from it failed")
		m.noteTookOver(ctx, TookOverSwitchFailed)
	}
}

// Why a start took an account that was playing on another device.
const (
	TookOverOwnList       = "own-list"        // only that account can play the list, as far as can be confirmed
	TookOverNoFreeAccount = "no-free-account" // no other household account qualified
	TookOverSwitchFailed  = "switch-failed"   // another account was free, but the speaker could not switch to it
)

// noteTookOver keeps that a start goes on with the busy account, for
// AccountTakenOverSince.
func (m *Manager) noteTookOver(ctx context.Context, why string) {
	m.mu.Lock()
	m.busy.tookOverAt, m.busy.tookOverWhy, m.busy.tookOverFor = time.Now(), why, m.startOfLocked(ctx)
	m.mu.Unlock()
}

// AccountTakenOverSince reports whether a start at or after t played with an
// account that was playing on another device, and why no other one did.
func (m *Manager) AccountTakenOverSince(t time.Time) (why string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy.tookOverAt.IsZero() || m.busy.tookOverAt.Before(t) || m.busy.tookOverFor != m.busy.asked {
		return "", false
	}
	return m.busy.tookOverWhy, true
}

// KeyAccountBusySince reports whether a key press, or a start that named no
// account, at or after t played with another household account because the
// account it would have used was playing elsewhere.
// busyName and playsName are what the two accounts are called (accountnames.go),
// "" when unknown; account ids never leave the package this way.
func (m *Manager) KeyAccountBusySince(t time.Time) (busyName, playsName string, ok bool) {
	m.mu.Lock()
	c, at := m.busy.keyChoice, m.busy.keyChoiceAt
	// A note of a start something newer has replaced is not that newer one's.
	replaced := m.busy.keyChoiceFor != m.busy.asked
	m.mu.Unlock()
	if at.IsZero() || at.Before(t) || replaced {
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
	// at is the transfer, intents the user's choices counted by then: a newer
	// transfer, a stop, another key or another source since ends the decision.
	at      time.Time
	intents uint64
}

// noteUserIntentLocked counts a choice the user made on the speaker (a stop, a
// key or play, another source), so a reverse decision that takes a while can
// see that the speaker is wanted for something else. what names it for the log;
// asked is whether it also overtakes a start that is still checking its account
// (startwanted.go). Caller holds m.mu.
func (m *Manager) noteUserIntentLocked(what string, asked bool) {
	m.busy.intents++
	m.busy.choice = what
	if asked {
		m.busy.asked++
		m.busy.askedBy = what
	}
}

// NoteInputChosen is told when the speaker went to an input STR does not play
// (AUX, Bluetooth, TV): a reverse decision still under way must not take the
// speaker back from it.
func (m *Manager) NoteInputChosen(input string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.noteUserIntentLocked("the speaker reported its input "+input, false)
	m.mu.Unlock()
}

// takeoverOverrun reports whether the user chose something since snap was
// taken, or the session moved once more.
func (m *Manager) takeoverOverrun(snap takeoverSnapshot) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.busy.intents != snap.intents || m.lastTransferAwayAt.After(snap.at)
}

// noteTransferAway is called with the engine's "playback was transferred to
// <name>" line: it stamps the transfer and starts the reverse decision.
func (m *Manager) noteTransferAway(line string) {
	now := time.Now()
	named := transferTargetNamed(line)
	m.mu.Lock()
	m.lastTransferAwayAt = now
	m.lastTransferNamed = named
	m.lastTransferIntents = m.busy.intents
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
		at:      now,
		intents: m.busy.intents,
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
	if m.takeoverOverrun(snap) {
		return
	}
	ans, ok := m.whoTookTheSession(ctx, snap)
	if !ok {
		return
	}
	m.continueWithOtherAccount(ctx, snap, ans, posMs)
}

// whoTookTheSession asks whether snap's account plays on another device, and
// asks again for up to takeoverAskWindow while there is no answer. Right after
// a transfer the engine often renews its login and has neither a cluster nor a
// token for a moment (field 2026-12-26: one try, 2 s too early, and the music
// stayed off). Only the engine next door is asked again: the Web API gets one
// question, once the engine hands out a token.
//
// ok is false when the user stopped the speaker or chose something else
// meanwhile, or the session moved once more: nothing is left to decide.
func (m *Manager) whoTookTheSession(ctx context.Context, snap takeoverSnapshot) (ans busyAnswer, ok bool) {
	deadline := time.Now().Add(takeoverAskWindow)
	// The last question may still finish, a slow Web API one included.
	ctx, cancel := context.WithDeadline(ctx, deadline.Add(webPlayerTimeout+takeoverAfterWeb+webPlayerReserve))
	defer cancel()
	web, webWhy := true, ""
	var webFree *busyAnswer // the Web API's "nothing plays", until the cluster confirms or corrects it
	webFreeTry := 0
	for try := 1; ; try++ {
		asked := time.Now()
		ans = m.accountBusyElsewhere(ctx, snap.account, snap.account, web)
		if web && ans.verdict == busyUnknown && time.Since(asked) > takeoverAskEvery {
			// The one Web API question took its time and brought nothing. The
			// engine may have its cluster by now, so it is asked again.
			if later := time.Now().Add(takeoverAfterWeb); later.After(deadline) {
				deadline = later
			}
		}
		if m.takeoverOverrun(snap) {
			m.noteBusyDecision("takeover-superseded", "")
			m.logger.Info("spotify: the speaker was stopped or told to play something else while STR asked who took the session; leaving it at that",
				"account", anonymise.MaskAccount(snap.account), "tries", try)
			return ans, false
		}
		if ans.verdict == busyNo && ans.source == "web-api" {
			free := ans
			web, webFree, webFreeTry = false, &free, try
			ans = busyAnswer{why: whyNoCluster}
		}
		if ans.verdict == busyUnknown && webFree != nil && try-webFreeTry >= takeoverClusterTries {
			return *webFree, true
		}
		if ans.verdict != busyUnknown {
			if try > 1 {
				m.logger.Info("spotify: the engine can say again who plays the account", "tries", try, "verdict", ans.verdict.String())
			}
			return ans, true
		}
		if web && ans.why != whyNoEngineToken {
			web, webWhy = false, ans.why
		}
		if webWhy != "" {
			ans.why = webWhy
		}
		if snap.account == "" || !time.Now().Add(takeoverAskEvery).Before(deadline) {
			if webFree != nil {
				ans = *webFree
			}
			return ans, true
		}
		if try == 1 {
			m.logger.Info("spotify: Spotify moved the session away and the engine cannot say yet who plays it; asking again for a few seconds",
				"account", anonymise.MaskAccount(snap.account), "why", ans.why)
		}
		select {
		case <-ctx.Done():
			return ans, true
		case <-time.After(takeoverAskEvery):
		}
	}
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
	case ans.verdict == busyUnknown:
		m.noteBusyDecision("takeover-state-unknown", ans.why)
		m.logger.Info("spotify: Spotify moved the session away, and it could not be found out whether another device plays it; the speaker stays stopped as before",
			append(base, "verdict", ans.verdict.String(), "why", ans.why)...)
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
	// Only an account confirmed free: here the alternative is a silent
	// speaker, which disturbs nobody, so a guess is not worth it.
	pick := m.freeHouseholdAccount(ctx, snap.account, true, m.newSpeakersLook(speakersPressTimeout), snap.account)
	other := pick.free
	if other == "" {
		m.noteBusyDecision("takeover-no-free-account", pick.skippedText())
		m.logger.Info("spotify: the key's account started playing on another device, and no other household account is free; the speaker stays stopped as before",
			append(base, "skipped", pick.skippedText())...)
		return false
	}
	if m.takeoverOverrun(snap) {
		m.noteBusyDecision("takeover-superseded", "")
		m.logger.Info("spotify: the speaker was stopped or told to play something else meanwhile; not going on with another account", base...)
		return false
	}
	m.noteBusyDecision("takeover-continues", "")
	m.logger.Info("spotify: the key's account started playing on another device; the speaker goes on with another household account from where it was",
		append(base, "playsAs", anonymise.MaskAccount(other), "track", snap.track, "positionMs", posMs)...)
	m.mu.Lock()
	m.busy.continuedAt, m.busy.continuedBusy, m.busy.continuedAs, m.busy.continuedURI = time.Now(), snap.account, other, snap.uri
	fn := m.busy.onContinued
	m.mu.Unlock()
	m.setAccountAside(snap.account, other, true)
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
	// The switch took seconds. (Not takeoverOverrun: a transfer now is about
	// the account the speaker just left.)
	m.mu.Lock()
	chosen := m.busy.intents != snap.intents
	m.mu.Unlock()
	if chosen {
		m.noteBusyDecision("takeover-superseded", "")
		m.logger.Info("spotify: the speaker was stopped or told to play something else during the account switch; not playing on", base...)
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
