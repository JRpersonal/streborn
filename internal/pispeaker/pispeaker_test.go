package pispeaker

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// fakePlayer records what the speaker asks of its audio output and lets a
// test script errors and position readings.
type fakePlayer struct {
	mu        sync.Mutex
	plays     []string
	stops     int
	paused    bool
	volume    int
	muted     bool
	playErr   error
	resumeErr error
	hasPos    bool
	pos       time.Duration
	dur       time.Duration
	closed    bool
	playFn    func(ctx context.Context, url string) error
}

func (f *fakePlayer) Play(ctx context.Context, url string) error {
	f.mu.Lock()
	fn := f.playFn
	playErr := f.playErr
	f.mu.Unlock()
	if fn != nil {
		if err := fn(ctx, url); err != nil {
			return err
		}
	} else if playErr != nil {
		return playErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plays = append(f.plays, url)
	f.paused = false
	return nil
}

func (f *fakePlayer) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	f.paused = false
	return nil
}

func (f *fakePlayer) Pause() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paused = true
	return nil
}

func (f *fakePlayer) Resume() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resumeErr != nil {
		return f.resumeErr
	}
	f.paused = false
	return nil
}

func (f *fakePlayer) SetVolume(v int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volume = v
	return nil
}

func (f *fakePlayer) SetMuted(m bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.muted = m
	return nil
}

func (f *fakePlayer) Position() (time.Duration, time.Duration, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.hasPos {
		return 0, 0, false
	}
	return f.pos, f.dur, true
}

func (f *fakePlayer) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakePlayer) lastPlay() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.plays) == 0 {
		return ""
	}
	return f.plays[len(f.plays)-1]
}

func (f *fakePlayer) playCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.plays)
}

func (f *fakePlayer) stopCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stops
}

func newTestSpeaker(t *testing.T) (*Speaker, *fakePlayer) {
	t.Helper()
	fp := &fakePlayer{}
	sp, err := New(Config{
		DataDir:  t.TempDir(),
		Name:     "Kitchen Pi",
		Model:    "Raspberry Pi",
		DeviceID: "aabbccddeeff",
		Version:  "v9.9.9",
		Build:    "test-build",
		Player:   fp,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = sp.Close() })
	return sp, fp
}

func doReq(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

func decodeMap(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode JSON %q: %v", rr.Body.String(), err)
	}
	return m
}

const streamJazz = "https://radio.example/jazz"
const streamRock = "https://radio.example/rock"

func TestAgentVersionAndInitialStatus(t *testing.T) {
	sp, _ := newTestSpeaker(t)
	h := sp.Handler()

	rr := doReq(h, http.MethodGet, "/api/agent/version", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("version status = %d, body %s", rr.Code, rr.Body.String())
	}
	v := decodeMap(t, rr)
	for k, want := range map[string]string{
		"version": "v9.9.9", "build": "test-build", "friendlyName": "Kitchen Pi",
		"model": "Raspberry Pi", "presetRows": "2", "nowPlayingJSON": "true", "piSpeaker": "true",
	} {
		if got, _ := v[k].(string); got != want {
			t.Errorf("version[%q] = %q, want %q", k, got, want)
		}
	}

	rr = doReq(h, http.MethodGet, "/api/status", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	body := rr.Body.String()
	for _, want := range []string{`<nowPlaying deviceID="AABBCCDDEEFF" source="INVALID_SOURCE">`, `<playStatus>STOP_STATE</playStatus>`} {
		if !strings.Contains(body, want) {
			t.Errorf("initial status missing %q: %s", want, body)
		}
	}
	if rr.Header().Get("X-STR-Volume") != "35" || rr.Header().Get("X-STR-Muted") != "0" {
		t.Errorf("status headers = %q / %q, want 35 / 0", rr.Header().Get("X-STR-Volume"), rr.Header().Get("X-STR-Muted"))
	}
}

func TestPresetPlayPauseResumeStopFlow(t *testing.T) {
	sp, fp := newTestSpeaker(t)
	h := sp.Handler()

	// Save a radio station on key 1.
	rr := doReq(h, http.MethodPut, "/api/presets/1", `{"name":"Jazz FM","stream_url":"`+streamJazz+`","type":"radio"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("save preset = %d %s", rr.Code, rr.Body.String())
	}

	// Recall it.
	rr = doReq(h, http.MethodPost, "/api/play/1", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("play slot = %d %s", rr.Code, rr.Body.String())
	}
	if got := decodeMap(t, rr)["status"]; got != "playing" {
		t.Errorf("play slot status = %v", got)
	}
	if fp.lastPlay() != streamJazz {
		t.Fatalf("player got %q, want %q", fp.lastPlay(), streamJazz)
	}
	rr = doReq(h, http.MethodGet, "/api/status", "")
	body := rr.Body.String()
	for _, want := range []string{
		`source="UPNP"`, `<playStatus>PLAY_STATE</playStatus>`, `<stationName>Jazz FM</stationName>`,
		`<track>Jazz FM</track>`, `location="` + streamJazz + `"`, `<itemName>Jazz FM</itemName>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("playing status missing %q: %s", want, body)
		}
	}

	// Pause, resume, stop, resume from stop.
	if rr = doReq(h, http.MethodPost, "/api/pause", ""); rr.Code != http.StatusOK {
		t.Fatalf("pause = %d", rr.Code)
	}
	if !fp.paused {
		t.Error("pause did not reach the player")
	}
	if b := doReq(h, http.MethodGet, "/api/status", "").Body.String(); !strings.Contains(b, `<playStatus>PAUSE_STATE</playStatus>`) {
		t.Errorf("status after pause: %s", b)
	}
	if rr = doReq(h, http.MethodPost, "/api/resume", ""); rr.Code != http.StatusOK {
		t.Fatalf("resume = %d", rr.Code)
	}
	if fp.paused {
		t.Error("resume did not reach the player")
	}
	if b := doReq(h, http.MethodGet, "/api/status", "").Body.String(); !strings.Contains(b, `<playStatus>PLAY_STATE</playStatus>`) {
		t.Errorf("status after resume: %s", b)
	}

	if rr = doReq(h, http.MethodPost, "/api/stop", ""); rr.Code != http.StatusOK {
		t.Fatalf("stop = %d", rr.Code)
	}
	body = doReq(h, http.MethodGet, "/api/status", "").Body.String()
	if !strings.Contains(body, `<playStatus>STOP_STATE</playStatus>`) || !strings.Contains(body, `<track>Jazz FM</track>`) {
		t.Errorf("status after stop should keep the last track: %s", body)
	}
	if rr = doReq(h, http.MethodPost, "/api/resume", ""); rr.Code != http.StatusOK {
		t.Fatalf("resume after stop = %d %s", rr.Code, rr.Body.String())
	}
	if fp.playCount() != 2 {
		t.Errorf("player play count = %d, want 2 (resume restarts the last track)", fp.playCount())
	}

	// Pause on a stopped/never-played speaker is a no-op, not an error.
	if rr = doReq(h, http.MethodPost, "/api/pause", ""); rr.Code != http.StatusOK {
		t.Errorf("pause while playing = %d", rr.Code)
	}
}

