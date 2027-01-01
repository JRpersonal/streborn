package boxlog

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// wifiDropRig feeds ring lines with their stamps through the reader's own
// per-line path.
type wifiDropRig struct {
	r   *Reader
	out *bytes.Buffer
	now time.Time
}

func newWiFiDropRig() *wifiDropRig {
	out := &bytes.Buffer{}
	return &wifiDropRig{
		r:   New(slog.New(slog.NewTextHandler(out, nil)), nil, nil),
		out: out,
		now: time.Date(2026, 12, 30, 11, 25, 0, 0, time.UTC),
	}
}

func (g *wifiDropRig) line(after time.Duration, rest string) {
	g.now = g.now.Add(after)
	g.r.handleLine(g.now.Format("Jan _2 15:04:05")+" spotty "+rest, g.now)
}

func (g *wifiDropRig) wpa(after time.Duration, msg string) {
	g.line(after, "daemon.notice wpa_supplicant[2381]: "+msg)
}

func (g *wifiDropRig) lines(contains string) []string {
	var out []string
	for _, l := range strings.Split(g.out.String(), "\n") {
		if strings.Contains(l, contains) {
			out = append(out, l)
		}
	}
	return out
}

func (g *wifiDropRig) recent(t *testing.T) []map[string]any {
	t.Helper()
	return g.r.WiFiDropsSnapshot()["recent"].([]map[string]any)
}

const (
	dropStatus = `user.info BoseApp[1900]: [(2021):NetworkServicesController:INFO]WiFiStatus(<?xml version="1.0" encoding="UTF-8" ?><WiFiStatus SSID="HomeNet" state="WIFI_STATION_CONNECTED" frequencyKHZ="5580000" signalDBM="-41" />)`
	dropRSSI   = `user.info BoseApp[1900]: [(2021):NetworkServicesController:INFO]WiFiSignalStrengthDBMToQuality - RSSI Level dbm=-41 quality=Excellent`
	dropMAC    = "aa:bb:cc:dd:ee:ff"
)

// The sequence of the SoundTouch 10 bundle of 2026-12-29, with a long gap in
// it as on the SoundTouch 20 of #2879.
func TestALostWiFiConnectionIsLoggedWithItsCause(t *testing.T) {
	g := newWiFiDropRig()
	g.line(0, dropStatus)
	g.line(0, dropRSSI)
	g.wpa(20*time.Second, "wlan0: CTRL-EVENT-DISCONNECTED bssid="+dropMAC+" reason=3")
	lost := g.lines("wifi: connection lost")
	if len(lost) != 1 {
		t.Fatalf("want one line for the loss, got:\n%s", g.out)
	}
	for _, want := range []string{"the access point ended the connection", "reason=3", "bySpeaker=false", "freqMHz=5580", "signalDbm=-41", "signalAgeSec=20"} {
		if !strings.Contains(lost[0], want) {
			t.Errorf("the loss line lacks %q: %s", want, lost[0])
		}
	}
	if a := g.r.WiFiDropAttrs("wlan0"); len(a) == 0 || !strings.Contains(strings.Join(strings.Fields(toText(a)), " "), "connectAttempts 0") {
		t.Errorf("an outage without an attempt must say so: %v", a)
	}

	g.wpa(0, "p2p-dev-wlan0: CTRL-EVENT-REGDOM-CHANGE init=CORE type=WORLD")
	g.wpa(31*time.Minute, "wlan0: SME: Trying to authenticate with "+dropMAC+" (SSID='HomeNet' freq=2462 MHz)")
	g.wpa(0, "wlan0: Trying to associate with "+dropMAC+" (SSID='HomeNet' freq=2462 MHz)")
	g.wpa(0, "wlan0: Associated with "+dropMAC)
	g.wpa(time.Second, "wlan0: CTRL-EVENT-CONNECTED - Connection to "+dropMAC+" completed [id=0 id_str=]")
	back := g.lines("wifi: connected again")
	if len(back) != 1 {
		t.Fatalf("want one line for the return, got:\n%s", g.out)
	}
	for _, want := range []string{"lostFor=31m1s", "attempts=1", "failures=none", "nowFreqMHz=2462", "reason=3"} {
		if !strings.Contains(back[0], want) {
			t.Errorf("the return line lacks %q: %s", want, back[0])
		}
	}
	if a := g.r.WiFiDropAttrs("wlan0"); a != nil {
		t.Errorf("no outage is going on, got %v", a)
	}
	if rec := g.recent(t); len(rec) != 1 || rec[0]["lostForSec"] != 31*60+1 {
		t.Errorf("wifi_drops = %v", rec)
	}
}

