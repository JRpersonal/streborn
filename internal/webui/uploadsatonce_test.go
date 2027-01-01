package webui

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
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
	// The copy can stop before the newer upload is through with create.
	var ended atomic.Bool
	overtaken := make(chan struct{})
	go func() {
		defer close(overtaken)
		for written() < 1<<20 && !ended.Load() {
			runtime.Gosched()
		}
		if newer, err := st.takeTemp(temp.path).create(); err != nil {
			t.Error(err)
		} else {
			_ = newer.Close()
		}
	}()
	err = copyStageToNAND(stage, out, make([]byte, 32<<10))
	ended.Store(true)
	<-overtaken
	if !errors.Is(err, errReceiveSuperseded) {
		t.Errorf("err = %v, want errReceiveSuperseded", err)
	}
	// The newer upload has emptied the file, and a last step can have followed.
	if n := written(); n == size {
		t.Error("the overtaken copy wrote on to the end")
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

// A copy that finds no room because a newer one is being written must not take
// the swap: that would replace the newer agent after all.
func TestAnOvertakenCopyThatFindsNoRoomIsNotSwappedIn(t *testing.T) {
	t.Parallel()
	rig := newRAMFirstRig(t, 60<<20, 60<<10)
	body := patternBytes(2 << 20)
	rig.fx.stageToNAND = func(_ string, out *os.File, _ []byte) error {
		_ = out.Close()
		newer, err := rig.s.ota.takeTemp(out.Name()).create()
		if err != nil {
			t.Fatal(err)
		}
		_ = newer.Close()
		return &os.PathError{Op: "write", Path: out.Name(), Err: syscall.ENOSPC}
	}
	got, err := rig.s.receiveAgentBinary(rig.dst, bytes.NewReader(body), int64(len(body)), 30<<20)
	if !errors.Is(err, errReceiveSuperseded) || got.ramStaged {
		t.Errorf("got %+v, %v, want errReceiveSuperseded and no swap", got, err)
	}
	if rig.s.ota.swapStageHeld.Load() {
		t.Error("the swap stage is still claimed")
	}
	assertGone(t, "the swap stage", rig.stage)
	assertNoRAMFirstStages(t, rig.stageDir)
	if _, err := os.Stat(rig.dst + ".new"); err != nil {
		t.Errorf("the newer upload's file: %v", err)
	}
}

// The file of an overtaken upload gives its room back at once, also while that
// upload only waits for its next bytes. A file somebody has moved elsewhere, over
// the agent for example, stays whole.
func TestANewerUploadEmptiesOnlyTheRemovedFile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("needs the link count")
	}
	for _, moved := range []bool{false, true} {
		dst := filepath.Join(t.TempDir(), "agent")
		st := &ramFirstState{}
		old, err := st.takeTemp(dst + ".new").create()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Write(make([]byte, 1000)); err != nil {
			t.Fatal(err)
		}
		if moved { // as a push over SSH does with the file it wrote into
			if err := os.Rename(dst+".new", dst); err != nil {
				t.Fatal(err)
			}
		}
		newer, err := st.takeTemp(dst + ".new").create()
		if err != nil {
			t.Fatal(err)
		}
		want := int64(0)
		if moved {
			want = 1000
		}
		if fi, err := old.Stat(); err != nil || fi.Size() != want {
			t.Errorf("moved %v: the older file: %v, %v, want %d bytes", moved, fi, err, want)
		}
		_ = old.Close()
		_ = newer.Close()
	}
}

