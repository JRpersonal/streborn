package webui

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// stalePlayingBox is a fake AVTransport that accepts Stop and keeps
// answering PLAYING, the reading a Bose speaker gives on :8091 after it went
// to STANDBY through its own source machine.
type stalePlayingBox struct {
	mu    sync.Mutex
	stops int
}

func (b *stalePlayingBox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	action := r.Header.Get("SOAPACTION")
	if i := strings.LastIndex(action, "#"); i >= 0 {
		action = strings.Trim(action[i+1:], `"`)
	}
	switch action {
	case "Stop":
		b.mu.Lock()
		b.stops++
		b.mu.Unlock()
	case "GetTransportInfo":
		_, _ = w.Write([]byte("<CurrentTransportState>PLAYING</CurrentTransportState>"))
	}
}

func newStaleTransportServer(t *testing.T, nowPlaying string) (*Server, *syncBuf) {
	t.Helper()
	box := httptest.NewServer(&stalePlayingBox{})
	t.Cleanup(box.Close)
	logs := &syncBuf{}
	s := &Server{
		logger:   slog.New(slog.NewTextHandler(logs, nil)),
		queue:    newPlayQueue(),
		renderer: &upnp.Renderer{ControlURL: box.URL, Client: box.Client()},
	}
	s.boxNowReadFn = func(context.Context) (*boxapi.NowPlaying, error) {
		return boxapi.ParseNowPlaying([]byte(nowPlaying)), nil
	}
	return s, logs
}

func stopResponse(t *testing.T, s *Server) map[string]string {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleStop(w, httptest.NewRequest(http.MethodPost, "/api/stop", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var resp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, w.Body.String())
	}
	return resp
}

// Field case (ST10 + ST30, agent v1.16.0, 2026-12-12): a group was dissolved,
// the speaker had already gone to STANDBY, and the stop sent 3 s later read
// the stale PLAYING on the UPnP transport and logged a control wedge. A
// speaker that is off is not wedged: no warning, no "still-playing" answer
// that would make the app suggest a reboot.
func TestAStopOnASpeakerInStandbyIsNeverAWedge(t *testing.T) {
	t.Parallel()
	s, logs := newStaleTransportServer(t, `<nowPlaying source="STANDBY"><ContentItem source="STANDBY" isPresetable="true" /></nowPlaying>`)
	resp := stopResponse(t, s)
	if resp["renderer"] != "" {
		t.Errorf("answer = %v, want a plain stopped for a speaker in standby", resp)
	}
	out := logs.String()
	if strings.Contains(out, "control wedge, a reboot") {
		t.Errorf("a speaker in standby was reported wedged:\n%s", out)
	}
	if !strings.Contains(out, "in standby") {
		t.Errorf("no line saying why the stale transport was not judged:\n%s", out)
	}
}

// Right after the speaker left a group, a transport that still says PLAYING
// carries the group's stream; the speaker's own state decides.
func TestAStopRightAfterAGroupDissolveIsNotAWedge(t *testing.T) {
	t.Parallel()
	s, logs := newStaleTransportServer(t, `<nowPlaying source="UPNP"><ContentItem source="UPNP" /><playStatus>STOP_STATE</playStatus></nowPlaying>`)
	s.noteZoneChanged()
	if resp := stopResponse(t, s); resp["renderer"] != "" {
		t.Errorf("answer = %v, want a plain stopped right after a group dissolve", resp)
	}
	if out := logs.String(); strings.Contains(out, "control wedge, a reboot") {
		t.Errorf("a speaker that just left a group was reported wedged:\n%s", out)
	}
}

// The real wedge stays reported: an awake speaker outside any group change
// whose transport ignores Stop.
func TestARealWedgeIsStillReported(t *testing.T) {
	t.Parallel()
	s, logs := newStaleTransportServer(t, `<nowPlaying source="UPNP"><ContentItem source="UPNP" /><playStatus>PLAY_STATE</playStatus></nowPlaying>`)
	if resp := stopResponse(t, s); resp["renderer"] != "still-playing" {
		t.Errorf("answer = %v, want renderer=still-playing for a wedged transport", resp)
	}
	if out := logs.String(); !strings.Contains(out, "control wedge, a reboot") {
		t.Errorf("the wedge was not logged:\n%s", out)
	}
	// The group-change exception does not cover a speaker that is playing.
	s2, logs2 := newStaleTransportServer(t, `<nowPlaying source="UPNP"><ContentItem source="UPNP" /><playStatus>PLAY_STATE</playStatus></nowPlaying>`)
	s2.noteZoneChanged()
	if resp := stopResponse(t, s2); resp["renderer"] != "still-playing" {
		t.Errorf("answer = %v, want renderer=still-playing for a playing speaker after a zone change", resp)
	}
	if out := logs2.String(); !strings.Contains(out, "control wedge, a reboot") {
		t.Errorf("the wedge after a zone change was not logged:\n%s", out)
	}
}
