package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
)

// After a swap the speaker asks for what it played under the old key's number.
// A press of that key asks for the same while the speaker's list is outdated.
func TestStationDocumentFollowsASwap(t *testing.T) {
	radio := func(slot int, name string) presets.Preset {
		return presets.Preset{Slot: slot, Name: name, Type: "radio", StreamURL: "http://radio.example/" + name}
	}
	swap := func(a, b int) func(*testing.T, *Server) {
		return func(t *testing.T, s *Server) {
			_, had := s.presets.Get(b)
			if err := s.presets.SwapSlots(a, b); err != nil {
				t.Fatal(err)
			}
			s.noteKeyMoved(a, b, had)
		}
	}
	onSpeaker := func(name string) []BoxPreset {
		return []BoxPreset{{Slot: 1, Name: name, Location: OrionStationLocation(boxurl.StreamSlot(1), name, "")}}
	}
	both := []presets.Preset{radio(1, "Jazz"), radio(3, "Rock")}
	for _, tc := range []struct {
		name  string
		keys  []presets.Preset
		moves []func(*testing.T, *Server)
		prep  func(*Server)
		want  int
	}{
		{"its own key", both, nil, nil, 1},
		{"swapped", both, []func(*testing.T, *Server){swap(1, 3)}, nil, 3},
		{"swapped, resumed from the app", both, []func(*testing.T, *Server){swap(1, 3)},
			func(s *Server) { s.NoteUserPlay() }, 3},
		{"swapped twice", append([]presets.Preset{radio(5, "News")}, both...),
			[]func(*testing.T, *Server){swap(1, 3), swap(3, 5)}, nil, 5},
		{"swapped before it was started there", both,
			[]func(*testing.T, *Server){swap(1, 3), swap(1, 3), swap(1, 3)}, nil, 3},
		{"moved", []presets.Preset{radio(1, "Jazz")}, []func(*testing.T, *Server){swap(1, 8)},
			func(s *Server) { s.boxPresets = nil }, 8},
		{"no move known", []presets.Preset{radio(1, "Rock"), radio(3, "Jazz")}, nil, nil, 1},
		{"the speaker's key still has the old station", both, []func(*testing.T, *Server){swap(1, 3)},
			func(s *Server) { s.boxPresets = onSpeaker("Jazz") }, 1},
		{"the speaker's list is unknown", both, []func(*testing.T, *Server){swap(1, 3)},
			func(s *Server) { s.boxPresets, s.boxPresetsSeen = nil, false }, 1},
		{"the key was just pressed", both, []func(*testing.T, *Server){swap(1, 3)},
			func(s *Server) { s.nativeGuard.slot, s.nativeGuard.keyAt = 1, time.Now() }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newHoldTestServer(t, "", "")
			for _, p := range tc.keys {
				if err := s.presets.SetSlot(p); err != nil {
					t.Fatal(err)
				}
			}
			for _, m := range tc.moves {
				m(t, s)
			}
			s.boxPresets, s.boxPresetsSeen = onSpeaker("Rock"), true
			if tc.prep != nil {
				tc.prep(s)
			}
			_, data, _ := strings.Cut(OrionStationLocation(boxurl.StreamSlot(1), "Jazz", ""), "data=")
			w := httptest.NewRecorder()
			s.handleOrionStation(w, httptest.NewRequest(http.MethodGet, "/station?data="+url.QueryEscape(data), nil))
			var d lirDescriptor
			if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
				t.Fatal(err)
			}
			if d.Name != "Jazz" || d.Audio.StreamURL != boxurl.StreamSlot(tc.want) {
				t.Fatalf("document = %+v, want the stream of key %d", d, tc.want)
			}
		})
	}
}
