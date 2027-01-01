// System self-monitoring: clock forensics, resource health logging,
// the memory guard, box info polling, and the boot self-probe.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/discovery"
	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxsnapshot"
	"github.com/JRpersonal/streborn/internal/clocksync"
	"github.com/JRpersonal/streborn/internal/oled"
	strregion "github.com/JRpersonal/streborn/internal/region"
	"github.com/JRpersonal/streborn/internal/spotify"
	"github.com/JRpersonal/streborn/internal/webui"
)

// clockForensicsState records the boot-time clock verdict. A plug-pulled
// speaker has no battery RTC and boots in 2015; the field capture behind #419
// Finding 4 showed such a boot with EVERY playback dying within 2-13 s for the
// whole boot even though the clock was later corrected - the Bose firmware
// itself stays poisoned until a soft reboot. These markers plus the
// clock_status debug section let a bundle separate the three cases: clock still
// bad (TLS to marge/CDNs failing), clock healed but firmware poisoned, and
// clock fine all along.
var clockForensicsState struct {
	mu                sync.Mutex
	startClock        time.Time
	implausibleAtBoot bool
	correctedAt       time.Time
}

func noteBootClock(logger *slog.Logger) {
	now := time.Now()
	bad := clocksync.Implausible(now)
	clockForensicsState.mu.Lock()
	clockForensicsState.startClock = now
	clockForensicsState.implausibleAtBoot = bad
	clockForensicsState.mu.Unlock()
	if bad {
		logger.Warn("clock forensics: implausible system clock at agent start (no battery RTC; plug-pull boot). TLS to marge and HTTPS radio will fail until the clock syncs, and the Bose firmware can stay broken for the whole boot even after it does (#419 Finding 4)",
			"clock", now.UTC().Format(time.RFC3339), "build", buildStamp)
	}
}

// noteClockHealed runs after RunUntilSynced returns. It marks the moment the
// clock became sane on a boot that started implausible: everything the Bose
// firmware did BEFORE this line ran on the bad clock, which is the correlation
// the dead-playback-until-soft-reboot reports need.
func noteClockHealed(logger *slog.Logger) {
	if clocksync.Implausible(time.Now()) {
		return // ctx canceled before a sync landed; verdict unchanged
	}
	clockForensicsState.mu.Lock()
	wasBad := clockForensicsState.implausibleAtBoot && clockForensicsState.correctedAt.IsZero()
	if wasBad {
		clockForensicsState.correctedAt = time.Now()
	}
	clockForensicsState.mu.Unlock()
	if wasBad {
		logger.Warn("clock forensics: clock corrected AFTER the Bose firmware booted on the bad clock; if playback keeps dying this boot, a soft reboot (not a plug pull) is the known cure (#419 Finding 4)")
	}
}

// clockStatusSnapshot is the clock_status debug/state section.
func clockStatusSnapshot() any {
	clockForensicsState.mu.Lock()
	defer clockForensicsState.mu.Unlock()
	out := map[string]any{
		"now":                        time.Now().UTC().Format(time.RFC3339),
		"agent_start_clock":          clockForensicsState.startClock.UTC().Format(time.RFC3339),
		"implausible_at_agent_start": clockForensicsState.implausibleAtBoot,
		"implausible_now":            clocksync.Implausible(time.Now()),
		"build_stamp":                buildStamp,
	}
	if !clockForensicsState.correctedAt.IsZero() {
		out["corrected_at"] = clockForensicsState.correctedAt.UTC().Format(time.RFC3339)
	}
	return out
}