// Three uploads that start close together: the memory is enough for two whole
// ones. The third must see what the first two still expect, not only what has
// arrived, and take the way straight onto the flash.
func TestUploadsAtOnceDoNotPromiseTheSameMemoryTwice(t *testing.T) {
	t.Parallel()
	const need = 4 << 20
	for name, c := range map[string]struct{ stageAvail, memKB int64 }{
		"memory":       {1 << 30, (2*need + ramFirstMemFloor + need/2) / 1024},
		"the RAM disk": {2*need + ramFirstStageSlack + need/2, 1 << 20},
	} {
		rig := newRAMFirstRig(t, 0, 0)
		var dropped atomic.Bool
		rig.fx.nandHasRoom = func(string, int64) bool { return dropped.Load() }
		rig.fx.nandAvail = func(string) (int64, int64, bool) { return 0, 1 << 30, true }
		rig.s.spotifyStop = func() bool { dropped.Store(true); return true }
		inRAM := func() (sum int64) { // what has arrived is no longer free
			for _, p := range ramFirstStages(t, rig.stageDir) {
				if fi, err := os.Stat(p); err == nil {
					sum += fi.Size()
				}
			}
			return sum
		}
		rig.fx.ramStageAvail = func(string) (int64, bool) { return c.stageAvail - inRAM(), true }
		rig.fx.memAvailableKB = func() int64 { return c.memKB - inRAM()/1024 }

		release := make(chan struct{})
		var wg sync.WaitGroup
		for i := range 3 {
			begun := make(chan struct{})
			wg.Add(1)
			go func() {
				defer wg.Done()
				first := true
				src := io.MultiReader(bytes.NewReader(make([]byte, 64<<10)), readerFunc(func([]byte) (int, error) {
					if first {
						first = false
						close(begun)
					}
					<-release
					return 0, errors.New("connection reset by peer")
				}))
				_, _ = rig.s.receiveAgentBinary(rig.dst, src, need, 30<<20)
			}()
			<-begun
			if got, want := len(ramFirstStages(t, rig.stageDir)), min(i+1, 2); got != want {
				t.Errorf("%s: %d uploads in memory after %d have begun, want %d", name, got, i+1, want)
			}
		}
		close(release)
		wg.Wait()
		if n := len(rig.s.ota.ramFirstActive); n != 0 {
			t.Errorf("%s: %d claims are left after all have ended", name, n)
		}
		if stage := rig.s.ramFirstRoute(need); stage == "" {
			t.Errorf("%s: a single upload after them no longer goes into memory", name)
		}
	}
}

// A claim on the memory ends with its upload, also when that panics, and counts
// down as the bytes arrive.
func TestTheClaimOnTheMemoryEndsWithItsUpload(t *testing.T) {
	t.Parallel()
	rig := newRAMFirstRig(t, 60<<20, 60<<10)
	expected := func() int64 {
		rig.s.ota.ramFirstActiveMu.Lock()
		defer rig.s.ota.ramFirstActiveMu.Unlock()
		return rig.s.ota.expectedLocked()
	}
	const need = 4 << 20
	src := io.MultiReader(bytes.NewReader(make([]byte, 1<<20)), readerFunc(func([]byte) (int, error) {
		if got := expected(); got != need-1<<20 {
			t.Errorf("after 1 MB of 4: %d bytes expected", got)
		}
		panic("in the middle of the body")
	}))
	func() {
		defer func() { _ = recover() }()
		_, _ = rig.s.receiveAgentBinary(rig.dst, src, need, 30<<20)
	}()
	assertNoRAMFirstStages(t, rig.stageDir)
	if n := len(rig.s.ota.ramFirstActive); n != 0 {
		t.Errorf("%d claims left after the panic", n)
	}

	// A whole one expects nothing more, even if it was shorter than announced.
	body := patternBytes(1 << 20)
	got, err := rig.s.receiveAgentBinary(rig.dst, bytes.NewReader(body), need, 30<<20)
	if err != nil || got.ramFirstStage == "" {
		t.Fatalf("%+v, %v", got, err)
	}
	if n := expected(); n != 0 {
		t.Errorf("a whole upload still expects %d bytes", n)
	}

	// An upload that goes on into the swap stage claims its share as well.
	rig.s.ota.releaseRAMFirstStage(got.ramFirstStage)
	src = io.MultiReader(bytes.NewReader(body[:64<<10]), readerFunc(func([]byte) (int, error) {
		if got := expected(); got != need-64<<10 {
			t.Errorf("the swap stage after 64 KB: %d bytes expected", got)
		}
		return 0, errors.New("connection reset by peer")
	}))
	_, _ = rig.s.spillToRAMStage(rig.s.ota.takeTemp(""), nil, 0, nil, src, sha256.New(), make([]byte, 32<<10), need, 30<<20, errInsufficientNAND)
	if n := len(rig.s.ota.ramFirstActive); n != 0 {
		t.Errorf("%d claims left after the spill", n)
	}
}

