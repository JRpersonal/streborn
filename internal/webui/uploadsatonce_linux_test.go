package webui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"syscall"
	"testing"
)

// fillUp makes the running upload's file full, as a flash without room is.
// Reading it gives zeros, as the hole in an emptied file does.
func fillUp(t *testing.T, st *otaState) {
	t.Helper()
	full, err := os.OpenFile("/dev/full", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = full.Close() }()
	if err := syscall.Dup3(int(full.Fd()), int(st.tempFile.Fd()), 0); err != nil {
		t.Fatal(err)
	}
}

// overtake is a newer upload that begins now.
func overtake(t *testing.T, rig *ramFirstRig) {
	t.Helper()
	newer, err := rig.s.ota.takeTemp(rig.dst + ".new").create()
	if err != nil {
		t.Fatal(err)
	}
	_ = newer.Close()
}

// assertOvertaken checks that an upload ended with the 409 and left nothing
// that could be swapped in over the newer one.
func assertOvertaken(t *testing.T, name string, rig *ramFirstRig, got receivedAgent, err error) {
	t.Helper()
	if ref := rig.s.agentReceiveRefusal(err); got.ramStaged || ref == nil || ref.Status != 409 {
		t.Errorf("%s: %+v, err = %v, refusal %+v, want the 409 of an overtaken one", name, got, err, ref)
	}
	if _, err := os.Stat(rig.dst + ".new"); err != nil {
		t.Errorf("%s: the newer upload's file: %v", name, err)
	}
	assertGone(t, "the swap stage", rig.stage)
	if rig.s.ota.swapStageHeld.Load() {
		t.Errorf("%s: the swap stage is still claimed", name)
	}
}

// An upload that ran out of room and goes on into memory is overtaken. It must
// end with the 409, whether it breaks off or arrives whole: the app would answer
// a 507 by sending it again, and a whole one would be swapped in over the newer
// agent.
func TestAnOvertakenUploadThatMovesIntoMemoryEnds(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]error{"breaks off": io.ErrUnexpectedEOF, "whole": io.EOF} {
		rig := newRAMFirstRig(t, 60<<20, -1)
		rig.s.logger = discardLogger()
		rig.fx.nandHasRoom = func(string, int64) bool { return true }
		calls := 0
		src := io.MultiReader(bytes.NewReader(patternBytes(128<<10)), readerFunc(func(p []byte) (int, error) {
			if calls++; calls == 1 {
				fillUp(t, rig.s.ota)
				return len(p), nil
			}
			if !rig.s.ota.swapStageHeld.Load() {
				t.Error("precondition: the upload goes on into memory")
			}
			overtake(t, rig)
			return 0, end
		}))
		got, err := rig.s.receiveAgentBinary(rig.dst, src, 256<<10, 30<<20)
		assertOvertaken(t, name, rig, got, err)
	}
}

// An upload is overtaken while it waits for the Spotify engine to go. The newer
// one has emptied its file, so what it wrote before is gone: going on into
// memory would stage zeros in its place, with the right length and hash.
func TestAnUploadOvertakenWhileTheEngineGoesDoesNotStageAHole(t *testing.T) {
	t.Parallel()
	rig := newRAMFirstRig(t, 60<<20, -1)
	rig.s.logger = discardLogger()
	drops := 0
	rig.s.spotifyStop = func() bool {
		if drops++; drops == 1 {
			fillUp(t, rig.s.ota)
			overtake(t, rig)
		}
		return true
	}
	body := patternBytes(3 << 20)
	got, err := rig.s.receiveAgentBinary(rig.dst, bytes.NewReader(body), int64(len(body)), 30<<20)
	if drops == 0 {
		t.Error("precondition: the engine has to go")
	}
	assertOvertaken(t, "engine drop", rig, got, err)
	if errors.Is(err, errInsufficientNAND) {
		t.Errorf("err = %v", err)
	}
}
