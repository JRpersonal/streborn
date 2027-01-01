package main

// Wi-Fi lease recovery: a speaker that stays associated but gets no address.
//
// Field case (SoundTouch 10, TI wl18xx, agent v1.3.0, bundle 2026-11-02): after
// 28 h of uptime the network forensics logged "LAN IP disappeared; default
// gateway fell out of the ARP table" and the box never came back on its own.
// A day later its syslog still showed the radio associated (WIFI_STATION_
// CONNECTED, -65 dBm, group rekeys with the access point completing normally)
// while the firmware's own DHCP client (NetManager's udhcpc on wlan0) sent a
// DISCOVER every three seconds into silence. The owner re-ran setup, the box
// joined a DIFFERENT access point of the same mesh network and got its address
// at once.
//
// So the radio link was fine and the access point it was stuck on had stopped
// passing its DHCP traffic. Nothing on the box ever reconsiders the access
// point while the association holds, so the state can last indefinitely.
//
// The recovery is the smallest lever that reaches it: ask the running
// wpa_supplicant to reassociate. That makes it scan, pick the best access point
// again and re-run the handshake, and the firmware's DHCP client starts over on
// the fresh association. From the second attempt on, the access point the box
// was stuck on is first put on the supplicant's in-memory ignore list, so a
// mesh can hand it to another node. That list is self-clearing inside
// wpa_supplicant (when no other candidate is found it clears it and retries),
// so a single-AP home simply reassociates to the same one, and STR clears the
// entry again as soon as the lease is back.
//
// A second, rarer state is a speaker that lost the association itself and
// never got it back (stepNoCarrier): the interface has no carrier, the
// supplicant sits in DISCONNECTED or INACTIVE and nothing on the box asks it
// to try again. Measured on an ST10 (rhino, wpa_supplicant 2.5-devel under
// NetManager): after "wpa_cli disconnect" the supplicant stayed DISCONNECTED
// with carrier 0 and the network still enabled for a full minute, NetManager
// did not step in, and "wpa_cli reconnect" had it COMPLETED again within
// seconds and the firmware's DHCP client renewed the address at once. After
// carrierLossThreshold STR sends that reconnect, and leaseSecondGap later the
// stronger reassociate if it did not help.
//
// The same loss also comes with a supplicant that never noticed it (ST10,
// agent v1.20.0, bundle 2026-12-17, discussion #2476): no carrier for 35
// minutes, the speaker gone from the network, and wpa_state still COMPLETED.
// COMPLETED without a carrier is not "still trying", so after
// carrierStuckThreshold STR asks for a reassociation; "reconnect" does nothing there.
//
// Hands-off rules, because the radio belongs to the firmware:
//   - never touches /etc/wpa_supplicant.conf, never adds, removes, enables or
//     selects a network, never touches the setup access point;
//   - reassociates only while wpa_supplicant reports COMPLETED in station mode
//     on a configured network and the interface has carrier;
//   - reconnects only while the interface has had no carrier for
//     carrierLossThreshold and the supplicant reports DISCONNECTED or
//     INACTIVE, or for carrierStuckThreshold and it reports a COMPLETED the
//     interface contradicts (never while it is still
//     SCANNING, AUTHENTICATING, ASSOCIATING or in a handshake) in station
//     mode, and an enabled configured network exists; never while a network
//     cable is connected;
//   - neither while the speaker is in its own setup (hostapd /
//     setupAPUpdated / source SETUP) or an STR Wi-Fi change is running;
//   - only after the lease has been missing for leaseLossThreshold;
//   - the second attempt, the one that puts the stuck access point on the
//     ignore list or follows a reconnect with a reassociation, comes
//     leaseSecondGap after the first one failed;
//     otherwise at most once per leaseAttemptGap, and once per leaseBackoffGap after
//     leaseBackoffAfter attempts in a row that did not bring the lease back.
//
// Cost: it rides the existing 5-minute network forensics tick. A healthy tick is
// two os.Stat calls, two /proc reads and one interface lookup, no exec and no
// log line above Debug. wpa_cli runs only once a decision is due. State lives in
// memory only (no NAND write); every attempt and its outcome is logged at WARN
// and exposed as the wifi_lease_recovery debug section. How long an outage
// really lasted comes from the kernel's carrier changes (carrierwatch.go), not
// from the tick spacing; without them the log gives the tick bounds.

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// leaseLossThreshold is how long the speaker must have been without a
	// usable lease before STR touches the association. Long enough that a
	// router reboot or a slow DHCP server sorts itself out first.
	leaseLossThreshold = 10 * time.Minute
	// leaseAttemptGap is the minimum gap between two reassociations.
	leaseAttemptGap = 30 * time.Minute
	// leaseSecondGap is the gap between the first attempt and the second. The first is plain and can land on the same silent access
	// point; the second is the one that avoids it, so there is no point in
	// leaving the speaker offline for leaseAttemptGap before trying it
	// (SoundTouch 20, agent v1.26.1, bundle 2026-12-28, issue #2879: the
	// plain one failed after 15 minutes and the owner pulled the plug before
	// the second was due). The same goes for a plain reconnect of a speaker
	// without association: wpa_supplicant answers OK to it and does nothing
	// unless it was told to disconnect, and only the second attempt, a
	// reassociate, makes it try in any state (same issue, agent v1.26.2: the
	// reconnect changed nothing and the second attempt never came).
	leaseSecondGap = 5 * time.Minute
	// leaseTickSlack is taken off every wait that is a multiple of the tick:
	// a tick that comes a few milliseconds early would otherwise miss it and
	// cost a whole leaseCheckEvery more.
	leaseTickSlack = 30 * time.Second
	// leaseBackoffAfter attempts in a row without a lease switch the gap to
	// leaseBackoffGap: whatever is wrong is not something a reassociation
	// fixes, and the radio should be left alone most of the time.
	leaseBackoffAfter = 3
	leaseBackoffGap   = 2 * time.Hour
	// leaseHistoryLen bounds the attempt history kept for the debug section.
	leaseHistoryLen = 8
	// carrierLossThreshold is how long the Wi-Fi interface must have been
	// without carrier (not associated at all) before STR asks a supplicant
	// that has stopped trying to reconnect. A lost association is first the
	// firmware's own business: in the logs at hand it is back within seconds
	// when the firmware manages it at all. It was half an hour up to v1.26.4,
	// and the outages of #2879 lasted about that long without STR's help.
	carrierLossThreshold = 10 * time.Minute
	// carrierStuckThreshold is the same for a supplicant that still reports
	// COMPLETED: its word against the interface's, so it gets longer.
	carrierStuckThreshold = 30 * time.Minute
	// wpaStateLogGap rate-limits the Info line that records what a supplicant
	// that is still trying on its own is doing during a long carrier loss.
	wpaStateLogGap = 30 * time.Minute
)