func TestPlayURLAndErrors(t *testing.T) {
	sp, fp := newTestSpeaker(t)
	h := sp.Handler()

	rr := doReq(h, http.MethodPost, "/api/play", `{"url":"`+streamRock+`","title":"Rock Radio","homepage":"https://radio.example"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("play url = %d %s", rr.Code, rr.Body.String())
	}
	if fp.lastPlay() != streamRock {
		t.Errorf("player got %q", fp.lastPlay())
	}
	if b := doReq(h, http.MethodGet, "/api/status", "").Body.String(); !strings.Contains(b, `<stationName>Rock Radio</stationName>`) {
		t.Errorf("status after play url: %s", b)
	}

	// A title-less radio play falls back to the stream's host name.
	if rr = doReq(h, http.MethodPost, "/api/play", `{"url":"https://stream.example/live"}`); rr.Code != http.StatusOK {
		t.Fatalf("play url without title = %d", rr.Code)
	}
	if b := doReq(h, http.MethodGet, "/api/status", "").Body.String(); !strings.Contains(b, `<stationName>stream.example</stationName>`) {
		t.Errorf("host fallback title missing: %s", b)
	}

	// Bad requests.
	cases := []struct {
		name, body string
		wantCode   int
		wantSub    string
	}{
		{"empty url", `{"url":""}`, http.StatusBadRequest, "url required"},
		{"not http", `{"url":"ftp://example.com/x"}`, http.StatusBadRequest, "http(s)"},
		{"broken json", `{"url":`, http.StatusBadRequest, "invalid JSON"},
	}
	for _, tc := range cases {
		rr = doReq(h, http.MethodPost, "/api/play", tc.body)
		if rr.Code != tc.wantCode {
			t.Errorf("%s: status = %d, want %d", tc.name, rr.Code, tc.wantCode)
		}
		if !strings.Contains(rr.Body.String(), tc.wantSub) {
			t.Errorf("%s: body %q missing %q", tc.name, rr.Body.String(), tc.wantSub)
		}
	}

	// Nothing to resume before any station played.
	fresh, _ := newTestSpeaker(t)
	if rr = doReq(fresh.Handler(), http.MethodPost, "/api/resume", ""); rr.Code != http.StatusConflict {
		t.Errorf("resume with no track = %d, want 409", rr.Code)
	}

	// A player failure is reported as 502 with the player's message.
	fp.mu.Lock()
	fp.playErr = errors.New("Could not open audio device")
	fp.mu.Unlock()
	rr = doReq(h, http.MethodPost, "/api/play", `{"url":"https://radio.example/other","title":"Other"}`)
	if rr.Code != http.StatusBadGateway {
		t.Errorf("player failure status = %d, want 502", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "Could not open audio device") {
		t.Errorf("player failure body = %s", rr.Body.String())
	}
}

func TestPlaySlotAndResumePowerReportFailures(t *testing.T) {
	sp, fp := newTestSpeaker(t)
	h := sp.Handler()
	if err := sp.Presets().SetSlot(presets.Preset{Slot: 2, Name: "Jazz FM", Type: "radio", StreamURL: streamJazz}); err != nil {
		t.Fatalf("seed preset: %v", err)
	}
	setPlayErr := func(err error) {
		fp.mu.Lock()
		fp.playErr = err
		fp.mu.Unlock()
	}

	// A preset whose stream fails gives an error from /api/play/{slot}.
	setPlayErr(errors.New("Could not open stream"))
	rr := doReq(h, http.MethodPost, "/api/play/2", "")
	if rr.Code != http.StatusBadGateway || !strings.Contains(rr.Body.String(), "Could not open stream") {
		t.Fatalf("play slot failure = %d %s", rr.Code, rr.Body.String())
	}
	if got := sp.PlayError(); !strings.Contains(got, "Could not open stream") {
		t.Errorf("PlayError after failed slot = %q", got)
	}

	// A failed resume of a stopped station returns the player error and records it.
	setPlayErr(nil)
	if rr = doReq(h, http.MethodPost, "/api/play/2", ""); rr.Code != http.StatusOK {
		t.Fatalf("play slot = %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPost, "/api/stop", ""); rr.Code != http.StatusOK {
		t.Fatalf("stop = %d %s", rr.Code, rr.Body.String())
	}
	setPlayErr(errors.New("Radio offline"))
	rr = doReq(h, http.MethodPost, "/api/resume", "")
	if rr.Code != http.StatusBadGateway || !strings.Contains(rr.Body.String(), "could not resume the stream") {
		t.Fatalf("resume failure = %d %s", rr.Code, rr.Body.String())
	}
	if got := sp.PlayError(); got != "Radio offline" {
		t.Errorf("PlayError after failed resume = %q, want Radio offline", got)
	}

	// Waking from standby with a dead station gives an error and stays in standby.
	setPlayErr(nil)
	if rr = doReq(h, http.MethodPost, "/api/box/power", `{"on":false}`); rr.Code != http.StatusOK {
		t.Fatalf("power off = %d %s", rr.Code, rr.Body.String())
	}
	setPlayErr(errors.New("Station down"))
	rr = doReq(h, http.MethodPost, "/api/box/power", `{"on":true}`)
	if rr.Code != http.StatusBadGateway || !strings.Contains(rr.Body.String(), "Station down") {
		t.Fatalf("power on failure = %d %s", rr.Code, rr.Body.String())
	}
	snap := sp.Snapshot()
	if !snap.Standby || snap.PlayStatus != StopState {
		t.Errorf("failed wake state = %+v, want standby + stopped", snap)
	}
	if got := sp.PlayError(); got != "Station down" {
		t.Errorf("PlayError after failed wake = %q, want Station down", got)
	}
	rr = doReq(h, http.MethodPost, "/api/box/wake", "")
	if rr.Code != http.StatusBadGateway || !strings.Contains(rr.Body.String(), "Station down") {
		t.Fatalf("wake failure = %d %s", rr.Code, rr.Body.String())
	}

	// A retry succeeds and clears the recorded error.
	setPlayErr(nil)
	if rr = doReq(h, http.MethodPost, "/api/box/wake", ""); rr.Code != http.StatusOK {
		t.Fatalf("wake retry = %d %s", rr.Code, rr.Body.String())
	}
	if snap = sp.Snapshot(); snap.Standby || snap.PlayStatus != PlayState {
		t.Errorf("state after wake retry = %+v", snap)
	}
	if got := sp.PlayError(); got != "" {
		t.Errorf("PlayError after wake retry = %q, want empty", got)
	}

	// A paused resume whose player resume and restart both fail also reports it.
	if rr = doReq(h, http.MethodPost, "/api/pause", ""); rr.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rr.Code, rr.Body.String())
	}
	fp.mu.Lock()
	fp.resumeErr = errors.New("cannot resume")
	fp.playErr = errors.New("restart failed")
	fp.mu.Unlock()
	rr = doReq(h, http.MethodPost, "/api/resume", "")
	if rr.Code != http.StatusBadGateway || !strings.Contains(rr.Body.String(), "restart failed") {
		t.Fatalf("paused resume failure = %d %s", rr.Code, rr.Body.String())
	}
	if got := sp.PlayError(); got != "restart failed" {
		t.Errorf("PlayError after failed paused resume = %q", got)
	}
}

// A slow player open must not hold the state lock: status and version reads
// answer while the audio player is still opening the stream.
func TestPlayDoesNotBlockStatusReads(t *testing.T) {
	sp, fp := newTestSpeaker(t)
	started := make(chan struct{})
	release := make(chan struct{})
	fp.mu.Lock()
	fp.playFn = func(_ context.Context, _ string) error {
		close(started)
		<-release
		return nil
	}
	fp.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		done <- sp.Play(context.Background(), Track{URL: streamRock, Title: "Rock Radio"})
	}()
	<-started

	h := sp.Handler()
	for _, path := range []string{"/api/status", "/api/agent/version"} {
		readDone := make(chan *httptest.ResponseRecorder, 1)
		go func(p string) { readDone <- doReq(h, http.MethodGet, p, "") }(path)
		select {
		case rr := <-readDone:
			if rr.Code != http.StatusOK {
				t.Errorf("%s while play opens = %d, want 200", path, rr.Code)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s blocked while the player opened the stream", path)
		}
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Play: %v", err)
	}
	if snap := sp.Snapshot(); snap.PlayStatus != PlayState {
		t.Errorf("state after play = %+v, want playing", snap)
	}
}

// When a new station fails, the old stream may already be gone; the visible
// state must be stopped, and the player must be stopped too.
func TestPlayFailureMarksStopped(t *testing.T) {
	sp, fp := newTestSpeaker(t)
	if err := sp.Play(context.Background(), Track{URL: streamJazz, Title: "Jazz FM"}); err != nil {
		t.Fatalf("first Play: %v", err)
	}
	fp.mu.Lock()
	fp.playErr = errors.New("stream down")
	fp.mu.Unlock()
	if err := sp.Play(context.Background(), Track{URL: streamRock, Title: "Rock Radio"}); err == nil {
		t.Fatal("failed Play returned nil")
	}
	if snap := sp.Snapshot(); snap.PlayStatus != StopState || snap.Standby {
		t.Errorf("state after failed Play = %+v, want stopped", snap)
	}
	if fp.stopCount() == 0 {
		t.Error("player was not stopped after a failed Play")
	}
	if got := sp.PlayError(); got != "stream down" {
		t.Errorf("PlayError = %q, want stream down", got)
	}
}

// A cancelled open must stop the player as well, even if the player returned
// before it noticed the cancellation.
func TestCancelledPlayStopsPlayer(t *testing.T) {
	sp, fp := newTestSpeaker(t)
	started := make(chan struct{})
	fp.mu.Lock()
	fp.playFn = func(ctx context.Context, _ string) error {
		close(started)
		<-ctx.Done()
		return nil
	}
	fp.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- sp.Play(ctx, Track{URL: streamRock, Title: "Rock Radio"})
	}()
	<-started
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled Play returned nil")
	}
	if fp.stopCount() == 0 {
		t.Error("player was not stopped after a cancelled Play")
	}
	if snap := sp.Snapshot(); snap.PlayStatus != StopState || snap.Standby {
		t.Errorf("state after cancelled Play = %+v, want stopped", snap)
	}
}

func TestUnsupportedPresetsRefused(t *testing.T) {
	sp, fp := newTestSpeaker(t)
	h := sp.Handler()

	cases := []struct {
		name, body, wantSub string
	}{
		{"spotify", `{"name":"My List","type":"spotify","uri":"spotify:playlist:abc"}`, "Spotify presets are not supported"},
		{"queue", `{"name":"Folder","type":"queue","items":[{"url":"http://nas/x.mp3"}]}`, "Folder presets are not supported"},
		{"native", `{"name":"Pandora","type":"native","native":{"source":"PANDORA","location":"x"}}`, "not available on the Raspberry Pi"},
		{"unknown", `{"name":"Odd","type":"teleporter","stream_url":"https://x.example/s"}`, "not supported on the Raspberry Pi"},
		{"missing url", `{"name":"Empty","type":"radio"}`, "no playable stream"},
		{"bad url", `{"name":"Bad","type":"radio","stream_url":"spotify:track:1"}`, "no playable stream"},
	}
	for _, tc := range cases {
		rr := doReq(h, http.MethodPut, "/api/presets/2", tc.body)
		if rr.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422 (%s)", tc.name, rr.Code, rr.Body.String())
		}
		if !strings.Contains(rr.Body.String(), tc.wantSub) {
			t.Errorf("%s: body %q missing %q", tc.name, rr.Body.String(), tc.wantSub)
		}
		m := decodeMap(t, rr)
		if m["code"] != "unsupported-on-pi" && tc.name != "missing url" && tc.name != "bad url" {
			t.Errorf("%s: code = %v, want unsupported-on-pi", tc.name, m["code"])
		}
	}
	if len(sp.Presets().All()) != 0 {
		t.Errorf("refused presets were stored: %+v", sp.Presets().All())
	}

	// A Spotify key that already sits in presets.json (copied in by hand):
	// recalling it is refused with an explanation and the player is not touched.
	if err := sp.Presets().SetSlot(presets.Preset{Slot: 6, Name: "Spot", Type: "spotify", URI: "spotify:playlist:abc"}); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	rr := doReq(h, http.MethodPost, "/api/play/6", "")
	if rr.Code != http.StatusUnprocessableEntity || !strings.Contains(rr.Body.String(), "supported-on-pi") {
		t.Errorf("play spotify slot = %d %s", rr.Code, rr.Body.String())
	}
	if fp.playCount() != 0 {
		t.Errorf("player was asked to play a refused preset: %v", fp.plays)
	}

	// Unconfigured slot and invalid slots are never 404.
	if rr = doReq(h, http.MethodPost, "/api/play/7", ""); rr.Code != http.StatusConflict {
		t.Errorf("play empty slot = %d, want 409", rr.Code)
	}
	if rr = doReq(h, http.MethodPost, "/api/play/99", ""); rr.Code != http.StatusBadRequest {
		t.Errorf("play invalid slot = %d, want 400", rr.Code)
	}
	if rr = doReq(h, http.MethodPost, "/api/play/abc", ""); rr.Code != http.StatusBadRequest {
		t.Errorf("play non-numeric slot = %d, want 400", rr.Code)
	}
}

func TestPresetBulkRenameMoveDelete(t *testing.T) {
	sp, _ := newTestSpeaker(t)
	h := sp.Handler()

	rr := doReq(h, http.MethodPut, "/api/presets",
		`[{"slot":2,"name":"Jazz FM","stream_url":"`+streamJazz+`"},{"slot":3,"name":"Rock","type":"radio","stream_url":"`+streamRock+`","art":"https://radio.example/rock.png"}]`)
	if rr.Code != http.StatusOK {
		t.Fatalf("bulk put = %d %s", rr.Code, rr.Body.String())
	}
	m := decodeMap(t, rr)
	if m["status"] != "ok" || m["written"].(float64) != 2 {
		t.Errorf("bulk put reply = %v", m)
	}
	// Type omitted was normalised to radio.
	if p, ok := sp.Presets().Get(2); !ok || p.Type != "radio" {
		t.Errorf("slot 2 after bulk = %+v, ok %v", p, ok)
	}

	// The same station on a second key is refused with the move offer.
	rr = doReq(h, http.MethodPut, "/api/presets/5", `{"name":"Jazz again","type":"radio","stream_url":"`+streamJazz+`"}`)
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate slot = %d %s", rr.Code, rr.Body.String())
	}
	m = decodeMap(t, rr)
	if m["code"] != "already-on-slot" || m["slot"].(float64) != 2 || m["payloadSlot"].(float64) != 5 {
		t.Errorf("duplicate reply = %v", m)
	}

	// Rename.
	rr = doReq(h, http.MethodPatch, "/api/presets/3", `{"name":"Rock Radio"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", rr.Code, rr.Body.String())
	}
	if p, _ := sp.Presets().Get(3); p.Name != "Rock Radio" {
		t.Errorf("renamed preset name = %q", p.Name)
	}
	if rr = doReq(h, http.MethodPatch, "/api/presets/3", `{"name":"   "}`); rr.Code != http.StatusBadRequest {
		t.Errorf("empty rename = %d, want 400", rr.Code)
	}

	// Move 2 -> 4.
	rr = doReq(h, http.MethodPost, "/api/box/preset-move", `{"from":2,"to":4}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("move = %d %s", rr.Code, rr.Body.String())
	}
	if _, ok := sp.Presets().Get(2); ok {
		t.Error("slot 2 still set after move")
	}
	if p, ok := sp.Presets().Get(4); !ok || p.Slot != 4 || p.Name != "Jazz FM" {
		t.Errorf("slot 4 after move = %+v, ok %v", p, ok)
	}

	// Bulk duplicate inside the payload is refused, and nothing is written.
	rr = doReq(h, http.MethodPut, "/api/presets",
		`[{"slot":8,"name":"A","stream_url":"https://a.example/s"},{"slot":9,"name":"B","stream_url":"https://a.example/s"}]`)
	if rr.Code != http.StatusConflict {
		t.Errorf("bulk duplicate = %d %s", rr.Code, rr.Body.String())
	}
	if _, ok := sp.Presets().Get(8); ok {
		t.Error("refused bulk write stored slot 8")
	}

	// List, get, delete.
	rr = doReq(h, http.MethodGet, "/api/presets", "")
	var list []presets.Preset
	if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil || len(list) != 2 {
		t.Errorf("preset list = %s (err %v)", rr.Body.String(), err)
	}
	if rr = doReq(h, http.MethodGet, "/api/presets/4", ""); rr.Code != http.StatusOK {
		t.Errorf("get preset 4 = %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/api/presets/1", ""); rr.Code == http.StatusNotFound {
		t.Error("GET unset preset returned 404, which the desktop app reads as 'not an STR agent'")
	}
	if rr = doReq(h, http.MethodDelete, "/api/presets/4", ""); rr.Code != http.StatusNoContent {
		t.Errorf("delete preset 4 = %d", rr.Code)
	}
	if _, ok := sp.Presets().Get(4); ok {
		t.Error("slot 4 still set after delete")
	}
}

func TestVolumeMuteRenamePowerPersist(t *testing.T) {
	dir := t.TempDir()
	fp := &fakePlayer{}
	sp, err := New(Config{DataDir: dir, Name: "Kitchen Pi", DeviceID: "aabbccddeeff", Version: "v9.9.9", Player: fp})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := sp.Handler()

	// Volume is clamped to 0..100 and persisted.
	if rr := doReq(h, http.MethodPut, "/api/box/volume", `{"value":150}`); rr.Code != http.StatusOK {
		t.Fatalf("volume put = %d", rr.Code)
	} else if v := decodeMap(t, rr)["value"].(float64); v != 100 {
		t.Errorf("clamped volume = %v, want 100", v)
	}
	if rr := doReq(h, http.MethodPut, "/api/box/volume", `{"value":-5}`); rr.Code != http.StatusOK {
		t.Errorf("negative volume = %d", rr.Code)
	}
	if rr := doReq(h, http.MethodPut, "/api/box/volume", `{"value":62}`); rr.Code != http.StatusOK {
		t.Errorf("volume 62 = %d", rr.Code)
	}
	if fp.volume != 62 {
		t.Errorf("player volume = %d, want 62", fp.volume)
	}
	rr := doReq(h, http.MethodGet, "/api/box/volume", "")
	if m := decodeMap(t, rr); m["value"].(float64) != 62 || m["muted"] != false {
		t.Errorf("volume get = %v", m)
	}

	// Mute: explicit value, then toggle with no body.
	rr = doReq(h, http.MethodPost, "/api/box/mute", `{"muted":true}`)
	if m := decodeMap(t, rr); m["muted"] != true || m["changed"] != true {
		t.Errorf("mute on = %v", m)
	}
	rr = doReq(h, http.MethodPost, "/api/box/mute", "")
	if m := decodeMap(t, rr); m["muted"] != false || m["changed"] != true {
		t.Errorf("mute toggle = %v", m)
	}
	rr = doReq(h, http.MethodPost, "/api/box/mute", `{"muted":false}`)
	if m := decodeMap(t, rr); m["muted"] != false || m["changed"] != false {
		t.Errorf("mute no-change = %v", m)
	}
	if rr = doReq(h, http.MethodGet, "/api/status", ""); rr.Header().Get("X-STR-Muted") != "0" || rr.Header().Get("X-STR-Volume") != "62" {
		t.Errorf("status headers after volume/mute = %s / %s", rr.Header().Get("X-STR-Volume"), rr.Header().Get("X-STR-Muted"))
	}
	if rr = doReq(h, http.MethodPost, "/api/box/mute", `{"muted":true}`); rr.Code != http.StatusOK {
		t.Fatalf("mute on again = %d", rr.Code)
	}

	// Rename is sanitised ("&" -> "+") and fans out to the mDNS callback.
	var renamed string
	sp.SetOnRename(func(n string) { renamed = n })
	rr = doReq(h, http.MethodPut, "/api/box/name", `{"name":"Kitchen & Pi"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", rr.Code, rr.Body.String())
	}
	if m := decodeMap(t, rr); m["name"] != "Kitchen + Pi" || m["status"] != "ok" {
		t.Errorf("rename reply = %v", m)
	}
	if renamed != "Kitchen + Pi" {
		t.Errorf("rename callback got %q", renamed)
	}
	if rr = doReq(h, http.MethodPut, "/api/box/name", `{"name":"  "}`); rr.Code != http.StatusBadRequest {
		t.Errorf("empty rename = %d, want 400", rr.Code)
	}

	// Power off -> standby; power on -> last track plays again.
	if rr = doReq(h, http.MethodPost, "/api/play", `{"url":"`+streamJazz+`","title":"Jazz FM"}`); rr.Code != http.StatusOK {
		t.Fatalf("play = %d", rr.Code)
	}
	rr = doReq(h, http.MethodPost, "/api/box/power", `{"on":false}`)
	if rr.Code != http.StatusOK || decodeMap(t, rr)["on"] != false {
		t.Fatalf("power off = %d %s", rr.Code, rr.Body.String())
	}
	if b := doReq(h, http.MethodGet, "/api/status", "").Body.String(); !strings.Contains(b, `source="STANDBY"`) || !strings.Contains(b, `<playStatus>STOP_STATE</playStatus>`) {
		t.Errorf("status in standby: %s", b)
	}
	// Pause/resume while off: pause is a no-op, power on resumes the track.
	if rr = doReq(h, http.MethodPost, "/api/box/power", `{"on":true}`); rr.Code != http.StatusOK || decodeMap(t, rr)["on"] != true {
		t.Fatalf("power on = %d %s", rr.Code, rr.Body.String())
	}
	if b := doReq(h, http.MethodGet, "/api/status", "").Body.String(); !strings.Contains(b, `<playStatus>PLAY_STATE</playStatus>`) || !strings.Contains(b, `source="UPNP"`) {
		t.Errorf("status after power on: %s", b)
	}
	// Wake on an awake speaker reports woke=false; on a sleeping one it wakes.
	rr = doReq(h, http.MethodPost, "/api/box/wake", "")
	if m := decodeMap(t, rr); m["woke"] != false {
		t.Errorf("wake while awake = %v", m)
	}
	_ = doReq(h, http.MethodPost, "/api/box/power", `{"on":false}`)
	rr = doReq(h, http.MethodPost, "/api/box/wake", "")
	if m := decodeMap(t, rr); m["woke"] != true {
		t.Errorf("wake while asleep = %v", m)
	}

	// Source: UPNP ok, STANDBY powers off, others are refused with a message.
	if rr = doReq(h, http.MethodPut, "/api/box/source", `{"source":"UPNP"}`); rr.Code != http.StatusOK {
		t.Errorf("source UPNP = %d", rr.Code)
	}
	rr = doReq(h, http.MethodPut, "/api/box/source", `{"source":"AUX"}`)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "no AUX input") {
		t.Errorf("source AUX = %d %s", rr.Code, rr.Body.String())
	}

	// Bass and levels/balance/zone report "not adjustable" rather than failing.
	if rr = doReq(h, http.MethodPut, "/api/box/bass", `{"value":-3}`); rr.Code != http.StatusBadRequest {
		t.Errorf("bass put = %d", rr.Code)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/box/levels", "")); m["supported"] != false {
		t.Errorf("levels = %v", m)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/box/balance", "")); m["available"] != false {
		t.Errorf("balance = %v", m)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/box/zone", "")); m["master"] != "" {
		t.Errorf("zone = %v", m)
	}

	// Box settings JSON shape.
	rr = doReq(h, http.MethodGet, "/api/box/settings", "")
	settings := decodeMap(t, rr)
	info := settings["info"].(map[string]any)
	if info["deviceID"] != "AABBCCDDEEFF" || info["name"] != "Kitchen + Pi" {
		t.Errorf("settings info = %v", info)
	}
	vol := settings["volume"].(map[string]any)
	if vol["actual"].(float64) != 62 || vol["muted"] != true {
		t.Errorf("settings volume = %v", vol)
	}
	if settings["bass"].(map[string]any)["available"] != false {
		t.Errorf("settings bass = %v", settings["bass"])
	}
	srcs := settings["sources"].([]any)
	if len(srcs) != 1 || srcs[0].(map[string]any)["source"] != "UPNP" {
		t.Errorf("settings sources = %v", srcs)
	}

	// Reopen from the same data directory: name, volume, mute, presets survive.
	if err := sp.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	sp2, err := New(Config{DataDir: dir, Name: "Ignored After First Run", DeviceID: "aabbccddeeff", Player: &fakePlayer{}})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer sp2.Close()
	snap := sp2.Snapshot()
	if snap.Name != "Kitchen + Pi" {
		t.Errorf("persisted name = %q, want Kitchen + Pi", snap.Name)
	}
	if snap.Volume != 62 || !snap.Muted {
		t.Errorf("persisted volume/mute = %d / %v, want 62 / true", snap.Volume, snap.Muted)
	}
}

func TestBoxInfoAndNowPlayingXML(t *testing.T) {
	sp, _ := newTestSpeaker(t)
	h := sp.BoxHandler()

	rr := doReq(h, http.MethodGet, "/info", "")
	body := rr.Body.String()
	for _, want := range []string{`<info deviceID="AABBCCDDEEFF">`, `<name>Kitchen Pi</name>`, `<type>SoundTouch</type>`} {
		if !strings.Contains(body, want) {
			t.Errorf("/info missing %q: %s", want, body)
		}
	}
	if b := doReq(h, http.MethodGet, "/now_playing", "").Body.String(); !strings.Contains(b, `source="INVALID_SOURCE"`) {
		t.Errorf("/now_playing = %s", b)
	}
	if b := doReq(h, http.MethodGet, "/sources", "").Body.String(); !strings.Contains(b, `source="UPNP"`) {
		t.Errorf("/sources = %s", b)
	}
	if b := doReq(h, http.MethodGet, "/volume", "").Body.String(); !strings.Contains(b, "<targetvolume>35</targetvolume>") {
		t.Errorf("/volume = %s", b)
	}
	if rr = doReq(h, http.MethodPost, "/volume", `<volume>48</volume>`); rr.Code != http.StatusOK {
		t.Errorf("POST /volume = %d", rr.Code)
	}
	if sp.Snapshot().Volume != 48 {
		t.Errorf("volume after POST /volume = %d, want 48", sp.Snapshot().Volume)
	}

	// XML escaping in the now_playing document.
	if rr = doReq(sp.Handler(), http.MethodPost, "/api/play", `{"url":"`+streamJazz+`","title":"Rock & <Roll>"}`); rr.Code != http.StatusOK {
		t.Fatalf("play = %d", rr.Code)
	}
	b := doReq(h, http.MethodGet, "/now_playing", "").Body.String()
	if !strings.Contains(b, `<stationName>Rock &amp; &lt;Roll&gt;</stationName>`) {
		t.Errorf("now_playing escaping: %s", b)
	}
}

// The :8090 status page speaks every language the phone remote and the app
// carry: each table has every string, and the served page embeds them so the
// browser (or the picker) can choose its language.
func TestStatusPageSpeaksEveryAppLanguage(t *testing.T) {
	langs := []string{"ar", "cs", "da", "de", "en", "es", "fi", "fr", "it", "ja", "lt", "lv", "nb", "nl", "pl", "pt-BR", "sv", "tr", "uk", "zh-Hans", "zh-Hant"}
	keys := []string{"name", "title", "intro", "nowPlaying", "nothing", "unreachable", "note", "langAuto", "langLabel"}
	if len(statusTexts) != len(langs) {
		t.Errorf("status page has %d languages, want %d", len(statusTexts), len(langs))
	}
	for _, lang := range langs {
		texts := statusTexts[lang]
		if texts == nil {
			t.Errorf("status page has no language %q", lang)
			continue
		}
		for _, key := range keys {
			if strings.TrimSpace(texts[key]) == "" {
				t.Errorf("status page %s: %q is empty", lang, key)
			}
		}
	}
	if strings.Contains(strings.ToLower(statusTexts["en"]["note"]), "preset") {
		t.Errorf("English status note still promises presets: %q", statusTexts["en"]["note"])
	}
	sp, _ := newTestSpeaker(t)
	rr := doReq(sp.BoxHandler(), http.MethodGet, "/", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status page = %d (%q)", rr.Code, rr.Header().Get("Content-Type"))
	}
	body := rr.Body.String()
	for _, want := range []string{"STR Raspberry Pi Speaker", `id="langPick"`, `"de":`, "Läuft gerade:", `"pt-BR":`} {
		if !strings.Contains(body, want) {
			t.Errorf("status page missing %q", want)
		}
	}
	// The page reads /api/nowplaying on the same :8090 port, so that port
	// must answer it with the JSON the page prints.
	np := decodeMap(t, doReq(sp.BoxHandler(), http.MethodGet, "/api/nowplaying", ""))
	if np["playStatus"] == nil || np["source"] == nil {
		t.Errorf("box /api/nowplaying = %v, want source and playStatus", np)
	}
}

func TestNowPlayingJSONPositionAndRecent(t *testing.T) {
	sp, fp := newTestSpeaker(t)
	h := sp.Handler()

	fp.hasPos = true
	fp.pos = 12 * time.Second
	if rr := doReq(h, http.MethodPost, "/api/play", `{"url":"`+streamJazz+`","title":"Jazz FM","artist":"Miles","album":"Kind of Blue","icon":"https://radio.example/jazz.png","duration_sec":300}`); rr.Code != http.StatusOK {
		t.Fatalf("play = %d %s", rr.Code, rr.Body.String())
	}

	rr := doReq(h, http.MethodGet, "/api/nowplaying", "")
	np := decodeMap(t, rr)
	if np["source"] != "UPNP" || np["playStatus"] != "PLAY_STATE" || np["title"] != "Jazz FM" ||
		np["artist"] != "Miles" || np["album"] != "Kind of Blue" || np["art"] != "https://radio.example/jazz.png" ||
		np["location"] != streamJazz || np["station"] != "Jazz FM" {
		t.Errorf("nowplaying JSON = %v", np)
	}
	if np["positionSec"].(float64) != 12 || np["durationSec"].(float64) != 300 {
		t.Errorf("nowplaying position/duration = %v / %v", np["positionSec"], np["durationSec"])
	}

	rr = doReq(h, http.MethodGet, "/api/position", "")
	pos := decodeMap(t, rr)
	if pos["ok"] != true || pos["positionSec"].(float64) != 12 || pos["durationSec"].(float64) != 300 || pos["clock"] != "speaker" || pos["seekable"] != false {
		t.Errorf("position = %v", pos)
	}

	// A direct stream URL (no mime, no duration) is filed as radio; a library
	// file (mime set) as upnp.
	fp.hasPos = false
	if rr = doReq(h, http.MethodPost, "/api/play", `{"url":"http://nas.local/song.mp3","title":"So What","mime":"audio/mpeg","duration_sec":540}`); rr.Code != http.StatusOK {
		t.Fatalf("play file = %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodGet, "/api/recent", "")
	var recentList []map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &recentList); err != nil {
		t.Fatalf("recent JSON: %v (%s)", err, rr.Body.String())
	}
	if len(recentList) != 2 {
		t.Fatalf("recent len = %d, want 2 (%s)", len(recentList), rr.Body.String())
	}
	if recentList[0]["source"] != "radio" || recentList[0]["cardName"] != "Jazz FM" || recentList[0]["cardURL"] != streamJazz {
		t.Errorf("recent[0] = %v", recentList[0])
	}
	if recentList[1]["source"] != "upnp" || recentList[1]["cardName"] != "So What" {
		t.Errorf("recent[1] = %v", recentList[1])
	}

	// Delete one card by key + ts, then clear all.
	key, _ := recentList[0]["cardKey"].(string)
	ts, _ := recentList[0]["ts"].(string)
	rr = doReq(h, http.MethodDelete, "/api/recent?cardKey="+key+"&ts="+ts, "")
	if rr.Code != http.StatusOK {
		t.Errorf("delete recent card = %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodDelete, "/api/recent?cardKey=x&ts=", ""); rr.Code != http.StatusBadRequest {
		t.Errorf("delete recent without ts = %d, want 400", rr.Code)
	}
	rr = doReq(h, http.MethodDelete, "/api/recent?all=1", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("clear recent = %d", rr.Code)
	}
	rr = doReq(h, http.MethodGet, "/api/recent", "")
	if s := strings.TrimSpace(rr.Body.String()); s != "[]" {
		t.Errorf("recent after clear = %q, want []", s)
	}

	// Position is "none" when nothing plays.
	if rr = doReq(h, http.MethodPost, "/api/stop", ""); rr.Code != http.StatusOK {
		t.Fatalf("stop = %d", rr.Code)
	}
	if pos = decodeMap(t, doReq(h, http.MethodGet, "/api/position", "")); pos["ok"] != false || pos["clock"] != "none" {
		t.Errorf("position while stopped = %v", pos)
	}
	if np = decodeMap(t, doReq(h, http.MethodGet, "/api/nowplaying", "")); np["playStatus"] != "STOP_STATE" {
		t.Errorf("nowplaying while stopped = %v", np)
	}
}

func TestPlayerEndedAndUnsupportedAPIRoutes(t *testing.T) {
	sp, _ := newTestSpeaker(t)
	h := sp.Handler()
	if rr := doReq(h, http.MethodPut, "/api/presets/1", `{"name":"Jazz FM","type":"radio","stream_url":"`+streamJazz+`"}`); rr.Code != http.StatusOK {
		t.Fatalf("save = %d", rr.Code)
	}
	if rr := doReq(h, http.MethodPost, "/api/play/1", ""); rr.Code != http.StatusOK {
		t.Fatalf("play = %d", rr.Code)
	}
	// The player reports the stream ended on its own: STOPPED, source stays UPNP.
	sp.PlayerEnded()
	b := doReq(h, http.MethodGet, "/api/status", "").Body.String()
	if !strings.Contains(b, `<playStatus>STOP_STATE</playStatus>`) || !strings.Contains(b, `source="UPNP"`) {
		t.Errorf("status after player end: %s", b)
	}
	// A late end event after a user stop must not clobber anything.
	if rr := doReq(h, http.MethodPost, "/api/pause", ""); rr.Code != http.StatusOK {
		t.Errorf("pause = %d", rr.Code)
	}
	sp.PlayerEnded()
	if rr := doReq(h, http.MethodPost, "/api/resume", ""); rr.Code != http.StatusOK {
		t.Errorf("resume after spurious end = %d", rr.Code)
	}

	// Unknown /api/ paths: never 404, JSON error body, 501 (or 409 for agent
	// maintenance endpoints the app offers).
	for _, tc := range []struct {
		method, path string
		want         int
		wantCode     string
	}{
		{http.MethodGet, "/api/nope", http.StatusNotImplemented, "unsupported-on-pi"},
		{http.MethodPost, "/api/queue", http.StatusNotImplemented, "unsupported-on-pi"},
		{http.MethodPost, "/api/queue/next", http.StatusNotImplemented, "unsupported-on-pi"},
		{http.MethodPost, "/api/seek", http.StatusNotImplemented, "unsupported-on-pi"},
		{http.MethodPost, "/api/box/zone", http.StatusNotImplemented, "unsupported-on-pi"},
		{http.MethodPost, "/api/agent/update", http.StatusConflict, "update-on-pi"},
		{http.MethodPost, "/api/agent/sidecar", http.StatusConflict, "update-on-pi"},
		{http.MethodGet, "/api/agent/ssh", http.StatusConflict, "update-on-pi"},
	} {
		rr := doReq(h, tc.method, tc.path, "")
		if rr.Code != tc.want {
			t.Errorf("%s %s = %d, want %d (%s)", tc.method, tc.path, rr.Code, tc.want, rr.Body.String())
		}
		if rr.Code == http.StatusNotFound {
			t.Errorf("%s %s returned 404", tc.method, tc.path)
		}
		m := decodeMap(t, rr)
		if m["code"] != tc.wantCode || m["error"] == "" {
			t.Errorf("%s %s body = %v, want code %q with an error message", tc.method, tc.path, m, tc.wantCode)
		}
	}

	// Implemented read-only endpoints answer in the shapes the app decodes.
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/queue", "")); m["active"] != false {
		t.Errorf("queue = %v", m)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/queue/mode", "")); m["repeat"] != "off" {
		t.Errorf("queue mode = %v", m)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/stream/bitrate", "")); m["bitrate"].(float64) != 0 {
		t.Errorf("bitrate = %v", m)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/stream/title", "")); m["title"] != "" || m["swapped"] != false {
		t.Errorf("stream title = %v", m)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/stream/title-swap", "")); m["swapped"] != false {
		t.Errorf("title-swap get = %v", m)
	}
	if rr := doReq(h, http.MethodPost, "/api/stream/title-swap", `{"swap":true}`); rr.Code != http.StatusOK {
		t.Errorf("title-swap post = %d", rr.Code)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/stream-status", "")); m["ok"] != true {
		t.Errorf("stream-status = %v", m)
	}
	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/debug/state", "")); m["piSpeaker"] != true || m["name"] != "Kitchen Pi" {
		t.Errorf("debug state = %v", m)
	}
	// The root serves the ordinary ST Reborn phone remote (the same page a
	// SoundTouch speaker serves), stamped with this speaker's name.
	if rr := doReq(h, http.MethodGet, "/", ""); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<title>Kitchen Pi</title>") || !strings.Contains(rr.Body.String(), `id="panelPlay"`) {
		t.Errorf("index = %d, phone remote page not served", rr.Code)
	}
	// The rest of the phone remote's static files are there too.
	if rr := doReq(h, http.MethodGet, "/manifest.webmanifest", ""); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"name":"Kitchen Pi"`) {
		t.Errorf("manifest = %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(h, http.MethodGet, "/icon.png", ""); rr.Code != http.StatusOK || rr.Body.Len() == 0 || rr.Header().Get("Content-Type") != "image/png" {
		t.Errorf("icon = %d (%d bytes)", rr.Code, rr.Body.Len())
	}
	if rr := doReq(h, http.MethodGet, "/icon-large.png", ""); rr.Code != http.StatusOK || rr.Body.Len() == 0 {
		t.Errorf("icon-large = %d (%d bytes)", rr.Code, rr.Body.Len())
	}
	if rr := doReq(h, http.MethodGet, "/share.json?lang=en", ""); rr.Code != http.StatusOK || !strings.Contains(rr.Header().Get("Content-Type"), "json") {
		t.Errorf("share.json = %d", rr.Code)
	}
	// A gzipped request gets the compressed page, and its ETag revalidates.
	greq := httptest.NewRequest(http.MethodGet, "/", nil)
	greq.Header.Set("Accept-Encoding", "gzip")
	grr := httptest.NewRecorder()
	h.ServeHTTP(grr, greq)
	if grr.Code != http.StatusOK || grr.Header().Get("Content-Encoding") != "gzip" || grr.Header().Get("ETag") == "" {
		t.Errorf("gzip index = %d, encoding %q, etag %q", grr.Code, grr.Header().Get("Content-Encoding"), grr.Header().Get("ETag"))
	}
	nreq := httptest.NewRequest(http.MethodGet, "/", nil)
	nreq.Header.Set("Accept-Encoding", "gzip")
	nreq.Header.Set("If-None-Match", grr.Header().Get("ETag"))
	nrr := httptest.NewRecorder()
	h.ServeHTTP(nrr, nreq)
	if nrr.Code != http.StatusNotModified {
		t.Errorf("revalidated index = %d, want 304", nrr.Code)
	}
	if rr := doReq(h, http.MethodGet, "/healthz", ""); rr.Code != http.StatusNotFound {
		// Not an /api/ path, so the app's notTheAgent rule does not apply.
		t.Logf("/healthz status = %d", rr.Code)
	}
}

func TestRegionAndNowPlayingJSONBeforePlay(t *testing.T) {
	sp, _ := newTestSpeaker(t)
	h := sp.Handler()

	if m := decodeMap(t, doReq(h, http.MethodGet, "/api/region", "")); m["country"] != "" {
		t.Errorf("initial region = %v", m)
	}
	rr := doReq(h, http.MethodPut, "/api/region", `{"country":"de"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("region put = %d %s", rr.Code, rr.Body.String())
	}
	if m := decodeMap(t, rr); m["country"] != "DE" || m["language"] != "de" {
		t.Errorf("region put reply = %v", m)
	}
	if rr = doReq(h, http.MethodPut, "/api/region", `{"country":"Germany"}`); rr.Code != http.StatusBadRequest {
		t.Errorf("bad region = %d, want 400", rr.Code)
	}
	// Region survives in settings.json as uppercase.
	sp2, err := New(Config{DataDir: sp.dataDir, Player: &fakePlayer{}})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer sp2.Close()
	if sp2.Region() != "DE" {
		t.Errorf("persisted region = %q, want DE", sp2.Region())
	}

	np := decodeMap(t, doReq(h, http.MethodGet, "/api/nowplaying", ""))
	if np["source"] != "INVALID_SOURCE" || np["playStatus"] != "STOP_STATE" || np["title"] != nil {
		t.Errorf("nowplaying before play = %v", np)
	}
	if _, hasTitle := np["title"]; hasTitle {
		t.Errorf("nowplaying before play must not carry a title: %v", np)
	}
}

func TestMPVAndFFplayArgs(t *testing.T) {
	args := strings.Join(mpvArgs("/tmp/mpv.sock", 150, true, "alsa/hdmi"), " ")
	for _, want := range []string{
		"--no-config", "--ytdl=no", "--idle=yes", "--no-video", "--no-terminal",
		"--input-ipc-server=/tmp/mpv.sock", "--volume=100", "--mute=yes", "--audio-device=alsa/hdmi",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("mpvArgs missing %q: %s", want, args)
		}
	}
	plain := strings.Join(mpvArgs("/tmp/x.sock", 35, false, ""), " ")
	if strings.Contains(plain, "--mute=yes") || strings.Contains(plain, "--audio-device") {
		t.Errorf("mpvArgs with defaults carries mute/device flags: %s", plain)
	}
	if !strings.Contains(plain, "--volume=35") {
		t.Errorf("mpvArgs volume: %s", plain)
	}

	muted := strings.Join(ffplayArgs(40, true, "http://radio.example/s"), " ")
	for _, want := range []string{"-nodisp", "-autoexit", "-loglevel quiet", "-volume 0", "-i http://radio.example/s"} {
		if !strings.Contains(muted, want) {
			t.Errorf("ffplayArgs (muted) missing %q: %s", want, muted)
		}
	}
	if got := strings.Join(ffplayArgs(40, false, "u"), " "); !strings.Contains(got, "-volume 40") {
		t.Errorf("ffplayArgs volume: %s", got)
	}
}