// A push over SSH that has put its own file at the name does not take the
// ownership. The copy it stops must leave that file alone.
func TestAnOvertakenCopyLeavesTheSSHFileAlone(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("an open file cannot be removed there")
	}
	rig := newRAMFirstRig(t, 60<<20, 60<<10)
	body := patternBytes(2 << 20)
	tmp := rig.dst + ".new"
	rig.fx.stageToNAND = func(stage string, out *os.File, buf []byte) error {
		if err := os.Remove(tmp); err != nil {
			t.Error(err)
		}
		mustWrite(t, tmp, []byte("ssh"), 0o755)
		return copyStageToNAND(stage, out, buf)
	}
	check := func(way string, err error) {
		if !errors.Is(err, errReceiveSuperseded) {
			t.Errorf("%s: err = %v, want errReceiveSuperseded", way, err)
		}
		if b, _ := os.ReadFile(tmp); string(b) != "ssh" {
			t.Errorf("%s: the pushed file holds %q", way, b)
		}
	}
	_, err := rig.s.receiveAgentBinary(rig.dst, bytes.NewReader(body), int64(len(body)), 30<<20)
	check("memory first", err)
	stage := filepath.Join(rig.stageDir, "whole")
	mustWrite(t, stage, body, 0o600)
	check("the second copy", rig.s.reinstallFromRAMFirstStage(stage, rig.dst))
}

// What an interrupted update left behind goes as soon as the next one begins,
// also when that one is received into memory first.
func TestAnUploadRemovesTheLeftoverOfAnEarlierOne(t *testing.T) {
	t.Parallel()
	rig := newRAMFirstRig(t, 60<<20, 60<<10)
	mustWrite(t, rig.dst+".new", []byte("left behind"), 0o755)
	src := &failingReader{r: bytes.NewReader(make([]byte, 1<<20)), left: 64 << 10}
	if _, err := rig.s.receiveAgentBinary(rig.dst, src, 1<<20, 30<<20); err == nil {
		t.Fatal("precondition: the upload breaks off")
	}
	assertGone(t, "the leftover", rig.dst+".new")
}

// Emptying the older upload's file goes by its handle. The file at the name can
// be another process's, linked or moved over the agent by it.
func TestANewerUploadDoesNotEmptyTheFileAtTheName(t *testing.T) {
	t.Parallel()
	dst := filepath.Join(t.TempDir(), "agent")
	mustWrite(t, dst+".new", []byte("pushed over SSH"), 0o755)
	if err := os.Link(dst+".new", dst); err != nil {
		t.Skip(err)
	}
	f, err := (&ramFirstState{}).takeTemp(dst + ".new").create()
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if b, _ := os.ReadFile(dst); string(b) != "pushed over SSH" {
		t.Errorf("the agent holds %q", b)
	}
}

// Either the newer upload has the agent, or the swap has. An upload overtaken
// after its last byte is not swapped in, and one that begins after the helper
// has started is refused as busy: the helper would replace what it installs.
func TestAnUploadIsNotSwappedInOverANewerOne(t *testing.T) {
	t.Parallel()
	rec, s := newOTASeamServer(t, "sm2", testAgentBin)
	dir := t.TempDir()
	s.otaEffects.paths.ramStageTarget = filepath.Join(dir, "stage")
	mustWrite(t, filepath.Join(dir, "stage"), []byte("staged"), 0o755)
	tmp := filepath.Join(dir, "agent.new")

	got := receivedAgent{size: 6, ramStaged: true, temp: s.ota.takeTemp(tmp)}
	s.ota.takeTemp(tmp)
	if _, _, err := s.armRAMStagedSwap(testAgentBin, got); !errors.Is(err, errReceiveSuperseded) || len(rec.started) != 0 {
		t.Errorf("err = %v, %d helpers, want errReceiveSuperseded and none", err, len(rec.started))
	}

	got.temp = s.ota.takeTemp(tmp)
	if _, _, err := s.armRAMStagedSwap(testAgentBin, got); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ota.takeTemp(tmp).create(); !errors.Is(err, errSwapStageBusy) {
		t.Errorf("a new upload beside the armed swap: err = %v, want errSwapStageBusy", err)
	}
	assertGone(t, "its file", tmp)

	for range 200 {
		s.ota.swapArmed.Store(false)
		got.temp = s.ota.takeTemp(tmp)
		created := make(chan bool)
		go func() {
			f, err := s.ota.takeTemp(tmp).create()
			_ = f.Close()
			created <- err == nil
		}()
		_, _, err := s.armRAMStagedSwap(testAgentBin, got)
		if <-created == (err == nil) {
			t.Fatalf("the swap: %v, and the newer upload got the same answer", err)
		}
	}
}

