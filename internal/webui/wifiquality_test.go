package webui

import (
	"sync/atomic"
	"testing"
	"time"
)

// knownQ is a history whose play state is known: idle.
func knownQ() *wifiQuality {
	q := &wifiQuality{}
	q.notePlaying(false, time.Time{})
	return q
}

// feed files one reading a minute from t, returning the time after the last.
func feed(q *wifiQuality, t time.Time, dbms ...int) time.Time {
	for _, d := range dbms {
		q.note(t, d)
		t = t.Add(time.Minute)
	}
	return t
}

// The readings of discussion #1587: three SoundTouch 10s next to each other,
// -36 to -43 dBm in standby; the one that played read -79 to -108 from the
// moment its queue started, with one -42 between and -55 later. The class
// stays what standby said, and -108 is thrown away outright.
func TestWifiClassIgnoresThePlayingSpeakersOwnReading(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	t1 := feed(q, t0, -38, -36, -43, -40, -41)
	if got := q.classAt(t1); got != "EXCELLENT_SIGNAL" {
		t.Fatalf("standby class = %q, want EXCELLENT_SIGNAL", got)
	}
	q.notePlaying(true, t1)
	t2 := feed(q, t1, -79, -96, -108, -42, -101, -88, -55, -84)
	if got := q.classAt(t2); got != "EXCELLENT_SIGNAL" {
		t.Fatalf("class while playing = %q, want EXCELLENT_SIGNAL (the standby readings)", got)
	}
	if q.discarded != 2 {
		t.Errorf("discarded = %d, want 2 (-108 and -101)", q.discarded)
	}
	for _, s := range q.idle {
		if s.at.After(t1) || s.at.Equal(t1) {
			t.Errorf("a reading taken while playing landed in the idle history: %+v", s)
		}
	}
}

// An agent that started while the speaker played has only busy readings: the
// poor ones say nothing, so the app draws no symbol instead of a red one.
func TestWifiClassUnknownFromPoorBusyReadingsAlone(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	q.notePlaying(true, t0)
	t1 := feed(q, t0, -82, -90, -79)
	if got := q.classAt(t1); got != wifiSignalUnknown {
		t.Fatalf("class = %q, want %q", got, wifiSignalUnknown)
	}
	// A good busy reading is a lower bound on the real signal: it counts.
	t2 := feed(q, t1, -60)
	if got := q.classAt(t2); got != "GOOD_SIGNAL" {
		t.Fatalf("class after a good busy reading = %q, want GOOD_SIGNAL", got)
	}
}

// A speaker that really is far from its router reads weak in standby too: it
// is called weak, but only once enough idle readings say so.
func TestWifiClassWeakNeedsAQuorumOfIdleReadings(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	t1 := feed(q, t0, -82)
	if got := q.classAt(t1); got != wifiSignalUnknown {
		t.Fatalf("one weak idle reading: class = %q, want %q", got, wifiSignalUnknown)
	}
	t2 := feed(q, t1, -84)
	if got := q.classAt(t2); got != wifiSignalUnknown {
		t.Fatalf("two weak idle readings: class = %q, want %q", got, wifiSignalUnknown)
	}
	t3 := feed(q, t2, -80)
	if got := q.classAt(t3); got != "POOR_SIGNAL" {
		t.Fatalf("three weak idle readings: class = %q, want POOR_SIGNAL", got)
	}
	// A single good idle reading is believed at once: an upgrade needs no
	// quorum.
	fresh := knownQ()
	if got := fresh.classAt(feed(fresh, t0, -60)); got != "GOOD_SIGNAL" {
		t.Fatalf("one good idle reading: class = %q, want GOOD_SIGNAL", got)
	}
}

// One outlier among good idle readings does not move the class, and a real
// change shows within three readings.
func TestWifiClassMedianIgnoresASingleOutlier(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	t1 := feed(q, t0, -40, -41, -93, -42, -40)
	if got := q.classAt(t1); got != "EXCELLENT_SIGNAL" {
		t.Fatalf("class = %q, want EXCELLENT_SIGNAL", got)
	}
	t2 := feed(q, t1, -80, -81, -83)
	if got := q.classAt(t2); got != "POOR_SIGNAL" {
		t.Fatalf("after the speaker was moved: class = %q, want POOR_SIGNAL", got)
	}
}

