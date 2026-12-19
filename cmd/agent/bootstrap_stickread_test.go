package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// run.sh writes this mark right after its stick -> NAND sync (usb-stick/run.sh,
// STICK_READ_MARK). The reboot gate reads the stick's version off it.
func TestStickReadThisBootAt(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name, content string
		wantVer       string
	}{
		{"as run.sh writes it", "path=/media/sda2\nversion=v1.16.0+2026-12-10-2024\nuptime=68\n", "v1.16.0+2026-12-10-2024"},
		{"no version line", "path=/media/sda1\nuptime=40\n", ""},
		{"empty version", "path=/media/sda1\nversion=\n", ""},
		{"empty file", "", ""},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(dir, "mark"+string(rune('a'+i)))
			if err := os.WriteFile(p, []byte(c.content), 0o644); err != nil {
				t.Fatal(err)
			}
			v, read := stickReadThisBootAt(p)
			if !read || v != c.wantVer {
				t.Errorf("got (%q, %v), want (%q, true)", v, read, c.wantVer)
			}
		})
	}
	if v, read := stickReadThisBootAt(filepath.Join(dir, "absent")); read || v != "" {
		t.Errorf("missing mark: got (%q, %v), want (\"\", false)", v, read)
	}
}

// #2096: a v1.16.0 install stick left in a SoundTouch 10 on v1.20.2 put its
// own run.sh and rc.local onto the NAND, the agent wrote its copies back, and
// the reboot gate then logged an ERROR that the NAND write does not persist.
// With a stick read on this boot the gate now stands down with a WARN that
// names the stick, before it reaches the loop guard or a reboot.
func TestBootstrapRebootSkipsOnStickBoot(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, "streborn-stick-read")
	if err := os.WriteFile(mark, []byte("path=/media/sda2\nversion=v1.16.0+2026-12-10-2024\nuptime=68\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldMark, oldMode := stickReadMarkPath, wlanModePath
	stickReadMarkPath, wlanModePath = mark, filepath.Join(dir, "no-wlan-mode")
	t.Cleanup(func() { stickReadMarkPath, wlanModePath = oldMark, oldMode })

	var buf bytes.Buffer
	maybeRebootAfterBootstrapSync(slog.New(slog.NewTextHandler(&buf, nil)))
	out := buf.String()
	if !strings.Contains(out, "bootstrap reboot: skipped, this boot read a stick") ||
		!strings.Contains(out, "stickVersion=v1.16.0+2026-12-10-2024") {
		t.Errorf("no stick skip logged:\n%s", out)
	}
	for _, bad := range []string{"level=ERROR", "NAND write is not persisting", "rebooting once"} {
		if strings.Contains(out, bad) {
			t.Errorf("log carries %q on a stick boot:\n%s", bad, out)
		}
	}
}
