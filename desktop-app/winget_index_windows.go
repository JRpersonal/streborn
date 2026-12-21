//go:build windows

package main

// winget's file list of an archive package (see winget.go) is a SQLite file.
// Windows 10 and 11 ship SQLite as winsqlite3.dll in System32, so STR reads and
// writes the one value it needs through that DLL instead of carrying a SQLite
// library of its own. Every call goes through a prepared statement with bound
// values; nothing is spliced into SQL.

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modWinSQLite        = windows.NewLazySystemDLL("winsqlite3.dll")
	procSQLiteOpen      = modWinSQLite.NewProc("sqlite3_open_v2")
	procSQLiteClose     = modWinSQLite.NewProc("sqlite3_close")
	procSQLiteBusy      = modWinSQLite.NewProc("sqlite3_busy_timeout")
	procSQLitePrepare   = modWinSQLite.NewProc("sqlite3_prepare_v2")
	procSQLiteBindText  = modWinSQLite.NewProc("sqlite3_bind_text")
	procSQLiteStep      = modWinSQLite.NewProc("sqlite3_step")
	procSQLiteColumnInt = modWinSQLite.NewProc("sqlite3_column_int64")
	procSQLiteFinalize  = modWinSQLite.NewProc("sqlite3_finalize")
	procSQLiteChanges   = modWinSQLite.NewProc("sqlite3_changes")
	procSQLiteErrcode   = modWinSQLite.NewProc("sqlite3_extended_errcode")
)

const (
	sqliteOK            = 0
	sqliteRow           = 100
	sqliteDone          = 101
	sqliteOpenReadWrite = 0x2
	sqliteOpenCreate    = 0x4
	// sqliteTransient makes SQLite copy a bound value at once, so the Go
	// memory behind it only has to live for the bind call.
	sqliteTransient = ^uintptr(0)
)

// cString is s as a NUL-terminated UTF-8 buffer.
func cString(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// sqliteDB is an open winsqlite3 connection.
type sqliteDB uintptr

// openSQLite opens the database at path. create is for the tests only: winget's
// file list is never created by STR.
func openSQLite(path string, create bool) (sqliteDB, error) {
	if err := modWinSQLite.Load(); err != nil {
		return 0, fmt.Errorf("winsqlite3.dll: %w", err)
	}
	flags := uintptr(sqliteOpenReadWrite)
	if create {
		flags |= sqliteOpenCreate
	}
	p := cString(path)
	var db uintptr
	rc, _, _ := procSQLiteOpen.Call(uintptr(unsafe.Pointer(&p[0])), uintptr(unsafe.Pointer(&db)), flags, 0)
	if rc != sqliteOK {
		if db != 0 {
			_, _, _ = procSQLiteClose.Call(db)
		}
		return 0, fmt.Errorf("open %s: sqlite error %d", path, rc)
	}
	_, _, _ = procSQLiteBusy.Call(db, 3000)
	return sqliteDB(db), nil
}

func (db sqliteDB) close() { _, _, _ = procSQLiteClose.Call(uintptr(db)) }

// run prepares query, binds args as text (?1, ?2, ...) and steps it to the end.
// It returns the first column of the first row as an integer (0 without rows)
// and the number of rows an UPDATE changed.
func (db sqliteDB) run(query string, args ...string) (first int64, changes int64, err error) {
	q := cString(query)
	var stmt uintptr
	rc, _, _ := procSQLitePrepare.Call(uintptr(db), uintptr(unsafe.Pointer(&q[0])), ^uintptr(0), uintptr(unsafe.Pointer(&stmt)), 0)
	if rc != sqliteOK || stmt == 0 {
		code, _, _ := procSQLiteErrcode.Call(uintptr(db))
		return 0, 0, fmt.Errorf("prepare: sqlite error %d (%d)", rc, code)
	}
	defer func() { _, _, _ = procSQLiteFinalize.Call(stmt) }()
	for i, a := range args {
		b := cString(a)
		rc, _, _ = procSQLiteBindText.Call(stmt, uintptr(i+1), uintptr(unsafe.Pointer(&b[0])), uintptr(len(a)), sqliteTransient)
		if rc != sqliteOK {
			return 0, 0, fmt.Errorf("bind %d: sqlite error %d", i+1, rc)
		}
	}
	gotRow := false
	for {
		rc, _, _ = procSQLiteStep.Call(stmt)
		switch rc {
		case sqliteRow:
			if !gotRow {
				v, _, _ := procSQLiteColumnInt.Call(stmt, 0)
				first, gotRow = int64(v), true
			}
			continue
		case sqliteDone:
			n, _, _ := procSQLiteChanges.Call(uintptr(db))
			return first, int64(int32(n)), nil
		default:
			return 0, 0, fmt.Errorf("step: sqlite error %d", rc)
		}
	}
}

// sqliteWingetIndex is winget's file list at path.
type sqliteWingetIndex struct{ path string }

// openWingetIndex returns winget's file list for the package exe sits in, or
// nil when there is none: a package winget installed as a single portable exe
// keeps everything in its uninstall record.
func openWingetIndex(exe string) wingetIndex {
	p := wingetIndexPath(exe)
	if p == "" {
		return nil
	}
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	return sqliteWingetIndex{path: p}
}

func (x sqliteWingetIndex) FileMatches(path, sha string) (bool, error) {
	db, err := openSQLite(x.path, false)
	if err != nil {
		return false, err
	}
	defer db.close()
	// filepath is declared COLLATE NOCASE, as the file system compares.
	// filetype 1 is winget's PortableFileType::File; its symlinks (3) carry
	// no checksum.
	n, _, err := db.run(`SELECT count(*) FROM portable WHERE filepath = ?1 AND filetype = 1 AND lower(sha256) = lower(?2)`,
		path, sha)
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (x sqliteWingetIndex) SetFileSHA256(path, sha string) error {
	db, err := openSQLite(x.path, false)
	if err != nil {
		return err
	}
	defer db.close()
	_, changed, err := db.run(`UPDATE portable SET sha256 = ?1 WHERE filepath = ?2 AND filetype = 1`,
		sha, path)
	if err != nil {
		return err
	}
	if changed != 1 {
		return errors.New("the file is not listed")
	}
	return nil
}