// pollBoxInfo polls the box /info regularly and keeps the mDNS TXT fields
// for FriendlyName and Model up to date. This way:
//
//  1. The desktop app knows the name as soon as the user renames the box
//     (e.g. via BoseApp HTTP), without a box reboot.
//  2. The model TXT field is promoted to the real value ("SoundTouch 10",
//     etc.) as soon as the Bose firmware serves /info on :8090. On the first
//     announce it still holds the generic fallback "SoundTouch" because :8090
//     typically comes up 20+ seconds after the agent start — the loop here
//     seals that race without blocking the boot.
//
// First round after a short delay, then with a short ticker until the model
// is detected (race recovery), after which the ticker drops back to 30s.
//
// label keeps the last name and model the firmware reported on NAND, so the
// next boot can announce them before the firmware answers (nil: not kept). It
// writes only when one of them changes.
func pollBoxInfo(ctx context.Context, boxHost, region string, regionRes *strregion.Resolver, ann *discovery.Announcer, onName func(name string, notUTF8 bool), label *boxsnapshot.LabelStore, logger *slog.Logger) {
	if boxHost == "" || ann == nil {
		return
	}
	time.Sleep(2 * time.Second)
	client := boxapi.New(boxHost)
	var (
		lastName       string
		lastModel      string
		regionLogged   bool
		modelEverFound bool
	)
	doOne := func() {
		fetchCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		s, err := client.LoadSettings(fetchCtx)
		if err != nil {
			logger.Debug("pollBoxInfo fail", "err", err)
			return
		}
		// The firmware's countryCode is the region fallback for the US
		// music services; written to NAND only when it changes.
		regionRes.SetBox(s.Info.CountryCode)
		model := strings.TrimSpace(s.Info.Type)
		if model != "" {
			// The display code needs the model: the Wave reports a pixel
			// panel it does not have (internal/oled/model.go).
			oled.SetModel(model)
		}
		if model != "" && !modelEverFound {
			logger.Info("box model detected", "type", model)
			modelEverFound = true
		}
		// Everything this answer can change, gathered first and applied in ONE
		// re-announce (discovery.Announcer.UpdateBoxInfo). A re-announce tears
		// both mDNS servers down and registers again, so the speaker is briefly
		// not there at all; the first successful poll after a boot normally has
		// all three fields to report at once, and three separate updates
		// withdrew the service three times in a row while a desktop app may be
		// browsing.
		//
		// The firmware's own SoundTouch id is announced as a SECOND identity
		// next to the agent's deviceID, never in place of it: that id is what
		// the app has already stored for this speaker and what the peer roster
		// recognises our own stale announcement by (#697). The two are not
		// always the same value for the same speaker - the field bundle behind
		// this was three single-chip SoundTouch 10s whose zone documents named
		// a master the app's records did not carry - so a client that has to
		// match a box against something a SPEAKER said needs the firmware id
		// too. See discovery.Announcer.UpdateBoxDeviceID.
		//
		// Each field is compared against what is actually announced, so a value
		// that already agrees costs nothing and logs nothing.
		boxID := strings.ToUpper(strings.TrimSpace(s.Info.DeviceID))
		name := strings.TrimSpace(s.Info.Name)
		// A name the firmware's UPnP renderer cannot survive (#1582) is
		// recognised here, on the read the agent makes anyway: at start and
		// after every rename, including one made with the Bose app.
		if name != "" && onName != nil {
			onName(name, s.Info.NameNotUTF8)
		}
		// In-memory compare first: this touches NAND only on a real change.
		if changed, err := label.Note(name, model); err != nil {
			logger.Warn("could not store the speaker's name and model for the next boot", "err", err)
		} else if changed {
			logger.Info("stored the speaker's name and model for the next boot", "name", name, "model", model)
		}
		newModel, newBoxID, newName := "", "", ""
		if model != "" && model != lastModel {
			newModel = model
		}
		if boxID != "" && boxID != ann.BoxDeviceID() {
			newBoxID = boxID
		}
		if name != "" && name != lastName {
			newName = name
		}
		if newModel != "" || newBoxID != "" || newName != "" {
			oldBoxID := ann.BoxDeviceID()
			if err := ann.UpdateBoxInfo(newModel, newBoxID, newName); err != nil {
				logger.Warn("mDNS UpdateBoxInfo failed", "err", err)
			} else {
				if newModel != "" {
					lastModel = newModel
					logger.Info("mDNS model updated", "model", newModel)
				}
				if newBoxID != "" {
					logger.Info("mDNS: announcing the firmware SoundTouch id alongside the agent deviceID",
						"old", oldBoxID, "boxDeviceID", newBoxID, "deviceID", ann.DeviceID())
				}
				if newName != "" {
					lastName = newName
					logger.Info("mDNS FriendlyName updated", "name", newName)
				}
			}
		}
		if !regionLogged {
			// Bose's countryCode is set at the factory or during
			// the original Bose pairing flow and is rarely the
			// user's actual location after STR install. STR uses
			// region.txt (written by the setup wizard) for radio
			// defaults. Log the mismatch once so it is documented
			// in diagnostic bundles and not mistaken for a bug.
			boseCC := strings.ToUpper(strings.TrimSpace(s.Info.CountryCode))
			if region != "" && boseCC != "" && region != boseCC {
				logger.Info("Region: STR uses region.txt for radio defaults; Bose firmware countryCode is informational only",
					"strRegion", region, "boseCountryCode", boseCC)
			}
			regionLogged = true
		}
	}
	// Fast cadence until we have a real model, then back off to 30s.
	// Without backoff we'd keep hitting :8090 every 4s forever even
	// after model is stable — overkill, since name changes are rare
	// and 30s catches them within one UI refresh cycle.
	fast := time.NewTicker(4 * time.Second)
	defer fast.Stop()
	doOne()
	for !modelEverFound {
		select {
		case <-ctx.Done():
			return
		case <-fast.C:
			doOne()
		}
	}
	slow := time.NewTicker(30 * time.Second)
	defer slow.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-slow.C:
			doOne()
		}
	}
}

