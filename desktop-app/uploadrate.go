package main

// One line per upload to a speaker, with how fast it went.
//
// The agent and the Spotify engine are 16 to 20 MB, and how long they take to
// reach a speaker was nowhere on record: a transfer that crawled looked, in a
// diagnostic file, exactly like one that flew. On 2026-11-29 a test upload to
// a Portable ran at 52 kB/s for six minutes, three times in a row, and after
// the speaker's restart the same link carried 460 kB/s; whether the restart
// was the cure or the Wi-Fi had simply recovered could not be told. With the
// rate in the app log and in the update history, the next such report can be.
//
// Logging only: nothing here changes how an upload runs.

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

// slowUploadKBps is the rate under which an upload is called slow in its log
// line. A healthy home Wi-Fi carries several hundred kB/s to a speaker; under
// 150 the 20 MB agent takes over two minutes.
const slowUploadKBps = 150

// uploadRateSink receives every finished upload. NewApp's startup points it at
// the app; until then (and in tests) it is nil and nothing is recorded.
var uploadRateSink atomic.Pointer[func(uploadRate)]

// uploadRate is one finished upload.
type uploadRate struct {
	host  string
	route string // "http" or "ssh"
	what  string // the path or remote command the bytes went to
	sent  int64  // bytes the transport took
	total int64  // bytes there were to send, 0 when unknown
	dur   time.Duration
	err   error
}

// kbps is the average rate in kB/s (1000 bytes), 0 when nothing can be said.
func (u uploadRate) kbps() int {
	if u.dur <= 0 || u.sent <= 0 {
		return 0
	}
	return int(float64(u.sent) / 1000 / u.dur.Seconds())
}

// slow reports whether the upload moved enough data to judge and was slow.
// A small file says nothing about a link, so it is never called slow.
func (u uploadRate) slow() bool {
	return u.sent >= 1<<20 && u.kbps() > 0 && u.kbps() < slowUploadKBps
}

// event is the upload as one update-history entry.
func (u uploadRate) event() string {
	result := "ok"
	if u.err != nil {
		result = "failed"
	}
	s := fmt.Sprintf("upload %s via %s: %d of %d bytes in %.1fs, %d kB/s", result, u.route, u.sent, u.total, u.dur.Seconds(), u.kbps())
	if u.slow() {
		s += " (slow)"
	}
	return s
}

// noteUpload hands a finished upload to the sink.
func noteUpload(u uploadRate) {
	if f := uploadRateSink.Load(); f != nil {
		(*f)(u)
	}
}

// recordUploadRate is the sink the app installs: the rate goes to the app log
// and, for the large transfers, to the update history that every diagnostic
// file carries.
func (a *App) recordUploadRate(u uploadRate) {
	if a == nil || a.logger == nil {
		return
	}
	attrs := []any{"host", u.host, "route", u.route, "to", u.what, "sentBytes", u.sent, "totalBytes", u.total,
		"elapsedMs", u.dur.Milliseconds(), "kBps", u.kbps(), "slow", u.slow()}
	if u.err != nil {
		attrs = append(attrs, "err", u.err)
	}
	a.logger.Info("upload to speaker finished", attrs...)
	if u.total >= 1<<20 {
		a.recordOTA(u.host, u.event())
	}
}

// meteredReader counts what the transport reads and remembers when the last
// byte went, so the rate covers the transfer and not the speaker's NAND write
// and reply after it.
type meteredReader struct {
	r     io.Reader
	n     atomic.Int64
	last  atomic.Int64 // unix nanoseconds of the last read that carried data
	start time.Time
}

func newMeteredReader(r io.Reader) *meteredReader {
	return &meteredReader{r: r, start: time.Now()}
}

func (m *meteredReader) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	if n > 0 {
		m.n.Add(int64(n))
		m.last.Store(time.Now().UnixNano())
	}
	return n, err
}

// took is how long the transfer ran: start to the last byte read.
func (m *meteredReader) took() time.Duration {
	last := m.last.Load()
	if last == 0 {
		return 0
	}
	return time.Unix(0, last).Sub(m.start)
}
