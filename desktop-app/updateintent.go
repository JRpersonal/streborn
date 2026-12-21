package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/versioncmp"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Update intent: what the app decided a speaker should be running, kept across
// app restarts so an interrupted update is finished rather than forgotten.
//
// Until now the update lived entirely inside one UI flow. It drove the upload,
// the reboot and the engine re-delivery, and it knew exactly where the speaker
// stood at every moment, but only while it was running. Close the app during
// the reboot, or start the update from another machine, and nothing ever went
// back to check: a speaker could be left on a half-finished state with the
// Spotify engine deleted and no one to put it back, and the app would happily
// show it as a normal speaker.
//
// The fix is not more retries inside that one flow. It is writing down what the
// speaker is supposed to be running, so that any later run of the app can
// compare that against what the speaker actually reports and correct the
// difference. The intent is the contract; the reconcile is the supervision.
//
// Deliberately NOT a licence to act on its own: the app only finishes work a
// user asked for. Restoring a deleted engine needs no reboot and is always
// done. An agent update that was cut short is only resumed while the request is
// still fresh; after that the speaker is merely flagged, because rebooting
// someone's speaker hours later on the strength of an old click is not
// supervision, it is a surprise.

// updateIntent is one speaker's record.
type updateIntent struct {
	Host          string    `json:"host"`
	Port          int       `json:"port"`
	DeviceID      string    `json:"deviceID,omitempty"`
	Name          string    `json:"name,omitempty"`
	TargetVersion string    `json:"targetVersion"`
	WantEngine    bool      `json:"wantEngine"`
	StartedAt     time.Time `json:"startedAt"`
	Attempts      int       `json:"attempts,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
	// Ended is set once the run that wrote the record came to its end and
	// told the owner how it went, with the record still standing (the
	// engine did not arrive in its window, say). A record that is NOT ended
	// when the app starts belongs to a run that never got to its end: the app
	// was quit, crashed or was restarted in the middle of it (#2694). That
	// run is finished on the next start (PlanUpdateResume); an ended one is
	// only pointed out, as before.
	Ended bool `json:"ended,omitempty"`
}

// resumeAgentWindow bounds how long an interrupted agent update may be resumed
// without asking again. Long enough to cover an app crash, a reboot of the
// user's PC or a closed lid, short enough that nobody is surprised by a speaker
// restarting because of something they clicked yesterday.
const resumeAgentWindow = 30 * time.Minute

// resumeRunWindow bounds how long after it started an interrupted run is
// finished at the next app start without being asked again. A day covers an
// app that was quit, crashed or restarted in the middle of an update and
// opened again the same evening; past that the speaker is only pointed out,
// like any other unfinished update.
const resumeRunWindow = 24 * time.Hour

// intentStaleAfter is when a record is dropped entirely. A speaker that has not
// been reachable for this long is not mid-update any more, it is simply gone.
const intentStaleAfter = 14 * 24 * time.Hour

const maxIntents = 64

var intentMu sync.Mutex

func updateIntentPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ST Reborn", "update-intent.json"), nil
}

func loadUpdateIntentsFrom(path string) []updateIntent {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var list []updateIntent
	if json.Unmarshal(b, &list) != nil {
		return nil
	}
	out := list[:0]
	now := time.Now()
	for _, in := range list {
		if in.Host == "" || now.Sub(in.StartedAt) > intentStaleAfter {
			continue
		}
		out = append(out, in)
	}
	if len(out) > maxIntents {
		out = out[:maxIntents]
	}
	return out
}

func saveUpdateIntentsTo(path string, list []updateIntent) error {
	if len(list) > maxIntents {
		list = list[:maxIntents]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// upsertIntent records or refreshes what a speaker should be running.
//
// Keyed on the HOST alone, deliberately. The update flow probes both agent
// ports on a two-chassis box (:8888 and :17008), so a failed attempt could
// record the speaker under one port and the later successful run clear it
// under the other: the leftover then flagged a fully current speaker as
// "unfinished" on every app start (field report, 2026-08-29). One IP is one
// speaker; the port is kept as information, never as identity.
func upsertIntent(list []updateIntent, in updateIntent) []updateIntent {
	for i := range list {
		if list[i].Host == in.Host {
			in.Attempts = list[i].Attempts
			list[i] = in
			return list
		}
	}
	return append(list, in)
}

func removeIntent(list []updateIntent, host string, port int) []updateIntent {
	_ = port // one IP is one speaker; see upsertIntent
	out := list[:0]
	for _, in := range list {
		if in.Host == host {
			continue
		}
		out = append(out, in)
	}
	return out
}

// endIntent marks host's record as belonging to a run that has ended.
func endIntent(list []updateIntent, host string) []updateIntent {
	for i := range list {
		if list[i].Host == host {
			list[i].Ended = true
		}
	}
	return list
}

func findIntent(list []updateIntent, host string, port int) (updateIntent, bool) {
	_ = port // one IP is one speaker; see upsertIntent
	for _, in := range list {
		if in.Host == host {
			return in, true
		}
	}
	return updateIntent{}, false
}

// intentAction is what the reconcile decided for one speaker.
type intentAction int

const (
	intentNothing       intentAction = iota // speaker matches the intent
	intentRestoreEngine                     // engine missing, put it back (no reboot)
	intentResumeAgent                       // agent update was cut short and may still be resumed
	intentFlagOnly                          // cut short, but too long ago to act unasked
)

// reconcileIntent compares a speaker's reported state against its intent.
// Pure, so the decision table is testable without a speaker.
func reconcileIntent(in updateIntent, actualVersion string, engineState string, now time.Time) intentAction {
	// AT LEAST the target counts as done, not string equality. A speaker that
	// runs PAST the recorded target is never "unfinished": a stale record from
	// an aborted attempt (recorded for v0.9.65, speaker later updated straight
	// to v0.9.67) otherwise flags the speaker on every app start, forever,
	// because the flag path never clears (field report, 2026-08-29: "Update
	// for Bose 1 is unfinished" on a fleet that was fully current).
	agentDone := actualVersion != "" && !versioncmp.Less(actualVersion, in.TargetVersion)
	engineOK := !in.WantEngine || engineState == "present"
	switch {
	case agentDone && engineOK:
		return intentNothing
	case agentDone && !engineOK:
		// The update landed; only the engine is missing. Safe to fix at any
		// time: the delivery is hot-swapped and never touches the speaker's
		// power state.
		return intentRestoreEngine
	case now.Sub(in.StartedAt) <= resumeAgentWindow:
		return intentResumeAgent
	default:
		return intentFlagOnly
	}
}

// RecordUpdateIntent is called when an update starts, so that whatever happens
// to this app process afterwards, the target is written down.
func (a *App) RecordUpdateIntent(host string, port int, targetVersion, deviceID, name string, wantEngine bool) {
	intentMu.Lock()
	defer intentMu.Unlock()
	path, err := updateIntentPath()
	if err != nil {
		return
	}
	list := upsertIntent(loadUpdateIntentsFrom(path), updateIntent{
		Host: host, Port: port, DeviceID: deviceID, Name: name,
		TargetVersion: targetVersion, WantEngine: wantEngine, StartedAt: time.Now(),
	})
	if err := saveUpdateIntentsTo(path, list); err != nil {
		a.logger.Warn("update intent: could not be written", "host", host, "err", err)
	}
}

// ClearUpdateIntent is called once a speaker has reached its target.
func (a *App) ClearUpdateIntent(host string, port int) {
	intentMu.Lock()
	defer intentMu.Unlock()
	path, err := updateIntentPath()
	if err != nil {
		return
	}
	_ = saveUpdateIntentsTo(path, removeIntent(loadUpdateIntentsFrom(path), host, port))
}

// endUpdateIntent marks a speaker's record as belonging to a run that came to
// its end (otaSeams.endIntent): the record stays, so the speaker is pointed
// out, but the next app start does not take it for an interrupted run.
func (a *App) endUpdateIntent(host string, port int) {
	_ = port // one IP is one speaker; see upsertIntent
	intentMu.Lock()
	defer intentMu.Unlock()
	path, err := updateIntentPath()
	if err != nil {
		return
	}
	list := loadUpdateIntentsFrom(path)
	if _, ok := findIntent(list, host, 0); !ok {
		return
	}
	if err := saveUpdateIntentsTo(path, endIntent(list, host)); err != nil && a.logger != nil {
		a.logger.Warn("update intent: could not be marked as ended", "host", host, "err", err)
	}
}

// PendingUpdateIntent reports what still has to happen for one speaker, for the
// frontend supervisor. Returns an empty action when there is nothing to do, so
// the common case costs one file read and no speaker traffic.
func (a *App) PendingUpdateIntent(host string, port int) map[string]string {
	// An install or update is writing to this speaker right now: whatever the
	// memo says is being dealt with by that run, and judging the speaker
	// mid-run produced "the Spotify component from the last update is still
	// missing, run the update once more" during a reinstall, eight seconds
	// before that very install delivered the engine (Discussion #871).
	if otaRunning.Load() || writesInFlight.isBusy(host) {
		return map[string]string{"action": "", "reason": "install or update running"}
	}
	intentMu.Lock()
	path, err := updateIntentPath()
	var list []updateIntent
	if err == nil {
		list = loadUpdateIntentsFrom(path)
	}
	intentMu.Unlock()
	in, ok := findIntent(list, host, port)
	if !ok {
		return map[string]string{"action": ""}
	}
	ver, verr := a.BoxAgentVersion(host, port)
	if verr != nil {
		return map[string]string{"action": "", "reason": "speaker not reachable"}
	}
	// The record names the speaker it was written for. A router that hands out
	// new addresses on every restart can give that address to another speaker;
	// judging THAT speaker against this record would clear it because the other
	// speaker is current, or flag the other speaker under this one's name and
	// send it this one's engine. Left alone instead: the record is kept for
	// its own speaker, and dropped once it goes stale.
	if intentForOtherSpeaker(in, ver) {
		return map[string]string{"action": "", "reason": "another speaker answers at this address"}
	}
	switch reconcileIntent(in, ver["version"], ver["goLibrespot"], time.Now()) {
	case intentNothing:
		a.ClearUpdateIntent(host, port)
		return map[string]string{"action": ""}
	case intentRestoreEngine:
		return map[string]string{"action": "engine", "target": in.TargetVersion, "name": in.Name}
	case intentResumeAgent:
		return map[string]string{"action": "agent", "target": in.TargetVersion, "name": in.Name}
	default:
		return map[string]string{"action": "flag", "target": in.TargetVersion, "name": in.Name}
	}
}

// intentForOtherSpeaker reports whether the speaker answering at the record's
// address is provably not the one the record was written for. Held to the
// same rule as the update itself (speakerIdentity.compare): a record without
// an id, or an answer that does not carry enough to tell, is never taken as
// another speaker's.
func intentForOtherSpeaker(in updateIntent, ver map[string]string) bool {
	if in.DeviceID == "" {
		return false
	}
	return speakerIdentity{hints: appendIDs(nil, in.DeviceID)}.contradicts(ver)
}

// otaRunning is set by the frontend for the whole duration of an install or
// update, so the window can refuse to close in the middle of one.
var otaRunning atomic.Bool

// SetOTARunning is called by the update flow as it starts and as it ends.
func (a *App) SetOTARunning(running bool) { otaRunning.Store(running) }

// beforeClose asks before closing while a speaker is mid-update.
//
// Returning true CANCELS the close. The dialog is the whole safeguard: since
// nothing is ever delivered in the background, a window closed at the wrong
// moment is exactly how a speaker ends up on a new agent with no Spotify
// engine, and that used to happen without a word.
func (a *App) beforeClose(ctx context.Context) bool {
	// Every way out passes here (the close button, and runtime.Quit before an
	// update relaunch), so this is where the window size is kept (#2287).
	// Harmless when the close is then refused.
	a.rememberWindow(ctx)
	// Every clean exit leaves this line. A session whose log simply stops,
	// with no panic trace and no "closing" line, ended without passing here:
	// killed, force-quit or a crash outside Go. #2694's log stopped in the
	// middle of an update and it could not be told which.
	if !otaRunning.Load() {
		a.logger.Info("app closing")
		return false
	}
	res, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         "An update is still running",
		Message:       "A speaker is being updated right now. If you close ST Reborn, the update stops where it is and that speaker may be left without its Spotify engine until you run the update again.\n\nClose anyway?",
		Buttons:       []string{"Keep updating", "Close anyway"},
		DefaultButton: "Keep updating",
		CancelButton:  "Keep updating",
	})
	if err != nil {
		a.logger.Warn("app closing during an update: the question could not be shown", "err", err)
		return false // never trap the user in a window because a dialog failed
	}
	if res != "Close anyway" {
		a.logger.Info("close refused: an update is running and the owner chose to keep updating")
		return true
	}
	// The run stops here; its records stay open, and the next start finishes
	// it (updateresume.go).
	a.logger.Warn("app closing during an update: the owner chose Close anyway")
	return false
}
