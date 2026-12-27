//go:build !windows

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// isConsole reports whether f is a terminal: a character device other than
// the null device.
func isConsole(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(fi, null)
}

// redirectStderrTo points the process's stderr (fd 2) at f so the Go
// runtime's crash traceback, which it writes to fd 2 on an unrecovered
// panic or a fatal runtime error, lands in the log file. Best-effort;
// see newFileLogger for why this is only done in production builds.
func redirectStderrTo(f *os.File) {
	if f == nil {
		return
	}
	if err := unix.Dup2(int(f.Fd()), int(os.Stderr.Fd())); err == nil {
		os.Stderr = f
	}
}