// resource-health logging state. Guarded by its own mutex; the health loop is
// the only writer today, but the values are also read from the memory guard's
// goroutine in tests.
var (
	resHealthMu         sync.Mutex
	resHealthLastAt     time.Time
	resHealthLastMem    int64
	resHealthLastRSS    int64
	resHealthLastThr    int64
	resHealthLastEngRSS int64
	resHealthHaveLast   bool
)

// Thresholds for "something actually moved". Relative, because the interesting
// signal is a trend, not an absolute number, and absolute numbers differ per
// model.
const (
	resHealthMemDelta   = 0.08 // 8 % change in MemAvailable
	resHealthRSSDelta   = 0.15 // 15 % change in the agent's own RSS
	resHealthLowWater   = 0.20 // below 20 % free, every reading is interesting
	resHealthAnchorEach = time.Hour
)

// logResourceHealth records a snapshot of available memory and system load WHEN
// IT CHANGED. On this hardware (~120 MB RAM, no swap) a slow leak ends in an
// OOM freeze, and the trend leading up to it is the thing worth having.
//
// It used to write one line every five minutes regardless. That reads as
// harmless (12 lines an hour) until you look at what it costs where it matters:
// the NAND log is a 32 KB ring and the only log that survives a reboot on a box
// with no shell. Measured on a Portable 2026-08-06, routine heartbeats were
// 29.6 % of that window, and on an idle box the whole window reaches back only
// about seven hours. That is why the Lifestyle reboot-loop investigation ran
// out of history: the cause had already rolled out.
//
// So: log the first reading, log whenever memory or the agent's own footprint
// moves meaningfully, log every reading once free memory is low, and otherwise
// drop one anchor an hour so a flat box still shows a trend line. Everything
// else goes to Debug, where it costs nothing on NAND. No forensic signal is
// lost; the flat repeats that were burying it are.
func logResourceHealth(logger *slog.Logger, sp *spotify.Manager) {
	avail, total := readMemKB()
	rss, threads := readSelfRSS()
	engRSS := engineRSSKB(sp)
	// The agent's own RSS and thread count travel with every line. If
	// memAvailable trends down while these stay flat, the leak is BoseApp's
	// (firmware); if these climb too, it is ours. That attributes the leak
	// preceding the recurring BoseApp freeze without guesswork. The engine's
	// RSS settles the third suspect: go-librespot's chunk reader holding a
	// long track climbs with the audio, the firmware's per-stream retention
	// (which the Ogg chain seam addresses) leaves it flat.
	attrs := []any{
		"memAvailableKB", avail,
		"memTotalKB", total,
		"loadavg", readLoadAvg(),
		"agentRSSKB", rss,
		// The agent's peak since it started. RSS alone missed the #1083 spike:
		// the agent reached 42-44 MB within two minutes of a boot and was back
		// near 15 MB before the next five-minute reading.
		"agentPeakKB", readSelfPeakKB(),
		"agentThreads", threads,
		"engineRSSKB", engRSS,
	}
	why, worth := resourceHealthWorthLogging(avail, total, rss, threads, engRSS, time.Now())
	if worth {
		logger.Info("resource health", append(attrs, "why", why)...)
	} else {
		logger.Debug("resource health", attrs...)
	}
	// Who holds the rest, when that is worth a line (memuse.go).
	noteMemoryUse(logger, avail, total)
}

