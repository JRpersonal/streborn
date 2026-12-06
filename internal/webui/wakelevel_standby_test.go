package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// putBoxVolume sets the level through STR's own volume API, the way the app's
// and the phone page's sliders and Home Assistant do.
func putBoxVolume(t *testing.T, s *Server, level int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/box/volume", strings.NewReader(`{"value":`+strconv.Itoa(level)+`}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.handleBoxVolume(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/box/volume %d: status %d %s", level, rec.Code, rec.Body.String())
	}
}

// sendFrames switches the box's volume frames on or off: a sleeping speaker
// sends none for a level written into it.
func (b *wakeLevelBox) sendFrames(on bool) {
	b.mu.Lock()
	b.noFrames = !on
	b.mu.Unlock()
}

// Live on a Portable (v1.12.1-59): a fleet roll left the speaker at another
// level, it was set to 45 through STR while in standby (Bose /volume read 45),
// and a quiet wake for a group then put back the 15 remembered from before
// standby ("from=the level before standby remembered=15 powerOn=30").
func TestQuietWakeBringsBackTheLevelSetInStandby(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 15, fwLevel: 30}
	s := newLevelServer(t, b)
	s.NoteBoxVolumeLevel(15) // awake at 15 before standby

	b.sendFrames(false) // asleep: no volume frame for the write
	putBoxVolume(t, s, 45)
	if got := s.rememberedAwakeLevel(); got != 45 {
		t.Fatalf("remembered %d after the level was set in standby, want 45", got)
	}
	b.sendFrames(true)

	quietWakeOrFail(t, s, "group")
	if got := b.current(); got != 0 {
		t.Fatalf("level %d during the quiet wake, want the mute", got)
	}
	held, powerOn, _ := s.groupWake.armed()
	if vol, from := s.wakeRestoreTarget(held, powerOn); vol != 45 {
		t.Fatalf("the hold restores to %d (%s), want 45", vol, from)
	}
	s.restoreQuietWakeVolume("zone joined")
	waitLevel(t, b, 45, "release")
	if got := s.rememberedAwakeLevel(); got != 45 {
		t.Fatalf("remembered %d after the release, want 45", got)
	}
}

// A volume frame that does arrive while the speaker sleeps (a level set over
// the Bose port by another app) is taken for the level the same way.
func TestQuietWakeBringsBackALevelFrameSeenInStandby(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 15, fwLevel: 30}
	s := newLevelServer(t, b)
	s.NoteBoxVolumeLevel(15)
	b.userSet(45) // asleep, the frame reaches STR

	quietWakeOrFail(t, s, "group")
	s.restoreQuietWakeVolume("zone joined")
	waitLevel(t, b, 45, "release")
}

// The muted wake for a new play (no start volume configured) brings back the
// level set in standby too, not the one from before.
func TestNewPlayWakeBringsBackTheLevelSetInStandby(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 15, fwLevel: 30}
	s := newLevelServer(t, b)
	s.NoteBoxVolumeLevel(15)
	b.sendFrames(false)
	putBoxVolume(t, s, 45)
	b.sendFrames(true)

	playSent := s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)
	playSent(true)
	waitLevel(t, b, 45, "new play")
}

// A level set through STR while a quiet wake holds the speaker is somebody's
// choice as well: the release leaves it, and it is the level from then on.
func TestLevelSetDuringAQuietWakeHoldIsKept(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 15, fwLevel: 30}
	s := newLevelServer(t, b)
	s.NoteBoxVolumeLevel(15)
	quietWakeOrFail(t, s, "group")
	putBoxVolume(t, s, 40)
	writes := len(b.levelWrites())
	s.restoreQuietWakeVolume("zone joined")
	time.Sleep(20 * time.Millisecond)
	if got := b.current(); got != 40 {
		t.Fatalf("level %d after the release, want the 40 set meanwhile", got)
	}
	if w := b.levelWrites(); len(w) != writes {
		t.Fatalf("the release wrote %v over the level set meanwhile", w[writes:])
	}
	if got := s.rememberedAwakeLevel(); got != 40 {
		t.Fatalf("remembered %d, want 40", got)
	}
}

// A 0 set through STR (a mute from the slider) is never the level a wake puts
// back.
func TestZeroSetInStandbyIsNotRemembered(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 15, fwLevel: 30}
	s := newLevelServer(t, b)
	s.NoteBoxVolumeLevel(25)
	b.sendFrames(false)
	putBoxVolume(t, s, 0)
	if got := s.rememberedAwakeLevel(); got != 25 {
		t.Fatalf("remembered %d after a 0 was set, want the 25 from before", got)
	}
}

// The sleep timer puts the level back into the sleeping speaker after its
// fade. With nothing remembered before (the agent started while it played),
// that level is the one the next wake of STR's own brings back.
func TestSleepFadeRestoreIsRememberedForTheNextWake(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 20}}
	s := newSleepServer()
	f.install(s)

	s.armSleep(200*time.Millisecond, false)
	if !waitFor(func() bool { _, after, _ := setsFor(f.eventList(), selfHost); return len(after) > 0 }) {
		t.Fatalf("the fade did not finish; events: %v", f.eventList())
	}
	if !waitFor(func() bool { return s.rememberedAwakeLevel() == 20 }) {
		t.Fatalf("remembered level = %d after the fade, want the 20 put back", s.rememberedAwakeLevel())
	}
}
