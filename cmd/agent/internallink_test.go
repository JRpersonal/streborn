package main

import (
	"net"
	"strings"
	"testing"
)

func testNetView() netView {
	_, link, _ := net.ParseCIDR("203.0.113.0/30")
	_, lan, _ := net.ParseCIDR("192.0.2.0/24")
	return netView{
		links: []linkNet{{name: "usb0", self: net.ParseIP("203.0.113.1").To4(), ipn: link}},
		own:   []net.IP{net.ParseIP("127.0.0.1").To4(), net.ParseIP("203.0.113.1").To4(), net.ParseIP("192.0.2.100").To4()},
		lan:   []*net.IPNet{lan},
	}
}

// Every address is named by the side it belongs to, never by its number: the
// anonymiser folds loopback, the link and the gateway onto one placeholder.
func TestNetViewWhere(t *testing.T) {
	v := testNetView()
	for addr, want := range map[string]string{
		"127.0.0.1":          "module",
		"203.0.113.1":        "module",
		"192.0.2.100":        "module",
		"203.0.113.2":        "console:usb0",
		"192.0.2.7":          "lan",
		"198.51.100.9":       "internet",
		"239.255.255.250":    "multicast",
		"0.0.0.0":            "any",
		"::ffff:203.0.113.2": "console:usb0",
		"not-an-address":     "unknown",
		"2001:db8::1":        "unknown",
	} {
		if got := v.where(addr); got != want {
			t.Errorf("where(%q) = %q, want %q", addr, got, want)
		}
	}
}

func TestLinkTCPKeepsOnlyTheConsoleSide(t *testing.T) {
	netstat := `Active Internet connections (w/o servers)
Proto Recv-Q Send-Q Local Address           Foreign Address         State
tcp        0      0 203.0.113.1:8090        203.0.113.2:51234       ESTABLISHED
tcp        0      0 192.0.2.100:8888        192.0.2.7:60000         ESTABLISHED
tcp        0      0 127.0.0.1:40018         127.0.0.1:41000         ESTABLISHED
tcp        0      0 ::ffff:203.0.113.1:8080 ::ffff:203.0.113.2:51240 ESTABLISHED`
	got := linkTCP(testNetView(), netstat, 10)
	want := []string{
		"modulePort=8080 peer=console:usb0 peerPort=51240 state=ESTABLISHED",
		"modulePort=8090 peer=console:usb0 peerPort=51234 state=ESTABLISHED",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, l := range got {
		if strings.Contains(l, "203.0.113") {
			t.Fatalf("an address leaked into %q", l)
		}
	}
	if capped := linkTCP(testNetView(), netstat, 1); len(capped) != 2 || capped[1] != "(more: 1)" {
		t.Fatalf("cap: %q", capped)
	}
}

func TestLinkListeners(t *testing.T) {
	netstat := `Proto Recv-Q Send-Q Local Address           Foreign Address         State
tcp        0      0 0.0.0.0:8090            0.0.0.0:*               LISTEN
tcp        0      0 203.0.113.1:53          0.0.0.0:*               LISTEN
udp        0      0 203.0.113.1:67          0.0.0.0:*
tcp        0      0 127.0.0.1:40018         0.0.0.0:*               LISTEN`
	got := linkListeners(testNetView(), netstat)
	if strings.Join(got, "|") != "tcp 53 on usb0|udp 67 on usb0" {
		t.Fatalf("got %q", got)
	}
}

// Both table formats the firmware kernels use, counted per kind of flow, and
// only the flows that touch the link.
func TestLinkFlows(t *testing.T) {
	table := `ipv4     2 tcp      6 431999 ESTABLISHED src=203.0.113.2 dst=203.0.113.1 sport=51234 dport=8090 src=203.0.113.1 dst=203.0.113.2 sport=8090 dport=51234 [ASSURED] mark=0 use=2
tcp      6 117 SYN_SENT src=203.0.113.2 dst=198.51.100.9 sport=40000 dport=443 [UNREPLIED] src=198.51.100.9 dst=192.0.2.100 sport=443 dport=40000 use=1
tcp      6 110 SYN_SENT src=203.0.113.2 dst=198.51.100.10 sport=40001 dport=443 [UNREPLIED] src=198.51.100.10 dst=192.0.2.100 sport=443 dport=40001 use=1
udp      17 20 src=203.0.113.2 dst=203.0.113.1 sport=33333 dport=53 src=203.0.113.1 dst=203.0.113.2 sport=53 dport=33333 use=1
udp      17 20 src=192.0.2.100 dst=192.0.2.1 sport=40000 dport=53 src=192.0.2.1 dst=192.0.2.100 sport=53 dport=40000 use=1
garbage line`
	got := linkFlows(testNetView(), table, 10)
	want := []string{
		"from=console:usb0 to=internet proto=tcp dport=443 state=SYN_SENT unreplied x2",
		"from=console:usb0 to=module proto=tcp dport=8090 state=ESTABLISHED x1",
		"from=console:usb0 to=module proto=udp dport=53 x1",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestIfacePackets(t *testing.T) {
	dev := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:  100       5    0    0    0     0          0         0      100       5    0    0    0     0       0          0
  usb0: 9000      42    0    0    0     0          0         0     7000      37    0    0    0     0       0          0`
	rx, tx, ok := ifacePackets(dev, "usb0")
	if !ok || rx != 42 || tx != 37 {
		t.Fatalf("usb0 = %d/%d ok=%v", rx, tx, ok)
	}
	if _, _, ok := ifacePackets(dev, "eth0"); ok {
		t.Fatal("eth0 is not in the table")
	}
}

func TestHomeIface(t *testing.T) {
	for name, want := range map[string]bool{"eth0": true, "wlan0": true, "usb0": false, "lo": false} {
		if homeIface(name) != want {
			t.Errorf("homeIface(%q) = %v", name, !want)
		}
	}
}
