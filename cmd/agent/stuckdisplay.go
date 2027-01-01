package main

// One restart of a sleeping speaker whose display is stuck (#841, #1784).
//
// On SoundTouch 20 speakers BoseApp's display can stop drawing for good: the
// display controller still logs that it enters its clock state on every
// power-off, but nothing reaches the panel any more (a stuck ST20 read out on
// 2026-11-08: flip thread asleep in its wait, CPU time standing still,
// framebuffer one uniform 0x01). Switching off and on, the clock switch in
// the app and the standby nudge all leave it dark, and a clock frozen on its
// last time only goes dark with the nudge. A software restart starts BoseApp
// afresh and clears it like pulling the plug: measured on an ST20 whose clock
// had stood still for 18 hours (2027-01-01, docs/FIRMWARE-NOTES.md).
//
// The dark-panel check (internal/oled/darkwatch.go) asks for this only after
// the nudge did not help and the speaker then stayed in standby, stuck, for
// ten more minutes. The rules here keep it from ever becoming a loop or a
// surprise: the speaker must be in standby right now, up for at least 15
// minutes, and not restarted for this reason in the last 24 hours (a stamp on
// NAND, written before the restart; a stamp that cannot be written means no
// restart). Every way out is logged. An alarm that is snoozed or about to
// ring, and an update this speaker takes part in, only put it off
// (stuckDisplayHold).

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/alarm"
	"github.com/JRpersonal/streborn/internal/webui"
)

const (
	// stuckDisplayStamp holds the Unix time of the last restart for a stuck
	// display.
	stuckDisplayStamp = "/mnt/nv/streborn/display-restart-at"
	// stuckDisplayEvery is the least time between two such restarts.
	stuckDisplayEvery = 24 * time.Hour
	// stuckDisplayMinUptime keeps a speaker that just booted from being
	// restarted again (the same boot-loop guard as the memory guard).
	stuckDisplayMinUptime = 15 * time.Minute
	// stuckDisplayAlarmGap keeps the restart away from an alarm that is about
	// to ring: a speaker needs a few minutes until it can play again.
	stuckDisplayAlarmGap = 20 * time.Minute
	// stuckDisplayUploadGap keeps it away from an upload, and from the
	// firmware installing one it just received.
	stuckDisplayUploadGap = 30 * time.Minute
)

// stuckDisplayRestart is what the restart needs. Fields, so the rules are
// testable without a speaker.
type stuckDisplayRestart struct {
	uptime    func() time.Duration // negative when unreadable
	inStandby func(ctx context.Context) (bool, error)
	lastAt    func() (time.Time, bool)
	stamp     func(time.Time) error
	reboot    func() error
	now       func() time.Time
	logger    *slog.Logger
}

// run restarts the speaker when every rule allows it. Reports whether the
// restart was started.
func (r stuckDisplayRestart) run(ctx context.Context) bool {
	if up := r.uptime(); up >= 0 && up < stuckDisplayMinUptime {
		r.logger.Warn("display: not restarting the speaker for its stuck display, it booted only minutes ago",
			"uptimeMin", int(up.Minutes()))
		return false
	}
	now := r.now()
	if at, ok := r.lastAt(); ok {
		// Either direction: a stamp from a clock that was wrong when it was
		// written must not block the restart for good, nor allow two in a row.
		if d := now.Sub(at); d < stuckDisplayEvery && d > -stuckDisplayEvery {
			r.logger.Warn("display: not restarting the speaker for its stuck display, it already restarted for this within the last day",
				"lastRestart", at.Format(time.RFC3339))
			return false
		}
	}
	standby, err := r.inStandby(ctx)
	if err != nil || !standby {
		r.logger.Info("display: not restarting the speaker for its stuck display, it is not in standby or its state is unreadable",
			"err", err)
		return false
	}
	if err := r.stamp(now); err != nil {
		r.logger.Warn("display: not restarting the speaker for its stuck display, the restart could not be noted (it could repeat)",
			"err", err)
		return false
	}
	r.logger.Warn("display: restarting the sleeping speaker, its display stopped drawing and only a restart brings the standby clock back (#841)")
	if err := r.reboot(); err != nil {
		r.logger.Error("display: restarting the speaker failed", "err", err)
		return false
	}
	return true
}

// stuckDisplayBusy is what the hold asks the web server.
type stuckDisplayBusy interface {
	// AlarmWaiting: an alarm is snoozed or just starting. It lives in RAM
	// only, and a speaker going to standby ends it.
	AlarmWaiting() bool
	// UpdateBusy: this speaker receives, fetches or hands out an update, or
	// received something less than settle ago.
	UpdateBusy(settle time.Duration) bool
}

// stuckDisplayHold names what the nudge (restart false) or the restart (true)
// of a stuck display has to wait for, "" for nothing. The nudge is a standby,
// which the speaker may report like a switch-off, so it waits for a snoozed
// alarm too; an update or a later alarm is no trouble for it.
func stuckDisplayHold(busy stuckDisplayBusy, alarms *alarm.Store, restart bool, now time.Time) string {
	if busy != nil && busy.AlarmWaiting() {
		return "an alarm is snoozed or just starting"
	}
	if !restart {
		return ""
	}
	if busy != nil && busy.UpdateBusy(stuckDisplayUploadGap) {
		return "an update is running or ended a moment ago"
	}
	if alarms != nil {
		if at, _, ok := alarms.Get().NextFire(now); ok && at.Sub(now) < stuckDisplayAlarmGap {
			return "an alarm is about to ring"
		}
	}
	return ""
}

// readStuckDisplayStamp reads the time of the last restart for a stuck
// display; ok is false when there is none.
func readStuckDisplayStamp(path string) (time.Time, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}

// writeStuckDisplayStamp notes a restart, synced to NAND before the restart
// can cut it off.
func writeStuckDisplayStamp(path string, at time.Time) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(strconv.FormatInt(at.Unix(), 10) + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// rebootSpeaker restarts the speaker the way the memory guard does.
// Not while the rescue agent runs from RAM without a verified copy on the
// NAND: the restart would leave the speaker without STR.
func rebootSpeaker() error {
	if why := webui.RebootUnsafe(); why != "" {
		return errors.New(why)
	}
	_ = exec.Command("sync").Run()
	return exec.Command("reboot").Run()
}

func uptimeDuration() time.Duration {
	sec := readUptimeSec()
	if sec < 0 {
		return -1
	}
	return time.Duration(sec) * time.Second
}
