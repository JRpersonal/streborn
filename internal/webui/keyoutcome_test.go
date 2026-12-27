package webui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/spotify"
)

func keyOutcomeServer() *Server {
	return &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// outcomeOf is slot's recorded outcome, or the zero value.
func outcomeOf(s *Server, slot int) KeyOutcome {
	for _, o := range s.KeyOutcomes() {
		if o.Slot == slot {
			return o
		}
	}
	return KeyOutcome{}
}

// Each certain end of a Spotify key's background recall gets its code; any
// other failure records nothing (#2318).
func TestSpotifyKeyOutcomeCodes(t *testing.T) {
	cause := errors.New("spotify api /player/play: 500")
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"no login", spotify.ErrNoSpotifySession, KeyOutcomeNoLogin},
		{"no login, wrapped", fmt.Errorf("recall: %w", spotify.ErrNoSpotifySession), KeyOutcomeNoLogin},
		{"not reachable", spotify.ErrSpotifyNotReachable, KeyOutcomeNotReachable},
		{"audio key refused", spotify.NewAudioKeyDeniedError(cause, "audio key denied"), KeyOutcomeSpotifyRefused},
		{"the key's login is missing", &spotify.KeyLoginMissingError{Name: "Grace", Cause: cause}, KeyOutcomeKeyLoginMissing},
		{"an unrelated failure", cause, ""},
		{"played, no refused switch", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := keyOutcomeServer()
			s.spotifyKeyAccountRefusedSince = func(time.Time) (string, bool) { return "", false }
			s.NoteSpotifyKeyOutcome(4, c.err, time.Now())
			if got := outcomeOf(s, 4).Code; got != c.want {
				t.Fatalf("code = %q, want %q", got, c.want)
			}
		})
	}
}

// A key that played with the speaker's current account because Spotify refused
// its own says so with the account's display name, or with none. Nothing
// else carries a name, and the id the switch was asked for never gets here.
func TestSpotifyKeyOutcomeAccountRefusedCarriesTheNameOnly(t *testing.T) {
	s := keyOutcomeServer()
	var asked time.Time
	s.spotifyKeyAccountRefusedSince = func(t time.Time) (string, bool) {
		asked = t
		return "Grace", true
	}
	since := time.Now().Add(-3 * time.Second)
	s.NoteSpotifyKeyOutcome(12, nil, since)
	o := outcomeOf(s, 12)
	if o.Code != KeyOutcomeAccountRefusedPlayedCurrent || o.Account != "Grace" {
		t.Fatalf("outcome = %+v, want the refused-account code named Grace", o)
	}
	if !asked.Equal(since) {
		t.Fatalf("asked about refusals since %v, want the press's %v", asked, since)
	}
	// The debug section, which travels in a diagnostic bundle, carries no name.
	if snap := fmt.Sprintf("%+v", s.KeyOutcomesSnapshot()); strings.Contains(snap, "Grace") || !strings.Contains(snap, "Named:true") {
		t.Fatalf("debug section = %s, want the case without the name", snap)
	}

	// Unknown name: no name, the apps say "another account".
	s.spotifyKeyAccountRefusedSince = func(time.Time) (string, bool) { return "", true }
	s.NoteSpotifyKeyOutcome(12, nil, since)
	if o := outcomeOf(s, 12); o.Code != KeyOutcomeAccountRefusedPlayedCurrent || o.Account != "" {
		t.Fatalf("outcome = %+v, want the code without a name", o)
	}

	// A name handed in with any other code is dropped.
	s.noteKeyOutcome(5, KeyOutcomeNoLogin, "Grace")
	if o := outcomeOf(s, 5); o.Account != "" {
		t.Fatalf("a no-login outcome carries a name: %+v", o)
	}

	// An older engine without the hook reports nothing for a played key.
	s.spotifyKeyAccountRefusedSince = nil
	s.NoteSpotifyKeyOutcome(6, nil, since)
	if o := outcomeOf(s, 6); o.Code != "" {
		t.Fatalf("outcome without the hook = %+v, want none", o)
	}
}

