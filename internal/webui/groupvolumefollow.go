package webui

// groupvolumefollow.go: in a permanent group, the volume keys of the main
// speaker change the volume of the whole group (Ideas discussion #1429).
//
// Until now a volume key on the main speaker of a group moved that speaker
// alone, and the group could only be turned up or down as one from the app or
// the phone page. This file makes the agent on the main speaker pass the step
// on to every member that is playing along.
//
// What counts, and what does not:
//
//   - ONLY a change a person made on the main speaker itself counts: its own
//     volume keys, or the IR remote pointed at it. Every level STR writes (the
//     app's and the phone page's sliders for this speaker, the group slider,
//     the Spotify app's volume (it moves the members itself, see
//     spotifygroupvolume.go), a muted wake and its restore, the start
//     volume, the volume ceiling's turn-down, an alarm, an announcement) is
//     never passed on. The group slider already wrote every member itself, so
//     passing its echo on would apply it twice.
//   - ONLY a permanent group (the saved, opt-in kind). An ad-hoc zone is left
//     as it was, and so is a stereo pair, which the firmware levels itself.
//   - ONLY the members that are in the live zone right now. A stored member
//     that is asleep, was taken out or plays on its own keeps its level. The
//     one exception are members still waking up with the main speaker: a
//     turn-down made meanwhile reaches them once they joined (passLateSteps).
//   - A member's own volume keys stay local. They change the balance, exactly
//     as the per-speaker sliders do.
//
// The rule is the group slider's rule (#401, desktop-app/frontend/src/views/
// music/group.js setGroupVolume, and zoneVolumeStep for the phone): RELATIVE.
// Every member moves by the same number of steps as the main speaker, from the
// level it had when the gesture began, clamped to 0..100. The offset is always
// measured against that captured baseline and never against the levels the
// writes already produced, so a member that hits 0 or 100 gets its spacing
// back when the key goes the other way. followTarget is that rule; it exists
// once in Go here because the desktop's copy lives in the frontend.
//
// How the agent knows a person pressed a key. The gabbo volumeUpdated frame
// carries a level and nothing about who set it, so the frame alone cannot
// tell. Two layers, in this order:
//
//  1. Exclusion, on every chassis. Each level STR writes into this speaker is
//     marked before the write (noteOwnVolumeWrite), and the frame that reports
//     it back is recognised by its value and dropped. Frames that arrive while
//     STR holds the level for a wake of its own are dropped too.
//  2. Key identity, where the speaker offers it. The firmware's own key trace
//     (internal/boxlog) names VOLUME_UP and VOLUME_DOWN with their producer
//     (console or IR remote) on the chassis whose trace reports them. Once the
//     trace has shown one such key on this speaker, a frame is passed on only
//     when a physical volume key goes with it. A third-party program writing
//     to the Bose port (:8090) is then left alone.
//
// On a chassis whose trace never names the volume key (the sm2 boards: the
// SoundTouch 10, and the sm2 builds of the 20 and 30) only layer 1 exists: a
// frame is passed on when no STR writer explains it. There a third-party
// writer on :8090 is indistinguishable from the key and moves the group too.
// The firmware's own level changes around a power-on are kept out by a settle
// window after standby.
//
// Rules inherited from zonejoinvolume.go and wakelevel.go, all kept:
//
//   - A member that runs STR is written through its own agent, which holds the
//     write behind that speaker's command lock and applies that speaker's own
//     volume ceiling (setJoinerVolume). Never a raw :8090 write first.
//   - Nothing is re-asserted on a timer (#548). A member is written when the
//     main speaker's level changed, once, and never again until it changes
//     again.
//   - A 0 that STR's own mute wrote is never a level to pass on: it is an own
//     write, and it arrives while STR holds the level.
//
// Mute stays local. Neither group slider touches mute, and a mute frame
// carries the unchanged target level, so it is no step. A member that is
// muted is left out of the gesture: a level written to it could lift a mute
// somebody set on purpose.

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

const (
	// ownVolumeEchoWindow is how long a level STR wrote into this speaker is
	// remembered, so the frame that reports it back is recognised. Matched by
	// value and used up by the first frame that carries it, so a key press to
	// a different level inside the window still counts. Same length as the
	// Spotify bridge's echo window (internal/spotify/volumesync.go).
	ownVolumeEchoWindow = 3 * time.Second
	// groupFollowGestureTTL is how long after the last step the captured
	// member levels stay the baseline. A held key or a run of presses adds up
	// on top of them; after a pause the members are read afresh, so a balance
	// somebody changed in between is the new starting point. The phone's
	// group slider trusts its own baseline for the same time.
	groupFollowGestureTTL = groupStepBaseTTL
	// groupFollowKeyHeldMax bounds how long a volume key the trace reported as
	// pressed counts as held when no release line follows. Going from 0 to 100
	// with the key held takes well under this.
	groupFollowKeyHeldMax = 20 * time.Second
	// groupFollowStandbySettle is how long after this speaker left standby its
	// volume frames are not passed on where only exclusion decides. The
	// firmware sets its own level as it powers on (about 30 on a speaker that
	// forgot its level), and that frame is nobody's key press. With key
	// identity the window is not needed and not applied.
	groupFollowStandbySettle = 10 * time.Second
	// groupFollowSkipLogEvery rate-limits the INFO line for a change that is
	// not passed on, per reason: a slider drag or a held key produces a frame
	// per step, and the NAND log must not carry one line for each.
	groupFollowSkipLogEvery = 3 * time.Second
	// keyFrameSteps is how many steps one frame of a volume key can stand for.
	keyFrameSteps = 3
	// maxUnconfirmedWrites bounds the list of own writes whose frame has not
	// come, for a speaker whose frames do not arrive at all.
	maxUnconfirmedWrites = 32
	// groupFollowLookBudget bounds each single read while a gesture begins.
	groupFollowLookBudget = 3 * time.Second
	// groupFollowReadBudget bounds the read before a write.
	groupFollowReadBudget = 2 * time.Second
	// followLagReads is how often a member is read again when it reports a
	// lower level the gesture passed a moment ago: about the second a report
	// can trail a write.
	followLagReads = 3
	// followZoneReads is how often this speaker's zone is asked for before a
	// step of the Spotify app is given up. The steps that arrive meanwhile are
	// not lost, they add up in the gesture.
	followZoneReads = 3
	// groupFollowJump is a rise that is logged whatever the rate limit says.
	groupFollowJump = 25
	// What a member's agent is told about who writes (stationVolumePeerHeader).
	followPeerKeys    = "group"
	followPeerSpotify = "spotify-group"
	followPeerLate    = "late"
	// lateStepsFor is how long after the main speaker was switched on the steps
	// made meanwhile are kept for the members (passLateSteps). They join about
	// 14 to 26 s after it.
	lateStepsFor = time.Minute
	// lateLooks is how often passLateSteps looks for members that can take them.
	lateLooks = 3
)

