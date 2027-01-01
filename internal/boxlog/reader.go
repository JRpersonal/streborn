package boxlog

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// logreadPath is busybox logread on every SoundTouch chassis.
	logreadPath = "/sbin/logread"
	// liveWindow is how recently a line must have arrived for the reader to
	// count as healthy. The ring receives the firmware's own chatter many times
	// a second, so a silent minute means the child or syslogd is gone.
	liveWindow = 90 * time.Second
	// maxBackoff caps the restart delay after the child exits.
	maxBackoff = 60 * time.Second
	// dedupWindow is how long a press from one origin masks the same press
	// reported by the other origin (the trace line and the analytics line
	// describe the same physical press on chassis that emit both).
	dedupWindow = 1500 * time.Millisecond
	// reassertGap rate-limits re-sending the loglevel commands when a press
	// arrives without the DEBUG trace, so a chassis that never emits the trace
	// (rhino) costs two TAP commands per ten minutes at most.
	reassertGap = 10 * time.Minute
	// historyLen is how many recent events the debug section keeps.
	historyLen = 24
)

// traceCommands raise the two key facilities to DEBUG (level 4). The setting
// lives in BoseApp's memory only and is gone after a reboot, which is why the
// reader re-sends it every time it (re)starts.
var traceCommands = []string{
	"loglevel IrDevice on 4",
	"loglevel ConsoleButtons on 4",
}

// traceRetryDelays paces the startup attempts. The agent starts before BoseApp
// has registered its commands with the TAP server, which then answers
// "Command not found" (seen live on the Portable at boot+60 s, 2026-09-06), so
// the first attempt usually fails. The delays add up to about ten minutes, then
// the reader stops trying: the analytics line and the gabbo fallback still
// work without the DEBUG trace. A new BoseApp instance seen later (a restart
// of the Bose software under the running agent) runs the same round again
// (traceraise.go). Bounded on purpose, no standing timer.
var traceRetryDelays = []time.Duration{
	10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second,
	120 * time.Second, 120 * time.Second, 240 * time.Second,
}

// Handler receives every decoded key event, on the reader's goroutine. It
// must return quickly; anything slow belongs in a goroutine of its own.
type Handler func(KeyEvent)

// Reader follows the syslog ring buffer and dispatches key events.
type Reader struct {
	logger  *slog.Logger
	handler Handler
	// cli sends one TAP command and returns the reply. Injected so tests never
	// dial port 17000.
	cli func(ctx context.Context, cmd string) (string, error)
	// command starts the logread child. Injected for tests.
	command func(ctx context.Context) *exec.Cmd
	// available reports whether logread exists on this host.
	available func() bool
	// retryDelays paces enableTraceWithRetry; shortened by tests.
	retryDelays []time.Duration

	// displayUp latches the firmware's display controller leaving its boot
	// state (displayready.go).
	displayUp atomic.Bool

	mu           sync.Mutex
	running      bool
	lastLine     time.Time
	lastTrace    time.Time
	lastStats    time.Time
	lastReassert time.Time
	traceOK      bool
	restarts     int
	linesSeen    uint64
	eventsSeen   uint64
	lastPress    map[int]KeyEvent
	history      []KeyEvent
	// lastWebKey is the newest key sent over the speaker's /key, kept out of
	// history (SetWebKeyHandler).
	lastWebKey KeyEvent
	// presetTraced: the trace has read a person pressing a preset key since
	// the agent started, so on this speaker it reports preset presses.
	presetTraced bool

	// runCtx is Run's context, for the re-raise a BoseApp restart asks for
	// from the line handler (traceraise.go).
	runCtx context.Context
	// boseAppPID is the process id of the BoseApp instance whose lines
	// arrive; boseAppRestarts counts the new instances seen since the agent
	// started. raising/raiseAgain keep the trace raise to one round at a time
	// (raiseTrace).
	boseAppPID      string
	boseAppRestarts int
	raising         bool
	raiseAgain      bool

	// forensics keeps the classified firmware events and the redacted tail
	// for the diagnostic bundle (see forensics.go). Own lock.
	forensics *forensics
	// powerHandler receives one PowerEvent per standby/wake transition the
	// firmware logs (see power.go). Guarded by mu; nil disables the hook.
	powerHandler PowerHandler
	// playFailHandler receives each playback failure the firmware logs, so
	// the agent can act on one instead of only recording it.
	playFailHandler PlayFailureHandler
	// underrunHandler receives each live "ReadyToWrite Interrupted" line with
	// its numbers read (underrun.go).
	underrunHandler UnderrunHandler
	// gestureHandler receives the firmware's tap/hold verdict on a preset
	// key, webKeyHandler every key sent over :8090/key (presetgesture.go).
	gestureHandler PresetGestureHandler
	webKeyHandler  Handler
	// comboHandler hears the firmware's key combination countdown.
	comboHandler func(at time.Time)
	// minuteHandler is called about once a minute while the firmware logs,
	// lastMinute is its last call (minute.go).
	minuteHandler func(at time.Time)
	lastMinute    time.Time
	// wifiQualityHandler hears the firmware's Wi-Fi quality line with its dBm
	// read (minute.go).
	wifiQualityHandler WiFiQualityHandler
	// usbDiskHandler hears the kernel's USB disk lines (usbdisk.go).
	usbDiskHandler USBDiskHandler
	// sysCtlrBootHandler hears the system controller's boot lines
	// (sysctlrboot.go).
	sysCtlrBootHandler SysCtlrBootHandler
	// wifiDrops is the record of lost Wi-Fi connections (wifidrop.go). Own
	// lock.
	wifiDrops wifiDropLog
}

