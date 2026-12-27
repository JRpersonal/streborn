package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The STR Raspberry Pi speaker answers piSpeaker "true" in /api/agent/version:
// the flag reaches the box record, and an agent without it leaves the flag
// false.
func TestPiSpeakerFlagReachesTheBoxRecord(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // no :8090 enrichment in a unit test
	body := []byte(`{"version":"v1.0.13","piSpeaker":"true","presetRows":"2","model":"Raspberry Pi"}`)
	b := strBoxFromVersion(ctx, "192.0.2.1", 8888, body)
	if !b.PiSpeaker {
		t.Fatalf("piSpeaker \"true\" did not reach the box record: %+v", b)
	}
	if b.Model != "Raspberry Pi" || b.PresetRows != "2" {
		t.Fatalf("got model=%q presetRows=%q, want Raspberry Pi/2", b.Model, b.PresetRows)
	}

	old := strBoxFromVersion(ctx, "192.0.2.1", 8888, []byte(`{"version":"v1.0.12"}`))
	if old.PiSpeaker {
		t.Fatalf("an agent without piSpeaker must leave the flag false: %+v", old)
	}
}

// A Raspberry Pi speaker takes no part in "update all" and is never sent the
// Spotify engine; a SoundTouch speaker stays an update target.
func TestPiSpeakerIsNotAnUpdateTarget(t *testing.T) {
	if ok, reason := updateCandidate(BoxInfo{Host: "192.0.2.1", Kind: "str", PiSpeaker: true}); ok {
		t.Fatalf("a Raspberry Pi speaker must not be an update target (%s)", reason)
	}
	if ok, reason := updateCandidate(BoxInfo{Host: "192.0.2.2", Kind: "str"}); !ok {
		t.Fatalf("a SoundTouch STR speaker must stay an update target: %s", reason)
	}
}

// UpdateBoxAgent must refuse a Pi in the backend too, before any write or
// update work starts, and say why in the OTA journal.
func TestUpdateBoxAgentRefusesPiSpeaker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/version" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"version":"v1.0.13","piSpeaker":"true"}`)
	}))
	defer srv.Close()

	oldDir := otaJournalDir
	otaJournalDir = t.TempDir()
	defer func() { otaJournalDir = oldDir }()

	a := newTestApp()
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	err := a.UpdateBoxAgent("127.0.0.1", listenPort(t, srv))
	if !errors.Is(err, errPiSpeakerUpdate) {
		t.Fatalf("UpdateBoxAgent() error = %v, want errPiSpeakerUpdate", err)
	}
	if writesInFlight.isBusy("127.0.0.1") {
		t.Fatal("the refused update left the write latch held")
	}
}
