package webui

// #2451: a speaker refusing STR's stream must ask to be restarted within the
// first few failed plays, whichever path the failures took, and an agent
// restart must not reset the count.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// persistedRefusalServer is a server whose play record (and so the refusal
// count) lives in dir, as on the speaker's NAND.
func persistedRefusalServer(t *testing.T, dir string) *Server {
	t.Helper()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.lastPlayPath = filepath.Join(dir, "last-play.json")
	return s
}

// backdateRefusal moves the most recent strike d into the past.
func backdateRefusal(s *Server, d time.Duration) {
	s.refusal.mu.Lock()
	s.refusal.lastStrike = s.refusal.lastStrike.Add(-d)
	s.refusal.mu.Unlock()
}

func TestSameRefusalEpisode(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name     string
		prevKind string
		kind     string
		ago      time.Duration
		want     bool
	}{
		{"engine verdict, then the verify of the same press", RefusalKindSpotifyGuard, RefusalKindSpotifyRecall, 10 * time.Second, true},
		{"verify, then the engine verdict of the same play", "login", RefusalKindSpotifyGuard, 30 * time.Second, true},
		{"two recall verdicts are two presses", RefusalKindSpotifyRecall, RefusalKindSpotifyRecall, 10 * time.Second, false},
		{"two login refusals are two presses", "login", "login", time.Second, false},
		{"engine verdict long before is another play", RefusalKindSpotifyGuard, "login", refusalEpisodeWindow, false},
		{"no earlier strike", "", RefusalKindSpotifyGuard, time.Second, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sameRefusalEpisode(c.prevKind, c.kind, now.Add(-c.ago), now); got != c.want {
				t.Fatalf("sameRefusalEpisode = %v, want %v", got, c.want)
			}
		})
	}
	if sameRefusalEpisode(RefusalKindSpotifyGuard, "login", time.Time{}, now) {
		t.Fatal("a zero previous strike is no episode")
	}
}

// One refused Spotify key trips the engine's no-audio guard AND exhausts the
// hardware verify. That is one failed press and must stay quiet; the second
// refused press brings the hint.
func TestOneRefusedSpotifyKeyCountsOnce(t *testing.T) {
	s := refusalTestServer()
	s.NoteSpeakerRefusedStream(RefusalKindSpotifyGuard)
	s.NoteSpeakerRefusedStream(RefusalKindSpotifyRecall)
	if active, _ := s.RecallRefusal(); active {
		t.Fatal("one refused key, seen by the engine and the verify, latched the hint")
	}
	if n := refusalStrikes(s); n != 1 {
		t.Fatalf("strikes = %d after one refused key, want 1", n)
	}
	s.NoteSpeakerRefusedStream(RefusalKindSpotifyRecall)
	if active, _ := s.RecallRefusal(); !active {
		t.Fatal("the second refused Spotify key must bring the restart hint")
	}
}

// The evening of #2451: the Spotify app's play on the (STR) entry tripped the
// engine's verdict, and a few minutes later a preset was refused with a 1036.
// One of each, apart, is two failures.
func TestSpotifyVerdictPlusRecallRefusalLatches(t *testing.T) {
	s := refusalTestServer()
	s.NoteSpeakerRefusedStream(RefusalKindSpotifyGuard)
	backdateRefusal(s, 3*time.Minute)
	if active, _ := s.RecallRefusal(); active {
		t.Fatal("one engine verdict alone latched the hint")
	}
	s.NoteBoxLoginError()
	s.noteRecallExhaustedWithSource("UPNP")
	if active, _ := s.RecallRefusal(); !active {
		t.Fatal("an engine verdict plus a refused recall must bring the restart hint")
	}
}

func TestRefusalCountSurvivesAgentRestart(t *testing.T) {
	dir := t.TempDir()

	// One strike, then the agent restarts (an update): the next strike latches.
	s := persistedRefusalServer(t, dir)
	s.NoteSpeakerRefusedStream(RefusalKindSpotifyRecall)
	s2 := persistedRefusalServer(t, dir)
	s2.loadRefusal()
	if n := refusalStrikes(s2); n != 1 {
		t.Fatalf("strikes after restart = %d, want 1", n)
	}
	s2.NoteSpeakerRefusedStream(RefusalKindSpotifyRecall)
	if active, _ := s2.RecallRefusal(); !active {
		t.Fatal("the strike from before the restart was lost")
	}

	// A latched hint comes back latched, with its age.
	s3 := persistedRefusalServer(t, dir)
	s3.loadRefusal()
	active, since := s3.RecallRefusal()
	if !active || since.IsZero() {
		t.Fatalf("latched hint after restart: active=%v since=%v", active, since)
	}

	// Playback clears it, on NAND too.
	s3.NoteBoxHealthy()
	if _, err := os.Stat(filepath.Join(dir, refusalStateFile)); !os.IsNotExist(err) {
		t.Fatalf("the kept count outlived the clear: %v", err)
	}
	s4 := persistedRefusalServer(t, dir)
	s4.loadRefusal()
	if active, _ := s4.RecallRefusal(); active || refusalStrikes(s4) != 0 {
		t.Fatal("a cleared hint came back after a restart")
	}
}

