package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// airplayOptPost saves the AirPlay optimization on a speaker of wlan-mode mode
// whose AirplayConfiguration.xml lives in a temp dir, and returns the answer,
// the file afterwards and a channel that carries the reboot, if one came.
func airplayOptPost(t *testing.T, mode, body string) (map[string]any, string, chan struct{}) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "AirplayConfiguration.xml")
	if err := os.WriteFile(file, []byte(`<AirplayConfiguration BCOResetTimerEnabled="true" x="1"/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	old := airplayOptGlob
	airplayOptGlob = filepath.Join(filepath.Dir(dir), "*", "AirplayConfiguration.xml")
	t.Cleanup(func() { airplayOptGlob = old })

	_, s := newOTASeamServer(t, mode, testAgentBin)
	rebooted := make(chan struct{}, 1)
	s.otaEffects.reboot = func() error { rebooted <- struct{}{}; return nil }
	w := postLAN(s.handleBoxAirplayOpt, "/api/box/airplay-opt", body)
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	return got, string(b), rebooted
}

// On a coprocessor Wi-Fi chassis the setting is saved and the speaker is NOT
// restarted by software: the answer asks the owner to unplug it, a Portable
// to use its buttons.
func TestAirplayOptAsksToUnplugSensitiveSpeakers(t *testing.T) {
	for _, c := range []struct {
		mode    string
		battery bool
	}{{"bco", false}, {"taigan-bco", true}} {
		got, xml, rebooted := airplayOptPost(t, c.mode, `{"enabled":false}`)
		if !strings.Contains(xml, `BCOResetTimerEnabled="false"`) {
			t.Errorf("%s: setting not saved: %s", c.mode, xml)
		}
		if got["unplug"] != true || got["rebooting"] != false || got["battery"] != c.battery || got["enabled"] != false {
			t.Errorf("%s: answer %v", c.mode, got)
		}
		select {
		case <-rebooted:
			t.Errorf("%s: the speaker was restarted by software", c.mode)
		case <-time.After(2500 * time.Millisecond):
		}
	}
}

// A speaker the plan lets reboot keeps the old behaviour: saved and rebooted.
func TestAirplayOptRebootsOtherSpeakers(t *testing.T) {
	got, xml, rebooted := airplayOptPost(t, "wlan0", `{"enabled":false}`)
	if !strings.Contains(xml, `BCOResetTimerEnabled="false"`) || got["rebooting"] != true || got["unplug"] != nil {
		t.Fatalf("answer %v, file %s", got, xml)
	}
	select {
	case <-rebooted:
	case <-time.After(5 * time.Second):
		t.Fatal("the speaker was not restarted")
	}
}
