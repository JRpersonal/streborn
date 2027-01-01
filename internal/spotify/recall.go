// recall.go: preset recall and playback control — Play and its resume/
// shuffle staging, transport commands, session gating, and the activation
// plumbing that points the box at the Spotify stream.

package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
	"github.com/JRpersonal/streborn/internal/recallintent"
)

// normalizeContextURI unwraps an ephemeral autoplay STATION context
// (spotify:station:playlist:X -> spotify:playlist:X).
//
// Play stores the unwrapped form, and go-librespot then announces the wrapped
// one for the very same context. Comparing the two raw strings therefore read
// as "the playlist changed" on the FIRST track of every recall, which armed a
// re-point that cut that track off (reported live 2026-08-15: "the last track
// ends too early to play the next one, and only on the very first track").
func normalizeContextURI(uri string) string {
	u := strings.TrimSpace(uri)
	if rest, ok := strings.CutPrefix(u, "spotify:station:"); ok && rest != "" {
		return "spotify:" + rest
	}
	return u
}

// PlayOptions tunes a Spotify context recall.
type PlayOptions struct {
	// Shuffle starts the context on a random track with shuffle enabled, the
	// behaviour a preset saved with "shuffle" wants. When false (the default),
	// recall RESUMES the context on the last track that played from it (the
	// Spotify Connect "continue where you left off" behaviour) with shuffle OFF,
	// so the speaker's remote next/prev walk the playlist in order.
	Shuffle bool
	// Repeat loops the context. Like Shuffle it is applied EXPLICITLY on every
	// recall, including when false: the engine keeps repeat per session, so a
	// recall that stays silent inherits whatever the previous one left, and a
	// preset saved without repeat would keep looping because an earlier one did.
	Repeat bool
	// reclaimed marks the one repeat of a recall whose session Spotify moved
	// to another device while it was starting (recallReclaim).
	reclaimed bool
	// continued marks a recall that goes on with another household account
	// after the key's account started playing elsewhere (busyaccount.go). It
	// is neither reclaimed nor continued again.
	continued bool
	// startTrack and startPosMs start the context on that song at that place
	// (the continuation picks up where the room was), shuffle or not.
	startTrack string
	startPosMs int64
}

