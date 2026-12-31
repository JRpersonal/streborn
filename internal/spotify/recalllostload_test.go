package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/JRpersonal/streborn/internal/recallintent"
)

// lostLoadEngine is the Portable's engine of 2026-12-31: the first play is
// accepted, its load is still running when Spotify moves the session away, and
// the engine drops the load, has no session while it signs in again, and then
// holds nothing. A second play loads and plays.
type lostLoadEngine struct {
	mu       sync.Mutex
	m        *Manager
	to       string           // where the session goes, "<unknown>" when empty
	cluster  string           // /connect/devices once signed in
	signIn   time.Duration    // how long the engine has no session after the transfer
	noReady  bool             // an engine without playback_ready
	login    time.Duration    // when /status names the user again, before the cluster is there
	survives bool             // the load outlasts the transfer
	user     func() string    // who is logged in, "u" when nil
	refuse   func(n int) bool // runs in play n, true refuses it
	bodies   []map[string]any
	playedAt []time.Time
	movedAt  time.Time
	named    bool
	track    string
	paused   bool
	loading  bool
	away     bool
}

func (e *lostLoadEngine) line(s string) { e.m.noteLibrespotLine(`level=info msg="` + s + `"`) }

func (e *lostLoadEngine) commit() {
	e.mu.Lock()
	e.track, e.loading = "Song", false
	e.mu.Unlock()
	e.line(`loaded track \"Song\" (paused: true, position: 0ms, duration: 200000ms, prefetched: false)`)
}

func (e *lostLoadEngine) moveAway() {
	time.Sleep(50 * time.Millisecond)
	to := e.to
	if to == "" {
		to = "<unknown>"
	}
	e.mu.Lock()
	e.movedAt = time.Now()
	if !e.survives {
		e.loading, e.away = false, true
	}
	e.mu.Unlock()
	e.line("playback was transferred to " + to)
	if e.login > 0 {
		time.AfterFunc(e.login, func() {
			e.mu.Lock()
			e.named = true
			e.mu.Unlock()
		})
	}
	time.Sleep(e.signIn)
	if e.survives {
		e.commit()
		return
	}
	e.mu.Lock()
	e.away = false
	e.mu.Unlock()
	if !e.noReady {
		e.m.noteEngineReady()
	}
}

func (e *lostLoadEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.away && (!e.named || r.URL.Path != "/status") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch r.URL.Path {
	case "/status":
		user := "u"
		if e.user != nil {
			user = e.user()
		}
		st := map[string]any{"username": user, "paused": e.paused, "buffering": e.loading, "shuffle_context": false, "track": nil}
		if e.track != "" {
			st["track"] = map[string]string{"uri": "spotify:track:" + e.track, "name": e.track}
		}
		_ = json.NewEncoder(w).Encode(st)
		return
	case "/connect/devices":
		_, _ = w.Write([]byte(e.cluster))
		return
	case "/player/play":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		e.bodies = append(e.bodies, body)
		e.playedAt = append(e.playedAt, time.Now())
		if e.refuse != nil && e.refuse(len(e.bodies)) {
			http.Error(w, "", http.StatusInternalServerError)
			return
		}
		e.loading, e.paused = true, true
		if len(e.bodies) == 1 {
			go e.moveAway()
		} else {
			time.AfterFunc(50*time.Millisecond, e.commit)
		}
	case "/player/pause":
		e.paused = true
	case "/player/resume":
		e.paused = false
	}
	w.WriteHeader(http.StatusOK)
}

func (e *lostLoadEngine) state() (plays int, playing bool, sinceMove time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if n := len(e.playedAt); n > 1 {
		sinceMove = e.playedAt[1].Sub(e.movedAt)
	}
	return len(e.bodies), e.track != "" && !e.paused, sinceMove
}

func startLostLoad(t *testing.T, e *lostLoadEngine) *syncBuf {
	t.Helper()
	fastConfirm(t)
	m := newTestManagerAt(t, newLocalServer(t, e))
	logBuf := &syncBuf{}
	m.logger = slog.New(slog.NewTextHandler(logBuf, nil))
	m.noteEngineAccount("u")
	noTransferHook(t, m)
	e.m = m
	return logBuf
}

const lostLoadResume = "spotify:track:3j7BhP71ROCpc9R3w9P9UE"

