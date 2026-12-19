package webui

// stationvolume.go: a speaker remembers how much louder or quieter its owner
// likes each station, and starts that station there next time (Ideas
// discussion #1458, which also covers #1323, an own volume per preset key).
//
// Stations differ a lot in loudness: one needs 30, the next 18 for the same
// room. Measuring loudness in the stream would mean decoding audio on the
// speaker, which an ST10 cannot spare. So the speaker learns from its owner
// instead: the correction they make right after a station starts IS the
// station's offset.
//
// How it works, all of it event-driven (no poll, no periodic timer):
//
//   - A station start is every play STR records (recordLastPlay: an app or
//     phone play, a preset key, the firmware's own native preset). The
//     station is its stream URL normalised (stationVolumeKey), so a station
//     saved on another key, or played from the search, is the same station.
//     Library files, queues and Spotify are no stations and are left alone.
//   - "Playback actually started" is the speaker's own bus reporting
//     PLAY_STATE for that station. From there the learning window runs. A
//     volume change a person makes inside it corrects the station; one made
//     later is the listener's mood and is ignored.
//   - When the window closes (a one-shot timer armed only by a correction, or
//     earlier when the station is replaced or the speaker switched off) the
//     correction is folded into the stored offset: the first one is taken as
//     it is, every later one moves the offset halfway towards it, and the
//     offset is held within +-stationVolumeMaxOffset steps.
//   - On the next start of the same station the stored offset is applied
//     once: a single volume write shortly after playback started, held to the
//     maximum volume.
//
// The offset is relative to the listener's own level, not to whatever the
// speaker plays at. When a station that is turned up 6 is followed by one
// that needs nothing, the second one must not inherit the 6. So the agent
// keeps the station's share of the current level (stationVolumeState.share):
// what it applied, plus a correction it accepted for the station. The
// listener's level is the speaker's level minus that share, and every start
// goes to that level plus the new station's offset. A change outside the
// window moves the listener's level and leaves the share alone. An absolute
// level somebody else sets (the start volume, an alarm, a wake restore, a
// group) is the listener's level by definition and clears the share, and so
// do a stop, standby and another input: a share is only ever carried from
// one station straight to the next.
//
// Field-tested limits (PR #2194, a Portable woken by a play at 30 and held
// at 2 by hand two seconds later, which taught the station -15 and left a
// share of -15 that would have started the next station at 17):
//
//   - Only a start on a speaker that was already on teaches anything. A
//     correction right after a wake (any wake: a key, an app play, Spotify,
//     an alarm) or after a level a wake restore or the firmware set is about
//     the wake's level, not the station.
//   - A single correction of more than stationVolumeMaxCorrection steps is
//     about the room, not the station, and is ignored. Offsets are held to
//     +-stationVolumeMaxOffset.
//   - The one write never raises the level by more than stationVolumeMaxRaise
//     steps, neither against the level at the write nor against the level
//     before the start, and never above the maximum volume. Turning down is
//     always allowed.
//
// Who counts as "a person": every level frame that no STR writer explains
// (noteOwnVolumeWrite marks each of the agent's own writes, and the frame
// that echoes one is recognised), plus the app's and the phone page's volume
// slider (handleBoxVolume), which reaches the speaker through the agent and
// is therefore an own write at the frame level. A write another agent makes
// on this one for a group (stationVolumePeerHeader) never counts. Neither
// does a frame while STR holds the level for a wake, nor the firmware's own
// level changes in the first seconds after standby.
//
// Interplay:
//
//   - The start volume and the alarm volume win. A start that switched the
//     speaker on while a start volume is configured keeps the start volume;
//     an alarm keeps the alarm level. Both log why the offset was not
//     applied.
//   - A muted wake for a new play (newplaywake.go) puts its level back in one
//     write. Without a start volume that is the level from before standby,
//     the same base an awake station switch has, so the offset rides on that
//     single write (stationVolumeWakeTarget) instead of a second one later.
//   - Groups and stereo pairs are skipped in v1, applying and learning alike,
//     and the log says so: one member's offset would move the whole group's
//     balance.
//   - A home theater console (CineMate, Lifestyle) is left alone entirely
//     (#2591): its one level is shared with the TV, so an offset of -6 for a
//     station lowered the TV too, and since the TV keeps its level on
//     power-on the level ratcheted down across station, TV and standby
//     cycles. On a console no start opens a session, so nothing is applied
//     and nothing is learned. Stored offsets stay on NAND untouched, so they
//     come back if the speaker is ever used without the console.
//
// NAND: one small JSON file, written atomically, only when an offset really
// changed, debounced, and bounded to stationVolumeMaxStations entries (the
// least recently used goes first).

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/boxapi"
)

const (
	// defaultStationVolumePath is the NAND file holding the learned offsets.
	defaultStationVolumePath = "/mnt/nv/streborn/station-volume.json"
	// stationVolumeMaxOffset bounds an offset in volume steps (0..100 scale).
	// A station that needs more than this is not one a level fixes.
	stationVolumeMaxOffset = 8
	// stationVolumeMaxCorrection is the largest single correction that is
	// about the station. More than that is the room or the listener.
	stationVolumeMaxCorrection = 8
	// stationVolumeMaxRaise is the most the one write of a start may turn
	// the speaker up.
	stationVolumeMaxRaise = 6
	// stationVolumeWakeQuiet is how long after the speaker left standby a
	// start counts as a power-on start, which teaches nothing.
	stationVolumeWakeQuiet = 30 * time.Second
	// stationVolumeMaxStations bounds the file. The least recently used
	// station is dropped to make room.
	stationVolumeMaxStations = 200
	// stationVolumeMaxKey bounds one station key, so a stream URL carrying a
	// huge token cannot bloat the file.
	stationVolumeMaxKey = 1024
	// stationVolumePeerHeader marks a volume write one STR agent makes on
	// another (a group's level, the Spotify group follower). Never a
	// person's correction of this speaker's station.
	stationVolumePeerHeader = "X-STR-Peer"
	// stationVolumeAlarmStart is how long after an alarm started ringing a
	// station start counts as the alarm's.
	stationVolumeAlarmStart = 2 * time.Minute
)

