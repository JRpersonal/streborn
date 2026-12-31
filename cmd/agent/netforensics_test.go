package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func nfSnap(carrier, hasIP bool, arp string) netForensicsSnapshot {
	return netForensicsSnapshot{IfaceCarrier: carrier, HasLANIP: hasIP, GatewayARP: arp}
}

func TestNetDegradationsCatchesTheBlackholeSignatures(t *testing.T) {
	healthy := nfSnap(true, true, "reachable")
	cases := []struct {
		name string
		cur  netForensicsSnapshot
		want string // substring expected in a degradation line; "" = none
	}{
		{"carrier lost", nfSnap(false, true, "reachable"), "lost carrier"},
		{"lan ip gone", nfSnap(true, false, "reachable"), "LAN IP disappeared"},
		{"gateway arp incomplete", nfSnap(true, true, "incomplete"), "ARP table"},
		{"gateway arp absent", nfSnap(true, true, "absent"), "ARP table"},
		{"all healthy", healthy, ""},
	}
	for _, c := range cases {
		got := netDegradations(healthy, c.cur)
		if c.want == "" {
			if len(got) != 0 {
				t.Errorf("%s: expected no degradation, got %v", c.name, got)
			}
			continue
		}
		found := false
		for _, g := range got {
			if strings.Contains(g, c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: expected a degradation containing %q, got %v", c.name, c.want, got)
		}
	}
}

// A box coming back UP must never read as a degradation, and must read as a
// recovery.
func TestNetRecoveryIsNotADegradation(t *testing.T) {
	down := nfSnap(false, false, "absent")
	up := nfSnap(true, true, "reachable")
	if d := netDegradations(down, up); len(d) != 0 {
		t.Errorf("recovery misread as degradation: %v", d)
	}
	if !netRecovered(down, up) {
		t.Error("netRecovered should be true when the box came back")
	}
	if netRecovered(up, up) {
		t.Error("a steady healthy box is not a recovery event")
	}
}

// An address change is reported with both sides, and an unchanged or merely
// reordered set is not a change.
func TestLanAddrChange(t *testing.T) {
	snap := func(addrs ...string) netForensicsSnapshot { return netForensicsSnapshot{LANAddrs: addrs} }
	for _, c := range []struct {
		name     string
		last     netForensicsSnapshot
		cur      netForensicsSnapshot
		from, to string
		changed  bool
	}{
		{"same address", snap("192.0.2.1"), snap("192.0.2.1"), "192.0.2.1", "192.0.2.1", false},
		{"new lease on another address", snap("192.0.2.1"), snap("192.0.2.7"), "192.0.2.1", "192.0.2.7", true},
		{"address lost", snap("192.0.2.1"), snap(), "192.0.2.1", "none", true},
		{"address back", snap(), snap("192.0.2.1"), "none", "192.0.2.1", true},
		{"still none", snap(), snap(), "none", "none", false},
		{"same set, other order", snap("192.0.2.1", "198.51.100.2"), snap("198.51.100.2", "192.0.2.1"), "192.0.2.1,198.51.100.2", "192.0.2.1,198.51.100.2", false},
	} {
		from, to, changed := lanAddrChange(c.last, c.cur)
		if from != c.from || to != c.to || changed != c.changed {
			t.Errorf("%s: got (%q, %q, %v), want (%q, %q, %v)", c.name, from, to, changed, c.from, c.to, c.changed)
		}
	}
}

func TestIsRFC1918(t *testing.T) {
	for _, ip := range []string{"192.168.1.21", "10.0.0.5", "172.16.0.1", "172.31.255.1"} {
		if !isRFC1918(ip) {
			t.Errorf("%s should be RFC1918", ip)
		}
	}
	// 203.0.113.x is the usb0 internal bridge link, must never count as the LAN.
	for _, ip := range []string{"203.0.113.1", "8.8.8.8", "169.254.1.1", "172.32.0.1"} {
		if isRFC1918(ip) {
			t.Errorf("%s should NOT be RFC1918", ip)
		}
	}
}

// The kernel's /proc/net/wireless figure for the degradation lines: the
// level column of the interface's row, negative dBm only.
func TestParseProcNetWireless(t *testing.T) {
	table := "Inter-| sta-|   Quality        |   Discarded packets               | Missed | WE\n" +
		" face | tus | link level noise |  nwid  crypt   frag  retry   misc | beacon | 22\n" +
		" wlan0: 0000   54.  -56.  -256        0      0      0      0      0        0\n" +
		"  eth9: 0000   70.  200.  0        0      0      0      0      0        0\n"
	cases := []struct {
		iface string
		want  int
		ok    bool
	}{
		{"wlan0", -56, true},
		{"eth9", 0, false}, // an unsigned scale is no dBm figure
		{"wlan1", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := parseProcNetWireless(table, c.iface)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: got %d, %v; want %d, %v", c.iface, got, ok, c.want, c.ok)
		}
	}
	if _, ok := parseProcNetWireless("Inter-| sta-|\n face | tus |\n", "wlan0"); ok {
		t.Error("a table without the interface must yield nothing")
	}
}

func TestLanAcceptRepair(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state")
	if got := lanAcceptRepair(p); got != "none tried this boot" {
		t.Errorf("no file: got %q", got)
	}
	line := "repairs=1 last_uptime=93s iface=wlan0 net=192.0.2.0/24"
	if err := os.WriteFile(p, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := lanAcceptRepair(p); got != line {
		t.Errorf("got %q, want %q", got, line)
	}
	if !strings.Contains(runShForLanAccept(t), "STR_FW_LAN_STATE="+lanAcceptRepairPath+"\n") {
		t.Errorf("run.sh does not write %s", lanAcceptRepairPath)
	}
}

func runShForLanAccept(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../usb-stick/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}
