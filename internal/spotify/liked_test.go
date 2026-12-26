package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// likedEngine stands in for go-librespot's local API: /status names the
// loaded song, POST /library/liked answers as scripted.
type likedEngine struct {
	mu     sync.Mutex
	status string
	// answer writes the engine's reply to POST /library/liked.
	answer func(w http.ResponseWriter)
	posts  []string
	// liked is the answer to GET /library/liked, "" for a build without it.
	liked string
	gets  int
	other []string
}

func newLikedEngine(t *testing.T, status string, answer func(w http.ResponseWriter)) (*Manager, *likedEngine) {
	t.Helper()
	e := &likedEngine{status: status, answer: answer}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/status":
			_, _ = w.Write([]byte(e.status))
		case r.Method == http.MethodPost && r.URL.Path == "/library/liked":
			b, _ := io.ReadAll(r.Body)
			e.posts = append(e.posts, string(b))
			if e.answer != nil {
				e.answer(w)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/library/liked" && e.liked != "":
			e.gets++
			_, _ = w.Write([]byte(e.liked))
		default:
			e.other = append(e.other, r.Method+" "+r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	m := New("", filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
	return m, e
}

func (e *likedEngine) setStatus(status string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.status = status
}

func (e *likedEngine) postCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.posts)
}

const likedStatusTrack = `{"username":"u","track":{"uri":"spotify:track:4uLU6hMCjMI75M1A2tKUQC","name":"A Song"}}`

func TestLikeCurrentTrackSavesTheLoadedSong(t *testing.T) {
	m, e := newLikedEngine(t, likedStatusTrack, nil)
	tr, err := m.LikeCurrentTrack(context.Background())
	if err != nil {
		t.Fatalf("like failed: %v", err)
	}
	if tr.URI != "spotify:track:4uLU6hMCjMI75M1A2tKUQC" || tr.Name != "A Song" || tr.Repeat {
		t.Fatalf("track = %+v", tr)
	}
	if e.postCount() != 1 {
		t.Fatalf("engine got %d writes, want 1", e.postCount())
	}
	var body struct {
		URIs  []string `json:"uris"`
		Liked *bool    `json:"liked"`
	}
	if err := json.Unmarshal([]byte(e.posts[0]), &body); err != nil {
		t.Fatalf("body %q: %v", e.posts[0], err)
	}
	// liked must be present and true: the engine reads a missing value as a
	// bad request and false as "remove".
	if len(body.URIs) != 1 || body.URIs[0] != tr.URI || body.Liked == nil || !*body.Liked {
		t.Fatalf("body = %s", e.posts[0])
	}
	if len(e.other) != 0 {
		t.Fatalf("unexpected engine calls: %v", e.other)
	}
}

// A second press on the same song writes nothing; another song writes again,
// and so does the same song once the window is over.
func TestLikeCurrentTrackWritesASongOnce(t *testing.T) {
	m, e := newLikedEngine(t, likedStatusTrack, nil)
	ctx := context.Background()
	if _, err := m.LikeCurrentTrack(ctx); err != nil {
		t.Fatal(err)
	}
	tr, err := m.LikeCurrentTrack(ctx)
	if err != nil || !tr.Repeat {
		t.Fatalf("second press: track=%+v err=%v, want a repeat", tr, err)
	}
	if e.postCount() != 1 {
		t.Fatalf("the same song was written %d times", e.postCount())
	}

	e.mu.Lock()
	e.status = `{"track":{"uri":"spotify:track:1301WleyT98MSxVHPZCA6M","name":"Another"}}`
	e.mu.Unlock()
	if tr, err := m.LikeCurrentTrack(ctx); err != nil || tr.Repeat {
		t.Fatalf("next song: track=%+v err=%v", tr, err)
	}
	if e.postCount() != 2 {
		t.Fatalf("writes = %d, want 2", e.postCount())
	}

	m.mu.Lock()
	m.likedAt = time.Now().Add(-likeRepeatWindow - time.Second)
	m.mu.Unlock()
	if tr, err := m.LikeCurrentTrack(ctx); err != nil || tr.Repeat {
		t.Fatalf("after the window: track=%+v err=%v", tr, err)
	}
	if e.postCount() != 3 {
		t.Fatalf("writes = %d, want 3", e.postCount())
	}
}

// A failed write is not remembered: the next press tries again.
func TestLikeCurrentTrackRetriesAfterAFailure(t *testing.T) {
	fail := true
	m, e := newLikedEngine(t, likedStatusTrack, nil)
	e.answer = func(w http.ResponseWriter) {
		if fail {
			w.WriteHeader(http.StatusBadGateway)
		}
	}
	if _, err := m.LikeCurrentTrack(context.Background()); !errors.Is(err, ErrLikeFailed) {
		t.Fatalf("err = %v, want ErrLikeFailed", err)
	}
	e.mu.Lock()
	fail = false
	e.mu.Unlock()
	if tr, err := m.LikeCurrentTrack(context.Background()); err != nil || tr.Repeat {
		t.Fatalf("retry: track=%+v err=%v", tr, err)
	}
	if e.postCount() != 2 {
		t.Fatalf("writes = %d, want 2", e.postCount())
	}
}

func TestLikeCurrentTrackEngineAnswers(t *testing.T) {
	status := func(code int) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(code) }
	}
	for _, tc := range []struct {
		name   string
		answer func(w http.ResponseWriter)
		want   error
		reason string
	}{
		{"no session", status(http.StatusNoContent), ErrLikeNoSession, "no-session"},
		{"bad request", status(http.StatusBadRequest), ErrLikeRejected, "rejected-400"},
		{"unauthorized", status(http.StatusUnauthorized), ErrLikeUnauthorized, "unauthorized-401"},
		{"forbidden", status(http.StatusForbidden), ErrLikeForbidden, "forbidden-403"},
		{"rate limited", status(http.StatusTooManyRequests), ErrLikeRateLimited, "rate-limited-429"},
		{"spotify fault", status(http.StatusBadGateway), ErrLikeFailed, "failed"},
		{"daemon fault", status(http.StatusInternalServerError), ErrLikeFailed, "failed"},
		// The daemon passes Spotify's 404 on without a body: not "too old".
		{"spotify not found", status(http.StatusNotFound), ErrLikeFailed, "failed"},
		// An engine build without the route: net/http's own 404 and 405.
		{"route unknown", func(w http.ResponseWriter) {
			http.Error(w, "404 page not found", http.StatusNotFound)
		}, ErrLikeUnsupported, "engine-too-old"},
		{"method unknown", func(w http.ResponseWriter) {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}, ErrLikeUnsupported, "engine-too-old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, e := newLikedEngine(t, likedStatusTrack, tc.answer)
			tr, err := m.LikeCurrentTrack(context.Background())
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got := LikeFailureReason(err); got != tc.reason {
				t.Fatalf("reason = %q, want %q", got, tc.reason)
			}
			if tr.URI == "" {
				t.Fatal("the failed like does not name its song")
			}
			if e.postCount() != 1 {
				t.Fatalf("writes = %d, want 1", e.postCount())
			}
		})
	}
}