// groupFollowTiming holds the waits of this file. On the Server so a test can
// install shorter ones without touching package state.
type groupFollowTiming struct {
	// debounce is the pause between the first step of a gesture and the first
	// write to the members. The frames of a held key arrive a few tens of
	// milliseconds apart; the pause lets the first write carry the newest
	// level instead of the first one.
	debounce time.Duration
	// keyBefore is how recently the key trace must have named a physical
	// volume key for a frame to count as that key's.
	keyBefore time.Duration
	// keyWait is how long a frame waits for its key where key identity
	// decides. The trace line was measured to trail the gabbo frame by up to
	// about a second on the Portable (cmd/agent/keytrace.go keyTraceWait).
	keyWait time.Duration
	// memberBudget bounds one member read or write.
	memberBudget time.Duration
	// zoneRetry is the pause before this speaker's zone is read again when
	// the first read got no answer (spotifygroupvolume.go).
	zoneRetry time.Duration
	// lagRetry is the pause between those further reads of a member.
	lagRetry time.Duration
	// slowRead is how long the first read of a member may take. A level that
	// took longer may have steps of the gesture in it already.
	slowRead time.Duration
}

var productionGroupFollowTiming = groupFollowTiming{
	debounce:     150 * time.Millisecond,
	keyBefore:    2 * time.Second,
	keyWait:      1500 * time.Millisecond,
	memberBudget: 10 * time.Second,
	zoneRetry:    time.Second,
	lagRetry:     350 * time.Millisecond,
	slowRead:     700 * time.Millisecond,
}

func (s *Server) groupFollowTimes() groupFollowTiming {
	if s.groupFollowT != nil {
		return *s.groupFollowT
	}
	return productionGroupFollowTiming
}

