package main

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxsnapshot"
	"github.com/JRpersonal/streborn/internal/presets"
)

// The first start after an install takes the speaker's Deezer key over as a
// native preset (written back by the reconcile after the pairing drops every
// key), leaves other speaker-owned keys to the foreign preservation, and does
// it once: a key the owner clears later is not brought back.
func TestAdoptPreinstallServiceKeys(t *testing.T) {
	dir := t.TempDir()
	old := preinstallAdoptedMarker
	preinstallAdoptedMarker = filepath.Join(dir, "preinstall-adopted")
	t.Cleanup(func() { preinstallAdoptedMarker = old })
	store, err := presets.Load(filepath.Join(dir, "presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	list := []boxsnapshot.Preset{
		{Slot: 3, Source: "DEEZER", Type: "tracklisturl", Location: "/v1/playback/radio/flow", SourceAccount: "user@example.com", Name: "Flow"},
		{Slot: 4, Source: "TUNEIN", Type: "stationurl", Location: "/v1/playback/station/s24896", Name: "SWR3"},
		{Slot: 5, Source: "LOCAL_INTERNET_RADIO", Type: "stationurl", Location: "/station?data=e30", Name: "Own"},
	}
	if n := adoptPreinstallServiceKeys(store, list, logger); n != 1 {
		t.Fatalf("adopted %d keys, want 1 (only the Deezer key)", n)
	}
	p, ok := store.Get(3)
	if !ok || !p.IsNative() || p.Native.Source != "DEEZER" || p.Native.Location != "/v1/playback/radio/flow" || p.Name != "Flow" {
		t.Fatalf("slot 3 = %+v (ok=%v), want the Deezer key as a native preset", p, ok)
	}
	if _, ok := store.Get(4); ok {
		t.Fatal("the TuneIn key must stay with the foreign preservation, not the store")
	}
	if err := store.RemoveSlot(3); err != nil {
		t.Fatal(err)
	}
	if n := adoptPreinstallServiceKeys(store, list, logger); n != 0 {
		t.Fatalf("second start adopted %d keys, want 0 (once only)", n)
	}
}
