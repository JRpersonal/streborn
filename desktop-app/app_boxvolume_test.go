package main

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// A press on minus waits for BoxVolume, so it must take the short route, and an
// agent that does not have it must still say the level.
func TestBoxVolume(t *testing.T) {
	const settings = `{"volume":{"target":21,"actual":20,"muted":true}}`
	cases := []struct {
		name   string
		status int
		body   string
		want   map[string]any
		asked  []string
	}{
		{"the short route", 200, `{"value":20,"target":21,"muted":true}`, map[string]any{"value": 20.0, "target": 21.0, "muted": true}, []string{"/api/box/volume"}},
		{"a zero is a level", 200, `{"value":0,"target":0,"muted":false}`, map[string]any{"value": 0.0, "target": 0.0, "muted": false}, []string{"/api/box/volume"}},
		{"an agent without the route answers its page", 200, `<!doctype html>`, map[string]any{"value": 20.0, "target": 21.0, "muted": true}, []string{"/api/box/volume", "/api/box/settings"}},
		{"an agent that only writes there", 405, `method not allowed`, map[string]any{"value": 20.0, "target": 21.0, "muted": true}, []string{"/api/box/volume", "/api/box/settings"}},
		{"the speaker did not answer its agent", 502, `timeout`, nil, []string{"/api/box/volume"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.URL.Path)
				if r.URL.Path == "/api/box/settings" {
					_, _ = w.Write([]byte(settings))
					return
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			got, err := newTestApp().BoxVolume("127.0.0.1", listenPort(t, srv))
			if (err != nil) != (c.want == nil) {
				t.Fatalf("err = %v", err)
			}
			if c.want != nil && !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
			if !reflect.DeepEqual(asked, c.asked) {
				t.Errorf("asked %v, want %v", asked, c.asked)
			}
		})
	}
}