// followTarget is the group slider's rule for one member: the level it had
// when the gesture began plus the number of steps the main speaker moved since
// then, clamped to 0..100. The clamp is applied to the result only, never to
// the baseline, which is what gives a member its spacing back after it ran
// into 0 or 100.
func followTarget(memberBase, masterAnchor, masterNow int) int {
	v := memberBase + (masterNow - masterAnchor)
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

type ownVolumeMark struct {
	level int
	at    time.Time
	// times is how many writes of the same level in a row this stands for.
	times int
}

// groupFollowMember is one member of a running gesture.
type groupFollowMember struct {
	name string
	addr netip.Addr
	// keys: this member follows the main speaker's volume keys too, not only
	// the Spotify app (a stored member of a permanent group).
	keys bool
	// base is the level the gesture's steps are added to: what the member had
	// when the gesture began. It is not clamped.
	base int
	// want is the level the member should have now. busy while its writer runs;
	// a newer want replaces the one waiting, so a member never has more than
	// one request open and never receives a superseded level after a newer one.
	want int
	busy bool
	// tried is the level the last request asked for, whether or not the
	// member took it: a member that refuses is not asked again until the
	// wanted level changes. sent is the level the member is known to have
	// taken (its own volume ceiling can keep it below what was asked).
	tried, sent int
	// peak is the highest count of steps (groupFollowGesture.off) since the
	// member was last seen where it should be. A level somebody gave it
	// meanwhile is counted on from there (moveBase).
	peak int
	// own are the levels this gesture wrote over in the last moments. A
	// speaker's report can trail a write.
	own []ownVolumeMark
	// start is the member's level when the gesture took it, and mainAt the
	// main speaker's level at that moment, for the safety net (limitRise).
	start, mainAt int
	// mainTop is the main speaker's highest level since then.
	mainTop int
	// resumed: the member is at 0 because the Spotify app silenced the group,
	// and its way up leads back to its old distance (groupFollowState.quiet).
	resumed bool
	// late: the steps from before it joined are not written yet.
	late bool
	// look: ask the member where it is even though it should have its level.
	look bool
}

// groupFollowGesture is one run of steps on the main speaker, by its volume
// keys or in the Spotify app. There is one at a time for both, so a member has
// one writer and an older level never lands after a newer one.
type groupFollowGesture struct {
	// from is the main speaker's level before the first step, level its newest.
	from, level int
	// stepLevel is the level its last step ended at.
	stepLevel int
	// riseFrom is where its steps began after the main speaker was last moved
	// on its own. A silent member comes back only above that.
	riseFrom int
	// keySteps and appSteps are the steps to pass on, summed up: from the
	// volume keys, and from the Spotify app. A change nobody asked to pass on
	// is in neither, so it cannot reach a member.
	keySteps, appSteps int
	// appPeak and allPeak are the highest counts so far, of the Spotify app's
	// steps and of both together.
	appPeak, allPeak int
	how              string
	lastAt           time.Time
	// ended: the main speaker was moved by something that is not passed on.
	// The next step begins a new gesture as soon as the writers are done.
	ended bool
	// loading while the member list is being read; ready once it is there.
	loading, ready bool
	members        []*groupFollowMember
	inFlight       int
	// app: the Spotify app took part. lastApp: the newest step is its.
	app, lastApp bool
	// equal: a stereo pair, whose halves play at one level.
	equal bool
	// silent: the Spotify app turned the group to 0. flat: it did so while the
	// main speaker's level was not known, so there is no distance to return to.
	silent, flat bool
	// zeroed: the Spotify app asked for 0 since the members were last given
	// their levels. A member somebody turned up meanwhile is silenced too.
	zeroed bool
	// checking: afterZero is waiting to look whether the silence is over.
	checking bool
	// late are the steps in keySteps from before the members joined. waits: they
	// are not passed on yet while a member is still silent.
	late  int
	waits bool
}

// quietDistance is where a silenced member stood: how far above the main
// speaker, and the highest level that one had with it.
type quietDistance struct{ dist, main int }

// quietStepLocked keeps the distances for a step of the group. When the main
// speaker stands above the level it had with a member, it was turned up on its
// own meanwhile: that part is not the member's, or it would come back far
// louder than it was. Caller holds f.mu.
func (f *groupFollowState) quietStepLocked(from, to int) {
	for addr, q := range f.quiet {
		q.dist -= max(0, from-q.main)
		q.main = max(q.main, from, to)
		f.quiet[addr] = q
	}
}

// off is the number of steps the member has to make.
func (g *groupFollowGesture) off(m *groupFollowMember) int {
	if m.keys {
		return g.appSteps + g.keySteps
	}
	return g.appSteps
}

// moveBase makes level the one the member's further steps are added to.
// Whether the steps since it was last seen came before or after it was moved
// there is not known. The way up is then not made and the way down is: never
// louder.
func (g *groupFollowGesture) moveBase(m *groupFollowMember, level int) {
	m.base = level - max(m.peak, g.off(m))
	m.sent, m.tried = level, level
	m.start, m.mainAt, m.mainTop = level, g.level, g.level
}

// expired reports whether the gesture is over, so the next step begins a new
// one. A gesture whose writes are still on their way is kept even past the
// pause: a second set of writers for the same members could deliver an older
// level after a newer one.
func (g *groupFollowGesture) expired(now time.Time) bool {
	return (g.ended || now.Sub(g.lastAt) > groupFollowGestureTTL) && g.inFlight == 0 && !g.loading
}

// keepDistanceLocked remembers how far above the main speaker the member is as
// the Spotify app silences the group. A member that is silent already keeps
// the distance it has, and one that was at 0 before has none to come back to.
// Caller holds f.mu.
func (f *groupFollowState) keepDistanceLocked(g *groupFollowGesture, m *groupFollowMember) {
	if g.equal || g.flat || m.resumed || m.start == 0 {
		return
	}
	if f.quiet == nil {
		f.quiet = map[netip.Addr]quietDistance{}
	}
	f.quiet[m.addr] = quietDistance{dist: m.base + g.off(m) - g.level, main: m.mainTop}
}

// wantedLocked is the level a member should have now. Caller holds f.mu.
func (s *Server) wantedLocked(g *groupFollowGesture, m *groupFollowMember) int {
	switch {
	case g.silent:
		return 0
	case g.equal:
		return g.level
	}
	want := s.limitRise(g, m, followTarget(m.base, 0, g.off(m)))
	if g.late != 0 {
		want = max(want, min(m.start, 1)) // steps nobody heard do not silence it
	}
	return want
}

// limitRise is the safety net under the arithmetic above: whatever it comes
// to, a member never rises by more than the main speaker rose since the
// gesture took the member, and never at all when the main speaker fell. It
// never lowers a member. When it holds something back, that is either a
// mistake worth knowing or a main speaker that was moved by hand in the middle
// of the gesture; the line carries every input.
func (s *Server) limitRise(g *groupFollowGesture, m *groupFollowMember, want int) int {
	limit := max(m.start+max(0, g.level-m.mainAt), m.sent)
	if m.resumed && g.stepLevel <= g.riseFrom {
		limit = m.sent // not yet on the way up: it stays silent
	}
	if want <= limit {
		return want
	}
	if !m.resumed && s.skipLogDueLocked("rise "+m.addr.String(), time.Now()) {
		s.logger.Warn("group volume: held a member back, it would have risen by more than the main speaker",
			"member", m.name, "ip", m.addr.String(), "wanted", want, "limit", limit,
			"memberStart", m.start, "memberBase", m.base, "memberNow", m.sent,
			"masterFrom", g.from, "masterAtStart", m.mainAt, "masterNow", g.level,
			"keySteps", g.keySteps, "spotifySteps", g.appSteps, "origin", g.how)
	}
	return limit
}

// groupFollowPending is a step that waits for its key (key identity only).
type groupFollowPending struct {
	// step is what the frames that wait add up to, from and to are for the log.
	step, from, to int
	at             time.Time
}

// groupFollowState is everything this file keeps. Own mutex, never taken
// while newPlayLevel's or quietWakeState's is held.
type groupFollowState struct {
	mu sync.Mutex
	// The main speaker's level: last is what its newest frame said, writes are
	// the levels STR gave it since that no frame has confirmed yet. A write is
	// newer than any frame that does not report it, so while there is one, a
	// frame is no step. again counts further writes of the level in last: the
	// firmware may report those or not.
	last      int
	lastKnown bool
	writes    []ownVolumeMark
	again     ownVolumeMark
	// given are the levels STR wrote in the last moments, confirmed or not.
	given []ownVolumeMark
	// steady is the last level that was not STR's to hold for a wake.
	steady      int
	steadyKnown bool
	// quiet is each member's distance to the main speaker, kept while the
	// Spotify app has the group at 0.
	quiet map[netip.Addr]quietDistance
	// zeroAt is when the Spotify app turned the group to 0, zero again when it
	// has turned it up since.
	zeroAt time.Time
	// inStandby and leftStandbyAt follow the gabbo source edges.
	inStandby     bool
	leftStandbyAt time.Time
	// late is the sum of the volume key steps since this speaker was switched
	// on, as long as they reached nobody (passLateSteps).
	late int
	// hand: this speaker's level was last moved by something that is not STR.
	hand bool
	// The key trace: when it last named a physical volume key, which of the
	// two keys it reported as held, and whether it has named one at all since
	// the agent started. Only then does "no key in the trace" mean nobody
	// pressed one, and not a speaker whose trace never reports the key.
	keyAt      time.Time
	keyDown    map[string]time.Time
	keysTraced bool

	gesture *groupFollowGesture
	pending *groupFollowPending
	// noFollowersAt is when nobody was found to follow this speaker
	// (spotifygroupvolume.go).
	noFollowersAt time.Time

	skipLogged map[string]time.Time
	// Counters for the debug section.
	passed, skipped int
	lastSkip        string
}

// noteOwnVolumeWrite marks a level STR is about to write into THIS speaker.
// Call it before the write: the speaker's frame can arrive before the HTTP
// call returns. The frame that reports the level back is then not taken for a
// key press and not passed on to a group.
func (s *Server) noteOwnVolumeWrite(level int) {
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noteWriteLocked(level, time.Now())
	if g := f.gesture; g != nil && g.level != level {
		// No step of the gesture: the next one starts from here.
		g.level, g.ended = level, true
	}
}

// NoteOwnVolumeWrite is noteOwnVolumeWrite for the Spotify engine, which
// writes the Spotify app's volume into this speaker. SpotifyVolumeStep follows
// with the step.
func (s *Server) NoteOwnVolumeWrite(level int) {
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noteWriteLocked(level, time.Now())
}

// noteWriteLocked remembers a level STR writes into this speaker. Caller holds
// f.mu.
func (f *groupFollowState) noteWriteLocked(level int, now time.Time) {
	// A step that still waits for its key was made before this write.
	f.pending = nil
	f.hand = false
	if level != f.last {
		f.late = 0 // those steps led to a level that is gone
	}
	f.given = append(pruneOwnVolumeMarks(f.given, now), ownVolumeMark{level: level, at: now})
	switch n := len(f.writes); {
	case n > 0 && f.writes[n-1].level == level:
		f.writes[n-1].at = now
		f.writes[n-1].times++
	case n == 0 && f.lastKnown && f.last == level:
		f.again = ownVolumeMark{level: level, at: now, times: f.again.times + 1}
	default:
		if n >= maxUnconfirmedWrites {
			f.writes = append(f.writes[:0], f.writes[1:]...)
		}
		f.writes = append(f.writes, ownVolumeMark{level: level, at: now, times: 1})
	}
}

func pruneOwnVolumeMarks(list []ownVolumeMark, now time.Time) []ownVolumeMark {
	keep := list[:0]
	for _, mk := range list {
		if now.Sub(mk.at) < ownVolumeEchoWindow {
			keep = append(keep, mk)
		}
	}
	return keep
}

// ownVolumeWritePending reports whether level is the echo of one of STR's own
// writes, without using it up (takeOwnWriteLocked does that).
func (s *Server) ownVolumeWritePending(level int) bool {
	now := time.Now()
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ownWriteLocked(level, now) >= 0 || f.repeatsOwnLocked(level, now)
}

// ownWriteLocked finds the write a frame with this level reports, -1 when
// there is none. Caller holds f.mu.
func (f *groupFollowState) ownWriteLocked(level int, now time.Time) int {
	for i, w := range f.writes {
		if w.level == level && now.Sub(w.at) < ownVolumeEchoWindow {
			return i
		}
	}
	return -1
}

func (f *groupFollowState) repeatsOwnLocked(level int, now time.Time) bool {
	return f.again.times > 0 && f.again.level == level && f.last == level && now.Sub(f.again.at) < ownVolumeEchoWindow
}

// takeOwnWriteLocked reports whether a frame with this level is the echo of
// one of STR's own writes. The frames come in the order of the writes, so the
// writes before the one found are used up with it. Caller holds f.mu.
func (f *groupFollowState) takeOwnWriteLocked(level int, now time.Time) bool {
	if i := f.ownWriteLocked(level, now); i >= 0 {
		w := f.writes[i]
		f.again = ownVolumeMark{level: level, at: w.at, times: w.times - 1}
		f.writes = append(f.writes[:0], f.writes[i+1:]...)
		return true
	}
	if f.repeatsOwnLocked(level, now) {
		f.again.times--
		return true
	}
	return false
}

// SetVolumeKeyTraceHealthyFn wires the key trace's liveness
// (boxlog.Reader.Healthy). Key identity decides only while the trace runs;
// with a trace that stopped, a silent trace says nothing about the keys.
func (s *Server) SetVolumeKeyTraceHealthyFn(fn func() bool) { s.volumeKeyTraceHealthyFn = fn }

// NoteBoxVolumeKey is the key trace's report of a volume key a PERSON pressed
// on this speaker or its IR remote (cmd/agent OnKeyEvent hands over only
// physical producers). name is VOLUME_UP or VOLUME_DOWN. released is the
// key going up; hasRelease says whether this kind of trace line reports a
// release at all (the DEBUG trace does, the analytics line does not), because
// only then can a key count as held between two lines. Never blocks.
func (s *Server) NoteBoxVolumeKey(name string, released, hasRelease bool, at time.Time) {
	if at.IsZero() {
		at = time.Now()
	}
	// A person's hand on the volume: a watch after a restore leaves the
	// level alone from here (echoOf).
	s.newPlayLevel.noteUserVolumeAction()
	s.groupWake.forgetMuteLeft()
	f := &s.groupFollow
	f.mu.Lock()
	first := !f.keysTraced
	f.keysTraced = true
	f.keyAt = at
	if f.keyDown == nil {
		f.keyDown = map[string]time.Time{}
	}
	switch {
	case released:
		delete(f.keyDown, name)
	case hasRelease:
		// Stamped by every line of the key, so a key counts as held for
		// groupFollowKeyHeldMax after the last thing the trace said about it.
		f.keyDown[name] = at
	}
	p := f.pending
	f.pending = nil
	var start *groupFollowGesture
	if p != nil {
		// The step that was waiting for its key: it is that key's.
		start = s.acceptStepLocked(p.step, f.last, false, "the key trace named the volume key", time.Now())
	}
	f.mu.Unlock()
	if first {
		s.logger.Info("group volume: the key trace names this speaker's volume keys, from now on only a key press on it or its remote moves a permanent group",
			"key", name)
	}
	if start != nil {
		go s.groupFollowLoad(start)
	}
}

// keyEvidenceLocked reports whether the key trace says a person is pressing,
// or just pressed, a volume key. Caller holds f.mu.
func (f *groupFollowState) keyEvidenceLocked(now time.Time, before time.Duration) bool {
	if !f.keyAt.IsZero() && now.Sub(f.keyAt) < before {
		return true
	}
	for _, downAt := range f.keyDown {
		if now.Sub(downAt) < groupFollowKeyHeldMax {
			return true
		}
	}
	return false
}

// noteGroupFollowSource follows the gabbo source edge for the settle window
// after standby. Called from NoteBoxSourceChanged, on the gabbo read loop.
func (s *Server) noteGroupFollowSource(from, to string) {
	f := &s.groupFollow
	f.mu.Lock()
	switch {
	case to == "STANDBY":
		f.inStandby = true
		f.late = 0
	case from == "STANDBY":
		f.inStandby = false
		f.late = 0
		f.leftStandbyAt = time.Now()
	default:
		f.inStandby = false
	}
	f.mu.Unlock()
}

// followDoc returns the stored group when it is one whose main speaker passes
// its volume keys on, and otherwise why not. quiet is true when there is
// simply no stored group, which is every standalone speaker on every volume
// step and not worth a log line.
func (s *Server) followDoc() (z zones.Zone, why string, quiet bool) {
	if s.zones == nil {
		return z, "no group is stored", true
	}
	z, ok := s.zones.Get()
	switch {
	case !ok || len(z.Slaves) == 0:
		return z, "no group is stored", true
	case z.Stereo:
		return z, "a stereo pair levels itself", false
	case !z.Permanent:
		return z, "the group is not a permanent one", false
	}
	return z, "", false
}

// noteGroupFollowLevel sees every volume frame of this speaker (level >= 0),
// after the volume ceiling and the muted-wake bookkeeping. held says STR is
// holding the level for a wake of its own. It decides whether the change is a
// person's key press on the main speaker of a permanent group and, if so,
// hands it to the gesture. Called on the gabbo read loop: it only does
// arithmetic under its own mutex, everything that talks to a speaker runs in
// a goroutine that ends with the gesture.
//
// It returns whether the frame echoed one of STR's own writes, so the other
// listeners of the frame (stationvolume.go) need not consume the mark again.
func (s *Server) noteGroupFollowLevel(level int, held bool) (own bool) {
	raw := level
	// The members follow the level the main speaker really plays at. A key
	// held past this speaker's own ceiling reports levels above it for the
	// moment the turn-down takes (maxvolume.go); those are no steps.
	if limit, ok := s.maxVolume(); ok && level > limit {
		level = limit
	}
	now := time.Now()
	t := s.groupFollowTimes()
	f := &s.groupFollow
	f.mu.Lock()
	own = f.takeOwnWriteLocked(raw, now)
	prev, known := f.last, f.lastKnown
	f.last, f.lastKnown = level, true
	if !held {
		f.steady, f.steadyKnown = level, true
	}
	if !known || level == prev {
		// The first frame since the agent started has nothing to be a step
		// from; a frame at the same level is a mute, a repeat, or a key held
		// at the ceiling.
		f.mu.Unlock()
		return own
	}
	overtaken := false
	if !own && len(f.writes) > 0 {
		// Pressed before a write of STR's, or the frame of that write never
		// came. The step starts from one of these levels then. Below all of
		// them it is a way down for certain; anything else only says where
		// the speaker is.
		low := prev
		for _, w := range f.writes {
			low = min(low, w.level)
		}
		if overtaken = level >= low; !overtaken {
			prev = low
		}
		// Those whose frame can still come stay.
		f.writes = pruneOwnVolumeMarks(f.writes, now)
	}
	if !own && !overtaken && max(level-prev, prev-level) > keyFrameSteps {
		// Too far for a key, and to a level STR has just given: the late frame
		// of a write that counted as confirmed, because a key press had passed
		// the level of a newer one.
		f.given = pruneOwnVolumeMarks(f.given, now)
		overtaken = slices.ContainsFunc(f.given, func(w ownVolumeMark) bool { return w.level == raw })
	}
	skip := func(reason string, quiet bool) {
		// A change that is not passed on still moved the main speaker. It is
		// no step, so it never reaches a member, and the gesture is over: the
		// next step starts from where everybody is then. What STR wrote itself
		// was taken in when it was written.
		if g := f.gesture; g != nil && !own && !overtaken {
			g.level, g.ended = level, true
		}
		info := s.skipLogDueLocked(reason, now) && !quiet
		f.skipped++
		f.lastSkip = reason
		f.mu.Unlock()
		if info {
			s.logger.Info("group volume: not passing this speaker's volume change on to a group",
				"reason", reason, "from", prev, "to", level, "userActivityAgoMs", s.userActivityAgoMs(now))
		} else {
			s.logger.Debug("group volume: not passing this speaker's volume change on to a group",
				"reason", reason, "from", prev, "to", level)
		}
	}
	switch {
	case own:
		skip("STR wrote this level itself (a slider, the Spotify app, a wake, the start volume, the ceiling, an alarm)", false)
		return
	case held:
		skip("STR holds the level for a wake of its own", false)
		return
	case overtaken:
		skip("STR wrote another level at the same time", false)
		return
	}
	f.hand = true
	if _, why, quiet := s.followDoc(); why != "" {
		skip(why, quiet)
		return
	}
	keyIdentity := f.keysTraced && s.volumeKeyTraceHealthyFn != nil && s.volumeKeyTraceHealthyFn()
	var start *groupFollowGesture
	switch {
	case f.keyEvidenceLocked(now, t.keyBefore):
		start = s.acceptStepLocked(level-prev, level, false, "the key trace named the volume key", now)
	case keyIdentity:
		// The trace reports this speaker's volume keys and has not named one
		// for this frame yet. Its line can trail the frame, so the step waits
		// for it, bounded, and is dropped when no key comes: then somebody
		// else wrote the level (a third-party program on the Bose port).
		if p := f.pending; p != nil {
			p.step += level - prev
			p.to = level
		} else {
			p = &groupFollowPending{step: level - prev, from: prev, to: level, at: now}
			f.pending = p
			time.AfterFunc(t.keyWait, func() { s.dropPendingStep(p) })
		}
	case f.inStandby:
		skip("the speaker is in standby", false)
		return
	case !f.leftStandbyAt.IsZero() && now.Sub(f.leftStandbyAt) < groupFollowStandbySettle:
		skip("the speaker just left standby and sets its own level", false)
		return
	case s.groupWake.episodeActive():
		skip("STR woke this speaker for a group operation a moment ago", false)
		return
	default:
		start = s.acceptStepLocked(level-prev, level, false, "no STR writer explains it (this speaker's key trace does not name the volume key)", now)
	}
	f.mu.Unlock()
	if start != nil {
		go s.groupFollowLoad(start)
	}
	return own
}

// dropPendingStep ends the wait of a step whose key never came.
func (s *Server) dropPendingStep(p *groupFollowPending) {
	f := &s.groupFollow
	f.mu.Lock()
	if f.pending != p {
		f.mu.Unlock()
		return // its key came, or a newer wait replaced it
	}
	f.pending = nil
	if g := f.gesture; g != nil {
		g.level, g.ended = f.last, true
	}
	f.skipped++
	f.lastSkip = "no volume key press on this speaker or its remote goes with it"
	f.mu.Unlock()
	s.logger.Info("group volume: not passing this speaker's volume change on to a group",
		"reason", "no volume key press on this speaker or its remote goes with it (somebody else wrote the level, such as a program on the Bose port)",
		"from", p.from, "to", p.to, "waitedMs", time.Since(p.at).Milliseconds(),
		"userActivityAgoMs", s.userActivityAgoMs(time.Now()))
}

// skipLogDueLocked reports whether the INFO line for reason is due, and
// stamps it. Caller holds f.mu.
func (s *Server) skipLogDueLocked(reason string, now time.Time) bool {
	f := &s.groupFollow
	if f.skipLogged == nil {
		f.skipLogged = map[string]time.Time{}
	}
	if last, ok := f.skipLogged[reason]; ok && now.Sub(last) < groupFollowSkipLogEvery {
		return false
	}
	f.skipLogged[reason] = now
	return true
}

// userActivityAgoMs is how long ago the speaker last reported a key press of
// any kind on its gabbo bus or in its key trace, -1 when never or not wired.
// Logged with every decision so a bundle shows whether that signal goes with
// a volume key on a chassis whose trace does not name it.
func (s *Server) userActivityAgoMs(now time.Time) int64 {
	if s.userActivityFn == nil {
		return -1
	}
	at := s.userActivityFn()
	if at.IsZero() {
		return -1
	}
	return now.Sub(at).Milliseconds()
}

// acceptStepLocked takes a step that ends at level into the running gesture, or
// begins one. app says it is the Spotify app's. It returns the gesture when its
// member list still has to be read, for the caller to start groupFollowLoad
// once f.mu is released. Caller holds f.mu.
func (s *Server) acceptStepLocked(step, level int, app bool, how string, now time.Time) *groupFollowGesture {
	f := &s.groupFollow
	f.quietStepLocked(level-step, level)
	g := f.gesture
	if g == nil || g.expired(now) {
		g = &groupFollowGesture{from: level - step}
		f.gesture = g
		g.riseFrom = g.from
	} else if level-step != g.stepLevel {
		g.riseFrom = level - step
	}
	if app {
		g.appSteps += step
		g.app = true
		g.silent = level == 0 || g.flat
		f.zeroAt = time.Time{}
		if level == 0 {
			f.zeroAt, g.zeroed = now, true
		}
	} else {
		g.keySteps += step
		s.noteSingleLevel(s.boxHost, level)
		// A frame this soon after the 0 can be a key press from before it. Its
		// step counts, the silence stays.
		// afterZero looks again when that time is over.
		fresh := now.Sub(f.zeroAt) < ownVolumeEchoWindow
		g.silent = fresh || g.silent && (level == 0 || g.flat)
		if fresh && level > 0 && !g.checking {
			g.checking = true
			time.AfterFunc(ownVolumeEchoWindow-now.Sub(f.zeroAt), func() { s.afterZero(g) })
		}
	}
	g.level, g.stepLevel, g.lastAt, g.how, g.lastApp = level, level, now, how, app
	g.appPeak = max(g.appPeak, g.appSteps)
	g.allPeak = max(g.allPeak, g.appSteps+g.keySteps)
	if g.ready {
		s.applyGestureLocked(g)
		return nil
	}
	if max(step, -step) > keyFrameSteps {
		f.late = 0 // too far for a key: the firmware can have set that level
	} else if !app {
		f.late += step
	}
	if g.loading {
		return nil
	}
	g.loading = true
	return g
}

// afterZero ends the silence of the Spotify app's 0 for volume keys pressed
// right after it: the members then take the steps made meanwhile. The main
// speaker is asked for its level, because a key frame from before the 0 looks
// the same and leaves it at 0.
func (s *Server) afterZero(g *groupFollowGesture) {
	ctx, cancel := context.WithTimeout(context.Background(), groupFollowReadBudget)
	v, err := s.readMemberVolume(ctx, s.boxHost)
	cancel()
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	g.checking = false
	if err != nil || v.Target == 0 || f.gesture != g || !g.silent || g.flat || g.level == 0 {
		return
	}
	if left := ownVolumeEchoWindow - time.Since(f.zeroAt); left > 0 {
		g.checking = true // there was another 0
		time.AfterFunc(left, func() { s.afterZero(g) })
		return
	}
	g.silent = false
	s.applyGestureLocked(g)
}

// applyGestureLocked sets every member's wanted level from the steps so far
// and starts a writer for each member that has none running. Caller holds f.mu.
func (s *Server) applyGestureLocked(g *groupFollowGesture) {
	for _, m := range g.members {
		m.peak = max(m.peak, g.off(m))
		m.mainTop = max(m.mainTop, g.level)
		m.want = s.wantedLocked(g, m)
		if g.zeroed && g.silent {
			s.groupFollow.keepDistanceLocked(g, m)
		}
		m.look = m.look || g.zeroed
		if (m.want != m.tried || m.look) && !m.busy {
			m.busy = true
			g.inFlight++
			go s.groupFollowWrite(g, m)
		}
	}
	g.zeroed = false
}

// groupFollowLoad begins a gesture: it reads the level each member has, which
// is the baseline the whole gesture counts from, and finds out who is in the
// live group. Runs once per gesture and ends.
func (s *Server) groupFollowLoad(g *groupFollowGesture) {
	t := s.groupFollowTimes()
	f := &s.groupFollow
	z, why, _ := s.followDoc()
	// The levels first, of everybody who may turn out to follow. The longer
	// this waits, the more of the steps could already be in a level that is
	// read: a member somebody moved meanwhile, or one that joined and was
	// given the main speaker's level.
	reads := map[netip.Addr]<-chan followRead{}
	for _, m := range z.Slaves {
		if addr, ok := lanPeerAddr(m.IP); ok && reads[addr] == nil {
			reads[addr] = s.readFollowBase(addr)
		}
	}
	time.Sleep(t.debounce)
	live, stereo, zoneErr := s.liveFollowers()
	for i := 1; i < followZoneReads && zoneErr != nil && s.gestureHasApp(g); i++ {
		time.Sleep(t.zoneRetry)
		live, stereo, zoneErr = s.liveFollowers()
	}
	if zoneErr != nil {
		live = s.followersByAsking(z)
	}
	// Who follows the volume keys is a stricter question than who follows at
	// all (followDoc, followLiveMembers).
	var keyed []followLiveMember
	if why == "" {
		ctx, cancel := context.WithTimeout(context.Background(), groupFollowLookBudget)
		keyed, why = s.followLiveMembers(ctx, z)
		cancel()
	}
	keyAddrs := make(map[netip.Addr]bool, len(keyed))
	for _, m := range keyed {
		keyAddrs[m.addr] = true
	}
	all := keyed
	for _, m := range live {
		if !keyAddrs[m.addr] {
			all = append(all, m)
		}
	}
	early := make(map[netip.Addr]bool, len(all))
	for _, m := range all {
		if early[m.addr] = reads[m.addr] != nil; !early[m.addr] {
			reads[m.addr] = s.readFollowBase(m.addr)
		}
	}
	var members []*groupFollowMember
	ready := 0
	for _, lm := range all {
		rd := <-reads[lm.addr]
		switch {
		case rd.err != nil:
			s.logger.Warn("group volume: a member did not answer, leaving it out of this volume change",
				"member", lm.name, "ip", lm.addr.String(), "err", rd.err)
		case rd.v.Muted:
			s.logger.Info("group volume: a member is muted, leaving it out of this volume change",
				"member", lm.name, "ip", lm.addr.String(), "level", rd.v.Actual)
		default:
			// The target and not the actual level: a speaker on its way to a
			// level reports steps in between as the actual one.
			lv := rd.v.Target
			if lv > 0 {
				ready++
			}
			members = append(members, &groupFollowMember{name: lm.name, addr: lm.addr, keys: keyAddrs[lm.addr],
				base: lv, want: lv, sent: lv, tried: lv, start: lv, mainAt: g.from, mainTop: g.from})
			early[lm.addr] = early[lm.addr] && rd.took <= t.slowRead
		}
	}

	f.mu.Lock()
	switch {
	case g.waits && ready < len(all) && f.late < 0:
		members, all, keyed, why = nil, nil, nil, "a member is still silent, looking again"
	case len(keyed) > 0:
		// f.late has the steps of this gesture in it too.
		if f.late < min(0, g.keySteps) && !g.app && time.Since(f.leftStandbyAt) < lateStepsFor {
			g.late = f.late - g.keySteps
			g.keySteps = f.late
		}
		f.late = 0
	case !g.app:
		members = nil
	}
	if len(members) == 0 {
		// Nobody to move. The next step looks again.
		if f.gesture == g {
			f.gesture = nil
		}
		g.loading, g.ended = false, true
		from, to, app := g.from, g.level, g.app
		warn := true
		switch {
		case app && zoneErr != nil:
			why = "the speaker did not say who follows it: " + zoneErr.Error()
		case len(all) > 0 && (app || len(keyed) > 0):
			why = "no member of the group could take it (none answered, or all are muted)"
		default:
			warn = false
			if app {
				f.noFollowersAt = time.Now()
			}
		}
		f.skipped++
		f.lastSkip = why
		f.mu.Unlock()
		switch {
		case warn:
			s.logger.Warn("group volume: could not pass this speaker's volume change on to the group", "reason", why, "from", from, "to", to)
		case !app:
			s.logger.Info("group volume: not passing this speaker's volume change on to a group", "reason", why, "from", from, "to", to)
		}
		return
	}
	for _, m := range members {
		if m.peak = g.appPeak; m.keys {
			m.peak = g.allPeak
		}
		back, quiet := f.quiet[m.addr]
		switch {
		case quiet && m.sent == 0:
			// Silenced by the Spotify app: the way up leads to its distance.
			m.base = back.dist + g.stepLevel - g.off(m)
			m.start, m.resumed = m.base, true
		case !early[m.addr]:
			// Read too late to know which steps its level already has.
			g.moveBase(m, m.sent)
		}
		m.late = g.late != 0
		if m.sent != 0 {
			delete(f.quiet, m.addr)
		}
	}
	g.members, g.equal = members, stereo
	g.loading, g.ready = false, true
	from, to, how, late := g.from, g.level, g.how, g.late
	s.applyGestureLocked(g)
	f.mu.Unlock()
	s.logger.Info("group volume: a volume change of the main speaker moves the group",
		"group", z.Name, "from", from, "to", to, "members", len(members), "following", len(all), "storedMembers", len(z.Slaves),
		"why", how, "lateSteps", late, "stereoPair", stereo, "userActivityAgoMs", s.userActivityAgoMs(time.Now()))
}

// passLateSteps gives the members that just joined the turn-down this speaker's
// volume keys made since it was switched on, while they were still waking up.
// Runs after every /setZone of the permanent group. It only begins a gesture;
// groupFollowLoad adds the steps once it finds the members.
//
// Only the way down is passed on, never below 1. The way up is not: with the
// others still silent a person turns the one speaker up to fill the room, and
// all of them would join that loud. A missed step up costs one more key press,
// which moves the whole group.
//
// The member has the last word (refusesLateSteps): the level read here can be
// one its firmware set for a moment, and only its own agent knows that, or that
// a person changed it.
func (s *Server) passLateSteps() {
	f := &s.groupFollow
	for try := range lateLooks {
		// The members' own levels settle first, as for any joiner.
		time.Sleep(s.zoneTimes().joinVolumeConfirmAfter)
		now := time.Now()
		f.mu.Lock()
		late := f.late
		if late >= 0 || now.Sub(f.leftStandbyAt) > lateStepsFor {
			f.mu.Unlock()
			if late != 0 {
				s.logger.Info("group volume: the steps from before the members joined are not passed on, only a recent turn-down is", "steps", late)
			}
			return
		}
		if g := f.gesture; g != nil && !g.expired(now) {
			f.mu.Unlock()
			continue // a step under way takes them along, or finds nobody yet
		}
		g := &groupFollowGesture{from: f.last, level: f.last, stepLevel: f.last, riseFrom: f.last, lastAt: now,
			how: "volume keys from before the members joined", loading: true, waits: try < lateLooks-1}
		f.gesture = g
		f.mu.Unlock()
		s.groupFollowLoad(g)
	}
}

// refusesLateSteps reports, on the member, whether it keeps its level instead
// of taking level from passLateSteps: a wake still holds it, a person set it
// since STR woke it (with a slider, a key the trace named, or anything else no
// STR writer explains), or level is no turn-down of the level it plays at.
func (s *Server) refusesLateSteps(level int) bool {
	f := &s.groupFollow
	f.mu.Lock()
	no := f.hand || level >= f.last
	f.mu.Unlock()
	return no || level >= s.rememberedAwakeLevel() || s.groupWake.holding() || s.groupWake.levelAskedFor() ||
		s.newPlayLevel.userChangedSince(s.groupWake.heldSince())
}

// gestureHasApp reports whether the Spotify app takes part in the gesture.
func (s *Server) gestureHasApp(g *groupFollowGesture) bool {
	s.groupFollow.mu.Lock()
	defer s.groupFollow.mu.Unlock()
	return g.app
}

// followRead is a member's answer to the read of its level.
type followRead struct {
	v    boxapi.Volume
	err  error
	took time.Duration
}

// readFollowBase asks a member for its level without waiting for the answer.
func (s *Server) readFollowBase(addr netip.Addr) <-chan followRead {
	out := make(chan followRead, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), groupFollowLookBudget)
		defer cancel()
		began := time.Now()
		v, err := s.readMemberVolume(ctx, addr.String())
		out <- followRead{v: v, err: err, took: time.Since(began)}
	}()
	return out
}

