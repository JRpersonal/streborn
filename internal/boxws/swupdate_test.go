package boxws

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// The frame a CineMate sent at every start in #2657.
const badURLFrame = `<SoftwareUpdateStatus state="idle" progress="0" abort_available="false"><failure failure="bad_url" failureId="0" /></SoftwareUpdateStatus>`

func TestSoftwareUpdateFailuresAreRingedAndLoggedOnce(t *testing.T) {
	var buf bytes.Buffer
	c := &Client{logger: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))}
	ctx := context.Background()

	for i := 0; i < 15; i++ {
		c.noteSourceChange("LOCAL", "UPDATE", time.Now())
		c.handleMessage(ctx, []byte(badURLFrame))
	}
	// A status frame without a failure is counted, not ringed.
	c.handleMessage(ctx, []byte(`<SoftwareUpdateStatus state="idle" progress="0" abort_available="false" />`))

	got := c.SoftwareUpdateEvents()
	if got.Frames != 16 || got.Failures != 15 {
		t.Fatalf("frames=%d failures=%d, want 16 and 15", got.Frames, got.Failures)
	}
	if len(got.Recent) != maxSoftwareUpdateEvents {
		t.Fatalf("ring holds %d, want %d", len(got.Recent), maxSoftwareUpdateEvents)
	}
	ev := got.Recent[len(got.Recent)-1]
	if ev.Failure != "bad_url" || ev.FailureID != "0" || ev.State != "idle" {
		t.Errorf("frame not parsed: %+v", ev)
	}
	if ev.SourceFrom != "LOCAL" || ev.SourceTo != "UPDATE" {
		t.Errorf("source change not paired: %+v", ev)
	}

	out := buf.String()
	if n := strings.Count(out, "software update reported a failure"); n != 1 {
		t.Errorf("logged %d INFO lines for one kind of failure, want 1:\n%s", n, out)
	}
	if strings.Contains(out, "unrecognized frame") {
		t.Errorf("the frame must no longer fall into the unrecognized capture:\n%s", out)
	}
	if _, err := json.Marshal(got); err != nil {
		t.Fatal(err)
	}
}

func TestSoftwareUpdateANewFailureKindIsLoggedToo(t *testing.T) {
	var buf bytes.Buffer
	c := &Client{logger: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))}
	c.noteSoftwareUpdateStatus(badURLFrame)
	c.noteSoftwareUpdateStatus(strings.Replace(badURLFrame, "bad_url", "download_failed", 1))
	if n := strings.Count(buf.String(), "software update reported a failure"); n != 2 {
		t.Errorf("want one INFO line per failure kind, got %d:\n%s", n, buf.String())
	}
	if ev := c.SoftwareUpdateEvents().Recent[0]; ev.SourceFrom != "" || ev.SinceSourceChangeMs != 0 {
		t.Errorf("no source change seen yet, nothing to pair: %+v", ev)
	}
}

// #2755: a CineMate that joins a group fails its own update about a second
// after the zoneUpdated frame. The event says how long that was.
func TestSoftwareUpdateFailureCarriesTheTimeSinceTheZoneUpdate(t *testing.T) {
	c := &Client{logger: slog.New(slog.DiscardHandler)}
	ctx := context.Background()
	failed := []byte(strings.Replace(badURLFrame, "bad_url", "authentication_error", 1))

	c.handleMessage(ctx, failed)
	c.handleMessage(ctx, []byte(`<updates><zoneUpdated><zone master="AABBCCDDEEFF"><member ipaddress="192.0.2.39">112233445566</member></zone></zoneUpdated></updates>`))
	c.mu.Lock()
	seen := c.lastZoneAt
	c.mu.Unlock()
	if seen.IsZero() {
		t.Fatal("the zoneUpdated frame was not noted")
	}
	c.noteZoneUpdate(time.Now().Add(-1300 * time.Millisecond))
	c.handleMessage(ctx, failed)

	got := c.SoftwareUpdateEvents().Recent
	if len(got) != 2 || got[0].SinceZoneChangeMs != 0 {
		t.Fatalf("no zone update before the first failure: %+v", got)
	}
	if ms := got[1].SinceZoneChangeMs; ms < 1300 || ms > 10000 {
		t.Errorf("sinceZoneChangeMs = %d, want about 1300", ms)
	}
}
