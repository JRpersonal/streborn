package oled

// Display notices: short messages STR draws on the speaker's own panel for
// things the Bose firmware never shows, because STR does them behind its back
// (a key saved by holding it, a key that is empty, keys written back after a
// reboot, "find this speaker").
//
// A notice is a 32x32 symbol and up to three lines of text. It fades in for
// 150 ms, holds, and hands the panel back; BoseApp repaints its own screen
// within a frame, exactly as after the splash. The panel is taken the same way
// as for the splash and the games (panel_linux.go): only BoseApp's flip thread
// is held, never anything else.
//
// One worker shows one notice at a time, at most one every noticeGap. While a
// notice shows, or the gap after its start runs, only the newest request is
// kept (a lower-priority one never replaces a pending higher-priority one),
// and a request identical to the one showing or pending is dropped. The splash
// and the games own the panel first: a game or an update takes it from a
// running notice, the splash at start-up interrupts one and lets it show
// again afterwards, and a notice never starts while a game round runs.
//
// The held-key screen (keyhold.go) is the one exception to the gap: it starts
// at once, ends a running notice (identify excepted), and the outcome of that
// held key replaces it within the same panel hold.
//
// The sleep timer's notice is the other one: a newer sleep notice takes over
// a showing one inside the same panel hold, and one waiting behind a sleep
// notice does not wait for the gap (sleep.go). Every other kind keeps the
// rules above.
//
// The per-speaker switch is NoticesFlagPath, absent = on. Only the identify
// notice ignores it: it is the answer to a button the user just pressed.

