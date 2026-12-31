package webui

import (
	"bytes"
	"errors"
	"io"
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
	if err := <-olderErr; !errors.Is(err, errReceiveSuperseded) {
		t.Errorf("the older upload: err = %v, want errReceiveSuperseded", err)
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
