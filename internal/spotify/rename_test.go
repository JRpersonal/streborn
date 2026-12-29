package spotify

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Ideas #2894: a renamed speaker kept its old name in the Spotify app.
func TestTheSpotifyEntryFollowsARename(t *testing.T) {
	m := stereoTestManager(t)
	if err := os.MkdirAll(m.configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	restarts := 0
	m.runCancel = func() { restarts++ }

	m.applyRename()
	m.NoteBoxName("")
	m.NoteBoxName("ST Reborn")
	m.applyRename()
	if restarts != 0 {
		t.Fatal("nothing was renamed, the engine must keep running")
	}

	// While music plays the name waits.
	m.sink = &bytes.Buffer{}
	m.NoteBoxName("ST10")
	m.applyRename()
	if restarts != 0 || m.DeviceName() != "ST Reborn (STR)" {
		t.Fatalf("renamed mid-track: %d restarts, %q", restarts, m.DeviceName())
	}

	m.sink = nil
	m.applyRename()
	m.applyRename()
	if restarts != 1 || m.DeviceName() != "ST10 (STR)" {
		t.Fatalf("%d restarts, %q, want one and the new name", restarts, m.DeviceName())
	}
	cfg, err := os.ReadFile(filepath.Join(m.configDir, "config.yml"))
	if err != nil || !strings.Contains(string(cfg), "ST10 (STR)") {
		t.Fatalf("config.yml does not carry the new name: %v\n%s", err, cfg)
	}

	// Renamed there and back before the tick: nothing to do.
	m.NoteBoxName("Kitchen")
	m.NoteBoxName("ST10")
	m.applyRename()
	// A pair is advertised under its own name, so no restart either.
	m.SetStereoFn(func() (StereoRole, string) { return StereoMaster, "Pair" })
	m.NoteBoxName("Left")
	m.applyRename()
	if restarts != 1 {
		t.Fatalf("%d restarts, want still one", restarts)
	}
}