// A count from long ago is over, and one from the future means the clock
// jumped: neither is trusted, and the file goes.
func TestRefusalLoadDropsStaleOrFutureCounts(t *testing.T) {
	for _, c := range []struct {
		name string
		at   time.Time
	}{
		{"stale", time.Now().Add(-refusalDecay - time.Minute)},
		{"future", time.Now().Add(time.Hour)},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			b, _ := json.Marshal(persistedRefusal{Strikes: 2, Latched: true, Since: c.at, LastStrike: c.at, LastKind: "login"})
			path := filepath.Join(dir, refusalStateFile)
			if err := os.WriteFile(path, b, 0o644); err != nil {
				t.Fatal(err)
			}
			s := persistedRefusalServer(t, dir)
			s.loadRefusal()
			if active, _ := s.RecallRefusal(); active || refusalStrikes(s) != 0 {
				t.Fatal("an untrustworthy kept count was restored")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("the untrustworthy file was kept: %v", err)
			}
		})
	}
}

// A healthy speaker's verify successes clear nothing and must not write NAND.
func TestHealthyPlaybackWritesNothing(t *testing.T) {
	dir := t.TempDir()
	s := persistedRefusalServer(t, dir)
	s.NoteBoxHealthy()
	if _, err := os.Stat(filepath.Join(dir, refusalStateFile)); !os.IsNotExist(err) {
		t.Fatalf("a healthy play wrote the refusal file: %v", err)
	}
}

func TestRefusalPlaybackProof(t *testing.T) {
	now := time.Now()
	strike := now.Add(-2 * time.Minute)
	cases := []struct {
		name     string
		attached bool
		attachAt time.Time
		want     bool
	}{
		{"held the stream for a minute after the strike", true, now.Add(-time.Minute), true},
		{"attached only seconds ago (re-login bounce)", true, now.Add(-5 * time.Second), false},
		{"detached again", false, now.Add(-time.Minute), false},
		{"attachment from before the strike", true, strike.Add(-time.Minute), false},
		{"never attached", true, time.Time{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := refusalPlaybackProof(c.attached, c.attachAt, strike, now); got != c.want {
				t.Fatalf("refusalPlaybackProof = %v, want %v", got, c.want)
			}
		})
	}
}

// A Spotify Connect play from the Spotify app passes no recall verify: the
// speaker holding the stream is what clears the hint then.
func TestRefusalClearsWhenTheSpeakerHoldsTheSpotifyStream(t *testing.T) {
	s := refusalTestServer()
	s.noteRefusalStrike("login")
	s.noteRefusalStrike("login")
	backdateRefusal(s, 2*time.Minute)
	attachAt, attached := time.Now().Add(-10*time.Second), true
	s.spotifyLastAttach = func() (time.Time, bool) { return attachAt, attached }
	if active, _ := s.RecallRefusal(); !active {
		t.Fatal("a ten-second attachment cleared the hint")
	}
	attachAt = time.Now().Add(-time.Minute)
	if active, _ := s.RecallRefusal(); active {
		t.Fatal("a minute on the Spotify stream must clear the hint")
	}
	if n := refusalStrikes(s); n != 0 {
		t.Fatalf("strikes = %d after the speaker played again, want 0", n)
	}
}

// An app play the verify stood down for (1036) used to end without a verdict.
// Now it counts when it still does not play, and clears when it does.
func TestConfirmRefusedRecall(t *testing.T) {
	old := loginRefusalConfirm
	loginRefusalConfirm = 0
	t.Cleanup(func() { loginRefusalConfirm = old })
	silent := func(context.Context) (*boxapi.NowPlaying, error) { return nil, errors.New("no answer") }

	s := refusalTestServer()
	s.boxNowReadFn = silent
	gen := s.play.gen()
	started := time.Now()
	s.confirmRefusedRecall(gen, started, "http://192.0.2.1/stream/1", func() bool { return false })
	if n := refusalStrikes(s); n != 1 {
		t.Fatalf("a refused app play that never started: strikes = %d, want 1", n)
	}
	s.confirmRefusedRecall(gen, started, "http://192.0.2.1/stream/1", func() bool { return false })
	if active, _ := s.RecallRefusal(); !active {
		t.Fatal("two refused app plays must bring the restart hint")
	}

	// The routine wake race: refused once, then it plays. Counts nothing and
	// clears what was there.
	s.confirmRefusedRecall(gen, started, "http://192.0.2.1/stream/1", func() bool { return true })
	if active, _ := s.RecallRefusal(); active || refusalStrikes(s) != 0 {
		t.Fatal("a play that started after all must clear the hint, not count")
	}

	// A newer play owns the speaker: this one has no verdict.
	s2 := refusalTestServer()
	s2.boxNowReadFn = silent
	s2.confirmRefusedRecall(gen+1, started, "http://192.0.2.1/stream/1", func() bool { return false })
	if n := refusalStrikes(s2); n != 0 {
		t.Fatalf("a superseded play counted: strikes = %d", n)
	}
}
