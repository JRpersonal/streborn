package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// One speaker, one writer, across processes.
//
// writesInFlight (boxbusy.go) keeps two installs or updates of this app off the
// same speaker. Since strctl exists (the command-line tool AI agents and
// scripts drive) there can be a second process doing the same work: the window
// updating the kitchen speaker while an agent starts `strctl update` for the
// whole house. Both would push 13 MB into the same box at once, which is the
// double write boxbusy.go was written against (a SoundTouch 20 rebooting twice
// and staying away for twenty minutes, 2026-08-11).
//
// So the claim also takes an OS file lock per speaker in the user's config
// folder. The OS releases it when the process ends, crash included, so a
// killed strctl never leaves a speaker locked. The file carries one line naming
// what holds it, which the refusal passes on ("the app is updating this
// speaker"). The lock covers a byte far past that line, so the line stays
// readable while the lock is held (Windows blocks reads of a locked range).

// speakerLockDir is where the lock files live. Tests point it at a temp dir.
var speakerLockDir = func() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		return ""
	}
	return filepath.Join(base, "ST Reborn", "locks")
}

// speakerLockOffset is the byte the OS lock covers, well past the holder line.
const speakerLockOffset = 1 << 20

// speakerLockKey turns a host into a file name: letters, digits, dot and dash
// stay, anything else (the colons of an IPv6 address) becomes an underscore.
func speakerLockKey(host string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(host)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// errSpeakerLockHeld means another process holds the speaker; holder is the
// line it wrote ("ST Reborn: an update", "strctl: an install"), possibly empty.
type errSpeakerLockHeld struct{ holder string }

func (e errSpeakerLockHeld) Error() string {
	if e.holder == "" {
		return "another ST Reborn window or strctl is writing to this speaker"
	}
	return "another program is writing to this speaker (" + e.holder + ")"
}

// processLabel names this process in the holder line.
var processLabel = "ST Reborn"

// heldLocks are the speaker locks this process holds, by key. The OS lock is
// per process on POSIX (fcntl) and per handle on Windows; counting here makes
// both behave the same: inside one process the in-memory guard (boxbusy.go)
// decides, and the OS lock only keeps OTHER processes out. It also avoids the
// POSIX trap where closing any descriptor of a locked file drops the lock.
var heldLocks = struct {
	mu sync.Mutex
	m  map[string]*heldLock
}{m: map[string]*heldLock{}}

type heldLock struct {
	f     *os.File
	count int
}

// acquireSpeakerLock takes the cross-process lock for host. It returns
// errSpeakerLockHeld when another process holds it. Any other problem (no
// config folder, a read-only disk) is not a reason to refuse an update the user
// asked for, so it returns a no-op release and a nil error: the in-process
// guard still applies.
func acquireSpeakerLock(host, what string) (release func(), err error) {
	noop := func() {}
	key := speakerLockKey(host)
	dir := speakerLockDir()
	if key == "" || dir == "" {
		return noop, nil
	}
	heldLocks.mu.Lock()
	defer heldLocks.mu.Unlock()
	if h, ok := heldLocks.m[key]; ok {
		h.count++
		return releaseOnce(key), nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return noop, nil
	}
	path := filepath.Join(dir, key+".lock")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return noop, nil
	}
	held, lerr := tryLockFile(f, speakerLockOffset)
	if lerr != nil {
		_ = f.Close()
		return noop, nil
	}
	if held {
		_ = f.Close()
		return noop, errSpeakerLockHeld{holder: readLockHolder(path)}
	}
	// Ours: write who holds it, for the other side's refusal.
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%s: %s (pid %d)\n", processLabel, what, os.Getpid())), 0)
	heldLocks.m[key] = &heldLock{f: f, count: 1}
	return releaseOnce(key), nil
}

// releaseOnce drops one hold of key; the last one unlocks the file.
func releaseOnce(key string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			heldLocks.mu.Lock()
			defer heldLocks.mu.Unlock()
			h, ok := heldLocks.m[key]
			if !ok {
				return
			}
			h.count--
			if h.count > 0 {
				return
			}
			delete(heldLocks.m, key)
			_ = h.f.Truncate(0)
			unlockFile(h.f, speakerLockOffset)
			_ = h.f.Close()
		})
	}
}

// readLockHolder reads the holder line, empty when there is none.
func readLockHolder(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(b))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}
