package webui

// The speaker's Wi-Fi signal as the app should show it, from a history of the
// firmware's own readings rather than from a single one.
//
// Why: three SoundTouch 10s standing next to each other on the same network
// (discussion #1587) read -36 to -43 dBm in standby, but the one that was
// PLAYING read -79 to -108 dBm, "Poor", from the moment a queue started, with
// a single -42 in between and -55 later; another read -113 once while an
// engine upload ran. -108 dBm with audio flowing is not a physical reading:
// nothing carries a stream at that level. The firmware's RSSI figure is
// garbage while the radio is busy, and the app's Wi-Fi symbol, which shows
// the firmware's class from :8090 /networkInfo, drew the playing speaker red.
//
// Where the readings come from: BoseApp logs one line a minute,
// "WiFiSignalStrengthDBMToQuality - RSSI Level dbm=-50 quality=Excellent",
// in standby too, and the agent reads that ring already (boxlog, minute.go).
// No timer and no request to the speaker are added. Each reading is filed
// with what the speaker was doing when it arrived:
//
//   - playing: audio flows on any source (the gabbo bus's play status), or
//     stopped less than wifiBusySettle ago;
//   - upload: an agent, engine or firmware upload is being received
//     (agentupload.go, bosefirmware.go), or ended less than wifiBusySettle ago;
//   - unknown: the agent has not yet heard or read the play state (one
//     /now_playing read at the first reading settles it), counted as busy;
//   - idle: everything else.
//
// What the agent reports (WifiSignalClass, the version envelope's wifiSignal):
//
//   - A reading below wifiImplausibleBelow is thrown away in any context: no
//     link carries anything there, and the speaker is answering on it.
//   - Idle readings decide. The class of the median of the last
//     wifiIdleConsider idle readings (at most wifiIdleKeep old), so a single
//     outlier never moves it, and a weak signal needs wifiIdleQuorum idle
//     readings before it is called weak. With fewer, only a good class is
//     reported from them (the best one): a downgrade needs evidence, an
//     upgrade does not.
//   - Readings taken while busy never pull the class down, only up: the
//     garbage only ever reads low, so a good busy reading (the -42 above) is
//     a lower bound on the real signal. The best busy reading of the last
//     wifiBusyKeep raises the idle class when it is better.
//   - Busy readings alone that are not good say nothing: the class is then
//     wifiSignalUnknown, which the app draws as no symbol at all ("no symbol
//     is better than a wrong one", desktop-app/frontend/src/wifisignal.js).
//   - No reading at all (a chassis whose firmware does not log the line, an
//     agent that just started): "" and the app keeps the firmware's own class.
//
// The weak-Wi-Fi dropout marker (weakwifidropout.go) keeps its own reading
// taken at the moment of the dropout, which is the point of it, but a weak
// reading there is no longer trusted when the idle readings say the signal is
// fine: the dropout happened while the speaker played, which is exactly when
// the reading is garbage (idleWifiBaseline).

import (
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/internal/wlanlive"
)

const (
	// wifiImplausibleBelow: a reading under this many dBm is discarded. The
	// weakest a Wi-Fi link still decodes at is around -95 dBm; the readings
	// seen while the speaker played went down to -108 and -113.
	wifiImplausibleBelow = -100
	// wifiBusySettle is how long after playback or an upload ended a reading
	// still counts as taken while busy: the radio drains its buffers and the
	// firmware's figure lags the moment.
	wifiBusySettle = 2 * time.Minute
	// wifiIdleKeep is how old an idle reading may be and still decide the
	// class. Long enough that a speaker playing through an evening keeps the
	// class it had in standby before.
	wifiIdleKeep = 6 * time.Hour
	// wifiBusyKeep is how long a busy reading may raise the class.
	wifiBusyKeep = 30 * time.Minute
	// wifiIdleConsider is how many of the newest idle readings the median is
	// taken over: five minutes of standby at the firmware's pace.
	wifiIdleConsider = 5
	// wifiIdleQuorum is how many idle readings a weak class needs.
	wifiIdleQuorum = 3
	// wifiHistoryCap bounds each history list.
	wifiHistoryCap = 16
	// wifiSetAsideLogEvery rate-limits the debug line for readings that were
	// discarded or set aside.
	wifiSetAsideLogEvery = 10 * time.Minute
	// wifiSignalUnknown is the class reported when the agent has readings but
	// none it can stand behind.
	wifiSignalUnknown = "UNKNOWN_SIGNAL"
)