// Play asks go-librespot to start playing a Spotify context (playlist/album/
// track) on this device, using its own cached credential. This is the
// autonomous-recall path: the agent calls it on a Spotify preset press, with no
// app involved.
//
// The recall calls Play FIRST, then points the box at /spotify/stream.ogg.
// With the sink-gated drain (see runOnce) go-librespot blocks on its full
// output pipe until the box attaches, so the pipe holds the track's start
// incl. the Ogg headers; the box therefore receives the stream from the
// beginning and can decode it.
//
// Shuffle is driven by opts, NOT forced on. The previous code force-enabled
// shuffle on EVERY recall, skipped to a random track, and never turned shuffle
// off again, so every preset press landed on a random song AND the remote's
// next key jumped around a still-shuffled queue (Patrick + Jens, 2026-06-25).
// Now: a default (non-shuffle) recall resumes the context where the user left
// off and keeps shuffle off; a shuffle preset starts on a fresh random track.
func (m *Manager) Play(ctx context.Context, uri string, opts PlayOptions) error {
	// Unwrap an ephemeral autoplay STATION context (spotify:station:playlist:X
	// -> spotify:playlist:X) at the single choke point every recall path -
	// app, hardware key, resume - flows through. Station contexts are
	// session-bound: recalled later they load a foreign or expired station
	// (field 2026-07-26: 51-track skip storms on every press of such a
	// preset). Mirrors webui's save-side normalizeSpotifyURI, which heals the
	// store; this heals whatever still arrives un-normalized.
	if rest, ok := strings.CutPrefix(strings.TrimSpace(uri), "spotify:station:"); ok && rest != "" {
		uri = "spotify:" + rest
	}
	// Mark a recall in progress so ServeOgg does not resume the OLD (mid) track
	// when the box attaches; this path drives the chosen track from its start.
	m.setRecalling(false)
	// Every Play is a new recall: a background resume check of an older one
	// stands down (confirmRecallPlaying).
	m.mu.Lock()
	m.recallSeq++
	seq := m.recallSeq
	m.mu.Unlock()
	// The newest recall STR started, for the busy-account reverse path: it
	// only goes on with a key the speaker itself was playing, and leaves a
	// transfer during the recall's start to the recall's own check.
	m.notePlayStarted(uri, opts, seq)
	started := time.Now()
	// Hold the recall window open until this recall has actually finished: a
	// slow engine took 10.8 s for the play POST alone, the fixed window ran out
	// first and the recall's own track start read as a Spotify-app skip (#1077).
	defer m.endRecallWindow(time.Now(), m.holdRecallWindow())
	// Warm same-context fast path: the requested context is ALREADY loaded and
	// audibly streaming to a sink, so the paused-load/pause/wait staging below
	// buys nothing and costs ~7-9s (the "pressing the playing preset again
	// takes 20+s" report, live Portable 2026-08-21). A stalled stream
	// (attached but silent) deliberately falls through to the cold reload.
	m.mu.Lock()
	same := m.lastContext != "" && normalizeContextURI(m.lastContext) == uri
	// The webui recall re-pushes the URI to the box BEFORE this call, which
	// makes the box drop and re-fetch the Ogg stream: at this instant the
	// sink is usually nil even though music played until a second ago. A
	// DETACH moments ago therefore counts as warm too - that tear-down was
	// the recall's own doing, the engine kept playing through it. (Two live
	// rounds proved the lessons: the sink-only gate never fired, and a
	// lastAttachAt window did not either, because a stable sink attaches
	// once and then plays for minutes.)
	recentlyDetached := !m.lastDetachAt.IsZero() && time.Since(m.lastDetachAt) < 15*time.Second
	m.mu.Unlock()
	// STR's own recall of a key whose last start the speaker never played
	// (#2228: a stereo pair's second speaker could not decode the first frame,
	// the first speaker waited a minute and let go). The engine streamed that
	// minute into a speaker that played none of it, and the fast path resumed
	// the paused engine right there: the owner heard the first song from 1:00.
	// The full recall below starts the key from where that start began.
	restart := recallintent.RestartUnheard(ctx)
	if restart && same {
		m.logger.Info("spotify: the speaker never played this key's last start, loading it again from its beginning instead of resuming the engine where it stands", "uri", uri)
	}
	// A continuation on another account (busyaccount.go) names the song and
	// the place to start at: never the re-press fast path, which moves on to
	// the next song.
	if same && !restart && !opts.continued && opts.startTrack == "" && ((m.Streaming() && !m.StreamStalled()) || recentlyDetached) {
		// One cheap proof that the engine still HOLDS the context before
		// taking the shortcut. Spotify can pull the session out from under
		// the engine ("playback was transferred to <unknown>"), which leaves
		// it logged in with an EMPTY queue: shuffle/next/resume then do
		// nothing at all, the box sits on a byte-less stream for 30 s and
		// dies with 3101 AUDIO_ERROR_BAD_URL. Live 2026-08-21, three presses
		// in a row, every one of them silent. Without a loaded track the
		// cold path below is the only thing that can rebuild the queue.
		sctx, scancel := context.WithTimeout(ctx, 3*time.Second)
		_, _, _, hasTrack := m.liveNowPlaying(sctx)
		// An engine still fetching the song skipped to names no track either.
		// STR's recovery after a skip has to keep that song, and the full
		// recall replaced it with another one.
		loading := false
		if !hasTrack && recallintent.KeepTrack(ctx) {
			hasTrack, loading = m.engineLoadingSong(sctx)
		}
		scancel()
		if hasTrack || loading {
			return m.replayWarm(ctx, uri, opts, seq, loading)
		}
		m.logger.Info("spotify: the engine holds no track (session transferred away?), taking the full recall instead of the fast path")
	}
	// Arm the boundary cut for the cold path too: the box re-attaches within a
	// second of the press and would otherwise re-buffer the OLD track's audio
	// for the whole load preamble. Idempotent re-arm (the recall entry points
	// already armed before their PlayURLMime).
	m.ArmRecallCut()
	// Point the resume tracker at the context we are loading right now and drop
	// the previous track. The will_play event that normally sets lastContext can
	// lag or be missed, so without this a metadata/status event arriving after
	// the recall window would record the NEW context against the OLD track and
	// corrupt the resume store (review, 2026-06-25).
	m.mu.Lock()
	// Until the engine shows a track of this context, /spotify/info must not
	// pair the new context with the old song (recalldisplay.go).
	m.armRecallDisplayLocked(uri, time.Now())
	// What played before, for a play the engine refuses outright (below).
	prevContext, prevTrack := m.lastContext, m.curTrackURI
	m.lastContext = uri
	m.curTrackURI = ""
	m.mu.Unlock()
	// Default recall resumes on the last track that played from this context
	// (skip_to_uri). A shuffle preset ignores the resume point and starts random.
	resumeURI := ""
	if !opts.Shuffle {
		resumeURI = m.resume.trackFor(uri)
		// The unheard start may have run past its first song (one shorter
		// than the minute the speaker waited): the resume point then names a
		// later one. Begin on the song that start began with.
		if restart {
			if t := m.recallStartFor(uri); t != "" && t != resumeURI {
				m.logger.Info("spotify: starting on the song the unheard start began with", "uri", uri, "track", t)
				resumeURI = t
			}
		}
	}
	if opts.startTrack != "" {
		// Where the room was when the session went to the other account.
		resumeURI = opts.startTrack
	}
	m.resume.noteRecall(uri, resumeURI, opts.Shuffle)
	// An engine that takes shuffle_context on /player/play applies it before
	// the context loads: a shuffle preset then starts straight on a random
	// track, and a non-shuffle one in order whatever an earlier recall left
	// on, each with a single load. Older engines get the toggle-and-skip
	// staging below, which loaded the playlist's first song before the pick,
	// visible in the Spotify app as a skip.
	shuffleAtLoad := m.engineSupports(ctx, engineFeaturePlayShuffleContext)
	// Load the context PAUSED so the speaker never hears the wrong (non-resumed /
	// non-shuffled) track. skip_to_uri positions the queue on the resume track
	// before any audio flows; an empty skip_to_uri starts at the context's first
	// track (or, with shuffle at load, a random one). We then wait for the
	// context to load, set the desired shuffle state where the load did not,
	// and resume, so audio starts cleanly on the intended track from its start.
	// The box buffers on the cached Ogg headers during the short paused window,
	// the same way it already buffers during a cold load.
	playReq := map[string]any{"uri": uri, "paused": true}
	if resumeURI != "" {
		playReq["skip_to_uri"] = resumeURI
		if opts.startPosMs > 0 && resumeURI == opts.startTrack {
			playReq["position"] = opts.startPosMs
		}
	}
	if shuffleAtLoad {
		playReq["shuffle_context"] = opts.Shuffle
	}
	play := m.engineRunNow()
	playAt := play.at
	playBody, _ := json.Marshal(playReq)
	// The paused load may still emit the new track's first pages; the staging
	// gate holds them until the resume below shows whether they were a
	// preamble or the real start (recallstaging.go, #1077).
	stagingGen := m.beginRecallStaging()
	if err := m.apiPostC(ctx, m.playClient, "/player/play", string(playBody)); err != nil {
		m.endRecallStaging(stagingGen)
		// The play never happened, so no track boundary (BOS) is coming: an
		// armed cut would now drop whatever IS still playing for up to 30s.
		m.clearSkipCut()
		// Nor is a track of the new context: whatever still plays is the truth.
		// That includes the context: the engine goes on with the one it
		// played before, so the speaker's memory of it goes back too
		// (discussion #1077, issue 39: a key whose playlist the logged-in
		// account could not open, 403, kept its playlist as the context while
		// the speaker played the previous one; /spotify/info named the key's
		// playlist over the other one's songs, and the next press of the key
		// took the warm fast path and skipped a song of the other playlist).
		m.mu.Lock()
		m.clearRecallDisplayLocked()
		m.restoreContextAfterRefusedPlayLocked(uri, seq, prevContext, prevTrack)
		m.mu.Unlock()
		// The API 500 is bare; the reason (e.g. Spotify's audio-key denial on
		// a non-Premium account, #311) only appears on go-librespot's stderr.
		// Attach it so the app's error message explains itself.
		hint := m.playDenialHint(play)
		switch {
		case isKeyDenialHint(hint):
			// Marked as a refused key, so no caller answers it with another
			// play (keydenied.go).
			m.forgiveRefusedRecall()
			return NewAudioKeyDeniedError(err, hint)
		case hint != "":
			return fmt.Errorf("%w: %s", err, hint)
		}
		return err
	}
	// shuffle_context is a no-op against an unloaded context (live: cold preset 6
	// then skipped to the deterministic 2nd track), so wait for the track to load.
	//
	// The engine loads off its player loop since the 2026-09 upstream merge:
	// /player/play answers once the context is resolved, and the track itself
	// lands seconds later. A load still running past the first wait gets a
	// second one; resuming or toggling shuffle before it lands is exactly the
	// race that left a recall silent (ST30 2026-10-10: the late load committed
	// "paused: true" 3.7 s after the resume, and the shuffle toggle was
	// superseded).
	loaded, busy, lost := m.waitContextLoaded(ctx, playAt, 5*time.Second)
	// A newer engine accepts the play and then refuses to load the track while
	// it backs off after a run of refused audio keys (keydenied.go). Nothing is
	// coming, and replaying from the top or waiting longer only asks again:
	// say why instead.
	if !loaded && m.engineKeyDeniedSince(playAt) {
		m.endRecallStaging(stagingGen)
		m.clearSkipCut()
		m.mu.Lock()
		m.clearRecallDisplayLocked()
		m.mu.Unlock()
		m.logger.Warn("spotify: the engine refused the recall while it waits after a run of refused audio keys", "uri", uri)
		m.forgiveRefusedRecall()
		return NewAudioKeyDeniedError(nil, keyDeniedBackoffHint)
	}
	// A failed seek does not end the load: the engine moves to the context's
	// first track and loads that. Asking for the top again here threw that load
	// away and started it over (ST30 2026-12-27: 5 s of an 8 s load, on a mix
	// Spotify had rebuilt). Only a play that also named a position is asked
	// again, because that position belongs to the missing track.
	_, withPosition := playReq["position"]
	if !loaded && busy && (!withPosition || !m.seekFailedSince(playAt)) {
		m.logger.Info("spotify: the engine is still loading the recalled track, waiting for it", "uri", uri)
		loaded, _, lost = m.waitContextLoaded(ctx, playAt, recallSlowLoadWait)
	}
	if lost {
		return m.reclaimLostLoad(ctx, uri, opts, resumeURI, seq, started, stagingGen)
	}
	// Belt-and-braces: stay paused even if this go-librespot build ignores the
	// paused flag in /player/play. Only now that the track has landed: sent
	// while the engine was still loading, it paused the PREVIOUS stream, which
	// cleared the engine's buffering flag (so the load looked finished) and
	// carried that stream's position into the new track's load ("passthrough
	// stream cannot seek to 30794ms", ST30 2026-10-10).
	_ = m.apiPost(ctx, "/player/pause", "")
	// A resume-point recall passes skip_to_uri to seek to the track the user last
	// heard from this context. On a volatile context (a Spotify auto-generated
	// Radio / Daily Mix playlist whose track set drifts between sessions) that track
	// is frequently gone; go-librespot logs "failed seeking to track in context ...
	// could not find track" and loads nothing, so the box attaches to a silent
	// stream, the firmware throws UpnpRcvdContentItemInWrongState and detaches: the
	// intermittent "preset plays no music" seen on tight boxes (ST30, 2026-07-14).
	// Detect it (no track loaded, or the seek-failure line since this play) and
	// re-issue WITHOUT skip_to_uri so playback starts from the top of the context
	// instead of stalling. Shuffle recalls never set skip_to_uri, so they are
	// unaffected.
	//
	// An engine that logged a committed load after the failed seek is already on
	// the context's first track, which is what the replay would ask for.
	seekFailed := resumeURI != "" && m.seekFailedSince(playAt)
	if seekFailed && loaded && !withPosition && m.loadCommittedSince(playAt) {
		m.logger.Info("spotify: resume track not found in context, the engine started it from the top", "uri", uri, "resumeTrack", resumeURI)
		m.resume.forget(uri, resumeURI)
	} else if resumeURI != "" && (!loaded || seekFailed) {
		// The point is stale for good (the track left the playlist): forget it,
		// or every later press pays for the failed seek and the second load
		// again (#1077: about 2 s on every press). Not when the load only
		// came to nothing because Spotify moved the session away while it
		// ran: the seek never got its answer, the song is still in the list,
		// and forgetting it made the key start from the top next time too
		// (#2534).
		movedAway := m.transferredAwaySince(playAt) && !m.seekFailedSince(playAt)
		m.logger.Warn("spotify: resume track not found in context, replaying from the top", "uri", uri, "resumeTrack", resumeURI, "sessionMovedAway", movedAway)
		if !movedAway {
			m.resume.forget(uri, resumeURI)
		}
		topReq := map[string]any{"uri": uri, "paused": true}
		if shuffleAtLoad {
			topReq["shuffle_context"] = opts.Shuffle
		}
		fromTop, _ := json.Marshal(topReq)
		topAt := time.Now()
		if err := m.apiPostC(ctx, m.playClient, "/player/play", string(fromTop)); err != nil {
			m.logger.Debug("spotify: replay-from-top after seek fail failed", "err", err)
		} else {
			ok, busy, lost := m.waitContextLoaded(ctx, topAt, 5*time.Second)
			if !ok && busy {
				_, _, lost = m.waitContextLoaded(ctx, topAt, recallSlowLoadWait)
			}
			if lost {
				return m.reclaimLostLoad(ctx, uri, opts, "", seq, started, stagingGen)
			}
			_ = m.apiPost(ctx, "/player/pause", "")
		}
	}
	// A shuffle recall first turns shuffle OFF explicitly: go-librespot's
	// ToggleShuffle is a no-op when the context is already shuffled, so a
	// repeated press of the same shuffle preset kept the OLD order and the
	// single skip below landed on the same track every time ("shuffle always
	// plays the same sequence", live Portable 2026-08-19). The off-then-on
	// round trip forces a re-shuffle with a fresh seed; on a freshly loaded
	// context the off half is a no-op and costs one cheap API call.
	//
	// None of this applies with shuffle at load: that play built a fresh list
	// in the asked-for order, a shuffled one with a fresh seed every time.
	if opts.Shuffle && !shuffleAtLoad {
		if err := m.apiPost(ctx, "/player/shuffle_context", `{"shuffle_context":false}`); err != nil {
			m.logger.Debug("spotify: shuffle_context pre-clear failed", "err", err)
		}
	}
	// Set shuffle EXPLICITLY to the desired state every recall. Setting it to
	// false is what clears a stale shuffle left on by a previous shuffled recall
	// (the cross-recall stickiness that made an unshuffled preset still shuffle
	// and the remote next jump to a random song).
	if !shuffleAtLoad {
		if err := m.apiPost(ctx, "/player/shuffle_context",
			fmt.Sprintf(`{"shuffle_context":%t}`, opts.Shuffle)); err != nil {
			m.logger.Debug("spotify: shuffle_context failed", "err", err, "shuffle", opts.Shuffle)
		}
	}
	m.setRepeat(ctx, opts.Repeat)
	if opts.Shuffle && !shuffleAtLoad {
		// shuffle_context only randomises the UPCOMING queue (the current track
		// stays the context's first), so one skip lands on a random track. Still
		// paused, so nothing reaches the speaker yet.
		first := m.currentTrackURI(ctx)
		if err := m.apiPost(ctx, "/player/next", ""); err != nil {
			m.logger.Debug("spotify: skip-to-random after shuffle failed", "err", err)
		} else if first != "" && !m.waitTrackChanged(ctx, first, shuffleSkipSettle) {
			// /player/next returns as soon as the engine has QUEUED the skip; the
			// pick itself loads in the background (about 3 s on the Portable). A
			// resume sent before that started the playlist's first track, and the
			// pick replaced it seconds later: every shuffle preset opened with the
			// same few seconds of the same song (live Portable 2026-10-07). Waiting
			// for the engine to report the pick removes that; past the cap the
			// recall plays anyway rather than stay silent.
			m.logger.Warn("spotify: shuffle pick not loaded within the wait, resuming anyway", "uri", uri, "wait", shuffleSkipSettle)
		}
	}
	// A Stop (or a newer recall) that came while this one was loading has the
	// last word. The load can take 15 s and more when Spotify throttles, and
	// resuming after the user's Stop left the engine playing to nobody, its
	// next track then counted as a new play and could pull the speaker back
	// (fleet roll 2026-10-18, ST30: Stop at 22:21:55, resume at 22:22:00).
	if m.recallStoppedSince(seq, started) {
		m.endRecallStaging(stagingGen)
		m.logger.Info("spotify: the recall was stopped or replaced while it loaded, not starting it", "uri", uri)
		return nil
	}
	// Resume: audio now flows, starting on the chosen track from its beginning.
	m.resumeRecall(ctx, uri, opts, seq, playAt, true, stagingGen)
	m.logger.Info("spotify: recall play", "uri", uri, "shuffle", opts.Shuffle, "resumeTrack", resumeURI != "", "shuffleAtLoad", shuffleAtLoad)
	// Debounce the will_play context change this recall triggers (this path
	// already drives the box separately, so no extra re-point needed).
	m.mu.Lock()
	m.stampQuietActivateLocked(time.Now())
	m.mu.Unlock()
	return nil
}

// resumeRecall is the one resume every recall route ends with (the cold
// reload, the warm same-context fast path, and through Play the soft and the
// hardware recall): it sends /player/resume and starts the background check
// that the engine really plays (confirmRecallPlaying). since is when the
// recall started; expectLoad says whether it loaded a track, whose commit the
// check then waits for. stagingGen is the cold recall's staging gate (0 for
// none), marked before the POST because the resume's BOS can beat the reply.
func (m *Manager) resumeRecall(ctx context.Context, uri string, opts PlayOptions, seq uint64, since time.Time, expectLoad bool, stagingGen uint64) {
	if stagingGen != 0 {
		m.markRecallStagingResumed(stagingGen)
		m.setRecallStage(seq, recallStarting)
	}
	if err := m.apiPost(ctx, "/player/resume", ""); err != nil {
		m.logger.Debug("spotify: resume after recall failed", "err", err)
		if stagingGen != 0 {
			// Nothing more of this recall is coming to be gated.
			m.endRecallStaging(stagingGen)
		}
	}
	// In the background: the hardware path points the box at the stream once
	// Play returns and must not wait for this. The timing is read here, not in
	// the goroutine: the check outlives the call, and a check still running
	// must not read the variables while a test shortens them for the next one.
	timing := recallConfirmTiming{window: recallConfirmWindow, poll: recallConfirmPoll, settle: recallResumeSettle}
	go m.confirmRecallPlaying(uri, opts, seq, since, time.Now(), expectLoad, stagingGen, timing)
}