import (
	"log/slog"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// NoticesFlagPath is the per-speaker switch for the notices. Absent means on.
// A var so tests can redirect it.
var NoticesFlagPath = "/mnt/nv/streborn/display-notices"

// NoticesEnabled reads the notices switch, with the same parsing as Enabled.
func NoticesEnabled() bool { return flagOn(NoticesFlagPath) }

// NoticeKind names a notice in the log and in tests.
type NoticeKind string

// The notices STR shows.
const (
	NoticeSavedByKey   NoticeKind = "saved-key"
	NoticeSavedFromApp NoticeKind = "saved-app"
	NoticeAlreadyOnKey NoticeKind = "already-on-key"
	NoticeSwapped      NoticeKind = "swapped"
	NoticeNotSaved     NoticeKind = "not-saved"
	NoticeEmptyKey     NoticeKind = "empty-key"
	NoticeRestored     NoticeKind = "keys-restored"
	NoticeIdentify     NoticeKind = "identify"
	NoticePreset       NoticeKind = "preset"
	NoticePresetFailed NoticeKind = "preset-failed"
	NoticeFolderMoved  NoticeKind = "folder-moved"
)

type noticeIcon int

const (
	iconKeyCheck noticeIcon = iota
	iconKeyEqual
	iconKeyX
	iconKeyEmpty
	iconRestored
	iconIdentify
	iconKeyHold
	iconKey
	iconMoon
	iconBass
	iconShuffle
	iconRepeat
	iconHeart
	iconHeartOff
	iconBattery
)

// Notice is one message for the panel. Build it with the constructors below.
type Notice struct {
	Kind NoticeKind
	// Key is the preset key the notice is about (the count of keys for
	// NoticeRestored).
	Key int
	// Twice: the notice is about Key pressed twice, its second row. The
	// symbol is the key drawn twice and says it alone: the text carries no
	// number for it.
	Twice bool
	// Line1 is the big line (the track screen's large face), Line2 and Line3
	// the small ones (its small face); all already sanitised to what the
	// face can draw and cut to the panel's width. The preset notice is the
	// one exception: its three lines are the station name in one face, face
	// (PresetPlaying).
	Line1, Line2, Line3 string
	// Hold is how long the notice stays, fade-in included.
	Hold time.Duration
	// Bar, when above 0, draws a bar filled to that fraction (0..1).
	Bar float64
	// Bypass shows the notice even when notices are switched off.
	Bypass bool

	prio int
	icon noticeIcon
	// face is the smooth face the preset notice's lines are drawn in, nil
	// for every other notice (large line 1, small lines 2 and 3).
	face *smoothFont
	// swap, set by the queue for a notice a newer one of its kind may take
	// over in place (sleep.go), is where playNotice picks that one up.
	swap *noticeSwap
}

func (n Notice) same(o Notice) bool {
	return n.Kind == o.Kind && n.Key == o.Key && n.Twice == o.Twice && n.Line1 == o.Line1 && n.Line2 == o.Line2 && n.Line3 == o.Line3
}

func keyNotice(kind NoticeKind, icon noticeIcon, key int, l1, l2 string, hold time.Duration, prio int) Notice {
	return Notice{
		Kind: kind, Key: key, icon: icon, prio: prio, Hold: hold,
		Line1: fitLine(l1, smoothLarge),
		Line2: fitLine(l2, smoothSmall),
	}
}

// twice marks n as being about its key pressed twice.
func twice(n Notice) Notice {
	n.Twice = true
	return n
}

// fitLine makes s one line of face f: sanitised for the smooth font (case and
// accents kept, as on the track screen) and, when it is wider than the
// panel's text width, cut with an ellipsis.
func fitLine(s string, f *smoothFont) string {
	lines, _ := wrapWidth(sanitizeSmooth(s, trackTextMax), f, noticeTextW, 1)
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}

// SavedByKey: a held preset key stored name.
func SavedByKey(key int, name string) Notice {
	return keyNotice(NoticeSavedByKey, iconKeyCheck, key, "SAVED "+strconv.Itoa(key), name, 2500*time.Millisecond, 2)
}

// SavedFromApp: the app or the phone page stored something on slot, 1..12.
func SavedFromApp(slot int) Notice {
	if presets.IsRow2(slot) {
		return twice(keyNotice(NoticeSavedFromApp, iconKeyCheck, presets.KeyOf(slot), "SAVED", "From STR app", 2*time.Second, 2))
	}
	return keyNotice(NoticeSavedFromApp, iconKeyCheck, slot, "SAVED "+strconv.Itoa(slot), "From STR app", 2*time.Second, 2)
}

// SavedOnRowTwo: a tap followed by a hold of key stored name on the key's
// second row.
func SavedOnRowTwo(key int, name string) Notice {
	return twice(keyNotice(NoticeSavedByKey, iconKeyCheck, key, "SAVED", name, 2500*time.Millisecond, 2))
}

// MovedToRowTwo: a tap followed by a hold of key brought over the item that
// sat on other, and other got what the second row had (otherName), or became
// empty.
func MovedToRowTwo(key, other int, otherName string) Notice {
	return twice(keyNotice(NoticeSwapped, iconKeyCheck, key, "SAVED", oldOne(other, otherName), 3*time.Second, 2))
}

// oldOne says where the item a save replaced went: otherName came onto slot,
// or slot became empty when there was none. A second-row key is
// named in words beside the symbol of another key: small key caps inside a
// 9 px line were too cramped to read, and the first row's sentences with
// ", twice" in them are wider than the panel.
func oldOne(slot int, otherName string) string {
	row2 := presets.IsRow2(slot)
	switch {
	case row2 && otherName == "":
		return "Key " + presets.KeyName(slot) + ": empty"
	case row2:
		return "Old one: key " + presets.KeyName(slot)
	case otherName == "":
		return "Key " + presets.KeyName(slot) + " now empty"
	}
	return "Old one now on " + presets.KeyName(slot)
}

// AlreadyOnKey: a save was refused because the item already sits on other. For
// a second-row slot (7..12) the symbol is not the key that was held, so the
// small line names it too.
func AlreadyOnKey(other int) Notice {
	if presets.IsRow2(other) {
		return twice(keyNotice(NoticeAlreadyOnKey, iconKeyEqual, presets.KeyOf(other), "ALREADY ON", "Key "+presets.KeyName(other), 3*time.Second, 2))
	}
	return keyNotice(NoticeAlreadyOnKey, iconKeyEqual, other, "ON KEY "+strconv.Itoa(other), "Already saved", 3*time.Second, 2)
}

// Swapped: a held key took over the item that sat on other, and other got
// what the held key had (otherName), or became empty.
func Swapped(key, other int, otherName string) Notice {
	return keyNotice(NoticeSwapped, iconKeyCheck, key, "SAVED "+strconv.Itoa(key), oldOne(other, otherName), 3*time.Second, 2)
}

// NotSaved: what plays cannot be kept on key.
func NotSaved(key int) Notice {
	return keyNotice(NoticeNotSaved, iconKeyX, key, "NOT SAVED", "Source not supported", 3*time.Second, 2)
}

// NotSavedNow: what plays could be kept, but this hold was not.
func NotSavedNow(key int) Notice {
	return keyNotice(NoticeNotSaved, iconKeyX, key, "NOT SAVED", "Please try again", 3*time.Second, 2)
}

// NotSavedRowTwo and NotSavedNowRowTwo are the two for key held after a tap,
// so what stays as it was is the key pressed twice, drawn as while it was held.
func NotSavedRowTwo(key int) Notice    { return twice(NotSaved(key)) }
func NotSavedNowRowTwo(key int) Notice { return twice(NotSavedNow(key)) }

// EmptyKey: a hardware press on a key that holds nothing.
func EmptyKey(key int) Notice {
	return keyNotice(NoticeEmptyKey, iconKeyEmpty, key, "KEY "+strconv.Itoa(key), "Empty. Set in STR app", 2500*time.Millisecond, 1)
}

// KeysRestored: the reconcile wrote n keys back after a reboot.
func KeysRestored(n int) Notice {
	l1 := strconv.Itoa(n) + " KEYS"
	if n == 1 {
		l1 = "1 KEY"
	}
	return keyNotice(NoticeRestored, iconRestored, n, l1, "Restored after reboot", 2*time.Second, 0)
}

// PresetPlaying: a preset key switched the station while STR's track or clock
// screen holds the panel. BoseApp shows the key and the station on its own
// screen, but under the track screen nobody saw it: the station just changed.
// The key carries the number; the station name is the text, on up to three
// lines in the track screen's large face, mixed case, wrapped by pixel width
// and centred: the same lettering the track screen brings back when the
// notice ends. In the dot matrix the name flashed up in capitals first, so
// "the font looks different for a moment" at every station switch
// (discussion #1305). A word the large face cannot fit on one line
// ("Deutschlandfunk") reads worse split than the whole name a size smaller,
// so such a name takes the small face, the station's size on the track
// screen; the track screen scrolls such a title instead, which a notice of
// 2.5 s cannot.
func PresetPlaying(key int, name string) Notice {
	n := Notice{Kind: NoticePreset, Key: key, icon: iconKey, prio: 1, Hold: 2500 * time.Millisecond, face: smoothLarge}
	name = sanitizeSmooth(name, trackTextMax)
	if hasWideWord(name, smoothLarge, presetTextW) {
		n.face = smoothSmall
	}
	lines, _ := wrapWidth(name, n.face, presetTextW, 3)
	if len(lines) == 0 {
		lines = []string{"Preset"}
	}
	n.Line1 = lines[0]
	if len(lines) > 1 {
		n.Line2 = lines[1]
	}
	if len(lines) > 2 {
		n.Line3 = lines[2]
	}
	return n
}

// PresetPlayingRowTwo is PresetPlaying for key pressed twice: the symbol is
// the key drawn twice over the name of its second station.
func PresetPlayingRowTwo(key int, name string) Notice { return twice(PresetPlaying(key, name)) }

// PresetFailed: the station a preset key switched to did not start playing,
// whatever the reason. Without it the track screen just came back with the new
// name over silence, which read as playing.
func PresetFailed(key int, name string) Notice {
	n := keyNotice(NoticePresetFailed, iconKeyX, key, "FAILED", name, 4*time.Second, 2)
	n.Line3 = fitLine("Did not start playing", smoothSmall)
	return n
}

// FolderMoved: a folder key (slot, 1..12) whose saved file addresses the media server no
// longer has (a USB stick swapped on a router's media server: the server
// answers, every old path is gone). Saving the folder on the key again is the
// only cure, so the notice says that instead of a bare "failed".
func FolderMoved(slot int) Notice {
	n := keyNotice(NoticeFolderMoved, iconKeyX, presets.KeyOf(slot), "KEY "+strconv.Itoa(slot), "Music not found", 5*time.Second, 2)
	if presets.IsRow2(slot) {
		n.Line1, n.Twice = "FAILED", true
	}
	n.Line3 = fitLine("Save folder again", smoothSmall)
	return n
}

// Identify: "find this speaker", HELLO and its name with pulsing rings.
func Identify(name string) Notice {
	n := keyNotice(NoticeIdentify, iconIdentify, 0, "HELLO", name, 5*time.Second, 3)
	n.Bypass = true
	return n
}

// noticeTextW is the widest a notice line may be: the track screen's text
// block, the panel less a pixel each side.
const noticeTextW = blockBoxW

// accentBase maps an accented Latin letter to its base letter, for the
// letters NFD would split (stdlib has no normaliser).
var accentBase = func() map[rune]rune {
	groups := map[rune]string{
		'A': "ÀÁÂÃĀĂĄǍȦẠẢẤẦẨẪẬẮẰẲẴẶ",
		'C': "ÇĆĈĊČ",
		'D': "Ď",
		'E': "ÈÉÊËĒĔĖĘĚẸẺẼẾỀỂỄỆ",
		'G': "ĜĞĠĢǦ",
		'H': "Ĥ",
		'I': "ÌÍÎÏĨĪĬĮİỈỊ",
		'J': "Ĵ",
		'K': "ĶǨ",
		'L': "ĹĻĽĿ",
		'N': "ÑŃŅŇ",
		'O': "ÒÓÔÕŌŎŐƠỌỎỐỒỔỖỘỚỜỞỠỢ",
		'R': "ŔŖŘ",
		'S': "ŚŜŞŠȘ",
		'T': "ŢŤȚ",
		'U': "ÙÚÛŨŪŬŮŰŲƯỤỦỨỪỬỮỰ",
		'W': "Ŵ",
		'Y': "ÝŶŸỲỴỶỸ",
		'Z': "ŹŻŽ",
	}
	m := map[rune]rune{}
	for base, s := range groups {
		for _, r := range s {
			m[r] = base
		}
	}
	return m
}()

// ---- queue ----

const (
	// noticeGap is the least time between the starts of two notices.
	noticeGap = 3 * time.Second
	// noticeBusyWait is how long a notice waits for the panel while the
	// splash holds it (or BoseApp's display is not up yet) before it is
	// dropped.
	noticeBusyWait = 20 * time.Second
	noticeFadeIn   = 0.15 // seconds
)

type noticeQueue struct {
	mu        sync.Mutex
	pending   *Notice
	showing   bool
	cur       Notice
	lastStart time.Time
	// lastKind is the kind of the notice started last: a sleep notice
	// following a sleep notice skips the start gap (Notice.supersedes).
	lastKind NoticeKind
	// curSwap is the showing notice's in-place hand-over, nil for a notice
	// nothing takes over from.
	curSwap   *noticeSwap
	curQuit   chan struct{}
	curDone   chan struct{}
	quitOnce  *sync.Once
	requeue   bool
	wake      chan struct{}
	startOnce sync.Once
	// held is the newest held-key session (keyhold.go) until it is over,
	// heldReq the one the worker has still to start, curSession the one on
	// the panel.
	held       *heldSession
	heldReq    *heldSession
	curSession *heldSession

	now        func() time.Time
	sleep      func(time.Duration)
	enabled    func() bool
	supported  func() bool
	gameActive func() bool
	ready      func() bool
	acquire    func() bool
	release    func()
	show       func(n Notice, quit <-chan struct{}) error
	// showSession keeps a held-key session on the panel until it is over.
	showSession func(s *heldSession, quit <-chan struct{}) error
	busyWait    time.Duration
}

var noticeLog atomic.Pointer[slog.Logger]

// SetNoticeLogger sets where the notice lines go (slog.Default otherwise).
func SetNoticeLogger(l *slog.Logger) { noticeLog.Store(l) }

func noticeLogger() *slog.Logger {
	if l := noticeLog.Load(); l != nil {
		return l
	}
	return slog.Default()
}

func newNoticeQueue() *noticeQueue {
	q := &noticeQueue{
		wake:       make(chan struct{}, 1),
		now:        time.Now,
		sleep:      time.Sleep,
		enabled:    NoticesEnabled,
		supported:  panelSupported,
		gameActive: GameActive,
		// Not before the firmware's display controller is up (splash.go,
		// panelMayHold): a notice in that window is retried, then dropped.
		ready: panelMayHold,
		// The track screen holds the panel for long stretches; a notice
		// ends it first and it comes back afterwards (track.go).
		acquire: func() bool {
			yieldTrack("notice")
			return busy.TryLock()
		},
		release:  busy.Unlock,
		show:     playNotice,
		busyWait: noticeBusyWait,
	}
	q.showSession = func(s *heldSession, quit <-chan struct{}) error { return playSession(q, s, quit) }
	return q
}

var notices = newNoticeQueue()

// Show queues n for the panel and returns at once. Safe from any goroutine.
func Show(n Notice) { notices.post(n) }

func (q *noticeQueue) post(n Notice) {
	q.startOnce.Do(func() { go q.loop() })
	q.mu.Lock()
	if q.attach(n) {
		// the outcome of a held key replaces its held-key screen in place
		q.mu.Unlock()
		return
	}
	if q.showing && q.curSwap != nil && n.supersedes(q.cur.Kind) && !q.cur.same(n) && q.curSwap.offer(n) {
		// A newer sleep or bass step takes over the showing one inside the
		// same panel hold: no hand-back, no gap (sleep.go, bass.go).
		q.cur = n
		q.mu.Unlock()
		noticeLogger().Info("display notice shown", "kind", string(n.Kind), "key", n.Key,
			"line1", n.Line1, "line2", n.Line2, "durationMs", n.Hold.Milliseconds(), "replaced", true)
		return
	}
	switch {
	case q.pending != nil && q.pending.same(n), q.showing && q.cur.same(n):
		q.mu.Unlock()
		noticeLogger().Debug("display notice skipped", "kind", string(n.Kind), "key", n.Key, "reason", "same notice already queued")
		return
	case q.pending != nil && q.pending.prio > n.prio:
		q.mu.Unlock()
		noticeLogger().Debug("display notice skipped", "kind", string(n.Kind), "key", n.Key, "reason", "a more important notice is waiting")
		return
	}
	if q.pending != nil {
		noticeLogger().Debug("display notice skipped", "kind", string(q.pending.Kind), "key", q.pending.Key, "reason", "replaced by a newer notice")
	}
	q.pending = &n
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *noticeQueue) loop() {
	for range q.wake {
		q.drain()
	}
}

// drain shows pending notices until none is left.
func (q *noticeQueue) drain() {
	for {
		q.mu.Lock()
		if s := q.heldReq; s != nil {
			// A held key goes first and never waits for the start gap: it
			// must be on the panel before the firmware draws its message.
			q.heldReq = nil
			q.mu.Unlock()
			q.runSession(s)
			continue
		}
		if q.pending == nil {
			q.mu.Unlock()
			return
		}
		if wait := q.lastStart.Add(noticeGap).Sub(q.now()); !q.lastStart.IsZero() && wait > 0 && !q.pending.supersedes(q.lastKind) {
			q.mu.Unlock()
			q.sleepGap(wait)
			continue // the newest pending notice wins after the gap
		}
		n := *q.pending
		q.pending = nil
		q.mu.Unlock()
		q.run(n)
	}
}

// sleepGap waits out the start gap, but wakes early for a held key, which
// does not wait for the gap.
func (q *noticeQueue) sleepGap(d time.Duration) {
	for d > 0 {
		q.mu.Lock()
		held := q.heldReq != nil
		q.mu.Unlock()
		if held {
			return
		}
		step := min(d, heldPanelPoll)
		q.sleep(step)
		d -= step
	}
}

func (q *noticeQueue) skip(n Notice, reason string) {
	noticeLogger().Debug("display notice skipped", "kind", string(n.Kind), "key", n.Key, "reason", reason)
}

// run shows one notice, or drops it with a reason.
func (q *noticeQueue) run(n Notice) {
	if !n.Bypass && !q.enabled() {
		q.skip(n, "off")
		return
	}
	if !q.supported() {
		q.skip(n, "unsupported panel")
		return
	}
	deadline := q.now().Add(q.busyWait)
	for {
		if q.gameActive() {
			q.skip(n, "busy")
			return
		}
		if q.ready() && q.acquire() {
			if !q.gameActive() {
				break
			}
			q.release()
			q.skip(n, "busy")
			return
		}
		q.mu.Lock()
		newer := q.pending != nil
		if !newer && q.heldReq != nil {
			// A held key goes first; this notice waits behind it.
			q.pending = &n
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
		if newer {
			q.skip(n, "replaced by a newer notice")
			return
		}
		if q.now().After(deadline) {
			q.skip(n, "busy")
			return
		}
		q.sleep(500 * time.Millisecond)
	}
	quit := make(chan struct{})
	done := make(chan struct{})
	var swap *noticeSwap
	if swapsInPlace(n.Kind) {
		swap = &noticeSwap{}
	}
	n.swap = swap
	q.mu.Lock()
	q.showing, q.cur, q.curSwap = true, n, swap
	q.curQuit, q.curDone, q.quitOnce, q.requeue = quit, done, &sync.Once{}, false
	q.lastStart, q.lastKind = q.now(), n.Kind
	q.mu.Unlock()
	noticeLogger().Info("display notice shown", append([]any{"kind", string(n.Kind), "key", n.Key,
		"line1", n.Line1, "line2", n.Line2, "durationMs", n.Hold.Milliseconds()}, holdAttrs("notice")...)...)
	err := q.show(n, quit)
	q.release()
	var left *Notice
	if swap != nil {
		// a takeover that arrived as the hold ended shows the normal way
		left = swap.close()
	}
	q.mu.Lock()
	q.showing, q.curSwap = false, nil
	if left != nil && q.pending == nil {
		left.swap = nil
		q.pending = left
	}
	again := q.requeue && q.pending == nil
	if again {
		n.swap = nil
		q.pending = &n
		q.lastStart = time.Time{}
	}
	q.mu.Unlock()
	close(done)
	if err != nil {
		noticeLogger().Warn("display notice ended early", "kind", string(n.Kind), "key", n.Key, "err", err)
	}
}

// active reports whether a notice is showing or waiting; the track screen
// stays off the panel meanwhile.
func (q *noticeQueue) active() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.showing || q.pending != nil
}

// stop takes the panel back from a running notice and waits (bounded) until
// it is released. With requeue the notice shows again afterwards, unless a
// newer one is waiting by then.
func (q *noticeQueue) stop(requeue bool) {
	q.mu.Lock()
	if !q.showing {
		q.mu.Unlock()
		return
	}
	q.requeue = requeue
	quit, done, once := q.curQuit, q.curDone, q.quitOnce
	q.mu.Unlock()
	once.Do(func() { close(quit) })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	if requeue {
		select {
		case q.wake <- struct{}{}:
		default:
		}
	}
}

// acquirePanel is how the splash, the update screen and the games take the
// panel: a running notice is ended first (requeue: shown again afterwards),
// then the panel lock is taken, retried briefly while the notice lets go.
func acquirePanel(requeue bool) bool {
	yieldTrack("splash or game")
	notices.stop(requeue)
	for i := 0; i < 20; i++ {
		if busy.TryLock() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// playNotice draws n on the panel until its hold time is up or quit closes.
// A notice of a kind that a newer one may take over (n.swap) switches to
// that one in place, without a new fade-in, and holds for its full time.
func playNotice(n Notice, quit <-chan struct{}) error {
	r := newNoticeRenderer(n)
	hold := n.Hold.Seconds()
	maxDur := n.Hold + time.Second
	if n.swap != nil {
		maxDur = sleepNoticeMax
	}
	base := 0.0
	return play(func(t float64, buf []byte) bool {
		if n.swap != nil {
			if nn, ok := n.swap.take(); ok {
				r = newNoticeRenderer(nn)
				hold = nn.Hold.Seconds()
				// start past the fade: the panel is already lit
				base = t - noticeFadeIn
			}
		}
		r.frame(t-base, buf)
		return t-base < hold
	}, nil, maxDur, quit)
}

// ---- drawing ----

// Layout on the 128x100 panel.
const (
	iconX, iconY = 48, 4
	// line1Y, line2Y and line3Y are the baselines of a notice's lines: the
	// first in the track screen's large face (capitals 45..56, where the
	// dot matrix's 14 px capitals stood at 44..57), the other two in its
	// small face (capitals 66..73 and 78..85), 12 px apart so the second
	// line's descenders stay clear of the third line's capitals.
	line1Y = 57
	line2Y = 74
	line3Y = 86
	barY   = 89
	// keySize is the edge of a preset key, keyGap the dark columns between
	// the two of a key pressed twice. The app and the phone page draw the
	// same shape as small key caps.
	keySize = 26
	keyGap  = 1
	// keyCX and keyNumY place the number inside the preset key: centred on
	// the key's middle column, its 14 px digits on the rows the dot-matrix
	// number used (13..26).
	keyCX   = iconX + 3 + keySize/2
	keyNumY = iconY + 9 + 14
	// presetLineY and presetTextW place the station name of a preset
	// notice: up to three lines of the track screen's large face
	// (smoothLarge, capitals 12 px) under the key. presetLineY is the first
	// line's baseline, its capitals start 7 px under the key, and the next
	// lines follow baseline to baseline as a wrapped title does on the
	// track screen (presetLineStep), so the third line's descenders end
	// 6 px above the panel's edge. Each line is wrapped to presetTextW and
	// centred. A name in the small face keeps the first baseline and the
	// track screen's small line step.
	presetLineY = 52
	presetTextW = blockBoxW
	lvlLine1    = 15
	lvlLine2    = 9
	lvlLine3    = 6
	badgeCX     = 78
	badgeCY     = 34
)

// noticeRenderer draws one notice. Static notices are drawn once at full
// level and only scaled during the fade-in; the identify notice is animated
// and drawn every frame.
type noticeRenderer struct {
	n    Notice
	full []byte
}

func newNoticeRenderer(n Notice) *noticeRenderer {
	r := &noticeRenderer{n: n, full: make([]byte, FrameSize)}
	r.draw(0, r.full)
	return r
}

func (r *noticeRenderer) animated() bool { return r.n.icon == iconIdentify || r.n.icon == iconKeyHold }

// frame renders time t (seconds since the notice started) into buf.
func (r *noticeRenderer) frame(t float64, buf []byte) {
	src := r.full
	if r.animated() {
		r.draw(t, buf)
		src = buf
	}
	fade := 256
	if t < noticeFadeIn {
		fade = int(math.Max(t, 0) / noticeFadeIn * 256)
	}
	if fade >= 256 {
		if !r.animated() {
			copy(buf, src)
		}
		return
	}
	for i, v := range src {
		buf[i] = byte((int(v)*fade + 128) >> 8)
	}
}

// draw paints the notice at full level, animation state at time t.
func (r *noticeRenderer) draw(t float64, buf []byte) {
	clear(buf)
	c := canvas(buf)
	n := r.n
	// The badge sits at the symbol's bottom right corner: a pair reaches
	// half a key and its gap further right than one key.
	bx := badgeCX
	if n.Twice {
		bx += (keySize + keyGap) / 2
	}
	switch n.icon {
	case iconKeyCheck, iconKeyEqual, iconKeyX:
		c.presetKey(n.Key, n.Twice, false)
		c.badge(n.icon, bx)
	case iconKeyHold:
		c.presetKey(n.Key, n.Twice, false)
		c.badge(n.icon, bx)
		c.busyDots(int(t*3), bx)
	case iconKeyEmpty:
		c.presetKey(n.Key, n.Twice, true)
	case iconMoon:
		c.bigMoon()
	case iconBass:
		c.bassIcon()
	case iconBattery:
		c.bigBattery()
	case iconShuffle:
		c.shuffleIcon()
	case iconRepeat:
		c.repeatIcon()
	case iconHeart:
		c.heartIcon()
	case iconHeartOff:
		c.heartOffIcon()
	case iconKey:
		c.presetKey(n.Key, n.Twice, false)
		for i, l := range []string{n.Line1, n.Line2, n.Line3} {
			c.smoothText(l, n.face, presetLineY+i*presetLineStep(n.face), lvlLine1)
		}
		return
	case iconRestored:
		for row := 0; row < 2; row++ {
			for col := 0; col < 3; col++ {
				c.roundRect(iconX+2+col*10, iconY+4+row*10, 8, 8, 2, 10, false)
			}
		}
		c.badge(iconRestored, bx)
	case iconIdentify:
		const cx, cy = iconX + 16, iconY + 16
		c.disc(cx, cy, 3, 15)
		for i, rad := range []int{8, 13} {
			p := 0.5 + 0.5*math.Sin(2*math.Pi*(t*1.2-float64(i)*0.3))
			c.ring(cx, cy, rad, 4+int(11*p))
		}
		if int(t*2)%2 == 0 {
			c.outline(0, 0, Width, Height, 9)
		}
	}
	c.smoothText(n.Line1, smoothLarge, line1Y, lvlLine1)
	c.smoothText(n.Line2, smoothSmall, line2Y, lvlLine2)
	c.smoothText(n.Line3, smoothSmall, line3Y, lvlLine3)
	if n.Bar > 0 {
		c.outline(14, barY, 100, 5, 6)
		w := int(math.Min(n.Bar, 1) * 98)
		c.fill(15, barY+1, w, 3, 11)
	}
}

// canvas draws grey levels 0..15 into a frame; level 0 clears.
type canvas []byte

func (c canvas) px(x, y, lvl int) {
	if x < 0 || y < 0 || x >= Width || y >= Height {
		return
	}
	c[y*Width+x] = byte(max(0, min(lvl, 15)))
}

func (c canvas) fill(x0, y0, w, h, lvl int) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			c.px(x, y, lvl)
		}
	}
}

