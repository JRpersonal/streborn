package main

import (
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

const wpaStatusAssociated = `bssid=aa:bb:cc:dd:ee:ff
freq=2437
ssid=example-network
id=0
mode=station
pairwise_cipher=CCMP
group_cipher=CCMP
key_mgmt=WPA2-PSK
wpa_state=COMPLETED
address=aa:bb:cc:dd:ee:00
`

// fakeWPA records every wpa_cli call and answers from a script.
type fakeWPA struct {
	calls  []string
	status string
	reply  map[string]string // first arg -> reply; default "OK"
	err    error
}

func (f *fakeWPA) run(iface string, args ...string) (string, error) {
	f.calls = append(f.calls, iface+" "+strings.Join(args, " "))
	if f.err != nil {
		return "", f.err
	}
	if args[0] == "status" {
		return f.status, nil
	}
	if r, ok := f.reply[args[0]]; ok {
		return r, nil
	}
	return "OK\n", nil
}

func (f *fakeWPA) count(prefix string) int {
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "wlan0 "+prefix) {
			n++
		}
	}
	return n
}

type leaseHarness struct {
	r     *leaseRecovery
	wpa   *fakeWPA
	clock time.Time
	setup bool
	busy  bool
}

func newLeaseHarness() *leaseHarness {
	h := &leaseHarness{
		wpa:   &fakeWPA{status: wpaStatusAssociated},
		clock: time.Date(2026, 11, 1, 14, 0, 0, 0, time.UTC),
	}
	h.r = &leaseRecovery{
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:      func() time.Time { return h.clock },
		wpa:      h.wpa.run,
		inSetup:  func() bool { return h.setup },
		wlanBusy: func() bool { return h.busy },
	}
	return h
}

var (
	obsNoLease = leaseObservation{Iface: "wlan0", Carrier: true, HasLease: false, Reason: "no usable IPv4 address on wlan0"}
	obsLease   = leaseObservation{Iface: "wlan0", Carrier: true, HasLease: true}
)

// tick advances the clock by d and runs one check with obs.
func (h *leaseHarness) tick(d time.Duration, obs leaseObservation) {
	h.clock = h.clock.Add(d)
	h.r.step(obs)
}

func TestLeaseRecoveryReassociatesAfterTenMinutesWithoutLease(t *testing.T) {
	h := newLeaseHarness()
	h.tick(0, obsLease)
	h.tick(5*time.Minute, obsNoLease) // lease gone: clock starts
	h.tick(5*time.Minute, obsNoLease) // 5 min without
	if n := h.wpa.count("reassociate"); n != 0 {
		t.Fatalf("reassociated after only 5 min without a lease (%d calls)", n)
	}
	h.tick(5*time.Minute, obsNoLease) // 10 min without
	if n := h.wpa.count("reassociate"); n != 1 {
		t.Fatalf("want one reassociate after 10 min without a lease, got %d (calls %v)", n, h.wpa.calls)
	}
	if n := h.wpa.count("blacklist"); n != 0 {
		t.Fatalf("the first attempt must be a plain reassociate, got ignore-list calls: %v", h.wpa.calls)
	}
	for _, c := range h.wpa.calls {
		for _, banned := range []string{"remove_network", "add_network", "select_network", "save_config", "reconfigure", "set_network", "disable_network"} {
			if strings.Contains(c, banned) {
				t.Fatalf("lease recovery must never touch the network list, ran %q", c)
			}
		}
	}

	h.tick(5*time.Minute, obsLease) // the reassociation worked
	sec := h.r.debugSection().(map[string]any)
	if sec["attempts"] != 1 || sec["recovered"] != 1 || sec["failedInARow"] != 0 {
		t.Fatalf("debug section after a successful attempt: %v", sec)
	}
	hist := sec["history"].([]leaseAttempt)
	if len(hist) != 1 || hist[0].Outcome != "lease back" || !hist[0].CommandOK {
		t.Fatalf("history after a successful attempt: %+v", hist)
	}
}

// Issue #2879: ticks a few milliseconds short of the five minutes made the
// first attempt wait for 15 minutes, and the attempt that avoids the silent
// access point was another half hour away.
func TestLeaseRecoveryAvoidsTheStuckAccessPointSoonAfterThePlainAttempt(t *testing.T) {
	h := newLeaseHarness()
	const early = 5*time.Minute - 5*time.Millisecond
	h.tick(0, obsNoLease)
	h.tick(early, obsNoLease)
	h.tick(early, obsNoLease)
	if n := h.wpa.count("reassociate"); n != 1 {
		t.Fatalf("want the first reassociate on the ten minute tick, got %d", n)
	}
	h.tick(early, obsNoLease)
	if n := h.wpa.count("reassociate"); n != 2 {
		t.Fatalf("want the second reassociate one tick after the first failed, got %d", n)
	}
	if n := h.wpa.count("blacklist aa:bb:cc:dd:ee:ff"); n != 1 {
		t.Fatalf("the second attempt must avoid the access point it is stuck on, calls %v", h.wpa.calls)
	}
	// The third one is back on the slow clock.
	for i := 0; i < 5; i++ {
		h.tick(early, obsNoLease)
	}
	if n := h.wpa.count("reassociate"); n != 2 {
		t.Fatalf("the third attempt must wait %v, got %d attempts", leaseAttemptGap, n)
	}
	h.tick(early, obsNoLease)
	if n := h.wpa.count("reassociate"); n != 3 {
		t.Fatalf("want the third attempt after %v, got %d", leaseAttemptGap, n)
	}
}

