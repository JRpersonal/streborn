package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeAttr(t *testing.T, path, val string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(val+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNANDLayoutReadsMtdAndUbi(t *testing.T) {
	root := t.TempDir()
	proc, ubi := filepath.Join(root, "proc"), filepath.Join(root, "ubi")
	writeAttr(t, filepath.Join(proc, "mtd"), "dev:    size   erasesize  name\nmtd5: 02000000 00020000 \"persistent\"")
	writeAttr(t, filepath.Join(ubi, "ubi1", "total_eraseblocks"), "256")
	writeAttr(t, filepath.Join(ubi, "ubi1", "reserved_for_bad"), "20")
	writeAttr(t, filepath.Join(ubi, "ubi1", "bad_peb_count"), "0")
	writeAttr(t, filepath.Join(ubi, "ubi1_0", "name"), "persistent_volume")
	writeAttr(t, filepath.Join(ubi, "ubi1_0", "data_bytes"), "27361280")
	writeAttr(t, filepath.Join(ubi, "ubi2_0", "name"), "update_volume")
	if err := os.MkdirAll(filepath.Join(ubi, "ubi_ctrl"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := readNANDLayout(proc, ubi)
	if !strings.Contains(got["procMtd"].(string), "persistent") {
		t.Errorf("procMtd = %v", got["procMtd"])
	}
	if got["persistentVolumeBytes"] != int64(27361280) || got["persistentVolumeDevice"] != "ubi1" {
		t.Errorf("persistent volume = %v on %v", got["persistentVolumeBytes"], got["persistentVolumeDevice"])
	}
	devs := got["ubiDevices"].([]any)
	if len(devs) != 2 {
		t.Fatalf("want ubi1 and ubi2, got %d devices", len(devs))
	}
	d1 := devs[0].(map[string]any)
	if d1["device"] != "ubi1" || d1["reserved_for_bad"] != "20" || d1["total_eraseblocks"] != "256" {
		t.Errorf("ubi1 = %v", d1)
	}
	// Generic JSON types only, so the bundle's masking walker reaches every value.
	if _, err := json.Marshal(got); err != nil {
		t.Fatal(err)
	}
}

func TestNANDLayoutOffTheSpeaker(t *testing.T) {
	got := readNANDLayout(filepath.Join(t.TempDir(), "none"), filepath.Join(t.TempDir(), "none"))
	if got["procMtdError"] == nil || got["ubiError"] == nil {
		t.Errorf("missing files must be reported, got %v", got)
	}
}
