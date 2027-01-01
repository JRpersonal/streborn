package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// heldRelease puts a gate in front of the release server: a check hangs until
// open is called. asked counts the checks that reached it; fail makes the
// first n of them fail.
func heldRelease(t *testing.T, base string, fail int32) (open func(), asked *int32) {
	t.Helper()
	gate := make(chan struct{})
	asked = new(int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest/download/update.json" {
			n := atomic.AddInt32(asked, 1)
			<-gate
			if n <= fail {
				http.Error(w, "gone", http.StatusGone)
				return
			}
		}
		http.Redirect(w, r, base+r.URL.Path[1:], http.StatusFound)
	}))
	var src selfUpdateSource
	b, _ := os.ReadFile(selfUpdateSourcePath)
	_ = json.Unmarshal(b, &src)
	src.Base = srv.URL + "/"
	b, _ = json.Marshal(src)
	if err := os.WriteFile(selfUpdateSourcePath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	opened := false
	open = func() {
		if !opened {
			opened = true
			close(gate)
		}
	}
	t.Cleanup(func() { open(); srv.Close() })
	return open, asked
}

func waitAsked(t *testing.T, asked *int32, n int32) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); atomic.LoadInt32(asked) < n; time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("%d checks reached the release, want %d", atomic.LoadInt32(asked), n)
		}
	}
}

func checkFixture(t *testing.T) (*Server, string) {
	t.Helper()
	origVer := agentVersion
	t.Cleanup(func() { agentVersion = origVer })
	SetAgentVersion("v1.0.12")
	return selfUpdateFixture(t, "v1.0.13", []byte("agent-binary"), []byte("engine-binary"), nil)
}

type checkAnswer struct {
	ran bool
	err error
}

func startCheck(s *Server, ctx context.Context, quiet bool) chan checkAnswer {
	c := make(chan checkAnswer, 1)
	go func() {
		ran, err := s.sharedCheck(ctx, quiet)
		c <- checkAnswer{ran, err}
	}()
	return c
}

// An install the owner taps while a phone looks for a new version by itself is
// taken, and the card never shows that check (#2796).
func TestAQuietCheckNeitherBlocksAnInstallNorShows(t *testing.T) {
	s, base := checkFixture(t)
	open, asked := heldRelease(t, base, 0)
	c := startCheck(s, context.Background(), true)
	waitAsked(t, asked, 1)
	if st := s.selfUpdateStatus(); st.State != "idle" {
		t.Fatalf("the quiet check shows: %+v", st)
	}
	if !s.selfUpd.claim() {
		t.Fatal("an install was refused because of a check")
	}
	if ran, _ := s.sharedCheck(context.Background(), true); ran {
		t.Fatal("a check started beside an install")
	}
	s.selfUpd.set("downloading", "agent")
	open()
	if a := <-c; !a.ran || a.err != nil {
		t.Fatalf("quiet check: %+v", a)
	}
	if st := s.selfUpdateStatus(); st.State != "downloading" || st.Latest != "v1.0.13" {
		t.Fatalf("after the check: %+v", st)
	}
}

// A second check takes the result of the running one, also when the phone that
// started it is gone.
func TestASecondCheckJoinsTheFirst(t *testing.T) {
	s, base := checkFixture(t)
	s.selfUpd.set("failed", "")
	open, asked := heldRelease(t, base, 0)
	ctx, leave := context.WithCancel(context.Background())
	first := startCheck(s, ctx, true)
	waitAsked(t, asked, 1)
	second := startCheck(s, context.Background(), false)
	leave()
	time.Sleep(20 * time.Millisecond)
	open()
	for _, c := range []chan checkAnswer{first, second} {
		if a := <-c; !a.ran || a.err != nil {
			t.Fatalf("check: %+v", a)
		}
	}
	if n := atomic.LoadInt32(asked); n != 1 {
		t.Fatalf("%d checks went out, want one", n)
	}
	if st := s.selfUpdateStatus(); st.State != "idle" || !st.Available {
		t.Fatalf("status %+v", st)
	}
}

// A quiet check that fails says so to the page that ran it and to nobody else;
// somebody who asked meanwhile gets a check of their own.
func TestAFailedQuietCheckStaysQuiet(t *testing.T) {
	s, base := checkFixture(t)
	open, _ := heldRelease(t, base, 1)
	open()
	rec := postSelfUpdate(t, s, `{"action":"check","quiet":true}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code %d", rec.Code)
	}
	if st := s.selfUpdateStatus(); st.State != "idle" || st.Error != "" {
		t.Fatalf("the failure shows: %+v", st)
	}

	s, base = checkFixture(t)
	open, asked := heldRelease(t, base, 1)
	quiet := startCheck(s, context.Background(), true)
	waitAsked(t, asked, 1)
	loud := startCheck(s, context.Background(), false)
	time.Sleep(20 * time.Millisecond)
	open()
	if a := <-quiet; a.err == nil {
		t.Fatal("the quiet check did not fail")
	}
	if a := <-loud; !a.ran || a.err != nil {
		t.Fatalf("the check somebody asked for: %+v", a)
	}
	if st := s.selfUpdateStatus(); st.State != "idle" || st.Latest != "v1.0.13" {
		t.Fatalf("status %+v", st)
	}
}