// The next press of a slot clears its outcome; a new outcome overwrites the
// last; other slots keep theirs.
func TestKeyOutcomeClearedAndOverwrittenByTheNextPress(t *testing.T) {
	s := keyOutcomeServer()
	s.noteKeyOutcome(3, KeyOutcomeNoLogin, "")
	s.noteKeyOutcome(9, KeyOutcomeNotReachable, "")
	s.NoteKeyPress(3) // the hardware key
	if o := outcomeOf(s, 3); o.Code != "" {
		t.Fatalf("slot 3 kept %+v after its next press", o)
	}
	if o := outcomeOf(s, 9); o.Code != KeyOutcomeNotReachable {
		t.Fatalf("slot 9 lost its outcome to another key's press: %+v", o)
	}
	s.noteKeyOutcome(9, KeyOutcomeSpotifyRefused, "")
	if o := outcomeOf(s, 9); o.Code != KeyOutcomeSpotifyRefused {
		t.Fatalf("slot 9 = %+v, want the newer outcome", o)
	}
	if n := len(s.KeyOutcomes()); n != 1 {
		t.Fatalf("%d outcomes kept, want 1", n)
	}
}

// /api/status carries the outcomes of the last two minutes, after the
// speaker's own elements, and nothing once they are older. A body that is not
// a now_playing answer is left alone.
func TestKeyNotesOnStatus(t *testing.T) {
	now := time.Date(2026, 12, 6, 20, 0, 0, 0, time.UTC)
	prev := keyOutcomeClock
	keyOutcomeClock = func() time.Time { return now }
	t.Cleanup(func() { keyOutcomeClock = prev })

	body := `<nowPlaying source="UPNP"><playStatus>STOP_STATE</playStatus></nowPlaying>`
	s := keyOutcomeServer()
	s.boxHost = "127.0.0.1:1"
	s.statusBody, s.statusCode, s.statusAt = []byte(body), http.StatusOK, time.Now()

	if got := pollStatus(s).Body.String(); got != body {
		t.Fatalf("body with no outcome = %q, want it verbatim", got)
	}
	s.noteKeyOutcome(12, KeyOutcomeAccountRefusedPlayedCurrent, `Grace "G" & co`)
	now = now.Add(14 * time.Second)
	got := pollStatus(s).Body.String()
	want := `<strKeyNote slot="12" code="account-refused-played-current" id="` +
		fmt.Sprint(now.Add(-14*time.Second).UnixMilli()) + `" ageSec="14" account="Grace &#34;G&#34; &amp; co"/></nowPlaying>`
	if !strings.HasSuffix(got, want) || !strings.HasPrefix(got, `<nowPlaying source="UPNP"><playStatus>STOP_STATE</playStatus>`) {
		t.Fatalf("body = %q, want the note before </nowPlaying>: %q", got, want)
	}
	if strings.Count(got, "<strKeyNote") != 1 {
		t.Fatalf("one outcome, %d notes", strings.Count(got, "<strKeyNote"))
	}

	now = now.Add(keyOutcomeFresh)
	if got := pollStatus(s).Body.String(); got != body {
		t.Fatalf("a note older than two minutes is still served: %q", got)
	}
	// Still in the debug section.
	if len(s.KeyOutcomes()) != 1 {
		t.Fatal("the aged outcome left the debug record")
	}

	errBody := []byte(`<errors><error value="1005" name="UNKNOWN_SOURCE_ERROR"/></errors>`)
	s.noteKeyOutcome(2, KeyOutcomeNoLogin, "")
	if got := s.withKeyNotes(errBody); string(got) != string(errBody) {
		t.Fatalf("an error body was changed: %q", got)
	}
}

