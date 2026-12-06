package webui

// The early signal of a stereo pair or group master that waits for its partner
// on a Spotify start (#2228).
//
// Field trace (ST10 stereo pair, v1.12.1): a Spotify key pressed in the app
// while the pair was in standby. The first speaker attached the stream and
// filled its buffer, and from three seconds after the first audio its syslog
// said "ReadyToWrite Interrupted, bufferDepth: 355538, capSize: 352800" twice
// a second: a full buffer it did not play, because the second speaker never
// decoded the first frame (ERROR_NO_DECODED_DATA). The display showed
// "Loading, please wait" for 61 s, then the first speaker gave up
// (ERROR_SLAVE_PLAYBACK_FAILURE) and only that detach let STR's recovery
// start the key again, which played at once.
//
// The signal, all of it from events that already arrive:
//   - the speaker's syslog reports a FULL buffer (the boxlog reader hands every
//     such line over, boxlog/underrun.go);
//   - the speaker attached the Spotify stream between pairWaitAfterAttach and
//     pairWaitWindow ago and still holds it, and its buffer has stayed full
//     for pairWaitFullFor (a healthy pair fills the buffer for a moment too);
//   - then, once per attachment: the speaker leads a stereo pair or group,
//     and it reports BUFFERING_STATE. One zone read and one now-playing read
//     per episode, on the line that crosses the threshold. No timer, no poll.
//
// What it does: one log line per episode and an entry in the debug state
// (spotify_pair_wait), so bundles show how often and how early it fires.
// Whether starting the key again that early helps is not measured: the one
// trace shows a recall that worked after the first speaker let go, not one
// that lands while the second speaker is still stuck. So the action, the
// existing single clean rescue (runStuckBufRescue with every stand-down of
// its own), is behind pairWaitRescue and off until a pair on the bench has
// shown that it helps.

import (
	"sync"
	"time"
)

const (
	// pairWaitAfterAttach is how long after the attach a start counts as
	// stuck. The field pair had its full buffer 7 s after the attach; a
	// healthy start plays well within this.
	pairWaitAfterAttach = 12 * time.Second
	// pairWaitWindow is how long after the attach the signal still looks:
	// it is about the start, not about a stall in the middle of a song.
	pairWaitWindow = 20 * time.Second
	// pairWaitFullFor is how long the buffer must have reported full.
	pairWaitFullFor = 4 * time.Second
	// pairWaitKeep is how many episodes the debug state keeps.
	pairWaitKeep = 8
)

// pairWaitRescue switches the early rescue on. Off: the signal is logged and
// recorded only (see the file comment for why). Tests turn it on per server
// (Server.pairWaitRescueTest), never through a package variable.
const pairWaitRescue = false

// pairWaitRescueOn reports whether this server runs the early rescue.
func (s *Server) pairWaitRescueOn() bool { return pairWaitRescue || s.pairWaitRescueTest }

// PairWaitEpisode is one evaluated episode, for the debug state.
type PairWaitEpisode struct {
	At             time.Time `json:"at"`
	SecSinceAttach float64   `json:"secSinceAttach"`
	SecBufferFull  float64   `json:"secBufferFull"`
	FullLines      int       `json:"fullLines"`
	Facility       string    `json:"facility"`
	BufferDepth    int64     `json:"bufferDepth"`
	CapSize        int64     `json:"capSize"`
	// Verdict: "waiting-for-partner", or why it is not that ("not a pair or
	// group master", "playing", "standby").
	Verdict string `json:"verdict"`
	// PlayedSinceAttach: the speaker's bus reported PLAY_STATE since the
	// attach.
	PlayedSinceAttach bool `json:"playedSinceAttach"`
	// Action: "log-only", "rescue", or why the rescue stood down.
	Action string `json:"action,omitempty"`
}

// PairWaitSection is the spotify_pair_wait debug section.
type PairWaitSection struct {
	RescueEnabled bool              `json:"rescueEnabled"`
	Episodes      []PairWaitEpisode `json:"episodes"`
	// RecentPlayStates are the newest play states the speaker's bus
	// reported ("15:04:05.000 PLAY_STATE"), and LastSpotifyDetach the start
	// the newest Spotify detach ended: the evidence a recovery's "the
	// speaker never played it" rests on (spotify_unheard.go).
	RecentPlayStates  []string `json:"recentPlayStates"`
	LastSpotifyDetach string   `json:"lastSpotifyDetach,omitempty"`
}

// pairWaitStatesShown is how many play states the debug section shows.
const pairWaitStatesShown = 12

// pairWaitState is the episode being watched and the evaluated ones. Safe
// for concurrent use.
type pairWaitState struct {
	mu sync.Mutex
	// The attachment the current episode belongs to, when its buffer first
	// reported full, how many full lines came, and whether it was evaluated.
	attachAt  time.Time
	firstFull time.Time
	lines     int
	checked   bool
	episodes  []PairWaitEpisode
}

// pairWaitCandidate is an episode that crossed the thresholds.
type pairWaitCandidate struct {
	attachAt, firstFull, at time.Time
	lines                   int
	facility                string
	depth, capSize          int64
}