// Nothing is written when there is no song to save.
func TestLikeCurrentTrackWithoutASong(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		want         error
		reason       string
	}{
		{"nothing loaded", `{"username":"u","track":null}`, ErrLikeNoTrack, "no-track"},
		{"empty uri", `{"track":{"uri":"","name":""}}`, ErrLikeNoTrack, "no-track"},
		{"podcast episode", `{"track":{"uri":"spotify:episode:512ojhOuo1ktJprKbVcKyQ","name":"An Episode"}}`, ErrLikeNotATrack, "not-a-song"},
		{"local file", `{"track":{"uri":"spotify:local:a:b:c:123","name":"Local"}}`, ErrLikeNotATrack, "not-a-song"},
		{"unreadable status", `not json`, ErrLikeFailed, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, e := newLikedEngine(t, tc.status, nil)
			_, err := m.LikeCurrentTrack(context.Background())
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got := LikeFailureReason(err); got != tc.reason {
				t.Fatalf("reason = %q, want %q", got, tc.reason)
			}
			if e.postCount() != 0 {
				t.Fatalf("the engine got %d writes for %s", e.postCount(), tc.name)
			}
		})
	}
}

// An engine that is gone is an error, not a panic, and so is a nil Manager.
func TestLikeCurrentTrackWithoutAnEngine(t *testing.T) {
	var none *Manager
	if _, err := none.LikeCurrentTrack(context.Background()); !errors.Is(err, ErrLikeNoSession) {
		t.Fatalf("nil manager: err = %v", err)
	}
	m, _ := newLikedEngine(t, likedStatusTrack, nil)
	m.apiAddr = "127.0.0.1:1" // nothing listens
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := m.LikeCurrentTrack(ctx); !errors.Is(err, ErrLikeFailed) {
		t.Fatalf("unreachable engine: err = %v", err)
	}
}

