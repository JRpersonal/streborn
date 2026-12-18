package webui

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// The CineMate's adapter leaves its television out of /sources (#577: a
// CineMate 130's list, verbatim apart from the device ID), so the agent adds
// it, labelled as the TV, and nowhere it does not belong.
func TestAddConsoleInput(t *testing.T) {
	cineMate130 := []boxapi.Source{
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
	st10 := []boxapi.Source{
		{Source: "AUX", SourceAccount: "AUX", Status: "READY", IsLocal: true},
		{Source: "BLUETOOTH", Status: "UNAVAILABLE", IsLocal: true},
	}
	listedLocal := []boxapi.Source{{Source: "LOCAL", Status: "READY", IsLocal: true}}
	cases := []struct {
		name      string
		model     string
		sources   []boxapi.Source
		localSeen bool
		wantTV    bool // a LOCAL entry with role tv
		wantLen   int
	}{
		{"CineMate 120, as it reports itself", "Cinemate", cineMate130, false, true, len(cineMate130) + 1},
		{"CineMate 520", "CineMate 520", cineMate130, false, true, len(cineMate130) + 1},
		{"SoundTouch 120, the CineMate 120's other name", "SoundTouch 120", cineMate130, false, true, len(cineMate130) + 1},
		{"a console that lists LOCAL itself", "Cinemate", listedLocal, false, true, 1},
		{"a SoundTouch 10 is left alone", "SoundTouch 10", st10, false, false, len(st10)},
		{"a SoundTouch 10 is not mistaken for a 120", "SoundTouch 10", st10, false, false, len(st10)},
		{"an unknown model that played LOCAL", "Some Console", st10, true, true, len(st10) + 1},
		{"never on a Wave, its LOCAL is its own CD and radio", "Wave SoundTouch", st10, true, false, len(st10)},
		{"an unreadable list stays unreadable", "Cinemate", nil, true, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{logger: slog.New(slog.DiscardHandler)}
			if tc.localSeen {
				s.consoleIn.note("LOCAL", "", "UPNP", time.Now())
			}
			st := &boxapi.Settings{Info: boxapi.Info{Type: tc.model}, Sources: append([]boxapi.Source(nil), tc.sources...)}
			s.addConsoleInput(st)
			if len(st.Sources) != tc.wantLen {
				t.Fatalf("got %d sources, want %d: %+v", len(st.Sources), tc.wantLen, st.Sources)
			}
			tv := false
			for _, x := range st.Sources {
				if x.Source == "LOCAL" && x.Role == "tv" {
					tv = true
					if !x.IsLocal || x.SourceAccount != "" {
						t.Fatalf("the TV input must pass the phone page's input filter: %+v", x)
					}
				}
			}
			if tv != tc.wantTV {
				t.Fatalf("TV input present = %v, want %v: %+v", tv, tc.wantTV, st.Sources)
			}
		})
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
	}
}
