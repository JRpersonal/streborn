package spotify

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newAppSkipTestManager() *Manager {
	return &Manager{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestParseLoadedTrackDurMs(t *testing.T) {
	line := strings.ToLower(`time="2026-08-29T14:19:00+02:00" level=info msg="loaded track \"Rain\" (paused: false, position: 9ms, duration: 236400ms, prefetched: true)" uri="spotify:track:x"`)
	if got := parseLoadedTrackDurMs(line); got != 236400 {
		t.Fatalf("duration = %d, want 236400", got)
	}
	if got := parseLoadedTrackDurMs("no duration here"); got != 0 {
		t.Fatalf("lines without a duration must parse to 0, got %d", got)
	}
}

func TestCutShortOfDuration(t *testing.T) {
	full := int64(236400) // ms
	fullGran := full * vorbisRate / 1000
	cases := []struct {
		name            string
		gran, body, dur int64
		want            bool
	}{
		// A natural end's granule matches the duration within fractions of a
		// second (live 2026-08-29: 11855256 samples vs 268826 ms).
		{"natural end", fullGran + 1176, 4096, full, false},
		// The observed app skip: La Grange cut at 207.5 s of 230.5 s.
		{"mid-track cut", 9150400, 4096, 230480, true},
		{"cut in the final seconds is natural", fullGran - 4*vorbisRate, 4096, full, false},
		{"unknown duration never fires", 100000, 4096, 0, false},
		{"empty previous track never fires", 100000, 0, full, false},
	}
	for _, c := range cases {
		if got := cutShortOfDuration(c.gran, c.body, c.dur); got != c.want {
			t.Errorf("%s: cutShortOfDuration(%d, %d, %d) = %v, want %v", c.name, c.gran, c.body, c.dur, got, c.want)
		}
	}
}

// The full detector path: durations queue up from engine log lines, each
// boundary shifts the queue, and only a mid-track cut with no STR cut armed
// re-points an attached box.
func TestNoteTrackBoundaryCutFiresOnForeignSkip(t *testing.T) {
	m := newAppSkipTestManager()
	fired := make(chan struct{}, 2)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.sink = io.Discard // a box is attached

	// Track A loads (269 s), its BOS arrives: the queue shifts, but the
	// PREVIOUS stream track has no known duration (agent saw no load for
	// it), so nothing may fire.
	m.noteLibrespotLine(`level=info msg="loaded track \"a\" (position: 0ms, duration: 268826ms, prefetched: true)"`)
	m.noteTrackBoundaryCut(0, 0)
	select {
	case <-fired:
		t.Fatal("boundary with unknown previous duration must not re-point")
	case <-time.After(50 * time.Millisecond):
	}

	// Track B loads, and A's boundary arrives 23 s early: an app skip.
	m.noteLibrespotLine(`level=info msg="loaded track \"b\" (position: 0ms, duration: 230480ms, prefetched: true)"`)
	m.noteTrackBoundaryCut((268826-23000)*vorbisRate/1000, 4096)
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("mid-track cut with no STR cut armed must re-point the box")
	}
	// A recall or skip of STR's own waits for ITS boundary and re-points for it.
	if !m.LastSkipBoundary().IsZero() {
		t.Fatal("a skip in the Spotify app was stamped as the boundary STR's own flows wait for")
	}
}

// A podcast episode skipped in the Spotify app re-points the box like a song
// does (#1797). go-librespot logs an episode load as "loaded episode" with the
// same duration field; reading only "loaded track" left every episode with an
// unknown duration, and an unknown duration never fires.
func TestNoteTrackBoundaryCutFiresOnForeignEpisodeSkip(t *testing.T) {
	m := newAppSkipTestManager()
	fired := make(chan struct{}, 2)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.sink = io.Discard // a box is attached

	// Episode A (31 min) loads and starts.
	m.noteLibrespotLine(`time="2026-11-09T10:12:00+01:00" level=info msg="loaded episode \"Episode 12\" (paused: false, position: 0ms, duration: 1860000ms, prefetched: false)" uri="spotify:episode:a"`)
	m.noteTrackBoundaryCut(0, 0)
	// The listener skips to the next episode 4 min in. Logged as prefetched
	// here so the late-load pairing (which only looks two seconds behind a
	// boundary, minutes in real life) does not claim it in this fast test.
	m.noteLibrespotLine(`time="2026-11-09T10:16:00+01:00" level=info msg="loaded episode \"Episode 13\" (paused: false, position: 0ms, duration: 1740000ms, prefetched: true)" uri="spotify:episode:b"`)
	m.noteTrackBoundaryCut(240*vorbisRate, 4096)
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("an episode cut mid-play with no STR cut armed must re-point the box")
	}

	// Episode B plays to its end: natural, nothing fires.
	m.noteLibrespotLine(`level=info msg="loaded episode \"c\" (paused: false, position: 0ms, duration: 1500000ms, prefetched: true)" uri="spotify:episode:c"`)
	m.noteTrackBoundaryCut(1740000*vorbisRate/1000+512, 4096)
	select {
	case <-fired:
		t.Fatal("an episode that played to its full length must not read as an app skip")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestNoteTrackBoundaryCutStandsDown(t *testing.T) {
	t.Run("STR skip armed the cut", func(t *testing.T) {
		m := newAppSkipTestManager()
		fired := make(chan struct{}, 1)
		m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
		m.sink = io.Discard
		m.noteLibrespotLine(`level=info msg="loaded track \"a\" (duration: 268826ms)"`)
		m.noteTrackBoundaryCut(0, 0) // seed streamTrackDurMs
		m.NoteSkip()
		m.noteTrackBoundaryCut(100*vorbisRate, 4096) // cut at 100 s of 269 s
		select {
		case <-fired:
			t.Fatal("an armed STR cut must keep the detector silent")
		case <-time.After(50 * time.Millisecond):
		}
	})
	t.Run("no box attached", func(t *testing.T) {
		m := newAppSkipTestManager()
		fired := make(chan struct{}, 1)
		m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
		m.noteLibrespotLine(`level=info msg="loaded track \"a\" (duration: 268826ms)"`)
		m.noteTrackBoundaryCut(0, 0)
		m.noteTrackBoundaryCut(100*vorbisRate, 4096)
		select {
		case <-fired:
			t.Fatal("a detached or paused box must not be forced back into playing")
		case <-time.After(50 * time.Millisecond):
		}
	})
}

// The field regression (living-room ST30, 2026-09-08): the box attaches
// mid-stream, so the engine logs a "loaded track" line that never reaches a
// boundary of its own. With the durations paired to boundaries by position,
// that one extra load shifted every later pairing by one for good, and each
// track that had played in FULL was measured against the duration of the
// track before it. Two of the three boundaries in the captured log were
// declared app skips and the box lost its buffered tail, which is heard as
// the song ending a few seconds early.
func TestAnExtraLoadWithoutABoundaryDoesNotDesyncTheDetector(t *testing.T) {
	m := newAppSkipTestManager()
	fired := make(chan struct{}, 4)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.sink = io.Discard // a box is attached

	load := func(ms int64) {
		m.noteLibrespotLine(`level=info msg="loaded track \"x\" (position: 0ms, duration: ` +
			strconv.FormatInt(ms, 10) + `ms, prefetched: true)"`)
	}
	quiet := func(what string) {
		t.Helper()
		select {
		case <-fired:
			t.Fatalf("%s played to its full length and must not be read as an app skip", what)
		case <-time.After(50 * time.Millisecond):
		}
	}

	// The attach: a load with no boundary behind it, exactly what a box
	// joining an already running stream produces.
	load(233000)

	// Every engine load names the track that is ABOUT to start, so the
	// played time handed to a boundary belongs to the track loaded one step
	// earlier. These are the four loads and the three full-length endings
	// from the captured log.
	load(213760) // Rollin'
	m.noteTrackBoundaryCut(0, 0)
	quiet("the track before the capture")

	load(268826) // Gone Away
	m.noteTrackBoundaryCut(213*vorbisRate, 4096)
	quiet("Rollin'")

	load(198081) // Freeze Me
	m.noteTrackBoundaryCut(268*vorbisRate, 4096)
	quiet("Gone Away")

	load(228360) // Centuries
	m.noteTrackBoundaryCut(198*vorbisRate, 4096)
	quiet("Freeze Me")

	// The detector still has to work: Centuries is cut 60 s short.
	load(200000)
	m.noteTrackBoundaryCut((228360-60000)*vorbisRate/1000, 4096)
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("a genuine mid-track cut must still re-point the box")
	}
}

// The field case (living-room ST30, 2026-10-08): a shuffle recall replaced a
// track the engine had loaded paused, and the replacement's "loaded track"
// line arrived 24 ms AFTER its own BOS. The boundary therefore handed over the
// stale 198 s duration, and when the 156 s song ended naturally it was read as
// an app skip and lost its buffered tail.
func TestALoadJustBehindItsBoundaryClaimsThatBoundary(t *testing.T) {
	m := newAppSkipTestManager()
	fired := make(chan struct{}, 2)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.sink = io.Discard

	m.noteLibrespotLine(`level=info msg="loaded track \"Mr. Know It All\" (paused: true, position: 0ms, duration: 198425ms, prefetched: false)"`)
	m.noteTrackBoundaryCut(0, 0) // the replacement's BOS
	m.noteLibrespotLine(`level=info msg="loaded track \"Sorry I'm Here For Someone Else\" (paused: false, position: 5ms, duration: 156582ms, prefetched: false)"`)
	m.noteLibrespotLine(`level=info msg="loaded track \"Funeral\" (paused: false, position: 0ms, duration: 234090ms, prefetched: true)"`)
	m.noteTrackBoundaryCut(156*vorbisRate, 4096) // natural end at 156 s
	select {
	case <-fired:
		t.Fatal("a song that played to its end must not be read as an app skip")
	case <-time.After(50 * time.Millisecond):
	}

	// Funeral is now the forwarded track, and a real app skip still fires.
	m.noteLibrespotLine(`level=info msg="loaded track \"next\" (paused: false, position: 0ms, duration: 200000ms, prefetched: true)"`)
	m.noteTrackBoundaryCut(100*vorbisRate, 4096)
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("a genuine mid-track cut must still re-point the box")
	}
}

