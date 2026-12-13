package spotify

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

func lowDiskTestManager(t *testing.T) *Manager {
	t.Helper()
	return New("", t.TempDir(), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func withFreeBytes(t *testing.T, fn func(string) (int64, bool)) {
	t.Helper()
	prev := freeBytesFn
	freeBytesFn = fn
	t.Cleanup(func() { freeBytesFn = prev })
}

// The v1.17.0 field case: an ST30 with 1.9 MiB free had the engine on disk and
// never started it, because the threshold was 2 MiB. The engine writes about
// 10 KB; a box with that much room must start it.
func TestEngineStartsWithTheRoomTheST30HadAfterV1170(t *testing.T) {
	withFreeBytes(t, func(string) (int64, bool) { return 1924 * 1024, true })
	m := lowDiskTestManager(t)
	if !m.diskSpaceOK() {
		t.Fatal("engine refused with 1924 KB free; that kept Spotify silent on the 27 MB boxes after v1.17.0")
	}
	if low, _ := m.LowDiskState(); low {
		t.Error("LowDiskState reports low with 1924 KB free")
	}
}

func TestEngineHeldBackOnATrulyFullNAND(t *testing.T) {
	withFreeBytes(t, func(string) (int64, bool) { return 100 * 1024, true })
	m := lowDiskTestManager(t)
	if m.diskSpaceOK() {
		t.Fatal("engine started with 100 KB free")
	}
	low, freeKB := m.LowDiskState()
	if !low || freeKB != 100 {
		t.Errorf("LowDiskState = %v, %d; want true, 100", low, freeKB)
	}
}

// Below the line the reclaim hook runs first, and when it frees enough the
// engine starts without waiting for a reboot.
func TestLowDiskReclaimFreesRoomBeforeRefusing(t *testing.T) {
	free := int64(200 * 1024)
	withFreeBytes(t, func(string) (int64, bool) { return free, true })
	m := lowDiskTestManager(t)
	calls := 0
	m.SetLowDiskReclaim(func() { calls++; free = 900 * 1024 })
	if !m.diskSpaceOK() {
		t.Fatal("engine refused although the reclaim freed enough room")
	}
	if calls != 1 {
		t.Errorf("reclaim ran %d times, want 1", calls)
	}
	if low, _ := m.LowDiskState(); low {
		t.Error("LowDiskState still low after a successful reclaim")
	}
}

// A box that stays full does not run the reclaim on every 30 s re-check.
func TestLowDiskReclaimIsThrottled(t *testing.T) {
	withFreeBytes(t, func(string) (int64, bool) { return 100 * 1024, true })
	m := lowDiskTestManager(t)
	calls := 0
	m.SetLowDiskReclaim(func() { calls++ })
	for i := 0; i < 5; i++ {
		m.diskSpaceOK()
	}
	if calls != 1 {
		t.Fatalf("reclaim ran %d times in a row, want 1", calls)
	}
	m.mu.Lock()
	m.lastLowDiskReclaimAt = time.Now().Add(-lowDiskReclaimEvery - time.Second)
	m.mu.Unlock()
	m.diskSpaceOK()
	if calls != 2 {
		t.Errorf("reclaim did not run again after the throttle window: %d calls", calls)
	}
}
