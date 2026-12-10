package boxlog

import (
	"fmt"
	"regexp"
	"time"
)

// The Wi-Fi lines in the event ring.
//
// BoseApp logs a WiFiStatus line and a signal quality line once a minute, in
// standby and while playing. Stored one by one they owned the 200-slot ring:
// an ST300 bundle (2026-12-10) held 193 Wi-Fi lines among its 200 events,
// which covered only the last ninety minutes, and the presses, wakes and
// marge complaints from earlier that day were gone. The readings themselves
// stay complete where they are used: every line still reaches the minute and
// quality hooks (minute.go) and the signal history (webui/wifiquality.go).
// Only what the RING keeps of them changes:
//
//   - wifi_status is kept when what it says changes (connection state,
//     network, band), and otherwise once an hour. The signal figure in it is
//     left out of the comparison, it moves every minute.
//   - wifi_quality is kept once every wifiQualityRingEvery as a summary of
//     the readings since the last kept one (count, min, average, max dBm),
//     on the newest reading's own line, so the shape stays the firmware's
//     and ParseWiFiQualityDBM still reads it. The first reading of a run is
//     kept as it is.
//
// The readings since the last summary are in the section too (wifiPending),
// so a bundle taken a minute after a summary loses nothing.

const (
	// wifiQualityRingEvery is how often the ring keeps one Wi-Fi quality
	// summary: four entries an hour where there were sixty.
	wifiQualityRingEvery = 15 * time.Minute
	// wifiStatusRingEvery is how often an unchanged Wi-Fi status line is
	// still kept, so a long quiet stretch shows the link was there.
	wifiStatusRingEvery = time.Hour
)

// wifiStatusSignalRe matches the signal attribute of the WiFiStatus XML,
// quoted plainly or escaped: signalDBM="-76" or signalDBM=\"-76\".
var wifiStatusSignalRe = regexp.MustCompile(`signalDBM=\\?"-?\d*\\?"`)

// wifiRingGate decides which Wi-Fi lines the event ring keeps. Zero value is
// ready to use; the forensics lock guards it.
type wifiRingGate struct {
	statusKey    string
	statusAt     time.Time
	statusFolded int

	qualityAt time.Time // when the last quality entry was kept
	q         wifiReadings

	// folded counts the Wi-Fi lines this run that did not get an entry of
	// their own.
	folded uint64
}

// wifiReadings aggregates the quality readings folded since the last kept
// entry.
type wifiReadings struct {
	n             int
	sum, min, max int
	since         time.Time
}

func (w *wifiReadings) add(dbm int, at time.Time) {
	if w.n == 0 {
		w.min, w.max, w.since = dbm, dbm, at
	}
	w.n++
	w.sum += dbm
	w.min = min(w.min, dbm)
	w.max = max(w.max, dbm)
}

func (w *wifiReadings) avg() int {
	if w.n == 0 {
		return 0
	}
	// Rounded half away from zero; the readings are negative.
	return int((float64(w.sum) / float64(w.n)) - 0.5)
}

// gateLocked returns what the ring should store for ev and whether it should
// store anything. Every class but the two Wi-Fi ones passes unchanged.
// Caller holds the forensics lock.
func (g *wifiRingGate) gateLocked(ev Event, now time.Time) (Event, bool) {
	switch ev.Class {
	case ClassWiFiStatus:
		return g.statusLocked(ev, now)
	case ClassWiFiQuality:
		return g.qualityLocked(ev, now)
	}
	return ev, true
}

func (g *wifiRingGate) statusLocked(ev Event, now time.Time) (Event, bool) {
	key := wifiStatusSignalRe.ReplaceAllString(ev.Message, "")
	if key == g.statusKey && !g.statusAt.IsZero() && now.Sub(g.statusAt) < wifiStatusRingEvery {
		g.statusFolded++
		g.folded++
		return ev, false
	}
	if g.statusFolded > 0 && key == g.statusKey {
		ev.Message = truncate(ev.Message + fmt.Sprintf(" [unchanged %d more times since %s]",
			g.statusFolded, g.statusAt.Format("15:04")))
	}
	g.statusKey, g.statusAt, g.statusFolded = key, now, 0
	return ev, true
}

func (g *wifiRingGate) qualityLocked(ev Event, now time.Time) (Event, bool) {
	dbm, ok := ParseWiFiQualityDBM(ev.Message)
	if !ok {
		// A shape this gate does not know is kept as it is.
		return ev, true
	}
	if g.qualityAt.IsZero() {
		g.qualityAt = now
		return ev, true
	}
	g.q.add(dbm, now)
	if now.Sub(g.qualityAt) < wifiQualityRingEvery {
		g.folded++
		return ev, false
	}
	ev.Message = truncate(ev.Message + fmt.Sprintf(" [%d readings since %s: min=%d avg=%d max=%d dBm]",
		g.q.n, g.q.since.Format("15:04"), g.q.min, g.q.avg(), g.q.max))
	g.qualityAt = now
	g.q = wifiReadings{}
	return ev, true
}

// snapshotLocked is the wifiPending part of the box_syslog_events section.
// Caller holds the forensics lock.
func (g *wifiRingGate) snapshotLocked() map[string]any {
	out := map[string]any{"folded": g.folded}
	if g.q.n > 0 {
		out["qualityReadings"] = g.q.n
		out["qualitySince"] = g.q.since.Format(time.RFC3339)
		out["minDbm"] = g.q.min
		out["avgDbm"] = g.q.avg()
		out["maxDbm"] = g.q.max
	}
	if g.statusFolded > 0 {
		out["statusUnchanged"] = g.statusFolded
	}
	return out
}