// stationVolumeTiming holds the waits of this file. On the Server so a test
// can install shorter ones without touching package state.
type stationVolumeTiming struct {
	// applyDelay is how long after PLAY_STATE the offset is written. Same
	// reason as startVolumeApplyDelay: the firmware settles its own level as
	// the source comes up and overwrites anything written earlier.
	applyDelay time.Duration
	// window is the learning window after playback started. A change inside
	// it corrects the station, one after it is the listener's mood.
	window time.Duration
	// startWait bounds how long a recorded play may wait for its PLAY_STATE
	// and still get its offset (a play that never really started gets none).
	startWait time.Duration
	// saveDebounce is the pause between an offset change and the file write,
	// so a burst of changes is one NAND write.
	saveDebounce time.Duration
	// standbySettle is how long after leaving standby a level frame is the
	// firmware's own power-on level rather than a person's key.
	standbySettle time.Duration
}

var productionStationVolumeTiming = stationVolumeTiming{
	applyDelay:    startVolumeApplyDelay,
	window:        45 * time.Second,
	startWait:     30 * time.Second,
	saveDebounce:  5 * time.Second,
	standbySettle: groupFollowStandbySettle,
}

func (s *Server) stationVolumeTimes() stationVolumeTiming {
	if s.stationVolT != nil {
		return *s.stationVolT
	}
	return productionStationVolumeTiming
}

// stationVolumeEntry is one learned station, also its on-NAND shape.
type stationVolumeEntry struct {
	Key     string    `json:"key"`
	Name    string    `json:"name,omitempty"`
	Offset  int       `json:"offset"`
	Learned int       `json:"learned"`
	Used    time.Time `json:"used"`
}

type stationVolumeFile struct {
	Stations []stationVolumeEntry `json:"stations"`
}

// stationVolumeSession is one station start and what happened in it.
type stationVolumeSession struct {
	id         uint64
	key, name  string
	recordedAt time.Time
	playingAt  time.Time
	// offset is the stored offset when the session began (0 without one).
	offset    int
	hasOffset bool
	// preStart is the speaker's level just before this start (0 unknown):
	// the write may not raise the level more than stationVolumeMaxRaise
	// above it.
	preStart int
	// applyDone: the agent wrote this session's level. applyArmed: that
	// write is scheduled. skipApply: why this session gets no write.
	applyDone  bool
	applyArmed bool
	skipApply  string
	// noLearn: why nothing in this session teaches the station anything (a
	// group, an alarm).
	noLearn string
	// The person's correction: the level just before their first change,
	// the station's share of it at that moment, and the level they ended on.
	userChanged bool
	before      int
	shareBefore int
	after       int
	how         string
	lateLogged  bool
	committed   bool
	commitTimer *time.Timer
}

// windowStart is when the learning window opened: playback start, or the
// recorded play when the bus never reported one.
func (ss *stationVolumeSession) windowStart() time.Time {
	if !ss.playingAt.IsZero() {
		return ss.playingAt
	}
	return ss.recordedAt
}

// stationVolumeState is everything this file keeps. Own mutex, never held
// while another subsystem's lock is taken.
type stationVolumeState struct {
	mu      sync.Mutex
	loaded  bool
	entries map[string]*stationVolumeEntry

	// level is the newest level frame of this speaker, whoever set it.
	level      int
	levelKnown bool
	// share is the station's share of the current level (see the file
	// comment). The listener's own level is level-share.
	share int
	// zoneMaster is the live zone the speaker's bus reported, "" alone.
	zoneMaster string

	sess *stationVolumeSession
	seq  uint64

	saveTimer *time.Timer

	// Counters and the newest decision, for the debug section.
	applies, learns int
	lastDecision    string
	lastDecisionAt  time.Time
	lastSaveErr     string
}

func (s *Server) stationVolumeFilePath() string {
	if s.stationVolumePath != "" {
		return s.stationVolumePath
	}
	return defaultStationVolumePath
}

// stationVolumeLoadLocked reads the file once. A missing or damaged file is
// an empty store: nothing learned yet is the safe reading. Caller holds mu.
func (s *Server) stationVolumeLoadLocked() {
	st := &s.stationVol
	if st.loaded {
		return
	}
	st.loaded = true
	st.entries = map[string]*stationVolumeEntry{}
	b, err := os.ReadFile(s.stationVolumeFilePath())
	if err != nil {
		return
	}
	var f stationVolumeFile
	if json.Unmarshal(b, &f) != nil {
		return
	}
	for i := range f.Stations {
		e := f.Stations[i]
		if e.Key == "" || len(e.Key) > stationVolumeMaxKey {
			continue
		}
		e.Offset = clampStationOffset(e.Offset)
		st.entries[e.Key] = &e
	}
	for len(st.entries) > stationVolumeMaxStations {
		evictOldestStation(st.entries)
	}
}

// evictOldestStation drops the least recently used station.
func evictOldestStation(entries map[string]*stationVolumeEntry) {
	var oldest *stationVolumeEntry
	for _, e := range entries {
		if oldest == nil || e.Used.Before(oldest.Used) || (e.Used.Equal(oldest.Used) && e.Key < oldest.Key) {
			oldest = e
		}
	}
	if oldest != nil {
		delete(entries, oldest.Key)
	}
}