// Attempt kinds in the history.
const (
	attemptReassociate = "reassociate" // associated, no lease
	attemptReconnect   = "reconnect"   // not associated, supplicant gave up
)

// leaseObservation is one cheap reading of the Wi-Fi lease, taken without exec.
type leaseObservation struct {
	Iface    string // the wpa_supplicant interface, "" when this chassis has none
	Carrier  bool   // IFF_RUNNING on Iface
	Cable    bool   // a network cable is connected (an eth interface has carrier)
	HasLease bool   // the speaker has a usable IPv4 path to its gateway
	Reason   string // why HasLease is false (or what makes it true), for the log
}

// wpaStatus is the parsed part of "wpa_cli status" the decision needs.
type wpaStatus struct {
	State string // wpa_state
	Mode  string // mode (station / AP / ...), "" on supplicants that omit it
	SSID  string // only checked for presence, never logged or exposed
	ID    string // network id; present when a configured network is selected
	BSSID string // only used as an argument to the ignore list, never logged
}

// wpaStuck reports whether a wpa_state read while the interface has had no
// carrier for carrierLossThreshold means the supplicant missed the loss: it
// believes the connection stands and so never looks for another one.
func wpaStuck(state string) bool { return state == "COMPLETED" }

// parseWPAStatus reads the key=value lines of "wpa_cli status".
func parseWPAStatus(raw string) wpaStatus {
	var st wpaStatus
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "wpa_state":
			st.State = v
		case "mode":
			st.Mode = v
		case "ssid":
			st.SSID = v
		case "id":
			st.ID = v
		case "bssid":
			st.BSSID = v
		}
	}
	return st
}

// enabledNetworks counts the configured networks in "wpa_cli list_networks"
// output that are not disabled. The header line and anything that does not
// start with a numeric network id are skipped.
func enabledNetworks(raw string) int {
	n := 0
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) < 2 || f[0] == "" || strings.Trim(f[0], "0123456789") != "" {
			continue
		}
		if len(f) >= 4 && strings.Contains(f[3], "[DISABLED]") {
			continue
		}
		n++
	}
	return n
}

// wpaGaveUp reports whether a wpa_state means the supplicant is not trying to
// connect any more. SCANNING, AUTHENTICATING, ASSOCIATING, ASSOCIATED,
// 4WAY_HANDSHAKE and GROUP_HANDSHAKE mean it still is; INTERFACE_DISABLED
// means the radio was switched off on purpose.
func wpaGaveUp(state string) bool {
	return state == "DISCONNECTED" || state == "INACTIVE"
}

// wpaCommandOK reports whether a wpa_cli control command was accepted. wpa_cli
// exits 0 even for "FAIL" and "UNKNOWN COMMAND", so the output decides.
func wpaCommandOK(out string, err error) bool {
	return err == nil && strings.TrimSpace(out) == "OK"
}

// leaseAttempt is one reassociation, kept for the debug section.
type leaseAttempt struct {
	At           time.Time `json:"at"`
	Kind         string    `json:"kind"` // reassociate | reconnect
	NoLeaseMin   int       `json:"noLeaseMin"`
	NoCarrierMin int       `json:"noCarrierMin,omitempty"`
	WPAState     string    `json:"wpaState,omitempty"` // the supplicant state the reconnect answered
	Command      string    `json:"command,omitempty"`  // reconnect attempts: the wpa_cli command sent
	IgnoredAP    bool      `json:"ignoredStuckAP"`     // the stuck AP was put on the ignore list first
	CommandOK    bool      `json:"commandOK"`
	// Outcome: pending | lease back | associated again | still no lease |
	// still not associated | command failed
	Outcome     string `json:"outcome"`
	OutcomeAtIn int    `json:"outcomeAfterSec,omitempty"`
	// Sight is what the radio saw when the attempt was judged a failure.
	Sight *wifiSight `json:"radioSees,omitempty"`
}