func (c canvas) outline(x0, y0, w, h, lvl int) {
	c.fill(x0, y0, w, 1, lvl)
	c.fill(x0, y0+h-1, w, 1, lvl)
	c.fill(x0, y0, 1, h, lvl)
	c.fill(x0+w-1, y0, 1, h, lvl)
}

// roundRect draws the 1 px outline of a w x h rectangle with corner radius
// rad; dotted leaves gaps along it.
func (c canvas) roundRect(x0, y0, w, h, rad, lvl int, dotted bool) {
	lo, hi := (rad-1)*(rad-1)+(rad-1), rad*rad+rad
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			dx := max(x0+rad-x, 0, x-(x0+w-1-rad))
			dy := max(y0+rad-y, 0, y-(y0+h-1-rad))
			d2 := dx*dx + dy*dy
			if d2 <= lo || d2 > hi {
				continue
			}
			if dotted && (x+y)%3 != 0 {
				continue
			}
			c.px(x, y, lvl)
		}
	}
}

func (c canvas) disc(cx, cy, rad, lvl int) {
	for y := cy - rad; y <= cy+rad; y++ {
		for x := cx - rad; x <= cx+rad; x++ {
			if dx, dy := x-cx, y-cy; dx*dx+dy*dy <= rad*rad+rad {
				c.px(x, y, lvl)
			}
		}
	}
}