func clampStationOffset(v int) int {
	switch {
	case v > stationVolumeMaxOffset:
		return stationVolumeMaxOffset
	case v < -stationVolumeMaxOffset:
		return -stationVolumeMaxOffset
	}
	return v
}

func clampLevel(v int) int {
	switch {
	case v < 1:
		return 1
	case v > 100:
		return 100
	}
	return v
}

// halfAwayFromZero halves d and rounds away from zero, so a correction of a
// single step still moves the offset.
func halfAwayFromZero(d int) int {
	switch {
	case d > 0:
		return (d + 1) / 2
	case d < 0:
		return (d - 1) / 2
	}
	return 0
}

// learnStationOffset folds one correction into a station's offset.
//
// old/had is the stored offset and whether there was one. share is the
// station's share of the level just before the person's first change
// (before), after the level they ended on. The listener's own level is
// before-share, so the offset they asked for is after minus that. The first
// correction is taken as it is; every later one moves the offset halfway
// towards it. ok=false says nothing changes, reason why.
func learnStationOffset(old int, had bool, share, before, after int) (next int, ok bool, reason string) {
	switch {
	case after <= 0:
		return old, false, "the level went to 0, which is a mute rather than a level for the station"
	case before <= 0 || before-share <= 0:
		return old, false, "the level before the change is not known"
	case after == before:
		return old, false, "the level ended where it started"
	case after-before > stationVolumeMaxCorrection || before-after > stationVolumeMaxCorrection:
		return old, false, "a change this large is about the room or the listener, not the station"
	}
	desired := share + (after - before)
	if had {
		next = clampStationOffset(old + halfAwayFromZero(desired-old))
	} else {
		next = clampStationOffset(desired)
	}
	if had && next == old {
		return old, false, "the stored offset already matches"
	}
	return next, true, ""
}

// stationApplyTarget is the level a station start gets: the listener's level
// (level minus the share the previous station left in it) plus the new
// station's offset, held to 1..100. A raise is held to stationVolumeMaxRaise
// above the level now and above preStart, the level before the start (0 when
// unknown), and to the ceiling; a turn-down is never held. listener is the
// listener's level, held names what held the target back ("" when nothing).
func stationApplyTarget(level, preStart, share, offset int, capVol func(int) int) (target, listener int, held string) {
	listener = clampLevel(level - share)
	target = clampLevel(listener + offset)
	if target > level {
		limit := level + stationVolumeMaxRaise
		if preStart > 0 && preStart+stationVolumeMaxRaise < limit {
			limit = preStart + stationVolumeMaxRaise
		}
		if limit < level {
			limit = level
		}
		if target > limit {
			target, held = limit, "a start never turns the speaker up by more than 6"
		}
	}
	if capVol != nil {
		if c := capVol(target); c != target {
			target, held = c, "the maximum volume"
		}
	}
	return target, listener, held
}

// normaliseStationURL turns a stream URL into the station's key: host (lower
// case, default port dropped), path without a trailing slash, query sorted.
// The scheme is left out on purpose: a station saved once as http and once as
// https is still the same station. "" for anything that is not one.
func normaliseStationURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	key := host
	if port != "" {
		key += ":" + port
	}
	key += strings.TrimRight(u.EscapedPath(), "/")
	if q := u.Query().Encode(); q != "" {
		key += "?" + q
	}
	if len(key) > stationVolumeMaxKey {
		return ""
	}
	return key
}

// stationVolumeKey names the station a location plays, "" when it is no
// station: a library file played directly, a Spotify or queue key, anything
// unreadable. It understands every form STR hands the speaker: the per-slot
// proxy (resolved through the preset store, so the key is the station's own
// stream and survives a move to another key), the ad-hoc raw proxy, and a
// native station descriptor around either.
func (s *Server) stationVolumeKey(loc string) string {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return ""
	}
	proxied := false
	if st, ok := DecodeNativeStation(loc); ok {
		switch {
		case st.ProxySlot > 0:
			return s.stationKeyOfSlot(st.ProxySlot)
		case st.OriginStreamURL != "":
			return normaliseStationURL(st.OriginStreamURL)
		}
		loc = st.StreamURL
	}
	if inner := unwrapRawStreamProxy(loc); inner != loc {
		loc, proxied = inner, true
	}
	if slot, self := selfProxySlot(loc); self {
		return s.stationKeyOfSlot(slot)
	}
	if !isHTTPURL(loc) || sameAgentAuthority(loc) {
		return ""
	}
	key := normaliseStationURL(loc)
	if proxied || key == "" {
		return key
	}
	// A plain URL handed to the speaker directly is a library file, unless
	// a radio key holds it (the hardware recall falls back to the store's
	// own stream URL when the speaker's location is stale).
	if s.presets != nil {
		for _, p := range s.presets.All() {
			if stationPreset(p.Type, p.Source) && normaliseStationURL(unwrapRawStreamProxy(p.StreamURL)) == key {
				return key
			}
		}
	}
	return ""
}

// stationPreset reports whether a preset of this type and source is a radio
// station: not Spotify, not a queue, not a library track (which carries the
// media server's name as its source).
func stationPreset(typ, source string) bool {
	return typ != "spotify" && typ != "queue" && source == ""
}

func (s *Server) stationKeyOfSlot(slot int) string {
	if s.presets == nil {
		return ""
	}
	p, ok := s.presets.Get(slot)
	if !ok || !stationPreset(p.Type, p.Source) {
		return ""
	}
	stream := unwrapRawStreamProxy(strings.TrimSpace(p.StreamURL))
	if !isHTTPURL(stream) || sameAgentAuthority(stream) {
		return ""
	}
	return normaliseStationURL(stream)
}