// The key press of 2026-12-31. The take-back must not wait out the waits for a
// load that is gone (13 s), nor the rest of the settle once the engine is
// ready, it starts on the key's resume point, and the caller gets the start
// back when the music is there.
func TestRecallTakesALostLoadBackAtOnce(t *testing.T) {
	e := &lostLoadEngine{cluster: nothingPlays, signIn: 300 * time.Millisecond}
	logBuf := startLostLoad(t, e)
	if err := e.m.Play(context.Background(), publicList, PlayOptions{startTrack: lostLoadResume}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	plays, playing, since := e.state()
	if plays != 2 || !playing {
		t.Fatalf("plays=%d playing=%v when Play returned, want the recall repeated and playing\n%s", plays, playing, logBuf)
	}
	if since > 2*time.Second {
		t.Fatalf("taken back %v after the transfer\n%s", since, logBuf)
	}
	if e.bodies[1]["skip_to_uri"] != lostLoadResume {
		t.Fatalf("repeat = %v, want it on the song the lost load was for", e.bodies[1])
	}
}

// The other device plays: the account stays there. Neither the take-back nor
// the replay from the top, which used to follow a load that never came, may
// send a second play.
func TestRecallLeavesALostLoadsSessionToAPlayingDevice(t *testing.T) {
	for _, to := range []string{"", "Alex's Phone"} {
		e := &lostLoadEngine{cluster: phonePlaying, signIn: 100 * time.Millisecond, to: to}
		logBuf := startLostLoad(t, e)
		if err := e.m.Play(context.Background(), publicList, PlayOptions{startTrack: lostLoadResume}); err != nil {
			t.Fatalf("Play: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
		if plays, _, _ := e.state(); plays != 1 || !strings.Contains(logBuf.String(), "not taking it back") {
			t.Fatalf("to %q: plays=%d, want the playing device left alone\n%s", to, plays, logBuf)
		}
	}
}

// A device the engine named gets the full settle to show up as playing, also
// when the engine is ready sooner.
func TestRecallGivesANamedDeviceTimeToPlay(t *testing.T) {
	e := &lostLoadEngine{cluster: nothingPlays, to: "Kitchen"}
	logBuf := startLostLoad(t, e)
	if err := e.m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if plays, _, since := e.state(); plays != 2 || since < recallReclaimSettle {
		t.Fatalf("plays=%d, %v after the transfer, want one repeat after %v\n%s", plays, since, recallReclaimSettle, logBuf)
	}
}

// An engine that signs in slowly, and never says playback_ready, is waited
// for: a play sent before it has a session goes nowhere.
func TestRecallWaitsForASlowSignIn(t *testing.T) {
	settle := recallReclaimSettle
	recallReclaimSettle = 100 * time.Millisecond
	t.Cleanup(func() { recallReclaimSettle = settle })
	e := &lostLoadEngine{cluster: nothingPlays, signIn: 1200 * time.Millisecond, noReady: true}
	logBuf := startLostLoad(t, e)
	if err := e.m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if plays, playing, since := e.state(); plays != 2 || !playing || since < e.signIn {
		t.Fatalf("plays=%d playing=%v, %v after the transfer\n%s", plays, playing, since, logBuf)
	}
}

// A Stop while the engine signs in again ends the recall there.
func TestStopEndsTheTakeBackOfALostLoad(t *testing.T) {
	e := &lostLoadEngine{cluster: nothingPlays, signIn: 800 * time.Millisecond}
	logBuf := startLostLoad(t, e)
	time.AfterFunc(400*time.Millisecond, func() { e.m.armUserStop(time.Now()) })
	if err := e.m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	time.Sleep(700 * time.Millisecond)
	if plays, _, _ := e.state(); plays != 1 {
		t.Fatalf("plays=%d after a Stop\n%s", plays, logBuf)
	}
}

// A load that goes on through the transfer is waited for, not repeated (#2534).
func TestALoadThatOutlastsTheTransferIsNotLost(t *testing.T) {
	e := &lostLoadEngine{cluster: nothingPlays, signIn: 700 * time.Millisecond, survives: true}
	logBuf := startLostLoad(t, e)
	if err := e.m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if plays, playing, _ := e.state(); plays != 1 || !playing {
		t.Fatalf("plays=%d playing=%v\n%s", plays, playing, logBuf)
	}
}

// The engine's playback_ready event is what ends the wait for its session.
func TestPlaybackReadyEventStampsTheEngineReady(t *testing.T) {
	m := newTestManagerAt(t, newLocalServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/events" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		up := websocket.Upgrader{}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"playback_ready"}`))
	})))
	before := time.Now()
	waitForClockTick()
	_ = m.volumeStream(context.Background(), "ws://"+m.apiAddr+"/events")
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.engineReadyAt.After(before) {
		t.Fatal("playback_ready was not noted")
	}
}

