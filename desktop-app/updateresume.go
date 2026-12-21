package main

import (
	"errors"
	"time"
)

// Finishing an update the app was stopped in the middle of (#2694).
//
// Three SoundTouch 10 with tight storage were updated with "Update all". The
// agent upload went to each of them, their Spotify engine was set aside so the
// new agent fit, and the engine was to come back once each speaker had
// restarted. Before that step the app was gone: its log ends with the third
// upload and the next start came two minutes later. All three speakers ran the
// new agent without their Spotify engine, and nothing ever sent it, because a
// binary only reaches a speaker while a run the owner started is going on
// (#506), and the run that was to send it was gone.
//
// That run is the owner's, and it never got to its end. So the next start
// finishes it: every speaker whose record (updateintent.go) was written by a
// run that did not end is looked at once, after discovery.
//
//   - It reached the update's target and only the engine is missing: the
//     engine is delivered, through the same step a run ends with
//     (speakerUpdater.deliverEngine, which waits for the speaker to have
//     settled before it sends anything), shown in the window while it runs
//     and written to the update journal.
//   - It did not reach the target: nothing is written to it. The owner is
//     told the update did not finish, and starting it again is theirs.
//   - It is where it should be: the record goes.
//
// Only a run of this build, and only for a day: a record written by another
// version of the app names another target, and an update somebody started
// last week is not finished behind their back.

// resumeAction is what the next start does for one interrupted run's speaker.
type resumeAction int

const (
	resumeLeave      resumeAction = iota // not to be acted on now (unreachable, another speaker answers)
	resumeDone                           // the speaker is where the run was taking it: drop the record
	resumeEngine                         // the agent arrived, the engine did not: deliver it
	resumeNotReached                     // the agent never arrived: say the update did not finish
)

// resumable reports whether a record belongs to an interrupted run this app
// finishes at start: not ended, written for this build's version, and recent.
func resumable(in updateIntent, appVer string, now time.Time) bool {
	return !in.Ended && in.TargetVersion != "" && in.TargetVersion == appVer &&
		now.Sub(in.StartedAt) <= resumeRunWindow
}

// resumeVerdict decides, from one version reading, what becomes of an
// interrupted run's speaker. live is nil when the speaker did not answer.
func resumeVerdict(in updateIntent, live map[string]string, target otaTarget) resumeAction {
	if live == nil || intentForOtherSpeaker(in, live) {
		return resumeLeave
	}
	if target.onlyEngineMissing(live) {
		return resumeEngine
	}
	if swapFailed(live) == "" {
		if done, _ := target.reached(live, in.WantEngine); done {
			return resumeDone
		}
		// An agent too old to report its engine at all: the agent half is
		// all there is to judge.
		if live["goLibrespot"] == "" {
			if done, _ := target.reached(live, false); done {
				return resumeDone
			}
		}
		// On the target build with the engine on disk but held back for
		// space: no delivery helps, so the run is over (the same verdict the
		// update itself ends with, engineCannotStart).
		if engineHeldForSpace(live) && !target.older(live) {
			if done, _ := target.reached(live, false); done {
				return resumeDone
			}
		}
	}
	return resumeNotReached
}

// ResumeSpeaker names one speaker of an interrupted run.
type ResumeSpeaker struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Name   string `json:"name"`
	Target string `json:"target"`
}

// UpdateResumePlan is what the next start does about interrupted runs:
// Engines get their Spotify engine delivered (ResumeUpdates), Unfinished are
// the speakers the agent never reached, which the window points out.
type UpdateResumePlan struct {
	Engines    []FleetTarget   `json:"engines"`
	Unfinished []ResumeSpeaker `json:"unfinished"`
}

// planResume sorts the records into the plan. read is BoxAgentVersion. It
// returns the hosts whose record goes (done) and the hosts whose record is to
// be marked ended (not reached: pointed out, not finished again on the next
// start). The engine targets are ended by their run.
func planResume(list []updateIntent, appVer string, now time.Time, target otaTarget,
	read func(host string, port int) (map[string]string, error)) (plan UpdateResumePlan, clear, end []string) {
	for _, in := range list {
		if !resumable(in, appVer, now) {
			continue
		}
		live, err := read(in.Host, in.Port)
		if err != nil {
			live = nil
		}
		name := in.Name
		if name == "" {
			name = in.Host
		}
		switch resumeVerdict(in, live, target) {
		case resumeDone:
			clear = append(clear, in.Host)
		case resumeEngine:
			plan.Engines = append(plan.Engines, FleetTarget{Host: in.Host, Port: in.Port, DeviceID: in.DeviceID,
				Name: name, EngineOnly: true})
		case resumeNotReached:
			plan.Unfinished = append(plan.Unfinished, ResumeSpeaker{Host: in.Host, Port: in.Port, Name: name,
				Target: in.TargetVersion})
			end = append(end, in.Host)
		}
	}
	return plan, clear, end
}

