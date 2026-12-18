package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/zones"
)

// #2611: on an ST10 stereo pair the phone page set each half on its own, the
// firmware levelled the other half to match, and the two halves pulled each
// other around. A per-speaker write on a pair must reach both halves at the
// same level, and on a plain group it must still reach only the one speaker.
//
// The members sit on loopback addresses with nothing listening on the box
// port, so every write fails at once; the "failed" list then names exactly
// the speakers the handler tried to set.
func TestZoneVolumeSetOnOneHalfOfAStereoPairSetsBoth(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stereo bool
		want   int
	}{
		{"stereo pair", true, 2},
		{"plain group", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := zones.Zone{
				Master: "DEV-LEFT", MasterIP: "127.0.0.2", Stereo: tc.stereo,
				Slaves: []zones.Member{{DeviceID: "DEV-RIGHT", IP: "127.0.0.3", Role: "RIGHT"}},
			}
			s, _ := staleDocServer(t, "127.0.0.2", doc, true)
			body := strings.NewReader(`{"ip":"127.0.0.3","value":40}`)
			rec := httptest.NewRecorder()
			s.zoneVolumeSet(rec, httptest.NewRequest(http.MethodPost, "/api/box/zone/volume", body))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Failed []string `json:"failed"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(resp.Failed) != tc.want {
				t.Fatalf("write reached %d speaker(s) %v, want %d", len(resp.Failed), resp.Failed, tc.want)
			}
		})
	}
}
