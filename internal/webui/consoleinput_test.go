package webui

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// cineMate130Sources is a CineMate 130's /sources (#577), verbatim apart from
// the device ID: no LOCAL in it.
var cineMate130Sources = []boxapi.Source{
	{Source: "STORED_MUSIC_MEDIA_RENDERER", SourceAccount: "StoredMusicUserName", Status: "UNAVAILABLE"},
	{Source: "QPLAY", SourceAccount: "QPlay1UserName", Status: "UNAVAILABLE", IsLocal: true},
	{Source: "QPLAY", SourceAccount: "QPlay2UserName", Status: "UNAVAILABLE", IsLocal: true},
	{Source: "NOTIFICATION", Status: "UNAVAILABLE"},
	{Source: "UPNP", SourceAccount: "UPnPUserName", Status: "UNAVAILABLE"},
	{Source: "SPOTIFY", SourceAccount: "SpotifyConnectUserName", Status: "UNAVAILABLE"},
	{Source: "BLUETOOTH", Status: "UNAVAILABLE", IsLocal: true},
	{Source: "ALEXA", Status: "READY"},
	{Source: "LOCAL_INTERNET_RADIO", Status: "READY"},
}

// Maintainer decision on #2591: a console's adapter cannot switch it to the
// television, so the Input card offers no TV button on a console model, not
// even when the speaker lists LOCAL itself. Every other speaker's list is
// left exactly as the speaker gave it.
func TestHideConsoleInput(t *testing.T) {
	st10 := []boxapi.Source{
		{Source: "AUX", SourceAccount: "AUX", Status: "READY", IsLocal: true},
		{Source: "BLUETOOTH", Status: "UNAVAILABLE", IsLocal: true},
	}
	withLocal := append([]boxapi.Source{{Source: "LOCAL", Status: "READY", IsLocal: true}}, st10...)
	cases := []struct {
		name      string
		model     string
		sources   []boxapi.Source
		localSeen bool
		wantLocal bool
		wantLen   int
	}{
		{"CineMate 120, as it reports itself", "Cinemate", cineMate130Sources, true, false, len(cineMate130Sources)},
		{"CineMate 520", "CineMate 520", cineMate130Sources, false, false, len(cineMate130Sources)},
		{"SoundTouch 120, the CineMate 120's other name", "SoundTouch 120", cineMate130Sources, false, false, len(cineMate130Sources)},
		{"a console that lists LOCAL itself", "Cinemate", withLocal, false, false, len(st10)},
		{"a SoundTouch 10 is left alone", "SoundTouch 10", st10, false, false, len(st10)},
		{"an unknown model that played LOCAL gets no TV button", "Some Console", st10, true, false, len(st10)},
		{"a Wave keeps its own LOCAL", "Wave SoundTouch", withLocal, true, true, len(withLocal)},
		{"an unreadable list stays unreadable", "Cinemate", nil, true, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{logger: slog.New(slog.DiscardHandler)}
			if tc.localSeen {
				s.consoleIn.note("LOCAL", "", "UPNP", time.Now())
			}
			st := &boxapi.Settings{Info: boxapi.Info{Type: tc.model}, Sources: append([]boxapi.Source(nil), tc.sources...)}
			s.hideConsoleInput(st)
			if len(st.Sources) != tc.wantLen {
				t.Fatalf("got %d sources, want %d: %+v", len(st.Sources), tc.wantLen, st.Sources)
			}
			local := false
			for _, x := range st.Sources {
				if x.Source == "LOCAL" {
					local = true
				}
				if x.Role == "tv" {
					t.Fatalf("a TV button was offered: %+v", x)
				}
			}
			if local != tc.wantLocal {
				t.Fatalf("LOCAL present = %v, want %v: %+v", local, tc.wantLocal, st.Sources)
			}
			if isConsoleModel(tc.model) != s.isConsoleSpeaker() {
				t.Fatalf("console = %v after the settings read, want %v", s.isConsoleSpeaker(), isConsoleModel(tc.model))
			}
		})
	}
}

// A LOCAL that still arrives (an old cached page, a script) is tried on a
// console, so the answer says honestly whether it switched; never on a Wave,
// and not on a speaker that has nothing of the kind.
func TestAcceptsConsoleInput(t *testing.T) {
	for _, tc := range []struct {
		model     string
		localSeen bool
		want      bool
	}{
		{"Cinemate", false, true},
		{"SoundTouch 130", false, true},
		{"Some Console", true, true},
		{"SoundTouch 10", false, false},
		{"Wave SoundTouch", true, false},
	} {
		s := &Server{logger: slog.New(slog.DiscardHandler)}
		if tc.localSeen {
			s.consoleIn.note("LOCAL", "", "UPNP", time.Now())
		}
		if got := s.acceptsConsoleInput(&boxapi.Settings{Info: boxapi.Info{Type: tc.model}}); got != tc.want {
			t.Errorf("%s (LOCAL seen %v): accepted %v, want %v", tc.model, tc.localSeen, got, tc.want)
		}
	}
}

// The phone page labels the console input as the TV, in every language it
// speaks.
func TestPhonePageLabelsTheConsoleInputAsTheTV(t *testing.T) {
	if !strings.Contains(indexHTML, "x.role === 'tv'") {
		t.Fatal("inputLabel does not know the console input")
	}
	block := indexHTML[strings.Index(indexHTML, "var I18N3 = {"):]
	block = block[:strings.Index(block, "\n};")]
	lines := strings.Split(block, "\n")[1:]
	if len(lines) < 18 {
		t.Fatalf("I18N3 has %d locales", len(lines))
	}
	for _, l := range lines {
		if !strings.Contains(l, `inTv:"`) {
			t.Errorf("locale without the TV label: %.20s", l)
		}
		if !strings.Contains(l, `inTvUnreach:"`) {
			t.Errorf("locale without the line for a console that did not switch: %.20s", l)
		}
	}
	// The Input switch reads the agent's reason instead of collapsing every
	// refusal into "the speaker refused that".
	if !strings.Contains(indexHTML, "res.data.error === 'console_input_unreachable'") {
		t.Error("setSource does not tell a console that did not switch apart from a refusal")
	}
}
