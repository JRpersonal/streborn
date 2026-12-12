package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Discussion #2488: a household that uses its folder keys as playlists wants
// every press to start at track 1, as before v1.15.0. A per-speaker switch,
// off by default, so the folder continuing where it stopped (#1745) stays
// what everybody else gets.

// fromTopServer is placeServer with the switch's flag file in the test's own
// directory, set to on.
func fromTopServer(t *testing.T, on bool) *Server {
	t.Helper()
	s := placeServer(t)
	s.folderKeysFromTopPath = filepath.Join(t.TempDir(), "folder-keys-from-top")
	if on {
		setFromTop(t, s, true)
	}
	return s
}

func setFromTop(t *testing.T, s *Server, on bool) {
	t.Helper()
	body := `{"enabled":false}`
	if on {
		body = `{"enabled":true}`
	}
	if w := postLAN(s.handleFolderKeysFromTop, "/api/box/folder-keys-from-top", body); w.Code != http.StatusOK {
		t.Fatalf("POST answered %d: %s", w.Code, w.Body.String())
	}
}

func getFromTop(t *testing.T, s *Server) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/box/folder-keys-from-top", nil)
	r.RemoteAddr = "192.168.1.20:5555"
	s.handleFolderKeysFromTop(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET answered %d", w.Code)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFolderKeysFromTopSettingIsOffByDefaultAndPersists(t *testing.T) {
	s := boxSettingsServer(t)
	s.folderKeysFromTopPath = filepath.Join(t.TempDir(), "nv", "folder-keys-from-top")
	if got := getFromTop(t, s); got["supported"] != true || got["enabled"] != false {
		t.Fatalf("a fresh speaker answered %v, want supported and off", got)
	}
	setFromTop(t, s, true)
	if got := getFromTop(t, s); got["enabled"] != true {
		t.Fatalf("after switching on the speaker answered %v", got)
	}
	if !readBoolFlag(s.folderKeysFromTopPath, false) {
		t.Fatal("the switch is not on NAND")
	}
	setFromTop(t, s, false)
	if got := getFromTop(t, s); got["enabled"] != false {
		t.Fatalf("after switching off the speaker answered %v", got)
	}
}

func TestFolderKeysFromTopSettingRefusesABrokenBodyAndForeignCallers(t *testing.T) {
	s := boxSettingsServer(t)
	s.folderKeysFromTopPath = filepath.Join(t.TempDir(), "folder-keys-from-top")
	for _, body := range []string{``, `{`, `{}`, `{"enabled":"yes"}`} {
		if w := postLAN(s.handleFolderKeysFromTop, "/api/box/folder-keys-from-top", body); w.Code != http.StatusBadRequest {
			t.Errorf("body %q answered %d, want 400", body, w.Code)
		}
	}
	if s.folderKeysFromTop() {
		t.Fatal("a refused body switched the setting on")
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/box/folder-keys-from-top", strings.NewReader(`{"enabled":true}`))
	r.RemoteAddr = "203.0.113.9:5555"
	s.handleFolderKeysFromTop(w, r)
	if w.Code == http.StatusOK || s.folderKeysFromTop() {
		t.Fatalf("a caller from outside the LAN switched it (%d)", w.Code)
	}
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodDelete, "/api/box/folder-keys-from-top", nil)
	r.RemoteAddr = "192.168.1.20:5555"
	s.handleFolderKeysFromTop(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE answered %d, want 405", w.Code)
	}
}

// Every way a key is pressed starts at track 1 with the switch on, and
// continues where it stopped with it off: the speaker's key, a second-row
// key (the double press reaches the agent as key 7 to 12), and the app or
// phone page (playSlot).
func TestFolderKeyStartsAtTrackOneWhenTheSettingIsOn(t *testing.T) {
	press := map[string]func(t *testing.T, s *Server, slot int){
		"speaker key": pressKey,
		"app or phone page": func(t *testing.T, s *Server, slot int) {
			t.Helper()
			if _, ref := s.playSlot(context.Background(), slot); ref != nil {
				t.Fatalf("the key was refused: %+v", ref)
			}
		},
	}
	for name, do := range press {
		for _, slot := range []int{5, 11} {
			for _, on := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/key %d/setting on=%v", name, slot, on), func(t *testing.T) {
					s := fromTopServer(t, on)
					seedFolderKey(t, s, slot, "Playlist", resumeTracks(8))
					do(t, s, slot)
					skipTracks(t, s, 3)
					s.stopQueue("a preset that is not a queue was recalled")

					do(t, s, slot)
					want := "Song 3"
					if on {
						want = "Song 0"
					}
					if got := queueTitle(s); got != want {
						t.Fatalf("the press played %q, want %q", got, want)
					}
				})
			}
		}
	}
}

// With shuffle the key starts on a random track in a fresh order, as before
// v1.15.0, instead of the shuffled order it stopped in.
func TestShuffledFolderKeyStartsAFreshOrderWhenTheSettingIsOn(t *testing.T) {
	s := fromTopServer(t, true)
	key := seedFolderKey(t, s, 5, "All music", resumeTracks(30))
	key.Shuffle, key.RepeatMode = true, "all"
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	pressKey(t, s, 5)
	skipTracks(t, s, 4)
	if st := s.queue.save(); !st.shuffle || st.pos != 4 {
		t.Fatalf("shuffle=%v pos=%d, want a shuffled folder four tracks on", st.shuffle, st.pos)
	}
	s.stopQueue("a preset that is not a queue was recalled")

	pressKey(t, s, 5)
	after := s.queue.save()
	if !after.shuffle || after.repeat != repeatAll {
		t.Fatalf("shuffle=%v repeat=%s, want the key's shuffle and repeat all", after.shuffle, after.repeat)
	}
	if after.pos != 0 {
		t.Fatalf("the key came back at pos %d, want the start of a fresh shuffled order", after.pos)
	}
}

// Switching the setting off again continues where the key's folder last
// stopped: the places are kept while it is on.
func TestFolderKeyContinuesAgainOnceTheSettingIsOff(t *testing.T) {
	s := fromTopServer(t, true)
	seedFolderKey(t, s, 5, "Audiobook", resumeTracks(8))
	pressKey(t, s, 5)
	skipTracks(t, s, 5)
	s.stopQueue("a preset that is not a queue was recalled")

	setFromTop(t, s, false)
	pressKey(t, s, 5)
	if got := queueTitle(s); got != "Song 5" {
		t.Fatalf("the key played %q, want the track it last stopped on (Song 5)", got)
	}
}

// "Play folder" in the Library starts at track 1 in both modes, also for a
// folder a key holds and that keeps a place.
func TestPlayFolderStartsAtTrackOneInBothModes(t *testing.T) {
	for _, on := range []bool{false, true} {
		s := fromTopServer(t, on)
		items := resumeTracks(8)
		seedFolderKey(t, s, 5, "Album", items)
		pressKey(t, s, 5)
		skipTracks(t, s, 3)
		s.stopQueue("a preset that is not a queue was recalled")
		if _, ok := s.folderPlaceOf(5); !ok {
			t.Fatal("the key kept no place")
		}

		req := queueStartRequest{Card: queueCard{Key: "queue:uuid:server-1:album-1", Name: "Album"}}
		off, rep := false, "off"
		req.Shuffle, req.Repeat = &off, &rep
		for _, it := range items {
			req.Items = append(req.Items, queueStartItem{URL: it.URL, Title: it.Title, Mime: it.Mime, DurationSec: int(it.Duration / time.Second)})
		}
		body, _ := json.Marshal(req)
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/queue", strings.NewReader(string(body)))
		r.RemoteAddr = "192.168.1.20:5555"
		s.handleQueue(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("setting on=%v: Play folder answered %d: %s", on, w.Code, w.Body.String())
		}
		if got := queueTitle(s); got != "Song 0" {
			t.Fatalf("setting on=%v: Play folder played %q, want the first track", on, got)
		}
	}
}
