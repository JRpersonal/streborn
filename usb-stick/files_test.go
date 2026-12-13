package usbstick

import (
	"bytes"
	"io/fs"
	"sort"
	"testing"
)

// BootFiles is the agent's narrow view of the stick set: exactly the two boot
// files, byte-identical to the same names in the full set the desktop app
// writes. A drift would make the agent re-sync a different run.sh than the
// one an install put on the NAND.
func TestBootFilesMatchFullSet(t *testing.T) {
	entries, err := fs.ReadDir(BootFiles(), ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if want := []string{"rc.local", "run.sh"}; len(names) != len(want) || names[0] != want[0] || names[1] != want[1] {
		t.Fatalf("BootFiles holds %v, want %v", names, want)
	}
	for _, name := range names {
		narrow, err := fs.ReadFile(BootFiles(), name)
		if err != nil {
			t.Fatal(err)
		}
		full, err := Read(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(narrow) == 0 || !bytes.Equal(narrow, full) {
			t.Fatalf("%s: BootFiles copy (%d bytes) differs from the full set (%d bytes)", name, len(narrow), len(full))
		}
	}
}

// The full set must still carry everything the desktop app writes to a stick.
func TestFullSetStillComplete(t *testing.T) {
	for _, name := range []string{"run.sh", "rc.local", "install.sh", "str-shim.so", "version.txt", "presets.json"} {
		if _, err := Read(name); err != nil {
			t.Errorf("full set lost %s: %v", name, err)
		}
	}
}
