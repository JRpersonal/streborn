package webhooks

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// The log names the server a webhook went to and never the rest of its
// address, on success and on failure: the path is the webhook's password.
func TestWebhookLogNamesOnlyTheServer(t *testing.T) {
	const id = "0123abcd4567placeholder"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	var buf bytes.Buffer
	s, err := Load(filepath.Join(t.TempDir(), "webhooks.json"), slog.New(slog.NewTextHandler(&buf, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s.SetHTTPClient(srv.Client())
	a := Action{Enabled: true, URL: srv.URL + "/api/webhook/" + id + "?t=" + id}
	s.fire(context.Background(), a)
	srv.Close()
	s.fire(context.Background(), a)
	out := buf.String()
	if !strings.Contains(out, "webhook fired") || !strings.Contains(out, "webhook fire failed") {
		t.Fatalf("want one success and one failure, got:\n%s", out)
	}
	if strings.Contains(out, id) || !strings.Contains(out, srv.URL) {
		t.Fatalf("log = %s", out)
	}
}