func TestIsTrackURI(t *testing.T) {
	for uri, want := range map[string]bool{
		"spotify:track:4uLU6hMCjMI75M1A2tKUQC":   true,
		"spotify:track:":                         false,
		"spotify:episode:512ojhOuo1ktJprKbVcKyQ": false,
		"spotify:track:abc:def":                  false,
		"spotify:album:4uLU6hMCjMI75M1A2tKUQC":   false,
		"":                                       false,
	} {
		if got := isTrackURI(uri); got != want {
			t.Errorf("isTrackURI(%q) = %v, want %v", uri, got, want)
		}
	}
}

// likedValues decodes the liked flag of every write the engine got, in order.
func (e *likedEngine) likedValues(t *testing.T) []bool {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]bool, 0, len(e.posts))
	for _, p := range e.posts {
		var body struct {
			URIs  []string `json:"uris"`
			Liked *bool    `json:"liked"`
		}
		if err := json.Unmarshal([]byte(p), &body); err != nil || body.Liked == nil || len(body.URIs) != 1 {
			t.Fatalf("write %q is not a one-song liked request (%v)", p, err)
		}
		out = append(out, *body.Liked)
	}
	return out
}

func TestUnlikeCurrentTrackRemovesTheLoadedSong(t *testing.T) {
	m, e := newLikedEngine(t, likedStatusTrack, nil)
	tr, err := m.UnlikeCurrentTrack(context.Background())
	if err != nil {
		t.Fatalf("removal failed: %v", err)
	}
	if tr.URI != "spotify:track:4uLU6hMCjMI75M1A2tKUQC" || tr.Name != "A Song" || tr.Repeat {
		t.Fatalf("track = %+v", tr)
	}
	// liked must be present and false: a missing value is a bad request.
	if got := e.likedValues(t); len(got) != 1 || got[0] {
		t.Fatalf("writes = %v, want one liked=false", got)
	}
	if !strings.Contains(e.posts[0], `"liked":false`) {
		t.Fatalf("body %s does not carry liked=false", e.posts[0])
	}
}

// The last press wins: inside the repeat window a removal after a save is
// written, and so is a save after a removal. Only the same action twice in a
// row is answered from memory.
func TestLikeAndUnlikeDoNotSwallowEachOther(t *testing.T) {
	m, e := newLikedEngine(t, likedStatusTrack, nil)
	ctx := context.Background()
	step := func(what string, f func(context.Context) (LikedTrack, error), wantRepeat bool) {
		t.Helper()
		tr, err := f(ctx)
		if err != nil || tr.Repeat != wantRepeat {
			t.Fatalf("%s: track=%+v err=%v, want repeat=%v", what, tr, err, wantRepeat)
		}
	}
	step("up", m.LikeCurrentTrack, false)
	step("down right after up", m.UnlikeCurrentTrack, false)
	step("down again", m.UnlikeCurrentTrack, true)
	step("up right after down", m.LikeCurrentTrack, false)
	step("up again", m.LikeCurrentTrack, true)
	step("down once more", m.UnlikeCurrentTrack, false)
	want := []bool{true, false, true, false}
	got := e.likedValues(t)
	if len(got) != len(want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("writes = %v, want %v", got, want)
		}
	}
}