// PlanUpdateResume looks at every speaker an interrupted run left behind, once,
// for the window right after discovery. It reads each one's version and
// writes nothing to any speaker; the records of speakers that are already
// where they should be are dropped here.
func (a *App) PlanUpdateResume() UpdateResumePlan {
	if otaRunning.Load() {
		// A run is going on: it owns the speakers and their records.
		return UpdateResumePlan{}
	}
	intentMu.Lock()
	path, err := updateIntentPath()
	var list []updateIntent
	if err == nil {
		list = loadUpdateIntentsFrom(path)
	}
	intentMu.Unlock()
	target := otaTarget{sha: embeddedAgentSha256(), build: appBuild, version: appVersion}
	plan, clear, end := planResume(list, appVersion, time.Now(), target, a.BoxAgentVersion)
	for _, h := range clear {
		a.ClearUpdateIntent(h, 0)
	}
	for _, h := range end {
		a.endUpdateIntent(h, 0)
		a.recordOTA(h, "resume: an update was interrupted before it ended (the app was closed or stopped) and the speaker is not on its target; nothing is sent, the owner is told it did not finish")
	}
	if len(plan.Engines)+len(plan.Unfinished) > 0 && a.logger != nil {
		a.logger.Info("update resume: an interrupted update is to be finished", "engines", len(plan.Engines),
			"unfinished", len(plan.Unfinished))
	}
	return plan
}

// ResumeUpdates finishes the interrupted runs the plan found: each speaker
// gets its Spotify engine through the step an update ends with. Phases go
// out on box:update:phase like any update's, and the app reports itself busy
// for the run, so the window asks before closing.
func (a *App) ResumeUpdates(targets []FleetTarget) (FleetOutcome, error) {
	return orchestrateResume(a.otaSeams(), otaProductionPolicy, targets, nil)
}

// orchestrateResume is ResumeUpdates with its seams and policy exposed.
func orchestrateResume(seams *otaSeams, policy otaPolicy, targets []FleetTarget, onPhase func(updatePhase)) (FleetOutcome, error) {
	if len(targets) == 0 {
		return FleetOutcome{}, nil
	}
	release, err := otaOrch.claim("finishing an interrupted update")
	if err != nil {
		return FleetOutcome{}, err
	}
	defer release()
	otaRunning.Store(true)
	defer otaRunning.Store(false)
	gate := newUploadGate(1)
	rows := make([]UpdateOutcome, len(targets))
	done := make(chan struct{}, len(targets))
	for i, t := range targets {
		go func(i int, t FleetTarget) {
			defer func() { done <- struct{}{} }()
			u := &speakerUpdater{host: t.Host, port: t.Port, deviceID: t.DeviceID, name: t.Name,
				seams: seams, policy: policy, gate: gate, onPhase: onPhase,
				ident: speakerIdentity{hints: appendIDs(nil, t.DeviceID)}}
			rows[i] = u.runResume()
			u.endIntent()
		}(i, t)
	}
	for range targets {
		<-done
	}
	return FleetOutcome{Rows: rows}, nil
}

// errResumeNotOnTarget is a resumed speaker that is no longer where the plan
// found it: not on the update's target with only the engine missing.
var errResumeNotOnTarget = errors.New("the speaker is not on the update's target any more; nothing was sent")

// runResume finishes one speaker of an interrupted run: the engine, nothing
// else. The speaker is read once more first (the plan's reading is seconds
// old, and who answers is checked against the record), and only a speaker on
// this build's agent with the engine missing gets it.
func (u *speakerUpdater) runResume() UpdateOutcome {
	base := UpdateOutcome{Host: u.host, Name: u.name, EngineOnly: true, Attempts: 1}
	host, port := u.addr()
	v, err := u.seams.readVersion(host, port)
	if err != nil || v == nil {
		base.Outcome = outcomeFailed
		base.Err = "the speaker did not answer when the interrupted update was to be finished"
		if err != nil {
			base.Err = err.Error()
		}
		u.record("resume: the speaker did not answer, so the Spotify engine of the interrupted update was not sent")
		return u.finish(base)
	}
	// Held against the record's own id before it becomes the reference: an
	// address handed to another speaker since must not get this one's engine.
	if u.ident.contradicts(v) {
		base.Outcome = outcomeFailed
		base.Err = "another speaker answers at this address"
		u.record("resume: another speaker answers at this address, so nothing was sent")
		return u.finish(base)
	}
	hints := u.ident.hints
	u.ident = identityFrom(v)
	u.ident.hints = hints
	target := u.seams.target("", "")
	if !target.onlyEngineMissing(v) {
		if done, _ := target.reached(v, true); done {
			u.clearIntent()
			base.Outcome = outcomeDone
			base.Version = v
			return u.finish(base)
		}
		base.Outcome = outcomeFailed
		base.Err = errResumeNotOnTarget.Error()
		base.Version = v
		u.record("resume: " + errResumeNotOnTarget.Error() + " (" + describeAgentReading(v) + ")")
		return u.finish(base)
	}
	u.record("resume: finishing an interrupted update (app closed or stopped before its end): only the Spotify engine is missing, delivering it (" +
		describeAgentReading(v) + ")")
	u.log().Info("update resume: delivering the Spotify engine an interrupted update left out", "host", u.host)
	out := u.deliverEngine(base, v, target)
	out.EngineOnly = true
	return out
}

// endIntent marks the record of this run as ended, unless the run already
// cleared it: the owner has been told how it went, and the next start does
// not take it for an interrupted run.
func (u *speakerUpdater) endIntent() {
	if u.intentCleared || u.seams == nil || u.seams.endIntent == nil {
		return
	}
	h, p := u.intentAt()
	u.seams.endIntent(h, p)
}
