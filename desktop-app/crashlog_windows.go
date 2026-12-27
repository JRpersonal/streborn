//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// isConsole reports whether f is a console window. NUL is a character device
// as well, but has no console mode.
func isConsole(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}

// redirectStderrTo points the process's stderr handle at f so the Go
// runtime's crash traceback, which it writes to stderr on an unrecovered
// panic or a fatal runtime error, lands in the log file. Best-effort;
// see newFileLogger for why this is only done in production builds.
func redirectStderrTo(f *os.File) {
	if f == nil {
		return
	}
	if err := windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd())); err == nil {
		os.Stderr = f
	}
}