// A command must get its reply while the player lock is held. Regression
// test: readLoop used to take the same lock as the waiting command, so every
// mpv command timed out with "mpv did not answer" even though mpv had run it
// and the stream played.
func TestMPVPlayerCommandsGetReplies(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	pl, err := NewMPVPlayer(MPVOptions{Binary: "mpv"})
	if err != nil {
		t.Fatalf("NewMPVPlayer: %v", err)
	}
	pl.run = &mpvRun{conn: client, enc: json.NewEncoder(client), exited: make(chan struct{})}
	go pl.readLoop(pl.run)

	// Fake mpv: record each command and answer it right away like mpv does.
	received := make(chan string, 8)
	go func() {
		dec := json.NewDecoder(server)
		enc := json.NewEncoder(server)
		for {
			var req struct {
				Command   []any `json:"command"`
				RequestID int   `json:"request_id"`
			}
			if err := dec.Decode(&req); err != nil {
				return
			}
			b, _ := json.Marshal(req.Command)
			received <- string(b)
			if err := enc.Encode(map[string]any{"error": "success", "request_id": req.RequestID, "data": nil}); err != nil {
				return
			}
			if len(req.Command) > 0 {
				if cmd, _ := req.Command[0].(string); cmd == "loadfile" {
					_ = enc.Encode(map[string]any{"event": "start-file"})
					_ = enc.Encode(map[string]any{"event": "file-loaded"})
				}
			}
		}
	}()

	call := func(name string, fn func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- fn() }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: player did not get a reply from mpv in time", name)
		}
	}

	call("Play", func() error { return pl.Play(context.Background(), streamJazz) })
	call("SetVolume", func() error { return pl.SetVolume(40) })
	call("Stop", pl.Stop)

	var got []string
	for len(received) > 0 {
		got = append(got, <-received)
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{`"loadfile","` + streamJazz + `","replace"`, `"set_property","pause",false`, `"set_property","volume",40`, `"stop"`} {
		if !strings.Contains(all, want) {
			t.Errorf("mpv did not receive %s; got:\n%s", want, all)
		}
	}
}

