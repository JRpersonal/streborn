package webui

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/battery"
)

// fakeBattery makes the package believe it runs on a Portable whose battery
// answers what next returns.
func fakeBattery(t *testing.T, next func() (battery.Reading, error)) {
	t.Helper()
	oldS, oldR, oldF := batterySupported, batteryRead, batteryToneFlagPath
	batterySupported = func() bool { return true }
	batteryRead = next
	batteryToneFlagPath = filepath.Join(t.TempDir(), "battery-tone")
	t.Cleanup(func() { batterySupported, batteryRead, batteryToneFlagPath = oldS, oldR, oldF })
}

func battServer() *Server {
	return &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func onBattery(pct int) battery.Reading {
	return battery.Reading{Percent: pct, OnBattery: true, CurrentMA: -400, At: time.Now()}
}

// The warning comes once at 20 % and once at 10 % on the way down, never on
// the charger, and again only after the charge climbed back or the charger
// was plugged in.
func TestBatteryWarnStep(t *testing.T) {
	var warned [len(batteryWarnAt)]bool
	steps := []struct {
		r    battery.Reading
		want bool
		why  string
	}{
		{onBattery(60), false, "plenty left"},
		{onBattery(21), false, "just above the first level"},
		{onBattery(20), true, "first level reached"},
		{onBattery(19), false, "already warned for 20"},
		{onBattery(22), false, "a wobble upwards does not re-arm"},
		{onBattery(20), false, "and so does not warn again"},
		{onBattery(10), true, "second level reached"},
		{onBattery(6), false, "already warned for 10"},
		{battery.Reading{Percent: 6, Charging: true, CurrentMA: 900}, false, "on the charger"},
		{onBattery(7), true, "unplugged again while still low: one warning"},
		{onBattery(5), false, "not a second one for the same visit"},
	}
	for i, st := range steps {
		if got := batteryWarnStep(st.r, &warned); got != st.want {
			t.Fatalf("step %d (%s, %d %%): warn = %v, want %v", i, st.why, st.r.Percent, got, st.want)
		}
	}
}

// A speaker switched on at 8 % warns once, not once per level.
func TestBatteryWarnStepSwitchedOnLow(t *testing.T) {
	var warned [len(batteryWarnAt)]bool
	if !batteryWarnStep(onBattery(8), &warned) {
		t.Fatal("8 % on battery must warn")
	}
	if batteryWarnStep(onBattery(8), &warned) {
		t.Fatal("the same charge must not warn twice")
	}
}

func TestBatteryRearmsAfterCharging(t *testing.T) {
	var warned [len(batteryWarnAt)]bool
	batteryWarnStep(onBattery(18), &warned)
	batteryWarnStep(onBattery(30), &warned)
	if !batteryWarnStep(onBattery(20), &warned) {
		t.Fatal("after climbing to 30 % the 20 % warning must come again")
	}
}

func TestBatteryStatusHeader(t *testing.T) {
	fakeBattery(t, func() (battery.Reading, error) { return onBattery(42), nil })
	s := battServer()
	w := httptest.NewRecorder()
	s.setBatteryHeader(w)
	if got := w.Header().Get(batteryHeader); got != "42,battery" {
		t.Fatalf("header = %q", got)
	}
}

// No battery, no header: every other speaker's status stays as it was.
func TestBatteryHeaderAbsentWithoutBattery(t *testing.T) {
	s := battServer()
	w := httptest.NewRecorder()
	s.setBatteryHeader(w)
	if got := w.Header().Get(batteryHeader); got != "" {
		t.Fatalf("header on a speaker without a battery: %q", got)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/box/battery", nil)
	w = httptest.NewRecorder()
	s.handleBattery(w, r)
	if strings.TrimSpace(w.Body.String()) != `{"supported":false}` {
		t.Fatalf("answer = %s", w.Body.String())
	}
}

// One read serves every poll inside batteryMaxAge, and a failed read keeps
// the last charge for a while instead of blanking the page.
func TestBatteryReadIsCachedAndSurvivesOneFailure(t *testing.T) {
	reads, fail := 0, false
	fakeBattery(t, func() (battery.Reading, error) {
		reads++
		if fail {
			return battery.Reading{}, errors.New("bus busy")
		}
		return onBattery(77), nil
	})
	s := battServer()
	for i := 0; i < 5; i++ {
		if r, ok := s.batteryNow(batteryMaxAge); !ok || r.Percent != 77 {
			t.Fatalf("poll %d: %+v %v", i, r, ok)
		}
	}
	if reads != 1 {
		t.Fatalf("five polls made %d reads", reads)
	}
	fail = true
	if r, ok := s.batteryNow(0); !ok || r.Percent != 77 {
		t.Fatalf("after a failed read: %+v %v", r, ok)
	}
}

func TestBatteryToneSetting(t *testing.T) {
	fakeBattery(t, func() (battery.Reading, error) { return onBattery(55), nil })
	s := battServer()
	do := func(method, body, from string, want int) map[string]any {
		r := httptest.NewRequest(method, "/api/box/battery", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		s.handleBattery(w, r)
		if w.Code != want {
			t.Fatalf("%s %s from %s: %d %s", method, body, from, w.Code, w.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	got := do(http.MethodGet, "", "192.168.1.5:1", 200)
	if got["warnTone"] != true || got["percent"] != float64(55) || got["state"] != "battery" {
		t.Fatalf("default answer: %v", got)
	}
	do(http.MethodPut, `{"warnTone":false}`, "192.168.1.5:1", 200)
	if got := do(http.MethodGet, "", "192.168.1.5:1", 200); got["warnTone"] != false {
		t.Fatalf("switch did not stick: %v", got)
	}
	do(http.MethodPut, `{"warnTone":true}`, "8.8.8.8:1", 403)
	do(http.MethodPut, `{}`, "192.168.1.5:1", 400)
}

// The phone remote reads the charge off the status poll's header.
func TestPhoneRemoteShowsTheBattery(t *testing.T) {
	for _, want := range []string{`id="batt"`, `r.headers.get('` + batteryHeader + `')`, "statusBattery(battHdr)"} {
		if !strings.Contains(indexHTML, want) {
			t.Fatalf("the remote page lacks %s", want)
		}
	}
}

// The chime is a WAV the speaker's player takes: the header says what the
// data is, and the length matches the reported duration.
func TestBatteryChimeIsAValidWAV(t *testing.T) {
	wav, durMs := batteryChime()
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[36:40]) != "data" {
		t.Fatal("not a WAV header")
	}
	data := int(binary.LittleEndian.Uint32(wav[40:]))
	if data != len(wav)-44 || int(binary.LittleEndian.Uint32(wav[4:])) != len(wav)-8 {
		t.Fatalf("sizes: data=%d riff=%d len=%d", data, binary.LittleEndian.Uint32(wav[4:]), len(wav))
	}
	if want := int64(data/4) * 1000 / chimeRate; durMs != want || durMs < 1200 || durMs > 3000 {
		t.Fatalf("duration %d ms, want %d", durMs, want)
	}
	// silent lead-in, then sound
	lead := 44 + int(chimeLeadIn*chimeRate/time.Second)*4
	for _, b := range wav[44:lead] {
		if b != 0 {
			t.Fatal("the lead-in is not silent")
		}
	}
	loud := false
	for i := lead; i+1 < len(wav); i += 2 {
		if v := int16(binary.LittleEndian.Uint16(wav[i:])); v > 5000 || v < -5000 {
			loud = true
			break
		}
	}
	if !loud {
		t.Fatal("the chime holds no sound")
	}
}
