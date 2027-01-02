package main

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func permanentTestApp(t *testing.T, h http.HandlerFunc) (*App, string, int) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	host, portS, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portS)
	if err != nil {
		t.Fatal(err)
	}
	return &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), httpClient: srv.Client()}, host, port
}

func TestSetGroupPermanentSendsTheStateAndReturnsTheSavedFollowers(t *testing.T) {
	for _, tc := range []struct {
		permanent, undo bool
		body            string
	}{
		{true, false, `{"permanent":true}`},
		{false, false, `{"permanent":false}`},
		// Undo names the state from before the change.
		{true, true, `{"permanent":true,"undo":true}`},
		{false, true, `{"permanent":false,"undo":true}`},
	} {
		var got string
		a, host, port := permanentTestApp(t, func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			got = r.Method + " " + r.URL.Path + " " + string(b)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte(`{"ok":true,"permanent":` + strconv.FormatBool(tc.permanent) +
				`,"members":[{"deviceID":"KITCHENID","ip":"192.0.2.20","name":"Kitchen"}]}`))
		})
		out, err := a.SetGroupPermanent(host, port, tc.permanent, tc.undo)
		if err != nil {
			t.Fatal(err)
		}
		if got != "POST /api/box/zone/permanent "+tc.body {
			t.Fatalf("sent %q, want the body %s", got, tc.body)
		}
		ms, _ := out["members"].([]any)
		if out["ok"] != true || out["permanent"] != tc.permanent || len(ms) != 1 {
			t.Fatalf("got %v", out)
		}
	}
}

// Everything that is not an explicit ok from the endpoint is a failure, above
// all the page an older agent answers any unknown path with.
func TestSetGroupPermanentNeverReadsAFailureAsDone(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, body string
		status                  int
		code                    any
		wantErr                 bool
	}{
		{name: "an older agent's catch-all page", contentType: "text/html; charset=utf-8", body: "<!doctype html><title>STR</title>", status: 200, code: "too-old"},
		{name: "an agent without the path", contentType: "text/plain", body: "404 page not found", status: 404, code: "too-old"},
		{name: "a refused method", contentType: "application/json", body: `{}`, status: 405, code: "too-old"},
		{name: "no group", contentType: "application/json", body: `{"ok":false,"code":"no-group"}`, status: 200, code: "no-group"},
		{name: "a stereo pair", contentType: "application/json", body: `{"ok":false,"code":"stereo-pair"}`, status: 200, code: "stereo-pair"},
		{name: "not saved", contentType: "application/json", body: `{"ok":false,"code":"save-failed","error":"disk full"}`, status: 200, code: "save-failed"},
		{name: "no ok in the answer", contentType: "application/json", body: `{}`, status: 200, code: nil},
		{name: "null", contentType: "application/json", body: `null`, status: 200, code: nil},
		{name: "cut off", contentType: "application/json", body: `{"ok":tr`, status: 200, wantErr: true},
		{name: "a server error", contentType: "application/json", body: `{"error":"x"}`, status: 500, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, host, port := permanentTestApp(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			out, err := a.SetGroupPermanent(host, port, true, false)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("got %v, want an error", out)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if out["ok"] != false || out["code"] != tc.code {
				t.Fatalf("got %v, want ok false and code %v", out, tc.code)
			}
		})
	}
}