// noteRecallStart records the song a recall of contextURI started on, once its
// resume check saw the engine play it.
func (m *Manager) noteRecallStart(contextURI, trackURI string) {
	if trackURI == "" {
		return
	}
	m.mu.Lock()
	m.recallStartContext, m.recallStartTrack = contextURI, trackURI
	m.mu.Unlock()
}

// recallStartFor is the song the newest recall of contextURI started on, ""
// when the newest recall was of another context or was never seen playing.
func (m *Manager) recallStartFor(contextURI string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recallStartContext != contextURI {
		return ""
	}
	return m.recallStartTrack
}

// recallSlowLoadWait is the second wait for a track load that is still running
// after the first five seconds (10.8 s seen on a slow ST10).
var recallSlowLoadWait = 8 * time.Second

// Resume confirmation after a cold recall. Vars so tests can shorten them.
var (
	// recallConfirmWindow bounds the whole confirmation. Long enough for a
	// late load to commit inside it (about 5 s after the resume on the ST30).
	recallConfirmWindow = 12 * time.Second
	// recallConfirmPoll is the /status poll step.
	recallConfirmPoll = 250 * time.Millisecond
	// recallResumeSettle is how long a resume gets to show before the engine
	// reporting "paused" counts as a lost resume.
	recallResumeSettle = time.Second
)

// recallResumeRetries caps the extra resumes one recall may send.
const recallResumeRetries = 2

// recallConfirmTiming is one resume check's copy of the three variables above.
type recallConfirmTiming struct {
	window, poll, settle time.Duration
}

// engineStatus is the part of go-librespot's /status a recall checks. The
// pointer fields stay nil on an engine build that does not report them, and
// a missing field never triggers a retry.
type engineStatus struct {
	Username       string `json:"username"`
	Paused         *bool  `json:"paused"`
	Buffering      *bool  `json:"buffering"`
	ShuffleContext *bool  `json:"shuffle_context"`
	Track          *struct {
		URI  string `json:"uri"`
		Name string `json:"name"`
	} `json:"track"`
}

func (m *Manager) readEngineStatus(ctx context.Context) (engineStatus, bool) {
	var st engineStatus
	data, err := m.apiGet(ctx, "/status")
	if err != nil || json.Unmarshal(data, &st) != nil {
		return st, false
	}
	return st, true
}

// engineLoadingSong asks an engine that just named no track again. loading:
// it is still fetching one, unlike an engine whose session Spotify moved away
// or whose load failed, which leaves buffering set with nothing coming.
// landed: the track arrived since.
func (m *Manager) engineLoadingSong(ctx context.Context) (landed, loading bool) {
	st, ok := m.readEngineStatus(ctx)
	if !ok {
		return false, false
	}
	if st.Track != nil && st.Track.Name != "" {
		return true, false
	}
	if st.Buffering == nil || !*st.Buffering {
		return false, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return false, !m.lastTransferAwayAt.After(m.lastLoadCommitAt) &&
		!m.lastTrackLoadFailAt.After(m.lastLoadCommitAt)
}

// confirmRecallPlaying checks that the engine really plays after a recall's
// resume, and resumes again (at most recallResumeRetries times) when it does
// not. The engine loads tracks off its player loop: a resume can land before
// the recalled track's load commits, and that load then commits paused, so
// the box attaches to a stream that never carries audio and gives up with
// ERROR_NO_DECODED_DATA (ST30, 2026-10-10, four switches in a row). A resume
// can also wake the PREVIOUS stream for the seconds until that load lands,
// which is why "playing" only counts once a load committed after since (when
// expectLoad), and why the check keeps watching for the rest of its window.
//
// A paused engine is resumed again when a load committed after the last
// resume (the late paused load), or when the last resume had a second to show
// and nothing has played since. A pause after confirmed playback with no new
// load is the listener's and is left alone. The check also re-applies the
// preset's shuffle setting if the engine dropped it, and stands down when a
// newer recall starts or the user stops. An engine whose /status does not
// report buffering (an older build) only gets the original one-shot check.
func (m *Manager) confirmRecallPlaying(uri string, opts PlayOptions, seq uint64, since, resumedAt time.Time, expectLoad bool, stagingGen uint64, timing recallConfirmTiming) {
	ctx, cancel := context.WithTimeout(context.Background(), timing.window+5*time.Second)
	defer cancel()
	deadline := time.Now().Add(timing.window)
	retries := 0
	lastResume := resumedAt
	shuffleFixed := false
	confirmed := false
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(timing.poll):
		}
		m.mu.Lock()
		superseded := m.recallSeq != seq || m.userStopAt.After(since)
		commitAt, commitPaused := m.lastLoadCommitAt, m.lastLoadCommitPaused
		m.mu.Unlock()
		if superseded {
			return
		}
		if !confirmed && m.transferredAwaySince(since) && !m.loadedAfterTransfer() {
			// This check decides about the transfer; the log hook's own
			// decision (busyaccount.go) stands down.
			if m.claimTransfer(m.lastTransferAt()) {
				_ = m.recallReclaim(context.Background(), uri, opts, seq, since)
			}
			return
		}
		st, ok := m.readEngineStatus(ctx)
		if !ok {
			continue
		}
		legacy := st.Buffering == nil
		if (st.Buffering != nil && *st.Buffering) || st.Track == nil || st.Track.Name == "" {
			continue // a load still running: its commit applies the resume, or shows it lost
		}
		loaded := legacy || !expectLoad || commitAt.After(since)
		if loaded && !shuffleFixed && st.ShuffleContext != nil && *st.ShuffleContext != opts.Shuffle {
			shuffleFixed = true
			m.logger.Warn("spotify: the engine dropped the recall's shuffle setting, setting it again",
				"uri", uri, "want", opts.Shuffle)
			_ = m.apiPost(ctx, "/player/shuffle_context", fmt.Sprintf(`{"shuffle_context":%t}`, opts.Shuffle))
		}
		if st.Paused == nil || !*st.Paused {
			if loaded && !confirmed {
				m.noteRecallStart(uri, st.Track.URI)
				m.noteRecallConfirmed(seq)
			}
			if legacy {
				return
			}
			if loaded && !confirmed {
				confirmed = true
				if retries > 0 {
					m.logger.Info("spotify: the engine plays after the extra resume", "uri", uri, "retries", retries)
				}
			}
			continue
		}
		// Paused.
		newLoad := commitAt.After(lastResume)
		if !loaded {
			continue // the recalled track has not landed yet
		}
		if confirmed && !newLoad {
			return // paused after it played, by someone else: leave it
		}
		if !newLoad && time.Since(lastResume) < timing.settle {
			continue
		}
		if retries >= recallResumeRetries {
			break
		}
		// The status read above takes a round trip; a recall abandoned or
		// stopped meanwhile paused the engine on purpose (AbandonRecall).
		// The look and the resume hold recallCmdMu together: checked alone,
		// an abandon landing between the look and the POST had its pause
		// overtaken by this resume, and the engine played to nobody.
		m.recallCmdMu.Lock()
		m.mu.Lock()
		superseded = m.recallSeq != seq || m.userStopAt.After(since)
		m.mu.Unlock()
		if superseded {
			m.recallCmdMu.Unlock()
			return
		}
		retries++
		m.logger.Warn("spotify: the engine is still paused after the recall's resume, resuming again",
			"uri", uri, "attempt", retries, "track", st.Track.URI, "loadLandedPaused", newLoad && commitPaused)
		if stagingGen != 0 {
			m.markRecallStagingResumed(stagingGen)
		}
		if m.beforeExtraResume != nil {
			m.beforeExtraResume()
		}
		if err := m.apiPost(ctx, "/player/resume", ""); err != nil {
			m.logger.Debug("spotify: extra resume failed", "err", err)
		}
		m.recallCmdMu.Unlock()
		lastResume = time.Now()
	}
	if !confirmed {
		m.logger.Warn("spotify: could not confirm that the recall plays", "uri", uri, "resumeRetries", retries)
	}
}

// replayWarm handles a recall of the context that is already loaded and
// streaming, without the paused reload staging. Shuffle preset: reseed
// (off->on, the fresh-order guarantee, live Portable 2026-08-19) plus one
// /player/next; the caller-armed recall cut then turns the resulting BOS into
// drop + re-anchor + boundary stamp, so the next track is audible in seconds.
// Resume preset: there is nothing to reload; clear the cut (no BOS is coming,
// an armed cut would drop the live audio) and just ensure shuffle is off and
// playback runs. Deliberate semantics change: re-pressing an already-playing
// resume preset no longer restarts the current track from 0:00.
//
// loading says the song to keep is still being fetched: its boundary is yet to
// come, so the cut a skip armed for it stays.
func (m *Manager) replayWarm(ctx context.Context, uri string, opts PlayOptions, seq uint64, loading bool) error {
	since := time.Now()
	m.setRecallStage(seq, recallStarting)
	// Same bookkeeping as the cold path: retarget the resume tracker and drop
	// the stale track so a late metadata event cannot corrupt the resume store.
	m.mu.Lock()
	m.lastContext = uri
	m.curTrackURI = ""
	m.mu.Unlock()
	// Pressing the key of the playlist that plays right now moves on to the
	// next track (Jens, 2026-10-16): resuming the same song only cut it off
	// for a moment. A paused engine is resumed where it stood instead, since
	// that press asks for the music back, not for another song.
	skipped := false
	if recallintent.KeepTrack(ctx) {
		// STR's own recall after a skip (webui spotifyRecoverAfterSkip): the
		// listener just picked this track with Next or Back, so it stays. No
		// reshuffle either, that would also move off it.
		if !loading {
			m.clearSkipCut()
		}
		m.logger.Info("spotify: warm recall keeps the playing track (STR's recovery after a skip, not a key press)", "uri", uri, "stillLoading", loading)
	} else if opts.Shuffle {
		_ = m.apiPost(ctx, "/player/shuffle_context", `{"shuffle_context":false}`)
		_ = m.apiPost(ctx, "/player/shuffle_context", `{"shuffle_context":true}`)
		_ = m.apiPost(ctx, "/player/next", "")
		skipped = true
	} else {
		_ = m.apiPost(ctx, "/player/shuffle_context", `{"shuffle_context":false}`)
		st, ok := m.readEngineStatus(ctx)
		paused := ok && st.Paused != nil && *st.Paused
		if since, double := recallintent.PressSince(ctx); paused && double && m.pausedBySwitchAwaySince(since) {
			// The second press of a double press whose row 1 is no Spotify
			// key: that first press paused the playing engine a moment ago to
			// switch away (SwitchedAway). The listener never paused anything,
			// the playlist played until the press, so this is a re-press of
			// the playing playlist like any other (Jens' ST30, 2026-11-22: the
			// song just went on).
			m.logger.Info("spotify: the engine is paused only because the first press switched away, moving on to the next track as on any re-press of the playing playlist", "uri", uri)
			paused = false
		}
		if paused {
			m.clearSkipCut()
		} else if err := m.apiPost(ctx, "/player/next", ""); err != nil {
			m.logger.Debug("spotify: next on a re-pressed key failed", "err", err)
			m.clearSkipCut()
		} else {
			skipped = true
		}
	}
	if !skipped && !loading {
		m.setRecallStage(seq, recallDone) // the song goes on, no boundary is coming
	}
	// The fast path exists to skip the cold staging, and it skipped this with
	// it: pressing the key while the same playlist already plays is exactly
	// when a listener expects the preset's own repeat setting to win.
	m.setRepeat(ctx, opts.Repeat)
	// No-op while playing; recovers an engine another controller paused. The
	// shared resume confirms it took; a shuffle press loads the pick, so the
	// check also waits for that load to commit.
	m.resumeRecall(ctx, uri, opts, seq, since, skipped, 0)
	m.logger.Info("spotify: warm same-context recall (fast path)", "uri", uri, "shuffle", opts.Shuffle, "repeat", opts.Repeat, "nextTrack", skipped)
	// Debounce the will_play repoint exactly like the cold path does.
	m.mu.Lock()
	m.stampQuietActivateLocked(time.Now())
	m.mu.Unlock()
	return nil
}

