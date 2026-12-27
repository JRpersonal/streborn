package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"regexp"
	"runtime"
	"sync"
)

// --- "ST Reborn crashed last time" ---
//
// The next start after a crash says so and offers to save the diagnostic log
// (crashnote.js). Nothing is sent by itself. Whether the last session crashed
// is read from the end of its own str.log, before that file is rotated away.

const (
	// crashTailBytes bounds the read. A fatal error can print every goroutine,
	// so the marker may stand some hundred KB before the end.
	crashTailBytes = 1024 * 1024
	// crashTrailingLines is how many log lines may follow the crash: other
	// goroutines still get a word in while the runtime prints. More than that
	// and the session went on, so it did not end there.
	crashTrailingLines = 10

	prefCrashSeen = "crashSeen"
)

var (
	// The record logCrash writes from main's recover.
	crashPanicLineRe = regexp.MustCompile(`(?m)^time=\S+ level=ERROR msg=PANIC where=`)
	// First line of a Go runtime crash report. It only counts together with a
	// goroutine header below it. A recovered panic never starts a line this
	// way: slog keeps it on one quoted line and net/http puts a date in front.
	crashRuntimeRe   = regexp.MustCompile(`(?m)^(?:panic: |fatal error: |SIG(?:SEGV|BUS|ILL|ABRT|FPE|TRAP|SYS): |Exception 0x|unexpected signal)`)
	crashGoroutineRe = regexp.MustCompile(`(?m)^goroutine \d+ .*\[[^\]\n]+\]:\r?$`)
	crashLogLineRe   = regexp.MustCompile(`(?m)^time=(\S+) level=`)
)

// CrashInfo is what the frontend needs for the note.
type CrashInfo struct {
	// Crashed is true when the last session ended in a crash and the note for
	// it was not closed yet.
	Crashed bool `json:"crashed"`
	// ID tells one crash from another; MarkCrashSeen takes it.
	ID string `json:"id"`
	// When is the time of the last log line up to the crash, as logged.
	When string `json:"when"`
	// System is the operating system and its version, for the mail.
	System string `json:"system"`
}

type crashState struct {
	once    sync.Once
	id      string
	when    string
	crashed bool
}

// crashInLog decides from the end of a session's log whether it ended in a
// crash, and if so names it. A log that just stops (killed, computer shut
// down) is not a crash.
func crashInLog(tail []byte) (id, when string, crashed bool) {
	start := -1
	if m := crashPanicLineRe.FindAllIndex(tail, -1); len(m) > 0 {
		start = m[len(m)-1][0]
	}
	// The last goroutine header belongs to the last report, and that report
	// begins at the closest runtime marker above it.
	if g := crashGoroutineRe.FindAllIndex(tail, -1); len(g) > 0 {
		if m := crashRuntimeRe.FindAllIndex(tail[:g[len(g)-1][0]], -1); len(m) > 0 {
			start = max(start, m[len(m)-1][0])
		}
	}
	if start < 0 {
		return "", "", false
	}
	line := tail[start:]
	if i := bytes.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if len(crashLogLineRe.FindAllIndex(tail[start+len(line):], crashTrailingLines+1)) > crashTrailingLines {
		return "", "", false
	}
	if m := crashLogLineRe.FindAllSubmatch(tail[:start+len(line)], -1); len(m) > 0 {
		when = string(m[len(m)-1][1])
	}
	sum := sha256.Sum256([]byte(when + "\n" + string(line)))
	return hex.EncodeToString(sum[:8]), when, true
}

// readLogTail reads at most limit bytes from the end of a file, nil if it
// cannot be read.
func readLogTail(path string, limit int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	off := st.Size() - limit
	if off < 0 {
		off = 0
	}
	b, err := io.ReadAll(io.NewSectionReader(f, off, limit))
	if err != nil {
		return nil
	}
	return b
}

// checkLastCrash reads the last session's log, once per start. It has to run
// before the log is rotated; claimSessionLog sees to that.
func (a *App) checkLastCrash() {
	st := &a.lastCrash
	st.once.Do(func() {
		st.id, st.when, st.crashed = crashInLog(readLogTail(LogFilePath(), crashTailBytes))
		if st.crashed && a.logger != nil {
			a.logger.Info("the last session ended in a crash", "when", st.when, "id", st.id)
		}
	})
}

// LastCrash reports whether the app crashed last time and the user has not
// been told yet.
func (a *App) LastCrash() CrashInfo {
	a.checkLastCrash()
	st := &a.lastCrash
	if !st.crashed {
		return CrashInfo{}
	}
	uiPrefsMu.Lock()
	seen, _ := readUIPrefs()[prefCrashSeen].(string)
	uiPrefsMu.Unlock()
	if seen == st.id {
		return CrashInfo{}
	}
	system := currentOSVersionFn()
	if system == "" {
		system = runtime.GOOS
	}
	return CrashInfo{Crashed: true, ID: st.id, When: st.when, System: system + " (" + runtime.GOARCH + ")"}
}

// MarkCrashSeen ends the note for this crash.
func (a *App) MarkCrashSeen(id string) error {
	if id == "" {
		return nil
	}
	uiPrefsMu.Lock()
	defer uiPrefsMu.Unlock()
	return setUIPrefLocked(prefCrashSeen, id)
}