// A prefetched load right after a boundary names the NEXT track, never the one
// that just started.
func TestAPrefetchJustBehindABoundaryStaysWithTheNextTrack(t *testing.T) {
	m := newAppSkipTestManager()
	m.noteLibrespotLine(`level=info msg="loaded track \"a\" (duration: 200000ms, prefetched: false)"`)
	m.noteTrackBoundaryCut(0, 0)
	m.noteLibrespotLine(`level=info msg="loaded track \"b\" (duration: 150000ms, prefetched: true)"`)
	if m.streamTrackDurMs != 200000 || m.loadedTrackDurMs != 150000 {
		t.Fatalf("stream=%d loaded=%d, want 200000 / 150000", m.streamTrackDurMs, m.loadedTrackDurMs)
	}
}

// The v1.0.9 regression (#1077): a key press recalls a playlist with a resume
// track. The engine logs the resume load PAUSED 120 ms behind the preamble's
// boundary, and the track's real start follows 0.6 s later. That boundary
// "ended" a 0.5 s stretch, which must never read as an app skip: re-pointing
// there swaps the key's stream for the generic one and the key goes dark.
func TestARecallsResumeLoadDoesNotFakeAnAppSkip(t *testing.T) {
	m := newAppSkipTestManager()
	fired := make(chan struct{}, 2)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.sink = io.Discard

	m.noteTrackBoundaryCut(0, 0) // the preamble's boundary
	m.noteLibrespotLine(`level=info msg="loaded track \"What I Deserve\" (paused: true, position: 0ms, duration: 266442ms, prefetched: false)"`)
	m.noteTrackBoundaryCut(24640, 4096) // the real start, 0.5 s later
	select {
	case <-fired:
		t.Fatal("a recall's own track start must not be read as an app skip")
	case <-time.After(50 * time.Millisecond):
	}
	if m.streamTrackDurMs != 266442 {
		t.Fatalf("the resume track's duration must ride to the boundary that starts it, got %d", m.streamTrackDurMs)
	}
}