// setRepeat puts the engine's repeat state where the preset wants it.
//
// go-librespot has two switches: repeat_context loops the playlist, repeat_track
// loops the one song. A preset means the playlist, so repeat_track is cleared
// whenever repeat is asked for, or a session left on single-track repeat would
// play one song all evening and look like the feature is broken.
//
// Best-effort on purpose: an engine build without these endpoints must not fail
// a recall that is otherwise fine, so a miss is logged and the music plays.
func (m *Manager) setRepeat(ctx context.Context, on bool) {
	if err := m.apiPost(ctx, "/player/repeat_context",
		fmt.Sprintf(`{"repeat_context":%t}`, on)); err != nil {
		m.logger.Debug("spotify: repeat_context failed", "err", err, "repeat", on)
	}
	if on {
		if err := m.apiPost(ctx, "/player/repeat_track", `{"repeat_track":false}`); err != nil {
			m.logger.Debug("spotify: repeat_track clear failed", "err", err)
		}
	}
}

// waitContextLoaded polls go-librespot's /status until the track a recall
// asked for (at since) is loaded, or max elapses. Used by Play before
// shuffle_context, which is a no-op against an unloaded context, and before
// the resume. loaded is false if max/ctx elapsed first (a stalled context,
// e.g. a resume seek that found no track), so the caller can recover; busy
// reports whether the engine was still loading at the end.
//
// The engine loads off its player loop since the 2026-09 upstream merge, and
// until the new track lands /status names the PREVIOUS one (its track comes
// from the playing stream). Its buffering flag is not proof either: any event
// of the previous stream (a pause) clears it. So an engine that reports
// buffering must also have logged a committed load after since ("loaded
// track ..."). An engine that does not report buffering behaves as before:
// any loaded track counts.
//
// lost ends the wait early: Spotify moved the session away after since, and
// the engine, which drops a running load with the session, now holds no track
// and loads none. Nothing is coming then, and waiting on cost a key press 13 s
// (Portable 2026-12-31, the account was last used on another speaker). A load
// that still runs, or that landed after the transfer (#2534), is not lost.
func (m *Manager) waitContextLoaded(ctx context.Context, since time.Time, max time.Duration) (loaded, busy, lost bool) {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		// The engine refused this load outright (key-denial back-off,
		// keydenied.go): nothing is coming.
		if m.engineKeyDeniedSince(since) {
			return false, false, false
		}
		// Read before the status, so the status is newer than the transfer.
		moved := m.transferredAwaySince(since) && !m.loadedAfterTransfer()
		if st, ok := m.readEngineStatus(ctx); ok {
			m.mu.Lock()
			committed := m.lastLoadCommitAt.After(since)
			m.mu.Unlock()
			haveTrack := st.Track != nil && st.Track.Name != ""
			switch {
			case st.Buffering == nil:
				if haveTrack {
					return true, false, false
				}
			case !*st.Buffering && committed && haveTrack:
				return true, false, false
			case moved && !*st.Buffering && st.Track == nil:
				return false, false, true
			default:
				busy = *st.Buffering || !committed
			}
		}
		select {
		case <-ctx.Done():
			return false, busy, false
		case <-time.After(200 * time.Millisecond):
		}
	}
	return false, busy, false
}

// shuffleSkipSettle caps how long a shuffle recall waits for the engine to load
// its random pick before resuming. A var so tests can shorten it.
var shuffleSkipSettle = 5 * time.Second

// currentTrackURI is the uri of the track go-librespot has loaded, or "" when
// none is loaded or /status cannot be read.
func (m *Manager) currentTrackURI(ctx context.Context) string {
	data, err := m.apiGet(ctx, "/status")
	if err != nil {
		return ""
	}
	var st struct {
		Track *struct {
			URI string `json:"uri"`
		} `json:"track"`
	}
	if json.Unmarshal(data, &st) != nil || st.Track == nil {
		return ""
	}
	return st.Track.URI
}

// waitTrackChanged polls /status until the loaded track is no longer from (a
// skip has landed) or max elapses. Reports whether the change was seen.
func (m *Manager) waitTrackChanged(ctx context.Context, from string, max time.Duration) bool {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		if cur := m.currentTrackURI(ctx); cur != "" && cur != from {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(150 * time.Millisecond):
		}
	}
	return false
}

// transferredAwaySince reports whether Spotify moved this account's playback
// to another device after t.
func (m *Manager) transferredAwaySince(t time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastTransferAwayAt.After(t)
}

// loadedAfterTransfer reports whether the engine committed a track load after
// it last reported a transfer away: the session came back and this recall's
// own load landed in it.
//
// The reclaim below exists for a session that went astray and left the engine
// with nothing to play. A transfer that came while the recall was still
// loading, and that the recall's own load then outlasted, left nothing to take
// back. Taking it back anyway re-ran the recall over a playlist that was
// already playing, and the warm path, which reads that as the key pressed
// again, moved on to the next song a few seconds into the first (#2534,
// ST10 2026-12-17: "Chicago - demo" cut off after six seconds for the next
// track).
func (m *Manager) loadedAfterTransfer() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.lastTransferAwayAt.IsZero() && m.lastLoadCommitAt.After(m.lastTransferAwayAt)
}

// recallReclaimSettle is how long after a transfer a recall takes its session
// back at the latest, once the engine has a session again (about 2 s on a
// Portable). An engine that says it is ready (playback_ready) is not kept
// waiting for the rest of it, unless the engine named the device the session
// went to: a person who just pressed play there gets the full time to show up
// as playing. recallReclaimSignIn bounds the wait for an engine that is slow to
// sign back in. recallReclaimStarting is how long after the transfer another
// device that holds the session without playing may still be starting: another
// STR speaker loads for 5 to 8 s before it plays, and its key press is the newer
// one. Vars so tests can shorten them.
var (
	recallReclaimSettle   = 3 * time.Second
	recallReclaimSignIn   = 12 * time.Second
	recallReclaimStarting = 10 * time.Second
)

// waitSessionBack waits after a transfer until the engine can be asked who
// plays the account and can take a play again. That is its playback_ready; the
// user name in /status comes seconds before the cluster on a slow sign-in, and
// deciding then took the session from a phone nobody could see yet. An engine
// that never sent the event has to show its cluster. False when the recall was
// stopped or replaced, or the user chose something else (intents) meanwhile.
func (m *Manager) waitSessionBack(ctx context.Context, seq uint64, since time.Time, intents uint64) bool {
	for {
		m.mu.Lock()
		at, named, ready := m.lastTransferAwayAt, m.lastTransferNamed, m.engineReadyAt
		chosen := m.busy.intents != intents
		m.mu.Unlock()
		if chosen || m.recallStoppedSince(seq, since) || ctx.Err() != nil {
			return false
		}
		gone := time.Since(at)
		switch {
		case ready.After(at) && !named, gone >= recallReclaimSignIn:
			return true
		case gone >= recallReclaimSettle:
			back := ready.After(at)
			if ready.IsZero() {
				sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
				_, back = m.clusterBusy(sctx)
				cancel()
			}
			if back {
				return true
			}
		}
		time.Sleep(min(100*time.Millisecond, recallReclaimSettle))
	}
}

// reclaimLostLoad ends a recall whose load went with the session Spotify moved
// away: it decides about the transfer at once and, when nobody plays there,
// repeats the recall. The caller waits for the repeat as it waits for a load,
// so its own checks on the speaker start when the music can be there. track is
// the song the lost load was to start on, "" for none.
func (m *Manager) reclaimLostLoad(ctx context.Context, uri string, opts PlayOptions, track string, seq uint64, started time.Time, stagingGen uint64) error {
	m.endRecallStaging(stagingGen)
	at := m.lastTransferAt()
	m.logger.Info("spotify: Spotify moved the session away while the recalled track was loading, and the load is gone with it",
		"uri", uri, "sinceRecallMs", time.Since(started).Milliseconds())
	if !m.claimTransfer(at) {
		return nil
	}
	if opts.startTrack == "" {
		opts.startTrack = track
	}
	// The recall outlives a caller that stops waiting, as its check does. Not
	// STR's own last repeat: the app path's holds the lock of every other
	// command to the speaker (verifyRecall).
	if !recallintent.LastResort(ctx) {
		ctx = context.WithoutCancel(ctx)
	}
	return m.recallReclaim(ctx, uri, opts, seq, started)
}

// lastTransferAt is when the engine last reported a transfer away.
func (m *Manager) lastTransferAt() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastTransferAwayAt
}

// recallStoppedSince reports whether the recall with seq was replaced by a
// newer one, or the user stopped the speaker after it started at since.
func (m *Manager) recallStoppedSince(seq uint64, since time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.recallSeq != seq || m.userStopAt.After(since)
}

// recallYielded reports whether the newest recall left its session to another
// device that still plays the account, or may: who plays is asked again, since
// that device may have been paused meanwhile. One that holds the session without
// playing may be a speaker whose key is still loading, so it gets the time to
// start that recallReclaim gives it.
func (m *Manager) recallYielded(ctx context.Context) bool {
	m.mu.Lock()
	yielded := m.busy.yieldedSeq != 0 && m.busy.yieldedSeq == m.recallSeq
	account := m.busy.yieldedAccount
	m.mu.Unlock()
	if !yielded {
		return false
	}
	var ans busyAnswer
	for asked := time.Now(); ; time.Sleep(min(500*time.Millisecond, recallReclaimStarting)) {
		ans = m.accountBusyElsewhere(ctx, account, m.activeAccount(), true)
		if ctx.Err() != nil || m.startOvertaken(ctx) {
			return true
		}
		if !ans.loaded || time.Since(asked) >= recallReclaimStarting {
			break
		}
	}
	m.logger.Info("spotify: this start left the session to another device; asked again who plays the account",
		"verdict", ans.verdict.String(), "why", ans.why)
	return ans.verdict != busyNo
}

