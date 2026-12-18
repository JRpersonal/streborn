package spotify

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// seedRefusedAccount lays out what an older engine's refusal of user's login
// left on a speaker: the login was the active one, Spotify refused it, and the
// supervisor set it aside (credreject.go): rejected-credential.json holds it
// and the account copy is renamed to <user>.json.rejected. other stays a
// usable copy and the active login.
func seedRefusedAccount(t *testing.T, m *Manager, user, other string) storedCredential {
	t.Helper()
	refused := storedCredential{Username: user, Data: []byte("blob-" + user)}
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here", "credentials": refused})
	writeJSON(t, filepath.Join(m.credStore, user+".json"), refused)
	writeJSON(t, filepath.Join(m.credStore, other+".json"), storedCredential{Username: other, Data: []byte("blob-" + other)})
	if moved, err := m.quarantineRejectedCredential(); err != nil || !moved {
		t.Fatalf("quarantine: moved=%v err=%v", moved, err)
	}
	if !exists(filepath.Join(m.credStore, user+".json"+setAsideCopySuffix)) {
		t.Fatal("precondition: the refusal did not set the account copy aside")
	}
	// The engine comes back on the other account.
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here", "credentials": storedCredential{Username: other, Data: []byte("blob-" + other)}})
	return refused
}

// Discussion #1077, 2026-12-18: a household member's login was stored on two
// speakers, an older engine's refusal set it aside, and the first refusal wipe
// forgot the refusal but left the copy aside. Every key of that account then
// found no copy and played with the logged-in account instead. The restore
// brings the copy back once, so the key switches to its own account again.
func TestSetAsideCopyLeftByTheFirstWipeComesBack(t *testing.T) {
	m, root := resetManager(t)
	refused := seedRefusedAccount(t, m, "grace", "owner")
	// The first wipe (v1.16.0) as it ran on the speaker: refusal records
	// forgotten, rejected-credential.json renamed aside, the copy left aside.
	if !m.resetRefusalsV1() {
		t.Fatal("the first wipe did not run")
	}
	if _, found, _ := m.readAccountCredential("grace"); found {
		t.Fatal("precondition: the account still had a copy after the first wipe")
	}
	if !m.hasSetAsideCopy("grace") {
		t.Fatal("the set-aside copy is not reported for the log line")
	}

	if !m.ResetStaleRefusalsOnce() {
		t.Fatal("the restore did not run on the first start with it")
	}
	cred, found, err := m.readAccountCredential("grace")
	if !found || err != nil {
		t.Fatalf("the account's copy did not come back: found=%v err=%v", found, err)
	}
	if !bytes.Equal(cred.Data, refused.Data) {
		t.Fatalf("restored copy = %q, want the set-aside login", cred.Data)
	}
	if exists(filepath.Join(m.credStore, "grace.json"+setAsideCopySuffix)) {
		t.Error("the set-aside name is still there beside the restored copy")
	}
	if got := m.storedAccounts(); len(got) != 2 || got[0] != "grace" || got[1] != "owner" {
		t.Errorf("stored accounts = %v, want grace and owner", got)
	}
	if !exists(filepath.Join(root, setAsideCopiesResetMarker)) {
		t.Fatal("no marker beside the engine's directories")
	}

	// A refusal recorded after the restore is real: the next start leaves the
	// copy it sets aside where it is.
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"credentials": refused})
	if moved, err := m.quarantineRejectedCredential(); err != nil || !moved {
		t.Fatalf("second quarantine: moved=%v err=%v", moved, err)
	}
	again := New(m.binPath, m.configDir, "", nil, m.logger)
	if again.ResetStaleRefusalsOnce() {
		t.Fatal("the restore ran a second time")
	}
	if !exists(filepath.Join(m.credStore, "grace.json"+setAsideCopySuffix)) {
		t.Error("a copy set aside after the restore was brought back on the next start")
	}
}

