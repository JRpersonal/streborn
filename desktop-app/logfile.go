// File-based logger for the desktop app. Production Wails builds
// discard stderr, so without a file the user has nothing to attach
// to bug reports. This writes a single rolling file under the OS
// user-local app-data dir, capped at a small size so it never grows
// unbounded.

package main

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

const (
	maxLogFileBytes = 2 * 1024 * 1024 // 2 MB before truncate
	logFileName     = "str.log"
	logDirName      = "STReborn"
)

// LogFilePath returns the absolute path where the app log lives.
// %LOCALAPPDATA%\STReborn\str.log on Windows, $HOME/Library/Application
// Support/STReborn/str.log on macOS, $XDG_DATA_HOME (or
// ~/.local/share)/STReborn/str.log on Linux.
func LogFilePath() string {
	var base string
	switch runtime.GOOS {
	case "windows":
		base = os.Getenv("LOCALAPPDATA")
		if base == "" {
			base, _ = os.UserCacheDir()
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, "Library", "Application Support")
		}
	default:
		if v := os.Getenv("XDG_DATA_HOME"); v != "" {
			base = v
		} else if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, ".local", "share")
		}
	}
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, logDirName, logFileName)
}

// logGenerations is how many previous sessions are kept beside the live log.
//
// It used to be one, and one is not enough for the situation these logs exist
// for. Somebody whose update looks stuck restarts the app, which is the
// reasonable thing to do and also what destroys the evidence: the run that
// went wrong becomes .1, the next restart overwrites it, and by the time they
// save a diagnostic the session that caused the problem is gone. A reporter
// whose speakers lost their Spotify engine across four re-pushes sent a bundle
// in which not one of those four runs survived (2026-09-27).
//
// Five at 2 MB each is 10 MB on a desktop machine, which is nothing, against a
// class of report that cannot otherwise be answered at all.
const logGenerations = 5

// rotateLogOnStartup keeps the log small and bounded across sessions: the live
// file starts fresh on each launch and never grows run after run, while the
// last few sessions stay available for diagnosis. Best-effort; called once, by
// sessionLog.claim in the process that won the single-instance lock.
func rotateLogOnStartup() {
	path := LogFilePath()
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		return
	}
	// Oldest first, so nothing is overwritten before it has been moved up.
	for i := logGenerations - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", path, i), fmt.Sprintf("%s.%d", path, i+1))
	}
	_ = os.Rename(path, path+".1")
}

// PreviousLogPaths lists the kept sessions, newest first, skipping any that are
// not there. The bundle ships all of them: the one that matters is rarely the
// most recent, because the act of noticing a problem is usually a restart.
func PreviousLogPaths() []string {
	path := LogFilePath()
	var out []string
	for i := 1; i <= logGenerations; i++ {
		p := fmt.Sprintf("%s.%d", path, i)
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			out = append(out, p)
		}
	}
	return out
}