func toText(a []any) string {
	var b strings.Builder
	for _, v := range a {
		fmt.Fprint(&b, v, " ")
	}
	return b.String()
}

func TestTheCauseSaysWhoEndedTheConnection(t *testing.T) {
	for line, want := range map[string]string{
		" reason=4 locally_generated=1": "the speaker no longer heard the access point",
		" reason=3 locally_generated=1": "the speaker ended the connection itself",
		" reason=4":                     "the access point dropped the speaker as inactive",
		" reason=99":                    "see the reason code",
		"":                              "reason=-1",
	} {
		g := newWiFiDropRig()
		g.wpa(0, "wlan0: CTRL-EVENT-DISCONNECTED bssid="+dropMAC+line)
		if l := g.lines("wifi: connection lost"); len(l) != 1 || !strings.Contains(l[0], want) {
			t.Errorf("%q: want %q in %v", line, want, l)
		}
	}
}

// Every kind of failed attempt is logged once per outage and counted after
// that. wpa_supplicant's own message formats.
func TestFailedAttemptsAreLoggedOncePerKindAndCounted(t *testing.T) {
	g := newWiFiDropRig()
	g.wpa(0, "wlan0: CTRL-EVENT-DISCONNECTED bssid="+dropMAC+" reason=2")
	for i := 0; i < 3; i++ {
		g.wpa(time.Second, "wlan0: Trying to associate with "+dropMAC+" (SSID='HomeNet' freq=2412 MHz)")
		g.wpa(time.Second, "wlan0: CTRL-EVENT-ASSOC-REJECT bssid="+dropMAC+" status_code=17")
	}
	g.wpa(time.Second, "wlan0: WPA: 4-Way Handshake failed - pre-shared key may be incorrect")
	g.wpa(time.Second, `wlan0: CTRL-EVENT-SSID-TEMP-DISABLED id=0 ssid="HomeNet" auth_failures=2 duration=20 reason=WRONG_KEY`)
	g.wpa(time.Second, "wlan0: Authentication with "+dropMAC+" timed out.")
	g.wpa(time.Second, "wlan0: CTRL-EVENT-DISCONNECTED bssid="+dropMAC+" reason=15")
	if l := g.lines("not connected again yet"); len(l) != 5 {
		t.Fatalf("want five lines, one per kind, got %d:\n%s", len(l), g.out)
	}
	got := toText(g.r.WiFiDropAttrs("wlan0"))
	for _, want := range []string{"connectAttempts 3", "association rejected status=17 x3", "key exchange failed x1",
		"network paused by the supplicant WRONG_KEY x1", "authentication timed out x1", "disconnected reason=15 x1"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q: %s", want, got)
		}
	}
}

// No network name, address or password reaches the log or the section, also
// when the name is made to look like the supplicant's own fields.
func TestNothingIdentifyingLeavesTheLines(t *testing.T) {
	g := newWiFiDropRig()
	name := `Secret" reason=7777 status_code=8888 HomeNet`
	g.wpa(0, "wlan0: CTRL-EVENT-DISCONNECTED bssid="+dropMAC+" reason=3")
	g.wpa(time.Second, "wlan0: SME: Trying to authenticate with "+dropMAC+" (SSID='"+name+"' freq=2462 MHz)")
	g.wpa(time.Second, `wlan0: CTRL-EVENT-SSID-TEMP-DISABLED id=0 ssid="`+name+`" auth_failures=1 duration=10 reason=CONN_FAILED`)
	g.wpa(time.Second, "wlan0: CTRL-EVENT-ASSOC-REJECT bssid="+dropMAC+" status_code=1")
	all := g.out.String() + fmt.Sprint(g.r.WiFiDropsSnapshot())
	for _, bad := range []string{"Secret", "HomeNet", dropMAC, "mac#", "ssid#", "7777", "8888"} {
		if strings.Contains(all, bad) {
			t.Errorf("%q got out: %s", bad, all)
		}
	}
	if !strings.Contains(all, "CONN_FAILED") {
		t.Errorf("the pause is missing: %s", all)
	}
}