// groupFollowWrite is one member's writer. It runs while that member's wanted
// level differs from the one last sent, one request at a time, always with
// the newest level, and ends when the two agree. So a held key costs a member
// as many requests as it can answer, and never a queue of them.
func (s *Server) groupFollowWrite(g *groupFollowGesture, m *groupFollowMember) {
	t := s.groupFollowTimes()
	f := &s.groupFollow
	for {
		f.mu.Lock()
		if m.want == m.tried && !m.look {
			m.busy = false
			g.inFlight--
			f.mu.Unlock()
			return
		}
		m.look = false
		f.mu.Unlock()
		if !s.memberTakesWrite(g, m) {
			continue
		}
		f.mu.Lock()
		want, was := m.want, m.sent
		masterFrom, masterTo, fromApp := g.from, g.level, g.lastApp
		late := m.late && want < m.start
		f.mu.Unlock()

		peer := followPeerKeys
		if fromApp {
			peer = followPeerSpotify
		}
		if late {
			peer = followPeerLate
		}
		ctx, cancel := context.WithTimeout(context.Background(), t.memberBudget)
		took, err := s.writeFollower(ctx, m.addr, want, peer)
		cancel()

		now := time.Now()
		f.mu.Lock()
		if late && (err != nil || took == 0) {
			// It keeps its level. Steps made since it joined still count.
			m.late = false
			m.base -= g.late
			m.peak = g.late
			m.tried, m.want = was, s.wantedLocked(g, m)
			f.mu.Unlock()
			s.logger.Info("group volume: a member did not take the steps from before it joined",
				"member", m.name, "ip", m.addr.String(), "level", was, "wanted", want, "err", err)
			continue
		}
		// Tried either way: a member that did not take the level is not
		// hammered with it. The next step tries again with the level that is
		// right then.
		m.tried = want
		if want > 0 && !g.silent {
			// Its silence is over, also when the answer got lost: a distance
			// that is used twice would be louder than anybody set it.
			delete(f.quiet, m.addr)
		}
		if err == nil {
			f.passed++
			m.late = false
			s.noteSingleLevel(m.addr.String(), took)
			m.own = append(pruneOwnVolumeMarks(m.own, now), ownVolumeMark{level: m.sent, at: now})
			m.sent = took
			if took > 0 && !g.silent {
				m.resumed = false
			}
		}
		// A drag in the Spotify app writes many times; a jump is always worth
		// its line.
		info := !fromApp || want-was >= groupFollowJump ||
			s.skipLogDueLocked("member "+m.addr.String(), now)
		f.mu.Unlock()
		if err != nil {
			s.logger.Warn("group volume: a member could not be reached, it keeps its level",
				"member", m.name, "ip", m.addr.String(), "wanted", want, "was", was, "err", err)
			continue
		}
		log := s.logger.Debug
		if info {
			log = s.logger.Info
		}
		log("group volume: passed the main speaker's volume change on to a member",
			"member", m.name, "ip", m.addr.String(), "memberFrom", was, "memberTo", took,
			"wanted", want, "masterFrom", masterFrom, "masterTo", masterTo, "origin", peer)
	}
}