// openLogFile prepares the log file: ensures the directory exists,
// truncates if the current file is too large to keep the working
// set small, opens in append mode.
func openLogFile() (*os.File, error) {
	path := LogFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > maxLogFileBytes {
		_ = os.Remove(path)
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}

// safeWriter wraps an io.Writer and never returns its errors. Used
// for the stderr leg of the multi-writer below: in Wails production
// builds there is no attached console and stderr writes fail. The
// io.MultiWriter contract stops at the first error from any writer,
// which would prevent the file leg from receiving any output. We
// keep the stderr leg purely so wails dev still shows logs, but its
// errors must not cascade and silently swallow the file write.
type safeWriter struct{ w io.Writer }

func (s safeWriter) Write(p []byte) (int, error) {
	_, _ = s.w.Write(p)
	return len(p), nil
}

// logCrash appends a panic record (with stack) straight to the log
// file, independent of the slog logger, so a crash that happens before
// or outside the logger still leaves a trace. Best-effort: a failure to
// open the file is swallowed because we are already on the crash path.
func logCrash(where string, r any) {
	f, err := openLogFile()
	if err != nil {
		return
	}
	pendingSessionLog.flushUnclaimed(f)
	fmt.Fprintf(f, "time=%s level=ERROR msg=PANIC where=%q value=%v\n%s\n",
		time.Now().Format(time.RFC3339), where, r, debug.Stack())
	// Surface a close error on this writable crash log rather than discarding it;
	// we are already on the crash path, so stderr is the only place left to note it.
	if cerr := f.Close(); cerr != nil {
		fmt.Fprintf(os.Stderr, "logCrash: closing %s failed: %v\n", LogFilePath(), cerr)
	}
}

// maxPendingLogBytes caps what a session holds in memory before it knows it
// owns the log. Startup logs a handful of lines before the window exists, so
// this is never reached in practice; it only keeps a runaway logger bounded.
const maxPendingLogBytes = 256 * 1024

// sessionLog is the writer behind the app's logger. It does not touch str.log
// until this process knows the session is its own.
//
// The single-instance lock is decided inside wails.Run, after NewApp has
// already built the logger. A second launch that the lock turns away only
// hands its arguments to the running window and exits, but it used to rotate
// the log first: every double click on an already open app pushed one real
// session out of the five kept, and the running session's own file was moved
// to str.log.1 underneath it (or, on Windows, could not be moved and left a
// hole in the ring). A diagnostic bundle then lacked exactly the session it
// was saved for (#2694).
//
// So lines are held in memory until claim, which only the process that won
// the lock calls (App.startup is never reached by a launch the lock turned
// away). claim rotates, opens the fresh file and writes the held lines first,
// so the winner keeps its early startup lines and a turned-away launch leaves
// no trace in the files at all. A newer build that takes over from an older
// running one does so by quitting the old one and starting again, so the
// relaunched process wins the lock and rotates as the new owner.
type sessionLog struct {
	mu      sync.Mutex
	pending bytes.Buffer
	dropped int
	file    *os.File
	claimed bool
	// console echoes every line to stderr as well (wails dev).
	console bool
	// redirect points the OS stderr at the log file once it is open, so the
	// runtime's own crash traceback lands in it. nil when console is set.
	redirect func(*os.File)
}

func newSessionLog(console bool, redirect func(*os.File)) *sessionLog {
	return &sessionLog{console: console, redirect: redirect}
}

func (s *sessionLog) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.console {
		_, _ = safeWriter{os.Stderr}.Write(p)
	}
	if s.file != nil {
		return s.file.Write(p)
	}
	if !s.claimed {
		if s.pending.Len()+len(p) <= maxPendingLogBytes {
			s.pending.Write(p)
		} else {
			s.dropped++
		}
	}
	return len(p), nil
}

// claim makes this process the owner of the session log: rotate, open the
// fresh str.log, write the lines held so far. Idempotent; returns the open file
// (nil if it could not be opened) so the caller can Sync it before an export.
func (s *sessionLog) claim() *os.File {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimed {
		return s.file
	}
	s.claimed = true
	rotateLogOnStartup()
	f, err := openLogFile()
	if err != nil {
		s.pending.Reset()
		return nil
	}
	if s.redirect != nil {
		s.redirect(f)
	}
	s.flushPendingTo(f)
	s.file = f
	return f
}

// flushPendingTo writes the held lines to w and forgets them. Caller holds mu.
func (s *sessionLog) flushPendingTo(w io.Writer) {
	_, _ = w.Write(s.pending.Bytes())
	if s.dropped > 0 {
		fmt.Fprintf(w, "time=%s level=WARN msg=\"startup log lines dropped before the log was opened\" count=%d\n",
			time.Now().Format(time.RFC3339), s.dropped)
	}
	s.pending.Reset()
	s.dropped = 0
}

// flushUnclaimed appends the held lines to the current str.log without
// rotating. Only for the crash path, where the process dies before it could
// claim the session and the lines would otherwise vanish with it.
func (s *sessionLog) flushUnclaimed(w io.Writer) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimed {
		return
	}
	s.flushPendingTo(w)
}

// pendingSessionLog is the session log of this process, for logCrash.
var pendingSessionLog *sessionLog

// newFileLogger returns a slog.Logger for the app's session log at
// LogFilePath() (and, in wails dev, stderr), plus the sessionLog behind it.
// Nothing reaches the file until sessionLog.claim, see there for why.
//
// In a production build Wails discards stderr (no console). claim redirects
// the OS stderr fd to the log file so the Go runtime's own crash traceback,
// which it writes to fd 2 on an unrecovered panic in ANY goroutine or a fatal
// runtime error (e.g. concurrent map access), is captured instead of lost.
// Structured lines then go only to the file so they are not written twice.
func newFileLogger(level slog.Level) (*slog.Logger, *sessionLog) {
	console := stderrIsConsole()
	var redirect func(*os.File)
	if !console {
		redirect = redirectStderrTo
	}
	s := newSessionLog(console, redirect)
	pendingSessionLog = s
	return slog.New(slog.NewTextHandler(s, &slog.HandlerOptions{Level: level})), s
}

// stderrIsConsole reports whether stderr is attached to a terminal (wails
// dev). A pipe, a closed handle and the null device are not. The null device
// matters: macOS hands it to every app opened from the Finder, and so does the
// app's own relaunch after an update. It is a character device too, and while
// it passed for a console the runtime's crash traceback went nowhere.
func stderrIsConsole() bool {
	return isConsole(os.Stderr)
}
