package webui

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/upnp"
)

// Field diagnostic, ST20, v1.15.0: a jump inside a song from a media server
// that could not follow it made the speaker drop the song, and the queue
// played the next one. These tests pin the repair and the memory of that
// server.

func TestMediaHostKey(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"http://192.0.2.10:55555/content/01.mp3": "192.0.2.10:55555",
		"HTTP://Media.Example:8200/a.flac":       "media.example:8200",
		" http://192.0.2.10/a.mp3 ":              "192.0.2.10",
		"/content/01.mp3":                        "",
		"":                                       "",
		"http://[2001:db8::1]:8200/a.mp3?x=1#frag": "[2001:db8::1]:8200",
	} {
		if got := mediaHostKey(in); got != want {
			t.Errorf("mediaHostKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnseekableHostsRemembersTheServerNotTheFile(t *testing.T) {
	t.Parallel()
	var u unseekableHosts
	if u.has("http://192.0.2.10:55555/content/01.mp3") {
		t.Fatal("an empty set knows a server")
	}
	host, added := u.mark("http://192.0.2.10:55555/content/01.mp3")
	if host != "192.0.2.10:55555" || !added {
		t.Fatalf("mark = %q %v, want the server, newly added", host, added)
	}
	if _, added := u.mark("http://192.0.2.10:55555/content/02.mp3"); added {
		t.Fatal("a second file of the same server was added again")
	}
	if !u.has("http://192.0.2.10:55555/content/07.mp3") {
		t.Fatal("another file of the same server is not known as unseekable")
	}
	if u.has("http://192.0.2.10:8200/content/01.mp3") || u.has("http://192.0.2.11:55555/content/01.mp3") {
		t.Fatal("another server (other port or other address) is known as unseekable")
	}
	if _, added := u.mark("not a url"); added {
		t.Fatal("a URL without a server was remembered")
	}
}

func TestUnseekableHostsIsBounded(t *testing.T) {
	t.Parallel()
	var u unseekableHosts
	for i := 0; i < unseekableHostsKeep+10; i++ {
		u.mark("http://192.0.2.1:" + strconv.Itoa(10000+i) + "/a.mp3")
	}
	u.mu.Lock()
	n := len(u.hosts)
	u.mu.Unlock()
	if n != unseekableHostsKeep {
		t.Fatalf("%d servers kept, want the cap %d", n, unseekableHostsKeep)
	}
	if !u.has("http://192.0.2.1:" + strconv.Itoa(10000+unseekableHostsKeep+9) + "/a.mp3") {
		t.Fatal("the newest server was dropped")
	}
}

func TestSeekDropApplies(t *testing.T) {
	t.Parallel()
	now := time.Now()
	if seekDropApplies(seekDrop{}, now) {
		t.Fatal("no jump at all was blamed for a drop")
	}
	if !seekDropApplies(seekDrop{at: now.Add(-4 * time.Second)}, now) {
		t.Fatal("a drop 4 s after a jump was not blamed on it")
	}
	if seekDropApplies(seekDrop{at: now.Add(-seekDropWindow - time.Second)}, now) {
		t.Fatal("a drop long after a jump was blamed on it")
	}
}

// Once a server failed a jump, its tracks are not seekable: the bar is not
// offered, a jump is refused without touching the speaker, and the server's
// files no longer go out with the byte-range claim.
func TestAServerThatFailedAJumpIsNotSeekable(t *testing.T) {
	t.Parallel()
	s, box := newPausedFileServer(t, "PLAYING")
	armTestFile(s)
	if !s.positionSeekable(240 * time.Second) {
		t.Fatal("the file is not seekable before its server failed a jump")
	}
	s.seekBlocked.mark(testFileURL)
	if s.positionSeekable(240 * time.Second) {
		t.Fatal("GET /api/position still offers the bar for a server that failed a jump")
	}
	code, out := postSeek(t, s, `{"positionSec":30}`)
	if code != http.StatusConflict || out["reason"] != "not-seekable" {
		t.Fatalf("seek answered %d %v, want 409 not-seekable", code, out)
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "media server") {
		t.Fatalf("the refusal %q does not say the media server cannot jump", msg)
	}
	if got := seekCommands(box); got != "" {
		t.Fatalf("the speaker was sent %s", got)
	}

	// The same in a folder.
	q, qbox := newPausedFileServer(t, "PLAYING")
	q.queue.load([]queueItem{{URL: "http://192.0.2.10:55555/content/01.mp3", Title: "One", Mime: "audio/mpeg", Duration: 240 * time.Second}}, 0, false, repeatOff)
	q.setQueueTiming(240 * time.Second)
	if _, why := q.currentSeekablePlay(); why != "" {
		t.Fatalf("the folder track is not seekable before its server failed: %s", why)
	}
	q.seekBlocked.mark("http://192.0.2.10:55555/content/09.mp3")
	if code, out := postSeek(t, q, `{"positionSec":30}`); code != http.StatusConflict || out["reason"] != "not-seekable" {
		t.Fatalf("folder seek answered %d %v, want 409 not-seekable", code, out)
	}
	if got := seekCommands(qbox); got != "" {
		t.Fatalf("the speaker was sent %s", got)
	}
	if !q.announceSeekable("http://192.0.2.11:55555/content/01.mp3") || q.announceSeekable("http://192.0.2.10:55555/x.mp3") {
		t.Fatal("announceSeekable does not follow the server")
	}
}

// The field case end to end. The listener jumps, the speaker drops the song
// (INVALID_SOURCE): the same song is handed over again, without the
// byte-range claim, and continued where it was before the jump. When the
// speaker drops it on that jump too, the song plays from its start. Only a
// drop after that is a dead track that moves the folder on.
func TestATrackDroppedOnAJumpIsPlayedAgainNotSkipped(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	sc := &seekScript{length: 4 * time.Minute}
	s, box := seekWatchServer(t, sc)
	// The media server answers: a drop is about the track, not a server gone.
	s.trackProbeFn = func(context.Context, string) (int, error) { return http.StatusPartialContent, nil }
	s.fileResumeTiming.seekDelay = 50 * time.Millisecond
	s.fileResumeTiming.seekRetry = 50 * time.Millisecond
	logs := &syncBuf{}
	s.logger = slog.New(slog.NewTextHandler(logs, nil))
	box.mu.Lock()
	box.rel = "0:00:42" // where the song is when the listener jumps
	box.mu.Unlock()
	const first, second = "http://192.0.2.10:55555/content/01.mp3", "http://192.0.2.10:55555/content/02.mp3"
	s.queue.load([]queueItem{
		{URL: first, Title: "01 First", Mime: "audio/mpeg", Duration: 4 * time.Minute},
		{URL: second, Title: "02 Second", Mime: "audio/mpeg", Duration: 4 * time.Minute},
	}, 0, false, repeatOff)
	var dropped atomic.Bool
	// The speaker drops the first song every time it is asked to play it
	// after the jump; the second plays.
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && s.queue.snapshot().Pos == 0 }
	sc.jump(0, 0)
	s.setQueueTiming(4 * time.Minute)
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)

	time.Sleep(600 * time.Millisecond) // a few polls: the song plays
	if code, out := postSeek(t, s, `{"positionSec":120}`); code != http.StatusOK {
		t.Fatalf("seek answered %d %v", code, out)
	}
	sc.jump(120*time.Second, 0)
	s.NoteBoxError("3102", "AUDIO_ERROR_DECODER", "")
	dropped.Store(true)

	uris := func() []string {
		box.mu.Lock()
		defer box.mu.Unlock()
		return append([]string(nil), box.setURIs...)
	}
	waitForTrackEnd(t, "the folder to move on after the ladder", func() bool {
		return len(uris()) >= 3 && s.queue.snapshot().Pos == 1
	})
	got := uris()
	if len(got) != 3 {
		t.Fatalf("%d tracks handed over, want 3 (the song again, the song from its start, then the next)", len(got))
	}
	for i, want := range []string{"01.mp3", "01.mp3", "02.mp3"} {
		if !strings.Contains(got[i], want) {
			t.Fatalf("hand-over %d is not %s: %.200s", i+1, want, got[i])
		}
		if strings.Contains(got[i], "DLNA.ORG_OP=01") {
			t.Fatalf("hand-over %d still claims byte ranges for a server that failed a jump", i+1)
		}
	}
	box.mu.Lock()
	seeks := append([]string(nil), box.seekTo...)
	box.mu.Unlock()
	if strings.Join(seeks, ",") != "0:02:00.000,0:00:42.000" {
		t.Fatalf("seeks = %v, want the listener's jump and then back to where the song was", seeks)
	}
	out := logs.String()
	for _, want := range []string{
		"seek: the speaker could not continue this track from the new position, playing it again from where it was",
		"host=192.0.2.10:55555",
		`boxError="3102 AUDIO_ERROR_DECODER"`,
		"from where it was either, playing it again from the start",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "the speaker dropped this track without playing it, skipping to the next"); n != 1 {
		t.Fatalf("the folder skipped %d times, want once (only after the ladder)", n)
	}
	if !s.seekBlocked.has(second) {
		t.Fatal("the server is not remembered as one that cannot jump")
	}
}

