package main

import (
	"bytes"
	"encoding/binary"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// linkMsg builds one rtnetlink link message the way the kernel sends it.
func linkMsg(typ uint16, flags uint32, name string) []byte {
	ne := binary.NativeEndian
	attrVal := append([]byte(name), 0)
	attrLen := rtaHdrLen + len(attrVal)
	// A second attribute after the name, as the kernel sends many.
	mtu := make([]byte, 8)
	ne.PutUint16(mtu[0:2], 8)
	ne.PutUint16(mtu[2:4], 4) // IFLA_MTU
	ne.PutUint32(mtu[4:8], 1500)

	body := make([]byte, ifinfomsgLen)
	ne.PutUint32(body[8:12], flags)
	attr := make([]byte, nlAlign(attrLen, rtaAlignTo))
	ne.PutUint16(attr[0:2], uint16(attrLen))
	ne.PutUint16(attr[2:4], iflaIfname)
	copy(attr[rtaHdrLen:], attrVal)
	body = append(body, attr...)
	body = append(body, mtu...)

	msg := make([]byte, nlmsgHdrLen)
	ne.PutUint32(msg[0:4], uint32(nlmsgHdrLen+len(body)))
	ne.PutUint16(msg[4:6], typ)
	msg = append(msg, body...)
	return append(msg, make([]byte, nlAlign(len(msg), nlmsgAlignTo)-len(msg))...)
}

func TestParseLinkMessagesReadsCarrierPerInterface(t *testing.T) {
	var dgram []byte
	dgram = append(dgram, linkMsg(rtmNewLink, iffUp|iffRunning, "wlan0")...)
	dgram = append(dgram, linkMsg(rtmNewLink, iffUp, "wlan0")...)           // up, no carrier
	dgram = append(dgram, linkMsg(rtmNewLink, iffUp|iffRunning, "eth1")...) // another interface
	dgram = append(dgram, linkMsg(rtmDelLink, iffUp|iffRunning, "wlan1")...)
	got := parseLinkMessages(dgram)
	want := []linkEvent{{"wlan0", true}, {"wlan0", false}, {"eth1", true}, {"wlan1", false}}
	if len(got) != len(want) {
		t.Fatalf("parsed %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	// A truncated datagram keeps what was whole and does not panic.
	if got := parseLinkMessages(dgram[:len(dgram)-3]); len(got) != 3 {
		t.Fatalf("truncated datagram parsed %+v, want the first three", got)
	}
	if got := parseLinkMessages([]byte{1, 2, 3}); len(got) != 0 {
		t.Fatalf("garbage parsed %+v", got)
	}
}

func TestCarrierLogRecordsOutages(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	c := &carrierLog{running: true}
	c.seed("wlan0", true, t0)
	c.note("wlan0", true, t0.Add(time.Second)) // repeat: nothing
	c.note("wlan0", false, t0.Add(time.Minute))
	v := c.view("wlan0")
	if !v.Known || v.Up || !v.DownSince.Equal(t0.Add(time.Minute)) {
		t.Fatalf("during the outage: %+v", v)
	}
	c.note("wlan0", false, t0.Add(90*time.Second)) // scan event, still down
	c.note("wlan0", true, t0.Add(2*time.Minute))
	v = c.view("wlan0")
	if !v.Up || len(v.Outages) != 1 || v.Outages[0].To.Sub(v.Outages[0].From) != time.Minute {
		t.Fatalf("after the outage: %+v", v)
	}
	// Seeded without carrier: the outage began before the listener.
	c.seed("wlan1", false, t0)
	c.note("wlan1", true, t0.Add(time.Minute))
	if v := c.view("wlan1"); len(v.Outages) != 1 || !v.Outages[0].FromStart {
		t.Fatalf("outage from start: %+v", v)
	}
	// A listener that is not running knows nothing.
	if v := (&carrierLog{}).view("wlan0"); v.Known {
		t.Fatalf("idle log claims to know: %+v", v)
	}
	var nilLog *carrierLog
	if v := nilLog.view("wlan0"); v.Known {
		t.Fatalf("nil log claims to know: %+v", v)
	}
}

// logHarness is a lease harness whose log is captured.
func logHarness(t *testing.T) (*leaseHarness, *bytes.Buffer) {
	t.Helper()
	h := newLeaseHarness()
	var buf bytes.Buffer
	h.r.logger = slog.New(slog.NewTextHandler(&buf, nil))
	return h, &buf
}

var obsNoCarrierWlan = leaseObservation{Iface: "wlan0", Carrier: false, HasLease: false, Reason: "wlan0 has no carrier (not associated)"}

// Field case (ST10 + ST30, agent v1.16.0, 2026-12-12): the speaker lost its
// association for about a minute, one 5-minute tick caught it, and the next
// tick logged "noCarrierFor=5m0s" four minutes after the speaker was back.
// With the kernel's carrier changes the line gives the real length and when
// it ended.
func TestLeaseRecoveryLogsTheRealOutageLength(t *testing.T) {
	h, buf := logHarness(t)
	c := &carrierLog{running: true}
	h.r.carrier = c.view
	c.seed("wlan0", true, h.clock)
	h.tick(0, obsLease)

	c.note("wlan0", false, h.clock.Add(4*time.Minute+30*time.Second))
	h.tick(5*time.Minute, obsNoCarrierWlan) // the tick catches it
	c.note("wlan0", true, h.clock.Add(30*time.Second))
	h.tick(5*time.Minute, obsLease) // back for 4m30s already

	out := buf.String()
	if strings.Contains(out, "noCarrierFor=5m0s") || strings.Contains(out, "notAssociatedFor=5m0s") {
		t.Fatalf("the tick spacing was logged as the outage:\n%s", out)
	}
	if !strings.Contains(out, "Wi-Fi was not associated for 1m0s and is associated again") ||
		!strings.Contains(out, "notAssociatedFor=1m0s") || !strings.Contains(out, "associatedAgainFor=4m30s") {
		t.Fatalf("want the real 1m0s outage and that it ended 4m30s ago:\n%s", out)
	}
	if n := strings.Count(out, "is associated again"); n != 1 {
		t.Fatalf("the outage was logged %d times:\n%s", n, out)
	}
	h.tick(5*time.Minute, obsLease)
	if n := strings.Count(buf.String(), "associated again") + strings.Count(buf.String(), "between two checks"); n != 1 {
		t.Fatalf("an ended outage was logged again on a later tick:\n%s", buf.String())
	}
	if sec := h.r.debugSection().(map[string]any); sec["carrierWatch"] != true || sec["recentCarrierOutages"] == nil {
		t.Fatalf("debug section: %v", sec)
	}
}

// Without the listener the line gives the bounds the ticks allow and names
// the 5-minute check, never the tick spacing as the outage.
func TestLeaseRecoveryLogsTickBoundsWithoutTheListener(t *testing.T) {
	h, buf := logHarness(t)
	h.tick(0, obsLease)
	h.tick(5*time.Minute, obsNoCarrierWlan)
	h.tick(5*time.Minute, obsLease)
	out := buf.String()
	if strings.Contains(out, "noCarrierFor=") {
		t.Fatalf("a tick-spacing figure was logged as the outage length:\n%s", out)
	}
	if !strings.Contains(out, "notAssociatedAtMost=10m0s") || !strings.Contains(out, "checkedEvery=5m0s") {
		t.Fatalf("want the bounds and the check interval:\n%s", out)
	}
	if strings.Contains(out, "notAssociatedAtLeast") {
		t.Fatalf("one tick without carrier gives no lower bound:\n%s", out)
	}

	// Two ticks without carrier: at least the 5 minutes between them.
	h.tick(5*time.Minute, obsNoCarrierWlan)
	h.tick(5*time.Minute, obsNoCarrierWlan)
	h.tick(5*time.Minute, obsLease)
	if !strings.Contains(buf.String(), "notAssociatedAtLeast=5m0s") || !strings.Contains(buf.String(), "notAssociatedAtMost=15m0s") {
		t.Fatalf("want 5m..15m bounds:\n%s", buf.String())
	}
}

// An outage no tick saw is still recorded once, as ended.
func TestLeaseRecoveryLogsOutagesBetweenTwoChecks(t *testing.T) {
	h, buf := logHarness(t)
	c := &carrierLog{running: true}
	h.r.carrier = c.view
	c.seed("wlan0", true, h.clock)
	h.tick(0, obsLease)
	c.note("wlan0", false, h.clock.Add(time.Minute))
	c.note("wlan0", true, h.clock.Add(time.Minute+20*time.Second))
	h.tick(5*time.Minute, obsLease)
	out := buf.String()
	if !strings.Contains(out, "briefly not associated between two checks") || !strings.Contains(out, "notAssociatedFor=20s") {
		t.Fatalf("want the missed 20s outage:\n%s", out)
	}
	h.tick(5*time.Minute, obsLease)
	if n := strings.Count(buf.String(), "briefly not associated"); n != 1 {
		t.Fatalf("the missed outage was logged %d times", n)
	}
	// While the carrier is back the debug section must not show the outage
	// as ongoing.
	if sec := h.r.debugSection().(map[string]any); sec["noCarrierForSec"] != nil {
		t.Fatalf("an ended outage shown as ongoing: %v", sec)
	}
}

func TestLastCarrierChange(t *testing.T) {
	now := time.Now()
	back := now.Add(-3 * time.Second)
	for _, c := range []struct {
		name string
		v    carrierView
		want time.Time
	}{
		{"unknown", carrierView{}, time.Time{}},
		{"never changed", carrierView{Known: true, Up: true}, time.Time{}},
		{"down now", carrierView{Known: true, Up: false, DownSince: now.Add(-time.Second)}, now},
		{"back after an outage", carrierView{Known: true, Up: true, Outages: []carrierOutage{
			{From: now.Add(-time.Minute), To: now.Add(-50 * time.Second)},
			{From: back.Add(-time.Second), To: back},
		}}, back},
	} {
		if got := lastCarrierChange(c.v, now); !got.Equal(c.want) {
			t.Errorf("%s: lastCarrierChange = %v, want %v", c.name, got, c.want)
		}
	}
}
