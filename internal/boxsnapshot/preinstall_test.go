package boxsnapshot

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

const preinstallPresetsBody = `<?xml version="1.0" encoding="UTF-8" ?>
<presets>
<preset id="1"><ContentItem source="DEEZER" type="tracklisturl" location="/playlist/1234" sourceAccount="user@example.com" isPresetable="true"><itemName>Flow</itemName></ContentItem></preset>
<preset id="2"><ContentItem source="DEEZER" type="tracklisturl" location="/radio/42" sourceAccount="user@example.com" isPresetable="true"><itemName>Jazz &amp; Soul</itemName></ContentItem></preset>
</presets>`

const preinstallSourcesBody = `<?xml version="1.0" encoding="UTF-8" ?>
<sources deviceID="AABBCCDDEEFF">
<sourceItem source="AUX" sourceAccount="AUX" status="READY" isLocal="true">AUX IN</sourceItem>
<sourceItem source="DEEZER" sourceAccount="user@example.com" status="READY" isLocal="false">user@example.com</sourceItem>
</sources>`

func writePreinstall(t *testing.T, dir string) (string, string) {
	t.Helper()
	pp := filepath.Join(dir, "preinstall-presets.xml")
	sp := filepath.Join(dir, "preinstall-sources.xml")
	if err := os.WriteFile(pp, []byte(preinstallPresetsBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sp, []byte(preinstallSourcesBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return pp, sp
}

func TestLoadPreinstall(t *testing.T) {
	dir := t.TempDir()
	pp, sp := writePreinstall(t, dir)
	pre, ok := LoadPreinstall(pp, sp)
	if !ok {
		t.Fatal("no preinstall loaded")
	}
	if len(pre.Presets) != 2 || pre.Presets[1].Name != "Jazz & Soul" || pre.Presets[0].Source != "DEEZER" {
		t.Fatalf("presets = %+v", pre.Presets)
	}
	if pre.DeviceID != "AABBCCDDEEFF" || len(pre.Sources) != 2 {
		t.Fatalf("sources = %q %+v", pre.DeviceID, pre.Sources)
	}
	if _, ok := LoadPreinstall(filepath.Join(dir, "missing.xml"), sp); ok {
		t.Fatal("a missing presets copy must not seed")
	}
	empty := filepath.Join(dir, "empty.xml")
	_ = os.WriteFile(empty, []byte("<presets />"), 0o644)
	if _, ok := LoadPreinstall(empty, sp); ok {
		t.Fatal("an empty presets copy must not seed")
	}
}

// The install's copy becomes the snapshot (and the Deezer source the reflect
// entry) when the agent has none, and never replaces an existing snapshot.
func TestSeedFromPreinstall(t *testing.T) {
	dir := t.TempDir()
	pp, sp := writePreinstall(t, dir)
	pre, _ := LoadPreinstall(pp, sp)
	snap := filepath.Join(dir, "box-snapshot.json")
	refl := filepath.Join(dir, "reflect-sources.json")

	SeedFromPreinstall(pre, snap, refl, slog.Default())
	got, err := Load(snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Presets) != 2 || len(got.LostPresets) != 2 || len(got.LostServices) != 1 || got.LostServices[0] != "DEEZER" {
		t.Fatalf("snapshot = %+v", got)
	}
	r := LoadReflect(refl)
	if len(r) != 1 || r[0].Source != "DEEZER" || r[0].Account != "user@example.com" {
		t.Fatalf("reflect = %+v", r)
	}

	// A second start changes nothing: no rewrite of either file.
	st1, _ := os.Stat(refl)
	SeedFromPreinstall(pre, snap, refl, slog.Default())
	st2, _ := os.Stat(refl)
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Fatal("reflect file rewritten although nothing was missing")
	}

	// An existing snapshot is never replaced.
	other := Preinstall{Presets: []Preset{{Slot: 6, Source: "AMAZON", Location: "x"}}}
	SeedFromPreinstall(other, snap, refl, slog.Default())
	got2, _ := Load(snap)
	if len(got2.Presets) != 2 || got2.Presets[0].Slot != 1 {
		t.Fatalf("snapshot replaced: %+v", got2)
	}
}