// stationVolumeStandDown says why a start teaches nothing and gets nothing
// applied, "" when it may: a group or stereo pair, an alarm.
func (s *Server) stationVolumeStandDown() string {
	s.stationVol.mu.Lock()
	master := s.stationVol.zoneMaster
	s.stationVol.mu.Unlock()
	if master != "" {
		return "the speaker plays in a group"
	}
	if s.zones != nil {
		if z, ok := s.zones.Get(); ok && len(z.Slaves) > 0 {
			if z.Stereo {
				return "the speaker is half of a stereo pair"
			}
			return "a group is stored for this speaker"
		}
	}
	s.ring.mu.Lock()
	alarm := s.ring.active && time.Since(s.ring.since) < stationVolumeAlarmStart
	s.ring.mu.Unlock()
	if alarm {
		return "an alarm started the speaker, the alarm's level stands"
	}
	return ""
}

// stationVolumeDecide records a decision for the debug section and logs it.
// Never called with st.mu held.
func (s *Server) stationVolumeDecide(msg string, args ...any) {
	s.stationVol.mu.Lock()
	s.stationVol.lastDecision = msg
	s.stationVol.lastDecisionAt = time.Now()
	s.stationVol.mu.Unlock()
	if s.logger != nil {
		s.logger.Info("station volume: "+msg, args...)
	}
}

// noteStationVolumePlay is recordLastPlay's hook: a new play started. It ends
// the previous station's session (folding in what was learned there) and
// opens one for this station. Never talks to the speaker.
func (s *Server) noteStationVolumePlay(lp *lastPlayInfo) {
	key := ""
	if lp != nil && lp.artist == "" && lp.album == "" && (s.queue == nil || !s.queue.isActive()) {
		key = s.stationVolumeKey(lp.boxURL)
	}
	if key != "" && s.isConsoleSpeaker() {
		s.stationVolumeConsoleStart(key, lp)
		return
	}
	standDown, powerOn := "", ""
	if key != "" {
		standDown = s.stationVolumeStandDown()
		powerOn = s.stationVolumePowerOn(time.Now())
	}
	st := &s.stationVol
	st.mu.Lock()
	old := st.sess
	st.sess = nil
	if key != "" {
		s.stationVolumeLoadLocked()
		st.seq++
		ss := &stationVolumeSession{id: st.seq, key: key, name: strings.TrimSpace(lp.title),
			recordedAt: time.Now(), noLearn: standDown, skipApply: standDown}
		if ss.noLearn == "" {
			ss.noLearn = powerOn
		}
		if e, ok := st.entries[key]; ok {
			ss.offset, ss.hasOffset = e.Offset, true
		}
		if st.levelKnown && st.level > 0 {
			ss.preStart = st.level
		}
		st.sess = ss
	}
	st.mu.Unlock()
	if old != nil {
		s.stationVolumeCommit(old, "another play started")
	}
}

// stationVolumeConsoleOff is why a console gets no per-station volume.
const stationVolumeConsoleOff = "off on a console, the TV shares its level"

// stationVolumeConsoleStart is a station start on a home theater console: the
// previous session ends without teaching anything, no new one opens (so no
// write and no learning), and the level carries no station's share. The
// stored offsets are read, never changed. One log line per start says so.
func (s *Server) stationVolumeConsoleStart(key string, lp *lastPlayInfo) {
	st := &s.stationVol
	st.mu.Lock()
	old := st.sess
	st.sess = nil
	st.share = 0
	if old != nil && old.noLearn == "" {
		// A session can only be open from before the speaker was known to be
		// a console: what happened in it is no correction of a station.
		old.noLearn = stationVolumeConsoleOff
	}
	s.stationVolumeLoadLocked()
	stored, had := 0, false
	if e, ok := st.entries[key]; ok {
		stored, had = e.Offset, true
	}
	st.mu.Unlock()
	if old != nil {
		s.stationVolumeCommit(old, "another play started")
	}
	args := []any{"station", strings.TrimSpace(lp.title)}
	if had {
		args = append(args, "storedOffsetIgnored", stored)
	}
	s.stationVolumeDecide(stationVolumeConsoleOff, args...)
}

// noteStationVolumeZone follows the speaker's live zone (NoteBoxZoneState):
// master is "" when it plays alone. Joining a zone hands the level to the
// group, which sets it absolutely, so the station's share is gone.
func (s *Server) noteStationVolumeZone(master string) {
	master = strings.TrimSpace(master)
	s.stationVol.mu.Lock()
	s.stationVol.zoneMaster = master
	if master != "" {
		s.stationVol.share = 0
	}
	s.stationVol.mu.Unlock()
}

// stationVolumeListenerLevelSet says somebody set an absolute level that is
// the listener's own by definition (the start volume, an alarm, a wake
// restore): the station has no share in it any more, and a correction of it
// in this start is about that level, not the station. why says who.
func (s *Server) stationVolumeListenerLevelSet(why string) {
	st := &s.stationVol
	st.mu.Lock()
	st.share = 0
	if ss := st.sess; ss != nil && !ss.committed && ss.noLearn == "" {
		ss.noLearn = why
	}
	st.mu.Unlock()
}

// stationVolumePowerOn says why a start at `at` is a power-on start, which
// teaches nothing: a correction right after a wake is about the wake's level.
// "" when the speaker was already on.
func (s *Server) stationVolumePowerOn(at time.Time) string {
	if s.newPlayLevel.inEpisode() {
		return "the play woke the speaker (a muted wake), a correction now is about the wake's level"
	}
	if s.groupWake.episodeActive() {
		return "STR woke the speaker for this play, a correction now is about the wake's level"
	}
	f := &s.groupFollow
	f.mu.Lock()
	inStandby, left := f.inStandby, f.leftStandbyAt
	f.mu.Unlock()
	switch {
	case inStandby:
		return "the speaker was in standby, a correction now is about the power-on level"
	case !left.IsZero() && at.Sub(left) < stationVolumeWakeQuiet && left.Sub(at) < stationVolumeWakeQuiet:
		return "the play came with a power-on, a correction now is about the power-on level"
	}
	return ""
}

