package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// --- The donate card's look ---
//
// Five taps on the coffee cup in the donate card fold it into a lone small cup,
// one tap on that cup brings the card back (frontend/src/donatecup.js).
// Whoever folds it expects it to stay folded,
// also after an update, a reinstall or a WebView profile that lost its
// localStorage, so the look lives here as well, in a small JSON file beside
// app-state.json in the OS user-config dir. app-state.json itself holds only
// booleans (readAppFlags decodes into map[string]bool), so a string value goes
// into a file of its own: ui-prefs.json, an object of named preferences that
// keeps keys it does not know.

const prefDonateCard = "donateCard"

// donateCardLooks are the two looks.
var donateCardLooks = map[string]bool{"card": true, "cup": true}

// legacyDonateCardLook is the quiet line an earlier build (v1.20.x) had
// between the card and the cup. A card folded that far stays folded: it is
// read as the cup.
const legacyDonateCardLook = "line"

var uiPrefsMu sync.Mutex

// uiPrefsPathFn is a seam for tests.
var uiPrefsPathFn = func() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ST Reborn", "ui-prefs.json"), nil
}

func readUIPrefs() map[string]any {
	m := map[string]any{}
	path, err := uiPrefsPathFn()
	if err != nil {
		return m
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return m
	}
	if json.Unmarshal(b, &m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// GetDonateCard returns the donate card's stored look: "card" or "cup" (a
// stored "line" from an earlier build reads as "cup"). It returns "" when none
// was ever stored (or the file is unreadable),
// so the frontend can tell "never chosen" from "chosen the full card" and fall
// back to its localStorage copy.
func (a *App) GetDonateCard() string {
	uiPrefsMu.Lock()
	defer uiPrefsMu.Unlock()
	s, _ := readUIPrefs()[prefDonateCard].(string)
	if s == legacyDonateCardLook {
		return "cup"
	}
	if !donateCardLooks[s] {
		return ""
	}
	return s
}

// SetDonateCard stores the donate card's look. Anything but "card" or "cup"
// is refused. Atomic (temp file + rename); the frontend treats an error
// as non-fatal and keeps its localStorage copy.
func (a *App) SetDonateCard(look string) error {
	if !donateCardLooks[look] {
		return errors.New("unknown donate card look")
	}
	uiPrefsMu.Lock()
	defer uiPrefsMu.Unlock()
	return setUIPrefLocked(prefDonateCard, look)
}

// setUIPrefLocked stores one value in ui-prefs.json, keeping every other key.
// The caller holds uiPrefsMu. Atomic (temp file + rename).
func setUIPrefLocked(key string, val any) error {
	path, err := uiPrefsPathFn()
	if err != nil {
		return err
	}
	m := readUIPrefs()
	if m[key] == val {
		return nil
	}
	m[key] = val
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
