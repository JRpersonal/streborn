package spotify

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// logHook runs a function when the manager logs a line starting with one of
// its keys: a point inside a press that no fake engine call marks.
type logHook struct {
	slog.Handler
	at map[string]func()
}

func (h logHook) Enabled(context.Context, slog.Level) bool { return true }

func (h logHook) Handle(_ context.Context, r slog.Record) error {
	for k, fn := range h.at {
		if strings.HasPrefix(r.Message, k) {
			fn()
		}
	}
	return nil
}

func (h logHook) WithAttrs([]slog.Attr) slog.Handler { return h }

// switchHoldWorld is a speaker signed in as loggedIn, a Premium account Spotify
// refuses, whose keys belong to keyOwner. seen collects what /spotify/info says
// about a refusal at each step of the press, by name.
func switchHoldWorld(t *testing.T, stored, refused []string) (*Manager, map[string]refusalReply) {
	t.Helper()
	fastConfirm(t)
	seen := map[string]refusalReply{}
	cfg := filepath.Join(t.TempDir(), "cfg")
	var mp atomic.Pointer[Manager]
	ts, _ := refusingEngineWith(t, cfg, func(u string) bool {
		for _, r := range refused {
			if u == r {
				return true
			}
		}
		return false
	}, &mp, func(u string) {
		m := mp.Load()
		m.mu.Lock()
		if !m.recallRestartAt.IsZero() {
			m.recallRestartAt = time.Now().Add(-11 * time.Second) // a slow speaker
		}
		m.mu.Unlock()
		seen["play as "+u] = refusalInfo(t, m)
	})
	m := newTestManagerAt(t, ts.URL)
	m.configDir, m.credStore = cfg, filepath.Join(filepath.Dir(cfg), "sp-accounts")
	mp.Store(m)
	noBackgroundRead(m)
	for _, a := range append([]string{loggedIn}, stored...) {
		writeAccountCopy(t, m, a, []byte(a+"-login"))
		m.rememberAccountPlan(a, "premium")
	}
	if err := m.writeActiveCredential(storedCredential{Username: loggedIn, Data: []byte(loggedIn + "-login")}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.loadRefusedAccountsLocked()
	m.refusedAccounts[loggedIn] = time.Now().Add(-time.Hour)
	m.mu.Unlock()
	m.noteEngineAccount(loggedIn)
	sample := func(name string) func() {
		return func() { seen[name] = refusalInfo(t, m) }
	}
	m.logger = slog.New(logHook{slog.DiscardHandler, map[string]func(){
		"spotify: recall start":                                   sample("start"),
		"spotify: the key's account has no login on this speaker": sample("choice"),
	}})
	if !refusalInfo(t, m).AccountRefused {
		t.Fatal("setup: the signed-in account is not reported as refused")
	}
	return m, seen
}

// Discussion #1077, issue 46: the signed-in Premium account is one Spotify
// refuses and the key plays with another account. The refusal of the account
// being left is not shown at any step of the press.
func TestSpotifyInfoHoldsTheSignedInAccountsRefusalWhileTheKeySwitches(t *testing.T) {
	for _, c := range []struct {
		name   string
		stored string
		steps  []string
	}{
		{"the key's account has no login here", thirdAcct, []string{"start", "choice", "play as " + thirdAcct}},
		{"the key's own account plays it", keyOwner, []string{"start", "play as " + keyOwner}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, seen := switchHoldWorld(t, []string{c.stored}, []string{loggedIn})
			if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
				t.Fatalf("PlayAccount: %v", err)
			}
			for _, s := range c.steps {
				if got, ok := seen[s]; !ok || got.any() {
					t.Errorf("%s: asked=%v, the refusal of the account being left is shown: %+v", s, ok, got)
				}
			}
			if got := refusalInfo(t, m); got.any() {
				t.Errorf("after the press: %+v", got)
			}
			// Refused after all: shown at once.
			m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
			if got := refusalInfo(t, m); !got.AudioKeyRefused {
				t.Errorf("a refusal of the account that plays now is held back: %+v", got)
			}
		})
	}
}

// Nobody can play the key: the refusal is the press's answer. It shows as soon
// as Spotify has refused the account the key switched to, still within the
// seconds after that switch.
func TestSpotifyInfoShowsTheFinalRefusalAfterASwitch(t *testing.T) {
	m, seen := switchHoldWorld(t, []string{keyOwner}, []string{loggedIn, keyOwner})
	if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); !IsAudioKeyDenied(err) {
		t.Fatalf("PlayAccount = %v, want the refusal", err)
	}
	if got := seen["start"]; got.any() {
		t.Errorf("before the switch: %+v", got)
	}
	if got := seen["play as "+keyOwner]; !got.AudioKeyRefused {
		t.Errorf("the final refusal is not shown when Spotify makes it: %+v", got)
	}
	m.mu.Lock()
	m.recallRestartAt = time.Now().Add(-5 * time.Second)
	m.mu.Unlock()
	if got := refusalInfo(t, m); !got.AudioKeyRefused {
		t.Errorf("the final refusal is not shown after the press: %+v", got)
	}
}