func TestLeaseRecoveryLeavesAHealthyOrBrieflyDisturbedBoxAlone(t *testing.T) {
	h := newLeaseHarness()
	for i := 0; i < 20; i++ {
		h.tick(5*time.Minute, obsLease)
	}
	// A short outage (router reboot) that heals inside the threshold.
	h.tick(5*time.Minute, obsNoLease)
	h.tick(5*time.Minute, obsNoLease)
	h.tick(4*time.Minute, obsLease)
	h.tick(5*time.Minute, obsNoLease) // new episode, clock restarts
	h.tick(5*time.Minute, obsNoLease)
	if len(h.wpa.calls) != 0 {
		t.Fatalf("a healthy or briefly disturbed box must not run wpa_cli at all, got %v", h.wpa.calls)
	}
}

func TestLeaseRecoveryHandsOffInSetupMode(t *testing.T) {
	h := newLeaseHarness()
	h.setup = true
	h.tick(0, obsNoLease)
	for i := 0; i < 12; i++ {
		h.tick(5*time.Minute, obsNoLease)
	}
	if len(h.wpa.calls) != 0 {
		t.Fatalf("setup mode must keep STR off the radio entirely, got %v", h.wpa.calls)
	}
	if got := h.r.debugSection().(map[string]any)["lastSkip"]; !strings.Contains(got.(string), "setup") {
		t.Fatalf("skip reason should name setup mode, got %v", got)
	}
	// Setup ends, the condition persists: the watcher acts on the next tick.
	h.setup = false
	h.tick(5*time.Minute, obsNoLease)
	if n := h.wpa.count("reassociate"); n != 1 {
		t.Fatalf("want a reassociate once setup is over, got %d", n)
	}
}

func TestLeaseRecoveryHandsOffWhenNotAssociatedOrNotStation(t *testing.T) {
	cases := []struct {
		name   string
		status string
		obs    leaseObservation
		busy   bool
	}{
		{"scanning", strings.Replace(wpaStatusAssociated, "wpa_state=COMPLETED", "wpa_state=SCANNING", 1), obsNoLease, false},
		{"access point mode", strings.Replace(wpaStatusAssociated, "mode=station", "mode=AP", 1), obsNoLease, false},
		{"no configured network", strings.Replace(wpaStatusAssociated, "id=0\n", "", 1), obsNoLease, false},
		{"no carrier", wpaStatusAssociated, leaseObservation{Iface: "wlan0", Carrier: false}, false},
		{"str wifi change running", wpaStatusAssociated, obsNoLease, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newLeaseHarness()
			h.wpa.status = c.status
			h.busy = c.busy
			h.tick(0, c.obs)
			for i := 0; i < 6; i++ {
				h.tick(5*time.Minute, c.obs)
			}
			if n := h.wpa.count("reassociate"); n != 0 {
				t.Fatalf("must not reassociate (%s), calls %v", c.name, h.wpa.calls)
			}
		})
	}
}

