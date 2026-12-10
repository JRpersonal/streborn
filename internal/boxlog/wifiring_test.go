package boxlog

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func wifiStatusLine(stamp, state string, dbm int) string {
	return fmt.Sprintf(`%s ginger local0.info BoseApp[1943]: [(002140):NetworkServicesController:INFO]WiFiStatus(<?xml version="1.0" encoding="UTF-8" ?><WiFiStatus SSID="MyHomeNet" state="%s" frequencyKHZ="2457000" signalDBM="%d" />)`,
		stamp, state, dbm)
}

func wifiQualityLine(stamp string, dbm int) string {
	q := "Excellent"
	if dbm < -70 {
		q = "Marginal"
	}
	return fmt.Sprintf(`%s ginger local0.info BoseApp[1943]: [(002140):NetworkServicesController:INFO]WiFiSignalStrengthDBMToQuality - RSSI Level dbm=%d quality=%s`,
		stamp, dbm, q)
}

func ringEvents(f *forensics) []map[string]any {
	return f.eventsSnapshot()["events"].([]map[string]any)
}

// The ST300 bundle of 2026-12-10: 193 of its 200 ring slots were the two
// once-a-minute Wi-Fi lines, so the ring covered ninety minutes and the
// morning's events were gone. Ten hours of a playing speaker now leave a
// handful of Wi-Fi entries, and an event from the first minute survives.
func TestWiFiLinesNoLongerCrowdTheEventRing(t *testing.T) {
	f := newForensics()
	start := time.Date(2026, 12, 10, 8, 0, 0, 0, time.Local)
	f.observe(lineMargeRecent, start)
	const minutes = 10 * 60
	for i := 0; i < minutes; i++ {
		at := start.Add(time.Duration(i+1) * time.Minute)
		stamp := at.Format("Jan _2 15:04:05")
		dbm := -53 - i%24 // wanders from -53 to -76
		f.observe(wifiStatusLine(stamp, "WIFI_STATION_CONNECTED", dbm), at)
		f.observe(wifiQualityLine(stamp, dbm), at.Add(time.Second))
	}
	evs := ringEvents(f)
	var status, quality int
	for _, e := range evs {
		switch e["class"] {
		case string(ClassWiFiStatus):
			status++
		case string(ClassWiFiQuality):
			quality++
		}
	}
	if status > minutes/60+1 {
		t.Errorf("ring kept %d unchanged status lines in %d minutes, want at most one an hour", status, minutes)
	}
	if want := minutes/15 + 1; quality > want {
		t.Errorf("ring kept %d quality entries in %d minutes, want at most %d", quality, minutes, want)
	}
	if evs[0]["class"] != string(ClassMargeError) {
		t.Errorf("the first event of the run was pushed out: %v", evs[0])
	}
	// Every line was still classified, so every hook still heard it.
	if f.classified != uint64(1+2*minutes) {
		t.Errorf("classified = %d, want %d", f.classified, 1+2*minutes)
	}
}

// A kept quality entry summarises the readings it stands for, on the newest
// reading's own line, so the dBm figure still parses off it.
func TestWiFiQualitySummaryCarriesMinAvgMax(t *testing.T) {
	f := newForensics()
	start := time.Date(2026, 12, 10, 16, 0, 0, 0, time.Local)
	readings := []int{-60, -76, -53, -71}
	f.observe(wifiQualityLine(start.Format("Jan _2 15:04:05"), -55), start) // first of the run, kept as is
	for i, dbm := range readings {
		at := start.Add(time.Duration(i+1) * 5 * time.Minute) // 5, 10, 15, 20 min
		f.observe(wifiQualityLine(at.Format("Jan _2 15:04:05"), dbm), at)
	}
	var kept []string
	for _, e := range ringEvents(f) {
		kept = append(kept, e["message"].(string))
	}
	if len(kept) != 2 {
		t.Fatalf("kept %d quality entries, want the first and one summary: %q", len(kept), kept)
	}
	if strings.Contains(kept[0], "readings since") {
		t.Errorf("the first reading must be kept as it is: %q", kept[0])
	}
	// The summary lands at the 15-minute mark and covers the three readings
	// folded up to then (-60, -76, -53).
	if !strings.Contains(kept[1], "[3 readings since 16:05: min=-76 avg=-63 max=-53 dBm]") {
		t.Errorf("summary = %q", kept[1])
	}
	if dbm, ok := ParseWiFiQualityDBM(kept[1]); !ok || dbm != -53 {
		t.Errorf("summary dBm = %d, %v; want the newest reading, -53", dbm, ok)
	}
	// The reading after the summary waits in the section.
	p := f.eventsSnapshot()["wifiPending"].(map[string]any)
	if p["qualityReadings"] != 1 || p["minDbm"] != -71 {
		t.Errorf("wifiPending = %v", p)
	}
}

// A status line whose state changes is kept at once, however soon after the
// last one; only the signal figure is ignored in the comparison.
func TestWiFiStatusChangeIsKeptAtOnce(t *testing.T) {
	f := newForensics()
	at := time.Date(2026, 12, 10, 16, 0, 0, 0, time.Local)
	stamp := at.Format("Jan _2 15:04:05")
	f.observe(wifiStatusLine(stamp, "WIFI_STATION_CONNECTED", -60), at)
	f.observe(wifiStatusLine(stamp, "WIFI_STATION_CONNECTED", -75), at.Add(time.Minute))
	f.observe(wifiStatusLine(stamp, "WIFI_STATION_DISCONNECTED", -75), at.Add(2*time.Minute))
	f.observe(wifiStatusLine(stamp, "WIFI_STATION_DISCONNECTED", -75), at.Add(3*time.Minute))
	f.observe(wifiStatusLine(stamp, "WIFI_STATION_DISCONNECTED", -70), at.Add(65*time.Minute))
	evs := ringEvents(f)
	if len(evs) != 3 {
		t.Fatalf("kept %d status entries, want connected, disconnected and the hourly one: %v", len(evs), evs)
	}
	if !strings.Contains(evs[1]["message"].(string), "WIFI_STATION_DISCONNECTED") {
		t.Errorf("the state change was not kept: %v", evs[1])
	}
	if !strings.Contains(evs[2]["message"].(string), "[unchanged 1 more times since 16:02]") {
		t.Errorf("the hourly entry does not say what it stands for: %v", evs[2])
	}
	for _, e := range evs {
		if strings.Contains(e["message"].(string), "MyHomeNet") {
			t.Fatal("SSID leaked into the event ring")
		}
	}
}

// Every Wi-Fi line still reaches the quality hook, folded in the ring or not.
func TestFoldedWiFiLinesStillReachTheQualityHook(t *testing.T) {
	r := New(nil, nil, nil)
	var got int
	r.SetWiFiQualityHandler(func(WiFiQuality) { got++ })
	now := time.Now()
	for i := 0; i < 10; i++ {
		at := now.Add(time.Duration(i) * time.Minute)
		r.InjectLine(wifiQualityLine(at.Format("Jan _2 15:04:05"), -60), at)
	}
	if got != 10 {
		t.Errorf("the quality hook heard %d of 10 readings", got)
	}
}