// A load that fails after loadfile was accepted must make Play return the
// error instead of reporting success and waiting for an async OnEnd.
func TestMPVPlayerPlayReportsLoadError(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	pl, err := NewMPVPlayer(MPVOptions{Binary: "mpv"})
	if err != nil {
		t.Fatalf("NewMPVPlayer: %v", err)
	}
	ended := make(chan struct{}, 1)
	pl.opts.OnEnd = func() { ended <- struct{}{} }
	pl.run = &mpvRun{conn: client, enc: json.NewEncoder(client), exited: make(chan struct{})}
	go pl.readLoop(pl.run)

	go func() {
		dec := json.NewDecoder(server)
		enc := json.NewEncoder(server)
		for {
			var req struct {
				Command   []any `json:"command"`
				RequestID int   `json:"request_id"`
			}
			if err := dec.Decode(&req); err != nil {
				return
			}
			if err := enc.Encode(map[string]any{"error": "success", "request_id": req.RequestID, "data": nil}); err != nil {
				return
			}
			if len(req.Command) > 0 {
				if cmd, _ := req.Command[0].(string); cmd == "loadfile" {
					_ = enc.Encode(map[string]any{"event": "start-file"})
					_ = enc.Encode(map[string]any{"event": "end-file", "reason": "error", "file_error": "Failed to open http://radio.example/jazz."})
				}
			}
		}
	}()

	done := make(chan error, 1)
	go func() { done <- pl.Play(context.Background(), streamJazz) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "Failed to open") {
			t.Fatalf("Play error = %v, want the mpv file_error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Play did not return after end-file error")
	}
	select {
	case <-ended:
		t.Error("OnEnd ran for a load error already returned by Play")
	case <-time.After(50 * time.Millisecond):
	}
}

