package spotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Discussion #1587: another account connected in the Spotify app, and the
// speaker filed its login only at the loop's next 15 s look, so the Music
// services page kept naming the old account.
func TestAcceptedLoginIsCapturedAtOnce(t *testing.T) {
	old := captureQuickWait
	captureQuickWait = 10 * time.Millisecond
	t.Cleanup(func() { captureQuickWait = old })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"username":"bob","product_type":"premium"}`))
	}))
	t.Cleanup(srv.Close)

	m := usableCredManager(t)
	m.apiAddr = strings.TrimPrefix(srv.URL, "http://")
	state := `{"device_id":"dev","credentials":{"username":"bob","data":"Ym9iLXRva2Vu"}}`
	if err := os.MkdirAll(m.configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.configDir, "state.json"), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.captureLoop(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	start := time.Now()
	m.noteTapLoginLine(acceptedLine, start)
	copied := filepath.Join(m.credStore, "bob.json")
	for {
		if _, err := os.Stat(copied); err == nil {
			return
		}
		// Below the ticker's 15 s, or the ticker would pass this test.
		if time.Since(start) > 12*time.Second {
			t.Fatal("the accepted login was not stored before the regular look")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
