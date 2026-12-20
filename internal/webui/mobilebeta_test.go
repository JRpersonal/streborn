package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/mobilebeta"
)

func resetMobileBetaCache(t *testing.T) {
	t.Helper()
	mobileBetaCache.mu.Lock()
	mobileBetaCache.cfg, mobileBetaCache.at, mobileBetaCache.ttl, mobileBetaCache.busy = mobilebeta.Config{}, time.Time{}, 0, false
	mobileBetaCache.mu.Unlock()
}

func TestMobileBetaIsReadOnceAndKeptForHours(t *testing.T) {
	resetMobileBetaCache(t)
	origFetch, origNow := mobileBetaFetch, mobileBetaNow
	t.Cleanup(func() { mobileBetaFetch, mobileBetaNow = origFetch, origNow; resetMobileBetaCache(t) })

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	mobileBetaNow = func() time.Time { return now }
	calls := 0
	want := mobilebeta.Config{State: mobilebeta.StateBeta, IOS: "https://testflight.apple.com/join/x"}
	mobileBetaFetch = func(context.Context, *Server) (mobilebeta.Config, error) {
		calls++
		return want, nil
	}
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	get := func() mobilebeta.Config {
		rec := httptest.NewRecorder()
		s.handleMobileBeta(rec, httptest.NewRequest(http.MethodGet, "/api/mobile-beta", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		var c mobilebeta.Config
		if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if got := get(); got != want {
		t.Fatalf("got %+v", got)
	}
	now = now.Add(5 * time.Hour)
	get()
	if calls != 1 {
		t.Fatalf("read the website %d times within the TTL, want once", calls)
	}
	now = now.Add(2 * time.Hour)
	get()
	if calls != 2 {
		t.Fatalf("after the TTL the switch is read again, calls=%d", calls)
	}
}

func TestMobileBetaAFailureIsOffAndRetriedSooner(t *testing.T) {
	resetMobileBetaCache(t)
	origFetch, origNow := mobileBetaFetch, mobileBetaNow
	t.Cleanup(func() { mobileBetaFetch, mobileBetaNow = origFetch, origNow; resetMobileBetaCache(t) })

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	mobileBetaNow = func() time.Time { return now }
	calls := 0
	mobileBetaFetch = func(context.Context, *Server) (mobilebeta.Config, error) {
		calls++
		return mobilebeta.Off(), errors.New("no route to host")
	}
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if got := s.mobileBeta(context.Background()); got != mobilebeta.Off() {
		t.Fatalf("got %+v", got)
	}
	now = now.Add(31 * time.Minute)
	s.mobileBeta(context.Background())
	if calls != 2 {
		t.Fatalf("a failed read is retried after half an hour, calls=%d", calls)
	}
}

func TestMobileBetaOnlyAnswersGET(t *testing.T) {
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rec := httptest.NewRecorder()
	s.handleMobileBeta(rec, httptest.NewRequest(http.MethodPost, "/api/mobile-beta", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d", rec.Code)
	}
}
