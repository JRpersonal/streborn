package boxlog

import (
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Why the speaker lost its Wi-Fi.
//
// Field case #2879 (SoundTouch 20, sm2, agent v1.26.2): four outages of half
// an hour and longer at an excellent signal, and the agent log only said that
// the interface had no carrier. The reason was known on the speaker:
// NetManager starts wpa_supplicant with -s, so the supplicant logs into the
// same RAM ring the reader follows, among others (bundles 2026-12-29/30,
// SoundTouch 20, Wave and CineMate 120, FW 27.0.6):
//
//	wlan0: CTRL-EVENT-DISCONNECTED bssid=<mac> reason=3
//	wlan0: CTRL-EVENT-DISCONNECTED bssid=<mac> reason=4 locally_generated=1
//	wlan0: SME: Trying to authenticate with <mac> (SSID='<name>' freq=5580 MHz)
//	wlan0: CTRL-EVENT-CONNECTED - Connection to <mac> completed [id=0 id_str=]
//
// They went into the event ring only, which the owner empties by pulling the
// plug. So the reader writes one line to the agent log (mirrored to NAND) when
// the association is lost, one per new kind of failed attempt to get it back,
// and one when it is back, and keeps the last outages for the wifi_drops debug
// section. Nothing is asked of the speaker: no poll, no command, no timer.
//
// What goes into the log is words from fixed lists and a few numbers. The codes
// stand in lines that carry no network name; the channel stands behind one, so
// it is read only from the very end of the line, where wpa_supplicant puts it,
// and only when it is a Wi-Fi frequency: a name can hold "freq=" too, and
// Redact can cut the real one off.
//
// An outage is also opened without its loss line, when attempts fail before any
// connection was seen: after the owner pulled the plug, or an agent restart in
// the middle of one. And it is closed without its return line when the firmware
// reports the connection twice in a row.
//
// The coprocessor chassis (scm/BCO, Wi-Fi shown as eth0) runs no supplicant,
// and nothing in its ring names a cause; the section stays empty there.

const (
	// wifiDropKeep bounds the outages kept for the debug section.
	wifiDropKeep = 16
	// wifiDropLinesPerHour bounds what a flapping link may write to the agent
	// log. The return from an outage of wifiDropLong or more is written
	// beyond it; there can be at most twelve of those in an hour.
	wifiDropLinesPerHour = 12
	// wifiDropLinesPerDay keeps a network that flaps for days from pushing
	// everything else out of the 96 KB of log a bundle carries: about 20 KB.
	// The last third is for the returns from long outages.
	wifiDropLinesPerDay = 60
	wifiDropLong        = 5 * time.Minute
	// wifiDropFailureKinds bounds the kinds of failed attempts told apart
	// within one outage.
	wifiDropFailureKinds = 6
	// wifiRadioRestartNear is how long before a loss a restart of the radio's
	// own firmware still counts as belonging to it.
	wifiRadioRestartNear = time.Minute
	// wifiStatusSettle is how long after the supplicant's last word a status
	// line counts: BoseApp's may still describe the moment before.
	wifiStatusSettle = 10 * time.Second
	// wifiLinesSeen bounds the lines remembered to recognise a replay. logread
	// replays its ring when it is restarted, and lineIsBacklog lets the last
	// ten seconds through.
	wifiLinesSeen = 64
)

// wifiDrop is one stretch without association.
type wifiDrop struct {
	from, back time.Time
	// unseen: the loss itself was not seen, from is the first attempt or
	// failure since the agent started.
	unseen    bool
	reason    int // IEEE 802.11 reason code, -1 when the line has none
	local     bool
	signalDBM int // last reading before the loss, 0 for none
	signalAt  time.Time
	freqMHz   int // channel the speaker was on, 0 when unknown
	backFreq  int
	// radioRestart: the kernel restarted the radio's firmware just before or
	// during the outage.
	radioRestart bool
	attempts     int
	failures     map[string]int

	lastWord time.Time // the supplicant's newest line about the outage
	statusUp time.Time // first of an unbroken run of "connected" status lines
}

// wifiDropLog is the record. The zero value is ready to use.
type wifiDropLog struct {
	mu   sync.Mutex
	down map[string]*wifiDrop // by interface
	past []wifiDrop

	freq         map[string]int // channel of the newest attempt, by interface
	authStarted  bool           // the newest attempt began with an authentication
	signalDBM    int
	signalAt     time.Time
	radioRestart time.Time
	drops        int

	// up: a connection was seen since the agent started. tries and triesAt
	// count the attempts before that.
	up      map[string]bool
	tries   map[string]int
	triesAt map[string]time.Time

	seen []string // stamp and message of the newest lines, for replays

	hour, day  lineWindow
	suppressed int
}

// lineWindow counts the lines written since start.
type lineWindow struct {
	start time.Time
	lines int
}

// roll starts the window over once it has run out, or when the clock was set
// back (the first time sync after a cold start).
func (l *lineWindow) roll(at time.Time, length time.Duration) {
	if d := at.Sub(l.start); d >= length || d < 0 {
		l.start, l.lines = at, 0
	}
}

// wifiReasonText puts the reason codes seen in practice into words. Anything
// else is logged as its number.
func wifiReasonText(reason int, local bool) string {
	if local {
		switch reason {
		case 3:
			return "the speaker ended the connection itself, as it does when a network cable is plugged in"
		case 4:
			// mac80211 reports a lost access point (no beacons, no answer to
			// its probes) as a local "inactivity" disconnect.
			return "the speaker no longer heard the access point"
		}
	}
	switch reason {
	case 1:
		return "no reason given"
	case 2:
		return "the access point no longer accepted the login"
	case 3:
		return "the access point ended the connection"
	case 4:
		return "the access point dropped the speaker as inactive"
	case 5:
		return "the access point has too many devices"
	case 6, 7:
		return "the access point no longer knew the speaker"
	case 8:
		return "the access point sent the speaker away"
	case 12:
		return "the access point moved the speaker elsewhere"
	case 14:
		return "encryption check failed"
	case 15:
		return "the key exchange timed out (wrong password or lost packets)"
	case 16:
		return "the group key renewal timed out"
	case 34:
		return "too many lost packets"
	}
	return "see the reason code"
}

// wifiIface splits "wlan0: rest". Only the station interfaces count, not
// "p2p-dev-wlan0".
func wifiIface(m string) (iface, rest string, ok bool) {
	iface, rest, ok = strings.Cut(m, ": ")
	if !ok || (iface != "wlan0" && iface != "wlan1") {
		return "", "", false
	}
	return iface, rest, true
}

// intAfter reads the number behind the last key in s. The last one, because
// what wpa_supplicant puts behind a network name is its own.
func intAfter(s, key string) (int, bool) {
	i := strings.LastIndex(s, key)
	if i < 0 {
		return 0, false
	}
	s = s[i+len(key):]
	end := 0
	for end < len(s) && end < 9 && (s[end] >= '0' && s[end] <= '9' || end == 0 && s[end] == '-') {
		end++
	}
	n, err := strconv.Atoi(s[:end])
	return n, err == nil
}

// wifiFailure names a failed attempt, "" for a line that is none.
func wifiFailure(m string) string {
	status := func(kind string) string {
		if n, ok := intAfter(m, "status_code="); ok {
			return fmt.Sprintf("%s status=%d", kind, n)
		}
		return kind
	}
	switch {
	case strings.HasPrefix(m, "CTRL-EVENT-ASSOC-REJECT"):
		return status("association rejected")
	case strings.HasPrefix(m, "CTRL-EVENT-AUTH-REJECT"):
		return status("authentication rejected")
	case strings.HasPrefix(m, "CTRL-EVENT-SSID-TEMP-DISABLED"):
		for _, why := range []string{"WRONG_KEY", "AUTH_FAILED", "CONN_FAILED"} {
			if strings.HasSuffix(strings.TrimSpace(m), " reason="+why) {
				return "network paused by the supplicant " + why
			}
		}
		return "network paused by the supplicant"
	case strings.HasPrefix(m, "CTRL-EVENT-SCAN-FAILED"):
		if n, ok := intAfter(m, "ret="); ok {
			return fmt.Sprintf("scan failed ret=%d", n)
		}
		return "scan failed"
	case strings.HasPrefix(m, "CTRL-EVENT-TERMINATING"):
		return "supplicant stopped, normal with a network cable"
	case strings.HasPrefix(m, "WPA: 4-Way Handshake failed"):
		return "key exchange failed"
	case strings.HasPrefix(m, "Authentication with ") && strings.HasSuffix(m, " timed out."):
		return "authentication timed out"
	}
	return ""
}

// isWiFiDriverLine matches the kernel's lines about the radio itself: the TI
// driver restarting its firmware, and mac80211 losing the access point.
func isWiFiDriverLine(m string) bool {
	return isRadioRestart(m) || strings.Contains(m, "wlan") && strings.Contains(m, ": Connection to AP ")
}

func isRadioRestart(m string) bool {
	return strings.Contains(m, "wlcore: Hardware recovery in progress")
}

// attemptFreq reads the channel off the end of "... (SSID='x' freq=2462 MHz)",
// 0 when the line does not end like that.
func attemptFreq(m string) int {
	m, ok := strings.CutSuffix(strings.TrimSpace(m), " MHz)")
	if !ok {
		return 0
	}
	i := strings.LastIndex(m, " freq=")
	if i < 0 {
		return 0
	}
	f, err := strconv.Atoi(m[i+len(" freq="):])
	if err != nil {
		return 0
	}
	return f
}

// noteWiFiDrop feeds one classified line to the record. Lines logread replays
// at its start are skipped: they were logged when they were new.
func (r *Reader) noteWiFiDrop(ev Event) {
	if ev.Backlog {
		return
	}
	switch ev.Class {
	case ClassWiFiQuality:
		if dbm, ok := ParseWiFiQualityDBM(ev.Message); ok && dbm < 0 {
			r.wifiDrops.noteSignal(dbm, ev.At)
		}
	case ClassWiFiStatus:
		dbm, _ := intAfter(ev.Message, `signalDBM="`)
		khz, _ := intAfter(ev.Message, `frequencyKHZ="`)
		r.wifiDrops.noteStatus(r.logger, strings.Contains(ev.Message, `"WIFI_STATION_CONNECTED"`) && dbm < 0, khz/1000, ev.At)
	case ClassWiFiDriver:
		if isRadioRestart(ev.Message) {
			r.wifiDrops.noteRadioRestart(ev.At)
		}
	case ClassWPASupplicant:
		if ev.Process == "wpa_supplicant" && !r.wifiDrops.replayed(ev.Stamp+" "+ev.Message) {
			r.wifiDrops.noteSupplicant(r.logger, ev.Message, ev.At)
		}
	}
}

func (w *wifiDropLog) noteSignal(dbm int, at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.signalDBM, w.signalAt = dbm, at
}

// replayed reports whether this very line was read before, and remembers it.
func (w *wifiDropLog) replayed(line string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if slices.Contains(w.seen, line) {
		return true
	}
	if len(w.seen) >= wifiLinesSeen {
		w.seen = append(w.seen[:0], w.seen[1:]...)
	}
	w.seen = append(w.seen, line)
	return false
}

// noteStatus takes the firmware's own status line, once a minute and on every
// change: the channel of a connection made before the agent started, and the
// end of an outage whose CONNECTED line was missed. Two in a row, because one
// may be late. BoseApp does not name the interface; its station is wlan0.
func (w *wifiDropLog) noteStatus(logger *slog.Logger, connected bool, mhz int, at time.Time) {
	const iface = "wlan0"
	w.mu.Lock()
	defer w.mu.Unlock()
	d := w.down[iface]
	switch {
	case d == nil:
		if connected {
			w.setUp(iface)
			w.setFreq(iface, mhz)
		}
	case !connected:
		d.statusUp = time.Time{}
	case at.Sub(d.lastWord) < wifiStatusSettle:
	case d.statusUp.IsZero():
		d.statusUp = at
	default:
		w.setFreq(iface, mhz)
		w.returned(logger, iface, d, d.statusUp, at)
	}
}

// setUp records that the speaker is connected.
func (w *wifiDropLog) setUp(iface string) {
	if w.up == nil {
		w.up = map[string]bool{}
	}
	w.up[iface] = true
	delete(w.tries, iface)
	delete(w.triesAt, iface)
}

// setFreq keeps the channel, unless the number is none.
func (w *wifiDropLog) setFreq(iface string, mhz int) {
	if mhz < 2400 || mhz > 7200 {
		return
	}
	if w.freq == nil {
		w.freq = map[string]int{}
	}
	w.freq[iface] = mhz
}

func (w *wifiDropLog) noteRadioRestart(at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.radioRestart = at
	for _, d := range w.down {
		d.radioRestart = true
	}
}

func (w *wifiDropLog) noteSupplicant(logger *slog.Logger, msg string, at time.Time) {
	iface, m, ok := wifiIface(msg)
	if !ok {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	d := w.down[iface]
	if d != nil {
		statusUp := d.statusUp
		d.lastWord, d.statusUp = at, time.Time{}
		if !statusUp.IsZero() && strings.HasPrefix(m, "CTRL-EVENT-DISCONNECTED") {
			// Connected by the firmware's word, and now lost again.
			w.returned(logger, iface, d, statusUp, at)
			d = nil
		}
	}
	switch {
	case strings.HasPrefix(m, "CTRL-EVENT-DISCONNECTED"):
		reason, ok := intAfter(m, " reason=")
		if !ok {
			reason = -1
		}
		local := strings.Contains(m, " locally_generated=1")
		if d == nil {
			w.lost(logger, iface, reason, local, at)
			return
		}
		kind := fmt.Sprintf("disconnected reason=%d", reason)
		if local {
			kind += " by the speaker"
		}
		w.failed(logger, iface, d, kind, at)
	case strings.HasPrefix(m, "SME: Trying to authenticate"), strings.HasPrefix(m, "Trying to associate"):
		auth := strings.HasPrefix(m, "SME: ")
		// One attempt logs both lines where the driver leaves the
		// authentication to the supplicant, and only the second elsewhere.
		if auth || !w.authStarted {
			switch {
			case d != nil:
				d.attempts++
			case !w.up[iface]:
				if w.tries == nil {
					w.tries, w.triesAt = map[string]int{}, map[string]time.Time{}
				}
				if w.tries[iface]++; w.tries[iface] == 1 {
					w.triesAt[iface] = at
				}
			}
		}
		w.authStarted = auth
		w.setFreq(iface, attemptFreq(m))
	case strings.HasPrefix(m, "CTRL-EVENT-CONNECTED"),
		// Only an associated speaker renews its group key: the line that said
		// so was missed.
		strings.HasPrefix(m, "WPA: Group rekeying completed"):
		if d != nil {
			w.returned(logger, iface, d, at, at)
		}
		w.setUp(iface)
	default:
		kind := wifiFailure(m)
		if kind == "" {
			return
		}
		// A connected speaker that is refused by another access point has
		// lost nothing. One never seen connected is in an outage that began
		// before the agent did.
		if d == nil && !w.up[iface] {
			d = w.openUnseen(iface, at)
		}
		if d != nil {
			w.failed(logger, iface, d, kind, at)
		}
	}
}

// openUnseen opens an outage whose beginning was not seen. Caller holds w.mu,
// as for everything below.
func (w *wifiDropLog) openUnseen(iface string, at time.Time) *wifiDrop {
	d := &wifiDrop{from: at, unseen: true, reason: -1, attempts: w.tries[iface], lastWord: at}
	if t := w.triesAt[iface]; !t.IsZero() {
		d.from = t
	}
	w.open(iface, d)
	return d
}

func (w *wifiDropLog) open(iface string, d *wifiDrop) {
	if w.down == nil {
		w.down = map[string]*wifiDrop{}
	}
	w.down[iface] = d
	w.drops++
	delete(w.tries, iface)
	delete(w.triesAt, iface)
}

// lost opens an outage.
func (w *wifiDropLog) lost(logger *slog.Logger, iface string, reason int, local bool, at time.Time) {
	d := &wifiDrop{from: at, lastWord: at, reason: reason, local: local, freqMHz: w.freq[iface],
		signalDBM: w.signalDBM, signalAt: w.signalAt,
		radioRestart: !w.radioRestart.IsZero() && at.Sub(w.radioRestart) <= wifiRadioRestartNear}
	w.open(iface, d)
	if attrs, ok := w.mayLog(at, false); ok {
		logger.Info("wifi: connection lost: "+wifiReasonText(reason, local),
			append(append([]any{"iface", iface}, d.causeAttrs()...), attrs...)...)
	}
}

func (w *wifiDropLog) failed(logger *slog.Logger, iface string, d *wifiDrop, kind string, at time.Time) {
	if n := d.failures[kind]; n > 0 {
		d.failures[kind]++
		return
	}
	if len(d.failures) >= wifiDropFailureKinds {
		return
	}
	if d.failures == nil {
		d.failures = map[string]int{}
	}
	d.failures[kind] = 1
	if attrs, ok := w.mayLog(at, false); ok {
		what := "wifi: not connected again yet: "
		if d.unseen {
			what = "wifi: no connection since STR started: "
		}
		logger.Info(what+kind,
			append([]any{"iface", iface, "lostFor", at.Sub(d.from).Round(time.Second).String(), "attempts", d.attempts}, attrs...)...)
	}
}

// returned closes an outage that ended at at; now is when that was noticed.
func (w *wifiDropLog) returned(logger *slog.Logger, iface string, d *wifiDrop, at, now time.Time) {
	delete(w.down, iface)
	w.setUp(iface)
	d.back, d.backFreq = at, w.freq[iface]
	w.past = append(w.past, *d)
	if len(w.past) > wifiDropKeep {
		w.past = append(w.past[:0], w.past[len(w.past)-wifiDropKeep:]...)
	}
	lostFor := at.Sub(d.from)
	if attrs, ok := w.mayLog(now, lostFor >= wifiDropLong); ok {
		line := append([]any{"iface", iface, "lostFor", lostFor.Round(time.Second).String()}, d.causeAttrs()...)
		line = append(line, "attempts", d.attempts, "failures", d.failureText(), "nowFreqMHz", d.backFreq)
		logger.Info("wifi: connected again", append(line, attrs...)...)
	}
}

// mayLog takes one line out of the budget of the hour and the day. A long
// outage's return needs only the day's, and the day's last third is kept for
// those. A line that gets through carries how many did not since the last one.
func (w *wifiDropLog) mayLog(at time.Time, long bool) ([]any, bool) {
	w.hour.roll(at, time.Hour)
	w.day.roll(at, 24*time.Hour)
	full := w.hour.lines >= wifiDropLinesPerHour || w.day.lines >= wifiDropLinesPerDay*2/3
	if long {
		full = w.day.lines >= wifiDropLinesPerDay
	}
	if full {
		w.suppressed++
		return nil, false
	}
	w.hour.lines++
	w.day.lines++
	if w.suppressed == 0 {
		return nil, true
	}
	n := w.suppressed
	w.suppressed = 0
	return []any{"linesLeftOut", n}, true
}

// causeAttrs are the facts about the loss itself.
func (d *wifiDrop) causeAttrs() []any {
	if d.unseen {
		return []any{"lossSeen", false}
	}
	out := []any{"reason", d.reason, "bySpeaker", d.local}
	if d.freqMHz > 0 {
		out = append(out, "freqMHz", d.freqMHz)
	}
	if d.signalDBM < 0 {
		out = append(out, "signalDbm", d.signalDBM, "signalAgeSec", int(d.from.Sub(d.signalAt).Seconds()))
	}
	if d.radioRestart {
		out = append(out, "radioRestarted", true)
	}
	return out
}

// failureText lists the failed attempts as "kind x3, kind x1".
func (d *wifiDrop) failureText() string {
	if len(d.failures) == 0 {
		return "none"
	}
	out := make([]string, 0, len(d.failures))
	for k, n := range d.failures {
		out = append(out, fmt.Sprintf("%s x%d", k, n))
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// WiFiDropAttrs describes the outage iface is in right now as log attributes,
// nil when it is connected: the lease recovery adds them to
// its own lines, so the log says whether the supplicant tried at all.
func (r *Reader) WiFiDropAttrs(iface string) []any {
	w := &r.wifiDrops
	w.mu.Lock()
	defer w.mu.Unlock()
	d := w.down[iface]
	switch {
	case d == nil && w.up[iface]:
		return nil
	case d == nil:
		return []any{"lossSeen", false, "connectAttempts", w.tries[iface], "connectFailures", "none"}
	case d.unseen:
		return []any{"lossSeen", false, "connectAttempts", d.attempts, "connectFailures", d.failureText()}
	}
	return []any{"lostReason", d.reason, "lostBySpeaker", d.local, "connectAttempts", d.attempts, "connectFailures", d.failureText()}
}

// WiFiDropsSnapshot is the wifi_drops debug section, oldest first; an outage
// that is still going has no "back".
func (r *Reader) WiFiDropsSnapshot() map[string]any {
	w := &r.wifiDrops
	w.mu.Lock()
	defer w.mu.Unlock()
	list := append([]wifiDrop(nil), w.past...)
	for _, d := range w.down {
		list = append(list, *d)
	}
	out := make([]map[string]any, 0, len(list))
	for i := range list {
		d := &list[i]
		why := wifiReasonText(d.reason, d.local)
		if d.unseen {
			why = "not seen, no connection since STR started"
		}
		m := map[string]any{"lost": d.from.Format(time.RFC3339), "why": why,
			"attempts": d.attempts, "failures": d.failureText()}
		attrs := d.causeAttrs()
		for j := 0; j+1 < len(attrs); j += 2 {
			m[attrs[j].(string)] = attrs[j+1]
		}
		if !d.back.IsZero() {
			m["back"] = d.back.Format(time.RFC3339)
			m["lostForSec"] = int(d.back.Sub(d.from).Seconds())
			m["nowFreqMHz"] = d.backFreq
		}
		out = append(out, m)
	}
	return map[string]any{"total": w.drops, "recent": out}
}
