package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLastUserActionCountsCommandsAndKeys(t *testing.T) {
	s := &Server{}
	served := 0
	h := s.noteUserCommands(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served++ }))
	send := func(method, path string) {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
	}

	if !s.LastUserAction().IsZero() {
		t.Fatal("an action before anybody did anything")
	}
	// What an open page or the app asks by itself, and work nobody waits for.
	send(http.MethodGet, "/api/status")
	send(http.MethodGet, "/api/box/volume")
	send(http.MethodPost, "/api/agent/update")
	send(http.MethodPost, "/api/queue/server-alive")
	send(http.MethodPost, "/api/group/now-playing")
	send(http.MethodPost, memberWakePath)
	peer := httptest.NewRequest(http.MethodPut, "/api/box/volume", nil)
	peer.Header.Set(stationVolumePeerHeader, "group")
	h.ServeHTTP(httptest.NewRecorder(), peer)
	if !s.LastUserAction().IsZero() {
		t.Error("a request nobody made by hand counted as use")
	}
	for _, c := range [][2]string{
		{http.MethodPost, "/api/play/4"}, {http.MethodPost, "/api/next"},
		{http.MethodPut, "/api/box/volume"}, {http.MethodDelete, "/api/presets/3"},
	} {
		s.lastUserCommand.Store(nil)
		send(c[0], c[1])
		if s.LastUserAction().IsZero() {
			t.Errorf("%s %s did not count as use", c[0], c[1])
		}
	}
	if served != 11 {
		t.Errorf("%d requests reached the handlers, want 11", served)
	}
	key := time.Now().Add(time.Minute)
	s.userActivityFn = func() time.Time { return key }
	if got := s.LastUserAction(); !got.Equal(key) {
		t.Errorf("a newer key press: %v, want %v", got, key)
	}
}