// memberTakesWrite looks at the member right before it is written and reports
// whether there is still something to write.
//
// A person can move one member while the main speaker's level is being moved
// too, on that member's own slider or keys. The level they chose is then what
// the rest of the gesture counts from. Without this look the next step put the
// member back to where the gesture had it, against the person's hand (#2929).
// A muted member is left alone. A member that cannot be read is only
// written downwards.
func (s *Server) memberTakesWrite(g *groupFollowGesture, m *groupFollowMember) bool {
	f := &s.groupFollow
	f.mu.Lock()
	equal := g.equal
	f.mu.Unlock()
	if equal {
		return true
	}
	for try := 0; ; try++ {
		ctx, cancel := context.WithTimeout(context.Background(), groupFollowReadBudget)
		v, err := s.readMemberVolume(ctx, m.addr.String())
		cancel()
		if err != nil {
			// Somebody may have turned it down meanwhile. Down it is written
			// all the same, up only once it answers.
			f.mu.Lock()
			due := m.want <= m.sent
			if !due {
				m.tried = m.want
			}
			f.mu.Unlock()
			return due
		}
		now := time.Now()
		f.mu.Lock()
		if v.Muted {
			m.tried = m.want
			f.mu.Unlock()
			return false
		}
		was, moved := m.sent, false
		switch {
		case v.Target == m.sent:
			m.peak = g.off(m)
		case v.Target == m.tried:
			// A write that was reported as failed has landed after all.
			m.sent, m.peak = m.tried, g.off(m)
		case v.Target == m.want && g.partnerAtLocked(m, v.Target):
			// Its other half took it along.
			m.sent, m.tried, m.peak = m.want, m.want, g.off(m)
		case g.silent && v.Target < m.sent:
			// A report that trails, or a person who turned it down. Silence does
			// not wait to find out, and comes back to the lower of the two.
			moved = true
		case g.wroteLevelLocked(m, v.Target, now):
			if m.want > v.Target {
				// Or a person who turned the member to a level the drag had
				// passed. A report that trails catches up; a person's
				// level stays.
				if try < followLagReads {
					f.mu.Unlock()
					time.Sleep(s.groupFollowTimes().lagRetry)
					continue
				}
				moved = true
			}
		default:
			moved = true
		}
		if moved {
			g.moveBase(m, v.Target)
			m.peak = g.off(m)
			m.resumed = false
			if delete(f.quiet, m.addr); g.silent {
				f.keepDistanceLocked(g, m)
			}
			m.want = s.wantedLocked(g, m)
		}
		// Silence is written over any other level the member reports.
		due := m.want != m.tried || g.silent && v.Target > 0
		f.mu.Unlock()
		if moved {
			s.logger.Info("group volume: a member was moved on its own meanwhile, counting on from its new level",
				"member", m.name, "ip", m.addr.String(), "expected", was, "level", v.Target)
		}
		return due
	}
}