// A drop with no jump before it is still a dead track: the folder moves on at
// once, the song is not played again.
func TestATrackDroppedWithoutAJumpStillMovesOn(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	sc := &seekScript{length: 4 * time.Minute}
	s, box := seekWatchServer(t, sc)
	// The media server answers: a drop is about the track, not a server gone.
	s.trackProbeFn = func(context.Context, string) (int, error) { return http.StatusPartialContent, nil }
	s.queue.load([]queueItem{
		{URL: "http://192.0.2.10:55555/content/01.mp3", Title: "01 First", Mime: "audio/mpeg", Duration: 4 * time.Minute},
		{URL: "http://192.0.2.10:55555/content/02.mp3", Title: "02 Second", Mime: "audio/mpeg", Duration: 4 * time.Minute},
	}, 0, false, repeatOff)
	var dropped atomic.Bool
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && s.queue.snapshot().Pos == 0 }
	sc.jump(0, 0)
	s.setQueueTiming(4 * time.Minute)
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)
	time.Sleep(600 * time.Millisecond)
	dropped.Store(true)
	waitForTrackEnd(t, "the folder to move on", func() bool { return s.queue.snapshot().Pos == 1 })
	waitForTrackEnd(t, "the next track to be handed over", func() bool {
		box.mu.Lock()
		defer box.mu.Unlock()
		return len(box.setURIs) == 1
	})
	box.mu.Lock()
	defer box.mu.Unlock()
	if !strings.Contains(box.setURIs[0], "02.mp3") || len(box.seekTo) != 0 {
		t.Fatalf("handed over %v with seeks %v, want only the next song", box.setURIs, box.seekTo)
	}
	if s.seekBlocked.has("http://192.0.2.10:55555/x.mp3") {
		t.Fatal("a dead track without a jump marked its server as unable to jump")
	}
	if !strings.Contains(box.setURIs[0], "DLNA.ORG_OP=01") {
		t.Fatal("a server that never failed a jump lost the byte-range claim")
	}
}

