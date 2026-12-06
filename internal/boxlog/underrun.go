package boxlog

import (
	"regexp"
	"strconv"
	"time"
)

// The firmware's buffer writer stopping because the buffer has no room left
// ("ReadyToWrite Interrupted, bufferDepth: 355538, capSize: 352800, ...").
//
// The class (play_underrun) only went into the diagnostic bundle. Its numbers
// say more than the name: a depth at or past the cap is a FULL buffer, a
// speaker that holds the audio and does not play it. On the first speaker of
// an ST10 stereo pair whose second speaker never decoded the first frame
// (#2228), these lines came twice a second for the whole minute the first
// speaker waited before it gave up. The agent hears them now, so it can tell
// that wait from an ordinary slow start (webui spotify_pair_wait.go).

// Underrun is one such line, its numbers read.
type Underrun struct {
	// Facility is the buffer the line is about (RBDecoded, RBEncoded).
	Facility string
	// BufferDepth and CapSize are the firmware's numbers in bytes. A depth
	// at or past the cap is a full buffer.
	BufferDepth int64
	CapSize     int64
	At          time.Time
}

// Full reports whether the buffer had no room left.
func (u Underrun) Full() bool { return u.CapSize > 0 && u.BufferDepth >= u.CapSize }

// UnderrunHandler receives each line. It runs on the reader's goroutine, so it
// must not block.
type UnderrunHandler func(Underrun)

// SetUnderrunHandler installs the hook. Set before Run; nil disables it.
func (r *Reader) SetUnderrunHandler(h UnderrunHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.underrunHandler = h
}

var underrunNumbersRe = regexp.MustCompile(`bufferDepth:\s*(\d+),\s*capSize:\s*(\d+)`)

// parseUnderrun reads the two numbers of a ReadyToWrite line.
func parseUnderrun(msg string) (depth, capSize int64, ok bool) {
	m := underrunNumbersRe.FindStringSubmatch(msg)
	if m == nil {
		return 0, 0, false
	}
	d, err1 := strconv.ParseInt(m[1], 10, 64)
	c, err2 := strconv.ParseInt(m[2], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return d, c, true
}

// fireUnderrun hands one live underrun line to the hook. A line logread
// replayed from the ring at its (re)start is history, not a speaker waiting
// now, and is left out.
func (r *Reader) fireUnderrun(ev Event) {
	if ev.Class != ClassPlayUnderrun || ev.Backlog {
		return
	}
	r.mu.Lock()
	h := r.underrunHandler
	r.mu.Unlock()
	if h == nil {
		return
	}
	depth, capSize, ok := parseUnderrun(ev.Message)
	if !ok {
		return
	}
	h(Underrun{Facility: ev.Facility, BufferDepth: depth, CapSize: capSize, At: ev.At})
}
