package webui

import (
	"context"
	"os"
	"testing"
	"time"
)

// groupWakeMaster is the device id the zone frames name as the group's main
// speaker in these tests.
const groupWakeMaster = "AABBCCDDEEFF"

func writeStartVolume(t *testing.T, s *Server, v string) {
	t.Helper()
	if err := os.WriteFile(s.startVolumePath, []byte(v), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fieldMemberBox is the member of the field case (mail 2026-12-11): a
// SoundTouch 10 whose agent had just started (nothing remembered), asleep at
// the 41 it read in standby, coming out of standby without a power-on level
// frame of its own.
func fieldMemberBox(t *testing.T) (*wakeLevelBox, *Server) {
	t.Helper()
	b := &wakeLevelBox{level: 41, fwLevel: 0}
	s := newLevelServer(t, b)
	return b, s
}

// memberWokenForGroup runs the main speaker's member wake: a quiet wake a
// zone join follows at once.
func memberWokenForGroup(t *testing.T, s *Server) {
	t.Helper()
	if err := s.quietWakeFor(context.Background(), true, time.Time{}); err != nil {
		t.Fatalf("quiet wake for the group: %v", err)
	}
}

// The field sequence: an ST20 main and an ST10 member in a permanent group,
// start volume 35 on both. The member is woken quietly for the group, joins
// the zone, and the firmware shows 10 a moment after the join. The release
// took that 10 for a level somebody set and left it, and the start volume's
// own power-on watch had stood down for the wake, so the member always
// started at 10. It now comes up at its start volume.
func TestGroupWakeMemberStartsAtItsStartVolumeAfterTheZoneJoin(t *testing.T) {
	t.Parallel()
	b, s := fieldMemberBox(t)
	writeStartVolume(t, s, "35")

	memberWokenForGroup(t, s)
	if got := b.current(); got != 0 {
		t.Fatalf("level %d during the quiet wake, want the mute", got)
	}
	held, powerOn, _ := s.groupWake.armed()
	if vol, from := s.wakeRestoreTarget(held, powerOn); vol != 35 {
		t.Fatalf("the hold restores to %d (%s), want the start volume 35", vol, from)
	}

	b.userSet(10) // the firmware's own level on the zone join
	s.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 35, "zone joined")
	if got := s.rememberedAwakeLevel(); got != 35 {
		t.Fatalf("remembered %d after the release, want the start volume 35", got)
	}
}

// A join whose firmware level lands only after the release wrote the start
// volume: the watch after the restore puts the start volume back.
func TestGroupWakeStartVolumeSurvivesAZoneJoinLevelAfterTheRestore(t *testing.T) {
	t.Parallel()
	b, s := fieldMemberBox(t)
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 100 * time.Millisecond, poll: 10 * time.Millisecond,
		echo: 2 * time.Second, settle: time.Second}
	writeStartVolume(t, s, "35")

	memberWokenForGroup(t, s)
	s.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 35, "zone joined")
	b.userSet(10) // the firmware, a moment late
	waitLevel(t, b, 35, "the firmware's level after the restore")
}

// The hold before the join timed out (13:28 in the field case): the speaker
// was switched on all the same and comes back at the start volume, not at
// the 41 it read in standby.
func TestGroupWakeWithoutAJoinComesBackAtTheStartVolume(t *testing.T) {
	t.Parallel()
	b, s := fieldMemberBox(t)
	writeStartVolume(t, s, "35")
	memberWokenForGroup(t, s)
	s.restoreQuietWakeVolume("no zone join")
	waitLevel(t, b, 35, "no join")
}

// A level the listener set during the hold is theirs: the group volume (it
// reaches a member through STR's volume API) and a volume key on the speaker
// are both left as they are.
func TestGroupWakeLeavesALevelThePersonSetDuringTheHold(t *testing.T) {
	t.Parallel()
	t.Run("through STR's volume API", func(t *testing.T) {
		t.Parallel()
		b, s := fieldMemberBox(t)
		writeStartVolume(t, s, "35")
		memberWokenForGroup(t, s)
		putBoxVolume(t, s, 22)
		writes := len(b.levelWrites())
		s.NoteBoxZoneState(groupWakeMaster)
		time.Sleep(30 * time.Millisecond)
		if got := b.current(); got != 22 {
			t.Fatalf("level %d, the 22 set during the hold was overwritten", got)
		}
		if w := b.levelWrites(); len(w) != writes {
			t.Fatalf("the release wrote %v over the listener's level", w[writes:])
		}
	})
	t.Run("with a volume key", func(t *testing.T) {
		t.Parallel()
		b, s := fieldMemberBox(t)
		writeStartVolume(t, s, "35")
		memberWokenForGroup(t, s)
		s.NoteBoxVolumeKey("VOLUME_UP", false, true, time.Now())
		b.userSet(3)
		s.NoteBoxZoneState(groupWakeMaster)
		time.Sleep(30 * time.Millisecond)
		if got := b.current(); got != 3 {
			t.Fatalf("level %d, the 3 set with the volume key was overwritten", got)
		}
	})
}

// A person's volume change from before the wake does not count as one during
// the hold: the speaker was switched on and starts at its start volume.
func TestGroupWakeIgnoresAVolumeChangeFromBeforeTheHold(t *testing.T) {
	t.Parallel()
	b, s := fieldMemberBox(t)
	writeStartVolume(t, s, "35")
	putBoxVolume(t, s, 41)
	b.sleep()
	time.Sleep(2 * time.Millisecond) // the change is clearly before the hold
	memberWokenForGroup(t, s)
	b.userSet(10)
	s.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 35, "zone joined")
}

// The volume ceiling still holds: a start volume above it comes back at the
// ceiling.
func TestGroupWakeStartVolumeStaysUnderTheCeiling(t *testing.T) {
	t.Parallel()
	b, s := fieldMemberBox(t)
	writeStartVolume(t, s, "35")
	if err := os.WriteFile(s.maxVolumePath, []byte("30"), 0o644); err != nil {
		t.Fatal(err)
	}
	memberWokenForGroup(t, s)
	b.userSet(10)
	s.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 30, "zone joined under the ceiling")
}

// Without a start volume nothing changes: the level the speaker shows at the
// release is left, as before.
func TestGroupWakeWithoutAStartVolumeLeavesTheJoinLevel(t *testing.T) {
	t.Parallel()
	b, s := fieldMemberBox(t)
	memberWokenForGroup(t, s)
	b.userSet(10)
	writes := len(b.levelWrites())
	s.NoteBoxZoneState(groupWakeMaster)
	time.Sleep(30 * time.Millisecond)
	if got := b.current(); got != 10 {
		t.Fatalf("level %d, want the 10 left as it was", got)
	}
	if w := b.levelWrites(); len(w) != writes {
		t.Fatalf("the release wrote %v without a start volume", w[writes:])
	}
}

// A wake that failed is not a power-on: its release leaves a level it finds
// alone, also with a start volume set.
func TestFailedGroupWakeDoesNotSetTheStartVolume(t *testing.T) {
	t.Parallel()
	b, s := fieldMemberBox(t)
	writeStartVolume(t, s, "35")
	s.quietWakeWakeFn = func(context.Context, bool) error { return context.DeadlineExceeded }
	if err := s.quietWakeFor(context.Background(), true, time.Time{}); err == nil {
		t.Fatal("the failed wake was reported as a success")
	}
	time.Sleep(30 * time.Millisecond)
	if got := b.current(); got != 41 {
		t.Fatalf("level %d after a failed wake, want the 41 left alone", got)
	}
}