// New returns a reader that will call handler for every key event.
func New(logger *slog.Logger, cli func(ctx context.Context, cmd string) (string, error), handler Handler) *Reader {
	if logger == nil {
		logger = slog.Default()
	}
	return &Reader{
		logger:  logger,
		handler: handler,
		cli:     cli,
		command: func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, logreadPath, "-f")
		},
		available: func() bool {
			_, err := os.Stat(logreadPath)
			return err == nil
		},
		lastPress:   make(map[int]KeyEvent),
		retryDelays: traceRetryDelays,
		forensics:   newForensics(),
	}
}

// Run follows the ring buffer until ctx is cancelled, restarting the child
// with backoff when it exits. On a host without logread (a dev build) it logs
// once and returns, so nothing loops.
func (r *Reader) Run(ctx context.Context) {
	if !r.available() {
		r.logger.Info("box log: logread not present on this host, key trace disabled")
		return
	}
	r.mu.Lock()
	r.runCtx = ctx
	r.mu.Unlock()
	backoff := time.Second
	for {
		r.raiseTrace(ctx)
		start := time.Now()
		err := r.follow(ctx)
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.restarts++
		r.mu.Unlock()
		// A child that ran for a while earned a fresh, short backoff; one that
		// died at once backs off further each time.
		if time.Since(start) > 5*time.Minute {
			backoff = time.Second
		}
		r.logger.Warn("box log: logread ended, restarting", "err", err, "backoff", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// enableTraceWithRetry sends the loglevel commands until the speaker accepts
// them or traceRetryDelays is exhausted. Skipped when an earlier round already
// succeeded (a logread restart does not reset BoseApp's level).
func (r *Reader) enableTraceWithRetry(ctx context.Context) {
	r.mu.Lock()
	already := r.traceOK
	r.mu.Unlock()
	if already {
		return
	}
	for i := 0; ; i++ {
		if r.enableTrace(ctx) || i >= len(r.retryDelays) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.retryDelays[i]):
		}
	}
}

// enableTrace sends the loglevel commands once and reports whether the
// speaker accepted both. A refusal is logged, not fatal: the analytics line
// still carries key identity at the default level.
func (r *Reader) enableTrace(ctx context.Context) bool {
	if r.cli == nil {
		return false
	}
	ok := true
	for _, cmd := range traceCommands {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		reply, err := r.cli(cctx, cmd)
		cancel()
		if err != nil || !strings.Contains(reply, "OK") {
			ok = false
			r.logger.Warn("box log: could not raise the key trace level", "cmd", cmd, "err", err, "reply", strings.TrimSpace(reply))
			break
		}
	}
	r.mu.Lock()
	r.traceOK = ok
	r.lastReassert = time.Now()
	r.mu.Unlock()
	if ok {
		r.logger.Info("box log: key trace raised to DEBUG on the speaker (RAM only, re-sent on every start)")
	}
	return ok
}

// follow runs one logread child to completion.
func (r *Reader) follow(ctx context.Context) error {
	cmd := r.command(ctx)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return err
	}
	r.mu.Lock()
	r.running = true
	r.lastLine = time.Now()
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
	}()
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	for sc.Scan() {
		r.handleLine(sc.Text(), time.Now())
	}
	waitErr := cmd.Wait()
	if scanErr := sc.Err(); scanErr != nil && !errors.Is(scanErr, os.ErrClosed) {
		return scanErr
	}
	return waitErr
}