func TestLeaseRecoveryRateLimitAndBackoff(t *testing.T) {
	h := newLeaseHarness()
	h.tick(0, obsNoLease)
	attemptTimes := []time.Time{}
	last := 0
	// Run 12 hours of 5-minute ticks with the lease never coming back.
	for i := 0; i < 12*12; i++ {
		h.tick(5*time.Minute, obsNoLease)
		if n := h.wpa.count("reassociate"); n != last {
			last = n
			attemptTimes = append(attemptTimes, h.clock)
		}
	}
	if len(attemptTimes) < 4 {
		t.Fatalf("want several attempts over 12 h, got %d", len(attemptTimes))
	}
	for i := 1; i < len(attemptTimes); i++ {
		gap := attemptTimes[i].Sub(attemptTimes[i-1])
		want := leaseAttemptGap
		if i == 1 {
			want = leaseSecondGap // the one that avoids the stuck access point
		}
		if gap < want {
			t.Fatalf("attempts %d and %d only %v apart, want >= %v", i, i+1, gap, want)
		}
		// Attempts 1..3 failed by the time attempt 4 is due: from then on the
		// gap is the back-off one.
		if i >= leaseBackoffAfter && gap < leaseBackoffGap {
			t.Fatalf("attempt %d came %v after the previous one; after %d failures the gap must be >= %v",
				i+1, gap, leaseBackoffAfter, leaseBackoffGap)
		}
	}
	// 10 min threshold, then attempts at +0, +30, +60, then every 2 h:
	// 12 h of ticks allow 3 + (12h - ~1h20)/2h = 3 + 5 = 8 at most.
	if len(attemptTimes) > 8 {
		t.Fatalf("too many attempts in 12 h: %d", len(attemptTimes))
	}
	sec := h.r.debugSection().(map[string]any)
	if sec["backoff"] != true {
		t.Fatalf("debug section should report back-off, got %v", sec)
	}

	// From the second attempt on the stuck access point goes on the
	// ignore list first, and is cleared once the lease is back.
	if n := h.wpa.count("blacklist aa:bb:cc:dd:ee:ff"); n != len(attemptTimes)-1 {
		t.Fatalf("want the stuck AP ignored on every attempt after the first (%d), got %d", len(attemptTimes)-1, n)
	}
	h.tick(5*time.Minute, obsLease)
	if n := h.wpa.count("blacklist clear"); n != 1 {
		t.Fatalf("want the ignore list cleared once the lease is back, got %d (calls %v)", n, h.wpa.calls)
	}
	if sec := h.r.debugSection().(map[string]any); sec["failedInARow"] != 0 || sec["backoff"] != false {
		t.Fatalf("a lease coming back must reset the back-off, got %v", sec)
	}
}

func TestLeaseRecoveryFailedCommandCountsAsFailure(t *testing.T) {
	h := newLeaseHarness()
	h.wpa.reply = map[string]string{"reassociate": "FAIL\n"}
	h.tick(0, obsNoLease)
	h.tick(10*time.Minute, obsNoLease)
	sec := h.r.debugSection().(map[string]any)
	if sec["failedInARow"] != 1 || sec["pending"] != false {
		t.Fatalf("a refused reassociate must count as a failed attempt, got %v", sec)
	}
}

func TestLeaseRecoveryUnsupportedChassisSaysSoOnce(t *testing.T) {
	h := newLeaseHarness()
	h.tick(0, leaseObservation{}) // no wlan interface: coprocessor chassis
	h.tick(time.Hour, leaseObservation{})
	if len(h.wpa.calls) != 0 {
		t.Fatalf("no wlan interface must mean no wpa_cli, got %v", h.wpa.calls)
	}
	if sec := h.r.debugSection().(map[string]any); sec["supported"] != false {
		t.Fatalf("want supported=false, got %v", sec)
	}

	h2 := newLeaseHarness()
	h2.wpa.err = errWPAMissing
	h2.tick(0, obsNoLease)
	h2.tick(10*time.Minute, obsNoLease)
	h2.tick(time.Hour, obsNoLease)
	if len(h2.wpa.calls) != 1 {
		t.Fatalf("a missing wpa_cli must be probed once and then left alone, got %v", h2.wpa.calls)
	}
	if sec := h2.r.debugSection().(map[string]any); sec["supported"] != false {
		t.Fatalf("want supported=false without wpa_cli, got %v", sec)
	}
}

func TestLeaseVerdict(t *testing.T) {
	cases := []struct {
		name        string
		wifiV4      []string
		gw, gwIface string
		arp         string
		other       bool
		want        bool
		noCarrier   bool
	}{
		{"healthy", []string{"192.0.2.10"}, "192.0.2.1", "wlan0", "reachable", false, true, false},
		{"idle gateway absent from arp is fine", []string{"192.0.2.10"}, "192.0.2.1", "wlan0", "absent", false, true, false},
		{"field case: address gone", nil, "", "", "unknown", false, false, false},
		{"link-local fallback only", []string{"169.254.3.4"}, "", "", "unknown", false, false, false},
		{"address but no default route", []string{"192.0.2.10"}, "", "", "unknown", false, false, false},
		{"gateway does not answer", []string{"192.0.2.10"}, "192.0.2.1", "wlan0", "incomplete", false, false, false},
		{"cable carries the box", nil, "192.0.2.1", "eth0", "reachable", true, true, false},
		{"no carrier, address and route kept, gateway aged out of arp", []string{"192.0.2.10"}, "192.0.2.1", "wlan0", "absent", false, false, true},
		{"no carrier on wifi but cable carries the box", nil, "192.0.2.1", "eth0", "reachable", true, true, true},
	}
	for _, c := range cases {
		got, why := leaseVerdict("wlan0", !c.noCarrier, c.wifiV4, c.gw, c.gwIface, c.arp, c.other)
		if got != c.want {
			t.Errorf("%s: got %v (%s), want %v", c.name, got, why, c.want)
		}
	}
}

func TestParseWPAStatus(t *testing.T) {
	st := parseWPAStatus(wpaStatusAssociated)
	if st.State != "COMPLETED" || st.Mode != "station" || st.ID != "0" || st.SSID == "" || st.BSSID != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("parse: %+v", st)
	}
}

