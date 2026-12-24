package clocksync

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/internet"
)

var testNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// reply builds a server reply to the request that carried xmit, with the
// server's receive and transmit times rx and tx.
func reply(xmit uint64, rx, tx time.Time) []byte {
	b := make([]byte, 48)
	b[0] = 0<<6 | 4<<3 | 4
	b[1] = 2
	binary.BigEndian.PutUint64(b[24:], xmit)
	binary.BigEndian.PutUint64(b[32:], ntpTime(rx))
	binary.BigEndian.PutUint64(b[40:], ntpTime(tx))
	return b
}

func TestNTPTimeRoundTrip(t *testing.T) {
	got := fromNTPTime(ntpTime(testNow.Add(123456789)))
	if d := got.Sub(testNow.Add(123456789)); d < -time.Microsecond || d > time.Microsecond {
		t.Fatalf("round trip off by %s", d)
	}
}

// A server whose clock is 90 s ahead, 40 ms away each way, gives an offset of
// +90 s and a round trip of 80 ms.
func TestParseSNTPReplyOffset(t *testing.T) {
	t1 := testNow
	xmit := ntpTime(t1)
	rx := t1.Add(40*time.Millisecond + 90*time.Second)
	tx := rx.Add(time.Millisecond)
	t4 := t1.Add(81 * time.Millisecond)
	s, err := parseSNTPReply(reply(xmit, rx, tx), xmit, t1, t4)
	if err != nil {
		t.Fatal(err)
	}
	if d := s.Offset - 90*time.Second; d < -time.Millisecond || d > time.Millisecond {
		t.Errorf("offset %s, want 90s", s.Offset)
	}
	if d := s.RoundTrip - 80*time.Millisecond; d < -time.Millisecond || d > time.Millisecond {
		t.Errorf("round trip %s, want 80ms", s.RoundTrip)
	}
	if s.Stratum != 2 {
		t.Errorf("stratum %d", s.Stratum)
	}
}

// Every answer the rules reject leaves no sample, so it can never step the
// clock.
func TestParseSNTPReplyRejectsBadAnswers(t *testing.T) {
	t1 := testNow
	xmit := ntpTime(t1)
	t4 := t1.Add(50 * time.Millisecond)
	good := func() []byte { return reply(xmit, t1.Add(20*time.Millisecond), t1.Add(21*time.Millisecond)) }
	cases := map[string]func() []byte{
		"short": func() []byte { return good()[:40] },
		"client mode": func() []byte {
			b := good()
			b[0] = b[0]&^7 | 3
			return b
		},
		"version 2": func() []byte {
			b := good()
			b[0] = b[0]&^(7<<3) | 2<<3
			return b
		},
		"leap alarm": func() []byte {
			b := good()
			b[0] |= 3 << 6
			return b
		},
		"kiss of death": func() []byte {
			b := good()
			b[1] = 0
			copy(b[12:], "RATE")
			return b
		},
		"stratum 16": func() []byte {
			b := good()
			b[1] = 16
			return b
		},
		"other request": func() []byte {
			b := good()
			binary.BigEndian.PutUint64(b[24:], xmit+1)
			return b
		},
		"no transmit time": func() []byte {
			b := good()
			binary.BigEndian.PutUint64(b[40:], 0)
			return b
		},
		"sent before received": func() []byte {
			return reply(xmit, t1.Add(30*time.Millisecond), t1.Add(10*time.Millisecond))
		},
	}
	for name, mk := range cases {
		if _, err := parseSNTPReply(mk(), xmit, t1, t4); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A round trip of three seconds bounds the error at 1.5 s: refused.
	if _, err := parseSNTPReply(good(), xmit, t1, t1.Add(3*time.Second)); err == nil {
		t.Error("slow round trip accepted")
	}
	if _, err := parseSNTPReply(good(), xmit, t1, t4); err != nil {
		t.Errorf("good reply refused: %v", err)
	}
}

func TestDecideDrift(t *testing.T) {
	s := func(srv string, off, rtt time.Duration) SNTPSample {
		return SNTPSample{Server: srv, Offset: off, RoundTrip: rtt, Stratum: 2}
	}
	cases := []struct {
		name    string
		samples []SNTPSample
		step    bool
		offset  time.Duration
		reason  string
	}{
		{"no answer", nil, false, 0, ReasonNoAnswer},
		{"small drift", []SNTPSample{s("a", 3*time.Second, 50*time.Millisecond)}, false, 3 * time.Second, ReasonWithin},
		{"just under", []SNTPSample{s("a", -DriftThreshold+time.Millisecond, 50*time.Millisecond)}, false, -DriftThreshold + time.Millisecond, ReasonWithin},
		{"behind by minutes", []SNTPSample{s("a", 4*time.Minute, 50*time.Millisecond)}, true, 4 * time.Minute, ReasonStep},
		{"ahead by minutes", []SNTPSample{s("a", -2*time.Minute, 50*time.Millisecond)}, true, -2 * time.Minute, ReasonStep},
		{"exactly the threshold", []SNTPSample{s("a", DriftThreshold, 50*time.Millisecond)}, true, DriftThreshold, ReasonStep},
		{"two agree, best round trip wins", []SNTPSample{
			s("slow", 180*time.Second+400*time.Millisecond, 900*time.Millisecond),
			s("fast", 180*time.Second, 30*time.Millisecond),
		}, true, 180 * time.Second, ReasonStep},
		{"two disagree", []SNTPSample{
			s("a", 180*time.Second, 30*time.Millisecond),
			s("b", 10*time.Second, 30*time.Millisecond),
		}, false, 180 * time.Second, ReasonDisagree},
		{"server in 1990", []SNTPSample{s("a", -37*365*24*time.Hour, 30*time.Millisecond)}, false, -37 * 365 * 24 * time.Hour, ReasonImplausible},
		{"server in 2200", []SNTPSample{s("a", 175*365*24*time.Hour, 30*time.Millisecond)}, false, 175 * 365 * 24 * time.Hour, ReasonImplausible},
	}
	for _, c := range cases {
		v := DecideDrift(testNow, c.samples, DriftThreshold)
		if v.Step != c.step || v.Offset != c.offset || v.Reason != c.reason {
			t.Errorf("%s: got step=%v offset=%s reason=%q, want step=%v offset=%s reason=%q",
				c.name, v.Step, v.Offset, v.Reason, c.step, c.offset, c.reason)
		}
	}
	if v := DecideDrift(testNow, []SNTPSample{s("fast", time.Minute, time.Millisecond)}, DriftThreshold); v.Server != "fast" {
		t.Errorf("server %q", v.Server)
	}
}

// fakeServer answers SNTP on a loopback UDP port with a clock offset ahead.
func fakeServer(t *testing.T, ahead time.Duration, mangle func([]byte)) string {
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
			b := reply(binary.BigEndian.Uint64(buf[40:48]), now, now)
			if mangle != nil {
				mangle(b)
			}
			_, _ = pc.WriteTo(b, addr)
		}
	}()
	return pc.LocalAddr().String()
}

