package webui

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// A speaker with tone controls behind PUT /api/box/bass: the answer names the
// level that was sent, and a refusal is a 502.
func TestBoxBassAnswersTheLevelSent(t *testing.T) {
	var refuse atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && refuse.Load() {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/capabilities":
			_, _ = io.WriteString(w, `<capabilities><capability name="audioproducttonecontrols" /></capabilities>`)
		case "/audioproducttonecontrols":
			_, _ = io.WriteString(w, `<audioproducttonecontrols><bass value="0" minValue="-100" maxValue="100" step="25" /></audioproducttonecontrols>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	const host = "bass-answer-box"
	prev := levelsClient
	levelsClient = func(string) *boxapi.Client {
		return &boxapi.Client{Host: host, HTTP: &http.Client{Timeout: 2 * time.Second, Transport: &levelRewrite{to: u}}}
	}
	defer func() { levelsClient = prev }()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: host}
	s.bassLog.settle = time.Hour
	defer func() { s.bassLog.timer.Stop() }()
	if _, err := levelsClient(host).GetBass(context.Background()); err != nil {
		t.Fatal(err)
	}
	w := putTo(s.handleBoxBass, "/api/box/bass", `{"value":30}`)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"value":25}` {
		t.Errorf("PUT 30: %d %s, want 200 with 25", w.Code, w.Body.String())
	}
	refuse.Store(true)
	if w := putTo(s.handleBoxBass, "/api/box/bass", `{"value":50}`); w.Code != http.StatusBadGateway {
		t.Errorf("a refused level: %d, want 502", w.Code)
	}
}

// A drag is one line, with the last level; one with a refusal in it is one
// Warn. Neither carries an empty error.
func TestBassWritesAreLoggedOncePerRun(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	s := &Server{logger: slog.New(slog.NewTextHandler(&logs, nil))}
	s.bassLog.settle = time.Hour // the test ends the run itself
	for _, v := range []int{10, 20, 30} {
		s.noteBassWrite(v, v/25*25, nil)
	}
	s.bassLog.timer.Stop()
	if logs.Len() != 0 {
		t.Errorf("logged during the drag: %s", logs.String())
	}
	s.logBassWrites()
	got := logs.String()
	if strings.Count(got, "\n") != 1 || !strings.Contains(got, "level=INFO") ||
		!strings.Contains(got, "asked=30 sent=25 writes=3") || strings.Contains(got, "err=") {
		t.Errorf("a drag logged %q", got)
	}

	logs.Reset()
	s.noteBassWrite(50, 50, io.ErrUnexpectedEOF)
	s.noteBassWrite(70, 75, io.ErrUnexpectedEOF)
	s.noteBassWrite(100, 100, nil) // taken: the line must not name it
	s.bassLog.timer.Stop()
	s.logBassWrites()
	got = logs.String()
	if strings.Count(got, "\n") != 1 || !strings.Contains(got, "level=WARN") || !strings.Contains(got, "asked=70 sent=75 writes=3 failed=2") {
		t.Errorf("a refused run logged %q", got)
	}
}

// The line comes by itself once the slider rests.
func TestBassLogFiresAfterTheSettle(t *testing.T) {
	t.Parallel()
	lines := make(chan string, 4)
	s := &Server{logger: slog.New(slog.NewTextHandler(lineWriter(lines), nil))}
	s.bassLog.settle = 20 * time.Millisecond
	s.noteBassWrite(5, 5, nil)
	select {
	case l := <-lines:
		if !strings.Contains(l, "sent=5") {
			t.Errorf("logged %q", l)
		}
	case <-time.After(30 * time.Second):
		t.Error("nothing was logged")
	}
}

type lineWriter chan string

func (w lineWriter) Write(p []byte) (int, error) { w <- string(p); return len(p), nil }