// wifiSample is one firmware reading with the context it was taken in.
type wifiSample struct {
	at  time.Time
	dbm int
	why string // "idle", "playing", "upload" or "unknown"
}

// wifiQuality is the reading history. Zero value is ready to use.
type wifiQuality struct {
	mu   sync.Mutex
	idle []wifiSample // newest last
	busy []wifiSample // newest last

	playing    bool
	playingEnd time.Time // when playback last stopped
	// known: a play state has been heard on the bus or read once. Until then
	// a reading's context is "unknown" and counts as busy: an agent that
	// starts (after an update, too) while the speaker plays hears no play
	// edge. seeding: the one read that settles it is in flight.
	known     bool
	seeding   bool
	uploads   int       // uploads being received right now
	uploadEnd time.Time // when the last upload ended

	// last is the newest reading as the firmware gave it, implausible ones
	// included, for the log lines that want the signal of the moment
	// (WifiSignalLogAttrs).
	last wifiSample

	discarded int // implausible readings since the agent started
	setAside  int // busy readings that were not good, since the agent started
	// pendingLog counts the readings left out since the last debug line.
	pendingLog int
	lastLogAt  time.Time
}

// NoteWifiAudioPlaying records that audio started (true) or stopped (false)
// on the speaker, on any source. Called from the gabbo dispatcher's read
// loop; never blocks.
func (s *Server) NoteWifiAudioPlaying(playing bool) {
	s.wifiQ.notePlaying(playing, time.Now())
}

func (q *wifiQuality) notePlaying(playing bool, now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.playing && !playing {
		q.playingEnd = now
	}
	q.playing = playing
	q.known = true
}

// claimSeed reports whether the caller should read the play state once,
// because none is known yet and no read is in flight.
func (q *wifiQuality) claimSeed() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.known || q.seeding {
		return false
	}
	q.seeding = true
	return true
}

// seedPlaying settles the play state from one read (ok=false: the read
// failed, and the speaker is taken as idle, the state before this history
// existed). An edge heard on the bus meanwhile wins.
func (q *wifiQuality) seedPlaying(playing, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.seeding = false
	if q.known {
		return
	}
	q.playing = ok && playing
	q.known = true
}

// seedWifiPlayState reads the speaker's play state once, for an agent that
// has heard no play edge yet. One /now_playing read per agent start, from
// the first Wi-Fi reading: no timer.
func (s *Server) seedWifiPlayState() {
	np, err := s.readBoxNowWithin(4 * time.Second)
	if err != nil {
		s.wifiQ.seedPlaying(false, false)
		return
	}
	ps := strings.TrimSpace(np.PlayStatus)
	src := strings.TrimSpace(np.Source)
	playing := (ps == "PLAY_STATE" || ps == "BUFFERING_STATE") && src != "STANDBY" && src != "INVALID_SOURCE"
	s.wifiQ.seedPlaying(playing, true)
}

// wifiUploadBusy marks an upload being received until the returned func is
// called. Safe to defer.
func (s *Server) wifiUploadBusy() (done func()) {
	end := s.wifiQ.beginUpload(time.Now)
	uploadsRunning.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			uploadEndedAt.Store(time.Now().UnixNano())
			uploadsRunning.Add(-1)
			end()
		})
	}
}

// uploadsRunning counts the uploads this agent is receiving, uploadEndedAt is
// when the last one ended (0: none yet).
var (
	uploadsRunning atomic.Int32
	uploadEndedAt  atomic.Int64
)

// UploadWithin reports whether the speaker is receiving an update (STR, its
// Spotify engine or the speaker's own firmware) or finished receiving one less
// than d ago. A restart the agent starts on its own stays away from that.
func UploadWithin(d time.Duration) bool {
	if uploadsRunning.Load() > 0 || processOTAState.updating() {
		return true
	}
	ended := uploadEndedAt.Load()
	return ended != 0 && time.Since(time.Unix(0, ended)) < d
}

func (q *wifiQuality) beginUpload(clock func() time.Time) func() {
	q.mu.Lock()
	q.uploads++
	q.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			q.mu.Lock()
			q.uploads--
			q.uploadEnd = clock()
			q.mu.Unlock()
		})
	}
}