// recallReclaim handles a recall whose session Spotify moved to another device
// while the recall was still starting.
//
// When nothing plays on that device, the session merely went astray, and the
// press on this speaker is the newest wish: the recall is repeated once. Live
// 2026-10-16 a Portable's preset 6 lost its session two seconds into the
// recall when another speaker on the same account let go of it, resumed a
// session that was no longer there, and the speaker gave up after 30 silent
// seconds (3101).
//
// When the other device PLAYS the account, its owner started it there: taking
// it back would stop that person's music, so the recall never does. The
// speaker goes on with another free household account where the key allows it
// (busyaccount.go), and otherwise stays stopped. When nobody can be asked, a
// device the engine named is taken to be a person's and left alone too.
//
// A transfer after the recall played is decided by the log hook instead
// (busyaccount.go onTransferredAway); this check runs only until it is
// confirmed.
//
// It returns the error of the repeat, nil when there was none. base carries the
// start's values (startwanted.go), and a deadline only for STR's own last repeat.
func (m *Manager) recallReclaim(base context.Context, uri string, opts PlayOptions, seq uint64, since time.Time) error {
	if opts.reclaimed || opts.continued {
		m.logger.Warn("spotify: the recall lost its session to another device again, giving up",
			"uri", uri)
		return nil
	}
	// Whatever the user chose since the transfer, a radio key or AUX included, wins
	// over the take-back and over going on with another account.
	m.mu.Lock()
	intents := m.lastTransferIntents
	m.mu.Unlock()
	back := m.waitSessionBack(base, seq, since, intents)
	if m.recallStoppedSince(seq, since) || (back && m.loadedAfterTransfer()) {
		// Stopped, replaced, or something plays here again by now.
		return nil
	}
	if base.Err() != nil {
		return m.reclaimOutOfTime(base, uri)
	}
	if !back {
		return m.standDownFor(base, uri, m.reclaimEndedBy(base, intents))
	}
	m.mu.Lock()
	user, named := m.productUser, m.lastTransferNamed
	track := m.curTrackURI
	snap := takeoverSnapshot{account: user, uri: uri, opts: opts, fromRecall: true, playing: true,
		at: m.lastTransferAwayAt, intents: intents}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(base, takeoverBudget)
	defer cancel()
	// Asked whether or not the busy-account check is on: not taking a session
	// back from a device that plays it is a fix of its own. Only going on with
	// another account (continueWithOtherAccount) follows the switch.
	// A device the engine named is worth a few seconds of asking when the
	// engine cannot answer yet; a session that went to nobody is taken back
	// without that wait, as before.
	var ans busyAnswer
	for {
		if named {
			ans, _ = m.whoTookTheSession(ctx, snap)
		} else {
			ans = m.accountBusyElsewhere(patientWebPlayer(ctx), user, user, true)
		}
		// The questions can take seconds; the newest wish counts.
		if m.recallStoppedSince(seq, since) {
			return nil
		}
		if m.takeoverOverrun(snap) {
			return m.standDownFor(base, uri, m.reclaimEndedBy(base, intents))
		}
		if base.Err() != nil {
			return m.reclaimOutOfTime(base, uri)
		}
		if !ans.loaded || time.Since(snap.at) >= recallReclaimStarting {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !reclaimIsSafe(ans, named) {
		msg := "spotify: Spotify moved playback to another device that plays it now while this recall started; not taking it back"
		if ans.verdict == busyUnknown {
			msg = "spotify: Spotify moved playback to a named device while this recall started, and it could not be found out whether it plays; not taking it back"
		}
		m.logger.Info(msg,
			"uri", uri, "sinceRecallMs", time.Since(since).Milliseconds(), "verdict", ans.verdict.String(),
			"otherDevice", ans.deviceType, "deviceNamed", named, "account", anonymise.MaskAccount(user))
		if t := m.recallStartFor(uri); t != "" {
			track = t
		}
		snap.track = track
		m.mu.Lock()
		m.busy.yieldedSeq, m.busy.yieldedAccount = seq, user
		m.mu.Unlock()
		m.continueWithOtherAccount(ctx, snap, ans, 0)
		return nil
	}
	m.logger.Info("spotify: Spotify moved playback to another device while this recall started, taking it back",
		"uri", uri, "sinceRecallMs", time.Since(since).Milliseconds(), "verdict", ans.verdict.String(), "deviceNamed", named)
	opts.reclaimed = true
	// The repeat of a press is not a second press: it starts the song the
	// recall was on again, with a full load that claims the session back,
	// never the re-press fast path, which moves on to the next song.
	if track != "" && opts.startTrack == "" {
		opts.startTrack, opts.startPosMs = track, 0
	}
	pctx, pcancel := context.WithTimeout(recallintent.WithKeepTrack(base), 30*time.Second)
	defer pcancel()
	err := m.Play(pctx, uri, opts)
	if err != nil {
		m.logger.Warn("spotify: taking the recall back failed", "uri", uri, "err", err)
	}
	return err
}

// reclaimEndedBy names what ended a take-back: what was asked for since the
// start began, else the choice since the transfer, else a further transfer.
func (m *Manager) reclaimEndedBy(ctx context.Context, intents uint64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.startOfLocked(ctx) != m.busy.asked:
		return m.busy.askedBy
	case m.busy.intents != intents:
		return m.busy.choice
	}
	return "Spotify moved the session once more"
}

// reclaimOutOfTime ends a take-back whose caller's time is up.
func (m *Manager) reclaimOutOfTime(ctx context.Context, uri string) error {
	m.logger.Info("spotify: no time left to take the session back in this repeat", "uri", uri)
	return ctx.Err()
}

// loadCommittedSince reports whether the engine logged a finished track load
// after t. Engines that do not report buffering answer /status with the
// previous track, so a loaded track alone does not prove it is the new one.
func (m *Manager) loadCommittedSince(t time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastLoadCommitAt.After(t)
}

// seekFailedSince reports whether go-librespot logged a resume-seek failure
// ("could not find track") after t. Mirrors playDenialHint's one-beat retry: the
// stderr line lands right after /player/play returns, so give a slow pipe a moment
// before concluding the seek was fine.
func (m *Manager) seekFailedSince(t time.Time) bool {
	for attempt := 0; attempt < 2; attempt++ {
		m.mu.Lock()
		at := m.lastSeekFailAt
		m.mu.Unlock()
		if at.After(t) {
			return true
		}
		if attempt == 0 {
			time.Sleep(300 * time.Millisecond)
		}
	}
	return false
}

// Next and Prev skip tracks. Wired to the SoundTouch remote's next/prev keys:
// the box cannot skip a UPnP source itself (it emits QPLAY_SKIP_*_FAILED), so
// STR catches that and skips here instead. The new track reaches the box after
// its buffer drains.
func (m *Manager) Next(ctx context.Context) error { return m.apiPost(ctx, "/player/next", "") }
func (m *Manager) Prev(ctx context.Context) error { return m.apiPost(ctx, "/player/prev", "") }

// Pause and Resume mirror the obvious controls.
func (m *Manager) Pause(ctx context.Context) error {
	return m.apiPost(ctx, "/player/pause", "")
}

// AbandonRecall ends a recall the speaker never took and pauses the engine.
//
// A plain Pause was not enough: the recall's own background resume check
// (resumeRecall) was still inside its confirm window, read the pause as the
// engine landing paused, and resumed it 30 ms later ("the engine plays after
// the extra resume"). The engine then played the playlist to nobody, and on an
// account that is also in use on a phone it kept the playback away from that
// phone (live Portable 2026-10-22, three presses in a row). Bumping recallSeq
// stands that check down, and closing the recall window lets the drain treat
// the engine as idle again.
func (m *Manager) AbandonRecall(ctx context.Context) error {
	if m == nil {
		return nil
	}
	// Waits for an extra resume already on its way, so this pause is the
	// engine's last word (recallCmdMu).
	m.recallCmdMu.Lock()
	defer m.recallCmdMu.Unlock()
	m.mu.Lock()
	m.recallSeq++
	m.recallUntil = time.Time{}
	m.engineHotUntil = time.Time{}
	m.mu.Unlock()
	return m.Pause(ctx)
}

func (m *Manager) Resume(ctx context.Context) error {
	return m.apiPost(ctx, "/player/resume", "")
}

// SwitchedAway is called when the user deliberately points the box at a
// non-Spotify source (a radio preset, an ad-hoc station). It suppresses the #14
// auto-attach for a window so the still-connected go-librespot session does not
// yank the box back to Spotify, and pauses go-librespot so the playlist does not
// keep advancing silently in the background. Starting Spotify again from the app
// or recalling a Spotify preset un-pauses it. No-op when Spotify is not running.
func (m *Manager) SwitchedAway(ctx context.Context) {
	if m == nil {
		return
	}
	at := time.Now()
	m.mu.Lock()
	m.suppressActivateUntil = at.Add(10 * time.Second)
	m.noteUserIntentLocked("another source", true)
	running := m.sink != nil || m.cmd != nil
	// Whether the box was being fed audio right up to now: the engine played,
	// so the pause below is STR's and not the listener's (switchAwayPausedAt).
	playing := m.sink != nil && !m.sinkLastPageAt.IsZero() && at.Sub(m.sinkLastPageAt) < switchAwayPlayingWithin
	m.mu.Unlock()
	if !running {
		return
	}
	// Logged so a bundle shows the hand-off: without it, "Spotify came back
	// after I pressed another key" could not tell a missing switch-away from
	// one the engine ignored (#1065).
	if m.logger != nil {
		m.logger.Info("spotify: speaker switched to another source, pausing the engine and holding off auto-attach", "wasPlaying", playing)
	}
	if err := m.Pause(ctx); err != nil {
		m.logger.Debug("spotify: pause on source-switch failed", "err", err)
		return
	}
	if playing {
		m.mu.Lock()
		m.switchAwayPausedAt = at
		m.mu.Unlock()
	}
}

// switchAwayPlayingWithin is how recently the box must have been handed a
// page for SwitchedAway to count the engine as playing. A playing engine's
// pages reach the box at least every maxFlushAge.
const switchAwayPlayingWithin = 5 * time.Second

// pausedBySwitchAwaySince reports whether SwitchedAway paused a playing engine
// at or after t, i.e. whether a paused engine a recall finds now is paused
// only because the first half of the same press switched the speaker away.
func (m *Manager) pausedBySwitchAwaySince(t time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.switchAwayPausedAt.IsZero() && !m.switchAwayPausedAt.Before(t)
}

// PlayingContext returns the Spotify context URI (playlist/album) go-librespot is
// currently playing, or "" if none. The preset-save path uses it to decide when
// the live account is authoritative: saving a preset for the content that is
// playing right now should stamp the account that is actually playing it, even
// over a stale account carried in from an earlier save.
func (m *Manager) PlayingContext() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastContext
}

// restoreContextAfterRefusedPlayLocked puts back the context and song a recall
// replaced before its /player/play, once the engine has refused that play: the
// engine never left what it played, so neither may the speaker's memory of it.
// Only while nothing newer took over: a newer recall (seq) or a track change
// of the engine (which rewrites lastContext from its own will_play) already
// says what plays. Caller holds m.mu.
func (m *Manager) restoreContextAfterRefusedPlayLocked(uri string, seq uint64, prevContext, prevTrack string) {
	if m.recallSeq != seq || m.lastContext != uri {
		return
	}
	m.lastContext = prevContext
	if m.curTrackURI == "" {
		m.curTrackURI = prevTrack
	}
}

