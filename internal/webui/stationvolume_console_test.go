package webui

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// stationFIP stands in for the station of the #2591 diagnostic.
const stationFIP = "http://fip.example.org/fip-hifi.aac"

// seedFile puts a learned offset on disk before the store is first read, the
// way a speaker that learned it in an earlier agent run has it.
func (h *svHarness) seedFile(url string, offset int) []byte {
	h.t.Helper()
	key := normaliseStationURL(url)
	b := []byte(`{"stations":[{"key":"` + key + `","name":"FIP","offset":` + strconv.Itoa(offset) +
		`,"learned":3,"used":"2026-12-01T10:00:00Z"}]}`)
	if err := os.WriteFile(h.s.stationVolumePath, b, 0o644); err != nil {
		h.t.Fatal(err)
	}
	return b
}

// On a CineMate the console's one level is the TV's too (#2591): a learned
// offset is never applied, so the level cannot ratchet down across station,
// TV and standby cycles.
func TestStationVolumeConsoleNeverApplies(t *testing.T) {
	h := newSVHarness(t)
	h.s.boxNameFn = func() (string, string) { return "Living room", "Cinemate" }
	onDisk := h.seedFile(stationFIP, -6)
	h.frame(20, false)
	for i := 0; i < 3; i++ {
		h.play(stationFIP, "FIP")
		h.settle()
		// The TV in between, then standby: the console keeps its level.
		h.s.noteStationVolumeSource("UPNP", "LOCAL")
		h.s.noteStationVolumeSource("LOCAL", "STANDBY")
		h.s.noteStationVolumeSource("STANDBY", "UPNP")
	}
	if w := h.writesNow(); len(w) != 0 {
		t.Fatalf("a console must never get a station's offset written, got %v", w)
	}
	d := h.s.StationVolumeSnapshot()
	if d.Off != stationVolumeConsoleOff || !strings.Contains(d.LastDecision, "off on a console") {
		t.Errorf("the debug section must say it is off on a console, got off=%q last=%q", d.Off, d.LastDecision)
	}
	if d.Applied != 0 || d.Share != 0 || d.CurrentStation != "" {
		t.Errorf("nothing may be applied or carried on a console, got %+v", d)
	}
	// The stored offset stays as it was, in memory and on disk.
	if got, ok := h.offset(stationFIP); !ok || got != -6 {
		t.Errorf("the stored offset must stay untouched, got %d (stored %v)", got, ok)
	}
	if b, err := os.ReadFile(h.s.stationVolumePath); err != nil || !bytes.Equal(b, onDisk) {
		t.Errorf("the file must not be rewritten on a console, got %s (%v)", b, err)
	}
}

// On a console a change right after a station start is the TV's or the
// listener's level, never a correction of the station: nothing is learned,
// neither a new station nor a change to a stored one.
func TestStationVolumeConsoleNeverLearns(t *testing.T) {
	h := newSVHarness(t)
	h.s.consoleIn.noteConsole() // known from /info rather than the model name
	onDisk := h.seedFile(stationFIP, -6)
	h.frame(20, false)

	h.play(stationQuiet, "Quiet FM")
	h.frame(24, false) // the remote, inside the window
	h.s.noteStationVolumeUser(nil, 26)
	h.play(stationFIP, "FIP")
	h.frame(14, false)
	time.Sleep(400 * time.Millisecond) // past the 300 ms window
	h.play(stationLoud, "Loud FM")     // ends whatever could have been open
	h.settle()

	if _, ok := h.offset(stationQuiet); ok {
		t.Error("a console must not learn an offset for a new station")
	}
	if got, _ := h.offset(stationFIP); got != -6 {
		t.Errorf("a console must not move a stored offset, got %d", got)
	}
	if d := h.s.StationVolumeSnapshot(); d.Learned != 0 {
		t.Errorf("learned %d times on a console, want 0", d.Learned)
	}
	if b, err := os.ReadFile(h.s.stationVolumePath); err != nil || !bytes.Equal(b, onDisk) {
		t.Errorf("the file must not be rewritten on a console, got %s (%v)", b, err)
	}
	if w := h.writesNow(); len(w) != 0 {
		t.Errorf("no writes on a console, got %v", w)
	}
}

// A start that was open before the speaker was known to be a console teaches
// nothing once the console is known.
func TestStationVolumeConsoleEndsAnOpenSessionWithoutLearning(t *testing.T) {
	h := newSVHarness(t)
	h.frame(20, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(26, false) // a correction inside the window
	h.s.consoleIn.noteConsole()
	h.play(stationLoud, "Loud FM")
	h.settle()
	if _, ok := h.offset(stationQuiet); ok {
		t.Error("the open start must not be learned once the speaker is known to be a console")
	}
}

// The same speaker that is no console keeps the per-station volume: the
// stored -6 is applied once (20 -> 14), and the listener's level comes back
// on the next station.
func TestStationVolumeNonConsoleUnchanged(t *testing.T) {
	h := newSVHarness(t)
	h.s.boxNameFn = func() (string, string) { return "Kitchen", "SoundTouch 10" }
	h.seedFile(stationFIP, -6)
	h.frame(20, false)
	h.play(stationFIP, "FIP")
	h.settle()
	if w := h.writesNow(); len(w) != 1 || w[0] != 14 {
		t.Fatalf("want one write of 14 on a speaker that is no console, got %v", w)
	}
	h.frame(14, true)
	h.play(stationLoud, "Loud FM")
	h.settle()
	if w := h.writesNow(); len(w) != 2 || w[1] != 20 {
		t.Fatalf("the next station must go back to the listener's 20, got %v", w)
	}
	if d := h.s.StationVolumeSnapshot(); d.Off != "" {
		t.Errorf("no console, so nothing may say it is off, got %q", d.Off)
	}
}
