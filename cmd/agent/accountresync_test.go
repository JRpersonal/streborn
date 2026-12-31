package main

import (
	"sync"
	"testing"
	"time"
)

// fireLog records each check the debouncer ran, with the reads it covered.
type fireLog struct {
	mu    sync.Mutex
	fires []int
	at    []time.Time
}

func (f *fireLog) fire(reads int, _ bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fires = append(f.fires, reads)
	f.at = append(f.at, time.Now())
}

func (f *fireLog) snapshot() ([]int, []time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.fires...), append([]time.Time(nil), f.at...)
}

// waitFires polls until n checks ran or the deadline passed.
func (f *fireLog) waitFires(n int, d time.Duration) []int {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if fires, _ := f.snapshot(); len(fires) >= n {
			return fires
		}
		time.Sleep(5 * time.Millisecond)
	}
	fires, _ := f.snapshot()
	return fires
}

// TestAccountResyncRunsOnceAfterTheLastRead is the ST10 case: the firmware
// read its account twice in quick succession. One check must run, after the
// SECOND read, never one per read and never one between them.
func TestAccountResyncRunsOnceAfterTheLastRead(t *testing.T) {
	const delay = 60 * time.Millisecond
	var log fireLog
	r := newAccountResync(time.Hour, delay, log.fire)

	r.noteAccountRead()
	time.Sleep(delay / 2)
	last := time.Now()
	r.noteAccountRead()

	fires := log.waitFires(1, 2*time.Second)
	if len(fires) != 1 || fires[0] != 2 {
		t.Fatalf("checks = %v, want exactly one covering both reads", fires)
	}
	_, at := log.snapshot()
	if gap := at[0].Sub(last); gap < delay {
		t.Errorf("the check ran %v after the last read, want at least %v", gap, delay)
	}
	// Nothing else is pending: no second check turns up later.
	time.Sleep(3 * delay)
	if fires, _ := log.snapshot(); len(fires) != 1 {
		t.Errorf("checks = %v after the burst went quiet, want exactly one", fires)
	}
}

// TestAccountResyncSeparateBurstsEachGetACheck: a read long after the first
// burst's check is a new wipe and gets its own check.
func TestAccountResyncSeparateBurstsEachGetACheck(t *testing.T) {
	const delay = 30 * time.Millisecond
	var log fireLog
	r := newAccountResync(time.Hour, delay, log.fire)

	r.noteAccountRead()
	if fires := log.waitFires(1, 2*time.Second); len(fires) != 1 {
		t.Fatalf("first burst: checks = %v, want one", fires)
	}
	r.noteAccountRead()
	if fires := log.waitFires(2, 2*time.Second); len(fires) != 2 || fires[1] != 1 {
		t.Fatalf("second burst: checks = %v, want a second check covering one read", fires)
	}
}

// TestAccountResyncChecksReadsAfterTheBootWindow: a music server added on
// another speaker of the home makes this one read its account hours after its
// boot, and drops its keys. Such a read gets its check too, one per burst.
func TestAccountResyncChecksReadsAfterTheBootWindow(t *testing.T) {
	keepLateAccountRead(t)
	var log fireLog
	r := newAccountResync(time.Minute, 20*time.Millisecond, log.fire)
	clock := r.start.Add(92 * time.Minute)
	r.now = func() time.Time { return clock }

	r.noteAccountRead()
	r.noteAccountRead()
	if fires := log.waitFires(1, 2*time.Second); len(fires) != 1 || fires[0] != 2 {
		t.Fatalf("checks = %v for two reads after the boot window, want one covering both", fires)
	}
	if got := lastLateAccountRead(); !got.Equal(clock) {
		t.Errorf("late read noted at %v, want %v", got, clock)
	}
}

// TestAccountResyncLateChecksKeepTheirDistance: somebody switching music
// servers on and off costs one key write a minute at most, and the last change
// is still checked.
func TestAccountResyncLateChecksKeepTheirDistance(t *testing.T) {
	keepLateAccountRead(t)
	var log fireLog
	r := newAccountResync(time.Millisecond, time.Millisecond, log.fire)
	r.start = r.start.Add(-time.Hour)
	r.gap = 300 * time.Millisecond

	r.noteAccountRead()
	log.waitFires(1, 2*time.Second)
	r.noteAccountRead()
	fires := log.waitFires(2, 2*time.Second)
	if len(fires) != 2 {
		t.Fatalf("checks = %v, want the second change checked too", fires)
	}
	if _, at := log.snapshot(); at[1].Sub(at[0]) < 250*time.Millisecond {
		t.Errorf("the checks ran %v apart, want the gap kept", at[1].Sub(at[0]))
	}
}