// ffplay is a plain process with no IPC: an immediate exit must become a Play
// error (and a Resume error) rather than a successful start followed by STOPPED.
func TestFFplayPlayAndResumeReportEarlyExit(t *testing.T) {
	// The test binary itself exits immediately on ffplay's flags, which is the
	// same early-exit behaviour as a missing audio device or a rejected stream.
	pl, err := NewFFplayPlayer(FFplayOptions{Binary: os.Args[0]})
	if err != nil {
		t.Fatalf("NewFFplayPlayer: %v", err)
	}
	defer func() { _ = pl.Close() }()
	if err := pl.Play(context.Background(), streamJazz); err == nil || !strings.Contains(err.Error(), "ffplay exited before the stream started") {
		t.Fatalf("Play error = %v, want early exit", err)
	}
	_ = pl.Pause()
	if err := pl.Resume(); err == nil || !strings.Contains(err.Error(), "ffplay exited before the stream started") {
		t.Fatalf("Resume error = %v, want early exit", err)
	}
}

// A player whose binary does not exist must fail Play with a clear error and
// leave the speaker in its previous state (the state is only advanced after
// the player accepted the stream).
func TestMPVPlayerMissingBinaryFailsCleanly(t *testing.T) {
	pl, err := NewMPVPlayer(MPVOptions{Binary: filepath.Join(t.TempDir(), "no-such-mpv")})
	if err != nil {
		t.Fatalf("NewMPVPlayer: %v", err)
	}
	defer pl.Close()
	sp, err := New(Config{DataDir: t.TempDir(), Player: pl, DeviceID: "aabbccddeeff"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer sp.Close()
	h := sp.Handler()
	rr := doReq(h, http.MethodPost, "/api/play", `{"url":"`+streamJazz+`","title":"Jazz FM"}`)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("play with missing mpv binary = %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "start mpv") {
		t.Errorf("error should name the failed start: %s", rr.Body.String())
	}
	if snap := sp.Snapshot(); snap.PlayStatus != StopState || snap.Source != SourceInvalid {
		t.Errorf("state advanced after failed play: %+v", snap)
	}
	if sp.PlayError() == "" {
		t.Error("PlayError not recorded")
	}
}
