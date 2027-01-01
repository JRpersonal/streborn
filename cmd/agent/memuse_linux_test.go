//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A file bound over another (STR's /etc/hosts) shows up as a mount of the
// same file system; it must count once.
func TestTmpfsUseCountsAFileSystemOnce(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "f")
	if err := os.WriteFile(f, make([]byte, 64<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := tmpfsUse([]string{dir, f, filepath.Join(dir, "gone")}); len(got) != 1 || got[0].Name != dir {
		t.Errorf("tmpfsUse = %v, want the directory once", got)
	}
	files := tmpfsFiles([]sizedName{{Name: dir}})
	if len(files) != 1 || files[0].Name != f || files[0].KB < 64 {
		t.Errorf("tmpfsFiles = %v, want %s with at least 64 KB", files, f)
	}
}
