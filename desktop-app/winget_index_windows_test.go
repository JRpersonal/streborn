//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSQLiteWingetIndex runs the file list code against a database with the
// schema winget 1.x writes (PortableIndex, checked against a real archive
// install on 2026-12-21), through the system's winsqlite3.dll.
func TestSQLiteWingetIndex(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe")
	exe := filepath.Join(dir, "streborn.exe")
	ctl := filepath.Join(dir, "strctl.exe")
	link := `C:\Users\someone\AppData\Local\Microsoft\WinGet\Links\streborn.exe`
	old := strings.Repeat("ab", 32)
	ctlSum := strings.Repeat("cd", 32)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := openSQLite(wingetIndexPath(exe), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		sql  string
		args []string
	}{
		{`CREATE TABLE [metadata]([name] TEXT PRIMARY KEY NOT NULL, [value] TEXT NOT NULL) WITHOUT ROWID`, nil},
		{`CREATE TABLE [portable]([filepath] TEXT NOT NULL UNIQUE COLLATE NOCASE, [filetype] INT64 NOT NULL, [sha256] BLOB, [symlinktarget] TEXT)`, nil},
		{`INSERT INTO portable VALUES (?1, 1, ?2, '')`, []string{exe, old}},
		{`INSERT INTO portable VALUES (?1, 1, ?2, '')`, []string{ctl, ctlSum}},
		{`INSERT INTO portable VALUES (?1, 3, '', ?2)`, []string{link, exe}},
	} {
		if _, _, err := db.run(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	db.close()

	idx := openWingetIndex(exe)
	if idx == nil {
		t.Fatal("the file list next to the exe was not found")
	}
	if ok, err := idx.FileMatches(exe, strings.ToUpper(old)); err != nil || !ok {
		t.Fatalf("FileMatches(old) = %v, %v", ok, err)
	}
	sum := strings.Repeat("01", 32)
	if ok, _ := idx.FileMatches(exe, sum); ok {
		t.Fatal("a checksum the list does not hold matched")
	}
	// The path as the app may spell it: other case, same file.
	if err := idx.SetFileSHA256(strings.ToUpper(exe), sum); err != nil {
		t.Fatal(err)
	}
	if ok, err := idx.FileMatches(exe, sum); err != nil || !ok {
		t.Fatalf("after the update: %v, %v", ok, err)
	}
	if ok, _ := idx.FileMatches(ctl, ctlSum); !ok {
		t.Error("strctl's checksum changed with the app's")
	}
	if err := idx.SetFileSHA256(filepath.Join(dir, "other.exe"), sum); err == nil {
		t.Error("a file the list does not hold was accepted")
	}
	if err := idx.SetFileSHA256(link, sum); err == nil {
		t.Error("the command link got a checksum")
	}
	if openWingetIndex(filepath.Join(t.TempDir(), "JRpersonal.STReborn_x", "streborn.exe")) != nil {
		t.Error("a package folder without a file list reported one")
	}
}