func TestCheckDriftAgainstAServer(t *testing.T) {
	ctx := context.Background()
	ahead := fakeServer(t, 3*time.Minute, nil)
	v, errs := CheckDrift(ctx, nil, []string{ahead}, DriftThreshold)
	if !v.Step || len(errs) != 0 {
		t.Fatalf("verdict %+v, errs %v", v, errs)
	}
	if d := v.Offset - 3*time.Minute; d < -time.Second || d > time.Second {
		t.Errorf("offset %s, want about 3m", v.Offset)
	}

	// A kiss-of-death answer is an error, not a sample: no step.
	kod := fakeServer(t, 3*time.Minute, func(b []byte) { b[1] = 0 })
	v, errs = CheckDrift(ctx, nil, []string{kod}, DriftThreshold)
	if v.Step || v.Reason != ReasonNoAnswer || len(errs) != 1 || !strings.Contains(errs[0].Error(), "kiss-of-death") {
		t.Errorf("kiss of death: verdict %+v, errs %v", v, errs)
	}

	// Two servers minutes apart: no step.
	other := fakeServer(t, 10*time.Minute, nil)
	v, _ = CheckDrift(ctx, nil, []string{ahead, other}, DriftThreshold)
	if v.Step || v.Reason != ReasonDisagree {
		t.Errorf("disagreeing servers: verdict %+v", v)
	}
}

// The check stops after two answers and never asks more than SNTPServerLimit
// servers, however long the list.
func TestCheckDriftBoundsItsQueries(t *testing.T) {
	asked := 0
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		asked++
		return nil, &net.OpError{Op: "dial", Net: network, Err: dialTimeout{}}
	}
	_, errs := CheckDrift(context.Background(), dial, []string{"a", "b", "c", "d", "e"}, DriftThreshold)
	if asked != SNTPServerLimit || len(errs) != SNTPServerLimit {
		t.Errorf("asked %d servers (%d errors), want %d", asked, len(errs), SNTPServerLimit)
	}

	srv := fakeServer(t, 0, nil)
	v, _ := CheckDrift(context.Background(), nil, []string{srv, srv, srv}, DriftThreshold)
	if v.Step || v.Reason != ReasonWithin {
		t.Errorf("in-time server: verdict %+v", v)
	}
}

// publicConn is a connection to the loopback fake server that claims a remote
// address of its own.
type publicConn struct {
	net.Conn
	remote net.Addr
}

func (c publicConn) RemoteAddr() net.Addr { return c.remote }

// After an outage the firmware may set the clock before STR's own HTTP clock
// sync gets through, which then never reports the internet as back. The time
// check that follows has to: seen live as "no internet" on a speaker that had
// been online again for minutes. A router serving time on the LAN is no proof.
func TestAPublicTimeServerClearsTheNoInternetVerdict(t *testing.T) {
	for _, tc := range []struct {
		name, remote string
		mangle       func([]byte)
		want         string
	}{
		{"public server", "9.9.9.9", nil, internet.StatusOK},
		{"router on the LAN", "192.168.1.1", nil, internet.StatusUnreachable},
		{"unusable answer", "9.9.9.9", func(b []byte) { b[1] = 0 }, internet.StatusUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := internet.Default
			internet.Default = internet.New(nil)
			t.Cleanup(func() { internet.Default = prev })
			internet.Default.Failure("clocksync", internet.ReasonTimeout, nil)

			srv := fakeServer(t, 0, tc.mangle)
			dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
				c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return publicConn{c, &net.UDPAddr{IP: net.ParseIP(tc.remote), Port: 123}}, nil
			}
			time.Sleep(20 * time.Millisecond) // coarse clocks: the success must be later
			CheckDrift(context.Background(), dial, []string{srv}, DriftThreshold)
			if got, _ := internet.Default.Status(); got != tc.want {
				t.Errorf("status %q, want %q", got, tc.want)
			}
		})
	}
}
