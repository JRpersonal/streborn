package webui

// The refusal latch's feeds beyond the recall verify, and its NAND copy.
//
// Field case #2451 (ST20 sm2, FW 27.0.6, v1.15.0): from 16:54 the speaker
// answered every Spotify key with 1036 UNABLE_TO_PROCESS_NOT_LOGGED_IN and never
// took the stream, the Spotify engine's no-audio guard gave up on it, and a 1036
// storm built up to six rejections. No hint ever reached the app: the hardware
// Spotify verify gave up without counting a strike, the engine's verdict fed
// nothing, and an agent update at 17:02 wiped the storm count. That evening the
// same speaker refused three more presses and the Spotify app's play, the owner
// gave up and used the speaker's native Spotify. A soft restart clears the
// state. Now every one of those failures counts toward the same restart hint,
// and the count survives an agent restart.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/JRpersonal/streborn/internal/atomicfile"
)

// Strike kinds fed from outside the recall verify. The bundle names them.
const (
	// RefusalKindSpotifyRecall is a Spotify key the speaker refused (1036)
	// and never played, after the hardware verify's retries.
	RefusalKindSpotifyRecall = "spotify-recall"
	// RefusalKindSpotifyGuard is the Spotify engine's verdict that the
	// speaker has not taken any audio after repeated attempts (idleguard.go).
	RefusalKindSpotifyGuard = "spotify-guard"
)

// refusalEpisodeWindow is how close the Spotify engine's no-audio verdict and a
// recall verdict must land to be one failed play seen from two sides. A single
// refused Spotify key trips both: the engine's guard closes on the verify's
// second re-point (~10 s after the press), the verify gives up ~10 s later.
// Counted twice, ONE failed press would latch the hint, and a single odd
// failure is exactly what the two-strike rule keeps quiet. Wide enough for the
// soft verify's stand-down plus its confirmation look (~45 s).
const refusalEpisodeWindow = 90 * time.Second

// sameRefusalEpisode reports whether a strike of kind at now repeats the
// previous strike's failed play: one of the two is the engine's no-audio
// verdict and the other is not, inside refusalEpisodeWindow. Two recall
// verdicts are always two presses, and two engine verdicts cannot come this
// close (the guard re-arms only after two quiet minutes or delivered audio).
func sameRefusalEpisode(prevKind, kind string, prevAt, now time.Time) bool {
	if prevAt.IsZero() || prevKind == "" {
		return false
	}
	gap := now.Sub(prevAt)
	if gap < 0 || gap >= refusalEpisodeWindow {
		return false
	}
	return (prevKind == RefusalKindSpotifyGuard) != (kind == RefusalKindSpotifyGuard)
}

// refusalPlayProof is how long the speaker must hold STR's Spotify stream
// before that counts as playing again. A refusing speaker can attach for a
// few seconds during its re-login bounce and drop without audio (LoginErrorSince),
// so a bare attach proves nothing; half a minute on the stream does.
const refusalPlayProof = 30 * time.Second

// refusalPlaybackProof reports whether a Spotify attachment proves the speaker
// plays STR's stream again: it is still attached, it attached after the last
// strike, and it has held on for refusalPlayProof.
func refusalPlaybackProof(attached bool, attachAt, lastStrike, now time.Time) bool {
	if !attached || attachAt.IsZero() || lastStrike.IsZero() || !attachAt.After(lastStrike) {
		return false
	}
	return now.Sub(attachAt) >= refusalPlayProof
}

// NoteSpeakerRefusedStream counts a refusal seen outside the recall verify: a
// Spotify key the speaker refused (RefusalKindSpotifyRecall, from the hardware
// verify) or the Spotify engine's no-audio verdict (RefusalKindSpotifyGuard).
// Both are about the speaker not taking STR's stream, the cure is the same soft
// restart, so they join the one latch (noteRefusalStrike).
func (s *Server) NoteSpeakerRefusedStream(kind string) {
	if kind == "" {
		kind = "stream"
	}
	s.noteRefusalStrike(kind)
}

