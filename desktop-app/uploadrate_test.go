package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestUploadRateEvent(t *testing.T) {
	fast := uploadRate{route: "http", sent: 20_000_000, total: 20_000_000, dur: 40 * time.Second}
	if fast.kbps() != 500 || fast.slow() {
		t.Fatalf("fast: %d kB/s slow=%v", fast.kbps(), fast.slow())
	}
	if got := fast.event(); got != "upload ok via http: 20000000 of 20000000 bytes in 40.0s, 500 kB/s" {
		t.Fatalf("event = %q", got)
	}
	// The upload of 2026-11-29: 20 MB in 384 s.
	crawl := uploadRate{route: "http", sent: 20_119_714, total: 20_119_714, dur: 384 * time.Second}
	if crawl.kbps() != 52 || !crawl.slow() || !strings.HasSuffix(crawl.event(), "52 kB/s (slow)") {
		t.Fatalf("crawl: %d kB/s, %q", crawl.kbps(), crawl.event())
	}
	broken := uploadRate{route: "ssh", sent: 10_092_544, total: 20_119_714, dur: 240 * time.Second, err: errors.New("EOF")}
	if !strings.HasPrefix(broken.event(), "upload failed via ssh: 10092544 of 20119714 bytes") {
		t.Fatalf("event = %q", broken.event())
	}
}

// A small file says nothing about the link, however long it took.
func TestUploadRateNeverCallsASmallFileSlow(t *testing.T) {
	u := uploadRate{sent: 4096, total: 4096, dur: 3 * time.Second}
	if u.slow() {
		t.Fatal("a 4 kB file must not be called slow")
	}
	if (uploadRate{}).kbps() != 0 {
		t.Fatal("no data, no rate")
	}
}

func TestMeteredReaderCountsAndTimes(t *testing.T) {
	m := newMeteredReader(bytes.NewReader(make([]byte, 5000)))
	if m.took() != 0 {
		t.Fatal("nothing read yet")
	}
	n, err := io.Copy(io.Discard, m)
	if err != nil || n != 5000 || m.n.Load() != 5000 {
		t.Fatalf("copied %d, counted %d, err %v", n, m.n.Load(), err)
	}
	if m.took() < 0 {
		t.Fatal("negative duration")
	}
}

func TestNoteUploadReachesTheSink(t *testing.T) {
	var got []uploadRate
	f := func(u uploadRate) { got = append(got, u) }
	uploadRateSink.Store(&f)
	defer uploadRateSink.Store(nil)
	noteUpload(uploadRate{host: "192.0.2.1", sent: 1})
	if len(got) != 1 || got[0].host != "192.0.2.1" {
		t.Fatalf("sink got %+v", got)
	}
}