// NoteWifiReading files one of the firmware's once-a-minute readings. A line
// logread replayed at its (re)start (backlog) is skipped: when it was taken,
// and so what the speaker was doing then, is not known.
func (s *Server) NoteWifiReading(at time.Time, dbm int, backlog bool) {
	if backlog {
		return
	}
	if s.wifiQ.claimSeed() {
		go s.seedWifiPlayState()
	}
	why, logNow, pending := s.wifiQ.note(at, dbm)
	if logNow && s.logger != nil {
		s.logger.Debug("wifi signal: reading left out of the speaker's signal class",
			"dbm", dbm, "context", why, "leftOutSinceLastLine", pending,
			"reason", wifiLeftOutReason(dbm))
	}
}

func wifiLeftOutReason(dbm int) string {
	if wifiImplausible(dbm) {
		return "implausible: below -100 dBm on a link that is up"
	}
	return "taken while the speaker played, received an upload or before its play state was known; such readings only ever raise the class"
}

// wifiImplausible: no Wi-Fi link that is up reads this. Zero and above is not
// a reading either.
func wifiImplausible(dbm int) bool {
	return dbm < wifiImplausibleBelow || dbm >= 0
}

// note files a reading and says, for one left out of the class (discarded as
// implausible, or a busy one that is not good), whether the rate-limited debug
// line is due and how many were left out since the last one.
func (q *wifiQuality) note(at time.Time, dbm int) (why string, logNow bool, pending int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	why = q.contextAtLocked(at)
	q.last = wifiSample{at: at, dbm: dbm, why: why}
	switch {
	case wifiImplausible(dbm):
		q.discarded++
	case why == "idle":
		q.idle = appendWifiSample(q.idle, wifiSample{at: at, dbm: dbm, why: why})
		return why, false, 0
	default:
		q.busy = appendWifiSample(q.busy, wifiSample{at: at, dbm: dbm, why: why})
		if wifiClassRank(wlanlive.RSSIToClass(dbm)) >= wifiClassRank("GOOD_SIGNAL") {
			return why, false, 0
		}
		q.setAside++
	}
	q.pendingLog++
	if q.lastLogAt.IsZero() || at.Sub(q.lastLogAt) >= wifiSetAsideLogEvery {
		pending = q.pendingLog
		q.pendingLog = 0
		q.lastLogAt = at
		return why, true, pending
	}
	return why, false, 0
}

// contextAtLocked says what the speaker was doing at `at`.
func (q *wifiQuality) contextAtLocked(at time.Time) string {
	switch {
	case q.uploads > 0, !q.uploadEnd.IsZero() && at.Sub(q.uploadEnd) < wifiBusySettle:
		return "upload"
	case !q.known:
		return "unknown"
	case q.playing, !q.playingEnd.IsZero() && at.Sub(q.playingEnd) < wifiBusySettle:
		return "playing"
	}
	return "idle"
}

func appendWifiSample(list []wifiSample, s wifiSample) []wifiSample {
	list = append(list, s)
	if len(list) > wifiHistoryCap {
		list = append(list[:0], list[len(list)-wifiHistoryCap:]...)
	}
	return list
}

// WifiSignalClass is the class the app should show for this speaker: see the
// file comment. "" means the agent has no reading and the app keeps the
// firmware's own.
func (s *Server) WifiSignalClass() string {
	return s.wifiQ.classAt(time.Now())
}

func (q *wifiQuality) classAt(now time.Time) string {
	q.mu.Lock()
	idle := wifiSamplesWithin(q.idle, now, wifiIdleKeep)
	busy := wifiSamplesWithin(q.busy, now, wifiBusyKeep)
	q.mu.Unlock()
	return pickWifiClass(idle, busy)
}

// wifiSignalLogMaxAge is how old the newest reading may be and still be
// quoted as the signal of the moment. The firmware reads once a minute; a
// gap of a few minutes means the lines stopped, and an old figure would be
// read as a current one.
const wifiSignalLogMaxAge = 5 * time.Minute

// WifiSignalLogAttrs is the Wi-Fi signal for a log line about the speaker's
// link (the reachability forensics in cmd/agent): the firmware's newest dBm
// reading with its age and what the speaker was doing then (a reading taken
// while playing reads low, see the file comment), and the class the app is
// shown. rssi=none when there is no reading recent enough.
func (s *Server) WifiSignalLogAttrs() []any {
	return s.wifiQ.logAttrs(time.Now())
}