// ShufflingContext reports whether the live go-librespot session is currently
// playing its context shuffled, straight from GET /status. The preset-save
// path stamps this onto a Spotify preset saved from the running playback, so
// a playlist the user listens to shuffled recalls shuffled (a long-press save
// used to always produce a resume preset that replayed the identical order
// every press, live ST30 2026-08-19). False on any error: a failed read must
// never invent a shuffle preset.
func (m *Manager) ShufflingContext(ctx context.Context) bool {
	b, err := m.apiGet(ctx, "/status")
	if err != nil {
		return false
	}
	var st struct {
		ShuffleContext bool `json:"shuffle_context"`
	}
	if json.Unmarshal(b, &st) != nil {
		return false
	}
	return st.ShuffleContext
}

// RepeatingContext reports whether the live go-librespot session currently
// loops its context, straight from GET /status. The preset-save path stamps it
// onto a Spotify preset saved from the running playback, so a playlist the user
// listens to on repeat recalls on repeat instead of making him set it by hand in
// the Spotify app every evening (Patrick, 2026-09-09 and again on the 15th).
//
// Only repeat_context counts. repeat_track loops the single song, which is not
// what a playlist preset means, and the recall clears it for that reason.
// False on any error: a failed read must never invent a repeat preset.
func (m *Manager) RepeatingContext(ctx context.Context) bool {
	b, err := m.apiGet(ctx, "/status")
	if err != nil {
		return false
	}
	var st struct {
		RepeatContext bool `json:"repeat_context"`
	}
	if json.Unmarshal(b, &st) != nil {
		return false
	}
	return st.RepeatContext
}

// ErrNoSpotifySession is returned by PlayAccount when the speaker holds no live
// Spotify session and none could be re-established (no persisted credential, or
// the credential no longer authenticates, e.g. another controller took the
// account's single live session). The caller maps it to an actionable "tap this
// speaker in Spotify once" hint rather than letting the box buffer into nothing.
var ErrNoSpotifySession = errors.New("spotify: no live device session for recall")

// ErrSpotifyNotReachable is returned by PlayAccount when the speaker holds a
// login it can use but no live session came up within the wait: the network
// or Spotify's servers were not reachable yet (a DNS or TLS timeout right
// after a boot), or the engine was slow to start. Picking the speaker in the
// Spotify app does not help here, pressing the key again in a moment does
// (#2300: the press was told to tap the speaker in the app while the login
// was fine and the engine logged in six seconds later). Its text deliberately
// does not contain ErrNoSpotifySession's, so a caller that tells the two
// apart by wording cannot mistake one for the other.
var ErrSpotifyNotReachable = errors.New("spotify: not reachable yet, the speaker's login is there but no session came up in time")

// SessionActive reports whether go-librespot currently holds a live, authenticated
// device session (an active Connect device that can accept /player/play), as
// opposed to merely having a persisted credential on disk (LoggedIn). go-librespot
// auto-loads the persisted zeroconf credential at process start and re-auths on
// its own, but a cold start, a dropped AP connection (the "did not receive last
// pong ack" case), or a takeover can leave it momentarily logged out even though
// credentials.json exists. Recall checks this, not just LoggedIn.
func (m *Manager) SessionActive(ctx context.Context) bool {
	return m.currentUsername(ctx) != ""
}

// ensureSession makes go-librespot hold a live device session before a recall.
// No-op (true) when a session is already active. When a persisted credential
// exists but the session is dead (cold start / dropped AP), it restarts
// go-librespot so it reloads and re-authenticates from the cached credential,
// then waits (bounded) for an active session. Returns false when the box was
// never logged in, or when no session could be re-established within the window.
//
// Validated live on a taigan box: after an AP drop go-librespot logs "loading
// previously persisted zeroconf credentials" then "authenticated AP" with no
// fresh tap, which is exactly what this restart triggers. The one case it cannot
// recover is a credential invalidated by a takeover (Spotify's single-session
// rule); there it returns false and the caller shows the tap-once hint instead of
// looping restarts.
// ensureSessionWait bounds how long a recall waits for the restarted engine to
// log in. An ST10 took 3.6 s from launch to a Login5 session in the #2228
// bundle; one access point retry adds a few seconds, so 15 s leaves room
// without holding a press that cannot work for long.
const ensureSessionWait = 15 * time.Second

func (m *Manager) ensureSession(ctx context.Context) bool {
	return m.ensureSessionSince(ctx, time.Now()) == nil
}

// ensureSessionSince is ensureSession for a recall that began at began. An
// engine launched since ensureSessionWait before that moment is a fresh one,
// started for this press (an account switch) or just before it (the
// lost-session heal, a crash relaunch), and is given the full wait to log in
// instead of being restarted again. In #2300 one press restarted the engine
// twice: the second restart killed an engine that had logged in seven seconds
// earlier and was still opening its Connect link, and its replacement then
// hit a DNS timeout, so the press ended with nothing.
//
// It returns nil once a session is live, ErrNoSpotifySession when the speaker
// has no login a restart could use, and ErrSpotifyNotReachable when it has one
// but no session came up in time.
func (m *Manager) ensureSessionSince(ctx context.Context, began time.Time) error {
	if m.SessionActive(ctx) {
		return nil
	}
	if !m.hasUsableCredential() {
		// Never logged in, or only a login Spotify already refused: restarting
		// the engine cannot help, the answer is "tap this speaker once".
		return ErrNoSpotifySession
	}
	// A login the engine never reads cannot bring it up: put one where it
	// does before the restart, and restart even an engine that just started,
	// since that one came up with nothing to log in with.
	staged := m.stageStoredLoginIfNone()
	if !staged && !m.engineHasLogin() {
		// All that is stored are logins of accounts Spotify refuses here: a
		// restart would come up logged out.
		return ErrNoSpotifySession
	}
	if started, fresh := m.engineStartedSince(began.Add(-ensureSessionWait)); fresh && !staged {
		m.logger.Info("spotify: no live session yet, but the engine started moments ago; waiting for it to log in instead of restarting it again",
			"startedAgoMs", time.Since(started).Milliseconds())
	} else {
		m.logger.Warn("spotify: persisted credential present but no live session; restarting go-librespot to re-auth before recall")
		// Restarts a running engine, and starts one the supervise loop is
		// holding in a crash backoff; it then reloads the credential.
		m.RestartEngineNow()
	}
	deadline := time.Now().Add(ensureSessionWait)
wait:
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			break wait
		case <-time.After(500 * time.Millisecond):
		}
		if m.SessionActive(ctx) {
			m.logger.Info("spotify: live session re-established for recall")
			return nil
		}
	}
	// Spotify can refuse the login while the engine tries it (credreject.go
	// sets it aside); then it is a missing login after all.
	if !m.hasUsableCredential() {
		m.logger.Warn("spotify: could not re-establish a live session for recall, and the saved login is no longer usable")
		return ErrNoSpotifySession
	}
	m.logger.Warn("spotify: could not re-establish a live session for recall although the speaker has a login; Spotify is not reachable yet")
	return ErrSpotifyNotReachable
}

// engineStartedSince reports when the running engine was launched, and
// whether it is running and was launched at or after after. An engine that
// has exited (a crash, the supervise loop's backoff) is never fresh: it needs
// the restart to come back at all, unless that restart was asked for at or
// after after and no engine has started since: then the fresh engine is the
// one on its way, and a second restart would only kill it as it comes up
// (#2318: an account switch Spotify refused put the previous login back and
// restarted the engine for it a moment before ensureSession looked).
func (m *Manager) engineStartedSince(after time.Time) (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.restartAskedAt.Before(after) && !m.engineStartedAt.After(m.restartAskedAt) {
		return m.restartAskedAt, true
	}
	live := m.engineStartedAt.After(m.engineExitedAt)
	return m.engineStartedAt, live && !m.engineStartedAt.Before(after)
}

// CanRecall reports whether a Spotify preset recall can proceed: either
// go-librespot holds a LIVE session right now (SessionActive, e.g. the user just
// streamed to the box from their phone) OR a reusable credential is persisted on
// disk (LoggedIn, so ensureSession can restart go-librespot and re-auth from it).
//
// Recall must gate on this, NOT on LoggedIn alone. A box with a live-but-never-
// persisted zeroconf session (go-librespot authenticated the phone but wrote no
// credential to state.json) reports LoggedIn()==false yet plays Spotify fine;
// gating on LoggedIn alone refused recall on exactly such a box (Patrick, ST10
// rhino, 2026-06-24: streamed Spotify, go-librespot running, box flipped to
// source=SPOTIFY, yet the recall bailed "speaker not logged into Spotify"). Only
// when BOTH are false is the recall genuinely impossible, so the "tap this
// speaker in Spotify once" hint is correct. PlayAccount->ensureSession then
// handles the live vs cold-restart decision from here.
//
// The on-disk half asks hasUsableCredential, not LoggedIn: a login Spotify has
// already refused is on disk but cannot start anything, and counting it made a
// doomed recall report "playing" (credreject.go).
func (m *Manager) CanRecall(ctx context.Context) bool {
	return m.SessionActive(ctx) || m.hasUsableCredential()
}

// PlayAccount switches to the preset's account (if needed) then plays the URI
// with the given options (shuffle vs resume). This is the recall entry point
// used by both the hardware-button and the desktop/API paths, so both honour
// the preset's shuffle flag and the per-context resume point identically.
//
// A refused play of a key whose own account is a free one says so
// (keyaccountfree.go).
func (m *Manager) PlayAccount(ctx context.Context, uri, account string, opts PlayOptions) error {
	before := m.activeAccount()
	return m.keyAccountFree(ctx, account, before, m.playAccount(ctx, uri, account, opts))
}