// leaseRecovery holds the in-memory state of the watcher. All decisions go
// through check, which is pure apart from the injected seams.
type leaseRecovery struct {
	logger *slog.Logger
	now    func() time.Time
	// observe reads the lease state (no exec).
	observe func() leaseObservation
	// wpa runs "wpa_cli -i <iface> args..." and returns its output. errWPAMissing
	// means there is no wpa_cli on this speaker.
	wpa func(iface string, args ...string) (string, error)
	// inSetup reports whether the speaker is in its own setup mode.
	inSetup func() bool
	// wlanBusy reports whether an STR Wi-Fi change is running right now.
	wlanBusy func() bool

	mu sync.Mutex
	// unsupported is set once this chassis turned out to have nothing to act
	// on; it is logged once and the watcher goes quiet.
	unsupported string
	// noLeaseSince is the first tick of the current lease-less stretch.
	noLeaseSince time.Time
	lastAttempt  time.Time
	// pending is true between an attempt and the next tick that judges it.
	pending bool
	// failedInARow counts attempts that did not bring the lease back.
	failedInARow int
	attempts     int
	recovered    int
	// ignoredBSSID is set while STR keeps an access point on the
	// supplicant's ignore list, so it can be cleared once the lease is back.
	ignoredBSSID bool
	ignoredIface string
	lastSkip     string
	history      []leaseAttempt
	// noCarrierSince is the first tick of the current stretch without
	// carrier on the Wi-Fi interface.
	noCarrierSince time.Time
	// lastWPAState is the supplicant state last read during a carrier loss,
	// loggedWPAState / loggedWPAAt the one last written at Info and when.
	lastWPAState   string
	loggedWPAState string
	loggedWPAAt    time.Time
	// lastCarrierTick and lastNoCarrierTick are the last ticks that saw the
	// interface with and without carrier: the bounds of an outage when the
	// carrier listener has nothing.
	lastCarrierTick   time.Time
	lastNoCarrierTick time.Time
	// carrier reads the kernel's carrier changes (carrierwatch.go); nil or
	// an unknown view means only the ticks are known.
	carrier func(iface string) carrierView
	// outagesReportedTo is the end of the last outage already logged, so
	// each one is written once.
	outagesReportedTo time.Time
	// lastCarrierIface is the Wi-Fi interface of the last tick, for the
	// debug section's carrier view.
	lastCarrierIface string
	// dropAttrs says what wpa_supplicant logged about the outage iface is in
	// (boxlog/wifidrop.go), for the lines about a missing carrier; nil when
	// the speaker's log is not read.
	dropAttrs func(iface string) []any
	// ownNetworks are the enabled networks of the last reconnect, for
	// lookAround. Never logged, never in the debug section.
	ownNetworks []string
}

var errWPAMissing = errors.New("no wpa_cli on this speaker")

// newLeaseRecovery wires the real seams. inSetup and wlanBusy may be nil.
func newLeaseRecovery(logger *slog.Logger, inSetup, wlanBusy func() bool) *leaseRecovery {
	if inSetup == nil {
		inSetup = func() bool { return false }
	}
	if wlanBusy == nil {
		wlanBusy = func() bool { return false }
	}
	return &leaseRecovery{
		logger:   logger,
		now:      time.Now,
		observe:  observeLease,
		wpa:      runWPACLI,
		inSetup:  func() bool { return inSetup() || hostapdRunning("/proc") },
		wlanBusy: wlanBusy,
	}
}

// check is called on every network forensics tick.
func (r *leaseRecovery) check() {
	r.step(r.observe())
}

