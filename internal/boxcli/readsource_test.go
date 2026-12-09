package boxcli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// waveInactiveNowPlaying is what a Wave SoundTouch answered on /now_playing
// for more than a minute after an alarm's power toggle had brought it out of
// standby (bundle of 2026-12-07, device ID replaced): HTTP 500 and the
// firmware's error envelope, no nowPlaying document at all.
const waveInactiveNowPlaying = `<?xml version="1.0" encoding="UTF-8" ?><errors deviceID="device-id-here"><error value="1043" name="EVENT_IN_WRONG_STATE" severity="Unknown">NowPlaying not supported in current state: Inactive</error></errors>`

func serveNowPlaying(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/now_playing"
}

// The read stays a failure: the speaker's power state is still unknown, so
// the wake must keep withholding its power toggle. What changes is that the
// failure names the firmware's refusal instead of a bare "source attribute
// not found".
func TestReadSourceNamesTheWaveInactiveRefusal(t *testing.T) {
	url := serveNowPlaying(t, http.StatusInternalServerError, waveInactiveNowPlaying)
	src, err := readSource(context.Background(), http.DefaultClient, url)
	if err == nil {
		t.Fatalf("readSource = %q, want an error for the Inactive refusal", src)
	}
	msg := err.Error()
	for _, want := range []string{"source attribute not found", "500", "EVENT_IN_WRONG_STATE", "1043", "current state: Inactive"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
	if strings.Contains(msg, "device-id-here") {
		t.Errorf("error %q quotes the envelope's device ID", msg)
	}
}

func TestReadSourceStillReadsANormalAnswer(t *testing.T) {
	url := serveNowPlaying(t, http.StatusOK, `<?xml version="1.0" encoding="UTF-8" ?><nowPlaying deviceID="device-id-here" source="STANDBY"><ContentItem source="STANDBY" isPresetable="true" /></nowPlaying>`)
	src, err := readSource(context.Background(), http.DefaultClient, url)
	if err != nil || src != "STANDBY" {
		t.Fatalf("readSource = %q, %v; want STANDBY", src, err)
	}
}

func TestReadSourceDescribesAnEmptyOrForeignBody(t *testing.T) {
	url := serveNowPlaying(t, http.StatusOK, "")
	if _, err := readSource(context.Background(), http.DefaultClient, url); err == nil || !strings.Contains(err.Error(), "200 with an empty body") {
		t.Errorf("empty body: err = %v", err)
	}
	url = serveNowPlaying(t, http.StatusBadGateway, "Bad Gateway")
	if _, err := readSource(context.Background(), http.DefaultClient, url); err == nil || !strings.Contains(err.Error(), `502: "Bad Gateway"`) {
		t.Errorf("untyped 502: err = %v", err)
	}
}