func (m *Manager) playAccount(ctx context.Context, uri, account string, opts PlayOptions) (result error) {
	// ONE /status probe for the whole preamble. The diagnostic log line, the
	// account switch and the session gate each probed on their own, which on a
	// slow engine turned the recall preamble into three serial 5s-timeout
	// windows before /player/play was even sent (part of the 20+s same-preset
	// re-press, live Portable 2026-08-21).
	began := time.Now()
	ctx = m.withStartWanted(ctx)
	if recallintent.LastResort(ctx) && m.recallYielded(ctx) {
		m.logger.Info("spotify: this start left the session to the device that plays the account; not starting it again", "uri", uri)
		return ErrStartSuperseded
	}
	// Another account than the one signed in plays the key: the apps hear of a
	// refusal only when that one is refused too (refusalhold.go).
	var hold *refusalHold
	defer func() { m.endRefusalHold(ctx, hold, result) }()
	if m.switchesAccount(account, uri) {
		hold = m.beginRefusalHold()
	}
	cur := m.currentUsername(ctx)
	// Diagnostic: log the live session state at the recall boundary so a bundle
	// disambiguates "never logged in" vs "dead session" vs "playing fine" without
	// guesswork (every Spotify-recall investigation hit this blind spot).
	// Both accounts masked here, with the same token every other Spotify line
	// on this speaker uses for them, so the line reads against its neighbours
	// and the NAND log holds no account name (#2451).
	m.logger.Info("spotify: recall start", "uri", uri, "wantAccount", anonymise.MaskAccount(account),
		"sessionUser", anonymise.MaskAccount(cur), "loggedIn", m.LoggedIn())
	m.mu.Lock()
	m.recallTrackArmed = true
	m.refusalReplayFailedAt = time.Time{} // about an earlier press
	m.mu.Unlock()
	// The account choice, kept for the one replay with another account when
	// Spotify refuses the key's own account on this very press
	// (keyrefusedreplay.go).
	var choice keyAccountChoice
	// passedOver is the fallback choice a retry of the key's own account set
	// aside, the zero value when this press is no retry.
	var passedOver keyAccountChoice
	// withoutLogin: the key's account has no login here and the logged-in one
	// cannot stream (keywithoutlogin.go).
	withoutLogin := false
	// busySwitchFailed: the switch away from a busy account did not go through.
	busySwitchFailed := false
	if account != "" {
		// The key's own account, unless that account is known not to stream on
		// (STR) and another one is known to (keyaccount.go). The same choice
		// the recall gate made with PremiumRequiredForKeyWhy.
		active := cur
		if active == "" {
			active = m.activeAccount()
		}
		// The key holds its account's own list and the speaker has no login
		// of that account: under the logged-in one it would play that
		// person's list (keyaccountnologin.go). The gates refuse it before
		// the wake; this is the press that got past them.
		if name, missing := m.keyAccountWithoutLogin(account, uri, active); missing {
			m.logger.Info("spotify: the key holds its account's own list and the speaker has no login of that account; not playing it with another account",
				"uri", uri, "keyAccount", anonymise.MaskAccount(account), "loggedIn", anonymise.MaskAccount(active))
			m.clearSkipCut()
			return NewKeyAccountNoLoginError(name)
		}
		choice = m.chooseKeyAccount(account, uri, active)
		withoutLogin = choice.noLogin()
		if choice.kase == keyAcctNoLoginNoneWorks {
			choice.next = m.nextWithoutLogin(ctx, choice, true)
		}
		m.noteKeyAccountChoice(choice)
		if choice.next == withoutLoginAsk {
			m.clearSkipCut()
			return m.NewKeyLoginMissingError(account, nil)
		}
		// Once a day the key tries its own account again: a renewed Premium or
		// a lifted refusal is only ever seen by playing it (keyaccountretest.go).
		if m.ownAccountRetestDue(choice, time.Now()) {
			passedOver = choice
			choice = ownAccountChoice(choice)
			m.logger.Info("spotify: trying the key's own account again; it may stream by now (Premium renewed, refusal lifted)",
				"keyAccount", anonymise.MaskAccount(account), "passedOverAs", passedOver.reason,
				"usedInstead", anonymise.MaskAccount(passedOver.plays))
		}
		// The account it would play with is listening on another device:
		// another free household account plays the key instead, where the
		// key's list allows it (busyaccount.go).
		choice = m.avoidBusyKeyAccount(ctx, choice, uri)
		if choice.plays != account {
			passedOver = keyAccountChoice{} // not played with its own account: no retry
		}
		if m.startOvertaken(ctx) {
			return m.standDown(ctx, uri)
		}
		if choice.switchTo != "" {
			if choice.busy != "" {
				m.setAccountAside(choice.busy, choice.switchTo, false)
			}
			switched, err := m.switchAccountFrom(ctx, cur, choice.switchTo)
			if err != nil {
				m.logger.Warn("spotify: account switch failed, playing with current account", "account", anonymise.MaskAccount(choice.switchTo), "err", err)
			}
			busySwitchFailed = choice.busy != "" && (err != nil || !switched)
			if choice.busy == "" && err == nil && (switched || choice.plays == account) {
				// The key's account is the one logged in now, by choice.
				m.dropAccountAside("a key switched the account")
			}
		}
	}
	// Even with no account switch (single-account / already-active case), make sure
	// go-librespot actually holds a live session before /player/play. Otherwise the
	// box buffers forever and detaches: the "recall finds an empty account" failure
	// that works on a box with a live session but fails on one whose session went
	// cold. ensureSession restarts go-librespot to reload the persisted credential
	// for the cold/dropped case; a box that is genuinely not logged in (or whose
	// credential a takeover invalidated) yields ErrNoSpotifySession so the caller
	// shows the tap-once hint instead of silently playing nothing. A login that
	// is there but did not get a session in time yields ErrSpotifyNotReachable,
	// which asks for another press instead.
	if err := m.ensureSessionWith(ctx, cur, began); err != nil {
		// The recall aborts before /player/play, so no track boundary (BOS) is
		// coming: disarm the recall cut the entry point armed, or it would drop
		// whatever is still playing for up to 30s.
		m.clearSkipCut()
		return err
	}
	if busySwitchFailed {
		m.settleFailedBusySwitch(ctx, choice)
	}
	if account == "" {
		// A start that names no account (an app's, a key saved without one)
		// asks the same question for the account logged in now.
		if err := m.avoidBusyLoggedIn(ctx, cur, uri); err != nil {
			if !errors.Is(err, ErrStartSuperseded) {
				m.clearSkipCut() // not the newer start's cut
			}
			return err
		}
	}
	retry := passedOver.kase != ""
	// The same when another account plays the key once Spotify refuses this one.
	again := retry || m.refusalWouldReplay(account, uri, choice)
	if hold == nil && again {
		// The second try after "not reachable yet" also gets here: the account
		// the first one switched to counts as signed in by now.
		hold = m.beginRefusalHold()
	}
	if hold != nil {
		m.noteHeldPlay(hold, !again)
	}
	// A retry whose account the engine now reports as still free goes back to
	// the account the key used before, without asking Spotify for audio.
	if retry && (passedOver.reason == keyAcctFree || passedOver.reason == keyAcctOpen) &&
		m.retestPlanStillFree(ctx, account) {
		return m.playWithPassedOverChoice(ctx, uri, passedOver, opts, "plan still free")
	}
	run := m.engineRunNow()
	playAt := time.Now()
	err := m.playIfWanted(ctx, uri, opts)
	if errors.Is(err, ErrStartSuperseded) {
		return err
	}
	if replayed, rerr := m.replayKeyAfterOwnAccountRefused(ctx, uri, account, choice, run, opts, err); replayed {
		return rerr
	}
	if retry && IsAudioKeyDenied(err) && ctx.Err() == nil {
		// Spotify still refuses it, and no stored account took the replay:
		// the press plays the key the way it did before the retry.
		return m.playWithPassedOverChoice(ctx, uri, passedOver, opts, "audio key still refused")
	}
	if withoutLogin && IsAudioKeyDenied(err) && ctx.Err() == nil {
		return m.refusedWithoutLogin(ctx, account, err)
	}
	// The key's account has no login here and the account that played
	// instead could not open the key's list: said, not retried into a dead
	// stream (keyloginmissing.go).
	return m.keyLoginMissing(ctx, account, playAt, err)
}

// ensureSessionWith is ensureSession fed with an already-probed username, so
// the common warm recall (live session, no account restart) needs no extra
// /status round trip. Any restart since the probe (a cross-account switch)
// invalidates it, and the full ensureSession then re-verifies the session.
func (m *Manager) ensureSessionWith(ctx context.Context, cur string, began time.Time) error {
	if cur != "" && !m.recallRestartedRecently() {
		return nil
	}
	return m.ensureSessionSince(ctx, began)
}

// noteResume records the current track as the resume point for the current
// context, so a later default (non-shuffle) recall of that context continues on
// it. No-op during an in-flight recall (the track is still settling) and when
// the context or track URI is unknown. Called after every metadata/status
// update; the resume store itself ignores unchanged tracks, so this is cheap.
func (m *Manager) noteResume() {
	if m.resume == nil {
		return
	}
	// Take the recall-in-flight check and the context/track snapshot under one
	// lock, so the pair recorded is exactly the state at this instant (no
	// recheck-then-relock window). note() ignores an empty or non-spotify pair.
	m.mu.Lock()
	if time.Now().Before(m.recallUntil) {
		m.mu.Unlock()
		return
	}
	ctxURI, trackURI := m.lastContext, m.curTrackURI
	m.mu.Unlock()
	if ctxURI == "" || trackURI == "" {
		return
	}
	m.resume.note(ctxURI, trackURI)
}

// SetRecalling marks a preset recall as in progress for the next few seconds, so
// ServeOgg does not resume the old (mid-position) track when the box attaches;
// Play drives the new track from its start instead. Called at the very start of
// a recall, before the box attaches.
func (m *Manager) SetRecalling() { m.setRecalling(true) }

// setRecalling is SetRecalling; asked is false for Play's own mark, which is
// part of a start already asked for (startwanted.go).
func (m *Manager) setRecalling(asked bool) {
	m.mu.Lock()
	if asked {
		m.busy.starts++
	}
	// A recall is a new play intent: an earlier user stop no longer stands.
	m.clearUserStopLocked()
	m.noteUserIntentLocked("a newer Spotify start", asked)
	m.recallStage = recallLoading
	now := time.Now()
	if t := now.Add(recallWindow); t.After(m.recallUntil) {
		m.recallUntil = t
	}
	// Keep the engine playing across the whole recall + verify window (the
	// hardware verify re-points up to ~25 s after the press). A shorter window
	// than recallUntil would let the drain pause the engine mid-flap and strand
	// it again. See engineHotUntil. Not when the speaker has stopped taking
	// audio altogether (idleguard.go): the recall itself still runs, but the
	// engine is not kept racing for a box that never fetches (#1065).
	ok, warn := m.admitActivationLocked(now)
	if t := now.Add(30 * time.Second); ok && t.After(m.engineHotUntil) {
		m.engineHotUntil = t
	}
	m.mu.Unlock()
	if warn {
		m.warnIdleGuard("recall keep-alive")
	}
}

// recallStage is how far a recall got with the song it starts.
type recallStage int

const (
	recallLoading  recallStage = iota // whatever changes is the recall's doing
	recallStarting                    // the next boundary is its song's
	recallDone                        // its song plays, further changes are the listener's
)

// setRecallStage moves the recall with seq on; a newer one is left alone.
func (m *Manager) setRecallStage(seq uint64, st recallStage) {
	m.mu.Lock()
	if m.recallSeq == seq {
		m.recallStage = st
	}
	m.mu.Unlock()
}

// recallOwnsStreamLocked reports whether a song change now is a recall's own.
// The recall window outlasts the start by several seconds, and a skip made in
// the Spotify app right after it was taken for the recall's own song: the old
// one was played out before the new one was heard (Portable, 2026-12-31). mu
// held.
func (m *Manager) recallOwnsStreamLocked(now time.Time) bool {
	return m.recallStage != recallDone && now.Before(m.recallUntil)
}

// recallWindow is how long SetRecalling marks a recall as in flight. Play
// holds the window open past it until the recall has finished (see
// holdRecallWindow), so this is the floor for a recall that never reaches
// Play (an entry point that marks the recall and then fails its push).
const recallWindow = 8 * time.Second

// recallWindowMax caps how long Play may hold the recall window open, and
// recallWindowTail is how long the window stays open after Play returns: the
// resume's track start reaches the drain about a second after the POST.
const (
	recallWindowMax  = 45 * time.Second
	recallWindowTail = 5 * time.Second
)