// The user name is in /status 2.5 s before the cluster and playback_ready: a
// phone that plays is not seen yet, and the session is not taken from it.
func TestRecallWaitsForTheClusterNotJustTheLogin(t *testing.T) {
	for _, known := range []bool{true, false} {
		e := &lostLoadEngine{cluster: phonePlaying, login: 2500 * time.Millisecond, signIn: 5 * time.Second}
		logBuf := startLostLoad(t, e)
		if known {
			e.m.noteEngineReady() // the engine's first login sent the event
		} else {
			e.noReady = true
		}
		if err := e.m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
			t.Fatalf("Play: %v", err)
		}
		if plays, _, _ := e.state(); plays != 1 || !strings.Contains(logBuf.String(), "not taking it back") {
			t.Fatalf("event known %v: plays=%d, want the phone left alone\n%s", known, plays, logBuf)
		}
	}
}

// Another source or an input chosen while the engine signs in is the newest
// wish: the recall is not repeated, and does not go on with another account.
func TestAChoiceDuringTheWaitEndsTheTakeBack(t *testing.T) {
	endedBy := map[string]string{"radio key": "another source", "AUX": "the speaker reported its input AUX"}
	for name, choose := range map[string]func(*Manager){
		// An input reported after the key does not hide what ended the start.
		"radio key": func(m *Manager) { m.SwitchedAway(context.Background()); m.NoteInputChosen("AUX") },
		"AUX":       func(m *Manager) { m.NoteInputChosen("AUX") },
	} {
		e := &lostLoadEngine{cluster: nothingPlays, signIn: 800 * time.Millisecond}
		logBuf := startLostLoad(t, e)
		time.AfterFunc(400*time.Millisecond, func() { choose(e.m) })
		if err := e.m.Play(e.m.withStartWanted(context.Background()), publicList, PlayOptions{}); !errors.Is(err, ErrStartSuperseded) {
			t.Fatalf("%s: err = %v, want the start superseded\n%s", name, err, logBuf)
		}
		if plays, _, _ := e.state(); plays != 1 {
			t.Fatalf("%s: plays=%d\n%s", name, plays, logBuf)
		}
		if want := `endedBy="` + endedBy[name] + `"`; !strings.Contains(logBuf.String(), want) {
			t.Fatalf("%s: the log does not say %s\n%s", name, want, logBuf)
		}

		m, b, log := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium,
			clusters: map[string]string{busyKeyAcct: phonePlaying, busyOtherAcct: nothingPlays}})
		m.noteEngineAccount(busyKeyAcct)
		m.mu.Lock()
		m.recallSeq++
		seq := m.recallSeq
		m.lastTransferAwayAt, m.lastTransferNamed, m.lastTransferIntents = time.Now(), true, m.busy.intents
		m.mu.Unlock()
		time.AfterFunc(300*time.Millisecond, func() { choose(m) })
		_ = m.recallReclaim(context.Background(), publicList, PlayOptions{}, seq, time.Now())
		if plays, _ := b.snapshot(); len(plays) != 0 || b.user() != busyKeyAcct {
			t.Fatalf("%s: went on with another account: plays %v as %q\n%s", name, plays, b.user(), log)
		}
	}
}