// A good reading taken while busy raises a fair idle class; it never lowers.
func TestWifiClassBusyReadingsOnlyRaise(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	t1 := feed(q, t0, -70, -72, -71)
	if got := q.classAt(t1); got != "MARGINAL_SIGNAL" {
		t.Fatalf("idle class = %q, want MARGINAL_SIGNAL", got)
	}
	q.notePlaying(true, t1)
	t2 := feed(q, t1, -90, -50)
	if got := q.classAt(t2); got != "EXCELLENT_SIGNAL" {
		t.Fatalf("class = %q, want EXCELLENT_SIGNAL (the good busy reading)", got)
	}
	// Half an hour on, that busy reading no longer counts.
	if got := q.classAt(t2.Add(wifiBusyKeep + time.Minute)); got != "MARGINAL_SIGNAL" {
		t.Fatalf("later class = %q, want MARGINAL_SIGNAL", got)
	}
}

// Readings just after playback stopped and during and just after an upload
// count as busy.
func TestWifiContextSettleAndUpload(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	q.notePlaying(true, t0)
	q.notePlaying(false, t0.Add(10*time.Minute))
	if why, _, _ := q.note(t0.Add(11*time.Minute), -90); why != "playing" {
		t.Errorf("a minute after the stop: context %q, want playing", why)
	}
	if why, _, _ := q.note(t0.Add(13*time.Minute), -40); why != "idle" {
		t.Errorf("three minutes after the stop: context %q, want idle", why)
	}
	now := t0.Add(20 * time.Minute)
	done := q.beginUpload(func() time.Time { return now })
	if why, _, _ := q.note(now, -113); why != "upload" {
		t.Errorf("during an upload: context %q, want upload", why)
	}
	done()
	done() // safe twice
	if q.uploads != 0 {
		t.Fatalf("uploads = %d after done, want 0", q.uploads)
	}
	if why, _, _ := q.note(now.Add(time.Minute), -90); why != "upload" {
		t.Errorf("a minute after the upload: context %q, want upload", why)
	}
	if why, _, _ := q.note(now.Add(3*time.Minute), -41); why != "idle" {
		t.Errorf("three minutes after the upload: context %q, want idle", why)
	}
}

// Nothing read yet: no opinion, the app keeps the firmware's class. Idle
// readings older than wifiIdleKeep no longer decide.
func TestWifiClassNoReadingAndExpiry(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	if got := q.classAt(t0); got != "" {
		t.Fatalf("empty history: class = %q, want empty", got)
	}
	t1 := feed(q, t0, -40, -41, -42)
	if got := q.classAt(t1.Add(wifiIdleKeep + time.Minute)); got != "" {
		t.Fatalf("expired history: class = %q, want empty", got)
	}
}

// The debug line for left-out readings is rate-limited and carries how many
// were left out since the last one.
func TestWifiSetAsideLogIsRateLimited(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	q.notePlaying(true, t0)
	if _, logNow, n := q.note(t0, -90); !logNow || n != 1 {
		t.Fatalf("first left-out reading: logNow=%v n=%d, want true 1", logNow, n)
	}
	for i := 1; i < 5; i++ {
		if _, logNow, _ := q.note(t0.Add(time.Duration(i)*time.Minute), -95); logNow {
			t.Fatalf("reading %d logged inside the rate limit", i)
		}
	}
	if _, logNow, _ := q.note(t0.Add(6*time.Minute), -45); logNow {
		t.Fatal("a good busy reading is kept and never logged")
	}
	if _, logNow, n := q.note(t0.Add(wifiSetAsideLogEvery), -104); !logNow || n != 5 {
		t.Fatalf("after the rate limit: logNow=%v n=%d, want true 5", logNow, n)
	}
}

// A replayed backlog line is not filed: its moment is not known.
func TestNoteWifiReadingSkipsTheBacklog(t *testing.T) {
	s := quietServer("127.0.0.1")
	s.NoteWifiReading(time.Now(), -40, true)
	if got := s.WifiSignalClass(); got != "" {
		t.Fatalf("class after a backlog line = %q, want empty", got)
	}
	s.NoteWifiReading(time.Now(), -40, false)
	if got := s.WifiSignalClass(); got != "EXCELLENT_SIGNAL" {
		t.Fatalf("class after a live line = %q, want EXCELLENT_SIGNAL", got)
	}
}