// holdRecallWindow keeps the recall window open while Play runs, up to
// recallWindowMax, and returns the deadline it set for endRecallWindow.
func (m *Manager) holdRecallWindow() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := time.Now().Add(recallWindowMax)
	if t.After(m.recallUntil) {
		m.recallUntil = t
	}
	return m.recallUntil
}

// endRecallWindow shrinks the window held since start back to what it would
// have been for a fast recall (recallWindow from the press) or recallWindowTail
// from now, whichever is later. It only touches the window it set itself: a
// user stop that cleared it, or a newer recall that extended it, stands.
func (m *Manager) endRecallWindow(start, held time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.recallUntil.Equal(held) {
		return
	}
	m.recallUntil = start.Add(recallWindow)
	if t := time.Now().Add(recallWindowTail); t.After(m.recallUntil) {
		m.recallUntil = t
	}
}

// engineHot reports whether the drain should keep go-librespot playing even
// with no box sink attached (a recall is in flight; the box may be flapping
// through its own 1036 teardown and will re-attach shortly).
func (m *Manager) engineHot() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Now().Before(m.engineHotUntil)
}

// SuppressActivate holds maybeActivate/repointBox off for d, so STR does not
// auto-repoint the box at the Spotify stream during a window where a different,
// deliberate recovery is in flight. The hardware-skip recovery uses it: when the
// box runs its own failed native skip it tears the UPnP source down while
// go-librespot is still playing, which would otherwise trip maybeActivate into
// re-pointing the box at the slot-less stream and racing the clean slot recall
// (box then attaches mid-restart and wedges on a 3102 decoder error). Extends the
// window rather than shrinking it, so it never cuts an existing suppression short.
func (m *Manager) SuppressActivate(d time.Duration) {
	m.mu.Lock()
	if t := time.Now().Add(d); t.After(m.suppressActivateUntil) {
		m.suppressActivateUntil = t
	}
	m.mu.Unlock()
}

// ExpectReattach marks the NEXT box re-attach inside window as deliberate,
// caused by STR's own re-push, so ServeOgg's storm damping does not count it.
// The soft-skip re-push legitimately re-attaches as often as every 8 s, well
// inside the 20 s storm window; counting those grew the activate backoff and
// held the auto-repoint off for up to a minute after two ordinary skips.
// One-shot: a genuine INVALID_SOURCE storm re-attaches repeatedly and only
// the announced one is excused.
func (m *Manager) ExpectReattach(window time.Duration) {
	m.mu.Lock()
	m.expectReattachUntil = time.Now().Add(window)
	m.mu.Unlock()
}

// recalling reports whether a recall is currently in progress.
func (m *Manager) recalling() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Now().Before(m.recallUntil)
}

// recallRestartedRecently reports whether a cross-account SwitchAccount restarted
// go-librespot within the current recall window. ServeOgg uses it to resume the
// engine on a re-attach only for that case (the restart gap leaves it paused),
// while a same-account preset switch defers to Play and does not replay the old
// track. Scoped to the recall window so a stale restart never triggers it.
func (m *Manager) recallRestartedRecently() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.recallRestartAt.IsZero() && time.Since(m.recallRestartAt) < 10*time.Second
}

// SetOnActivate wires the callback that points the box at the Spotify stream
// when the user starts playback from the Spotify app while the box is on
// another source (#14).
func (m *Manager) SetOnActivate(f func(context.Context)) {
	m.mu.Lock()
	m.onActivate = f
	m.mu.Unlock()
}

// requestDrainRepause lets the drain pause the engine again while no speaker
// takes the stream (drainRepause).
func (m *Manager) requestDrainRepause() {
	m.mu.Lock()
	m.drainRepause = true
	m.mu.Unlock()
}

// maybeActivate fires onActivate when go-librespot has become active/playing but
// no box is attached to the Ogg stream (the box is on another source). Debounced
// so a burst of events triggers at most one box switch. No-op when a box is
// already attached (e.g. a normal preset recall already pointed it here).
func (m *Manager) maybeActivate() { m.maybeActivateFor(false) }

// maybeActivateFor is maybeActivate for an engine event; appPlay says the event
// is somebody starting playback in the Spotify app (appPlayIntent), which gets
// the speaker a fresh try past the no-audio guard.
func (m *Manager) maybeActivateFor(appPlay bool) {
	m.mu.Lock()
	cb := m.onActivate
	if cb == nil || m.sink != nil || time.Since(m.lastActivate) < 5*time.Second ||
		time.Now().Before(m.suppressActivateUntil) {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	if !appPlay && m.speakerHeldLocked(now) {
		// An announcement or the game has the speaker and puts this very
		// stream back itself (speakerhold.go).
		m.drainRepause = true
		m.mu.Unlock()
		m.logger.Info("spotify: the engine plays while an announcement or the game has the speaker, not switching the speaker over")
		return
	}
	forgiven := 0
	if appPlay {
		forgiven = m.forgiveForAppPlayLocked(now)
	}
	// The no-audio guard (idleguard.go): a speaker that accepted the last
	// switches and never fetched the stream gets no further ones, or every
	// track the engine finishes fires the next switch (#1065).
	ok, warn := m.admitActivationLocked(now)
	if !ok {
		// No speaker will be switched over for this play, so the engine must
		// not play on to nobody (#2204).
		m.drainRepause = true
		m.mu.Unlock()
		if warn {
			m.warnIdleGuard("auto-switch to Spotify")
		}
		return
	}
	m.lastActivate = time.Now()
	m.busy.activateFiredAt = m.lastActivate
	// A repause a refused attempt left for the drain would pause the engine
	// again before the speaker this switch points at has attached.
	m.drainRepause = false
	// A recall of STR's own that is still in flight records its play itself;
	// only a switch outside one is the Spotify app taking the speaker over.
	reason := ActivateTakeover
	if m.lastActivate.Before(m.recallUntil) {
		reason = ActivateRepoint
	}
	m.mu.Unlock()
	if forgiven > 0 {
		m.logger.Info("spotify: playback started in the Spotify app, giving the speaker a fresh try despite its earlier attempts without audio",
			"attempts", forgiven)
	}
	m.logger.Info("spotify: app playback detected with box on another source, switching box to Spotify stream")
	go cb(withActivateReason(context.Background(), reason))
}

// armRepoint applies the shared re-point debounces (activate callback wired,
// not within maybeActivate's window, not suppressed) and, when the re-point
// may fire, stamps them and returns the callback to run. Nil means stand down.
// skip says a skip in the Spotify app asks (lastSkipRepointLocked).
//
// It also keeps the engine playing across the re-point, exactly as
// SetRecalling does for a preset recall. The UPnP push the callback performs
// makes the box tear its current Ogg fetch down and open a new one; for the
// ~1 s in between there is no sink, and without this the drain takes its "no
// consumer" branch and PAUSES go-librespot. The box then re-attaches to a
// paused engine, gets the previous track's headers and no audio, and the Bose
// transport gives up 30 s later with AUDIO_ERROR_BAD_URL. That is the
// "Spotify stops after about half an hour" report: half an hour is simply how
// long an album runs before Spotify moves to the next context and triggers
// this path (field bundle 2026-07-27, seven boxes, every occurrence). PR #454
// closed the identical hole for hardware presets and missed this one.
func (m *Manager) armRepoint(skip bool) func(context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cb := m.onActivate
	last := m.lastActivate
	if skip {
		last = m.lastSkipRepointLocked()
	}
	if cb == nil || time.Since(last) < 5*time.Second ||
		time.Now().Before(m.suppressActivateUntil) || m.speakerHeldLocked(time.Now()) {
		return nil
	}
	m.lastActivate = time.Now()
	m.busy.activateFiredAt = m.lastActivate
	// The re-point itself goes ahead (a box that is attached and playing
	// needs it), only the keep-alive is subject to the no-audio guard.
	ok, warn := m.admitActivationLocked(m.lastActivate)
	if t := m.lastActivate.Add(30 * time.Second); ok && t.After(m.engineHotUntil) {
		m.engineHotUntil = t
	}
	if warn {
		// Logged under mu on purpose: this path returns with the lock held
		// by the deferred unlock, and the line is written once per trip.
		m.warnIdleGuard("re-point keep-alive")
	}
	return cb
}

// lastSkipRepointLocked is lastActivate as a skip's re-point sees it: without
// the stamps that re-pointed nothing. mu held.
func (m *Manager) lastSkipRepointLocked() time.Time {
	if !m.quietActivateAt.IsZero() && m.lastActivate.Equal(m.quietActivateAt) {
		return m.beforeQuietActivate
	}
	return m.lastActivate
}

// stampQuietActivateLocked starts the shared debounce without a re-point. mu
// held.
func (m *Manager) stampQuietActivateLocked(now time.Time) {
	m.beforeQuietActivate, m.quietActivateAt, m.lastActivate = m.lastSkipRepointLocked(), now, now
}

// repointForForeignSkip drops the box's buffered tail after a skip that came
// from the Spotify app itself (noteTrackBoundaryCut). It requires an attached
// sink on top of the shared debounces: a paused or detached box must not be
// forced back into playing by the push this triggers.
func (m *Manager) repointForForeignSkip() {
	m.mu.Lock()
	attached := m.sink != nil
	m.mu.Unlock()
	if !attached {
		return
	}
	cb := m.armRepoint(true)
	if cb == nil {
		return
	}
	go cb(withActivateReason(context.Background(), ActivateRepoint))
}

// repointBox re-points the box at the Spotify stream even if it is already
// attached, so a playlist switch from the app flushes the box buffer and plays
// the new stream promptly. Debounced and shares lastActivate with maybeActivate.
func (m *Manager) repointBox(from, to string) {
	cb := m.armRepoint(false)
	if cb == nil {
		return
	}
	// Name both contexts. This re-point tears the box's Ogg fetch down and
	// opens a new one, which the listener hears as the next song arriving
	// abruptly, so the first question about it is always "switched from what
	// to what?" and the line could not answer it. A generated radio playlist
	// running out and Spotify continuing under an autoplay context looks
	// identical here to somebody picking a new playlist in the app; the two
	// URIs tell them apart (live 2026-08-15 17:40:52).
	m.logger.Info("spotify: playlist context changed, re-pointing box to play the new stream",
		"fromContext", from, "toContext", to)
	reason := ActivateContextChange
	if m.recalling() {
		reason = ActivateRepoint
	}
	go cb(withActivateReason(context.Background(), reason))
}

// repointForPendingContext performs a re-point that will_play announced
// earlier, now that the announced track is actually playing.
//
// The split exists because will_play describes the NEXT track. On a generated
// radio playlist that announcement arrives while the current song still has
// time to run, and re-pointing there tore the box off the stream and made the
// engine start the announced track early: the listener heard the speaker skip
// on its own (live 2026-08-15 17:40:52). Acting on "playing" / "metadata"
// instead keeps a deliberate playlist switch from the app just as prompt,
// because those follow it within moments, while a prefetch announcement now
// costs nothing until the track really begins.
//
// Safe to call on every event: it does nothing when no re-point is held.
func (m *Manager) repointForPendingContext() {
	m.mu.Lock()
	from, to := m.pendingRepointFrom, m.pendingRepointTo
	m.pendingRepointFrom, m.pendingRepointTo = "", ""
	m.mu.Unlock()
	if to == "" {
		return
	}
	m.repointBox(from, to)
}
