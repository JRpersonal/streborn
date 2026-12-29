package main

import (
	"bytes"
	"debug/pe"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMarkRejectsOtherFiles(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("MZ"), bytes.Repeat([]byte{0xff}, 200), append([]byte("MZ"), make([]byte, 100)...)} {
		if mark(b) == nil {
			t.Errorf("mark accepted %d bytes that are no Windows program", len(b))
		}
	}
}

// A real program still parses and carries both flags, and nothing else changed.
func TestMarkARealProgram(t *testing.T) {
	dir := t.TempDir()
	src, exe := filepath.Join(dir, "main.go"), filepath.Join(dir, "x.exe")
	if err := os.WriteFile(src, []byte("package main\nfunc main(){}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", exe, src)
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	before, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(exe); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	f, err := pe.NewFile(bytes.NewReader(after))
	if err != nil {
		t.Fatal(err)
	}
	if want := uint16(removableRunFromSwap | netRunFromSwap); f.Characteristics&want != want {
		t.Errorf("characteristics %#x lack %#x", f.Characteristics, want)
	}
	diff := 0
	for i := range before {
		if before[i] != after[i] {
			diff++
		}
	}
	if len(before) != len(after) || diff != 1 {
		t.Errorf("%d bytes differ (sizes %d, %d), want 1", diff, len(before), len(after))
	}
}