// keepLateAccountRead starts the test without a late account read and puts the
// old value back.
func keepLateAccountRead(t *testing.T) {
	t.Helper()
	old, gone := lateAccountRead.Swap(0), lateChecksGone.Swap(0)
	t.Cleanup(func() { lateAccountRead.Store(old); lateChecksGone.Store(gone) })
}

// TestAccountResyncReportsLateReadsSparingly: a read after the boot window is
// reported (it is the moment the keys go missing), but a firmware that reads its account every few minutes must not
// write a line each time.
func TestAccountResyncReportsLateReadsSparingly(t *testing.T) {
	keepLateAccountRead(t)
	var log fireLog
	r := newAccountResync(time.Minute, time.Hour, log.fire)
	t.Cleanup(func() { r.timer.Stop() })
	clock := r.start.Add(2 * time.Minute)
	r.now = func() time.Time { return clock }

	r.noteAccountRead() // reported
	first := r.lateLogged
	if first.IsZero() || r.late != 0 {
		t.Fatalf("first late read: lateLogged=%v late=%d, want it reported and the count reset", first, r.late)
	}
	clock = clock.Add(5 * time.Minute)
	r.noteAccountRead() // inside the spacing: counted, not reported
	r.noteAccountRead()
	if !r.lateLogged.Equal(first) || r.late != 2 {
		t.Fatalf("reads inside the spacing: lateLogged moved=%v late=%d, want unmoved and 2", !r.lateLogged.Equal(first), r.late)
	}
	clock = clock.Add(lateLogEvery)
	r.noteAccountRead() // spacing over: reported with the reads it covered
	if r.lateLogged.Equal(first) || r.late != 0 {
		t.Fatalf("read after the spacing: lateLogged unmoved=%v late=%d, want a new report and the count reset", r.lateLogged.Equal(first), r.late)
	}
}

// TestAccountResyncStaleTimerDoesNothing: a timer of an older arming that
// fires anyway (Stop lost the race) must neither run the check early nor eat
// the reads the newer arming is waiting for.
func TestAccountResyncStaleTimerDoesNothing(t *testing.T) {
	var log fireLog
	r := newAccountResync(time.Hour, time.Hour, log.fire)
	r.noteAccountRead()
	r.noteAccountRead()
	r.expire(1, false) // the first arming's timer, superseded by the second read
	if fires, _ := log.snapshot(); len(fires) != 0 {
		t.Fatalf("a stale timer ran the check: %v", fires)
	}
	r.expire(2, false)
	if fires, _ := log.snapshot(); len(fires) != 1 || fires[0] != 2 {
		t.Fatalf("checks = %v, want one covering both reads", fires)
	}
	r.mu.Lock()
	if r.timer != nil {
		r.timer.Stop()
	}
	r.mu.Unlock()
}

// TestAskPresetRecheckArmsTheOrdinaryPass: the wired action arms the recheck,
// never the forced full re-write.
func TestAskPresetRecheckArmsTheOrdinaryPass(t *testing.T) {
	presetRecheckAsk.Store(false)
	t.Cleanup(func() { presetRecheckAsk.Store(false) })

	// The action is handed no resync scheduler at all, so it has no way to
	// arm the forced full re-sync: only the ordinary pass can come of it.
	askPresetRecheckAfterAccountRead(nil)(2, false)
	if !presetRecheckAsk.Load() {
		t.Error("the recheck was not armed")
	}
}

// TestAccountResyncBrakes: a firmware that keeps reading its account by itself
// is checked less often after three checks that found the keys gone, and says
// so once. A calm half hour ends it.
func TestAccountResyncBrakes(t *testing.T) {
	keepLateAccountRead(t)
	var log fireLog
	r := newAccountResync(time.Minute, time.Millisecond, log.fire)
	clock := r.start.Add(time.Hour)
	r.now = func() time.Time { return clock }
	r.gap, r.brake = time.Millisecond, time.Hour

	for n := 1; n <= lateGoneMax; n++ {
		r.noteAccountRead()
		if fires := log.waitFires(n, 2*time.Second); len(fires) != n || r.braked {
			t.Fatalf("checks = %v, braked=%v, want check %d without a brake", fires, r.braked, n)
		}
		noteKeyCheck(true)
		clock = clock.Add(time.Minute)
	}
	r.noteAccountRead()
	time.Sleep(50 * time.Millisecond)
	if fires, _ := log.snapshot(); len(fires) != lateGoneMax || !r.braked {
		t.Fatalf("checks = %v, braked=%v, want the next one held back", fires, r.braked)
	}

	clock = clock.Add(2 * time.Hour)
	r.noteAccountRead()
	if fires := log.waitFires(lateGoneMax+1, 2*time.Second); len(fires) != lateGoneMax+1 || r.braked {
		t.Errorf("checks = %v, braked=%v after a calm stretch", fires, r.braked)
	}
}
