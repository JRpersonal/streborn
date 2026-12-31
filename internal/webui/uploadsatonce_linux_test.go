package webui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"syscall"
	"testing"
)

// An upload that ran out of room and goes on into memory is overtaken. It must
// end with the 409: the app would answer a 507 by sending it again.
func TestAnOvertakenUploadThatMovesIntoMemoryEnds(t *testing.T) {
	t.Parallel()
	rig := newRAMFirstRig(t, 60<<20, -1)
	rig.s.logger = discardLogger()
	rig.fx.nandHasRoom = func(string, int64) bool { return true }
	calls := 0
	src := io.MultiReader(bytes.NewReader(patternBytes(128<<10)), readerFunc(func(p []byte) (int, error) {
		if calls++; calls == 1 {
			// From here on the upload's file is full.
			full, err := os.OpenFile("/dev/full", os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = full.Close() }()
			if err := syscall.Dup3(int(full.Fd()), int(rig.s.ota.tempFile.Fd()), 0); err != nil {
				t.Fatal(err)
			}
			return len(p), nil
		}
		if !rig.s.ota.swapStageHeld.Load() {
			t.Error("precondition: the upload goes on into memory")
		}
		newer, err := rig.s.ota.takeTemp(rig.dst + ".new").create()
		if err != nil {
			t.Fatal(err)
		}
		_ = newer.Close()
		return 0, io.ErrUnexpectedEOF
	}))
	_, err := rig.s.receiveAgentBinary(rig.dst, src, 256<<10, 30<<20)
	if ref := rig.s.agentReceiveRefusal(err); !errors.Is(err, errReceiveSuperseded) || ref == nil || ref.Status != 409 {
		t.Errorf("err = %v, refusal %+v, want the 409 of an overtaken one", err, ref)
	}
	if _, err := os.Stat(rig.dst + ".new"); err != nil {
		t.Errorf("the newer upload's file: %v", err)
	}
	assertGone(t, "the swap stage", rig.stage)
}