// wroteLevelLocked reports whether level is one this gesture gave the member
// a moment ago, so that reading it means a report that trails the write. A
// level of its other half counts too (partnerAtLocked). Caller holds f.mu.
func (g *groupFollowGesture) wroteLevelLocked(m *groupFollowMember, level int, now time.Time) bool {
	if g.partnerAtLocked(m, level) {
		return true
	}
	for _, o := range g.members {
		if o.base != m.base {
			continue
		}
		o.own = pruneOwnVolumeMarks(o.own, now)
		for _, mk := range o.own {
			if mk.level == level {
				return true
			}
		}
	}
	return false
}

// partnerAtLocked reports whether another member that started at the same level
// was given this one: the two halves of a stereo pair inside a group take each
// other's level from their firmware. Caller holds f.mu.
func (g *groupFollowGesture) partnerAtLocked(m *groupFollowMember, level int) bool {
	for _, o := range g.members {
		if o != m && o.base == m.base && (level == o.sent || level == o.tried) {
			return true
		}
	}
	return false
}

// followLiveMember is a member of the stored group that plays along now.
type followLiveMember struct {
	name string
	addr netip.Addr
}

// followLiveMembers returns the stored members that are in this speaker's
// live zone right now, or why nobody is to be written.
//
// This speaker has to LEAD that zone: a member can hold a copy of the group
// document, and its firmware names the same main speaker, so the deviceIDs
// decide (liveGroupView explains why senderIsMaster cannot). A stored member
// the firmware does not list is asleep, was taken out or plays on its own
// (groupView's rule for the phone's slider, Gaestebad 2026-09-06), and keeps
// its level. When this speaker's own zone cannot be read, each member is
// asked whose zone it is in instead of trusting the document blindly.
func (s *Server) followLiveMembers(ctx context.Context, z zones.Zone) ([]followLiveMember, string) {
	if s.boxHost == "" && s.rejoinLiveZoneFn == nil {
		return nil, "the speaker's address is not known"
	}
	self := strings.TrimSpace(s.rejoinSelfDeviceID(ctx))
	if self == "" {
		return nil, "this speaker did not say who it is, so it is not known whether it leads the group"
	}
	if !strings.EqualFold(self, strings.TrimSpace(z.Master)) {
		return nil, "this speaker is a member of the stored group, its own volume stays local"
	}
	live, err := s.rejoinLiveZone(ctx, s.boxHost)
	if err == nil && strings.TrimSpace(live.Master) == "" {
		return nil, "the group is not playing together right now (the members are asleep or out)"
	}
	if err == nil && !strings.EqualFold(strings.TrimSpace(live.Master), self) {
		return nil, "this speaker follows another speaker right now"
	}
	inLiveIP := map[string]string{}
	inLiveID := map[string]string{}
	for _, m := range live.Members {
		ip := strings.TrimSpace(m.IP)
		if ip != "" {
			inLiveIP[ip] = ip
		}
		if id := strings.ToUpper(strings.TrimSpace(m.DeviceID)); id != "" {
			inLiveID[id] = ip
		}
	}
	var out []followLiveMember
	for _, m := range z.Slaves {
		ip := strings.TrimSpace(m.IP)
		id := strings.ToUpper(strings.TrimSpace(m.DeviceID))
		if err == nil {
			// IP first, deviceID second: a two-chip chassis is listed under
			// another deviceID than discovery stored (newlyJoinedMembers).
			// The firmware's address is the fresher one of the two.
			liveIP, ok := inLiveIP[ip]
			if !ok && id != "" {
				liveIP, ok = inLiveID[id]
			}
			if !ok {
				s.logger.Info("group volume: a stored member is not in the live group (asleep, taken out, or playing on its own), it keeps its level",
					"member", s.memberLogName(m), "ip", ip)
				continue
			}
			if liveIP != "" {
				ip = liveIP
			}
		} else if ip == "" || !strings.EqualFold(strings.TrimSpace(s.rejoinReadZoneMaster(ctx, ip)), self) {
			s.logger.Info("group volume: this speaker's zone could not be read and a stored member does not report following it, it keeps its level",
				"member", s.memberLogName(m), "ip", ip, "err", err)
			continue
		}
		addr, ok := lanPeerAddr(ip)
		if !ok {
			continue // nothing to call without a LAN address
		}
		out = append(out, followLiveMember{name: s.memberLogName(m), addr: addr})
	}
	if len(out) == 0 {
		return nil, "no stored member is in the live group right now (asleep, taken out, or playing on its own)"
	}
	return out, ""
}