func TestHostapdRunning(t *testing.T) {
	dir := t.TempDir()
	mk := func(pid, comm string) {
		p := dir + "/" + pid
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p+"/comm", []byte(comm+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("1", "init")
	mk("200", "wpa_supplicant")
	if hostapdRunning(dir) {
		t.Fatal("no hostapd yet")
	}
	mk("300", "hostapd")
	if !hostapdRunning(dir) {
		t.Fatal("hostapd should be detected")
	}
}

// ---- carrier loss: the supplicant gave up ----------------------------------

const wpaStatusDisconnected = "wpa_state=DISCONNECTED\naddress=aa:bb:cc:dd:ee:00\n"

const wpaListOneNetwork = "network id / ssid / bssid / flags\n0\texample-network\tany\t\n"

// obsNoCarrier is the field case: the association is gone, the address and
// route are still on the interface.
var obsNoCarrier = leaseObservation{Iface: "wlan0", Carrier: false, HasLease: false, Reason: "wlan0 has no carrier (not associated)"}

// recordingLog collects every log line at Info and above.
type recordingLog struct{ lines []string }

func (l *recordingLog) Write(p []byte) (int, error) {
	l.lines = append(l.lines, string(p))
	return len(p), nil
}

func (l *recordingLog) count(substr string) int {
	n := 0
	for _, s := range l.lines {
		if strings.Contains(s, substr) {
			n++
		}
	}
	return n
}

func newCarrierHarness(status string) (*leaseHarness, *recordingLog) {
	h := newLeaseHarness()
	h.wpa.status = status
	h.wpa.reply = map[string]string{"list_networks": wpaListOneNetwork}
	rec := &recordingLog{}
	h.r.logger = slog.New(slog.NewTextHandler(rec, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return h, rec
}

func TestLeaseRecoveryReconnectsAfterTenMinutesWithoutCarrier(t *testing.T) {
	h, _ := newCarrierHarness(wpaStatusDisconnected)
	h.tick(0, obsLease)
	h.tick(5*time.Minute, obsNoCarrier) // association lost: both clocks start
	for i := 0; i < 1; i++ {            // 5 min without carrier
		h.tick(5*time.Minute, obsNoCarrier)
	}
	if len(h.wpa.calls) != 0 {
		t.Fatalf("under %v without carrier STR must not even ask wpa_cli, got %v", carrierLossThreshold, h.wpa.calls)
	}
	h.tick(5*time.Minute, obsNoCarrier) // 10 min
	if n := h.wpa.count("reconnect"); n != 1 {
		t.Fatalf("want one reconnect after %v without carrier, got %d (calls %v)", carrierLossThreshold, n, h.wpa.calls)
	}
	for _, c := range h.wpa.calls {
		for _, banned := range []string{"remove_network", "add_network", "select_network", "enable_network", "save_config", "reconfigure", "set_network", "disable_network", "reassociate", "blacklist"} {
			if strings.Contains(c, banned) {
				t.Fatalf("the first carrier recovery must be a plain reconnect, ran %q", c)
			}
		}
	}
	sec := h.r.debugSection().(map[string]any)
	hist := sec["history"].([]leaseAttempt)
	if len(hist) != 1 || hist[0].Kind != attemptReconnect || hist[0].WPAState != "DISCONNECTED" ||
		hist[0].Command != "reconnect" || hist[0].NoCarrierMin != 10 || hist[0].Outcome != "pending" {
		t.Fatalf("history after the reconnect: %+v", hist)
	}
	if sec["wpaStateWithoutCarrier"] != "DISCONNECTED" || sec["carrierThresholdMin"] != 10 {
		t.Fatalf("debug section during the outage: %v", sec)
	}

	// Associated again, the firmware's DHCP client renews the lease.
	h.tick(5*time.Minute, obsLease)
	sec = h.r.debugSection().(map[string]any)
	hist = sec["history"].([]leaseAttempt)
	if hist[0].Outcome != "lease back" || sec["recovered"] != 1 || sec["failedInARow"] != 0 {
		t.Fatalf("after the association came back: %v", sec)
	}
	if _, ok := sec["noCarrierForSec"]; ok {
		t.Fatalf("carrier clock must reset once associated: %v", sec)
	}
}

func TestLeaseRecoveryReconnectAlsoActsOnInactive(t *testing.T) {
	h, _ := newCarrierHarness("wpa_state=INACTIVE\n")
	h.tick(0, obsNoCarrier)
	for i := 0; i < 2; i++ {
		h.tick(5*time.Minute, obsNoCarrier)
	}
	if n := h.wpa.count("reconnect"); n != 1 {
		t.Fatalf("INACTIVE means the supplicant gave up, want a reconnect, got %d (calls %v)", n, h.wpa.calls)
	}
}

// TestLeaseRecoveryReassociatesASupplicantStuckOnCompleted is the field case
// of discussion #2476 (SoundTouch 10, agent v1.20.0, bundle 2026-12-17): the
// interface had no carrier for 35 minutes, the speaker was gone from the
// network, and wpa_supplicant still said COMPLETED. The watcher took that for
// "still trying" and stood down until the owner pulled the plug.
func TestLeaseRecoveryReassociatesASupplicantStuckOnCompleted(t *testing.T) {
	h, logs := newCarrierHarness(wpaStatusAssociated)
	h.tick(0, obsLease)
	h.tick(5*time.Minute, obsNoCarrier)
	for i := 0; i < 5; i++ { // 25 min without carrier
		h.tick(5*time.Minute, obsNoCarrier)
	}
	if n := h.wpa.count("re"); n != 0 {
		t.Fatalf("under %v a supplicant that reports itself connected is left alone, got %v", carrierStuckThreshold, h.wpa.calls)
	}
	h.tick(5*time.Minute, obsNoCarrier) // 30 min
	// "reconnect" is a no-op for a supplicant that believes it is connected.
	if n := h.wpa.count("reassociate"); n != 1 || h.wpa.count("reconnect") != 0 {
		t.Fatalf("want one reassociate and no reconnect, calls %v", h.wpa.calls)
	}
	if n := logs.count("still trying on its own"); n != 0 {
		t.Fatalf("a supplicant that says COMPLETED without a carrier is not trying: %v", logs.lines)
	}
	hist := h.r.debugSection().(map[string]any)["history"].([]leaseAttempt)
	if len(hist) != 1 || hist[0].WPAState != "COMPLETED" || hist[0].Command != "reassociate" || hist[0].NoCarrierMin != 30 {
		t.Fatalf("history after the reassociate: %+v", hist)
	}
	h.tick(5*time.Minute, obsLease)
	if sec := h.r.debugSection().(map[string]any); sec["recovered"] != 1 {
		t.Fatalf("after the association came back: %v", sec)
	}
}

func TestLeaseRecoveryLeavesAScanningSupplicantAloneAndLogsItOnce(t *testing.T) {
	for _, state := range []string{"SCANNING", "ASSOCIATING", "AUTHENTICATING", "4WAY_HANDSHAKE"} {
		t.Run(state, func(t *testing.T) {
			h, logs := newCarrierHarness("wpa_state=" + state + "\n")
			h.tick(0, obsNoCarrier)
			for i := 0; i < 24; i++ { // two hours
				h.tick(5*time.Minute, obsNoCarrier)
			}
			for _, c := range h.wpa.calls {
				if !strings.HasSuffix(c, " status") {
					t.Fatalf("a supplicant that is still trying (%s) must only be read, ran %q", state, c)
				}
			}
			if n := logs.count("still trying on its own, not acting"); n != 1 {
				t.Fatalf("want the %s state logged once at Info, got %d lines", state, n)
			}
			if n := logs.count("wpaState=" + state); n != 1 {
				t.Fatalf("the Info line must name the state %s: %v", state, logs.lines)
			}
			if got := h.r.debugSection().(map[string]any)["wpaStateWithoutCarrier"]; got != state {
				t.Fatalf("debug section should show the state, got %v", got)
			}
		})
	}
}

func TestLeaseRecoveryLogsAChangedSupplicantStateRateLimited(t *testing.T) {
	h, logs := newCarrierHarness("wpa_state=SCANNING\n")
	h.tick(0, obsNoCarrier)
	for i := 0; i < 6; i++ {
		h.tick(5*time.Minute, obsNoCarrier) // 30 min: SCANNING logged
	}
	h.wpa.status = "wpa_state=ASSOCIATING\n"
	h.tick(5*time.Minute, obsNoCarrier) // changed, but inside the log gap
	h.wpa.status = "wpa_state=SCANNING\n"
	h.tick(5*time.Minute, obsNoCarrier)
	if n := logs.count("still trying on its own"); n != 1 {
		t.Fatalf("state changes inside %v must not add lines, got %d", wpaStateLogGap, n)
	}
	h.wpa.status = "wpa_state=ASSOCIATING\n"
	for i := 0; i < 6; i++ {
		h.tick(5*time.Minute, obsNoCarrier)
	}
	if n := logs.count("wpaState=ASSOCIATING"); n != 1 {
		t.Fatalf("a changed state must be logged once the gap has passed, got %d (%v)", n, logs.lines)
	}
}

func TestLeaseRecoveryNoCarrierHandsOff(t *testing.T) {
	cases := []struct {
		name   string
		status string
		nets   string
		setup  bool
		busy   bool
	}{
		{"setup mode", wpaStatusDisconnected, wpaListOneNetwork, true, false},
		{"str wifi change running", wpaStatusDisconnected, wpaListOneNetwork, false, true},
		{"access point mode", "wpa_state=DISCONNECTED\nmode=AP\n", wpaListOneNetwork, false, false},
		{"no configured network", wpaStatusDisconnected, "network id / ssid / bssid / flags\n", false, false},
		{"only a disabled network", wpaStatusDisconnected, "network id / ssid / bssid / flags\n0\texample-network\tany\t[DISABLED]\n", false, false},
		{"radio switched off", "wpa_state=INTERFACE_DISABLED\n", wpaListOneNetwork, false, false},
		{"stuck on COMPLETED in setup mode", wpaStatusAssociated, wpaListOneNetwork, true, false},
		{"stuck on COMPLETED as access point", "wpa_state=COMPLETED\nmode=AP\n", wpaListOneNetwork, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, _ := newCarrierHarness(c.status)
			h.wpa.reply["list_networks"] = c.nets
			h.setup, h.busy = c.setup, c.busy
			h.tick(0, obsNoCarrier)
			for i := 0; i < 12; i++ {
				h.tick(5*time.Minute, obsNoCarrier)
			}
			if n := h.wpa.count("reconnect") + h.wpa.count("reassociate"); n != 0 {
				t.Fatalf("must not touch the radio (%s), calls %v", c.name, h.wpa.calls)
			}
			if (c.setup || c.busy) && len(h.wpa.calls) != 0 {
				t.Fatalf("setup or an STR Wi-Fi change must keep STR off wpa_cli entirely, got %v", h.wpa.calls)
			}
		})
	}
}

func TestLeaseRecoveryNoCarrierBriefOutageIsLeftToTheFirmware(t *testing.T) {
	h, _ := newCarrierHarness(wpaStatusDisconnected)
	h.tick(0, obsLease)
	for i := 0; i < 2; i++ {
		h.tick(5*time.Minute, obsNoCarrier)
	}
	h.tick(5*time.Minute, obsLease) // back by itself after 10 min
	for i := 0; i < 2; i++ {        // a new loss: clock restarted
		h.tick(5*time.Minute, obsNoCarrier)
	}
	if len(h.wpa.calls) != 0 {
		t.Fatalf("losses shorter than %v must not run wpa_cli, got %v", carrierLossThreshold, h.wpa.calls)
	}
}

func TestLeaseRecoveryReconnectBackoffAndEscalation(t *testing.T) {
	h, _ := newCarrierHarness(wpaStatusDisconnected)
	start := h.clock
	h.tick(0, obsNoCarrier)
	var times []time.Time
	var cmds []string
	last := 0
	for i := 0; i < 12*12; i++ { // 12 hours, the association never comes back
		h.tick(5*time.Minute, obsNoCarrier)
		n := h.wpa.count("reconnect") + h.wpa.count("reassociate")
		if n != last {
			last = n
			times = append(times, h.clock)
			cmds = append(cmds, h.wpa.calls[len(h.wpa.calls)-1])
		}
	}
	if len(times) < 4 || len(times) > 8 {
		t.Fatalf("want between 4 and 8 attempts in 12 h, got %d", len(times))
	}
	if times[0].Sub(start) < carrierLossThreshold {
		t.Fatalf("first attempt came %v into the loss, before %v", times[0].Sub(start), carrierLossThreshold)
	}
	for i := 1; i < len(times); i++ {
		gap := times[i].Sub(times[i-1])
		if i == 1 {
			if gap != leaseSecondGap {
				t.Fatalf("the reassociate after a reconnect that did not help came %v later, want %v", gap, leaseSecondGap)
			}
			continue
		}
		if gap < leaseAttemptGap {
			t.Fatalf("attempts %d and %d only %v apart", i, i+1, gap)
		}
		if i >= leaseBackoffAfter && gap < leaseBackoffGap {
			t.Fatalf("attempt %d came %v after the previous one; after %d failures the gap must be >= %v",
				i+1, gap, leaseBackoffAfter, leaseBackoffGap)
		}
	}
	if cmds[0] != "wlan0 reconnect" {
		t.Fatalf("the first attempt must be a reconnect, got %q", cmds[0])
	}
	for _, c := range cmds[1:] {
		if c != "wlan0 reassociate" {
			t.Fatalf("after a reconnect that did not help the next attempts reassociate, got %v", cmds)
		}
	}
	sec := h.r.debugSection().(map[string]any)
	if sec["backoff"] != true {
		t.Fatalf("debug section should report back-off, got %v", sec)
	}
	hist := sec["history"].([]leaseAttempt)
	if hist[0].Outcome != "still not associated" {
		t.Fatalf("judged attempts should read still not associated: %+v", hist)
	}

	// The association comes back long after the last attempt was judged:
	// the reconnect run is over, the back-off resets.
	h.tick(5*time.Minute, obsNoLease)
	if sec := h.r.debugSection().(map[string]any); sec["failedInARow"] != 0 || sec["backoff"] != false {
		t.Fatalf("an association that came back must reset the back-off: %v", sec)
	}
}

func TestLeaseRecoveryReconnectJudgedAssociatedAgainWithoutLease(t *testing.T) {
	h, _ := newCarrierHarness(wpaStatusDisconnected)
	h.tick(0, obsNoCarrier)
	for i := 0; i < 2; i++ {
		h.tick(5*time.Minute, obsNoCarrier)
	}
	if n := h.wpa.count("reconnect"); n != 1 {
		t.Fatalf("want a reconnect, got %d", n)
	}
	// Associated again, DHCP not done yet: the reconnect did its job and the
	// reassociate path takes over on its own clock.
	h.tick(5*time.Minute, obsNoLease)
	sec := h.r.debugSection().(map[string]any)
	hist := sec["history"].([]leaseAttempt)
	if hist[0].Outcome != "associated again" || sec["recovered"] != 1 || sec["failedInARow"] != 0 {
		t.Fatalf("judgement of a reconnect that brought the association back: %v", sec)
	}
}

func TestEnabledNetworks(t *testing.T) {
	cases := map[string]int{
		"":                                    0,
		"OK\n":                                0,
		"network id / ssid / bssid / flags\n": 0,
		wpaListOneNetwork:                     1,
		"network id / ssid / bssid / flags\n0\ta\tany\t[CURRENT]\n1\tb\tany\t[DISABLED]\n": 1,
		"network id / ssid / bssid / flags\r\n0\ta\tany\t[DISABLED]\r\n":                   0,
	}
	for in, want := range cases {
		if got := enabledNetworks(in); got != want {
			t.Errorf("enabledNetworks(%q) = %d, want %d", in, got, want)
		}
	}
}

// The lines about a missing carrier carry what wpa_supplicant logged about the
// outage (#2879: "reconnect" was accepted and nothing showed whether the
// speaker then tried).
func TestLeaseRecoveryCarriesTheSupplicantsOwnReason(t *testing.T) {
	var out strings.Builder
	h := newLeaseHarness()
	h.r.logger = slog.New(slog.NewTextHandler(&out, nil))
	h.r.dropAttrs = func(iface string) []any { return []any{"lostReason", 3, "connectAttempts", 0} }
	h.wpa.status = "wpa_state=DISCONNECTED\n"
	h.wpa.reply = map[string]string{"list_networks": "network id / ssid / bssid / flags\n0\texample-network\tany\t\n"}
	gone := leaseObservation{Iface: "wlan0", Reason: "wlan0 has no carrier (not associated)"}
	for i := 0; i < 9; i++ {
		h.tick(5*time.Minute, gone)
	}
	for _, want := range []string{"no usable address", "asked it to connect again", "still not associated after the reconnect"} {
		found := false
		for _, l := range strings.Split(out.String(), "\n") {
			found = found || strings.Contains(l, want) && strings.Contains(l, "lostReason=3 connectAttempts=0")
		}
		if !found {
			t.Errorf("no %q line with the reason:\n%s", want, out.String())
		}
	}
	h.tick(5*time.Minute, obsNoLease)
	if r := h.r.lossAttrs(obsNoLease); r != nil {
		t.Errorf("an associated speaker has no loss to report, got %v", r)
	}
}

const scanListHome = "bssid / frequency / signal level / flags / ssid\n" +
	"aa:bb:cc:dd:ee:01\t2462\t-61\t[WPA2-PSK-CCMP][ESS]\texample-network\n" +
	"aa:bb:cc:dd:ee:02\t5580\t-44\t[WPA2-PSK-CCMP][ESS]\texample-network\n" +
	"aa:bb:cc:dd:ee:03\t2412\t-50\t[WPA2-PSK-CCMP][ESS]\texample-network\n" +
	"aa:bb:cc:dd:ee:04\t2437\t-30\t[WPA2-PSK-CCMP][ESS]\tneighbour\n" +
	"aa:bb:cc:dd:ee:05\t2437\t-70\t[WPA2-PSK-CCMP][ESS]\t\n" +
	"aa:bb:cc:dd:ee:06\t2437\t-71\t[WPA2-PSK-CCMP][ESS]\t\\x00\\x00\n"

func TestParseWifiSight(t *testing.T) {
	own := ownNetworks(wpaListOneNetwork + "1\tneighbour\tany\t[DISABLED]\n")
	if len(own) != 1 {
		t.Fatalf("only the enabled network is the speaker's own, got %v", own)
	}
	if got, want := parseWifiSight(scanListHome, own), (wifiSight{Visible: true, Dbm24: -50, Dbm5: -44, Seen: 6, Hidden: 2}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got, want := parseWifiSight(scanListHome, []string{"elsewhere"}), (wifiSight{Seen: 6, Hidden: 2}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := parseWifiSight("bssid / frequency / signal level / flags / ssid\n", own); got != (wifiSight{}) {
		t.Errorf("an empty list: %+v", got)
	}
}

// The whole order for a speaker without association: nothing for ten minutes,
// reconnect, a look at what the radio sees once that failed, reassociate five
// minutes later, another look, and no name or address in the log.
func TestLeaseRecoveryOrderOfStepsWithoutCarrier(t *testing.T) {
	h, _ := newCarrierHarness(wpaStatusDisconnected)
	var out strings.Builder
	h.r.logger = slog.New(slog.NewTextHandler(&out, nil))
	h.wpa.reply["scan_results"] = scanListHome
	h.tick(0, obsLease)
	const early = 5*time.Minute - 5*time.Millisecond
	for i := 0; i < 5; i++ {
		h.tick(early, obsNoCarrier)
	}
	var acts []string
	for _, c := range h.wpa.calls {
		acts = append(acts, strings.TrimPrefix(c, "wlan0 "))
	}
	want := "status list_networks reconnect scan_results status list_networks reassociate scan_results"
	if got := strings.Join(acts, " "); got != want {
		t.Fatalf("steps:\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(out.String(), `ownNetworkVisible=true on24GHz="-50 dBm" on5GHz="-44 dBm" networksSeen=6 hiddenSeen=2`) {
		t.Errorf("the log lacks what the radio saw:\n%s", out.String())
	}
	sec := h.r.debugSection().(map[string]any)
	if s := sec["history"].([]leaseAttempt)[0].Sight; s == nil || !s.Visible {
		t.Errorf("the debug section lacks it: %+v", sec["history"])
	}
	for _, bad := range []string{"example-network", "neighbour", "aa:bb"} {
		if strings.Contains(out.String(), bad) {
			t.Errorf("%q is in the log", bad)
		}
	}
}

// A router that is off over night: two quick attempts, then the slow clock.
func TestLeaseRecoveryRouterOffOverNight(t *testing.T) {
	h, _ := newCarrierHarness(wpaStatusDisconnected)
	h.wpa.reply["scan_results"] = "bssid / frequency / signal level / flags / ssid\n"
	for i := 0; i <= 10*12; i++ {
		h.tick(5*time.Minute, obsNoCarrier)
	}
	n := h.wpa.count("reconnect") + h.wpa.count("reassociate")
	if n != 7 { // after 10, 15 and 45 minutes, then every two hours
		t.Errorf("%d attempts in ten hours, want 7", n)
	}
	if looks := h.wpa.count("scan_results"); looks != n {
		t.Errorf("%d looks at the scan list for %d failed attempts", looks, n)
	}
	for _, c := range h.wpa.calls {
		for _, banned := range []string{"network ", "select", "enable", "disable", "save", "reconfigure"} {
			if strings.Contains(c, banned) {
				t.Fatalf("ran %q", c)
			}
		}
	}
}

// A speaker on a cable has no use for its Wi-Fi, also while the router is off
// and the cable carries no address.
func TestLeaseRecoveryLeavesASpeakerOnACableAlone(t *testing.T) {
	h, _ := newCarrierHarness(wpaStatusDisconnected)
	wired := obsNoCarrier
	wired.Cable = true
	for i := 0; i < 24; i++ {
		h.tick(5*time.Minute, wired)
	}
	if len(h.wpa.calls) != 0 {
		t.Errorf("ran %v", h.wpa.calls)
	}
}

// The look at the scan list keeps its hands off in the same cases as the
// attempts.
func TestLeaseRecoveryDoesNotLookAroundDuringSetupOrAWifiChange(t *testing.T) {
	for _, set := range []func(*leaseHarness){func(h *leaseHarness) { h.setup = true }, func(h *leaseHarness) { h.busy = true }} {
		h, _ := newCarrierHarness(wpaStatusDisconnected)
		h.wpa.reply["scan_results"] = scanListHome
		for i := 0; i < 3; i++ { // the reconnect went out on the last one
			h.tick(5*time.Minute, obsNoCarrier)
		}
		set(h)
		h.tick(5*time.Minute, obsNoCarrier)
		if h.wpa.count("reconnect") != 1 || h.wpa.count("scan_results") != 0 || h.wpa.count("reassociate") != 0 {
			t.Errorf("calls %v", h.wpa.calls)
		}
	}
}

// A connection that came back between two ticks and was lost again starts the
// ten minutes over; the ticks alone would not show it.
func TestLeaseRecoveryCountsFromTheLastLoss(t *testing.T) {
	h, _ := newCarrierHarness(wpaStatusDisconnected)
	down := h.clock.Add(8 * time.Minute)
	h.r.carrier = func(string) carrierView { return carrierView{Known: true, DownSince: down} }
	for i := 0; i < 4; i++ { // the last one is 12 minutes after the new loss
		h.tick(5*time.Minute, obsNoCarrier)
		if h.clock.Sub(down) < 9*time.Minute && len(h.wpa.calls) != 0 {
			t.Fatalf("acted %v after the loss: %v", h.clock.Sub(down), h.wpa.calls)
		}
	}
	if h.wpa.count("reconnect") != 1 {
		t.Errorf("no reconnect %v after the loss: %v", h.clock.Sub(down), h.wpa.calls)
	}
}
