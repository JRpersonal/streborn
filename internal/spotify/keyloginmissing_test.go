package spotify

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// otherAccountsList stands for a playlist only the key's account may open.
const otherAccountsList = "spotify:playlist:6IIrc9Z46FQybADtN3PUlY"

// resolveDeniedEngine is a mock go-librespot logged in as "u" whose
// /player/play fails with a 500 after logging the context resolve 403 a
// playlist of another account gets (discussion #1077). logLine false leaves
// the 403 line out: a bare 500, as from a cold engine.
func resolveDeniedEngine(t *testing.T, logLine bool) (*Manager, *int) {
	t.Helper()
	plays := 0
	var m *Manager
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_, _ = w.Write([]byte(`{"username":"u","track":{"uri":"spotify:track:cur","name":"Cur"}}`))
		case "/player/play":
			plays++
			if logLine {
				m.noteLibrespotLine(`time="2026-12-19T17:07:26-06:00" level=warning msg="failed resolve ` + otherAccountsList +
					`" error="failed resolving context: invalid status code from context resolve: 403"`)
			}
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(ts.Close)
	m = New("", filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
	return m, &plays
}

// Discussion #1077 (ST10, v1.20.3): key 5 was saved under an account whose
// login Spotify had just ended. The speaker played it with the account logged
// in, which may not open that account's playlist (context resolve 403, play
// 500), and the press ended in silence with no word anywhere. Now the press
// ends with ErrKeyLoginMissing, naming the account, for the apps' key note.
func TestPlayAccountSaysTheKeysLoginIsMissing(t *testing.T) {
	m, plays := resolveDeniedEngine(t, true)
	m.rememberAccountName("grace", "Grace")
	err := m.PlayAccount(context.Background(), otherAccountsList, "grace", PlayOptions{})
	if !errors.Is(err, ErrKeyLoginMissing) {
		t.Fatalf("PlayAccount = %v, want ErrKeyLoginMissing", err)
	}
	var named interface{ KeyLoginMissing() string }
	if !errors.As(err, &named) || named.KeyLoginMissing() != "Grace" {
		t.Fatalf("the error does not carry the account's name: %v", err)
	}
	if strings.Contains(err.Error(), "grace") {
		t.Errorf("the account id leaked into the error: %v", err)
	}
	if IsAudioKeyDenied(err) || errors.Is(err, ErrNoSpotifySession) || errors.Is(err, ErrKeyAccountNoLogin) {
		t.Errorf("the error reads as another case: %v", err)
	}
	if *plays != 1 {
		t.Errorf("plays = %d, want the one press", *plays)
	}
}

// A bare 500 without the engine's resolve failure can be a cold engine: the
// recall's verify and retry stay in charge, as before.
func TestPlayAccountLeavesABare500Alone(t *testing.T) {
	m, _ := resolveDeniedEngine(t, false)
	err := m.PlayAccount(context.Background(), otherAccountsList, "grace", PlayOptions{})
	if err == nil || errors.Is(err, ErrKeyLoginMissing) {
		t.Fatalf("PlayAccount = %v, want the plain play failure", err)
	}
}

// Only a key of another account without a usable login turns into the
// missing login; every other failed play keeps its own error.
func TestKeyLoginMissingOnlyForAKeyWithoutItsLogin(t *testing.T) {
	m, _ := resetManager(t)
	m.rememberAccountName("grace", "Grace")
	m.noteEngineAccount("owner")
	playErr := errors.New("go-librespot /player/play: status 500")
	resolveFailed := func() {
		m.mu.Lock()
		m.lastCtxResolveFailAt = time.Now()
		m.mu.Unlock()
	}
	ctx := context.Background()
	at := time.Now().Add(-time.Second)

	resolveFailed()
	if err := m.keyLoginMissing(ctx, "grace", at, playErr); !errors.Is(err, ErrKeyLoginMissing) {
		t.Fatalf("no login of the key's account: %v", err)
	}
	if err := m.keyLoginMissing(ctx, "grace", at, nil); err != nil {
		t.Errorf("a play that went through: %v", err)
	}
	if err := m.keyLoginMissing(ctx, "", at, playErr); err != playErr {
		t.Errorf("a key without an account: %v", err)
	}
	if err := m.keyLoginMissing(ctx, "owner", at, playErr); err != playErr {
		t.Errorf("a key of the logged-in account: %v", err)
	}
	denied := NewAudioKeyDeniedError(playErr, "refused")
	if err := m.keyLoginMissing(ctx, "grace", at, denied); err != denied {
		t.Errorf("a refused audio key: %v", err)
	}
	// A resolve failure before this play is another play's.
	if err := m.keyLoginMissing(ctx, "grace", time.Now().Add(time.Hour), playErr); err != playErr {
		t.Errorf("an older resolve failure: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := m.keyLoginMissing(cancelled, "grace", at, playErr); err != playErr {
		t.Errorf("a cancelled press: %v", err)
	}

	// A usable login of the key's account: the key would have switched to it.
	login := storedCredential{Username: "grace", Data: []byte("blob-grace")}
	writeJSON(t, filepath.Join(m.credStore, "grace.json"), login)
	if err := m.keyLoginMissing(ctx, "grace", at, playErr); err != playErr {
		t.Errorf("a key whose account has a stored login: %v", err)
	}
	// The stored login is the one Spotify ended: missing again.
	writeJSON(t, filepath.Join(m.configDir, rejectedCredentialFile), login)
	if err := m.keyLoginMissing(ctx, "grace", at, playErr); !errors.Is(err, ErrKeyLoginMissing) {
		t.Errorf("a key whose only login is the refused one: %v", err)
	}
}

// /spotify/info names every account a key is saved under that has no usable
// login on the speaker, so Music services can name the key and the tap that
// brings it back (discussion #1077).
func TestBlockedAccountsListsKeyAccountsWithoutLogin(t *testing.T) {
	world := keyAcctWorld{
		active:   loggedIn,
		copies:   []string{loggedIn, keyOwner},
		rejected: "rejectedaccount4",
		refused:  []string{"refusedaccount05"},
	}
	m := keyAcctManager(t, world)
	m.SetKeyAccountsFn(func() []string {
		return []string{keyOwner, thirdAcct, "", loggedIn, thirdAcct, "rejectedaccount4", "refusedaccount05", "zzzlastaccount6"}
	})
	kinds := func(list []BlockedAccount) [][2]string {
		var out [][2]string
		for _, b := range list {
			out = append(out, [2]string{b.Account, b.Kind})
		}
		return out
	}
	want := [][2]string{
		{"rejectedaccount4", blockedLoginRejected},
		{thirdAcct, blockedNoLogin},
		{"zzzlastaccount6", blockedNoLogin},
		{"refusedaccount05", blockedRefused},
	}
	if got := kinds(m.blockedAccounts(loggedIn)); !reflect.DeepEqual(got, want) {
		t.Errorf("blockedAccounts = %v, want %v", got, want)
	}

	// Nobody logged in while the speaker keeps a login nothing is known
	// against: listed, and never as silent (savedloginblocked_test.go has the
	// speaker that keeps only blocked ones, or none).
	for _, b := range m.blockedAccounts("") {
		if b.Kind == blockedNoLogin && !b.KeysPlay {
			t.Errorf("a key account called silent although a start would sign in with a login kept here: %+v", b)
		}
	}
	// A key account logged in on the speaker has a login.
	for _, b := range m.blockedAccounts(thirdAcct) {
		if b.Account == thirdAcct {
			t.Errorf("the logged-in account listed: %+v", b)
		}
	}
	// No hook (an agent that wires none, the tests of other files): no entry.
	plain := keyAcctManager(t, keyAcctWorld{active: loggedIn, copies: []string{loggedIn}})
	if got := plain.blockedAccounts(loggedIn); got != nil {
		t.Errorf("blockedAccounts without the keys = %+v, want nil", got)
	}
}