// The login Spotify refuses NOW (rejected-credential.json, written by the fixed
// engine and shown in the apps as blocked) stays aside: only a new tap of that
// account ends that refusal.
func TestSetAsideCopyOfTheStandingRefusalStaysAside(t *testing.T) {
	m, _ := resetManager(t)
	seedRefusedAccount(t, m, "grace", "owner")
	// No first wipe: rejected-credential.json still names this very login.
	restored, kept, err := m.restoreSetAsideCopies()
	if err != nil {
		t.Fatal(err)
	}
	if restored != 0 || kept != 1 {
		t.Fatalf("restored=%d kept=%d, want 0 and 1", restored, kept)
	}
	if _, found, _ := m.readAccountCredential("grace"); found {
		t.Error("the login Spotify refuses now was put back")
	}
}

// An account that tapped the speaker again since has a newer copy: the newer
// login wins and the old one stays aside.
func TestSetAsideCopyNeverOverwritesANewerLogin(t *testing.T) {
	m, _ := resetManager(t)
	seedRefusedAccount(t, m, "grace", "owner")
	if !m.resetRefusalsV1() {
		t.Fatal("the first wipe did not run")
	}
	newer := storedCredential{Username: "grace", Data: []byte("newer-tap")}
	writeJSON(t, filepath.Join(m.credStore, "grace.json"), newer)

	restored, kept, err := m.restoreSetAsideCopies()
	if err != nil {
		t.Fatal(err)
	}
	if restored != 0 || kept != 1 {
		t.Fatalf("restored=%d kept=%d, want 0 and 1", restored, kept)
	}
	cred, found, _ := m.readAccountCredential("grace")
	if !found || string(cred.Data) != "newer-tap" {
		t.Fatalf("the newer login was replaced: %q", cred.Data)
	}
}

// A set-aside file whose login belongs to another account than its name says
// would be read back under the wrong account: it stays aside.
func TestSetAsideCopyUnderAnotherAccountsNameStaysAside(t *testing.T) {
	m, _ := resetManager(t)
	writeJSON(t, filepath.Join(m.credStore, "grace.json"+setAsideCopySuffix), storedCredential{Username: "owner", Data: []byte("blob")})
	restored, kept, err := m.restoreSetAsideCopies()
	if err != nil {
		t.Fatal(err)
	}
	if restored != 0 || kept != 1 || exists(filepath.Join(m.credStore, "grace.json")) {
		t.Fatalf("restored=%d kept=%d, the mismatched copy must stay aside", restored, kept)
	}
}

// A speaker that never set a copy aside gets the marker and nothing else.
func TestSetAsideRestoreOnACleanSpeakerOnlyLeavesTheMarker(t *testing.T) {
	m, root := resetManager(t)
	if !m.restoreSetAsideCopiesV3() {
		t.Fatal("the restore did not run")
	}
	if !exists(filepath.Join(root, setAsideCopiesResetMarker)) {
		t.Fatal("no marker")
	}
	if entries, err := os.ReadDir(m.credStore); err == nil && len(entries) > 0 {
		t.Fatalf("the restore wrote into an empty store: %v", entries)
	}
	if m.restoreSetAsideCopiesV3() {
		t.Fatal("the restore ran twice")
	}
}

// The engine names one account while state.json holds another's login (an
// account switch has just written the next login): nothing is filed under the
// named account, or a key of it would switch to the other account.
func TestCaptureRefusesALoginOfAnotherAccount(t *testing.T) {
	m, _ := resetManager(t)
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"credentials": storedCredential{Username: "owner", Data: []byte("blob-owner")}})
	if err := m.captureCredential("grace"); err == nil {
		t.Fatal("another account's login was filed under the named account")
	}
	if exists(filepath.Join(m.credStore, "grace.json")) {
		t.Fatal("a copy was written under the wrong account")
	}
	if got := captureFailReason(errCaptureOtherAccount); got == "" || got == captureFailReason(nil) {
		t.Errorf("no own reason for the mismatch: %q", got)
	}
	if err := m.captureCredential("owner"); err != nil {
		t.Fatalf("the matching account could not be captured: %v", err)
	}
}
