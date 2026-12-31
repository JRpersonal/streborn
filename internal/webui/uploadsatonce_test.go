package webui

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Two uploads of different builds, both received into memory first: the second
// is complete while the first is still being copied onto the flash. What is
// installed must be the second, without a byte of the first.
func TestTwoCopiesFromMemoryDoNotMix(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("an open file cannot be removed there")
	}
	older, newer := bytes.Repeat([]byte("a"), 28<<20), bytes.Repeat([]byte("b"), 4<<20)
	rig := newRAMFirstRig(t, 60<<20, 60<<10)
	rig.s.logger = discardLogger()
	var dropped atomic.Bool // room only once the engine is gone
	rig.fx.nandHasRoom = func(string, int64) bool { return dropped.Load() }
	rig.fx.nandAvail = func(string) (int64, int64, bool) { return 0, 0, true }
	rig.s.spotifyStop = func() bool { dropped.Store(true); return true }
	olderErr := make(chan error, 1)
	copying := func() bool {
		fi, err := os.Stat(rig.dst + ".new")
		return err == nil && fi.Size() >= 2<<20
	}
	started := false
	// The newer body ends once the older one is on its way onto the flash.
	body := io.MultiReader(bytes.NewReader(newer), readerFunc(func([]byte) (int, error) {
		if !started {
			started = true
			go func() {
				_, err := rig.s.receiveAgentBinary(rig.dst, bytes.NewReader(older), int64(len(older)), 30<<20)
				olderErr <- err
			}()
			for end := time.Now().Add(20 * time.Second); !copying() && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
		}
		return 0, io.EOF
	}))
	got, err := rig.s.receiveAgentBinary(rig.dst, body, int64(len(newer)), 30<<20)
	if err != nil {
		t.Fatalf("the newer upload: %v", err)
	}
	rig.s.ota.releaseRAMFirstStage(got.ramFirstStage)
	err = <-olderErr
	if ref := rig.s.agentReceiveRefusal(err); !errors.Is(err, errReceiveSuperseded) || ref == nil || ref.Status != http.StatusConflict {
		t.Errorf("the older upload: err = %v, refusal %+v, want the 409 of an overtaken one", err, ref)
	}
	b, _ := os.ReadFile(rig.dst)
	if n := bytes.Count(b, []byte("b")); n != len(newer) || len(b) != n {
		t.Errorf("the installed agent has %d bytes, %d of them from the newer upload, want %d", len(b), n, len(newer))
	}
}

// Many uploads at once: the agent's path always holds one upload's whole file.
func TestUploadsAtOnceNeverMix(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("an open file cannot be removed there")
	}
	s := newDeferredRouteServer(t)
	s.logger = discardLogger()
	dst := filepath.Join(t.TempDir(), "streborn-armv7l")
	const size = 64 << 10
	check := func() {
		b, err := os.ReadFile(dst)
		if err != nil {
			return // nobody installed yet
		}
		if len(b) != size || !bytes.Equal(b, bytes.Repeat(b[:1], size)) {
			t.Errorf("the agent's path holds a mix or a part, %d bytes", len(b))
		}
	}
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := bytes.Repeat([]byte{byte('a' + w)}, size)
			for range 40 {
				_, _ = s.receiveAgentBinary(dst, bytes.NewReader(body), size, 1<<20)
				check()
			}
		}()
	}
	wg.Wait()
	check()
	if _, err := os.Stat(dst); err != nil {
		t.Error("nothing was installed")
	}
}

// A copy that was overtaken must stop: its file has no name any more, but takes
// room on the flash until it is closed, and the newer copy needs that room.
func TestAnOvertakenCopyStopsWriting(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("an open file cannot be removed there")
	}
	dir := t.TempDir()
	stage := filepath.Join(dir, "stage")
	mustWrite(t, stage, nil, 0o600)
	const size = 128 << 20
	if err := os.Truncate(stage, size); err != nil {
		t.Fatal(err)
	}
	st := &ramFirstState{}
	temp := st.takeTemp(filepath.Join(dir, "agent.new"))
	out, err := temp.create()
	if err != nil {
		t.Fatal(err)
	}
	same, err := os.Open(temp.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = same.Close() }()
	written := func() int64 {
		fi, err := same.Stat()
		if err != nil {
			t.Error(err)
			return size
		}
		return fi.Size()
	}
	go func() {
		for written() < 1<<20 {
			runtime.Gosched()
		}
		if newer, err := st.takeTemp(temp.path).create(); err != nil {
			t.Error(err)
		} else {
			_ = newer.Close()
		}
	}()
	if err := copyStageToNAND(stage, out, make([]byte, 32<<10)); !errors.Is(err, errReceiveSuperseded) {
		t.Errorf("err = %v, want errReceiveSuperseded", err)
	}
	if n := written(); n == 0 || n == size {
		t.Errorf("the overtaken copy wrote %d bytes, want it stopped in the middle", n)
	}
}

