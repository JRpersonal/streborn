package spotify

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// restartingManager is a manager whose engine runs as ran (engine run 1) and
// is replaced, the moment anyone asks it who is logged in, by a new run logged
// in as next: the restart a recall makes when the key pressed right after a
// refusal belongs to another account.
func restartingManager(t *testing.T, ran, next string) (*Manager, *atomic.Int32) {
	t.Helper()
	var statuses atomic.Int32
	var m *Manager
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" {
			w.WriteHeader(http.StatusOK)
			return
		}
		statuses.Add(1)
		m.mu.Lock()
		m.engineRun++
		m.resetProductStateLocked()
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"username": next})
	}))
	t.Cleanup(ts.Close)
	m = &Manager{
		credStore: t.TempDir(),
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		client:    ts.Client(),
		apiAddr:   strings.TrimPrefix(ts.URL, "http://"),
	}
	m.mu.Lock()
	m.engineRun = 1
	m.mu.Unlock()
	m.noteEngineAccount(ran)
	return m, &statuses
}

// #2516: a refusal is filed under the account the engine ran as when Spotify
// refused it, not under the account a recall switched to before the
// background lookup got its answer.
func TestARefusalIsFiledUnderTheEngineRunItHappenedIn(t *testing.T) {
	m, _ := restartingManager(t, refusedUser, otherUser)
	m.noteLibrespotLine(refusalLine)
	m.noteLibrespotLine(refusalLine)
	m.noteLibrespotLine(engineStopLine)
	waitUntil(t, "the refused account to be recorded", func() bool { return isRefused(m, refusedUser) })
	waitForRefusedFile(t, m)
	if isRefused(m, otherUser) {
		t.Fatal("the refusal was filed under the account the recall switched to")
	}
}

// Without a restart in between the engine's fresh answer still decides, as
// before: the account it names is the one that was refused.
func TestARefusalWithoutARestartTakesTheEnginesAnswer(t *testing.T) {
	m, eng := refusedManager(t, refusedUser)
	m.noteEngineAccount(otherUser) // stale memory; the engine knows better
	m.noteLibrespotLine(engineStopLine)
	waitUntil(t, "the refused account to be recorded", func() bool { return isRefused(m, refusedUser) })
	waitForRefusedFile(t, m)
	if isRefused(m, otherUser) {
		t.Fatal("the remembered account won over the engine's own answer")
	}
	if eng.statuses.Load() == 0 {
		t.Fatal("the engine was not asked")
	}
}

// A restart before the engine said anything, and no account seen in the run
// of the refusal: nothing is filed rather than the wrong account.
func TestARefusalOfAnUnknownRunIsNotFiledUnderTheNextAccount(t *testing.T) {
	m, statuses := restartingManager(t, "", otherUser)
	m.noteLibrespotLine(engineStopLine)
	waitUntil(t, "the lookup", func() bool { return statuses.Load() > 0 })
	waitUntil(t, "the lookup to finish", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.productUser == otherUser
	})
	time.Sleep(100 * time.Millisecond) // a wrong record would be written now
	if isRefused(m, otherUser) {
		t.Fatal("a refusal from an earlier engine run was filed under the account logged in after it")
	}
}

// The clearing side has the same rule: audio of the account before a switch
// does not clear the refusal of the account switched to.
func TestAudioDoesNotClearTheAccountARecallSwitchedTo(t *testing.T) {
	m, statuses := restartingManager(t, otherUser, refusedUser)
	m.markAccountRefused(refusedUser)
	m.noteAccountStreamed()
	waitUntil(t, "the clearing lookup to finish", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return statuses.Load() > 0 && !m.refusedClearBusy
	})
	if !isRefused(m, refusedUser) {
		t.Fatal("audio of the account before the switch cleared the refusal of the account after it")
	}
}

// The field case of #2516, end to end on the speaker's side. Key 1 is saved
// under an account in refused.json; the account logged in plays it instead
// (keysPlay), which proves nothing about the key's own account, so the record
// stands. Once that account itself is logged in and audio flows, the record
// is gone and the next read of /spotify/info (the app's "Check again") lists
// nothing.
func TestTheKeysOwnAccountIsNoLongerBlockedOnceItPlays(t *testing.T) {
	premium := map[string]string{keyOwner: "premium", loggedIn: "premium"}
	m := keyAcctManager(t, keyAcctWorld{active: loggedIn, fresh: "premium", copies: []string{keyOwner, loggedIn}, refused: []string{keyOwner}, plans: premium})

	list := m.blockedAccounts(loggedIn)
	if len(list) != 1 || list[0].Account != keyOwner || !list[0].KeysPlay {
		t.Fatalf("before: blockedAccounts = %+v, want keyOwner with keysPlay", list)
	}
	snap := m.keyAccountSnapshot()
	if since, _ := snap["refusedAccountsSince"].(string); !strings.HasPrefix(since, anonymise.MaskAccount(keyOwner)+"=20") {
		t.Errorf("refusedAccountsSince = %q, want the masked account with the date it was recorded", since)
	}

	// The key played with the logged-in account: audio flows, but under
	// another account, and the key's own refusal is not touched.
	m.noteAccountStreamed()
	waitUntil(t, "the clearing lookup to finish", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return !m.refusedClearBusy
	})
	if !isRefused(m, keyOwner) {
		t.Fatal("audio of another account cleared the key account's refusal")
	}

	// The key's own account is logged in (a tap on the (STR) entry from its
	// phone, or a key that switches to it) and its audio flows.
	m.noteEngineAccount(keyOwner)
	m.noteAccountStreamed()
	waitUntil(t, "the refusal to be cleared", func() bool { return !isRefused(m, keyOwner) })
	if got := m.blockedAccounts(keyOwner); len(got) != 0 {
		t.Fatalf("after it played: blockedAccounts = %+v, want none", got)
	}
	if _, err := os.Stat(filepath.Join(m.credStore, accountRefusedFile)); !os.IsNotExist(err) {
		t.Fatalf("refused.json still on the NAND: %v", err)
	}
}