// memberLogName is a member's name for the log: the one the peer list knows,
// else its address.
func (s *Server) memberLogName(m zones.Member) string {
	if m.IP == "" {
		return m.DeviceID
	}
	return s.peerName(m)
}

// GroupVolumeFollowSnapshot is the group_volume_follow debug section: which of
// the two ways decides on this speaker, and what happened last.
func (s *Server) GroupVolumeFollowSnapshot() map[string]any {
	_, why, _ := s.followDoc()
	traceHealthy := s.volumeKeyTraceHealthyFn != nil && s.volumeKeyTraceHealthyFn()
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	decides := "exclusion: a volume change no STR writer explains"
	if f.keysTraced && traceHealthy {
		decides = "key identity: a volume key in the speaker's key trace"
	}
	out := map[string]any{
		"decidesBy":           decides,
		"volumeKeysTraced":    f.keysTraced,
		"keyTraceHealthy":     traceHealthy,
		"leadsPermanentGroup": why == "",
		"notFollowingBecause": why,
		"lastLevel":           f.last,
		"lastLevelKnown":      f.lastKnown,
		"memberWrites":        f.passed,
		"notPassedOn":         f.skipped,
		"lastNotPassedOn":     f.lastSkip,
	}
	if !f.keyAt.IsZero() {
		out["lastVolumeKeyAgoSec"] = int(time.Since(f.keyAt).Seconds())
	}
	if g := f.gesture; g != nil {
		out["lastGesture"] = map[string]any{
			"from": g.from, "to": g.level, "members": len(g.members), "why": g.how,
			"keySteps": g.keySteps, "spotifySteps": g.appSteps,
			"agoSec": int(time.Since(g.lastAt).Seconds()),
		}
	}
	return out
}