// A refusal reported in the clock tick the play began in is the play's: the
// Windows clock ticks in steps of up to 16 ms.
func TestARefusalInTheTickOfThePlayCounts(t *testing.T) {
	now := time.Now()
	for name, m := range map[string]*Manager{
		"engine report": {engineKeyDeniedAt: now},
		"gave up":       {keyRefusalGaveUpAt: now},
	} {
		if !m.refusedSinceLocked(now) {
			t.Errorf("%s: not counted", name)
		}
		if m.refusedSinceLocked(now.Add(1)) {
			t.Errorf("%s: counted for a later play", name)
		}
	}
}

// Without an account to switch to nothing is held back.
func TestSpotifyInfoKeepsTheRefusalWhenTheKeyDoesNotSwitch(t *testing.T) {
	m, seen := switchHoldWorld(t, nil, []string{loggedIn})
	if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err == nil {
		t.Fatal("the key played with nobody to play it")
	}
	for _, s := range []string{"start", "choice"} {
		if got, ok := seen[s]; !ok || !got.AccountRefused {
			t.Errorf("%s: asked=%v, the refusal is not shown: %+v", s, ok, got)
		}
	}
	if got := refusalInfo(t, m); !got.AccountRefused {
		t.Errorf("after the press: %+v", got)
	}
}

// A press that never comes back does not hide the refusal for good, and one
// that something newer replaced is no failure.
func TestTheRefusalHoldIsBoundedAndCalledOff(t *testing.T) {
	m, _ := switchHoldWorld(t, nil, nil)
	h := m.beginRefusalHold()
	if got := refusalInfo(t, m); got.any() {
		t.Fatalf("not held: %+v", got)
	}
	m.mu.Lock()
	h.until = time.Now()
	m.mu.Unlock()
	if got := refusalInfo(t, m); !got.AccountRefused {
		t.Errorf("held past its bound: %+v", got)
	}

	m.mu.Lock()
	m.refusalReplayFailedAt = time.Time{}
	m.mu.Unlock()
	h = m.beginRefusalHold()
	m.noteRefusalReplay()
	m.endRefusalHold(context.Background(), h, ErrStartSuperseded)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refusalHold != nil || !m.refusalReplayFailedAt.IsZero() {
		t.Errorf("a superseded press: hold=%v failedAt=%v", m.refusalHold, m.refusalReplayFailedAt)
	}
}

// engineRefusals are the two ways an engine says why it refused a play.
var engineRefusals = map[string]func(m *Manager){
	"event": func(m *Manager) { m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel) },
	"log line": func(m *Manager) {
		m.noteLibrespotLine(`level=error msg="failed handling request play" error="failed retrieving aes key with code 1"`)
	},
}

// failPlays puts a 503 in front of the engine's /player/play, the answer to a
// play it cannot take yet.
func failPlays(t *testing.T, m *Manager) {
	t.Helper()
	failPlaysSaying(t, m, func() {})
}

// failPlaysSaying is failPlays for an engine that says something first.
func failPlaysSaying(t *testing.T, m *Manager, say func()) {
	t.Helper()
	engine := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: m.apiAddr})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/player/play" {
			say()
			http.Error(w, "", http.StatusServiceUnavailable)
			return
		}
		engine.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
}

// The switch went through and the play then failed for a reason that is no
// refusal: the refusal on record is the other account's, and the quiet seconds
// after the switch go on.
func TestSpotifyInfoShowsNoRefusalWhenThePlayAfterASwitchFailsOtherwise(t *testing.T) {
	m, _ := switchHoldWorld(t, []string{keyOwner}, []string{loggedIn})
	m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
	engineRefusals["log line"](m) // the refused account's, just as fresh
	m.bg.Wait()
	failPlays(t, m)
	err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{})
	if err == nil {
		t.Fatal("the play went through")
	}
	if IsAudioKeyDenied(err) {
		t.Errorf("the other account's refusal is taken for this play's: %v", err)
	}
	m.bg.Wait()
	if isRefused(m, keyOwner) {
		t.Error("the working account the key switched to is stored as refused")
	}
	if !m.recallRestartedRecently() || !m.AudioKeyRefused() {
		t.Fatal("setup: no recent switch, or no refusal on record")
	}
	if got := refusalInfo(t, m); got.any() {
		t.Errorf("the refusal of the account that was left is shown: %+v", got)
	}
}