// noteStationVolumeSource follows the speaker's source edges. Leaving the
// station's world (standby, Bluetooth, AUX) ends the session, and both that
// and coming out of standby leave the level without a station's share: what
// the speaker plays at after a power-on is the listener's level, never the
// share of a station from before it. What was learned is kept.
func (s *Server) noteStationVolumeSource(from, to string) {
	ends := to == "STANDBY" || to == "BLUETOOTH" || to == "AUX"
	if !ends && from != "STANDBY" {
		return
	}
	st := &s.stationVol
	st.mu.Lock()
	var old *stationVolumeSession
	if ends {
		old = st.sess
		st.sess = nil
	}
	st.mu.Unlock()
	if old != nil {
		s.stationVolumeCommit(old, "the speaker switched to "+to)
	}
	st.mu.Lock()
	st.share = 0
	if ss := st.sess; from == "STANDBY" && ss != nil && !ss.committed && ss.noLearn == "" {
		ss.noLearn = "the speaker came out of standby, a correction now is about the power-on level"
	}
	st.mu.Unlock()
}

// noteStationVolumeStopped is a stop or pause: the session ends and the level
// carries no station's share into whatever plays next.
func (s *Server) noteStationVolumeStopped() {
	st := &s.stationVol
	st.mu.Lock()
	old := st.sess
	st.sess = nil
	st.mu.Unlock()
	if old != nil {
		s.stationVolumeCommit(old, "playback was stopped")
	}
	st.mu.Lock()
	st.share = 0
	st.mu.Unlock()
}

// noteStationVolumeNowPlaying watches the bus's now-playing documents for
// the moment the recorded station really plays, and then decides about its
// one write. Parses only while a session waits for its start, so a speaker
// that just plays on costs one bytes.Contains per frame at most.
func (s *Server) noteStationVolumeNowPlaying(raw []byte) {
	st := &s.stationVol
	st.mu.Lock()
	ss := st.sess
	waiting := ss != nil && ss.playingAt.IsZero()
	st.mu.Unlock()
	if !waiting || !bytes.Contains(raw, []byte("PLAY_STATE")) {
		return
	}
	np := boxapi.ParseNowPlaying(raw)
	if np.PlayStatus != "PLAY_STATE" || np.Source == "STANDBY" {
		return
	}
	if s.stationVolumeKey(np.ContentItem.Location) != ss.key {
		// Still the previous station, something that is no station, or a
		// frame that does not say what plays: none of them is this start.
		return
	}
	s.stationVolumePlaying(ss.id)
}

// stationVolumePlaying marks session id as playing and decides about its one
// write: arm it, or say why not.
func (s *Server) stationVolumePlaying(id uint64) {
	wake := s.stationVolumeWakeReason()
	powerOn := s.stationVolumePowerOn(time.Now())
	t := s.stationVolumeTimes()
	st := &s.stationVol
	st.mu.Lock()
	ss := st.sess
	if ss == nil || ss.id != id || !ss.playingAt.IsZero() {
		st.mu.Unlock()
		return
	}
	now := time.Now()
	ss.playingAt = now
	if ss.noLearn == "" {
		// A hardware key on a sleeping speaker: the standby edge can arrive
		// after the play was recorded.
		ss.noLearn = powerOn
	}
	// A write is due when the station has an offset, or when the previous
	// station left a share in the level that this one must not inherit.
	due := (ss.offset != 0 || st.share != 0) && !ss.applyDone && !ss.applyArmed && ss.skipApply == ""
	switch {
	case !due:
	case ss.userChanged:
		ss.skipApply = "the level was already changed by hand"
	case now.Sub(ss.recordedAt) > t.startWait:
		ss.skipApply = "the station took too long to start"
	case wake == wakeLeftToRestore:
		// The muted wake's single restore carries it (stationVolumeWakeTarget).
		due = false
	case wake != "":
		ss.skipApply = wake
	default:
		ss.applyArmed = true
	}
	skip, name, offset, share, armed := ss.skipApply, ss.name, ss.offset, st.share, ss.applyArmed
	st.mu.Unlock()
	if !due {
		return
	}
	if !armed {
		s.stationVolumeDecide("not applying the learned offset", "station", name, "offset", offset,
			"share", share, "reason", skip)
		return
	}
	time.AfterFunc(t.applyDelay, func() { s.stationVolumeApply(id) })
}

// wakeLeftToRestore is stationVolumeWakeReason's answer while a muted wake
// for a new play still has its single restore write ahead.
const wakeLeftToRestore = "a muted wake for this play puts the level back itself"

// stationVolumeWakeReason says why the speaker's level is somebody else's
// right now, "" when the start may take its offset.
//
// A start that switched the speaker on is a power-on. With a start volume
// configured that level wins (#2181), so the offset is skipped. Without one
// the speaker comes up at its own level, which is the listener's level from
// before standby, and the offset applies on top as on any other start.
func (s *Server) stationVolumeWakeReason() string {
	if s.newPlayLevel.inEpisode() {
		return wakeLeftToRestore
	}
	if s.groupWake.episodeActive() {
		return "STR woke the speaker for a group or a silent play, that wake owns the level"
	}
	if at := s.startVolumeSetAt(); !at.IsZero() && time.Since(at) < startVolumeOnce {
		return "the start volume was just set, it wins on a power-on"
	}
	f := &s.groupFollow
	f.mu.Lock()
	inStandby, left := f.inStandby, f.leftStandbyAt
	f.mu.Unlock()
	switchedOn := inStandby || (!left.IsZero() && time.Since(left) < s.stationVolumeTimes().standbySettle)
	if switchedOn {
		if _, ok := s.startVolume(); ok {
			return "the play switched the speaker on and a start volume is set, the start volume wins"
		}
	}
	return ""
}

