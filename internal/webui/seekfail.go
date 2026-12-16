package webui

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"
)

// A jump the media server could not follow.
//
// Field diagnostic, ST20, v1.15.0: a folder of long MP3s from a router's media
// server (an Orange Livebox, URLs like http://host:55555/content/01.mp3). The
// listener dragged the progress bar, the speaker took the Seek(REL_TIME), went
// back to the server for the file from the new offset and could not decode
// what came back ("AUDIO_ERROR_DECODER 3102", "Could not obtain first-frame",
// "PlaybackFailure ERROR_NO_DECODED_DATA"), and dropped the source to
// INVALID_SOURCE. The queue watcher read that as a dead track and played the
// NEXT song: one drag on the bar skipped the song the listener was in.
//
// The likely cause is a server that does not honour byte ranges: a play from
// the start never asks for one, a jump always does. STR announces
// DLNA.ORG_OP=01 for every directly played library file because most servers
// do honour them, and there is no cheap way to ask a server beforehand.
//
// So a drop shortly after a jump is answered as what it is:
//   - the same song is handed over again and continued where it was before
//     the jump (Stop/Play/Seek has worked on servers that range-read; if this
//     one cannot, the next drop plays the song from its start, and only a drop
//     after THAT is a dead track again);
//   - the server (host:port of the track's URL) is remembered for the rest of
//     the agent's run as one that cannot jump: GET /api/position reports its
//     tracks not seekable, so the clients stop offering the bar, a jump is
//     refused with a sentence that says why, and its tracks go to the speaker
//     without DLNA.ORG_OP=01.

// seekDropWindow is how long after a jump a dropped source counts as the
// speaker failing that jump rather than the track being dead.
const seekDropWindow = 10 * time.Second

// unseekableHostsKeep bounds the memory of media servers that failed a jump.
// A household has a handful of servers; the cap only stops a misbehaving
// client from growing it without end.
const unseekableHostsKeep = 64

// seekBlockedWhy is the refusal for a track whose server failed a jump.
const seekBlockedWhy = "the media server of this track could not continue a song from another position, so jumping is off for its songs"

// relayNoJumpWhy is the refusal for a relayed file whose server serves no
// byte ranges (filerelay.go).
const relayNoJumpWhy = "the media server of this track cannot send it from another position, so jumping is off for it"

// jumpRefusal is why the file at rawURL cannot be jumped in, "" when it can.
func (s *Server) jumpRefusal(rawURL string) string {
	switch {
	case s.seekBlocked.has(rawURL):
		return seekBlockedWhy
	case s.relayNoJump.has(fileRelayOrigin(rawURL)):
		return relayNoJumpWhy
	}
	return ""
}

// mediaHostKey is the server part (host:port, lower case) of a track URL, ""
// when the URL has none.
func mediaHostKey(raw string) string {
	// A file the speaker fetches through the agent's relay belongs to its
	// media server, not to the agent (filerelay.go).
	raw = fileRelayOrigin(raw)
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Host)
}

// unseekableHosts is the set of media servers that failed a jump, for the
// agent's lifetime. The zero value is ready to use.
type unseekableHosts struct {
	mu    sync.Mutex
	hosts map[string]time.Time
}

// mark remembers the server of rawURL. It returns the server's key and
// whether it was new.
func (u *unseekableHosts) mark(rawURL string) (string, bool) {
	host := mediaHostKey(rawURL)
	if host == "" {
		return "", false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, ok := u.hosts[host]; ok {
		return host, false
	}
	if u.hosts == nil {
		u.hosts = make(map[string]time.Time)
	}
	if len(u.hosts) >= unseekableHostsKeep {
		oldest, oldestAt := "", time.Time{}
		for h, at := range u.hosts {
			if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = h, at
			}
		}
		delete(u.hosts, oldest)
	}
	u.hosts[host] = time.Now()
	return host, true
}