// A removal maps the engine's answers like a save does, writes nothing for a
// podcast episode, and a failed removal is not remembered.
func TestUnlikeCurrentTrackFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   int
		want   error
		reason string
	}{
		{"no session", http.StatusNoContent, ErrLikeNoSession, "no-session"},
		{"unauthorized", http.StatusUnauthorized, ErrLikeUnauthorized, "unauthorized-401"},
		{"forbidden", http.StatusForbidden, ErrLikeForbidden, "forbidden-403"},
		{"rate limited", http.StatusTooManyRequests, ErrLikeRateLimited, "rate-limited-429"},
		{"fault", http.StatusInternalServerError, ErrLikeFailed, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, e := newLikedEngine(t, likedStatusTrack, func(w http.ResponseWriter) { w.WriteHeader(tc.code) })
			_, err := m.UnlikeCurrentTrack(context.Background())
			if !errors.Is(err, tc.want) || LikeFailureReason(err) != tc.reason {
				t.Fatalf("err = %v (%s), want %v (%s)", err, LikeFailureReason(err), tc.want, tc.reason)
			}
			// Not remembered: the next press writes again.
			_, _ = m.UnlikeCurrentTrack(context.Background())
			if e.postCount() != 2 {
				t.Fatalf("writes = %d, want 2", e.postCount())
			}
		})
	}
	m, e := newLikedEngine(t, `{"track":{"uri":"spotify:episode:512ojhOuo1ktJprKbVcKyQ","name":"An Episode"}}`, nil)
	if _, err := m.UnlikeCurrentTrack(context.Background()); !errors.Is(err, ErrLikeNotATrack) {
		t.Fatalf("episode: err = %v", err)
	}
	if e.postCount() != 0 {
		t.Fatal("a removal was written for a podcast episode")
	}
}

// likedInfo is the liked field of /spotify/info: "true", "false" or "" when
// it is absent.
func likedInfo(t *testing.T, m *Manager) string {
	t.Helper()
	w := httptest.NewRecorder()
	m.ServeInfo(w, httptest.NewRequest(http.MethodGet, "/spotify/info", nil))
	var out map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return string(out["liked"])
}

func TestCurrentTrackLikedAsksOnceAndInfoRepeatsIt(t *testing.T) {
	m, e := newLikedEngine(t, likedStatusTrack, nil)
	if got := likedInfo(t, m); got != "" {
		t.Fatalf("liked = %q before anything is known", got)
	}
	const uri = "spotify:track:4uLU6hMCjMI75M1A2tKUQC"
	e.liked = `{"items":[{"uri":"` + uri + `","liked":true}]}`
	tr, liked, err := m.CurrentTrackLiked(context.Background())
	if err != nil || !liked || tr.URI != uri {
		t.Fatalf("got %+v %v %v", tr, liked, err)
	}
	if got := likedInfo(t, m); got != "true" {
		t.Fatalf("liked = %q after the read", got)
	}
	// A removal is known at once, and a read right after it does not bring
	// back what the collection service may still answer.
	if _, err := m.UnlikeCurrentTrack(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, liked, err := m.CurrentTrackLiked(context.Background()); err != nil || liked {
		t.Fatalf("after the removal: %v %v", liked, err)
	}
	if e.gets != 1 {
		t.Fatalf("Spotify asked %d times, want 1", e.gets)
	}
	if got := likedInfo(t, m); got != "false" {
		t.Fatalf("liked = %q after the removal", got)
	}
	// Another song, and another account on the same song, are not known.
	e.setStatus(`{"username":"u","track":{"uri":"spotify:track:1111111111111111111111","name":"B"}}`)
	if got := likedInfo(t, m); got != "" {
		t.Fatalf("liked = %q for another song", got)
	}
	e.setStatus(strings.Replace(likedStatusTrack, `"u"`, `"v"`, 1))
	if got := likedInfo(t, m); got != "" {
		t.Fatalf("liked = %q for another account", got)
	}
}

func TestCurrentTrackLikedNeverGuesses(t *testing.T) {
	m, e := newLikedEngine(t, likedStatusTrack, nil)
	for _, answer := range []string{"", `{}`, `{"items":[{"uri":"spotify:track:other","liked":true}]}`, `{"items":[{"uri":"spotify:track:4uLU6hMCjMI75M1A2tKUQC"}]}`} {
		e.liked = answer // "": a build without the route
		_, _, err := m.CurrentTrackLiked(context.Background())
		if err == nil {
			t.Fatalf("answer %q read as a state", answer)
		}
		if answer == "" && !errors.Is(err, ErrLikeUnsupported) {
			t.Fatalf("an engine without the route: %v", err)
		}
	}
	if got := likedInfo(t, m); got != "" {
		t.Fatalf("liked = %q after failed reads", got)
	}
}
