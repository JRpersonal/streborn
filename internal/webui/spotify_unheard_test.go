package webui

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/recallintent"
)

func TestStartHeard(t *testing.T) {
	attach := time.Date(2026, 12, 6, 8, 18, 59, 0, time.UTC)
	until := attach.Add(61 * time.Second)
	at := func(d time.Duration, st string) playStatusEntry {
		return playStatusEntry{at: attach.Add(d), status: st}
	}
	cases := []struct {
		name               string
		entries            []playStatusEntry
		wrapped            bool
		wantHeard, wantKno bool
	}{
		{
			// #2228: last night's music, standby, the wake, then a minute of
			// buffering until the speaker let go.
			name: "the field pair never played",
			entries: []playStatusEntry{
				at(-8*time.Hour, "PLAY_STATE"), at(-7*time.Hour, "STANDBY"),
				at(-3*time.Second, "INVALID_SOURCE"), at(time.Second, "BUFFERING_STATE"),
			},
			wantHeard: false, wantKno: true,
		},
		{
			name:      "played during the start",
			entries:   []playStatusEntry{at(-3*time.Second, "INVALID_SOURCE"), at(time.Second, "BUFFERING_STATE"), at(5*time.Second, "PLAY_STATE")},
			wantHeard: true, wantKno: true,
		},
		{
			// The speaker re-fetched the stream while it played: no new
			// document, but the state at the attach was PLAY_STATE.
			name:      "a re-attach while playing",
			entries:   []playStatusEntry{at(-10*time.Minute, "PLAY_STATE")},
			wantHeard: true, wantKno: true,
		},
		{
			name:      "a PLAY_STATE after the drop does not count",
			entries:   []playStatusEntry{at(-2*time.Second, "INVALID_SOURCE"), at(70*time.Second, "PLAY_STATE")},
			wantHeard: false, wantKno: true,
		},
		{
			name:      "a bus that said nothing around the start proves nothing",
			entries:   []playStatusEntry{at(-time.Hour, "STOP_STATE")},
			wantHeard: false, wantKno: false,
		},
		{
			name:      "a history that does not reach back to the attach proves nothing",
			entries:   []playStatusEntry{at(10*time.Second, "BUFFERING_STATE"), at(20*time.Second, "BUFFERING_STATE")},
			wrapped:   true,
			wantHeard: false, wantKno: false,
		},
		{name: "no history", wantHeard: false, wantKno: false},
	}
	for _, c := range cases {
		heard, known := startHeard(c.entries, c.wrapped, attach, until)
		if heard != c.wantHeard || known != c.wantKno {
			t.Errorf("%s: heard=%v known=%v, want heard=%v known=%v", c.name, heard, known, c.wantHeard, c.wantKno)
		}
	}
}

func TestBoxPlayStatusLogWraps(t *testing.T) {
	var l boxPlayStatusLog
	base := time.Now()
	for i := 0; i < playStatusKeep+3; i++ {
		l.push(base.Add(time.Duration(i)*time.Second), "BUFFERING_STATE")
	}
	got, wrapped := l.snapshot()
	if !wrapped || len(got) != playStatusKeep {
		t.Fatalf("snapshot len=%d wrapped=%v", len(got), wrapped)
	}
	for i := 1; i < len(got); i++ {
		if got[i].at.Before(got[i-1].at) {
			t.Fatalf("snapshot not oldest first at %d", i)
		}
	}
	if !got[0].at.Equal(base.Add(3 * time.Second)) {
		t.Errorf("oldest kept = %v, want the fourth entry", got[0].at)
	}
}

func TestNotePlayStatusFrame(t *testing.T) {
	s := &Server{}
	now := time.Now()
	s.notePlayStatusFrame([]byte(`<nowPlaying deviceID="device-id-here" source="STANDBY"><ContentItem source="STANDBY" isPresetable="true" /></nowPlaying>`), now)
	s.notePlayStatusFrame([]byte(`<nowPlaying deviceID="device-id-here" source="UPNP"><ContentItem source="UPNP" location="http://192.0.2.10:8888/spotify/stream-1.ogg" /><playStatus>BUFFERING_STATE</playStatus></nowPlaying>`), now.Add(time.Second))
	s.notePlayStatusFrame([]byte(`<nowPlaying deviceID="device-id-here" source="UPNP"><ContentItem source="UPNP" /></nowPlaying>`), now.Add(2*time.Second))
	got, _ := s.playStatusLog.snapshot()
	if len(got) != 2 || got[0].status != "STANDBY" || got[1].status != "BUFFERING_STATE" {
		t.Fatalf("log = %+v, want STANDBY then BUFFERING_STATE", got)
	}
}

func TestRestartIfUnheardAfterDetach(t *testing.T) {
	newServer := func() *Server {
		return &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	}
	now := time.Now()
	attach := now.Add(-61 * time.Second)

	s := newServer()
	s.playStatusLog.push(attach.Add(-3*time.Second), "INVALID_SOURCE")
	s.playStatusLog.push(attach.Add(time.Second), "BUFFERING_STATE")
	s.playStatusLog.noteDetach(attach, now)
	if !recallintent.RestartUnheard(s.restartIfUnheardAfterDetach(context.Background(), 1, "re-push")) {
		t.Error("a start the speaker never played must be begun again from its start")
	}

	s = newServer()
	s.playStatusLog.push(attach.Add(-3*time.Second), "INVALID_SOURCE")
	s.playStatusLog.push(attach.Add(4*time.Second), "PLAY_STATE")
	s.playStatusLog.noteDetach(attach, now)
	if recallintent.RestartUnheard(s.restartIfUnheardAfterDetach(context.Background(), 1, "re-push")) {
		t.Error("a start the speaker played must resume as before")
	}

	s = newServer()
	if recallintent.RestartUnheard(s.restartIfUnheardAfterDetach(context.Background(), 1, "re-push")) {
		t.Error("no detach on record must change nothing")
	}

	s = newServer()
	old := now.Add(-10 * time.Minute)
	s.playStatusLog.push(old.Add(-61*time.Second), "INVALID_SOURCE")
	s.playStatusLog.noteDetach(old.Add(-60*time.Second), old)
	if recallintent.RestartUnheard(s.restartIfUnheardAfterDetach(context.Background(), 1, "re-push")) {
		t.Error("a detach long past is not the start a recovery recovers from")
	}
}

// HandleSpotifyStreamDetach notes the start it ends before anything else, so
// the re-push it may start can judge it.
func TestSpotifyDetachNotesTheStart(t *testing.T) {
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.HandleSpotifyStreamDetach(61539) // nothing on record: no re-push starts
	attach, at := s.playStatusLog.lastDetach()
	if at.IsZero() {
		t.Fatal("the detach was not noted")
	}
	if d := at.Sub(attach); d < 61*time.Second || d > 62*time.Second {
		t.Errorf("attached for %v, want 61.5 s", d)
	}
}
