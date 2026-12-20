package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every login a household left on a speaker is listed, the active one first,
// with names; the rejected login and the set-aside copy are not.
func TestExportAllCredentialsListsEveryUsableLogin(t *testing.T) {
	m := usableCredManager(t)
	seedHousehold(t, m)
	got := m.ExportAllCredentials(true)
	// account-a is the login Spotify rejected here (rejected-credential.json
	// holds exactly its copy), so only account-b is usable.
	if len(got) != 1 || got[0].Username != "account-b" || !got[0].Active || string(got[0].Data) != "blob-b" || got[0].Name != "Name B" {
		t.Fatalf("got %+v, want only the active account-b with its login and name", got)
	}
}

func TestExportAllCredentialsWithoutDataForTheList(t *testing.T) {
	m := usableCredManager(t)
	a := storedCredential{Username: "account-a", Data: []byte("blob-a")}
	b := storedCredential{Username: "account-b", Data: []byte("blob-b")}
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"credentials": b})
	writeJSON(t, filepath.Join(m.credStore, "account-a.json"), a)
	writeJSON(t, filepath.Join(m.credStore, "account-b.json"), b)
	got := m.ExportAllCredentials(false)
	if len(got) != 2 {
		t.Fatalf("got %d logins, want 2: %+v", len(got), got)
	}
	if got[0].Username != "account-b" || !got[0].Active || got[1].Username != "account-a" || got[1].Active {
		t.Fatalf("want the active account first, then the stored one: %+v", got)
	}
	for _, c := range got {
		if len(c.Data) != 0 {
			t.Fatalf("the list must not carry the login itself: %+v", c)
		}
	}
	if blob, _ := json.Marshal(got); strings.Contains(string(blob), `"data"`) {
		t.Fatalf("login bytes leaked into the list: %s", blob)
	}
}

// A copied login is stored beside the one the speaker plays with: state.json
// keeps its account and the engine is not restarted.
func TestImportStoredCredentialKeepsTheActiveLogin(t *testing.T) {
	m := usableCredManager(t)
	b := storedCredential{Username: "account-b", Data: []byte("blob-b")}
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here", "credentials": b})
	restarted := false
	m.runCancel = func() { restarted = true }

	a, _ := json.Marshal(storedCredential{Username: "account-a", Data: []byte("blob-a")})
	res, err := m.ImportStoredCredential(context.Background(), a, "Name A")
	if err != nil {
		t.Fatal(err)
	}
	if res.Active || res.Unchanged || restarted {
		t.Fatalf("res=%+v restarted=%v, want a stored copy only", res, restarted)
	}
	if cur, ok := m.readStateCredential(); !ok || cur.Username != "account-b" {
		t.Fatalf("the active login changed to %+v", cur)
	}
	if cred, found, err := m.readAccountCredential("account-a"); !found || err != nil || string(cred.Data) != "blob-a" {
		t.Fatalf("no usable copy of account-a: %+v %v %v", cred, found, err)
	}
	if m.AccountNames()["account-a"] != "Name A" {
		t.Fatal("the account's name did not come along")
	}

	// The same copy again writes nothing.
	path := filepath.Join(m.credStore, "account-a.json")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	res, err = m.ImportStoredCredential(context.Background(), a, "")
	if err != nil || !res.Unchanged {
		t.Fatalf("res=%+v err=%v, want unchanged", res, err)
	}
	if st, _ := os.Stat(path); !st.ModTime().Equal(old) {
		t.Fatal("an identical copy was written again (NAND wear)")
	}
}

// A speaker with no login at all plays with the first one it receives.
func TestImportStoredCredentialMakesTheFirstLoginActiveOnAnEmptySpeaker(t *testing.T) {
	m := usableCredManager(t)
	restarted := false
	m.runCancel = func() { restarted = true }
	a, _ := json.Marshal(storedCredential{Username: "account-a", Data: []byte("blob-a")})
	res, err := m.ImportStoredCredential(context.Background(), a, "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Active || !restarted {
		t.Fatalf("res=%+v restarted=%v, want the first login active and the engine restarted", res, restarted)
	}
	if cur, ok := m.readStateCredential(); !ok || cur.Username != "account-a" {
		t.Fatalf("state.json holds %+v", cur)
	}
	// A second account then only lands in the store.
	restarted = false
	b, _ := json.Marshal(storedCredential{Username: "account-b", Data: []byte("blob-b")})
	res, err = m.ImportStoredCredential(context.Background(), b, "")
	if err != nil || res.Active || restarted {
		t.Fatalf("res=%+v err=%v restarted=%v, want a stored copy only", res, err, restarted)
	}
	if cur, _ := m.readStateCredential(); cur.Username != "account-a" {
		t.Fatalf("the second login replaced the first: %+v", cur)
	}
}

// A login Spotify already rejected on this speaker is refused, and nothing is
// written.
func TestImportStoredCredentialRefusesARejectedLogin(t *testing.T) {
	m := usableCredManager(t)
	dead := storedCredential{Username: "account-a", Data: []byte("blob-a")}
	writeJSON(t, filepath.Join(m.configDir, rejectedCredentialFile), dead)
	blob, _ := json.Marshal(dead)
	if _, err := m.ImportStoredCredential(context.Background(), blob, ""); !errors.Is(err, errCredentialRejected) || !IsCredentialRejected(err) {
		t.Fatalf("err=%v, want the rejected-login refusal", err)
	}
	if exists(filepath.Join(m.credStore, "account-a.json")) || exists(filepath.Join(m.configDir, "state.json")) {
		t.Fatal("a rejected login was written")
	}
}

func TestImportStoredCredentialRefusesGarbage(t *testing.T) {
	m := usableCredManager(t)
	for _, in := range []string{"", "{}", `{"username":"x"}`, "not json"} {
		if _, err := m.ImportStoredCredential(context.Background(), []byte(in), ""); err == nil {
			t.Fatalf("%q was accepted", in)
		}
	}
}