func (q *wifiQuality) logAttrs(now time.Time) []any {
	q.mu.Lock()
	last := q.last
	q.mu.Unlock()
	cls := q.classAt(now)
	if cls == "" {
		cls = "none"
	}
	if last.at.IsZero() || now.Sub(last.at) > wifiSignalLogMaxAge {
		return []any{"rssi", "none", "wifiClass", cls}
	}
	return []any{"rssiDbm", last.dbm, "rssiAgeSec", int(now.Sub(last.at).Seconds()),
		"rssiContext", last.why, "wifiClass", cls}
}

// idleWifiBaseline is the class the idle readings alone support, for the
// dropout marker; ok is false when there is none.
func (s *Server) idleWifiBaseline(now time.Time) (string, bool) {
	q := &s.wifiQ
	q.mu.Lock()
	idle := wifiSamplesWithin(q.idle, now, wifiIdleKeep)
	q.mu.Unlock()
	c := idleWifiClass(idle)
	return c, c != ""
}

// wifiSamplesWithin returns a copy of the samples no older than keep.
func wifiSamplesWithin(list []wifiSample, now time.Time, keep time.Duration) []wifiSample {
	var out []wifiSample
	for _, s := range list {
		if age := now.Sub(s.at); age <= keep && age >= -time.Minute {
			out = append(out, s)
		}
	}
	return out
}

// pickWifiClass is the selection rule, pure: idle readings decide, busy ones
// only raise, busy ones alone that are not good say nothing.
func pickWifiClass(idle, busy []wifiSample) string {
	if len(idle) == 0 && len(busy) == 0 {
		return ""
	}
	busyClass := ""
	if len(busy) > 0 {
		best := busy[0].dbm
		for _, s := range busy[1:] {
			best = max(best, s.dbm)
		}
		busyClass = wlanlive.RSSIToClass(best)
	}
	if c := idleWifiClass(idle); c != "" {
		if busyClass != "" && wifiClassRank(busyClass) > wifiClassRank(c) {
			return busyClass
		}
		return c
	}
	if busyClass != "" && wifiClassRank(busyClass) >= wifiClassRank("GOOD_SIGNAL") {
		return busyClass
	}
	return wifiSignalUnknown
}

// idleWifiClass is the class of the newest idle readings: the median of the
// last wifiIdleConsider once there are wifiIdleQuorum of them, else the best
// one but only when it is good. "" when they support no class.
func idleWifiClass(idle []wifiSample) string {
	if len(idle) == 0 {
		return ""
	}
	if len(idle) > wifiIdleConsider {
		idle = idle[len(idle)-wifiIdleConsider:]
	}
	dbms := make([]int, len(idle))
	for i, s := range idle {
		dbms[i] = s.dbm
	}
	sort.Ints(dbms)
	if len(dbms) >= wifiIdleQuorum {
		// The upper middle of an even count: the benefit of the doubt.
		return wlanlive.RSSIToClass(dbms[len(dbms)/2])
	}
	if c := wlanlive.RSSIToClass(dbms[len(dbms)-1]); wifiClassRank(c) >= wifiClassRank("GOOD_SIGNAL") {
		return c
	}
	return ""
}

// wifiClassRank orders the firmware's signal classes, best highest; 0 for
// anything else.
func wifiClassRank(c string) int {
	switch c {
	case "EXCELLENT_SIGNAL":
		return 4
	case "GOOD_SIGNAL":
		return 3
	case "MARGINAL_SIGNAL":
		return 2
	case "POOR_SIGNAL":
		return 1
	}
	return 0
}

// WifiQualitySnapshot backs the wifi_quality debug section: the readings as
// filed, the context now, and the class reported.
func (s *Server) WifiQualitySnapshot() any {
	q := &s.wifiQ
	now := time.Now()
	q.mu.Lock()
	dump := func(list []wifiSample) []map[string]any {
		out := make([]map[string]any, 0, len(list))
		for _, x := range list {
			out = append(out, map[string]any{"at": x.at.UTC().Format(time.RFC3339), "dbm": x.dbm, "context": x.why})
		}
		return out
	}
	out := map[string]any{
		"idle":       dump(q.idle),
		"busy":       dump(q.busy),
		"contextNow": q.contextAtLocked(now),
		"discarded":  q.discarded,
		"setAside":   q.setAside,
	}
	q.mu.Unlock()
	out["class"] = s.wifiQ.classAt(now)
	return out
}