// startVolumeSetAt is when the start volume was last scheduled.
func (s *Server) startVolumeSetAt() time.Time {
	s.startVolumeMu.Lock()
	defer s.startVolumeMu.Unlock()
	return s.startVolumeAt
}

// stationVolumeApply is the one write of session id.
func (s *Server) stationVolumeApply(id uint64) {
	st := &s.stationVol
	st.mu.Lock()
	ss := st.sess
	if ss == nil || ss.id != id || ss.applyDone || ss.userChanged {
		standDown := ss != nil && ss.id == id && ss.userChanged && !ss.applyDone
		name := ""
		if ss != nil {
			name = ss.name
		}
		st.mu.Unlock()
		if standDown {
			s.stationVolumeDecide("not applying the learned offset", "station", name,
				"reason", "the level was changed by hand before the write")
		}
		return
	}
	level, known, share := st.level, st.levelKnown, st.share
	name, offset, preStart := ss.name, ss.offset, ss.preStart
	st.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if !known || level <= 0 {
		if v, err := s.ownVolume(ctx); err == nil {
			level, known = v.Actual, true
		}
	}
	if muted, mk := s.boxMuted(); mk && muted {
		s.stationVolumeDecide("not applying the learned offset", "station", name, "offset", offset,
			"reason", "the speaker is muted")
		return
	}
	if !known || level <= 0 {
		s.stationVolumeDecide("not applying the learned offset", "station", name, "offset", offset,
			"reason", "the speaker's level is not known or 0")
		return
	}
	target, listener, held := stationApplyTarget(level, preStart, share, offset, s.capVolume)
	if target == level {
		st.mu.Lock()
		if cur := st.sess; cur != nil && cur.id == id {
			cur.applyDone = true
			st.share = target - listener
		}
		st.mu.Unlock()
		s.stationVolumeDecide("the level already fits the station", "station", name, "offset", offset,
			"vol", level, "heldBack", held)
		return
	}
	if err := s.setOwnLevel(ctx, target); err != nil {
		s.logger.Warn("station volume: could not apply the learned offset", "station", name, "vol", target, "err", err)
		return
	}
	st.mu.Lock()
	if cur := st.sess; cur != nil && cur.id == id {
		cur.applyDone = true
		st.share = target - listener
		if e, ok := st.entries[cur.key]; ok {
			e.Used = time.Now()
		}
	}
	st.applies++
	st.mu.Unlock()
	s.stationVolumeDecide("applied the learned offset", "station", name, "offset", offset,
		"listenerLevel", listener, "from", level, "to", target, "heldBack", held)
}

// stationVolumeWakeTarget lets a muted wake for a new play carry the
// station's offset in its own single restore write. vol and from are what
// wakeRestoreTarget chose. Only the level from before standby takes an
// offset: it is the base an awake station switch has. The start volume wins
// (#2181), and a power-on or default level is no base the offset belongs on.
// done must be called once the write landed: it records what the speaker
// now plays at. It is never nil.
func (s *Server) stationVolumeWakeTarget(in wakeLevelInputs, vol int, from string) (int, string, func()) {
	_, startSet := s.startVolume()
	startWins := in.forPlay && startSet
	fromRemembered := in.remembered > 0 && !startWins
	t := s.stationVolumeTimes()
	st := &s.stationVol
	st.mu.Lock()
	share := st.share
	ss := st.sess
	pending := ss != nil && !ss.applyDone && !ss.applyArmed && !ss.userChanged && ss.skipApply == "" &&
		time.Since(ss.recordedAt) <= t.startWait
	if !pending || (ss.offset == 0 && share == 0) {
		st.mu.Unlock()
		// No station of ours to level. A level that is not the one from
		// before standby is the listener's own: the start volume, the
		// default, the speaker's power-on level.
		return vol, from, func() { s.stationVolumeListenerLevelSet("the level came from a wake restore") }
	}
	id, name, offset := ss.id, ss.name, ss.offset
	if !fromRemembered {
		if startWins {
			ss.skipApply = "the play switched the speaker on and a start volume is set, the start volume wins"
		} else {
			ss.skipApply = "the level from before standby is not known, the wake's level is no base for the offset"
		}
	}
	skip := ss.skipApply
	st.mu.Unlock()
	if skip != "" {
		s.stationVolumeDecide("not applying the learned offset", "station", name, "offset", offset, "reason", skip)
		return vol, from, func() { s.stationVolumeListenerLevelSet("the level came from a wake restore") }
	}
	target, listener, held := stationApplyTarget(in.remembered, in.remembered, share, offset, s.capVolume)
	done := func() {
		st.mu.Lock()
		if cur := st.sess; cur != nil && cur.id == id {
			cur.applyDone = true
			if cur.noLearn == "" {
				cur.noLearn = "the level came from a wake restore"
			}
			if e, ok := st.entries[cur.key]; ok {
				e.Used = time.Now()
			}
		}
		st.share = target - listener
		st.applies++
		st.mu.Unlock()
		s.stationVolumeDecide("applied the learned offset with the wake's level", "station", name, "offset", offset,
			"listenerLevel", listener, "to", target, "heldBack", held)
	}
	return target, from + ", with this station's learned offset", done
}