// resourceHealthWorthLogging decides, and records the new baseline when it says
// yes. Split out so the decision is testable without touching /proc.
func resourceHealthWorthLogging(avail, total, rss, threads, engRSS int64, now time.Time) (string, bool) {
	resHealthMu.Lock()
	defer resHealthMu.Unlock()
	keep := func(why string) (string, bool) {
		resHealthLastAt, resHealthLastMem, resHealthLastRSS, resHealthLastThr = now, avail, rss, threads
		resHealthLastEngRSS = engRSS
		resHealthHaveLast = true
		return why, true
	}
	if !resHealthHaveLast {
		return keep("first")
	}
	// A box running low is the case this instrument exists for: never quiet it.
	if total > 0 && float64(avail) < resHealthLowWater*float64(total) {
		return keep("low-memory")
	}
	if moved(resHealthLastMem, avail, resHealthMemDelta) {
		return keep("memory-moved")
	}
	if moved(resHealthLastRSS, rss, resHealthRSSDelta) {
		return keep("agent-rss-moved")
	}
	if threads != resHealthLastThr {
		return keep("threads-changed")
	}
	if moved(resHealthLastEngRSS, engRSS, resHealthRSSDelta) {
		return keep("engine-rss-moved")
	}
	if now.Sub(resHealthLastAt) >= resHealthAnchorEach {
		return keep("hourly-anchor")
	}
	return "", false
}

// moved reports a relative change of at least frac. A previous value of 0 (or a
// failed read, which logs -1) counts as moved so the first real reading lands.
func moved(prev, cur int64, frac float64) bool {
	if prev <= 0 {
		return cur > 0
	}
	d := float64(cur-prev) / float64(prev)
	if d < 0 {
		d = -d
	}
	return d >= frac
}

// memory-guard tunables. The guard is the backstop for memory that only a
// reboot gives back, whoever took it: a long file the speaker fetches itself
// (docs/FIRMWARE-NOTES.md), the BoseApp fd-leak family, and the losses around
// source switches of #3016, whose owner the memory use line (memuse.go) is
// there to name. A normal Spotify playlist stays flat, and so does one long
// track since the engine lets go of the audio it has played
// (docs/streaming/spotify.md). It reboots the box when memory is critically
// low AND nothing is playing AND nobody is using the speaker right now, so
// the loss is reset during idle and never causes an OOM mid-playback.
const (
	// Live observation (2026-06-05, 35 min continuous Spotify with the 16 KB
	// flush fix): memAvail declined to a self-limiting floor of ~9 MB (brief
	// dips to ~4.4 MB) and the box did NOT OOM/reboot. So this is a true-OOM
	// backstop only: 6 MB sits below the normal ~9 MB idle floor (no reboot
	// after a normal session) yet above the danger zone. When idle the leak
	// does not grow, so a low reading is stable and the 5-min cycle is fine.
	// The chain seam's memory gate sits at twice this (chainLowWaterKB; the
	// seam itself is off by default).
	memGuardThresholdKB = 6 * 1024
	// While Spotify streams one long logical stream the retention is GROWING,
	// so the old "never interrupt playback" hold-off let it run to an
	// uncontrolled OOM (garbled audio then crash/reboot, live 2026-06-10).
	// Below this critical floor we reboot even during playback: a clean reboot
	// + auto-resume beats the firmware OOM. Set below the ~4.4 MB
	// normal-session dip so it only fires on a genuine runaway, not a healthy
	// self-limiting session.
	memGuardCriticalKB   = 4 * 1024
	memGuardMinUptimeSec = 900 // never reboot in the first 15 min (boot-loop guard)

	// memGuardUserQuiet is how long the speaker must have been out of use
	// (no music, no key, no app command) before the guard restarts it. In
	// #3016 the restart came 25 s after the music broke off and 4 s after a
	// preset key. Two minutes span two checks, and they cover a key the
	// speaker's log hands over late: one pressed at 10:51:00 was read at
	// 10:51:28 there, so for half a minute only the music before it tells.
	// A key counts from when it was read, which errs on the listener's side.
	memGuardUserQuiet = 2 * time.Minute
	// memGuardUserHoldMax bounds the wait as a whole: a speaker this low on
	// memory answers every key late, and the speaker itself can report
	// activity nobody caused.
	memGuardUserHoldMax = 5 * time.Minute
	// memGuardCalmChecks is how many checks in a row must find enough memory,
	// or music, before the next wait gets its full length again. A reading
	// that swings around the threshold would otherwise renew it every time.
	memGuardCalmChecks = 3
	// memGuardWatchKB: from here down a check asks the speaker whether it
	// plays, to know later when music last ran. Above it only STR's own
	// Spotify state is looked at, which costs nothing.
	memGuardWatchKB = 2 * memGuardThresholdKB
)

