package webui

import (
	"fmt"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/spotify"
)

// The tests run off the speaker, where the engine binary never exists: unless
// a test says otherwise, the engine is there.
func init() {
	spotifyEngineMissing = func() bool { return false }
}

// withEngineMissing stands in for a speaker whose Spotify engine is or is not
// on its NAND for the length of one test.
func withEngineMissing(t *testing.T, missing bool) {
	t.Helper()
	prev := spotifyEngineMissing
	spotifyEngineMissing = func() bool { return missing }
	t.Cleanup(func() { spotifyEngineMissing = prev })
}

// A press that could not play on a speaker without its Spotify engine says
// so, instead of "press again in a moment" (#2694): no press plays until the
// engine is back. Only the two codes the engine's absence shows up as are
// replaced; a refusal or an account case keeps its own words.
func TestSpotifyKeyOutcomeEngineMissing(t *testing.T) {
	cases := []struct {
		name    string
		missing bool
		err     error
		want    string
	}{
		{"not reachable, engine missing", true, spotify.ErrSpotifyNotReachable, KeyOutcomeEngineMissing},
		{"no login, engine missing", true, spotify.ErrNoSpotifySession, KeyOutcomeEngineMissing},
		{"no login wrapped, engine missing", true, fmt.Errorf("recall: %w", spotify.ErrNoSpotifySession), KeyOutcomeEngineMissing},
		{"not reachable, engine present", false, spotify.ErrSpotifyNotReachable, KeyOutcomeNotReachable},
		{"no login, engine present", false, spotify.ErrNoSpotifySession, KeyOutcomeNoLogin},
		{"the key's login is missing, engine missing", true, &spotify.KeyLoginMissingError{Name: "Grace"}, KeyOutcomeKeyLoginMissing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withEngineMissing(t, c.missing)
			s := keyOutcomeServer()
			s.spotifyKeyAccountRefusedSince = func(time.Time) (string, bool) { return "", false }
			s.NoteSpotifyKeyOutcome(2, c.err, time.Now())
			if got := outcomeOf(s, 2).Code; got != c.want {
				t.Fatalf("code = %q, want %q", got, c.want)
			}
		})
	}
}

// The hardware key's own no-login note (the session check before any play)
// goes the same way.
func TestSpotifyKeyNoLoginNoteEngineMissing(t *testing.T) {
	withEngineMissing(t, true)
	s := keyOutcomeServer()
	s.NoteSpotifyKeyNoLogin(5)
	if got := outcomeOf(s, 5).Code; got != KeyOutcomeEngineMissing {
		t.Fatalf("code = %q, want %q", got, KeyOutcomeEngineMissing)
	}
}