// Even with a known duration, a stretch under minAppSkipPlayedSec is a seam.
func TestASubSecondStretchIsNeverAnAppSkip(t *testing.T) {
	m := newAppSkipTestManager()
	fired := make(chan struct{}, 1)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.sink = io.Discard
	m.noteLibrespotLine(`level=info msg="loaded track \"a\" (duration: 200000ms, prefetched: true)"`)
	m.noteTrackBoundaryCut(0, 0)
	m.noteTrackBoundaryCut(2*vorbisRate, 4096)
	select {
	case <-fired:
		t.Fatal("two seconds of play must not count as an app skip")
	case <-time.After(50 * time.Millisecond):
	}
}

// While a recall is in flight the detector stands down, even once the skip
// cut has been consumed.
func TestTheDetectorStandsDownDuringARecall(t *testing.T) {
	m := newAppSkipTestManager()
	fired := make(chan struct{}, 1)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.sink = io.Discard
	m.noteLibrespotLine(`level=info msg="loaded track \"a\" (duration: 200000ms, prefetched: true)"`)
	m.noteTrackBoundaryCut(0, 0)
	m.mu.Lock()
	m.recallUntil = time.Now().Add(8 * time.Second)
	m.mu.Unlock()
	m.noteTrackBoundaryCut(60*vorbisRate, 4096)
	select {
	case <-fired:
		t.Fatal("a boundary inside a recall window is STR's own")
	case <-time.After(50 * time.Millisecond):
	}
}