// STR's own last repeat of a start does not take the session the start left to
// a playing device. A press does what it did before.
func TestTheLastRepeatLeavesAYieldedSessionAlone(t *testing.T) {
	e := &lostLoadEngine{cluster: phonePlaying, signIn: 100 * time.Millisecond}
	logBuf := startLostLoad(t, e)
	if err := e.m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	err := e.m.PlayAccount(recallintent.WithLastResort(context.Background()), publicList, "", PlayOptions{})
	if plays, _, _ := e.state(); plays != 1 || !errors.Is(err, ErrStartSuperseded) {
		t.Fatalf("plays=%d err=%v\n%s", plays, err, logBuf)
	}
	if err := e.m.PlayAccount(context.Background(), publicList, "", PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	if plays, _, _ := e.state(); plays != 2 {
		t.Fatalf("plays=%d, want a new press to play", plays)
	}
}

// The device the start left the session to was paused since: the key plays. An
// answer that cannot be had leaves the session where it is.
func TestTheLastRepeatAsksAgainWhoPlays(t *testing.T) {
	shortStarting(t)
	for cluster, want := range map[string]int{phonePaused: 2, "": 1} {
		e := &lostLoadEngine{cluster: phonePlaying, signIn: 100 * time.Millisecond}
		logBuf := startLostLoad(t, e)
		if err := e.m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
			t.Fatal(err)
		}
		e.mu.Lock()
		e.cluster = cluster
		e.mu.Unlock()
		err := e.m.PlayAccount(recallintent.WithLastResort(context.Background()), publicList, "", PlayOptions{})
		if plays, _, _ := e.state(); plays != want || errors.Is(err, ErrStartSuperseded) != (want == 1) {
			t.Fatalf("cluster %q: plays=%d err=%v, want %d plays\n%s", cluster, plays, err, want, logBuf)
		}
	}
}

func shortStarting(t *testing.T) {
	s := recallReclaimStarting
	recallReclaimStarting = 1500 * time.Millisecond
	t.Cleanup(func() { recallReclaimStarting = s })
}

// The other device holds the session and does not play yet: a speaker whose key
// was pressed later is loading. It gets the time to start.
func TestTheLastRepeatWaitsForASpeakerThatIsStarting(t *testing.T) {
	shortStarting(t)
	e := &lostLoadEngine{cluster: phonePlaying, signIn: 100 * time.Millisecond}
	logBuf := startLostLoad(t, e)
	if err := e.m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	set := func(c string) { e.mu.Lock(); e.cluster = c; e.mu.Unlock() }
	set(phonePaused)
	time.AfterFunc(700*time.Millisecond, func() { set(phonePlaying) })
	err := e.m.PlayAccount(recallintent.WithLastResort(context.Background()), publicList, "", PlayOptions{})
	if plays, _, _ := e.state(); plays != 1 || !errors.Is(err, ErrStartSuperseded) {
		t.Fatalf("plays=%d err=%v, want the starting speaker left alone\n%s", plays, err, logBuf)
	}
	// Nor does a repeat whose time runs out meanwhile take it.
	set(phonePaused)
	ctx, cancel := context.WithTimeout(recallintent.WithLastResort(context.Background()), 300*time.Millisecond)
	defer cancel()
	_ = e.m.PlayAccount(ctx, publicList, "", PlayOptions{})
	if plays, _, _ := e.state(); plays != 1 {
		t.Fatalf("plays=%d after the repeat's time was up\n%s", plays, logBuf)
	}
	// Another choice ends the wait at once.
	time.AfterFunc(200*time.Millisecond, func() { e.m.SwitchedAway(context.Background()) })
	start := time.Now()
	err = e.m.PlayAccount(recallintent.WithLastResort(context.Background()), publicList, "", PlayOptions{})
	if took := time.Since(start); !errors.Is(err, ErrStartSuperseded) || took > 1200*time.Millisecond {
		t.Fatalf("err=%v after %v, want the radio key to end the wait\n%s", err, took, logBuf)
	}
}

// The app path's last repeat holds the lock of every command to the speaker, so
// its take-back ends with the caller's time, here while a named device gets its
// 3 s to show up as playing. A press outlives its caller.
func TestTheLastRepeatsTakeBackKeepsItsDeadline(t *testing.T) {
	for _, last := range []bool{true, false} {
		e := &lostLoadEngine{cluster: nothingPlays, signIn: 100 * time.Millisecond, to: "Kitchen"}
		logBuf := startLostLoad(t, e)
		ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
		defer cancel()
		want := 2
		if last {
			ctx, want = recallintent.WithLastResort(ctx), 1
		}
		start := time.Now()
		err := e.m.Play(ctx, publicList, PlayOptions{})
		took := time.Since(start)
		time.Sleep(500 * time.Millisecond)
		plays, _, _ := e.state()
		if plays != want || errors.Is(err, context.DeadlineExceeded) != last || (last && took > 1200*time.Millisecond) {
			t.Fatalf("last repeat %v: plays=%d err=%v after %v\n%s", last, plays, err, took, logBuf)
		}
	}
}