// A link that drops every minute may not fill the NAND log, but the return
// from a long outage is always in it, with the number of lines left out.
func TestAFlappingLinkWritesABoundedNumberOfLines(t *testing.T) {
	g := newWiFiDropRig()
	drop := "wlan0: CTRL-EVENT-DISCONNECTED bssid=" + dropMAC + " reason=3"
	up := "wlan0: CTRL-EVENT-CONNECTED - Connection to " + dropMAC + " completed [id=0 id_str=]"
	for i := 0; i < 30; i++ {
		g.wpa(time.Minute, drop)
		g.wpa(time.Second, up)
	}
	if n := len(g.lines("msg=\"wifi: ")); n != wifiDropLinesPerHour {
		t.Fatalf("%d lines in half an hour, want %d", n, wifiDropLinesPerHour)
	}
	g.wpa(time.Minute, drop)
	g.wpa(10*time.Minute, up)
	l := g.lines("lostFor=10m0s")
	if len(l) != 1 || !strings.Contains(l[0], "linesLeftOut=49") {
		t.Errorf("the long outage's return: %v", l)
	}
	if rec := g.recent(t); len(rec) != wifiDropKeep {
		t.Errorf("kept %d outages, want %d", len(rec), wifiDropKeep)
	}
}

// What logread replays at its start is history, and a missed return shows in
// the next group key renewal.
func TestReplayedLinesAndAMissedReturn(t *testing.T) {
	g := newWiFiDropRig()
	old := g.now.Add(-time.Minute).Format("Jan _2 15:04:05")
	g.r.handleLine(old+" spotty daemon.notice wpa_supplicant[2381]: wlan0: CTRL-EVENT-DISCONNECTED bssid="+dropMAC+" reason=3", g.now)
	if g.out.Len() != 0 || len(g.recent(t)) != 0 {
		t.Fatalf("a replayed line opened an outage: %s", g.out)
	}
	g.wpa(0, "wlan0: CTRL-EVENT-DISCONNECTED bssid="+dropMAC+" reason=3")
	g.wpa(time.Minute, "wlan0: WPA: Group rekeying completed with "+dropMAC+" [GTK=CCMP]")
	if rec := g.recent(t); len(rec) != 1 || rec[0]["back"] == nil {
		t.Errorf("the outage is still open: %v", rec)
	}
}

func TestARestartOfTheRadioIsNamed(t *testing.T) {
	g := newWiFiDropRig()
	g.line(0, "kern.info kernel: [ 4021.100000] wlcore: Hardware recovery in progress. FW ver: Rev 8.9.0.0.69")
	g.wpa(2*time.Second, "wlan0: CTRL-EVENT-DISCONNECTED bssid="+dropMAC+" reason=4 locally_generated=1")
	if l := g.lines("wifi: connection lost"); len(l) != 1 || !strings.Contains(l[0], "radioRestarted=true") {
		t.Errorf("got %v", l)
	}
}

// The coprocessor chassis shows its Wi-Fi as eth0 and runs no supplicant: what
// its ring says about the network (SoundTouch 30 and Portable bundles) opens
// no outage.
func TestTheCoprocessorChassisReportsNoOutage(t *testing.T) {
	g := newWiFiDropRig()
	for _, l := range []string{
		"user.info BoseApp[900]: [(1100):NetworkServicesController:INFO]CreateNetStats: IsNetworkUp(0), IsInAPMode(0)",
		"user.info udhcpc-50: /etc/udhcpc.d/50default deconfig interface=eth0",
		"user.info scmmond[700]: [(701):Scmmond:INFO]operator(): Low power notification from client: SCMMOND_NETWORK_STANDBY",
		"daemon.notice wpa_supplicant[2381]: p2p-dev-wlan0: CTRL-EVENT-DISCONNECTED bssid=" + dropMAC + " reason=3",
	} {
		g.line(time.Second, l)
	}
	if len(g.lines("msg=\"wifi: ")) != 0 || len(g.recent(t)) != 0 {
		t.Errorf("an outage out of nothing: %s", g.out)
	}
}
