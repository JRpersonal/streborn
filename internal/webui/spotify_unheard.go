package webui

// Did the speaker ever play the Spotify start it just dropped? (#2228)
//
// Field trace (ST10 stereo pair, v1.12.1, a Spotify key pressed in the app
// while the pair was in standby): the first speaker attached the stream and
// the engine streamed into it for a minute, but the second speaker never
// decoded the first frame, so the pair never played. The first speaker let go
// after 61 s and STR's re-push recalled the key. That recall found the same
// playlist loaded in a paused engine and resumed it where it stood: the owner
// heard the first song from 1:00.
//
// The speaker's own bus says whether it played: a PLAY_STATE now-playing
// document. This file keeps the last few play states the bus reported (one
// entry per document that carries a state, no timer, no poll) and answers,
// for a start that ran from an attach to a detach, whether the speaker played
// it. Only a clear "never played" restarts the key from its start
// (recallintent.WithRestartUnheard): a bus that was silent, or a history that
// does not reach back to the attach, keeps the recovery as it was.

import (
	"bytes"
	"context"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/recallintent"
)

const (
	// playStatusKeep is how many play states the log holds. The bus sends a
	// document per change (a track, a state), so this covers far more than
	// the minute a stuck start lasts.
	playStatusKeep = 48
	// unheardEvidenceLead is how long before the attach a document still
	// proves the bus was alive around the start (the source change to UPNP
	// comes a moment before the speaker fetches the stream).
	unheardEvidenceLead = 10 * time.Second
	// unheardDetachMaxAge bounds how old a detach may be for a recovery to
	// judge it: the re-push acts seconds after it, the stuck-buffering rescue
	// within the minute.
	unheardDetachMaxAge = 2 * time.Minute
)

type playStatusEntry struct {
	at     time.Time
	status string
}

// boxPlayStatusLog is the speaker's recent play states and the newest Spotify
// detach. Safe for concurrent use.
type boxPlayStatusLog struct {
	mu      sync.Mutex
	entries [playStatusKeep]playStatusEntry
	n       int // entries ever pushed
	// The newest Spotify detach: when its stream was attached and dropped.
	detachAttachAt, detachAt time.Time
}

func (l *boxPlayStatusLog) push(at time.Time, status string) {
	l.mu.Lock()
	l.entries[l.n%playStatusKeep] = playStatusEntry{at: at, status: status}
	l.n++
	l.mu.Unlock()
}

// snapshot returns the entries oldest first and whether the log ever dropped
// one.
func (l *boxPlayStatusLog) snapshot() (out []playStatusEntry, wrapped bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n <= playStatusKeep {
		return append(out, l.entries[:l.n]...), false
	}
	start := l.n % playStatusKeep
	out = append(out, l.entries[start:]...)
	return append(out, l.entries[:start]...), true
}

func (l *boxPlayStatusLog) noteDetach(attachAt, at time.Time) {
	l.mu.Lock()
	l.detachAttachAt, l.detachAt = attachAt, at
	l.mu.Unlock()
}

func (l *boxPlayStatusLog) lastDetach() (attachAt, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.detachAttachAt, l.detachAt
}

// startHeard judges a start that ran from attachAt to until against the play
// states the bus reported. heard: the speaker was in PLAY_STATE at the attach
// or reported it during the start. known: the judgement rests on evidence,
// i.e. the bus reported something around the start and the history reaches
// back to the attach. Only known && !heard is a start nobody heard.
func startHeard(entries []playStatusEntry, wrapped bool, attachAt, until time.Time) (heard, known bool) {
	if len(entries) == 0 || attachAt.IsZero() {
		return false, false
	}
	before := ""
	evidence := false
	for _, e := range entries {
		if !e.at.Before(attachAt.Add(-unheardEvidenceLead)) {
			evidence = true
		}
		if !e.at.After(attachAt) {
			before = e.status
			continue
		}
		if e.at.After(until) {
			continue
		}
		if e.status == "PLAY_STATE" {
			return true, true
		}
	}
	if before == "PLAY_STATE" {
		return true, true
	}
	// A log that dropped entries and whose oldest one is already past the
	// attach may have lost a PLAY_STATE from the start.
	complete := !wrapped || !entries[0].at.After(attachAt)
	return false, evidence && complete
}

// notePlayStatusFrame records the play state of a now-playing document the
// speaker's own bus carried (NoteBoxNowPlaying). A STANDBY or INVALID_SOURCE
// document often carries no state, yet nothing plays there: it is recorded
// under its source, or the PLAY_STATE of last night's music would still read
// as the state at this morning's attach. Cheap: a document that names
// neither is not parsed.
func (s *Server) notePlayStatusFrame(raw []byte, at time.Time) {
	if !bytes.Contains(raw, []byte("_STATE")) && !bytes.Contains(raw, []byte("STANDBY")) && !bytes.Contains(raw, []byte("INVALID_SOURCE")) {
		return
	}
	np := boxapi.ParseNowPlaying(raw)
	status := np.PlayStatus
	if status == "" && (np.Source == "STANDBY" || np.Source == "INVALID_SOURCE") {
		status = np.Source
	}
	if status == "" {
		return
	}
	s.playStatusLog.push(at, status)
}

// spotifyStartUnheard reports whether the speaker never played the Spotify
// start that ran from attachAt to until, on the evidence of its own bus.
func (s *Server) spotifyStartUnheard(attachAt, until time.Time) bool {
	entries, wrapped := s.playStatusLog.snapshot()
	heard, known := startHeard(entries, wrapped, attachAt, until)
	return known && !heard
}

// restartIfUnheard marks a recovery's recall of slot to start the key from
// its beginning when the speaker never played the start that ran from
// attachAt to until (recallintent.WithRestartUnheard). who names the
// recovery for the log.
func (s *Server) restartIfUnheard(ctx context.Context, slot int, attachAt, until time.Time, who string) context.Context {
	if attachAt.IsZero() || !s.spotifyStartUnheard(attachAt, until) {
		return ctx
	}
	s.logger.Info("spotify: the speaker never played the start it is recovering from, the recall begins the key from its start",
		"slot", slot, "recovery", who, "startedSecAgo", int(time.Since(attachAt).Seconds()))
	return recallintent.WithRestartUnheard(ctx)
}

// restartIfUnheardAfterDetach is restartIfUnheard for the newest Spotify
// detach, the start a re-push or the stuck-buffering rescue recovers from.
func (s *Server) restartIfUnheardAfterDetach(ctx context.Context, slot int, who string) context.Context {
	attachAt, at := s.playStatusLog.lastDetach()
	if at.IsZero() || time.Since(at) > unheardDetachMaxAge {
		return ctx
	}
	return s.restartIfUnheard(ctx, slot, attachAt, at, who)
}