// handleLine is the per-line hot path: stamp liveness, drop the spam, keep
// the forensic copy, then only pay for a key parse when the cheap substring
// checks inside ParseKeyLine say so.
func (r *Reader) handleLine(line string, now time.Time) {
	r.mu.Lock()
	r.lastLine = now
	r.linesSeen++
	minute := r.minuteDueLocked(now)
	r.mu.Unlock()
	if minute != nil {
		minute(now)
	}
	r.noteDisplayLine(line)
	r.noteBoseAppPID(line)
	r.noteSysCtlrLine(line, now)
	if fev, logIt, ok := r.forensics.observe(line, now); ok {
		if logIt {
			r.logger.Info("box syslog: "+string(fev.Class), "process", fev.Process, "facility", fev.Facility, "msg", fev.Message)
		}
		// One line, once, when the setup episode's tail is frozen: without it
		// a bundle carrying box_setup_tail gives no clue when the freeze
		// happened relative to everything else in the agent log.
		if lines, trigger, froze := r.forensics.takeFreezeNotice(); froze {
			r.logger.Info("boxlog: setup episode tail frozen", "lines", lines, "trigger", string(trigger))
		}
		r.firePower(fev)
		r.firePlayFailure(fev)
		r.fireUnderrun(fev)
		r.fireWiFiQuality(fev)
		r.fireUSBDisk(fev)
		r.noteWiFiDrop(fev)
	}
	if r.handleGestureLines(line, now) {
		return
	}
	ev, ok := ParseKeyLine(line, now)
	if !ok {
		return
	}
	if l, _ := ParseLine(line); len(l.Stamp) == len("Jan _2 15:04:05") {
		ev.Stamp = l.Stamp[len("Jan _2 "):]
	}
	if !r.accept(ev) {
		return
	}
	if r.handler != nil {
		r.handler(ev)
	}
}

// accept records the event and drops the duplicate a chassis produces when
// both the DEBUG trace and the analytics line describe the same press. It
// also decides when the loglevel needs re-asserting.
func (r *Reader) accept(ev KeyEvent) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.eventsSeen++
	switch ev.Origin {
	case OriginTrace:
		r.lastTrace = ev.At
	case OriginStats:
		r.lastStats = ev.At
	}
	if ev.State == StatePressed {
		if prev, ok := r.lastPress[ev.Key]; ok && prev.Origin != ev.Origin && ev.At.Sub(prev.At) < dedupWindow {
			return false
		}
		r.lastPress[ev.Key] = ev
		if ev.Producer.Physical() && strings.HasPrefix(ev.Name, "PRESET_") {
			r.presetTraced = true
		}
	}
	r.history = append(r.history, ev)
	if len(r.history) > historyLen {
		r.history = r.history[len(r.history)-historyLen:]
	}
	return true
}

// Inject records an event as if it had been read from the ring, for tests of
// the consumers.
func (r *Reader) Inject(ev KeyEvent) {
	if r.accept(ev) && r.handler != nil {
		r.handler(ev)
	}
}

// InjectLine feeds one raw syslog line through the per-line path as if
// logread had delivered it, for tests of the consumers.
func (r *Reader) InjectLine(line string, now time.Time) { r.handleLine(line, now) }

// InjectRunning makes the reader count as following the ring, for tests of the
// consumers.
func (r *Reader) InjectRunning() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.running, r.lastLine = true, time.Now()
}

