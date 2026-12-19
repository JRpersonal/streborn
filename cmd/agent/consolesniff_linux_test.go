//go:build linux

package main

import (
	"encoding/binary"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

// The real capture on loopback: it sees a datagram sent there in BOTH
// directions, and Close wakes a read that is waiting. On loopback the kernel
// reports a sent packet once as sent and once as received; a capture that
// only ever reports the received copy is the #2091 fault (no answer seen on
// the console link), so the test insists on the sent copy. Needs CAP_NET_RAW,
// so it skips in an unprivileged CI run.
func TestLinkCaptureOnLoopback(t *testing.T) {
	src, err := openLinkCapture("lo")
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			t.Skip("no CAP_NET_RAW:", err)
		}
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()

	ln, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := uint16(ln.LocalAddr().(*net.UDPAddr).Port)
	c, err := net.Dial("udp4", ln.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	found := make(chan bool, 1)
	go func() {
		buf := make([]byte, 2048)
		var in, out bool
		for {
			n, dir, err := src.Read(buf)
			if err != nil {
				found <- false
				return
			}
			p := buf[:n]
			if dir == dirSkip || n < 28 || p[0]>>4 != 4 || p[9] != 17 || binary.BigEndian.Uint16(p[22:24]) != port {
				continue
			}
			in = in || dir == dirIn
			out = out || dir == dirOut
			if in && out {
				found <- true
				return
			}
		}
	}()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
wait:
	for {
		select {
		case ok := <-found:
			if !ok {
				t.Fatal("read failed before the datagram was seen both ways")
			}
			break wait
		case <-tick.C:
			_, _ = c.Write([]byte("probe"))
		case <-deadline:
			t.Fatal("the capture did not see the datagram both as sent and as received")
		}
	}

	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, err := src.Read(buf); err != nil {
				done <- err
				return
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	_ = src.Close()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("read after close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not wake the waiting read")
	}
}