// A third account could play the key if Spotify refused the one it switched to:
// the refusal of the account that was left stays back until the audio all the
// same, and a play that fails otherwise does not show it either.
func TestTheRefusalStaysHeldWhenAThirdAccountCouldPlayTheKey(t *testing.T) {
	press := func(t *testing.T, fail bool) (*Manager, error) {
		m, _ := switchHoldWorld(t, []string{keyOwner, thirdAcct}, []string{loggedIn})
		m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
		m.bg.Wait()
		if fail {
			failPlays(t, m)
		}
		return m, m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{})
	}
	t.Run("until the audio", func(t *testing.T) {
		m, err := press(t, false)
		if err != nil {
			t.Fatalf("PlayAccount: %v", err)
		}
		m.mu.Lock()
		m.recallRestartAt = time.Now().Add(-11 * time.Second)
		m.mu.Unlock()
		if got := refusalInfo(t, m); got.any() {
			t.Errorf("shown before the audio: %+v", got)
		}
		m.noteAccountStreamed()
		if got := refusalInfo(t, m); got.any() || held(m, time.Now()) {
			t.Errorf("after the audio: held=%v %+v", held(m, time.Now()), got)
		}
	})
	t.Run("the play fails otherwise", func(t *testing.T) {
		m, err := press(t, true)
		if err == nil {
			t.Fatal("the play went through")
		}
		if got := refusalInfo(t, m); got.any() {
			t.Errorf("shown after a failure that is no refusal: %+v", got)
		}
	})
}

// The account the key switched to is refused as well, seconds after the one that
// was left: stored for it too, however the engine says so.
func TestARefusalRightAfterASwitchIsStoredForTheNewAccount(t *testing.T) {
	for name, say := range engineRefusals {
		t.Run(name, func(t *testing.T) {
			m, _ := switchHoldWorld(t, []string{keyOwner}, []string{loggedIn})
			m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
			m.bg.Wait()
			failPlaysSaying(t, m, func() { say(m) })
			if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); !IsAudioKeyDenied(err) {
				t.Errorf("PlayAccount = %v, want the refusal", err)
			}
			m.bg.Wait()
			if !isRefused(m, keyOwner) {
				t.Error("the refused account is not stored")
			}
		})
	}
}

// The account the key switched to is refused and a third one plays the key: no
// refusal shows at any step, the second one's included.
func TestNoRefusalShowsWhileAThirdAccountTakesOver(t *testing.T) {
	m, seen := switchHoldWorld(t, []string{keyOwner, thirdAcct}, []string{loggedIn, keyOwner})
	if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
		t.Fatalf("PlayAccount: %v", err)
	}
	m.bg.Wait()
	for _, s := range []string{"start", "play as " + keyOwner, "play as " + thirdAcct} {
		if got, ok := seen[s]; !ok || got.any() {
			t.Errorf("%s: asked=%v, shown: %+v", s, ok, got)
		}
	}
}

// A play on the account signed in by now, with a third one that could take
// over: the second try after "not reachable yet", and any key on its own
// account. An earlier refusal stays back until the audio, a new one shows.
func TestTheHoldWithoutASwitchLastsUntilTheAudio(t *testing.T) {
	press := func(t *testing.T) *Manager {
		m, _ := switchHoldWorld(t, []string{keyOwner, thirdAcct}, []string{loggedIn})
		m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
		m.bg.Wait()
		// The first try switched and ended without a session.
		first := m.beginRefusalHold()
		if err := m.writeActiveCredential(storedCredential{Username: keyOwner, Data: []byte(keyOwner + "-login")}); err != nil {
			t.Fatal(err)
		}
		m.noteEngineAccount(keyOwner)
		m.endRefusalHold(context.Background(), first, ErrSpotifyNotReachable)
		time.Sleep(20 * time.Millisecond) // the Windows clock ticks in steps
		if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
			t.Fatalf("PlayAccount: %v", err)
		}
		if got := refusalInfo(t, m); got.any() {
			t.Fatalf("shown before the audio: %+v", got)
		}
		return m
	}
	t.Run("audio", func(t *testing.T) {
		m := press(t)
		time.Sleep(20 * time.Millisecond)
		m.noteAccountStreamed()
		if got := refusalInfo(t, m); got.any() || held(m, time.Now()) {
			t.Errorf("after the audio: held=%v %+v", held(m, time.Now()), got)
		}
	})
	t.Run("refused after all", func(t *testing.T) {
		m := press(t)
		m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
		if got := refusalInfo(t, m); !got.AudioKeyRefused {
			t.Errorf("the refusal is held back: %+v", got)
		}
	})
}

