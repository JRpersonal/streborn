package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/clocksync"
)

func TestClockDriftServers(t *testing.T) {
	got := clockDriftServers([]string{"a.example.org", "b.example.org", "c.example.org", "d.example.org"})
	want := []string{"a.example.org", "b.example.org", clocksync.FallbackNTPServer, "c.example.org", "d.example.org"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// The pool listed by the firmware itself is asked once.
	got = clockDriftServers([]string{"a.example.org", clocksync.FallbackNTPServer, "c.example.org"})
	want = []string{"a.example.org", clocksync.FallbackNTPServer, "c.example.org"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := clockDriftServers(nil); fmt.Sprint(got) != "["+clocksync.FallbackNTPServer+"]" {
		t.Errorf("no firmware list: got %v", got)
	}
}

// The debug section goes into diagnostic bundles, so a failed lookup must not
// carry the resolver's (the router's) LAN address into it.
func TestDescribeDriftErrHasNoAddress(t *testing.T) {
	dns := &net.DNSError{Err: "no such host", Name: "pool.ntp.org", Server: "192.0.2.1:53"}
	if got := describeDriftErr(fmt.Errorf("dial: %w", dns)); got != "name lookup failed" {
		t.Errorf("dns: %q", got)
	}
	op := &net.OpError{Op: "read", Net: "udp", Addr: &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 123}, Err: errors.New("connection refused")}
	if got := describeDriftErr(op); strings.Contains(got, "192.0.2.1") {
		t.Errorf("op error leaks the address: %q", got)
	}
	if got := describeDriftErr(context.DeadlineExceeded); got != "no answer (timeout)" {
		t.Errorf("deadline: %q", got)
	}
	if got := describeDriftErr(errors.New("sntp: kiss-of-death \"RATE\"")); got != `kiss-of-death "RATE"` {
		t.Errorf("sntp: %q", got)
	}
}

// fakeNTP answers on loopback with a clock ahead of ours.
func fakeNTP(t *testing.T, ahead time.Duration) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback UDP:", err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 128)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 48 {
				continue
			}
			now := time.Now().Add(ahead)
			secs := uint64(now.Unix() + 2208988800)
			ts := secs<<32 | (uint64(now.Nanosecond())<<32)/1e9
			b := make([]byte, 48)
			b[0], b[1] = 4<<3|4, 2
			copy(b[24:32], buf[40:48])
			binary.BigEndian.PutUint64(b[32:], ts)
			binary.BigEndian.PutUint64(b[40:], ts)
			_, _ = pc.WriteTo(b, addr)
		}
	}()
	return pc.LocalAddr().String()
}

func TestRunClockDriftCheck(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var stepped []time.Duration
	step := func(d time.Duration) error { stepped = append(stepped, d); return nil }

	// In time: no step, the check still counts as answered.
	if !runClockDriftCheck(context.Background(), []string{fakeNTP(t, 0)}, step, logger) {
		t.Fatal("answered check reported as unanswered")
	}
	if len(stepped) != 0 {
		t.Fatalf("stepped an on-time clock by %v", stepped)
	}

	// Four minutes behind: one step of about +4 min, recorded for the bundle.
	if !runClockDriftCheck(context.Background(), []string{fakeNTP(t, 4*time.Minute)}, step, logger) {
		t.Fatal("answered check reported as unanswered")
	}
	if len(stepped) != 1 || stepped[0] < 4*time.Minute-time.Second || stepped[0] > 4*time.Minute+time.Second {
		t.Fatalf("steps %v, want one of about 4m", stepped)
	}
	snap := clockDriftSnapshot().(map[string]any)
	if snap["corrections"] != 1 || snap["last_result"] != clocksync.ReasonStep || snap["last_correction"] == nil {
		t.Errorf("snapshot after a correction: %v", snap)
	}

	// Nobody answers: no step, and the loop is told to retry sooner.
	dead := []string{"127.0.0.1:1"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if runClockDriftCheck(ctx, dead, step, logger) {
		t.Error("unanswered check reported as answered")
	}
	if len(stepped) != 1 {
		t.Errorf("stepped without an answer: %v", stepped)
	}
}