// The app path end to end: the press answers at once, the background play
// fails, and the outcome lands on the slot. A press of the slot after that
// clears it.
func TestAppPressRecordsTheBackgroundOutcome(t *testing.T) {
	cases := []struct {
		name    string
		results []error
		refused bool
		want    string
		account string
	}{
		{"no login", []error{spotify.ErrNoSpotifySession}, false, KeyOutcomeNoLogin, ""},
		{"not reachable twice", []error{spotify.ErrSpotifyNotReachable, spotify.ErrSpotifyNotReachable}, false, KeyOutcomeNotReachable, ""},
		{"audio key refused", []error{spotify.NewAudioKeyDeniedError(errors.New("500"), "audio key denied")}, false, KeyOutcomeSpotifyRefused, ""},
		// Discussion #1077: the key's account has no login here, and the
		// account that played instead could not open its list.
		{"the key's login is missing", []error{&spotify.KeyLoginMissingError{Name: "Grace", Cause: errors.New("500")}}, false, KeyOutcomeKeyLoginMissing, "Grace"},
		{"played with the current account", []error{nil}, true, KeyOutcomeAccountRefusedPlayedCurrent, "Grace"},
		{"played", []error{nil}, false, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newPlayTestServer(t)
			if err := s.presets.SetSlot(presets.Preset{
				Slot: 8, Name: "My List", Type: "spotify", URI: "spotify:playlist:37i9dQZF1DWX7rdRjO", Account: "user-b",
			}); err != nil {
				t.Fatalf("SetSlot: %v", err)
			}
			s.spotifyCanRecall = func(context.Context) bool { return true }
			s.spotifyKeyAccountRefusedSince = func(time.Time) (string, bool) { return "Grace", c.refused }
			done := make(chan struct{})
			var calls atomic.Int32
			s.spotifyPlay = func(ctx context.Context, uri, account string, shuffle, repeat bool) error {
				n := int(calls.Add(1))
				if n == len(c.results) {
					defer close(done)
				}
				if n > len(c.results) {
					return nil
				}
				return c.results[n-1]
			}
			// An outcome left by an earlier press is cleared by this one.
			s.noteKeyOutcome(8, KeyOutcomeNotReachable, "")
			w := httptest.NewRecorder()
			s.handlePlaySlot(w, httptest.NewRequest(http.MethodPost, "/api/play/8", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the background play did not run")
			}
			deadline := time.Now().Add(3 * time.Second)
			for c.want != "" && outcomeOf(s, 8).Code != c.want && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if c.want == "" {
				time.Sleep(100 * time.Millisecond)
			}
			o := outcomeOf(s, 8)
			if o.Code != c.want || o.Account != c.account {
				t.Fatalf("outcome = %+v, want code %q account %q", o, c.want, c.account)
			}
			if strings.Contains(fmt.Sprint(s.KeyOutcomesSnapshot()), "user-b") {
				t.Fatal("the key's account id reached the outcome record")
			}
		})
	}
}

// A refused press of a key whose own account is on Spotify Free keeps the
// refusal's code, which every app knows, and adds whose account it is and that
// it is a free one (#1077, issue 42). A plain refusal adds nothing.
func TestSpotifyKeyOutcomeFreeKeyAccount(t *testing.T) {
	s := keyOutcomeServer()
	s.boxHost = "127.0.0.1:1"
	s.statusBody, s.statusCode, s.statusAt = []byte(`<nowPlaying source="UPNP"></nowPlaying>`), http.StatusOK, time.Now()
	denied := spotify.NewAudioKeyDeniedError(nil, "audio key denied")

	s.NoteSpotifyKeyOutcome(6, denied, time.Now())
	if got := pollStatus(s).Body.String(); strings.Contains(got, "keyFree") || strings.Contains(got, "account=") {
		t.Fatalf("a plain refusal carries the mark: %s", got)
	}
	s.NoteSpotifyKeyOutcome(6, &spotify.KeyAccountFreeError{Name: "Grace", Cause: denied}, time.Now())
	if o := outcomeOf(s, 6); o.Code != KeyOutcomeSpotifyRefused || !o.KeyFree || o.Account != "Grace" {
		t.Fatalf("outcome = %+v", o)
	}
	if got := pollStatus(s).Body.String(); !strings.Contains(got, `account="Grace" keyFree="1"/>`) {
		t.Fatalf("status = %s", got)
	}
	if snap := fmt.Sprintf("%+v", s.KeyOutcomesSnapshot()); strings.Contains(snap, "Grace") || !strings.Contains(snap, "KeyFree:true") {
		t.Fatalf("debug section = %s, want the case without the name", snap)
	}
}
