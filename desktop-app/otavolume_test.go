package main

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeVolume is a speaker's level as the update sequence sees it: one reading
// before the upload, another after it. The writes the app makes are recorded,
// and a write in standby is held for the next power-on, as the agent does.
type fakeVolume struct {
	mu            sync.Mutex
	before, after speakerVolume
	afterErr      error
	start, limit  int
	reads         int
	puts          []int
	mutes         []bool
	pushed        func() bool
}

func (f *fakeVolume) keeper() *volumeKeeper {
	return &volumeKeeper{
		read: func(string) (speakerVolume, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.reads++
			if !f.pushed() {
				return f.before, nil
			}
			if f.afterErr != nil {
				return speakerVolume{}, f.afterErr
			}
			return f.after, nil
		},
		limits: func(string, int) (int, int) { return f.start, f.limit },
		putBack: func(_ string, _ int, level int) (int, bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.limit > 0 && level > f.limit {
				level = f.limit // the agent caps, too
			}
			f.puts = append(f.puts, level)
			f.after.Level = level
			return level, f.after.Standby, nil
		},
		setMuted: func(_ string, _ int, muted bool) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.mutes = append(f.mutes, muted)
			f.after.Muted = muted
			return nil
		},
	}
}

// runWithVolume runs one update of fb with fv as the speaker's level.
func runWithVolume(t *testing.T, fb *otaFakeBox, fv *fakeVolume) UpdateOutcome {
	t.Helper()
	fv.pushed = func() bool { return !fb.pushTime().IsZero() }
	seams := fb.seams()
	seams.volume = fv.keeper()
	out, err := orchestrateSpeaker(seams, otaProductionPolicy, "192.0.2.1", 8888, "device-id-here", "Kitchen", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return out
}

func (fb *otaFakeBox) volumeLines() []string {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	var out []string
	for _, o := range fb.outcomes {
		if strings.HasPrefix(o, "volume:") {
			out = append(out, o)
		}
	}
	return out
}

func rebootedBox() *otaFakeBox {
	fb := newOtaFakeBox()
	fb.rebootsTo(60*time.Second, func(time.Time) map[string]string { return newVersion("present") })
	return fb
}

// The field case of 2026-12-12: an ST10 a group main speaker had turned down
// to 0 came back from the update's restart at the 10 its firmware stored. The
// 0 goes back, once, and the agent holds it for the next power-on because the
// speaker is in standby.
func TestUpdatePutsTheLevelBackWhenTheRestartChangedIt(t *testing.T) {
	fb := rebootedBox()
	fv := &fakeVolume{
		before: speakerVolume{Level: 0, Standby: true},
		after:  speakerVolume{Level: 10, Standby: true},
	}
	out := runWithVolume(t, fb, fv)
	if out.Outcome != outcomeDone || !out.Confirmed {
		t.Fatalf("outcome %+v, want a confirmed done", out)
	}
	if len(fv.puts) != 1 || fv.puts[0] != 0 {
		t.Fatalf("level writes %v, want exactly one write of 0", fv.puts)
	}
	if len(fv.mutes) != 0 {
		t.Errorf("no mute key for a speaker that was not muted, pressed %v", fv.mutes)
	}
	lines := fb.volumeLines()
	if len(lines) != 1 {
		t.Fatalf("one journal line per update, got %v", lines)
	}
	for _, want := range []string{"before 0 standby", "after the restart 10 standby", "set back to 0", "next power-on"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("journal line %q lacks %q", lines[0], want)
		}
	}
}

// The Portable of 2026-11-23, awake: left at 5, back at 30.
func TestUpdatePutsTheLevelBackOnAnAwakeSpeaker(t *testing.T) {
	fb := rebootedBox()
	fv := &fakeVolume{before: speakerVolume{Level: 5}, after: speakerVolume{Level: 30}}
	runWithVolume(t, fb, fv)
	if len(fv.puts) != 1 || fv.puts[0] != 5 {
		t.Fatalf("level writes %v, want one write of 5", fv.puts)
	}
	if l := fb.volumeLines(); len(l) != 1 || strings.Contains(l[0], "power-on") {
		t.Errorf("an awake speaker takes the level at once, nothing held: %v", l)
	}
}

// The ST10 that kept its 15. Also every update that only restarts the agent
// ("post-OTA: restarting the agent only, no box reboot"): the level is what it
// was, and nothing is written.
func TestUpdateWritesNothingWhenTheLevelIsUnchanged(t *testing.T) {
	for _, st := range []speakerVolume{{Level: 15, Standby: true}, {Level: 15, Playing: true}} {
		fb := rebootedBox()
		fv := &fakeVolume{before: st, after: st}
		runWithVolume(t, fb, fv)
		if len(fv.puts) != 0 || len(fv.mutes) != 0 {
			t.Fatalf("%s: writes %v mutes %v, want none", st.describe(), fv.puts, fv.mutes)
		}
		if l := fb.volumeLines(); len(l) != 1 || !strings.Contains(l[0], "unchanged, nothing written") {
			t.Errorf("%s: journal %v", st.describe(), l)
		}
	}
}

