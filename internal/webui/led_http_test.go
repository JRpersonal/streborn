package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestLedIntensityPersistAndApply(t *testing.T) {
	s := &Server{ledPath: filepath.Join(t.TempDir(), "led")}
	if _, ok := s.ledIntensity(); ok {
		t.Fatal("absent file is unset")
	}
	old := tapSend
	t.Cleanup(func() { tapSend = old })
	var got string
	tapSend = func(_ context.Context, host, cmd string) (string, error) {
		got = cmd
		if host != "127.0.0.1" {
			t.Errorf("host %q", host)
		}
		return "OK\n->\n", nil
	}
	if err := s.persistLedIntensity(0); err != nil {
		t.Fatal(err)
	}
	n, ok := s.ledIntensity()
	if !ok || n != 0 {
		t.Fatalf("stored %v %d", ok, n)
	}
	if err := s.applyLedIntensity(0); err != nil {
		t.Fatal(err)
	}
	if got != "led intensity 0 white" {
		t.Fatalf("tap %q", got)
	}
}

func TestHandleBoxLedPOST(t *testing.T) {
	s := &Server{ledPath: filepath.Join(t.TempDir(), "led")}
	old := tapSend
	t.Cleanup(func() { tapSend = old })
	var got string
	tapSend = func(_ context.Context, _, cmd string) (string, error) {
		got = cmd
		return "OK\n->\n", nil
	}
	req := httptest.NewRequest(http.MethodPost, "/api/box/led", strings.NewReader(`{"intensity":12}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	s.handleBoxLed(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["intensity"] != float64(12) {
		t.Fatalf("%v", out)
	}
	if got != "led intensity 12 white" {
		t.Fatalf("tap %q", got)
	}
}