// has reports whether the server of rawURL failed a jump.
func (u *unseekableHosts) has(rawURL string) bool {
	host := mediaHostKey(rawURL)
	if host == "" {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	_, ok := u.hosts[host]
	return ok
}

// announceSeekable reports whether a directly played file at rawURL may go to
// the speaker with DLNA.ORG_OP=01: not when its server failed a jump.
func (s *Server) announceSeekable(rawURL string) bool {
	// A relayed file whose server serves no byte ranges cannot jump either
	// (filerelay.go); that is the file's own state, not its server's.
	return !s.seekBlocked.has(rawURL) && !s.relayNoJump.has(fileRelayOrigin(rawURL))
}

// boxErrorNote is the newest <errorUpdate> the speaker sent.
type boxErrorNote struct {
	at          time.Time
	value, name string
}

// noteLastBoxError keeps the speaker's newest error for the log line of a
// failed jump.
func (s *Server) noteLastBoxError(value, name string) {
	s.boxErrMu.Lock()
	s.boxErrLast = boxErrorNote{at: time.Now(), value: strings.TrimSpace(value), name: strings.TrimSpace(name)}
	s.boxErrMu.Unlock()
}

// boxErrorSince is the speaker's newest error when it came after t, as
// "3102 AUDIO_ERROR_DECODER", or "" when none did.
func (s *Server) boxErrorSince(t time.Time) string {
	s.boxErrMu.Lock()
	e := s.boxErrLast
	s.boxErrMu.Unlock()
	if e.at.IsZero() || e.at.Before(t) {
		return ""
	}
	return strings.TrimSpace(e.value + " " + e.name)
}

// seekDrop is the jump a dropped source is blamed on, as the queue watcher
// applied it.
type seekDrop struct {
	at time.Time
	// from is where the track was before the jump, 0 when not known.
	from time.Duration
	// to is where the jump went.
	to time.Duration
	// repair: the jump was this file's own repair of an earlier failed jump.
	// A drop after it plays the track from its start instead.
	repair bool
}

// seekDropApplies reports whether a dropped source at now is the speaker
// failing the jump sd rather than a dead track.
func seekDropApplies(sd seekDrop, now time.Time) bool {
	return !sd.at.IsZero() && now.Sub(sd.at) < seekDropWindow
}

// replayAfterFailedSeek hands the current queue track to the speaker again
// after it dropped the track on a jump (seekDrop), and continues it where it
// was before the jump. A drop after the repair's own jump plays it from its
// start. It stands down, like an advance, when a newer queue or track took
// over or the listener stopped the speaker, and reports whether the track was
// handed over again.
func (s *Server) replayAfterFailedSeek(gen int, sd seekDrop) bool {
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	s.queueMu.Lock()
	superseded := s.queueGen != gen
	s.queueMu.Unlock()
	if superseded || s.queue == nil || !s.queue.isActive() || s.userStoppedRecently() {
		return false
	}
	it, ok := s.queue.current()
	if !ok {
		return false
	}
	host, _ := s.seekBlocked.mark(it.URL)
	at := sd.from
	if sd.repair {
		at = 0
	}
	attrs := []any{"title", it.Title, "host", host, "fromSec", int(sd.from.Seconds()),
		"jumpedToSec", int(sd.to.Seconds()), "afterSec", time.Since(sd.at).Seconds()}
	if be := s.boxErrorSince(sd.at); be != "" {
		attrs = append(attrs, "boxError", be)
	}
	if sd.repair {
		s.logger.Warn("seek: the speaker could not continue this track from where it was either, playing it again from the start", attrs...)
	} else {
		s.logger.Warn("seek: the speaker could not continue this track from the new position, playing it again from where it was", attrs...)
	}
	// Detached and bounded: the watcher's context may end while the speaker
	// is between the Play and the Seek, and that would leave silence behind.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.queueCtx()), 20*time.Second)
	defer cancel()
	times := s.fileResumeTimes()
	// The play starts the file from its beginning; the Seek lands about two
	// seconds later. Silent in between, as the paused-file restart is.
	unmute := func(bool) {}
	if at > 0 {
		unmute = s.muteForFileRestart(ctx, it.Title)
	}
	seeked := false
	defer func() { unmute(seeked) }()
	s.ClearUserStop()
	it = s.withStickLength(ctx, it)
	if err := s.pushQueueItem(ctx, it); err != nil {
		s.logger.Warn("seek: handing the track over again failed", "title", it.Title, "err", err)
		return false
	}
	s.setQueueTiming(it.Duration)
	if at <= 0 {
		return true
	}
	time.Sleep(times.seekDelay)
	err := s.renderer.Seek(ctx, at)
	if err != nil {
		time.Sleep(times.seekRetry)
		err = s.renderer.Seek(ctx, at)
	}
	if err != nil {
		s.logger.Warn("seek: the speaker refused the jump back, the track plays from its start",
			"title", it.Title, "at", at.String(), "err", err)
		return true
	}
	seeked = true
	s.queueMu.Lock()
	newGen := s.queueGen
	s.queueMu.Unlock()
	// The queue watcher times the track from this jump, and a drop right
	// after it is this repair failing too.
	s.userSeek.record(userSeekNote{at: time.Now(), pos: at, queue: true, queueGen: newGen, repair: true})
	s.logger.Info("seek: the track continues where it was before the jump", "title", it.Title, "at", at.String())
	return true
}

// The same drop on a file played on its own.
//
// Field diagnostic, ST20, v1.17.2, the same Livebox: the listener started one
// concert file by itself (no folder), dragged the bar from 0:29 to 8:40, and
// the speaker dropped the file 1.5 s later with the same 3102 decoder error.
// The repair above lives in the queue watcher only, so the lone file's end
// watch read the drop as a track the speaker never played and ended: the
// display froze on the title, the room went silent, and Play started the
// concert from its beginning. The server was not remembered either, so the
// bar stayed offered for the next jump.
//
// replayFileAfterFailedSeek is that repair for the lone file: the server is
// remembered, the file is handed over again without DLNA.ORG_OP=01 and
// continued where it was before the jump, or from its start when the drop
// came after the repair's own jump. It re-checks under boxCmdMu that nothing
// newer took the speaker and nobody stopped it. It returns the new play's
// generation, the position the file continues from (0: its start) and whether
// the file was handed over again.
func (s *Server) replayFileAfterFailedSeek(tr singleTrack, gen uint64, sd seekDrop) (uint64, time.Duration, bool) {
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if s.RecallGeneration() != gen || (s.queue != nil && s.queue.isActive()) || s.userStoppedRecently() {
		return 0, 0, false
	}
	host, _ := s.seekBlocked.mark(tr.boxURL)
	at := sd.from
	if sd.repair {
		at = 0
	}
	attrs := []any{"title", tr.title, "host", host, "fromSec", int(sd.from.Seconds()),
		"jumpedToSec", int(sd.to.Seconds()), "afterSec", time.Since(sd.at).Seconds(), "folder", false}
	if be := s.boxErrorSince(sd.at); be != "" {
		attrs = append(attrs, "boxError", be)
	}
	if sd.repair || at <= 0 {
		s.logger.Warn("seek: the speaker could not continue this track from where it was either, playing it again from the start", attrs...)
	} else {
		s.logger.Warn("seek: the speaker could not continue this track from the new position, playing it again from where it was", attrs...)
	}
	// Detached and bounded: a hand-over cut off between the Play and the Seek
	// leaves silence behind.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.queueCtx()), 20*time.Second)
	defer cancel()
	times := s.fileResumeTimes()
	unmute := func(bool) {}
	if at > 0 {
		unmute = s.muteForFileRestart(ctx, tr.title)
	}
	seeked := false
	defer func() { unmute(seeked) }()
	s.ClearUserStop()
	meta := tr.meta
	meta.Seekable = s.announceSeekable(tr.boxURL)
	if err := s.playTrackWithWrongStateRepair(ctx, tr.boxURL, tr.title, tr.art, tr.mime, meta); err != nil {
		s.logger.Warn("seek: handing the track over again failed", "title", tr.title, "err", err)
		return 0, 0, false
	}
	newGen := s.setLastPlayFile(tr)
	if at <= 0 {
		return newGen, 0, true
	}
	time.Sleep(times.seekDelay)
	err := s.renderer.Seek(ctx, at)
	if err != nil {
		time.Sleep(times.seekRetry)
		err = s.renderer.Seek(ctx, at)
	}
	if err != nil {
		s.logger.Warn("seek: the speaker refused the jump back, the track plays from its start",
			"title", tr.title, "at", at.String(), "err", err)
		return newGen, 0, true
	}
	seeked = true
	s.logger.Info("seek: the track continues where it was before the jump", "title", tr.title, "at", at.String())
	return newGen, at, true
}