// step is the whole decision for one tick.
func (r *leaseRecovery) step(obs leaseObservation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unsupported != "" {
		return
	}
	if obs.Iface == "" {
		r.markUnsupported("no wpa_supplicant Wi-Fi interface (wlan0/wlan1) on this chassis")
		return
	}
	now := r.now()
	r.lastCarrierIface = obs.Iface

	if obs.Carrier {
		if !r.noCarrierSince.IsZero() {
			r.logCarrierBack(now, obs)
			// The association is back, so a run of reconnects that did not
			// help is over; a missing lease from here on is a new problem
			// for the reassociate path with a fresh back-off. A pending
			// reconnect is judged below instead.
			if n := len(r.history); !r.pending && n > 0 && r.history[n-1].Kind == attemptReconnect {
				r.failedInARow = 0
			}
		} else {
			r.logMissedOutages(now, obs)
		}
		r.noCarrierSince = time.Time{}
		r.lastCarrierTick = now
		r.lastWPAState, r.loggedWPAState, r.loggedWPAAt = "", "", time.Time{}
	} else {
		if r.noCarrierSince.IsZero() {
			r.noCarrierSince = now
		}
		r.lastNoCarrierTick = now
	}

	if obs.HasLease {
		if r.pending {
			r.judgeLast(now, obs)
		}
		if r.ignoredBSSID {
			out, err := r.wpa(r.ignoredIface, "blacklist", "clear")
			if !wpaCommandOK(out, err) {
				out, err = r.wpa(r.ignoredIface, "bssid_ignore", "clear")
			}
			r.logger.Warn("wifi lease recovery: lease is back, cleared the access point STR had put on the ignore list",
				"iface", r.ignoredIface, "ok", wpaCommandOK(out, err))
			r.ignoredBSSID = false
		}
		if !r.noLeaseSince.IsZero() {
			r.logger.Debug("wifi lease recovery: lease present again", "iface", obs.Iface,
				"noLeaseFor", now.Sub(r.noLeaseSince).Round(time.Second).String())
		}
		r.noLeaseSince = time.Time{}
		r.failedInARow = 0
		r.lastSkip = ""
		return
	}

	if r.noLeaseSince.IsZero() {
		r.noLeaseSince = now
		r.logger.Info("wifi lease recovery: no usable address on the Wi-Fi; will ask Wi-Fi to reconnect if it stays like this",
			append([]any{"iface", obs.Iface, "reason", obs.Reason, "after", leaseLossThreshold.String()}, r.lossAttrs(obs)...)...)
		return
	}
	if r.pending {
		r.judgeLast(now, obs)
	}
	without := now.Sub(r.noLeaseSince)
	if without < leaseLossThreshold-leaseTickSlack {
		return
	}
	gap := r.nextGap()
	if !r.lastAttempt.IsZero() && now.Sub(r.lastAttempt) < gap-leaseTickSlack {
		r.skip("rate limited (next attempt in "+(gap-now.Sub(r.lastAttempt)).Round(time.Minute).String()+")", slog.LevelDebug, obs)
		return
	}
	if !obs.Carrier {
		r.stepNoCarrier(now, obs, without)
		return
	}
	if r.inSetup() {
		r.skip("speaker is in setup mode, hands off the radio", slog.LevelInfo, obs)
		return
	}
	if r.wlanBusy() {
		r.skip("an STR Wi-Fi change is running", slog.LevelInfo, obs)
		return
	}
	raw, err := r.wpa(obs.Iface, "status")
	if errors.Is(err, errWPAMissing) {
		r.markUnsupported("no wpa_cli on this speaker, the radio is not driven by wpa_supplicant here")
		return
	}
	if err != nil || strings.Contains(raw, "Failed to connect") {
		r.skip("wpa_cli status did not answer", slog.LevelWarn, obs)
		return
	}
	st := parseWPAStatus(raw)
	switch {
	case st.Mode != "" && !strings.EqualFold(st.Mode, "station"):
		r.skip("Wi-Fi interface is not in station mode ("+st.Mode+"), hands off", slog.LevelInfo, obs)
		return
	case st.State != "COMPLETED":
		r.skip("wpa_supplicant is not associated (wpa_state="+st.State+"), the firmware's own reconnect is in charge", slog.LevelInfo, obs)
		return
	case st.SSID == "" || st.ID == "":
		r.skip("no configured network is selected", slog.LevelInfo, obs)
		return
	}

	r.attempt(now, obs, st, without)
}

// leaseCheckEvery is the network forensics tick this watcher rides, named
// in the outage lines that only have the ticks to go by.
const leaseCheckEvery = 5 * time.Minute

func (r *leaseRecovery) carrierView(iface string) carrierView {
	if r.carrier == nil {
		return carrierView{}
	}
	return r.carrier(iface)
}

// endedOutages returns the outages the listener recorded for iface that ended
// after the last one already logged, and their total and longest length.
func (r *leaseRecovery) endedOutages(v carrierView) (ended []carrierOutage, total, longest time.Duration) {
	for _, o := range v.Outages {
		if !o.To.After(r.outagesReportedTo) {
			continue
		}
		ended = append(ended, o)
		d := o.To.Sub(o.From)
		total += d
		longest = max(longest, d)
	}
	return ended, total, longest
}

// logCarrierBack writes the line for an outage a tick saw and that has now
// ended. With the kernel's carrier changes it gives the real length and when
// the association came back; without them it gives the bounds the ticks
// allow and says so, instead of the tick spacing as if it were the outage.
// Caller holds r.mu.
func (r *leaseRecovery) logCarrierBack(now time.Time, obs leaseObservation) {
	v := r.carrierView(obs.Iface)
	if ended, total, longest := r.endedOutages(v); v.Known && v.Up && len(ended) > 0 {
		last := ended[len(ended)-1]
		r.outagesReportedTo = last.To
		attrs := []any{"iface", obs.Iface,
			"notAssociatedFor", total.Round(time.Second).String(),
			"associatedAgainAt", last.To.Format(time.RFC3339),
			"associatedAgainFor", now.Sub(last.To).Round(time.Second).String()}
		if r.lastWPAState != "" {
			attrs = append(attrs, "lastWPAState", r.lastWPAState)
		}
		if len(ended) > 1 {
			attrs = append(attrs, "outages", len(ended), "longest", longest.Round(time.Second).String())
		}
		if ended[0].FromStart {
			attrs = append(attrs, "beganBeforeAgentStart", true)
		}
		r.logger.Info("wifi lease recovery: Wi-Fi was not associated for "+total.Round(time.Second).String()+
			" and is associated again", attrs...)
		return
	}
	attrs := []any{"iface", obs.Iface, "checkedEvery", leaseCheckEvery.String()}
	if r.lastWPAState != "" {
		attrs = append(attrs, "lastWPAState", r.lastWPAState)
	}
	if seen := r.lastNoCarrierTick.Sub(r.noCarrierSince); seen > 0 {
		attrs = append(attrs, "notAssociatedAtLeast", seen.Round(time.Second).String())
	}
	if r.lastCarrierTick.IsZero() {
		attrs = append(attrs, "notAssociatedAtMost", "unknown, no carrier since the agent started")
	} else {
		attrs = append(attrs, "notAssociatedAtMost", now.Sub(r.lastCarrierTick).Round(time.Second).String())
	}
	r.logger.Info("wifi lease recovery: Wi-Fi is associated again; the outage ended at some point since the last check, "+
		"which runs every "+leaseCheckEvery.String()+", so its length is only known within these bounds", attrs...)
}