// LastPlaybackFailure returns the firmware's newest playback failure reason
// (a BAD_URL, no first frame, a terminal server error, an underrun) if it
// arrived within the last d, so a recall that gave up can say why the box
// itself refused the stream.
func (r *Reader) LastPlaybackFailure(d time.Duration) (Event, bool) {
	return r.forensics.lastPlaybackFailure(time.Now(), d)
}

// EventsSnapshot is the box_syslog_events debug section: the classified
// firmware events (playback failures, standby/wake, power, Wi-Fi, marge
// complaints, overload), newest last, SSIDs already hashed, plus the wake
// signal's own counters under "powerSignal" (see power.go).
func (r *Reader) EventsSnapshot() map[string]any { return r.forensics.sectionSnapshot() }

// TailSnapshot is the box_syslog_tail debug section: the most recent ring
// lines with the localhost-retry spam and the clock-sync chatter dropped and
// SSIDs hashed, so a bundle carries the minutes before a report.
func (r *Reader) TailSnapshot() []string { return r.forensics.tailSnapshot() }

// DeezerTailSnapshot is the box_syslog_deezer debug section: every firmware
// line about Deezer or a music-service account call this run, redacted, so
// the Deezer login test (docs/streaming/deezer.md, A2) can be read from a
// bundle taken minutes later.
func (r *Reader) DeezerTailSnapshot() map[string]any { return r.forensics.deezerSnapshot() }

// DeezerLastRetry is the code of the firmware's last Deezer relogin retry
// this run ("3351" no token, "3330" token refused by Deezer) and when it was
// read; ok is false before the first one.
func (r *Reader) DeezerLastRetry() (code string, at time.Time, ok bool) {
	return r.forensics.deezerLastRetry()
}

// SetupTailSnapshot is the box_setup_tail debug section: the ring as it stood
// when the firmware's setup state machine first spoke, plus the lines that
// followed. Empty on a box that never entered setup, which is the answer for
// that box.
func (r *Reader) SetupTailSnapshot() map[string]any { return r.forensics.setupTailSnapshot() }

// NeedsReassert reports, and claims, one re-send of the loglevel commands:
// the caller saw a press with no DEBUG trace around it on a chassis that had
// the trace before, or never confirmed it. Rate-limited by reassertGap.
func (r *Reader) NeedsReassert(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now.Sub(r.lastReassert) < reassertGap {
		return false
	}
	if !r.lastStats.IsZero() && now.Sub(r.lastTrace) > dedupWindow && now.Sub(r.lastStats) < dedupWindow {
		r.lastReassert = now
		return true
	}
	return false
}

// Reassert re-sends the loglevel commands; see NeedsReassert.
func (r *Reader) Reassert(ctx context.Context) { r.enableTrace(ctx) }

// Healthy reports whether the child is running and lines still arrive.
func (r *Reader) Healthy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running && time.Since(r.lastLine) < liveWindow
}

// KeyEventWithin reports whether any key event arrived in the last d.
func (r *Reader) KeyEventWithin(d time.Duration) bool {
	_, ok := r.LastKeyEventWithin(d)
	return ok
}

// LastKeyAt returns when the newest key event was read from the ring, zero
// when none has been. The webui's standby classifier folds it into the bus's
// userActivityUpdate stamp so a power press the ring decoded counts as user
// activity even when the WebSocket is between its idle recycles.
func (r *Reader) LastKeyAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.history) == 0 {
		return time.Time{}
	}
	return r.history[len(r.history)-1].At
}

// LastKeyEventWithin returns the newest key event if it arrived in the last d.
func (r *Reader) LastKeyEventWithin(d time.Duration) (KeyEvent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.history) == 0 {
		return KeyEvent{}, false
	}
	last := r.history[len(r.history)-1]
	if time.Since(last.At) >= d {
		return KeyEvent{}, false
	}
	return last, true
}

