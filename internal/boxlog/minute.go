package boxlog

import (
	"regexp"
	"strconv"
	"time"
)

// The firmware's own minute.
//
// BoseApp logs the Wi-Fi signal quality once a minute, in standby too
// ("WiFiSignalStrengthDBMToQuality - RSSI Level dbm=-50 quality=Excellent").
// A diagnostic bundle from an ST20 whose standby clock froze in the night
// (#841, 2026-11-13) has the line every minute right up to the morning. The
// agent reads every one of those lines already, so a check that has to run
// now and then in a long standby can ride on it instead of a timer of its
// own: nothing extra wakes up, and the line stops when the firmware stops.

// SetMinuteHandler installs the hook for the firmware's once-a-minute line.
// It runs on the reader's goroutine, so it must return at once. Set before
// Run; nil disables it.
func (r *Reader) SetMinuteHandler(h func(at time.Time)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.minuteHandler = h
}

// fireMinute hands the Wi-Fi quality line to the minute hook.
func (r *Reader) fireMinute(ev Event) {
	if ev.Class != ClassWiFiQuality {
		return
	}
	r.mu.Lock()
	h := r.minuteHandler
	r.mu.Unlock()
	if h != nil {
		h(ev.At)
	}
	r.fireWiFiQuality(ev)
}

// WiFiQuality is one of the firmware's once-a-minute Wi-Fi readings with its
// dBm figure read out of the line.
type WiFiQuality struct {
	At  time.Time
	DBM int
	// Backlog is a line logread replayed from the ring at its (re)start: its
	// At is when the agent read it, not when the firmware measured it, so it
	// cannot be paired with what the speaker was doing then.
	Backlog bool
}

// WiFiQualityHandler receives each Wi-Fi quality line whose dBm could be
// read. It runs on the reader's goroutine and must return at once.
type WiFiQualityHandler func(WiFiQuality)

// SetWiFiQualityHandler installs the hook for the Wi-Fi quality line with its
// dBm. Set before Run; nil disables it.
func (r *Reader) SetWiFiQualityHandler(h WiFiQualityHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wifiQualityHandler = h
}

// wifiQualityDBM finds the figure in "RSSI Level dbm=-50 quality=Excellent".
var wifiQualityDBM = regexp.MustCompile(`dbm=(-?\d+)`)

// ParseWiFiQualityDBM reads the dBm figure off a Wi-Fi quality message.
func ParseWiFiQualityDBM(msg string) (int, bool) {
	m := wifiQualityDBM.FindStringSubmatch(msg)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return n, true
}

// fireWiFiQuality hands the line's reading to the quality hook.
func (r *Reader) fireWiFiQuality(ev Event) {
	r.mu.Lock()
	h := r.wifiQualityHandler
	r.mu.Unlock()
	if h == nil {
		return
	}
	dbm, ok := ParseWiFiQualityDBM(ev.Message)
	if !ok {
		return
	}
	h(WiFiQuality{At: ev.At, DBM: dbm, Backlog: ev.Backlog})
}