// logMissedOutages writes one line for outages the listener saw between two
// ticks that both found the carrier there. Caller holds r.mu.
func (r *leaseRecovery) logMissedOutages(now time.Time, obs leaseObservation) {
	v := r.carrierView(obs.Iface)
	if !v.Known {
		return
	}
	ended, total, longest := r.endedOutages(v)
	if len(ended) == 0 {
		return
	}
	last := ended[len(ended)-1]
	r.outagesReportedTo = last.To
	r.logger.Info("wifi lease recovery: Wi-Fi was briefly not associated between two checks and came back by itself",
		"iface", obs.Iface, "outages", len(ended), "notAssociatedFor", total.Round(time.Second).String(),
		"longest", longest.Round(time.Second).String(), "associatedAgainAt", last.To.Format(time.RFC3339),
		"associatedAgainFor", now.Sub(last.To).Round(time.Second).String())
}

// stepNoCarrier is the decision for a due tick while the Wi-Fi interface has
// no carrier at all. Caller holds r.mu; the lease threshold and the attempt gap
// have already passed.
//
// Field case (SoundTouch 10, agent v1.14.0, bundle 2026-12-09): the box lost
// its association at 01:33, NetManager logged "Error getting SIGNAL_POLL"
// every ten minutes, and nothing brought it back for 13 hours until the owner
// entered setup by key combination. The stored network was intact. Up to
// v1.14.0 this watcher stood down on "no carrier" and left it to the firmware,
// which here never reconnected.
func (r *leaseRecovery) stepNoCarrier(now time.Time, obs leaseObservation, without time.Duration) {
	lost := now.Sub(r.noCarrierSince)
	// A connection that came back between two ticks and was lost again is a
	// new loss; only the kernel's record shows it.
	if v := r.carrierView(obs.Iface); v.Known && !v.Up && v.DownSince.After(r.noCarrierSince) {
		lost = now.Sub(v.DownSince)
	}
	if obs.Cable {
		r.skip("a network cable is connected, the Wi-Fi is not needed", slog.LevelInfo, obs)
		return
	}
	if lost < carrierLossThreshold-leaseTickSlack {
		r.skip("interface has no carrier (not associated); the firmware's own reconnect gets "+
			carrierLossThreshold.String()+" first", slog.LevelInfo, obs)
		return
	}
	if r.inSetup() {
		r.skip("speaker is in setup mode, hands off the radio", slog.LevelInfo, obs)
		return
	}
	if r.wlanBusy() {
		r.skip("an STR Wi-Fi change is running", slog.LevelInfo, obs)
		return
	}
	raw, err := r.wpa(obs.Iface, "status")
	if errors.Is(err, errWPAMissing) {
		r.markUnsupported("no wpa_cli on this speaker, the radio is not driven by wpa_supplicant here")
		return
	}
	if err != nil || strings.Contains(raw, "Failed to connect") {
		r.skip("wpa_cli status did not answer", slog.LevelWarn, obs)
		return
	}
	st := parseWPAStatus(raw)
	r.lastWPAState = st.State
	if st.Mode != "" && !strings.EqualFold(st.Mode, "station") {
		r.skip("Wi-Fi interface is not in station mode ("+st.Mode+"), hands off", slog.LevelInfo, obs)
		return
	}
	if !wpaGaveUp(st.State) && !wpaStuck(st.State) {
		r.noteWPAState(now, st.State, lost, obs)
		r.skip("no carrier, wpa_supplicant is still trying on its own (wpa_state="+st.State+")", slog.LevelDebug, obs)
		return
	}
	if wpaStuck(st.State) && lost < carrierStuckThreshold-leaseTickSlack {
		r.skip("no carrier, but wpa_supplicant reports itself connected; that gets "+
			carrierStuckThreshold.String()+" to sort itself out", slog.LevelInfo, obs)
		return
	}
	// A disconnected supplicant no longer names a network in its status, so
	// ask for the list. Only enabled networks count: STR never enables,
	// selects or adds one.
	nets, err := r.wpa(obs.Iface, "list_networks")
	if err != nil || enabledNetworks(nets) == 0 {
		r.skip("no enabled configured network, nothing to reconnect to", slog.LevelInfo, obs)
		return
	}
	r.ownNetworks = ownNetworks(nets)
	r.reconnect(now, obs, st, without, lost)
}

// noteWPAState writes the supplicant state at Info when it changed, at most
// once per wpaStateLogGap, so a long carrier loss leaves a trace of what the
// supplicant was doing without a line per tick. Caller holds r.mu.
func (r *leaseRecovery) noteWPAState(now time.Time, state string, lost time.Duration, obs leaseObservation) {
	if state == r.loggedWPAState {
		return
	}
	if !r.loggedWPAAt.IsZero() && now.Sub(r.loggedWPAAt) < wpaStateLogGap {
		return
	}
	r.loggedWPAState, r.loggedWPAAt = state, now
	r.logger.Info("wifi lease recovery: no carrier, wpa_supplicant is still trying on its own, not acting",
		"iface", obs.Iface, "wpaState", state, "noCarrierFor", lost.Round(time.Minute).String())
}