// A configured start volume decides the level at the next power-on; the app
// writes nothing over it.
func TestUpdateLeavesTheLevelToAConfiguredStartVolume(t *testing.T) {
	fb := rebootedBox()
	fv := &fakeVolume{
		before: speakerVolume{Level: 0, Standby: true},
		after:  speakerVolume{Level: 10, Standby: true},
		start:  20,
	}
	runWithVolume(t, fb, fv)
	if len(fv.puts) != 0 {
		t.Fatalf("level writes %v, want none: the start volume wins", fv.puts)
	}
	if l := fb.volumeLines(); len(l) != 1 || !strings.Contains(l[0], "start volume 20") {
		t.Errorf("journal %v", l)
	}
}

// The maximum volume wins: a level from before above it goes back held to it,
// and a speaker that came back at the ceiling is left there.
func TestUpdateHoldsThePutBackLevelToTheMaximumVolume(t *testing.T) {
	fb := rebootedBox()
	fv := &fakeVolume{before: speakerVolume{Level: 60, Standby: true}, after: speakerVolume{Level: 10, Standby: true}, limit: 40}
	runWithVolume(t, fb, fv)
	if len(fv.puts) != 1 || fv.puts[0] != 40 {
		t.Fatalf("level writes %v, want one write of 40", fv.puts)
	}
	if l := fb.volumeLines(); len(l) != 1 || !strings.Contains(l[0], "maximum volume 40") {
		t.Errorf("journal %v", l)
	}

	fb = rebootedBox()
	fv = &fakeVolume{before: speakerVolume{Level: 60}, after: speakerVolume{Level: 40}, limit: 40}
	runWithVolume(t, fb, fv)
	if len(fv.puts) != 0 {
		t.Fatalf("level writes %v, want none: already at the ceiling", fv.puts)
	}
}

// The before reading is taken before the upload, and a retry keeps it: by the
// retry the speaker has restarted once and reports its firmware's level.
func TestUpdateReadsTheLevelBeforeTheFirstUploadOnly(t *testing.T) {
	fb := newOtaFakeBox()
	// Not landed the first time, confirmed on the retry.
	fb.versionAt = func(time.Time) (map[string]string, error) {
		fb.mu.Lock()
		n := len(fb.pushes)
		fb.mu.Unlock()
		if n >= 2 {
			return newVersion("present"), nil
		}
		return oldVersion(), nil
	}
	fb.verdicts = []string{"not-landed"}
	fv := &fakeVolume{before: speakerVolume{Level: 5, Standby: true}, after: speakerVolume{Level: 30, Standby: true}}
	out := runWithVolume(t, fb, fv)
	if out.Attempts != 2 || !out.Confirmed {
		t.Fatalf("outcome %+v, want confirmed on the retry", out)
	}
	if len(fv.puts) != 1 || fv.puts[0] != 5 {
		t.Fatalf("level writes %v, want the first reading 5 put back once", fv.puts)
	}
}

// Nothing is read or written for a speaker that gets no agent upload (only
// its Spotify engine was missing): nothing restarts it.
func TestUpdateWithoutUploadLeavesTheLevelAlone(t *testing.T) {
	fb := newOtaFakeBox()
	fb.versionAt = func(time.Time) (map[string]string, error) {
		fb.mu.Lock()
		calls := len(fb.engineCalls)
		fb.mu.Unlock()
		if calls > 0 {
			return newVersion("present"), nil
		}
		return newVersion("missing"), nil
	}
	fb.engineReplies = []engineReply{{res: engineInstalled}}
	fv := &fakeVolume{before: speakerVolume{Level: 5}, after: speakerVolume{Level: 30}}
	runWithVolume(t, fb, fv)
	if fv.reads != 0 || len(fv.puts) != 0 || len(fb.volumeLines()) != 0 {
		t.Fatalf("reads %d writes %v journal %v, want nothing", fv.reads, fv.puts, fb.volumeLines())
	}
}

// An update that is not confirmed writes nothing to the speaker.
func TestUnconfirmedUpdateLeavesTheLevelAlone(t *testing.T) {
	fb := newOtaFakeBox()
	fb.versionAt = func(time.Time) (map[string]string, error) {
		if fb.pushTime().IsZero() {
			return oldVersion(), nil
		}
		return nil, errUnreachable
	}
	fv := &fakeVolume{before: speakerVolume{Level: 5}, after: speakerVolume{Level: 30}}
	fv.pushed = func() bool { return !fb.pushTime().IsZero() }
	seams := fb.seams()
	seams.volume = fv.keeper()
	out, _ := orchestrateSpeaker(seams, otaProductionPolicy, "192.0.2.1", 8888, "device-id-here", "Kitchen", nil)
	if out.Confirmed {
		t.Fatalf("outcome %+v, want unconfirmed", out)
	}
	if len(fv.puts) != 0 || len(fb.volumeLines()) != 0 {
		t.Fatalf("writes %v journal %v, want nothing", fv.puts, fb.volumeLines())
	}
}