// loginRefusalConfirm is how long an app play the verify stood down for (the
// speaker answered 1036) gets to start after all before it counts as refused.
// A variable so the tests do not wait for real seconds.
var loginRefusalConfirm = 20 * time.Second

// confirmRefusedRecall is the verify's last look at an app play it stood down
// for because the speaker refused it as not signed in. The stand-down is right
// (re-pushing into a 1036 flaps the source), but it used to end the verify
// without a verdict, so app plays the speaker refused never counted toward the
// restart hint at all. A 1036 around a wake that then plays (the routine race)
// is seen playing here and clears the latch instead.
func (s *Server) confirmRefusedRecall(gen uint64, started time.Time, expectedLocation string, working func() bool) {
	time.Sleep(loginRefusalConfirm)
	if reason := s.recallStandDownReason(gen, started); reason != "" {
		return
	}
	if working != nil && working() {
		s.NoteBoxHealthy()
		return
	}
	if location, busy := s.boxPlayLocation(); busy && recallLocationMatches(expectedLocation, location) {
		s.NoteBoxHealthy()
		return
	}
	if s.stationRefusedRecently() {
		return
	}
	s.logger.Warn("recall verify: the speaker refused this play as not signed in and still plays nothing; counting it toward the restart hint")
	s.noteRefusalStrike("login")
}

// refusalStateFile is the NAND file of the refusal count, next to the play
// record.
const refusalStateFile = "recall-refusal.json"

// persistedRefusal is the refusal latch as kept on NAND.
type persistedRefusal struct {
	Strikes    int       `json:"strikes"`
	Latched    bool      `json:"latched,omitempty"`
	Since      time.Time `json:"since,omitzero"`
	LastStrike time.Time `json:"lastStrike"`
	LastKind   string    `json:"lastKind,omitempty"`
}

// refusalStatePath is where the refusal count lives, "" when the play record
// is not persisted either (tests, a box without a NAND path).
func (s *Server) refusalStatePath() string {
	if s.lastPlayPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.lastPlayPath), refusalStateFile)
}

// persistRefusalLocked writes the refusal latch to NAND, or removes the file
// when there is nothing to keep. Called only when the state changes (a strike,
// a latch, a clear), which is rare, so it costs no flash wear worth counting.
// Caller holds s.refusal.mu. Best-effort.
func (s *Server) persistRefusalLocked() {
	path := s.refusalStatePath()
	if path == "" {
		return
	}
	r := &s.refusal
	if r.strikes == 0 && !r.latched {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			s.logger.Debug("recall refusal: could not remove the kept count", "err", err)
		}
		return
	}
	b, err := json.Marshal(persistedRefusal{Strikes: r.strikes, Latched: r.latched, Since: r.since,
		LastStrike: r.lastStrike, LastKind: r.lastKind})
	if err != nil {
		return
	}
	if err := atomicfile.WriteFile(path, b, 0o644); err != nil {
		s.logger.Warn("recall refusal: could not keep the count on NAND", "err", err)
	}
}

// loadRefusal brings the refusal count back at agent start. A count whose last
// strike is older than refusalDecay is over anyway, and one stamped in the
// future means the clock jumped (a plug pull resets the speaker's clock): both
// are dropped rather than trusted.
func (s *Server) loadRefusal() {
	path := s.refusalStatePath()
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var p persistedRefusal
	if json.Unmarshal(b, &p) != nil || p.Strikes <= 0 || p.LastStrike.IsZero() {
		_ = os.Remove(path)
		return
	}
	age := time.Since(p.LastStrike)
	if age < 0 || age >= refusalDecay {
		_ = os.Remove(path)
		return
	}
	s.refusal.mu.Lock()
	s.refusal.strikes = p.Strikes
	s.refusal.latched = p.Latched
	s.refusal.since = p.Since
	s.refusal.lastStrike = p.LastStrike
	s.refusal.lastKind = p.LastKind
	s.refusal.mu.Unlock()
	s.logger.Info("recall refusal: the count from before the agent restart is back",
		"strikes", p.Strikes, "latched", p.Latched, "lastKind", p.LastKind, "ageSec", int(age.Seconds()))
}