// reconnect asks a supplicant that has given up, or missed that the
// connection is gone, to connect again. Caller holds r.mu.
func (r *leaseRecovery) reconnect(now time.Time, obs leaseObservation, st wpaStatus, without, lost time.Duration) {
	r.attempts++
	r.lastAttempt = now
	r.lastSkip = ""
	rec := leaseAttempt{At: now, Kind: attemptReconnect, NoLeaseMin: int(without.Minutes()),
		NoCarrierMin: int(lost.Minutes()), WPAState: st.State}
	// "reconnect" is the gentle form and the one measured to bring a
	// disconnected rhino back. wpa_supplicant only acts on it while its own
	// "disconnected" flag is set (an explicit disconnect), though, and
	// answers OK as a no-op otherwise. So once a reconnect did not bring the
	// association back, the next attempt is "reassociate", which requests a
	// connection in any state; also measured from DISCONNECTED on the same
	// ST10. Neither touches the network list.
	// A supplicant stuck on COMPLETED never set that flag, so it gets the
	// reassociate at once.
	cmd := "reconnect"
	if r.failedInARow >= 1 || wpaStuck(st.State) {
		cmd = "reassociate"
	}
	rec.Command = cmd
	out, err := r.wpa(obs.Iface, cmd)
	rec.CommandOK = wpaCommandOK(out, err)
	if rec.CommandOK {
		rec.Outcome = "pending"
		r.pending = true
	} else {
		rec.Outcome = "command failed"
		r.failedInARow++
	}
	r.pushHistory(rec)
	why := "wpa_supplicant stopped trying"
	if wpaStuck(st.State) {
		why = "wpa_supplicant still takes itself for connected"
	}
	r.logger.Warn("wifi lease recovery: Wi-Fi has not been associated for "+lost.Round(time.Minute).String()+
		" and "+why+", asked it to connect again",
		append([]any{"iface", obs.Iface, "wpaState", st.State, "command", cmd, "attempt", r.attempts,
			"failedInARow", r.failedInARow, "commandOK", rec.CommandOK, "reply", strings.TrimSpace(out),
			"err", errString(err)}, r.lossAttrs(obs)...)...)
}

// lossAttrs is what wpa_supplicant logged about the outage obs.Iface is in,
// nothing while it has carrier.
func (r *leaseRecovery) lossAttrs(obs leaseObservation) []any {
	if r.dropAttrs == nil || obs.Carrier {
		return nil
	}
	return r.dropAttrs(obs.Iface)
}

// attempt performs one reassociation. Caller holds r.mu.
func (r *leaseRecovery) attempt(now time.Time, obs leaseObservation, st wpaStatus, without time.Duration) {
	r.attempts++
	r.lastAttempt = now
	r.lastSkip = ""
	rec := leaseAttempt{At: now, Kind: attemptReassociate, NoLeaseMin: int(without.Minutes())}

	// From the second attempt in a row on, the plain reassociation has already
	// failed to move the box off the access point it is stuck on, so put that
	// one on the supplicant's in-memory ignore list first. "blacklist" is the
	// spelling every wpa_cli generation accepts; 2.10+ also knows it as
	// bssid_ignore.
	if r.failedInARow >= 1 && st.BSSID != "" {
		out, err := r.wpa(obs.Iface, "blacklist", st.BSSID)
		if !wpaCommandOK(out, err) {
			out, err = r.wpa(obs.Iface, "bssid_ignore", st.BSSID)
		}
		if wpaCommandOK(out, err) {
			rec.IgnoredAP = true
			r.ignoredBSSID = true
			r.ignoredIface = obs.Iface
		}
	}

	out, err := r.wpa(obs.Iface, "reassociate")
	rec.CommandOK = wpaCommandOK(out, err)
	if rec.CommandOK {
		rec.Outcome = "pending"
		r.pending = true
	} else {
		rec.Outcome = "command failed"
		r.failedInARow++
	}
	r.pushHistory(rec)
	r.logger.Warn("wifi lease recovery: Wi-Fi is associated but the speaker has had no address for "+
		without.Round(time.Minute).String()+", asked wpa_supplicant to reassociate",
		"iface", obs.Iface, "reason", obs.Reason, "attempt", r.attempts,
		"failedInARow", r.failedInARow, "ignoredStuckAP", rec.IgnoredAP,
		"commandOK", rec.CommandOK, "reply", strings.TrimSpace(out), "err", errString(err))
}