// An upload that has only begun, and then breaks off, must not cost another one
// its nearly complete file.
func TestAnUploadThatBreaksOffLeavesTheOtherAlone(t *testing.T) {
	t.Parallel()
	rig := newRAMFirstRig(t, 60<<20, -1)
	body := patternBytes(512 << 10)
	begun := false
	src := io.MultiReader(bytes.NewReader(body), readerFunc(func([]byte) (int, error) {
		if !begun {
			begun = true
			rig.fx.memAvailableKB = func() int64 { return 60 << 10 } // this one goes into memory first
			if _, err := rig.s.receiveAgentBinary(rig.dst, &failingReader{r: bytes.NewReader(body), left: 64 << 10}, int64(len(body)), 30<<20); err == nil {
				t.Error("precondition: the second upload breaks off")
			}
		}
		return 0, io.EOF
	}))
	if _, err := rig.s.receiveAgentBinary(rig.dst, src, int64(len(body)), 30<<20); err != nil {
		t.Fatalf("the complete upload: %v", err)
	}
	if b, _ := os.ReadFile(rig.dst); !bytes.Equal(b, body) {
		t.Errorf("the complete upload is not installed: %d bytes", len(b))
	}
}

// Whoever frees storage (an engine upload, an engine that finds no room to
// start) leaves the agent's temp file alone while something writes it.
func TestFreeingStorageLeavesTheRunningUpdateAlone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		mine  int32
		state func(*otaState)
		stays bool
	}{
		"nothing runs":           {0, func(*otaState) {}, false},
		"only the caller's own":  {1, func(st *otaState) { st.receivesActive.Add(1) }, false},
		"an update runs":         {0, func(st *otaState) { st.receivesActive.Add(1) }, true},
		"another one runs":       {1, func(st *otaState) { st.receivesActive.Add(2) }, true},
		"the rescue agent":       {0, func(st *otaState) { st.rescueWriting.Store(true) }, true},
		"the swap helper is set": {1, func(st *otaState) { st.receivesActive.Add(1); st.swapArmed.Store(true) }, true},
	} {
		dir := t.TempDir()
		agent, engine := filepath.Join(dir, "streborn-armv7l.new"), filepath.Join(dir, "go-librespot.new")
		mustWrite(t, agent, []byte("x"), 0o755)
		mustWrite(t, engine, []byte("x"), 0o755)
		st := &otaState{}
		c.state(st)
		st.removeStaleTemps(dir, c.mine)
		if _, err := os.Stat(agent); (err == nil) != c.stays {
			t.Errorf("%s: the agent's temp file stays: %v, want %v", name, err == nil, c.stays)
		}
		assertGone(t, name+": the engine's temp file", engine)
	}

	// The second copy from memory, after a failed flash verify, is a write too.
	rig := newRAMFirstRig(t, 60<<20, 60<<10)
	stage := filepath.Join(rig.stageDir, "whole")
	mustWrite(t, stage, []byte("agent"), 0o600)
	rig.fx.stageToNAND = func(stage string, out *os.File, buf []byte) error {
		rig.s.ota.removeStaleTemps(filepath.Dir(rig.dst), 0)
		return copyStageToNAND(stage, out, buf)
	}
	if err := rig.s.reinstallFromRAMFirstStage(stage, rig.dst); err != nil {
		t.Errorf("the second copy: %v", err)
	}
}

// run.sh starts only an executable agent, so that is what every way installs.
func TestTheInstalledAgentIsExecutable(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no file modes there")
	}
	body := patternBytes(256 << 10)
	for way, memKB := range map[string]int64{"straight onto the flash": -1, "memory first": 60 << 10} {
		rig := newRAMFirstRig(t, 60<<20, memKB)
		got, err := rig.s.receiveAgentBinary(rig.dst, bytes.NewReader(body), int64(len(body)), 30<<20)
		if err != nil || (got.ramFirstStage != "") != (memKB > 0) {
			t.Fatalf("%s: %+v, %v", way, got, err)
		}
		check := func(what string) {
			if fi, err := os.Stat(rig.dst); err != nil || fi.Mode().Perm()&0o500 != 0o500 || fi.Mode().Perm()&0o111 == 0 {
				t.Errorf("%s: %s is not executable: %v %v", way, what, fi, err)
			}
		}
		check("the agent")
		if got.ramFirstStage != "" {
			if err := rig.s.reinstallFromRAMFirstStage(got.ramFirstStage, rig.dst); err != nil {
				t.Fatal(err)
			}
			check("the second copy")
		}
	}
}