// heldSwitch is a speaker on which a key's play with another account than the
// refused one went through and whose audio is on its way.
func heldSwitch(t *testing.T) *Manager {
	t.Helper()
	m, _ := switchHoldWorld(t, []string{keyOwner}, []string{loggedIn})
	if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
		t.Fatalf("PlayAccount: %v", err)
	}
	return m
}

func held(m *Manager, at time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refusalHeldLocked(at)
}

// The hold waits 15 seconds for the first audio, no longer.
func TestTheRefusalHoldWaits15SecondsForAudio(t *testing.T) {
	before := time.Now()
	m := heldSwitch(t)
	if !held(m, before.Add(15*time.Second)) {
		t.Error("over before the 15 seconds")
	}
	if held(m, time.Now().Add(15*time.Second)) {
		t.Error("still held after the 15 seconds")
	}
}

// The first audio ends the hold, also when the only refusal on record is the
// stored one and there is no notice for the audio to clear.
func TestTheFirstAudioEndsTheRefusalHold(t *testing.T) {
	m := heldSwitch(t)
	if m.AudioKeyRefused() {
		t.Fatal("setup: a refusal of this engine run is on record")
	}
	m.noteAccountStreamed()
	if held(m, time.Now()) {
		t.Error("still held while the key plays")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.refusalReplayFailedAt.IsZero() {
		t.Error("a play that delivers audio counts as failed")
	}
}

// Audio of what played before the switch does not end the hold.
func TestAudioFromBeforeTheSwitchKeepsTheRefusalHold(t *testing.T) {
	m, _ := switchHoldWorld(t, nil, nil)
	h := m.beginRefusalHold()
	m.noteAccountStreamed()
	if !held(m, time.Now()) {
		t.Fatal("over before the switch")
	}
	time.Sleep(20 * time.Millisecond) // the Windows clock ticks in steps
	m.noteHeldPlay(h, true)
	if !held(m, time.Now()) {
		t.Error("the audio from before the switch ended the hold")
	}
	// A replay with yet another account may follow: audio alone, which can
	// be the old account's, does not end it either.
	h = m.beginRefusalHold()
	m.noteRefusalReplay()
	time.Sleep(20 * time.Millisecond)
	m.noteAccountStreamed()
	if !held(m, time.Now()) {
		t.Error("audio ended the hold of a press that has not decided yet")
	}
	m.endRefusalHold(context.Background(), h, nil)
	if held(m, time.Now()) {
		t.Error("audio of the replay before the press returned was not counted")
	}
}

// Spotify not reachable yet: the press is tried once more, and nothing shows
// until that try has decided, also with an earlier refusal on record.
func TestTheRefusalHoldCoversTheSecondTry(t *testing.T) {
	m, _ := switchHoldWorld(t, nil, nil)
	m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
	m.noteAccountStreamed()
	m.bg.Wait()
	m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
	time.Sleep(20 * time.Millisecond)
	h := m.beginRefusalHold()
	m.endRefusalHold(context.Background(), h, ErrSpotifyNotReachable)
	if !held(m, time.Now()) {
		t.Fatal("not held for the second try")
	}
	if !held(m, time.Now().Add(14*time.Second)) || held(m, time.Now().Add(16*time.Second)) {
		t.Error("not bounded to 15 seconds")
	}

	h = m.beginRefusalHold()
	m.endRefusalHold(context.Background(), h, ErrSpotifyNotReachable)
	time.Sleep(20 * time.Millisecond)
	m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
	if held(m, time.Now()) {
		t.Error("a refusal of the second try is held back")
	}
}

// The hold of a key press begins before PlayAccount runs, and its release ends
// only that hold.
func TestHoldKeyRefusal(t *testing.T) {
	alone, _ := switchHoldWorld(t, nil, []string{loggedIn})
	alone.HoldKeyRefusal(loggedIn, plainList)
	if got := refusalInfo(t, alone); !got.AccountRefused {
		t.Errorf("held although the account signed in is to play the key: %+v", got)
	}

	m, _ := switchHoldWorld(t, []string{keyOwner}, []string{loggedIn})
	release := m.HoldKeyRefusal(keyOwner, plainList)
	if got := refusalInfo(t, m); got.any() {
		t.Errorf("not held from the press on: %+v", got)
	}
	release()
	if got := refusalInfo(t, m); !got.AccountRefused {
		t.Errorf("a press that never played keeps the hold: %+v", got)
	}

	release = m.HoldKeyRefusal(keyOwner, plainList)
	if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
		t.Fatalf("PlayAccount: %v", err)
	}
	release()
	if !held(m, time.Now()) {
		t.Error("the release ended the hold PlayAccount keeps until the audio")
	}
}