// judgeLast records how the pending attempt ended. Caller holds r.mu.
func (r *leaseRecovery) judgeLast(now time.Time, obs leaseObservation) {
	r.pending = false
	if len(r.history) == 0 {
		return
	}
	last := &r.history[len(r.history)-1]
	last.OutcomeAtIn = int(now.Sub(last.At).Seconds())
	if obs.HasLease {
		last.Outcome = "lease back"
		r.recovered++
		r.logger.Warn("wifi lease recovery: the speaker has an address again after the "+last.Kind,
			"attempt", r.attempts, "after", now.Sub(last.At).Round(time.Second).String())
		return
	}
	if last.Kind == attemptReconnect && obs.Carrier {
		// The reconnect did its job: the radio is associated again. A lease
		// that is still missing is the reassociate path's business from here,
		// on its own clock, so this does not count as a failure.
		last.Outcome = "associated again"
		r.recovered++
		r.failedInARow = 0
		r.logger.Warn("wifi lease recovery: Wi-Fi is associated again after the reconnect, no address yet",
			"attempt", r.attempts, "after", now.Sub(last.At).Round(time.Second).String(), "reason", obs.Reason)
		return
	}
	last.Outcome = "still no lease"
	if last.Kind == attemptReconnect {
		last.Outcome = "still not associated"
	}
	r.failedInARow++
	attrs := append([]any{"attempt", r.attempts, "failedInARow", r.failedInARow, "nextGap", r.nextGap().String()}, r.lossAttrs(obs)...)
	if last.Kind == attemptReconnect {
		attrs = append(attrs, "command", last.Command)
		if last.Sight = r.lookAround(obs); last.Sight != nil {
			attrs = append(attrs, last.Sight.attrs()...)
		}
	}
	r.logger.Warn("wifi lease recovery: "+last.Outcome+" after the "+last.Kind, attrs...)
}

// nextGap is the wait between the last attempt and the next one. Caller holds
// r.mu.
func (r *leaseRecovery) nextGap() time.Duration {
	if r.failedInARow >= leaseBackoffAfter {
		return leaseBackoffGap
	}
	if n := len(r.history); n > 0 && r.failedInARow == 1 && r.history[n-1].CommandOK {
		return leaseSecondGap
	}
	return leaseAttemptGap
}

// skip records why a due attempt did not happen, logging only on a change of
// reason so a long stand-down costs one line, not one per tick.
func (r *leaseRecovery) skip(reason string, level slog.Level, obs leaseObservation) {
	if reason == r.lastSkip {
		return
	}
	if strings.HasPrefix(reason, "rate limited") && strings.HasPrefix(r.lastSkip, "rate limited") {
		r.lastSkip = reason
		return
	}
	r.lastSkip = reason
	r.logger.Log(context.Background(), level, "wifi lease recovery: no lease but not acting: "+reason,
		append([]any{"iface", obs.Iface, "reason", obs.Reason}, r.lossAttrs(obs)...)...)
}

func (r *leaseRecovery) markUnsupported(why string) {
	r.unsupported = why
	r.logger.Info("wifi lease recovery: disabled on this speaker: " + why)
}

func (r *leaseRecovery) pushHistory(a leaseAttempt) {
	r.history = append(r.history, a)
	if len(r.history) > leaseHistoryLen {
		r.history = r.history[len(r.history)-leaseHistoryLen:]
	}
}