// Field diagnostic, ST20, v1.17.2: the same server, but one concert file played
// on its own, without a folder. The listener jumped from 0:29 to 8:40, the
// speaker dropped the file, and the lone file's end watch ended: silence, the
// title frozen on the display, and Play started the concert over. The lone
// file now gets the folder's ladder: again where it was, then from its start,
// and only a drop after that ends the watch.
func TestALoneFileDroppedOnAJumpIsPlayedAgainWhereItWas(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	sc := &seekScript{length: 4 * time.Minute}
	s, box := seekWatchServer(t, sc)
	s.fileResumeTiming.seekDelay = 50 * time.Millisecond
	s.fileResumeTiming.seekRetry = 50 * time.Millisecond
	logs := &syncBuf{}
	s.logger = slog.New(slog.NewTextHandler(logs, nil))
	box.mu.Lock()
	box.rel = "0:00:42" // where the file is when the listener jumps
	box.mu.Unlock()
	const fileURL = "http://192.0.2.10:55555/content/03.mp3"
	tr := singleTrack{boxURL: fileURL, title: "Concert", mime: "audio/mpeg",
		meta: upnp.TrackMeta{Duration: 4 * time.Minute, Seekable: true}, dur: 4 * time.Minute}
	gen := s.setLastPlay(fileURL, "Concert", "", "audio/mpeg")
	var dropped atomic.Bool
	s.nowPlayingTornDownFn = dropped.Load
	sc.jump(0, 0)
	s.armSingleTrackEnd(tr, gen)

	time.Sleep(600 * time.Millisecond) // a few polls: the file plays
	if code, out := postSeek(t, s, `{"positionSec":120}`); code != http.StatusOK {
		t.Fatalf("seek answered %d %v", code, out)
	}
	sc.jump(120*time.Second, 0)
	s.NoteBoxError("3102", "AUDIO_ERROR_DECODER", "")
	dropped.Store(true)

	waitForTrackEnd(t, "the watch to end after the ladder", func() bool {
		return strings.Contains(logs.String(), "single track: the speaker dropped the track while it played, ending the watch")
	})
	box.mu.Lock()
	uris := append([]string(nil), box.setURIs...)
	seeks := append([]string(nil), box.seekTo...)
	box.mu.Unlock()
	if len(uris) != 2 {
		t.Fatalf("%d hand-overs, want 2 (the file where it was, then from its start): %v", len(uris), uris)
	}
	for i, u := range uris {
		if !strings.Contains(u, "03.mp3") {
			t.Fatalf("hand-over %d is not the same file: %.200s", i+1, u)
		}
		if strings.Contains(u, "DLNA.ORG_OP=01") {
			t.Fatalf("hand-over %d still claims byte ranges for a server that failed a jump", i+1)
		}
	}
	if strings.Join(seeks, ",") != "0:02:00.000,0:00:42.000" {
		t.Fatalf("seeks = %v, want the listener's jump and then back to where the file was", seeks)
	}
	out := logs.String()
	for _, want := range []string{
		"seek: the speaker could not continue this track from the new position, playing it again from where it was",
		"host=192.0.2.10:55555",
		`boxError="3102 AUDIO_ERROR_DECODER"`,
		"seek: the track continues where it was before the jump",
		"from where it was either, playing it again from the start",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log lacks %q:\n%s", want, out)
		}
	}
	if !s.seekBlocked.has(fileURL) {
		t.Fatal("the server is not remembered as one that cannot jump")
	}
	if code, res := postSeek(t, s, `{"positionSec":30}`); code != http.StatusConflict {
		t.Fatalf("a second jump on that server answered %d %v, want it refused", code, res)
	}
}