// The dropout marker: a weak reading at a dropout on a speaker whose idle
// readings are good is not trusted; on one whose idle readings are weak, or
// that has none, it stands.
func TestDropoutWeakReadingVettedAgainstIdleReadings(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		idle   []int
		wantOK bool
	}{
		{"good in standby", []int{-38, -40, -41}, false},
		{"weak in standby", []int{-82, -84, -80}, true},
		{"no idle readings", nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var sig atomic.Value
			var reads atomic.Int32
			sig.Store("POOR_SIGNAL")
			s := quietServer("127.0.0.1")
			withDropoutSignal(s, &sig, &reads)
			s.wifiQ.notePlaying(false, t0)
			at := feed(&s.wifiQ, t0, c.idle...)
			s.wifiQ.notePlaying(true, at)
			at = at.Add(10 * time.Minute)
			s.noteDropoutAt("radio", at, false)
			_, _, _, ok := s.weakWifiDropoutAt(at.Add(time.Minute))
			if ok != c.wantOK {
				t.Fatalf("marker set = %v, want %v", ok, c.wantOK)
			}
		})
	}
}

// An agent that starts while the speaker plays hears no play edge: until the
// play state is known, readings count as busy, one read settles it, and an
// edge heard on the bus meanwhile wins over that read.
func TestWifiPlayStateUnknownUntilSeeded(t *testing.T) {
	var q wifiQuality
	t0 := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	if !q.claimSeed() {
		t.Fatal("first reading did not claim the seed read")
	}
	if q.claimSeed() {
		t.Fatal("a second reading claimed the seed read while one is in flight")
	}
	t1 := feed(&q, t0, -85, -90, -88)
	if got := q.classAt(t1); got != wifiSignalUnknown {
		t.Fatalf("class before the play state is known = %q, want %q", got, wifiSignalUnknown)
	}
	q.seedPlaying(true, true)
	if why, _, _ := q.note(t1, -86); why != "playing" {
		t.Fatalf("after a seed that read playing: context %q, want playing", why)
	}
	if q.claimSeed() {
		t.Fatal("a known play state claimed another seed read")
	}

	var r wifiQuality
	r.claimSeed()
	r.notePlaying(false, t0) // the bus spoke first
	r.seedPlaying(true, true)
	if why, _, _ := r.note(t0, -40); why != "idle" {
		t.Fatalf("the bus's edge lost to a later seed: context %q, want idle", why)
	}

	var f wifiQuality
	f.claimSeed()
	f.seedPlaying(false, false) // the read failed: taken as idle
	if why, _, _ := f.note(t0, -40); why != "idle" {
		t.Fatalf("after a failed seed read: context %q, want idle", why)
	}
}

// The reachability lines in the agent log quote the newest reading with its
// age and context, implausible ones included, and say rssi=none once the
// firmware's lines stopped.
func TestWifiSignalLogAttrs(t *testing.T) {
	q := knownQ()
	t0 := time.Date(2026, 12, 10, 9, 50, 0, 0, time.UTC)
	if got := q.logAttrs(t0); len(got) != 4 || got[0] != "rssi" || got[1] != "none" || got[3] != "none" {
		t.Fatalf("no reading: %v", got)
	}
	t1 := feed(q, t0, -70, -74, -76)
	got := q.logAttrs(t1.Add(-30 * time.Second))
	want := []any{"rssiDbm", -76, "rssiAgeSec", 30, "rssiContext", "idle", "wifiClass", "MARGINAL_SIGNAL"}
	if len(got) != len(want) {
		t.Fatalf("attrs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("attrs = %v, want %v", got, want)
		}
	}
	q.notePlaying(true, t1)
	q.note(t1, -108)
	if got := q.logAttrs(t1.Add(time.Second)); got[1] != -108 || got[5] != "playing" {
		t.Errorf("an implausible reading while playing must still be quoted as it was: %v", got)
	}
	if got := q.logAttrs(t1.Add(wifiSignalLogMaxAge + time.Minute)); got[1] != "none" {
		t.Errorf("a reading older than %v must not be quoted: %v", wifiSignalLogMaxAge, got)
	}
}