// noteStationVolumeFrame sees every level frame (NoteBoxVolumeLevel). own
// says the frame echoes one of STR's writes, held that STR holds the level
// for a wake. Anything else that moves the level is a person's hand.
func (s *Server) noteStationVolumeFrame(level int, own, held bool) {
	if level < 0 {
		return
	}
	f := &s.groupFollow
	f.mu.Lock()
	inStandby, left := f.inStandby, f.leftStandbyAt
	f.mu.Unlock()
	settling := inStandby || (!left.IsZero() && time.Since(left) < s.stationVolumeTimes().standbySettle)
	st := &s.stationVol
	st.mu.Lock()
	prev, known := st.level, st.levelKnown
	st.level, st.levelKnown = level, true
	if ss := st.sess; held && ss != nil && !ss.committed && !ss.userChanged && ss.noLearn == "" {
		ss.noLearn = "STR held the level for a wake during this start"
	}
	// A move to or from 0 is a mute or its end, not a level for a station.
	if own || held || settling || !known || prev == level || level == 0 || prev == 0 {
		st.mu.Unlock()
		return
	}
	s.stationVolumeUserLocked(prev, level, "a volume key, the remote or another app")
}

// noteStationVolumeUser is the app's or the phone page's volume slider for
// this speaker (handleBoxVolume), called before the write. A peer agent's
// write for a group is no correction of this speaker's station: it sets the
// group's level, which leaves the station no share in it.
func (s *Server) noteStationVolumeUser(r *http.Request, level int) {
	st := &s.stationVol
	st.mu.Lock()
	prev, known := st.level, st.levelKnown
	st.level, st.levelKnown = level, true
	if r != nil && r.Header.Get(stationVolumePeerHeader) != "" {
		st.share = 0
		st.mu.Unlock()
		return
	}
	if !known || prev == level || level == 0 || prev == 0 {
		st.mu.Unlock()
		return
	}
	s.stationVolumeUserLocked(prev, level, "the volume slider in the app or on the phone")
}

// stationVolumeUserLocked takes one change a person made from prev to level.
// Called with st.mu held; releases it.
func (s *Server) stationVolumeUserLocked(prev, level int, how string) {
	st := &s.stationVol
	ss := st.sess
	if ss == nil || ss.committed {
		// No station start to correct: the listener's own level moved.
		st.mu.Unlock()
		return
	}
	t := s.stationVolumeTimes()
	if time.Since(ss.windowStart()) > t.window {
		logIt := !ss.lateLogged && !ss.userChanged
		ss.lateLogged = true
		name := ss.name
		st.mu.Unlock()
		if logIt {
			s.stationVolumeDecide("ignoring a volume change long after the station started, that is the listener's mood, not the station",
				"station", name, "from", prev, "to", level)
		}
		return
	}
	if !ss.userChanged {
		// The first change: the level before it is where the station
		// started, and the window's end is when the correction counts.
		ss.userChanged, ss.before, ss.shareBefore, ss.how = true, prev, st.share, how
		arm := time.Until(ss.windowStart().Add(t.window))
		if arm < 0 {
			arm = 0
		}
		sess := ss
		ss.commitTimer = time.AfterFunc(arm, func() { s.stationVolumeCommit(sess, "the learning window closed") })
	}
	ss.after = level
	st.mu.Unlock()
}

// stationVolumeCommit folds a finished session's correction into the store,
// once. why names what ended it, for the log.
func (s *Server) stationVolumeCommit(ss *stationVolumeSession, why string) {
	st := &s.stationVol
	st.mu.Lock()
	if ss.committed || !ss.userChanged {
		ss.committed = true
		st.mu.Unlock()
		return
	}
	ss.committed = true
	if ss.commitTimer != nil {
		ss.commitTimer.Stop()
	}
	// A level above the ceiling was turned back down at once: the person
	// asked for the ceiling, not for more.
	after := s.capVolume(ss.after)
	if ss.noLearn == "" {
		// The standby edge of a power-on can trail everything else.
		f := &s.groupFollow
		f.mu.Lock()
		left := f.leftStandbyAt
		f.mu.Unlock()
		if !left.IsZero() && !left.Before(ss.recordedAt.Add(-stationVolumeWakeQuiet)) {
			ss.noLearn = "the play came with a power-on, a correction now is about the power-on level"
		}
	}
	if ss.noLearn != "" {
		name, reason := ss.name, ss.noLearn
		st.mu.Unlock()
		s.stationVolumeDecide("not learning from this correction", "station", name, "reason", reason,
			"from", ss.before, "to", after)
		return
	}
	s.stationVolumeLoadLocked()
	e, had := st.entries[ss.key]
	old := 0
	if had {
		old = e.Offset
	}
	next, ok, reason := learnStationOffset(old, had, ss.shareBefore, ss.before, after)
	if delta := after - ss.before; ss.before > 0 && after > 0 && delta != 0 &&
		delta <= stationVolumeMaxCorrection && -delta <= stationVolumeMaxCorrection {
		// A correction of the station's size is the station's: the level now
		// carries it as the station's share. A larger one is the listener's
		// and leaves the share as it was.
		st.share = clampStationOffset(ss.shareBefore + delta)
	}
	if !ok {
		name := ss.name
		st.mu.Unlock()
		s.stationVolumeDecide("nothing to learn from this correction", "station", name, "reason", reason,
			"from", ss.before, "to", after, "offset", old)
		return
	}
	if !had {
		if len(st.entries) >= stationVolumeMaxStations {
			evictOldestStation(st.entries)
		}
		e = &stationVolumeEntry{Key: ss.key}
		st.entries[ss.key] = e
	}
	e.Offset = next
	e.Learned++
	e.Used = time.Now()
	if ss.name != "" {
		e.Name = ss.name
	}
	st.learns++
	s.stationVolumeScheduleSaveLocked()
	name, learned := ss.name, e.Learned
	st.mu.Unlock()
	s.stationVolumeDecide("learned an offset for the station", "station", name, "offset", next, "was", old,
		"first", !had, "from", ss.before, "to", after, "shareBefore", ss.shareBefore, "by", ss.how,
		"corrections", learned, "ended", why)
}

