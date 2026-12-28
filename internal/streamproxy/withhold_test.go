package streamproxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// A key whose webhook runs in replace mode still holds its station on the
// speaker, and the speaker starts it by itself through this proxy. The press
// withholds the slot, so that fetch is refused without ever reaching the
// station, while other slots and the same slot after the window play.
func TestWithheldSlotIsRefusedForItsWindowOnly(t *testing.T) {
	var upstreamHits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, 2048))
	}))
	defer up.Close()

	store := presets.New()
	_ = store.SetSlot(presets.Preset{Slot: 3, Name: "Three", StreamURL: up.URL, Type: "radio"})
	_ = store.SetSlot(presets.Preset{Slot: 4, Name: "Four", StreamURL: up.URL, Type: "radio"})
	s := New(store, silentLogger())
	s.client = &http.Client{} // bypass the SSRF guard for loopback
	var refused atomic.Int32
	s.SetOnWithheldFetch(func(slot int) { refused.Add(int32(slot)) })
	mux := http.NewServeMux()
	s.Register(mux)
	proxy := httptest.NewServer(mux)
	defer proxy.Close()

	get := func(slot string) int {
		t.Helper()
		c := &http.Client{Timeout: 3 * time.Second}
		resp, err := c.Get(proxy.URL + "/stream/" + slot)
		if err != nil {
			t.Fatalf("GET /stream/%s: %v", slot, err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 512)
		_, _ = io.ReadFull(resp.Body, buf)
		return resp.StatusCode
	}

	s.WithholdSlot(3)
	if code := get("3"); code != http.StatusNotFound {
		t.Fatalf("withheld slot answered %d, want 404", code)
	}
	if n := upstreamHits.Load(); n != 0 {
		t.Fatalf("a withheld fetch reached the station (%d upstream requests)", n)
	}
	if n := refused.Load(); n != 3 {
		t.Fatalf("refused fetches reported for slots summing to %d, want slot 3 once", n)
	}
	if code := get("4"); code != http.StatusOK {
		t.Fatalf("another slot answered %d, want 200", code)
	}

	// The window ran out: the slot plays again, e.g. from the app.
	s.withheld.mu.Lock()
	s.withheld.until[3] = time.Now().Add(-time.Millisecond)
	s.withheld.mu.Unlock()
	if code := get("3"); code != http.StatusOK {
		t.Fatalf("slot after the window answered %d, want 200", code)
	}
	if n := refused.Load(); n != 3 {
		t.Fatal("a fetch that was served was reported as refused")
	}

	s.WithholdSlot(0) // out of range, ignored
	s.WithholdSlot(13)
}
