package boxlog

import (
	"testing"
	"time"
)

// The Wi-Fi quality line reaches the minute hook, and nothing else does.
func TestMinuteHandlerHearsTheWiFiQualityLine(t *testing.T) {
	r := New(nil, nil, nil)
	var got []time.Time
	r.SetMinuteHandler(func(at time.Time) { got = append(got, at) })

	now := time.Date(2026, 11, 13, 3, 0, 0, 0, time.UTC)
	r.InjectLine(lineWiFiQuality, now)
	r.InjectLine(lineMargeUpdate, now.Add(time.Second))
	r.InjectLine("not a syslog line", now.Add(2*time.Second))
	r.InjectLine(lineWiFiQuality, now.Add(time.Minute))

	if len(got) != 2 || !got[0].Equal(now) || !got[1].Equal(now.Add(time.Minute)) {
		t.Fatalf("minute hook calls = %v, want the two Wi-Fi quality lines", got)
	}
}

// Without a hook the line is still classified and nothing panics.
func TestMinuteHandlerUnset(t *testing.T) {
	r := New(nil, nil, nil)
	r.InjectLine(lineWiFiQuality, time.Now())
}

// The quality hook gets the line's dBm, and a line logread replays from the
// ring at its (re)start is marked as backlog: its moment is not the agent's.
func TestWiFiQualityHandlerReadsTheDBM(t *testing.T) {
	r := New(nil, nil, nil)
	var got []WiFiQuality
	r.SetWiFiQualityHandler(func(q WiFiQuality) { got = append(got, q) })
	line := func(stamp time.Time, dbm string) string {
		return stamp.Format("Jan _2 15:04:05") +
			` rhino local0.info BoseApp[1943]: [(002140):NetworkServicesController:INFO]WiFiSignalStrengthDBMToQuality - RSSI Level dbm=` + dbm + ` quality=Poor`
	}
	now := time.Now()
	r.InjectLine(line(now, "-108"), now)
	r.InjectLine(line(now.Add(-10*time.Minute), "-41"), now)
	r.InjectLine(lineMargeUpdate, now)
	if len(got) != 2 {
		t.Fatalf("quality hook calls = %+v, want 2", got)
	}
	if got[0].DBM != -108 || got[0].Backlog || !got[0].At.Equal(now) {
		t.Errorf("live line = %+v, want -108 dBm, not backlog", got[0])
	}
	if got[1].DBM != -41 || !got[1].Backlog {
		t.Errorf("replayed line = %+v, want -41 dBm marked backlog", got[1])
	}
}

func TestParseWiFiQualityDBM(t *testing.T) {
	cases := []struct {
		msg  string
		want int
		ok   bool
	}{
		{"WiFiSignalStrengthDBMToQuality - RSSI Level dbm=-50 quality=Excellent", -50, true},
		{"WiFiSignalStrengthDBMToQuality - RSSI Level dbm=-113 quality=Poor", -113, true},
		{"WiFiSignalStrengthDBMToQuality - RSSI Level quality=Poor", 0, false},
	}
	for _, c := range cases {
		got, ok := ParseWiFiQualityDBM(c.msg)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseWiFiQualityDBM(%q) = %d, %v; want %d, %v", c.msg, got, ok, c.want, c.ok)
		}
	}
}