// stationVolumeScheduleSaveLocked arms the debounced write. Caller holds
// st.mu.
func (s *Server) stationVolumeScheduleSaveLocked() {
	st := &s.stationVol
	if st.saveTimer != nil {
		st.saveTimer.Stop()
	}
	st.saveTimer = time.AfterFunc(s.stationVolumeTimes().saveDebounce, func() { _ = s.stationVolumeSave() })
}

// stationVolumeSave writes the store atomically.
func (s *Server) stationVolumeSave() error {
	st := &s.stationVol
	st.mu.Lock()
	s.stationVolumeLoadLocked()
	f := stationVolumeFile{Stations: make([]stationVolumeEntry, 0, len(st.entries))}
	for _, e := range st.entries {
		f.Stations = append(f.Stations, *e)
	}
	st.saveTimer = nil
	st.mu.Unlock()
	sort.Slice(f.Stations, func(i, j int) bool { return f.Stations[i].Key < f.Stations[j].Key })
	b, err := json.Marshal(f)
	if err == nil {
		err = atomicfile.WriteFile(s.stationVolumeFilePath(), b, 0o644)
	}
	st.mu.Lock()
	if err != nil {
		st.lastSaveErr = err.Error()
	} else {
		st.lastSaveErr = ""
	}
	st.mu.Unlock()
	if err != nil && s.logger != nil {
		s.logger.Warn("station volume: could not save the learned offsets", "err", err)
	}
	return err
}

// StationVolumeStation is one learned station in the debug section. The
// stream's host stands in for its URL, which can carry a listener token.
type StationVolumeStation struct {
	Name    string `json:"name,omitempty"`
	Host    string `json:"host"`
	Offset  int    `json:"offset"`
	Learned int    `json:"learned"`
	UsedAgo string `json:"usedAgo"`
}

// StationVolumeDebug is the station_volume debug section.
type StationVolumeDebug struct {
	Stations           []StationVolumeStation `json:"stations"`
	Applied            int                    `json:"appliedSinceStart"`
	Learned            int                    `json:"learnedSinceStart"`
	Share              int                    `json:"stationShareOfLevel"`
	LastDecision       string                 `json:"lastDecision,omitempty"`
	LastDecisionAgoSec int                    `json:"lastDecisionAgoSec,omitempty"`
	CurrentStation     string                 `json:"currentStation,omitempty"`
	CurrentOffset      int                    `json:"currentOffset,omitempty"`
	NotApplying        string                 `json:"notApplyingBecause,omitempty"`
	Off                string                 `json:"offBecause,omitempty"`
	SaveError          string                 `json:"saveError,omitempty"`
}

// StationVolumeSnapshot is the station_volume debug section: the learned
// offsets, read-only, and the newest decision.
func (s *Server) StationVolumeSnapshot() StationVolumeDebug {
	off := ""
	if s.isConsoleSpeaker() {
		off = stationVolumeConsoleOff
	}
	st := &s.stationVol
	st.mu.Lock()
	defer st.mu.Unlock()
	s.stationVolumeLoadLocked()
	out := StationVolumeDebug{
		Stations:     make([]StationVolumeStation, 0, len(st.entries)),
		Applied:      st.applies,
		Learned:      st.learns,
		Share:        st.share,
		LastDecision: st.lastDecision,
		Off:          off,
		SaveError:    st.lastSaveErr,
	}
	if !st.lastDecisionAt.IsZero() {
		out.LastDecisionAgoSec = int(time.Since(st.lastDecisionAt).Seconds())
	}
	if ss := st.sess; ss != nil {
		out.CurrentStation, out.CurrentOffset, out.NotApplying = ss.name, ss.offset, ss.skipApply
	}
	for _, e := range st.entries {
		host := e.Key
		if i := strings.IndexAny(host, "/?"); i >= 0 {
			host = host[:i]
		}
		out.Stations = append(out.Stations, StationVolumeStation{Name: e.Name, Host: host, Offset: e.Offset,
			Learned: e.Learned, UsedAgo: time.Since(e.Used).Round(time.Minute).String()})
	}
	sort.Slice(out.Stations, func(i, j int) bool {
		a, b := out.Stations[i], out.Stations[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Host < b.Host
	})
	return out
}

// handleStationVolume is the support door to the learned offsets.
//
//	GET            -> the debug section (read-only)
//	DELETE or POST -> forget every learned offset
//
// LAN only. There is no setting and no UI: the speaker learns by itself, and
// this is how a support case starts it over.
func (s *Server) handleStationVolume(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.StationVolumeSnapshot())
	case http.MethodDelete, http.MethodPost:
		n, err := s.clearStationVolume()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if s.logger != nil {
			s.logger.Info("station volume: every learned offset was cleared on request", "stations", n,
				"remote", r.RemoteAddr, "ua", r.UserAgent())
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": n})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// clearStationVolume forgets every offset and writes the empty store at once
// (no file is created when there was none).
func (s *Server) clearStationVolume() (int, error) {
	st := &s.stationVol
	st.mu.Lock()
	s.stationVolumeLoadLocked()
	n := len(st.entries)
	st.entries = map[string]*stationVolumeEntry{}
	if st.saveTimer != nil {
		st.saveTimer.Stop()
		st.saveTimer = nil
	}
	// Everything goes: the share in the current level and the running
	// start with its learning window, so the next start writes nothing.
	st.share = 0
	if ss := st.sess; ss != nil {
		ss.committed = true
		if ss.commitTimer != nil {
			ss.commitTimer.Stop()
		}
		st.sess = nil
	}
	st.mu.Unlock()
	if _, err := os.Stat(s.stationVolumeFilePath()); n == 0 && os.IsNotExist(err) {
		return 0, nil
	}
	return n, s.stationVolumeSave()
}