// memGuardUse is what the guard remembers about the use of the speaker. Only
// the guard's own goroutine touches it.
type memGuardUse struct {
	playedAt time.Time // the last check that found music playing
	since    time.Time // when the running wait began, zero: none
	calm     int       // checks in a row without need for a wait
}

// notePlaying records what a check found at now.
func (g *memGuardUse) notePlaying(playing bool, now time.Time) {
	if playing {
		g.playedAt = now
	}
}

// noteCalm records a check that needed no wait.
func (g *memGuardUse) noteCalm() {
	if g.calm++; g.calm >= memGuardCalmChecks {
		g.since = time.Time{}
	}
}

// lastUse is when the speaker was last in use, given the last key or command.
func (g *memGuardUse) lastUse(lastAction time.Time) time.Time {
	if g.playedAt.After(lastAction) {
		return g.playedAt
	}
	return lastAction
}

// inUse reports whether t lies within the quiet time before now.
func inUse(t, now time.Time) bool { return !t.IsZero() && now.Sub(t) < memGuardUserQuiet }

// hold reports whether the restart waits at now. Below the critical floor it
// never does.
func (g *memGuardUse) hold(availKB int64, lastUse, now time.Time) bool {
	g.calm = 0
	if availKB <= memGuardCriticalKB || !inUse(lastUse, now) {
		return false
	}
	if g.since.IsZero() {
		g.since = now
	}
	return now.Sub(g.since) < memGuardUserHoldMax
}

// attrs are the log fields of a wait and of the restart after it; -1: never.
func (g *memGuardUse) attrs(lastUse, now time.Time) []any {
	ago, held := -1, 0
	if !lastUse.IsZero() {
		ago = int(now.Sub(lastUse).Seconds())
	}
	if !g.since.IsZero() {
		held = int(now.Sub(g.since).Seconds())
	}
	return []any{"lastUseAgoSec", ago, "heldSec", held}
}

var guardUse memGuardUse

// memGuardTestFlag is a one-shot NAND flag for a field test of the guard and
// of the resume after it: while it exists, the next check acts as if memory
// were critically low (uptime gate included) and removes it first, so it can
// never cause a second restart. Create it over SSH on a speaker that plays.
var memGuardTestFlag = "/mnt/nv/streborn/memguard-test"

// consumeMemGuardTestFlag reports whether the test flag was there, removing it.
func consumeMemGuardTestFlag(logger *slog.Logger) bool {
	if os.Remove(memGuardTestFlag) != nil {
		return false
	}
	logger.Warn("memory guard: test flag found and removed, acting as if memory were critically low", "flag", memGuardTestFlag)
	return true
}

