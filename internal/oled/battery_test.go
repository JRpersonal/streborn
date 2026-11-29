package oled

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func lit(buf []byte, x0, y0, w, h int) int {
	n := 0
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			if x >= 0 && y >= 0 && x < Width && y < Height && buf[y*Width+x] > 0 {
				n++
			}
		}
	}
	return n
}

func TestBatteryLowNotice(t *testing.T) {
	n := BatteryLow(20)
	if n.Kind != NoticeBattery || n.Line1 != "BATTERY 20%" || n.Line2 != "Plug in the charger" {
		t.Fatalf("notice = %+v", n)
	}
	if !n.Bypass {
		t.Fatal("the low-battery notice must show with the notices switched off")
	}
	if n.Bar < 0.19 || n.Bar > 0.21 {
		t.Fatalf("bar = %v", n.Bar)
	}
}

// The battery appears in the top line only while the speaker runs on it, and
// its fill follows the charge.
func TestTrackScreenBattery(t *testing.T) {
	at := time.Date(2026, 10, 20, 15, 42, 0, 0, time.Local)
	base := TrackText{Station: "WDR 2", Artist: "Herbert Grönemeyer", Title: "Männer"}.sanitized()
	for _, clock := range []bool{false, true} {
		tt := base
		tt.Clock = clock
		plain := trackLayout(tt, at)
		if plain.batt {
			t.Fatalf("clock=%v: a battery without SetBattery", clock)
		}
		tt.battOn, tt.battPct = true, 80
		f := trackLayout(tt, at)
		if !f.batt || f.battX < 0 || f.battX+battW > Width {
			t.Fatalf("clock=%v: battery at %d", clock, f.battX)
		}
		full := make([]byte, FrameSize)
		canvas(full).batteryIcon(f.battX, f.battY, smoothSmall.capH, 100, 11)
		low := make([]byte, FrameSize)
		canvas(low).batteryIcon(f.battX, f.battY, smoothSmall.capH, 5, 11)
		if a, b := lit(full, f.battX, f.battY, battW, smoothSmall.capH), lit(low, f.battX, f.battY, battW, smoothSmall.capH); a <= b {
			t.Fatalf("clock=%v: a full battery lights %d pixels, a nearly empty one %d", clock, a, b)
		}
	}
}

// The battery never overlaps the sleep countdown or the time.
func TestTrackScreenBatteryBesideSleep(t *testing.T) {
	at := time.Date(2026, 10, 20, 15, 42, 0, 0, time.Local)
	for _, clock := range []bool{false, true} {
		tt := TrackText{Station: "Deutschlandfunk Kultur", Title: "Beirut", Clock: clock}.sanitized()
		tt.sleepMin, tt.battOn, tt.battPct = 45, true, 15
		f := trackLayout(tt, at)
		if !f.batt || !f.moon {
			t.Fatalf("clock=%v: battery=%v moon=%v", clock, f.batt, f.moon)
		}
		if f.battX+battW > f.moonX {
			t.Fatalf("clock=%v: battery ends at %d, the moon starts at %d", clock, f.battX+battW, f.moonX)
		}
	}
}

// Pictures for the documentation, same switch as the other PNG tests:
//
//	STR_DISPLAY_PNG_DIR=$PWD/docs/images/display/battery go test ./internal/oled -run BatteryDisplayPNG
func TestRenderBatteryDisplayPNG(t *testing.T) {
	dir := os.Getenv("STR_DISPLAY_PNG_DIR")
	if dir == "" {
		t.Skip("STR_DISPLAY_PNG_DIR not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 20, 15, 42, 0, 0, time.Local)
	short := TrackText{Station: "WDR 2", Artist: "Herbert Grönemeyer", Title: "Männer"}
	playing := trackAnim{playing: true, frame: 3}
	for _, c := range []struct {
		name  string
		clock bool
		pct   int
		min   int
	}{
		{"track-80", false, 80, 0},
		{"track-clock-45", true, 45, 0},
		{"track-clock-15-sleep", true, 15, 30},
	} {
		tt := short
		tt.Clock = c.clock
		tt = tt.sanitized()
		tt.sleepMin, tt.battOn, tt.battPct = c.min, true, c.pct
		buf := make([]byte, FrameSize)
		renderTrack(tt, at, playing, 0, 0, 0, buf)
		writePNG(t, filepath.Join(dir, "battery-"+c.name+"@3x.png"), buf, 3)
	}
	r := newNoticeRenderer(BatteryLow(20))
	writePNG(t, filepath.Join(dir, "battery-notice-20@3x.png"), r.full, 3)
}