// ring is a 1 px circle.
func (c canvas) ring(cx, cy, rad, lvl int) { c.arc(cx, cy, rad, 0, 360, lvl) }

// arc is the part of a 1 px circle between the angles a0 and a1 (degrees,
// counter-clockwise from 3 o'clock, screen y pointing down).
func (c canvas) arc(cx, cy, rad int, a0, a1 float64, lvl int) {
	for y := cy - rad - 1; y <= cy+rad+1; y++ {
		for x := cx - rad - 1; x <= cx+rad+1; x++ {
			dx, dy := x-cx, y-cy
			d2 := dx*dx + dy*dy
			if d2 <= rad*rad-rad || d2 > rad*rad+rad {
				continue
			}
			if a1-a0 < 360 {
				a := math.Atan2(float64(-dy), float64(dx)) * 180 / math.Pi
				if a < 0 {
					a += 360
				}
				if a < a0 || a > a1 {
					continue
				}
			}
			c.px(x, y, lvl)
		}
	}
}

// line draws a 1 px line (Bresenham).
func (c canvas) line(x0, y0, x1, y1, lvl int) {
	dx, dy := abs(x1-x0), -abs(y1-y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	e := dx + dy
	for {
		c.px(x0, y0, lvl)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * e
		if e2 >= dy {
			e += dy
			x0 += sx
		}
		if e2 <= dx {
			e += dx
			y0 += sy
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// presetLineStep is baseline to baseline between the preset notice's lines
// in face f: the track screen's step for a wrapped line of that face.
func presetLineStep(f *smoothFont) int {
	if f == smoothSmall {
		return smallLineH
	}
	return bigLineH
}

// smoothText paints s in the smooth face f centred horizontally with its
// baseline at y, the way the track screen draws a fitting line.
func (c canvas) smoothText(s string, f *smoothFont, y, lvl int) {
	if s == "" {
		return
	}
	f.draw(c, Width, s, (Width-f.width(s))/2, y, lvl, 0, Width, 0, Height)
}

// presetKey is the 26x26 rounded key with its number in the smooth key face.
// The number used to be the 5x7 dot matrix doubled, the one pixelated thing
// left on the preset notice once its station name was smooth: a hardware
// press showed the speaker's own smooth key number first and STR's blocky
// one right after it (discussion #1305). twice draws the key two times side by
// side, centred on the same column: the key pressed twice.
func (c canvas) presetKey(key int, twice, dotted bool) {
	lvl := 15
	if dotted {
		lvl = 11
	}
	xs := []int{iconX + 3}
	if twice {
		left := (Width - 2*keySize - keyGap) / 2
		xs = []int{left, left + keySize + keyGap}
	}
	for _, x := range xs {
		c.roundRect(x, iconY+3, keySize, keySize, 4, lvl, dotted)
		if key >= 0 && key <= 99 {
			c.keyNumber(strconv.Itoa(key), x+keySize/2, lvl)
		}
	}
}

// keyNumber paints s in the key face with its ink centred on cx, the key's
// middle column (a "1" is narrower than its advance) and its baseline at
// keyNumY.
func (c canvas) keyNumber(s string, cx, lvl int) {
	lo, hi, pen := 0, 0, 0
	for i, r := range s {
		g, _ := smoothKey.glyph(r)
		if i == 0 {
			lo = int(g.x)
		}
		hi = pen + int(g.x) + int(g.w)
		pen += int(g.adv)
	}
	x := (2*cx-(hi-lo)+1)/2 - lo
	smoothKey.draw(c, Width, s, x, keyNumY, lvl, 0, Width, 0, Height)
}

// badge is the round mark at the key's bottom right corner: a filled disc
// with the symbol cut out of it, set apart from the key by a dark ring. bx is
// its middle column.
func (c canvas) badge(icon noticeIcon, bx int) {
	const by = badgeCY
	c.disc(bx, by, 8, 0)
	c.disc(bx, by, 7, 15)
	switch icon {
	case iconKeyCheck:
		for o := 0; o < 2; o++ {
			c.line(bx-4, by+o, bx-1, by+3+o, 0)
			c.line(bx-1, by+3+o, bx+4, by-2+o, 0)
		}
	case iconKeyEqual:
		c.fill(bx-4, by-3, 9, 2, 0)
		c.fill(bx-4, by+2, 9, 2, 0)
	case iconKeyX:
		for o := 0; o < 2; o++ {
			c.line(bx-3+o, by-3, bx+3+o, by+3, 0)
			c.line(bx+3+o, by-3, bx-3+o, by+3, 0)
		}
	case iconRestored:
		// a circular arrow: three quarters of a ring and a head at its end
		c.arc(bx, by, 4, 60, 360, 0)
		c.arc(bx, by, 3, 60, 360, 0)
		c.fill(bx+1, by-5, 4, 1, 0)
		c.fill(bx+3, by-5, 1, 4, 0)
	case iconKeyHold:
		// three dots, drawn by busyDots
	}
}

// busyDots are the held-key badge's three dots in a row, cut dark out of the
// disc; the one at step%3 is cut deepest, so the dots run left to right.
func (c canvas) busyDots(step, bx int) {
	for i := 0; i < 3; i++ {
		lvl := 6
		if i == step%3 {
			lvl = 0
		}
		c.fill(bx-5+i*4, badgeCY-1, 3, 3, lvl)
	}
}