// The swap stage comes free when its upload panics. And an upload that needs it
// counts what the others still expect.
func TestTheSwapStageComesFreeAndCountsTheOthers(t *testing.T) {
	t.Parallel()
	rig := newRAMFirstRig(t, 60<<20, (ramFirstMemFloor+(6<<20))/1024)
	const need = 4 << 20
	spill := func(src io.Reader) (receivedAgent, error) {
		return rig.s.spillToRAMStage(rig.s.ota.takeTemp(""), nil, 0, nil, src, sha256.New(), make([]byte, 32<<10), need, 30<<20, errInsufficientNAND)
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = spill(readerFunc(func([]byte) (int, error) { panic("in the middle of the body") }))
	}()
	assertGone(t, "the swap stage", rig.stage)
	if rig.s.ota.swapStageHeld.Load() || len(rig.s.ota.ramFirstActive) != 0 {
		t.Error("the swap stage is still claimed after the panic")
	}

	other := rig.s.ramFirstRoute(need)
	if other == "" {
		t.Fatal("precondition: the first upload goes into memory")
	}
	if _, err := spill(bytes.NewReader(patternBytes(4096))); !errors.Is(err, errSwapStageBusy) {
		t.Errorf("beside another upload: err = %v, want errSwapStageBusy", err)
	}
	rig.s.ota.releaseRAMFirstStage(other)
	rig.fx.memAvailableKB = func() int64 { return 1024 } // alone it is the last way
	if got, err := spill(bytes.NewReader(patternBytes(4096))); err != nil || !got.ramStaged {
		t.Errorf("alone: %+v, %v", got, err)
	}
}

// An upload that is already overtaken neither takes the swap stage nor reads on,
// and one overtaken while its first part is copied answers so, not with a full
// storage: its file was emptied under it.
func TestAnOvertakenUploadDoesNotReportAFullStorage(t *testing.T) {
	t.Parallel()
	rig := newRAMFirstRig(t, 60<<20, 60<<10)
	read := false
	src := readerFunc(func([]byte) (int, error) { read = true; return 0, io.EOF })
	spill := func(temp tempFile, part *os.File) error {
		_, err := rig.s.spillToRAMStage(temp, part, 4096, nil, src, sha256.New(), make([]byte, 4096), 8192, 30<<20, errInsufficientNAND)
		return err
	}
	old := rig.s.ota.takeTemp("")
	rig.s.ota.takeTemp("")
	if err := spill(old, nil); !errors.Is(err, errReceiveSuperseded) || read {
		t.Errorf("already overtaken: err = %v, body read on %v", err, read)
	}

	part, err := os.Create(filepath.Join(t.TempDir(), "part"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = part.Close() }()
	rig.fx.memAvailableKB = func() int64 { // between the first question and the copy
		rig.s.ota.takeTemp("")
		return -1
	}
	if err := spill(rig.s.ota.takeTemp(""), part); !errors.Is(err, errReceiveSuperseded) || errors.Is(err, errInsufficientNAND) {
		t.Errorf("overtaken during the copy: err = %v, want errReceiveSuperseded", err)
	}
	assertGone(t, "the swap stage", rig.stage)
}