// A read that fails on either side is journaled and nothing is written.
func TestUpdateVolumeReadFailuresAreJournaled(t *testing.T) {
	fb := rebootedBox()
	fv := &fakeVolume{before: speakerVolume{Level: 5}, afterErr: errors.New("connection refused")}
	runWithVolume(t, fb, fv)
	if l := fb.volumeLines(); len(fv.puts) != 0 || len(l) != 1 || !strings.Contains(l[0], "not readable after the restart") {
		t.Fatalf("writes %v journal %v", fv.puts, l)
	}

	fb = rebootedBox()
	k := (&fakeVolume{pushed: func() bool { return false }}).keeper()
	k.read = func(string) (speakerVolume, error) { return speakerVolume{}, errors.New("timeout") }
	seams := fb.seams()
	seams.volume = k
	if _, err := orchestrateSpeaker(seams, otaProductionPolicy, "192.0.2.1", 8888, "device-id-here", "Kitchen", nil); err != nil {
		t.Fatal(err)
	}
	if l := fb.volumeLines(); len(l) != 1 || !strings.Contains(l[0], "not readable before the update") {
		t.Fatalf("journal %v", l)
	}
}

func TestPlanVolumeKeep(t *testing.T) {
	cases := []struct {
		name          string
		before, after speakerVolume
		start, limit  int
		write         bool
		level         int
		mute          bool
	}{
		{"louder after the restart, in standby", speakerVolume{Level: 0, Standby: true}, speakerVolume{Level: 10, Standby: true}, 0, 0, true, 0, false},
		{"quieter after the restart, in standby: put back, nothing is audible", speakerVolume{Level: 30, Standby: true}, speakerVolume{Level: 10, Standby: true}, 0, 0, true, 30, false},
		{"louder while it plays: turned down", speakerVolume{Level: 5, Playing: true}, speakerVolume{Level: 30, Playing: true}, 0, 0, true, 5, false},
		{"quieter while it plays: never turned up", speakerVolume{Level: 30, Playing: true}, speakerVolume{Level: 10, Playing: true}, 0, 0, false, 0, false},
		{"unchanged", speakerVolume{Level: 15}, speakerVolume{Level: 15}, 0, 0, false, 0, false},
		{"start volume wins", speakerVolume{Level: 0}, speakerVolume{Level: 10}, 25, 0, false, 0, false},
		{"held to the ceiling", speakerVolume{Level: 80}, speakerVolume{Level: 10}, 0, 50, true, 50, false},
		{"muted before, awake after: muted again", speakerVolume{Level: 20, Muted: true}, speakerVolume{Level: 20}, 0, 0, false, 0, true},
		{"muted before, standby after: no key press", speakerVolume{Level: 20, Muted: true}, speakerVolume{Level: 20, Standby: true}, 0, 0, false, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := planVolumeKeep(c.before, c.after, c.start, c.limit)
			if p.write != c.write || (c.write && p.level != c.level) || p.mute != c.mute {
				t.Fatalf("plan %+v, want write=%v level=%d mute=%v", p, c.write, c.level, c.mute)
			}
			if !p.write && p.why == "" {
				t.Error("a level not written says why")
			}
		})
	}
}

func TestParseSpeakerVolume(t *testing.T) {
	vol := `<?xml version="1.0" encoding="UTF-8" ?><volume deviceID="device-id-here"><targetvolume>12</targetvolume><actualvolume>10</actualvolume><muteenabled>true</muteenabled></volume>`
	standby := `<?xml version="1.0" encoding="UTF-8" ?><nowPlaying deviceID="device-id-here" source="STANDBY"><ContentItem source="STANDBY" isPresetable="false" /></nowPlaying>`
	playing := `<nowPlaying deviceID="device-id-here" source="LOCAL_INTERNET_RADIO"><track>x</track><playStatus>PLAY_STATE</playStatus></nowPlaying>`
	v, err := parseSpeakerVolume(vol, standby)
	if err != nil || v.Level != 12 || !v.Muted || !v.Standby || v.Playing {
		t.Fatalf("standby: %+v %v", v, err)
	}
	v, err = parseSpeakerVolume(vol, playing)
	if err != nil || v.Standby || !v.Playing {
		t.Fatalf("playing: %+v %v", v, err)
	}
	// No power state: counted as standby, nothing audible is risked.
	if v, err = parseSpeakerVolume(vol, ""); err != nil || !v.Standby {
		t.Fatalf("no now_playing: %+v %v", v, err)
	}
	if _, err = parseSpeakerVolume("<html>not a speaker</html>", standby); err == nil {
		t.Fatal("an answer without a level is an error")
	}
}