// memoryGuardCheck reboots the box when free memory is critically low and the
// box is idle, to clear the accumulated firmware leak from Spotify playback.
// Conservative and heavily logged: it skips while Spotify streams, while the
// box is playing anything (do not interrupt radio either), for a short time
// after music, a key press or an app command, and early after boot. The reboot
// itself clears the condition, so no loop stamp is needed.
// A box that plays gets a resume marker first (webui.PlanRestartResume), so
// the agent after the reboot carries on with the station or the file, at the
// position the file had.
func memoryGuardCheck(logger *slog.Logger, sp *spotify.Manager, boxHost string, srv *webui.Server) {
	avail, total := readMemKB()
	// The guard looks every minute, the health line every five: a fall from
	// 11 to 6 MB fits between two health lines (#3016).
	noteMemoryUse(logger, avail, total)
	forced := consumeMemGuardTestFlag(logger)
	playing := sp != nil && sp.Streaming()
	if !playing && (forced || (avail >= 0 && avail <= memGuardWatchKB)) {
		playing = boxIsPlaying(boxHost)
	}
	now := time.Now()
	guardUse.notePlaying(playing, now)
	if !forced && (avail < 0 || avail > memGuardThresholdKB) {
		guardUse.noteCalm()
		return // healthy
	}
	if up := readUptimeSec(); !forced && up >= 0 && up < memGuardMinUptimeSec {
		logger.Warn("memory guard: low memAvail but uptime too short, holding off", "memAvailKB", avail, "uptimeSec", up)
		return
	}
	if !forced && playing && avail > memGuardCriticalKB {
		// Tolerate low memory during playback to avoid interrupting, but only down
		// to the critical floor. The Spotify manager's single-connection invariant
		// should keep steady playback stable; this is a last-resort net for any
		// runaway, where a controlled reboot + auto-resume beats the uncontrolled
		// firmware OOM (garbled audio then crash).
		logger.Warn("memory guard: low memAvail but playing and above critical, holding off", "memAvailKB", avail, "criticalKB", memGuardCriticalKB)
		guardUse.noteCalm()
		return
	}
	lastUse := guardUse.playedAt
	if srv != nil {
		lastUse = guardUse.lastUse(srv.LastUserAction())
	}
	if !forced && guardUse.hold(avail, lastUse, now) {
		logger.Warn("memory guard: low memAvail but the speaker is in use, holding off for a moment",
			append([]any{"memAvailKB", avail, "maxSec", int(memGuardUserHoldMax.Seconds())}, guardUse.attrs(lastUse, now)...)...)
		return
	}
	if why := webui.RebootUnsafe(); why != "" {
		logger.Warn("memory guard: memAvail critically low, but not rebooting: "+why, "memAvailKB", avail, "playing", playing)
		return
	}
	logger.Warn("memory guard: memAvail critically low, rebooting box to clear firmware leak",
		append([]any{"memAvailKB", avail, "playing", playing}, guardUse.attrs(lastUse, now)...)...)
	// The last chance to see who holds the memory: the restart gives it back.
	logMemoryUse(logger, "guard-restart")
	if playing && srv != nil {
		srv.PlanRestartResume()
	}
	_ = exec.Command("sync").Run()
	if err := exec.Command("reboot").Run(); err != nil {
		logger.Error("memory guard: reboot failed", "err", err)
		if srv != nil {
			srv.CancelRestartResume("the restart failed")
		}
	}
}

// agentBootReason distinguishes a real box boot from an agent-only respawn
// (watchdog, OOM kill, OTA restart) at agent startup, via the box's own
// /proc/uptime (the agent runs on the box). The distinction matters for the
// overnight preset-loss forensics: start-time writes after a nightly
// agent-only respawn hit a box that was asleep, while after a real boot the
// box is awake anyway.
func agentBootReason() string {
	up := readUptimeSec()
	switch {
	case up < 0:
		return "unknown"
	case up < 600:
		return fmt.Sprintf("box-boot (uptime %ds)", up)
	default:
		return fmt.Sprintf("agent-respawn (box already up %dh%02dm)", up/3600, (up%3600)/60)
	}
}