// KeySince returns the name of a key event, a press or any other state, read
// at or after since ("" for none): a key on the speaker or its remote, or one
// sent over the speaker's /key by an app, Home Assistant or STR. known is false
// when "none" means nothing: the trace is not running, or it has not reported a
// key pressed on this speaker yet. Even then an sm2 speaker can leave a press
// out (none of those out of standby on an ST10, a preset key on the TV input of
// an ST300), so "none" alone does not prove that nobody pressed.
func (r *Reader) KeySince(since time.Time) (name string, known bool) {
	healthy := r.Healthy()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastWebKey.Name != "" && !r.lastWebKey.At.Before(since) {
		return r.lastWebKey.Name, true
	}
	if len(r.history) == 0 {
		return "", false
	}
	if last := r.history[len(r.history)-1]; !last.At.Before(since) {
		return last.Name, true
	}
	return "", healthy
}

// PhysicalKeyNear reports whether a key match accepts was pressed on the speaker
// or its remote and read less than d away from at, on either side.
func (r *Reader) PhysicalKeyNear(at time.Time, d time.Duration, match func(name string) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.history {
		if e.Producer.Physical() && e.At.Sub(at).Abs() < d && match(e.Name) {
			return true
		}
	}
	return false
}

// LastPhysicalPress returns the newest key press of any kind a person made on
// the speaker or its remote.
func (r *Reader) LastPhysicalPress() (KeyEvent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.history) - 1; i >= 0; i-- {
		if e := r.history[i]; e.Pressed() && e.Producer.Physical() {
			return e, true
		}
	}
	return KeyEvent{}, false
}

// PhysicalPressesBetween counts the presses of the named key (e.g. "PRESET_1")
// a person made on the speaker or its remote, read from since up to until. The
// double-press detector uses it inside a group, where the firmware announces
// one physical press as two selections (#1110): only the trace can tell two
// presses from one press and its echo. The history keeps the last historyLen
// events, far more than the second or two the detector looks back. The upper end
// matters when the question comes late: a press made since is another one.
func (r *Reader) PhysicalPressesBetween(name string, since, until time.Time) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.history {
		if e.Name == name && e.Pressed() && e.Producer.Physical() && !e.At.Before(since) && !e.At.After(until) {
			n++
		}
	}
	return n
}

// LastPhysicalPressSince returns the newest press of the named key a person
// made on the speaker or its remote, read at or after since.
func (r *Reader) LastPhysicalPressSince(name string, since time.Time) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.history) - 1; i >= 0; i-- {
		e := r.history[i]
		if e.At.Before(since) {
			break
		}
		if e.Name == name && e.Pressed() && e.Producer.Physical() {
			return e.At, true
		}
	}
	return time.Time{}, false
}

// PresetKeysTraced reports whether the trace has read a person pressing a
// preset key since the agent started: only then does "no press in the trace"
// mean nobody pressed one, rather than a speaker whose trace does not report
// its preset keys.
func (r *Reader) PresetKeysTraced() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.presetTraced
}

// Snapshot is the diagnostic-bundle view: liveness, whether the DEBUG trace
// was accepted, and the last few events so a "the key does nothing" report
// shows what the speaker itself decoded.
func (r *Reader) Snapshot() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := make([]map[string]any, 0, len(r.history))
	for _, e := range r.history {
		events = append(events, map[string]any{
			"at":       e.At.Format(time.RFC3339Nano),
			"key":      e.Name,
			"producer": e.Producer.String(),
			"state":    e.State.String(),
			"origin":   string(e.Origin),
			"stamp":    e.Stamp,
		})
	}
	last := ""
	if !r.lastLine.IsZero() {
		last = r.lastLine.Format(time.RFC3339)
	}
	return map[string]any{
		"running":      r.running,
		"healthy":      r.running && time.Since(r.lastLine) < liveWindow,
		"traceLevelOK": r.traceOK,
		"traceSeen":    !r.lastTrace.IsZero(),
		"statsSeen":    !r.lastStats.IsZero(),
		"lastLine":     last,
		"linesSeen":    r.linesSeen,
		"eventsSeen":   r.eventsSeen,
		"restarts":     r.restarts,
		"recentKeys":   events,
		// A BoseApp restart under the running agent drops the trace level;
		// these say whether one happened and the trace was raised again.
		"boseAppPid":      r.boseAppPID,
		"boseAppRestarts": r.boseAppRestarts,
	}
}
