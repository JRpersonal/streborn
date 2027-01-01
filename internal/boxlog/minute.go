package boxlog

import (
	"regexp"
	"strconv"
	"time"
)

// A minute without a timer.
//
// The firmware writes its syslog in standby too, several lines a second, and
// the agent reads every one of them already. So a check that has to run now
// and then in a long standby can ride on them instead of a timer of its own:
// nothing extra wakes up, and it stops when the firmware stops logging.
//
// Any line counts, whatever it says. The hook first rode on BoseApp's
// once-a-minute Wi-Fi signal line, which a speaker on a network cable never
// writes: an ST20 on a cable logged 6.4 million lines in 79 hours and not one
// of those, so its frozen standby clock was never looked at (#841,
// 2027-01-01).

// minuteGap is the least time between two calls of the minute hook.
const minuteGap = time.Minute

// SetMinuteHandler installs the hook that is called about once a minute while
// the firmware logs. It runs on the reader's goroutine, so it must return at
// once. Set before Run; nil disables it.
func (r *Reader) SetMinuteHandler(h func(at time.Time)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.minuteHandler = h
}

// minuteDueLocked returns the minute hook when this line is the one to call it
// for, nil otherwise. r.mu is held.
func (r *Reader) minuteDueLocked(now time.Time) func(at time.Time) {
	if r.minuteHandler == nil || (!r.lastMinute.IsZero() && now.Sub(r.lastMinute) < minuteGap) {
		return nil
	}
	r.lastMinute = now
	return r.minuteHandler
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
	if ev.Class != ClassWiFiQuality {
		return
	}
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