// readUptimeSec returns system uptime in seconds, or -1 on error.
func readUptimeSec() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return -1
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return -1
	}
	sec, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return -1
	}
	return int64(sec)
}

func readSelfRSS() (rssKB, threads int64) {
	return readProcStatus("/proc/self/status")
}

// readSelfPeakKB returns the agent's VmHWM (peak resident set) in KB, or -1.
func readSelfPeakKB() int64 { return readProcPeakKB("/proc/self/status") }

func readProcPeakKB(path string) int64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "VmHWM:" {
			if v, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				return v
			}
		}
	}
	return -1
}

// engineRSSKB returns the go-librespot process's resident set in KB, or -1
// when Spotify is not configured, no engine has been started, or its
// /proc entry is gone (the process exited between the pid read and this).
func engineRSSKB(sp *spotify.Manager) int64 {
	if sp == nil {
		return -1
	}
	pid := sp.EnginePID()
	if pid <= 0 {
		return -1
	}
	rss, _ := readProcStatus(fmt.Sprintf("/proc/%d/status", pid))
	return rss
}

// readProcStatus parses VmRSS and Threads out of a /proc/<pid>/status file;
// -1 for either when the file is unreadable or the field is absent.
func readProcStatus(path string) (rssKB, threads int64) {
	rssKB, threads = -1, -1
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "VmRSS:":
			rssKB, _ = strconv.ParseInt(f[1], 10, 64)
		case "Threads:":
			threads, _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	return
}

func readMemKB() (avail, total int64) {
	avail, total = -1, -1
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "MemAvailable:":
			avail, _ = strconv.ParseInt(f[1], 10, 64)
		case "MemTotal:":
			total, _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	return
}

func readLoadAvg() string {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return ""
	}
	if f := strings.Fields(string(b)); len(f) >= 3 {
		return f[0] + " " + f[1] + " " + f[2]
	}
	return ""
}

// selfProbeTarget names a TCP endpoint the agent should be able to
// reach via loopback right after its listeners are spawned.
type selfProbeTarget struct {
	name string
	addr string // ":8888" — leading colon ok, normalised below
}

// runSelfProbe attempts loopback connect to each target every 2 s for
// the first 30 s, then once a minute for the next 5 minutes. Each
// outcome (ok / refused / timeout) is logged at WARN with the elapsed
// time since probe start, so the diagnostic bundle shows exactly when
// (or whether) each listener accepted its first connection.
//
// This is purely observational; the probe never restarts a listener.
// It is the inside-the-agent counterpart to run.sh's agent_port_bound,
// useful when BusyBox lacks ss/netstat and the bash probe is blind.
func runSelfProbe(ctx context.Context, logger *slog.Logger, targets []selfProbeTarget) {
	start := time.Now()
	probe := func() {
		for _, t := range targets {
			addr := t.addr
			if strings.HasPrefix(addr, ":") {
				addr = "127.0.0.1" + addr
			}
			elapsed := time.Since(start).Round(time.Second)
			d := net.Dialer{Timeout: 2 * time.Second}
			conn, err := d.DialContext(ctx, "tcp", addr)
			if err != nil {
				logger.Warn("self-probe: connect failed", "target", t.name, "addr", addr, "elapsed", elapsed.String(), "err", err.Error())
				continue
			}
			_ = conn.Close()
			logger.Debug("self-probe: connect ok", "target", t.name, "addr", addr, "elapsed", elapsed.String())
		}
	}

	// Phase 1: every 2 s for 30 s — listener bring-up window.
	fastTicker := time.NewTicker(2 * time.Second)
	defer fastTicker.Stop()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	probe()
fast:
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			break fast
		case <-fastTicker.C:
			probe()
		}
	}

	// Phase 2: once a minute for 5 minutes — covers slow boot variants.
	slowTicker := time.NewTicker(60 * time.Second)
	defer slowTicker.Stop()
	slowDeadline := time.NewTimer(5 * time.Minute)
	defer slowDeadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-slowDeadline.C:
			return
		case <-slowTicker.C:
			probe()
		}
	}
}
