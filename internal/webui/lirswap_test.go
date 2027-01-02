package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
)

// After a swap the speaker asks for what it played under the old key's number.
func TestStationDocumentFollowsASwap(t *testing.T) {
	radio := func(slot int, name string) presets.Preset {
		return presets.Preset{Slot: slot, Name: name, Type: "radio", StreamURL: "http://radio.example/" + name}
	}
	for _, tc := range []struct {
		name string
		keys []presets.Preset
		want int
	}{
		{"its own key", []presets.Preset{radio(1, "Jazz"), radio(3, "Rock")}, 1},
		{"swapped", []presets.Preset{radio(1, "Rock"), radio(3, "Jazz")}, 3},
		{"moved", []presets.Preset{radio(8, "Jazz")}, 8},
		{"renamed", []presets.Preset{radio(1, "My Jazz"), radio(3, "Rock")}, 1},
		{"two keys with that name", []presets.Preset{radio(1, "Rock"), radio(3, "Jazz"), radio(5, "Jazz")}, 1},
		{"a playlist with that name", []presets.Preset{radio(1, "Rock"), {Slot: 3, Name: "Jazz", Type: "spotify", URI: "spotify:playlist:x"}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newHoldTestServer(t, "", "")
			for _, p := range tc.keys {
				if err := s.presets.SetSlot(p); err != nil {
					t.Fatal(err)
				}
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
	s := newHoldTestServer(t, "", "")
	if got := s.stationStreamAfterSwap("Jazz", "http://radio.example/Jazz"); got != "http://radio.example/Jazz" {
		t.Fatalf("a station's own address became %s", got)
	}
}
