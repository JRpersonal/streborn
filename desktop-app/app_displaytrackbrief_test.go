package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSetDisplayTrackBriefSendsTheChoiceAlone pins the "10 s at each change"
// choice (#2230) to the agent's display-track endpoint: a POST carrying brief
// and nothing else, so the track's on/off and mode stay as they are.
func TestSetDisplayTrackBriefSendsTheChoiceAlone(t *testing.T) {
	for _, brief := range []bool{true, false} {
		var gotMethod, gotPath string
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod, gotPath = r.Method, r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&got)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		a := newTestApp()
		err := a.SetDisplayTrackBrief("127.0.0.1", listenPort(t, srv), brief)
		srv.Close()
		if err != nil {
			t.Fatalf("brief=%v: %v", brief, err)
		}
		if gotMethod != http.MethodPost || gotPath != "/api/box/display-track" {
			t.Errorf("brief=%v: request = %s %s, want POST /api/box/display-track", brief, gotMethod, gotPath)
		}
		if len(got) != 1 || got["brief"] != brief {
			t.Errorf("brief=%v: body = %v, want only brief", brief, got)
		}
	}
}

func TestSetDisplayTrackBriefSurfacesTheAgentError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "brief: read-only file system", http.StatusInternalServerError)
	}))
	defer srv.Close()
	err := newTestApp().SetDisplayTrackBrief("127.0.0.1", listenPort(t, srv), true)
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v, want the agent's 500", err)
	}
}