// Living-room ST30, 2026-10-24: the engine logged each prefetched track's
// "loaded track" line 0.3 to 0.9 s AFTER that track's BOS. The duration then
// rode one boundary late, every song that was shorter than the one before it
// looked cut short, and the re-point dropped the last seconds of it. A late
// prefetched load must claim the boundary that started with no duration.
func TestALatePrefetchedLoadClaimsItsOwnBoundary(t *testing.T) {
	m := newAppSkipTestManager()
	fired := make(chan struct{}, 4)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.sink = io.Discard
	noFire := func(what string) {
		t.Helper()
		select {
		case <-fired:
			t.Fatalf("%s: a song that played to its end must not be read as an app skip", what)
		case <-time.After(50 * time.Millisecond):
		}
	}

	m.noteTrackBoundaryCut(0, 0) // Waiting For The Dawn starts
	m.noteLibrespotLine(`level=info msg="loaded track \"Waiting For The Dawn\" (paused: false, position: 22ms, duration: 235555ms, prefetched: true)"`)
	m.noteTrackBoundaryCut(235*vorbisRate, 4096) // Blood Running starts
	noFire("Waiting For The Dawn")
	m.noteLibrespotLine(`level=info msg="loaded track \"Blood Running\" (paused: false, position: 27ms, duration: 173146ms, prefetched: true)"`)
	m.noteTrackBoundaryCut(173*vorbisRate, 4096) // Simple starts
	noFire("Blood Running")
	m.noteLibrespotLine(`level=info msg="loaded track \"Simple\" (paused: false, position: 23ms, duration: 121395ms, prefetched: true)"`)
	m.noteTrackBoundaryCut(121*vorbisRate, 4096) // Guilty starts
	noFire("Simple")
	m.noteLibrespotLine(`level=info msg="loaded track \"Guilty\" (paused: false, position: 0ms, duration: 176424ms, prefetched: true)"`)

	// A real app skip in the same late-logging rhythm still fires.
	m.noteTrackBoundaryCut(60*vorbisRate, 4096)
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("a genuine mid-track cut must still re-point the box")
	}
}