// debugSection is the wifi_lease_recovery bundle section. No addresses, no
// network names, no BSSIDs.
func (r *leaseRecovery) debugSection() any {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	out := map[string]any{
		"supported":    r.unsupported == "",
		"attempts":     r.attempts,
		"recovered":    r.recovered,
		"failedInARow": r.failedInARow,
		"backoff":      r.failedInARow >= leaseBackoffAfter,
		"pending":      r.pending,
		"thresholdMin": int(leaseLossThreshold.Minutes()),
		// carrierThresholdMin: how long the Wi-Fi may be without any
		// association before a supplicant that is not looking for one is
		// asked to connect again.
		"carrierThresholdMin": int(carrierLossThreshold.Minutes()),
	}
	// The tick-based clock says "no carrier since the last tick that saw
	// none"; the kernel's carrier changes, when the listener runs, say
	// whether that is still true and since when exactly.
	v := carrierView{}
	if r.lastCarrierIface != "" {
		v = r.carrierView(r.lastCarrierIface)
	}
	out["carrierWatch"] = v.Known
	switch {
	case v.Known && !v.Up && !v.DownSince.IsZero():
		out["noCarrierForSec"] = int(now.Sub(v.DownSince).Seconds())
	case v.Known && v.Up:
		if n := len(v.Outages); n > 0 && !r.noCarrierSince.IsZero() {
			out["carrierBackForSec"] = int(now.Sub(v.Outages[n-1].To).Seconds())
		}
	case !r.noCarrierSince.IsZero():
		out["noCarrierForSec"] = int(now.Sub(r.noCarrierSince).Seconds())
	}
	if len(v.Outages) > 0 {
		recent := make([]map[string]any, 0, len(v.Outages))
		for _, o := range v.Outages {
			recent = append(recent, map[string]any{"from": o.From.Format(time.RFC3339), "to": o.To.Format(time.RFC3339),
				"sec": int(o.To.Sub(o.From).Seconds()), "beganBeforeAgentStart": o.FromStart})
		}
		out["recentCarrierOutages"] = recent
	}
	if r.lastWPAState != "" {
		out["wpaStateWithoutCarrier"] = r.lastWPAState
	}
	if r.unsupported != "" {
		out["unsupportedReason"] = r.unsupported
	}
	if !r.noLeaseSince.IsZero() {
		out["noLeaseForSec"] = int(now.Sub(r.noLeaseSince).Seconds())
	}
	if !r.lastAttempt.IsZero() {
		out["lastAttemptAgoSec"] = int(now.Sub(r.lastAttempt).Seconds())
	}
	if r.lastSkip != "" {
		out["lastSkip"] = r.lastSkip
	}
	h := make([]leaseAttempt, len(r.history))
	copy(h, r.history)
	out["history"] = h
	return out
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// ---- real seams -----------------------------------------------------------

// wpaCLIPath resolves wpa_cli: PATH first, then /usr/local/sbin, which is where
// the rhino/sm2 chassis keeps it and which is not on every PATH.
func wpaCLIPath() string {
	if p, err := exec.LookPath("wpa_cli"); err == nil {
		return p
	}
	if fi, err := os.Stat("/usr/local/sbin/wpa_cli"); err == nil && !fi.IsDir() {
		return "/usr/local/sbin/wpa_cli"
	}
	return ""
}

func runWPACLI(iface string, args ...string) (string, error) {
	tool := wpaCLIPath()
	if tool == "" {
		return "", errWPAMissing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tool, append([]string{"-i", iface}, args...)...).CombinedOutput()
	return string(out), err
}

// wpaInterface is the wpa_supplicant-driven interface, mirroring run.sh's and
// the webui's detection: wlan0 first, then wlan1. "" on the coprocessor
// chassis (scm/BCO), where the Wi-Fi chip is presented as eth0.
func wpaInterface(sysNet string) string {
	for _, w := range []string{"wlan0", "wlan1"} {
		if _, err := os.Stat(filepath.Join(sysNet, w)); err == nil {
			return w
		}
	}
	return ""
}

// hostapdRunning reports whether a hostapd process exists, the firmware's setup
// access point. Only called when an attempt is due, never on a healthy tick.
func hostapdRunning(proc string) bool {
	ents, err := os.ReadDir(proc)
	if err != nil {
		return false
	}
	for _, e := range ents {
		n := e.Name()
		if n == "" || n[0] < '0' || n[0] > '9' {
			continue
		}
		b, err := os.ReadFile(filepath.Join(proc, n, "comm"))
		if err == nil && strings.TrimSpace(string(b)) == "hostapd" {
			return true
		}
	}
	return false
}

// observeLease takes the cheap reading: /proc/net/route, /proc/net/arp and the
// interface's own flags and addresses. No exec.
func observeLease() leaseObservation {
	iface := wpaInterface("/sys/class/net")
	if iface == "" {
		return leaseObservation{}
	}
	obs := leaseObservation{Iface: iface}
	var wifiV4 []string
	if ifc, err := net.InterfaceByName(iface); err == nil {
		obs.Carrier = ifc.Flags&net.FlagUp != 0 && ifc.Flags&net.FlagRunning != 0
		wifiV4 = ifaceV4(ifc)
	}
	obs.Cable = cableConnected()
	gw, gwIface := defaultRouteV4()
	otherUsable := false
	if gwIface != "" && gwIface != iface {
		if ifc, err := net.InterfaceByName(gwIface); err == nil {
			otherUsable = anyUsableV4(ifaceV4(ifc))
		}
	}
	obs.HasLease, obs.Reason = leaseVerdict(iface, obs.Carrier, wifiV4, gw, gwIface, gatewayARPState(gw), otherUsable)
	return obs
}

// cableConnected reports whether an Ethernet interface has carrier. Only asked
// on a speaker with a wlan interface of its own, where eth0 is the socket and
// not the Wi-Fi chip.
func cableConnected() bool {
	for _, name := range []string{"eth0", "eth1"} {
		if ifc, err := net.InterfaceByName(name); err == nil && ifc.Flags&net.FlagUp != 0 && ifc.Flags&net.FlagRunning != 0 {
			return true
		}
	}
	return false
}

func ifaceV4(ifc *net.Interface) []string {
	var v4 []string
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip := ipn.IP.To4(); ip != nil {
				v4 = append(v4, ip.String())
			}
		}
	}
	return v4
}

// anyUsableV4 reports whether one of the addresses is a real lease: not
// unspecified, loopback or link-local (169.254/16, the "no DHCP" fallback).
func anyUsableV4(v4s []string) bool {
	for _, s := range v4s {
		ip := net.ParseIP(s)
		if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		return true
	}
	return false
}

// leaseVerdict decides whether the speaker has a usable IPv4 path. Pure.
//
// A default route through ANOTHER interface that carries a usable address (a
// network cable) counts as healthy: the cable carries the box and the radio is
// not STR's business then. A gateway entry that is merely "absent" from the ARP
// table does not count as a failure on its own, because an idle box may simply
// not have talked to it; "incomplete" means it was asked and did not answer.
// An interface without carrier keeps its address and route after the
// association is lost, and on an idle speaker the gateway entry can simply
// drop out of the ARP table, so no carrier is a missing lease on its own.
func leaseVerdict(iface string, carrier bool, wifiV4 []string, gw, gwIface, gwARP string, otherIfaceUsable bool) (bool, string) {
	if gwIface != "" && gwIface != iface && otherIfaceUsable {
		return true, "default route via " + gwIface
	}
	if !carrier {
		return false, iface + " has no carrier (not associated)"
	}
	if !anyUsableV4(wifiV4) {
		return false, "no usable IPv4 address on " + iface
	}
	if gw == "" || gwIface != iface {
		return false, "no IPv4 default route via " + iface
	}
	if gwARP == "incomplete" {
		return false, "default gateway does not answer ARP"
	}
	return true, "lease ok"
}