// pairWaitAdmit is the cheap part of the signal, under the state's lock: it
// counts the full line and reports the candidate when this line crosses the
// thresholds of a not yet evaluated episode.
func (p *pairWaitState) admit(attachAt, at time.Time, facility string, depth, capSize int64) (pairWaitCandidate, bool) {
	since := at.Sub(attachAt)
	if since < 0 || since > pairWaitWindow {
		return pairWaitCandidate{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.attachAt.Equal(attachAt) {
		p.attachAt, p.firstFull, p.lines, p.checked = attachAt, at, 0, false
	}
	p.lines++
	if p.checked || since < pairWaitAfterAttach || at.Sub(p.firstFull) < pairWaitFullFor {
		return pairWaitCandidate{}, false
	}
	p.checked = true
	return pairWaitCandidate{
		attachAt: attachAt, firstFull: p.firstFull, at: at, lines: p.lines,
		facility: facility, depth: depth, capSize: capSize,
	}, true
}

func (p *pairWaitState) record(ep PairWaitEpisode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.episodes = append(p.episodes, ep)
	if n := len(p.episodes); n > pairWaitKeep {
		p.episodes = append(p.episodes[:0], p.episodes[n-pairWaitKeep:]...)
	}
}

// NoteBoxBufferFull takes one "ReadyToWrite Interrupted" line of the
// speaker's syslog (boxlog.Underrun). It runs on the log reader's goroutine:
// the cheap checks run here, the one evaluation per episode in the
// background.
func (s *Server) NoteBoxBufferFull(at time.Time, facility string, depth, capSize int64) {
	if capSize <= 0 || depth < capSize || s.spotifyLastAttach == nil {
		return
	}
	attachAt, attached := s.spotifyLastAttach()
	if !attached || attachAt.IsZero() {
		return
	}
	c, ok := s.pairWait.admit(attachAt, at, facility, depth, capSize)
	if !ok {
		return
	}
	go s.evalPairWait(c)
}

// pairMaster reports whether the speaker leads a stereo pair or a group.
func (s *Server) pairMaster() (bool, string) {
	if s.pairMasterFn != nil {
		return s.pairMasterFn()
	}
	if !s.boxInZone() {
		return false, "not in a pair or group"
	}
	if follower, why := s.zonePushWouldFightGroup(); follower {
		return false, why
	}
	return true, ""
}

// evalPairWait decides an episode that crossed the thresholds, logs a stuck
// one and, when switched on, starts the early rescue.
func (s *Server) evalPairWait(c pairWaitCandidate) {
	ep := PairWaitEpisode{
		At:             c.at,
		SecSinceAttach: round1(c.at.Sub(c.attachAt).Seconds()),
		SecBufferFull:  round1(c.at.Sub(c.firstFull).Seconds()),
		FullLines:      c.lines,
		Facility:       c.facility,
		BufferDepth:    c.depth,
		CapSize:        c.capSize,
	}
	entries, wrapped := s.playStatusLog.snapshot()
	ep.PlayedSinceAttach, _ = startHeard(entries, wrapped, c.attachAt, time.Now())
	master, why := s.pairMaster()
	if !master {
		ep.Verdict = why
		s.pairWait.record(ep)
		s.logger.Debug("spotify: full buffer after a Spotify start, not a pair or group master", "why", why)
		return
	}
	standby, _, buffering := s.boxPlayStateDetail()
	switch {
	case standby:
		ep.Verdict = "standby"
	case !buffering:
		ep.Verdict = "playing"
	default:
		ep.Verdict = "waiting-for-partner"
	}
	if ep.Verdict != "waiting-for-partner" {
		s.pairWait.record(ep)
		s.logger.Debug("spotify: full buffer after a Spotify start, but the speaker is not stuck", "verdict", ep.Verdict)
		return
	}
	ep.Action = "log-only"
	if s.pairWaitRescueOn() {
		ep.Action = s.pairWaitRescueGate()
	}
	s.pairWait.record(ep)
	s.logger.Warn("spotify: pair master is waiting for its partner",
		"secSinceAttach", ep.SecSinceAttach, "secBufferFull", ep.SecBufferFull, "fullLines", ep.FullLines,
		"facility", ep.Facility, "bufferDepth", ep.BufferDepth, "capSize", ep.CapSize,
		"playedSinceAttach", ep.PlayedSinceAttach, "action", ep.Action)
	if ep.Action != "rescue" {
		return
	}
	defer s.play.releaseRePush()
	s.runStuckBufRescue(c.attachAt)
}

// pairWaitRescueGate takes the drop-recovery latch for the early rescue, or
// says why the rescue stands down. "rescue" means the caller owns the latch
// and must release it.
func (s *Server) pairWaitRescueGate() string {
	if s.userPlayedRecently() {
		// The press's own verify still owns the retry (maybeRePush).
		return "stood down: the key press still owns its retry"
	}
	if !s.play.tryClaimRePush() {
		return "stood down: a recovery is already running"
	}
	return "rescue"
}

// PairWaitSnapshot is the spotify_pair_wait debug section: whether the early
// rescue is on, the newest evaluated episodes, oldest first, and the play
// states the unheard-start check reads.
func (s *Server) PairWaitSnapshot() any {
	s.pairWait.mu.Lock()
	sec := PairWaitSection{
		RescueEnabled: s.pairWaitRescueOn(),
		Episodes:      append([]PairWaitEpisode{}, s.pairWait.episodes...),
	}
	s.pairWait.mu.Unlock()
	entries, _ := s.playStatusLog.snapshot()
	if n := len(entries); n > pairWaitStatesShown {
		entries = entries[n-pairWaitStatesShown:]
	}
	sec.RecentPlayStates = make([]string, 0, len(entries))
	for _, e := range entries {
		sec.RecentPlayStates = append(sec.RecentPlayStates, e.at.Format("15:04:05.000")+" "+e.status)
	}
	if attachAt, at := s.playStatusLog.lastDetach(); !at.IsZero() {
		sec.LastSpotifyDetach = attachAt.Format("15:04:05.000") + " to " + at.Format("15:04:05.000")
	}
	return sec
}

func round1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }
