package main

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxsnapshot"
	"github.com/JRpersonal/streborn/internal/webui"
)

func testForeignStore(t *testing.T) *foreignPresetStore {
	t.Helper()
	return newForeignPresetStore(filepath.Join(t.TempDir(), "foreign-presets.json"), slog.Default())
}

// The classifier must keep everything STR writes OUT of the preservation:
// the strict UPnP proxy form, the relative native form the box echoes back,
// and the absolute orion form - and keep real foreign presets IN.
func TestIsForeignBoxPreset(t *testing.T) {
	cases := []struct {
		loc     string
		foreign bool
	}{
		{"http://127.0.0.1:8888/stream/3", false},
		{"http://127.0.0.1:8888/spotify/stream-2.ogg", false},
		{"/station?data=eyJuYW1lIjoi", false},
		// The exact native form STR writes for its own key (#882): still not
		// foreign now that isOwnBoxPresetLocation decodes it.
		{webui.OrionStationLocation("http://127.0.0.1:8888/stream/3", "WDCB Jazz", ""), false},
		{"/core02/svc-bmx-adapter-orion/prod/orion/station?data=abc", false},
		{"https://content.api.bose.io/core02/svc-bmx-adapter-orion/prod/orion/station?data=abc", false},
		{"https://api.deezer.com/user/me/flow", true},
		{"/v1/playback/station/s10464", true},
		{"0$1$13$75$1429$1430", true},
		{"", false},
	}
	for _, c := range cases {
		if got := isForeignBoxPreset(c.loc); got != c.foreign {
			t.Errorf("isForeignBoxPreset(%q) = %v, want %v", c.loc, got, c.foreign)
		}
	}
}

// A box report updates the foreign set: STR-written slots are ignored, foreign
// ones are kept, and a held slot is dropped only when a report ASSIGNS it to
// something else. Reports that do not mention a held slot - the empty
// firmware-wipe shape and the partial lists the box emits while rebuilding its
// store around a reboot - must not erase anything.
func TestForeignStoreNoteBoxList(t *testing.T) {
	s := testForeignStore(t)
	s.NoteBoxList([]webui.BoxPreset{
		{Slot: 1, Source: "LOCAL_INTERNET_RADIO", Type: "stationurl", Location: "/station?data=x", Name: "France Inter"},
		{Slot: 3, Source: "DEEZER", Type: "tracklistRadio", Location: "https://api.deezer.com/user/me/flow", SourceAccount: "user@example.com", Name: "Flux"},
		{Slot: 4, Source: "UPNP", Type: "audio", Location: "http://127.0.0.1:8888/stream/4", Name: "Europe 2"},
	})
	if got := s.MargePresets(nil); len(got) != 1 || got[0].ID != 3 || got[0].Source != "DEEZER" {
		t.Fatalf("expected exactly the Deezer slot preserved, got %+v", got)
	}

	// Empty report (firmware wipe): nothing may be erased.
	s.NoteBoxList(nil)
	if got := s.MargePresets(nil); len(got) != 1 {
		t.Fatalf("empty report erased the preservation, got %+v", got)
	}

	// Partial non-empty report that does not mention slot 3 (the boot-window
	// shape from the 2026-08-24 field bundle): the held slot must survive.
	s.NoteBoxList([]webui.BoxPreset{
		{Slot: 1, Source: "LOCAL_INTERNET_RADIO", Type: "stationurl", Location: "/station?data=x", Name: "France Inter"},
		{Slot: 4, Source: "UPNP", Type: "audio", Location: "http://127.0.0.1:8888/stream/4", Name: "Europe 2"},
	})
	if got := s.MargePresets(nil); len(got) != 1 || got[0].ID != 3 {
		t.Fatalf("partial report erased the held slot, got %+v", got)
	}

	// A report assigning slot 3 to something else: the user overwrote it, so
	// it goes.
	s.NoteBoxList([]webui.BoxPreset{
		{Slot: 3, Source: "UPNP", Type: "audio", Location: "http://127.0.0.1:8888/stream/3", Name: "Now STR"},
	})
	if got := s.MargePresets(nil); len(got) != 0 {
		t.Fatalf("overwritten slot survived, got %+v", got)
	}
}

// The store persists across restarts (that is its whole point: the wipe this
// guards against happens at the first re-onboarding after an agent start).
func TestForeignStorePersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foreign-presets.json")
	s := newForeignPresetStore(path, slog.Default())
	s.NoteBoxList([]webui.BoxPreset{
		{Slot: 5, Source: "STORED_MUSIC", Location: "0$1$13$75", SourceAccount: "aa/0", Name: "Random Access Memories"},
	})
	s2 := newForeignPresetStore(path, slog.Default())
	got := s2.MargePresets(nil)
	if len(got) != 1 || got[0].ID != 5 || got[0].Source != "STORED_MUSIC" {
		t.Fatalf("persisted store did not reload, got %+v", got)
	}
}

// Serve-time rules: STR-store slots win (taken map), and values are escaped
// for the verbatim text/template (a name with '&' must not break the box's
// preset parse).
func TestForeignStoreMargePresets(t *testing.T) {
	s := testForeignStore(t)
	s.NoteBoxList([]webui.BoxPreset{
		{Slot: 2, Source: "DEEZER", Location: "https://api.deezer.com/x?a=1&b=2", Name: "Pop & Rock"},
		{Slot: 6, Source: "TUNEIN", Location: "/v1/playback/station/s1", Name: "Radio"},
	})
	got := s.MargePresets(map[int]bool{6: true})
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("taken slot not skipped, got %+v", got)
	}
	if got[0].ItemName != "Pop &amp; Rock" || got[0].Location != "https://api.deezer.com/x?a=1&amp;b=2" {
		t.Fatalf("values not escaped for the marge template: %+v", got[0])
	}
}

// #2124: the install's pre-STR copy seeds the preservation once, so marge's
// first answer already carries the speaker's Deezer keys; a store that was
// ever persisted is not seeded again.
func TestForeignStoreSeedFromPreinstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foreign-presets.json")
	s := newForeignPresetStore(path, slog.Default())
	pre := []boxsnapshot.Preset{
		{Slot: 1, Source: "DEEZER", Type: "tracklisturl", Location: "/playlist/1234", SourceAccount: "user@example.com", Name: "Flow"},
		{Slot: 2, Source: "UPNP", Type: "audio", Location: "http://127.0.0.1:8888/stream/2", Name: "STR's own"},
		{Slot: 9, Source: "DEEZER", Location: "/playlist/9", Name: "not a box slot"},
	}
	if n := s.SeedFromPreinstall(pre); n != 1 {
		t.Fatalf("seeded %d, want 1", n)
	}
	mp := s.MargePresets(nil)
	if len(mp) != 1 || mp[0].ID != 1 || mp[0].Source != "DEEZER" {
		t.Fatalf("marge presets = %+v", mp)
	}
	// Persisted, so a restart loads it and does not seed again.
	s2 := newForeignPresetStore(path, slog.Default())
	if n := s2.SeedFromPreinstall([]boxsnapshot.Preset{{Slot: 4, Source: "DEEZER", Location: "/radio/4"}}); n != 0 {
		t.Fatalf("a persisted store was seeded again (%d)", n)
	}
	if mp := s2.MargePresets(nil); len(mp) != 1 || mp[0].ID != 1 {
		t.Fatalf("after restart = %+v", mp)
	}
}
