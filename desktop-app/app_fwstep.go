package main

// One firmware ladder step over the network: the speaker's own update page
// takes the step's file, the way FlashBoseFirmware sends Bose's last one.
//
// Why. Many owners of a speaker below 15 got stuck on the USB stick: the
// wrong socket, a stick the speaker does not read, the button combination at
// the wrong moment, models that never read a stick when they start. The
// speaker's update page answers on 14.00.33 (docs/FIRMWARE-UPDATE.md, section
// 7, seen in setup mode on a SoundTouch 20 Series I), and on the home network
// on 22.0.3 and 27.x (#2439). So the ladder first offers every step over the
// network and keeps the stick for a step whose update page does not answer or
// refuses the file. Tried on a real speaker on 2026-12-12: a SoundTouch 10
// went 9.0.41 -> 14.0.33 -> 15.0.20 -> 27.0.6 this way, about 24 minutes for
// the three steps (the upload at about 300 kB/s, each restart about 40 s).
// The steps seen going in like that carry NetworkVerified; for every other
// step the screen still says the network route is untested.
//
// Every step ends in one line of the OTA journal (app_fwjournal.go), so a
// ladder run is in the diagnostic file and not only in the rolling app log.
//
// The file is the same one the stick route uses, from the same place: the
// Internet Archive's zip for an in-between step (checked against the archive's
// size and sha1, the Update.stu inside against its size, CRC-32 and sha1), or
// Bose's own file for the last step (size and CRC-32). The user's own PC
// downloads it into the user's cache folder; STR never mirrors or
// redistributes a firmware image. An extracted Update.stu is deleted once it
// has been sent.
//
// A step goes out only when it is the next step for the version the speaker
// reports right now (or the first of the smaller steps the guide offers in its
// place), worked out by the same bosefw.Plan the guide shows. So a stale
// screen can never send a downgrade, another family's image, or Bose's last
// file in one jump from below 15.

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/JRpersonal/streborn/sticksetup"
	"streborn-app/bosefw"
)

// fwStepRead reads the speaker's /info for a network step; a var for tests.
var fwStepRead = func(a *App, host string) (FirmwareInfo, error) { return a.GetBoxFirmware(host) }

// FlashFirmwareStep sends one firmware ladder step (bosefw.Step ID) to the
// speaker at host through its update page and waits for it to come back. The
// result's After is the version the speaker then reports; the ladder checks
// it against the step. Errors carry the FW_ERR codes FlashBoseFirmware uses.
// Progress goes out as "fwladder:progress" with the step's ID.
func (a *App) FlashFirmwareStep(host, stepID string) (FirmwareFlashResult, error) {
	tr := newFwTrace("network")
	res, err := a.flashFirmwareStepTraced(a.appCtx(), host, stepID, tr)
	target := ""
	if step, ok := bosefw.StepByID(stepID); ok {
		target = step.Version
	}
	a.journalFirmware(host, "firmware-step", stepID, target, res, tr, err)
	if err != nil {
		a.fwLog().Warn("firmware ladder: network step failed", "host", host, "step", stepID, "err", err)
	} else {
		a.fwLog().Info("firmware ladder: network step done", "host", host, "step", stepID,
			"before", res.Before, "after", res.After, "via", res.Via)
	}
	return res, err
}

func (a *App) flashFirmwareStep(ctx context.Context, host, stepID string) (FirmwareFlashResult, error) {
	return a.flashFirmwareStepTraced(ctx, host, stepID, nil)
}

// flashFirmwareStepTraced is flashFirmwareStep with what the journal records
// going into tr (nil: nothing).
func (a *App) flashFirmwareStepTraced(ctx context.Context, host, stepID string, tr *fwTrace) (FirmwareFlashResult, error) {
	var res FirmwareFlashResult
	host = strings.TrimSpace(host)
	if host == "" {
		return res, fwErrf(fwErrUnreachable, "no address for the speaker")
	}
	step, ok := bosefw.StepByID(stepID)
	if !ok {
		return res, fwErrf(fwErrNotNext, "unknown firmware step %q", stepID)
	}
	release, busyErr := writesInFlight.claim(host, "a firmware update")
	if busyErr != nil {
		return res, busyErr
	}
	defer release()
	fi, err := fwStepRead(a, host)
	if err != nil {
		return res, fwErrf(fwErrUnreachable, "the speaker does not answer: %w", err)
	}
	if !fi.Reachable || fi.Firmware == "" {
		return res, fwErrf(fwErrUnreachable, "the speaker does not answer with its version")
	}
	res.Before = fi.Short
	if err := firmwareStepAllowed(fi, step); err != nil {
		return res, err
	}
	a.fwLog().Info("firmware ladder: network step started", "host", host, "model", fi.Model, "moduleType", fi.ModuleType,
		"from", fi.Firmware, "step", step.ID, "source", step.Source)
	return a.runFlashStepTraced(ctx, host, step, res, tr)
}

// firmwareStepAllowed checks that step is the one to take next on the plan
// for what the speaker reports: the plan's next step, or the first of the
// smaller steps the guide offers in its place. A SoundTouch 20 or 30 that
// does not report its hardware is planned with the answer the step itself
// implies (the Bluetooth chassis ladder or the first generation one), so the
// check matches the plan the guide built from the user's answer.
func firmwareStepAllowed(fi FirmwareInfo, step bosefw.Step) error {
	var bt *bool
	switch step.Family {
	case bosefw.FamilyBTSm2:
		v := true
		bt = &v
	case bosefw.FamilySTScm:
		v := false
		bt = &v
	}
	p := bosefw.Plan(fi.Model, fi.ModuleType, fi.Variant, fi.Firmware, bt)
	if p.Status == bosefw.StatusUpToDate {
		return fwErrf(fwErrAlreadyLatest, "the speaker already runs Bose's last firmware %s", latestBoseFirmware)
	}
	if p.Family == "" || p.Family != step.Family {
		return fwErrf(fwErrNotNext, "step %s is not on this speaker's ladder (%s, %s, %s)", step.ID, fi.Model, fi.ModuleType, fi.Short)
	}
	next, ok := bosefw.Next(p, fi.Firmware)
	if !ok {
		return fwErrf(fwErrNotNext, "no step left for %s on %s", fi.Model, fi.Short)
	}
	allowed := next.ID == step.ID
	if !allowed {
		if fb := bosefw.FallbackFor(next.ID, p.Current); len(fb) > 0 && fb[0].ID == step.ID {
			allowed = true
		}
	}
	if !allowed {
		return fwErrf(fwErrNotNext, "step %s is not the next one from %s (that is %s)", step.ID, fi.Short, next.ID)
	}
	if step.Source == bosefw.SourceBose && !bosefw.DirectJumpOK(fi.Firmware) {
		return fwErrf(fwErrTooOld, "firmware %s is too old to take Bose's last firmware in one go", fi.Short)
	}
	return nil
}

// runFlashStep finds the speaker's update page, fetches and checks the step's
// file, sends it and waits for the restart. The page comes first: without it
// the step goes by stick, and the screen should say so before a download of
// several minutes, not after. res carries Before in and the rest out.
func (a *App) runFlashStep(ctx context.Context, host string, step bosefw.Step, res FirmwareFlashResult) (FirmwareFlashResult, error) {
	return a.runFlashStepTraced(ctx, host, step, res, nil)
}

func (a *App) runFlashStepTraced(ctx context.Context, host string, step bosefw.Step, res FirmwareFlashResult, tr *fwTrace) (FirmwareFlashResult, error) {
	tr.setPhase("page")
	target, err := a.firmwareUploadTarget(ctx, host)
	if err != nil {
		return res, err
	}
	res.Via = target.via
	tr.setPhase(fwPhaseDownload)
	path, name, cleanup, err := a.firmwareStepFile(ctx, step)
	if err != nil {
		return res, err
	}
	defer cleanup()
	tr.setFile(name, step.InnerSize)
	tr.setPhase(fwPhaseUpload)
	a.fwLog().Info("firmware ladder: uploading the step", "host", host, "step", step.ID, "via", target.via, "url", target.url, "field", target.field)
	a.emitLadder(step.ID, fwPhaseUpload, 0, step.InnerSize)
	if err := a.uploadBoseFileWith(ctx, host, target.url, target.field, path, name,
		tr.observe(a.ladderProgress(step.ID, fwPhaseUpload, step.InnerSize))); err != nil {
		return res, err
	}
	tr.setPhase(fwPhaseInstall)
	a.emitLadder(step.ID, fwPhaseInstall, 0, 0)
	after, err := a.waitFirmwareRestart(ctx, host)
	if err != nil {
		return res, err
	}
	res.After = after
	tr.setPhase(fwPhaseDone)
	a.emitLadder(step.ID, fwPhaseDone, 0, 0)
	return res, nil
}

// firmwareStepFile returns the checked file for step, the name it goes to the
// update page under, and what to clean up afterwards. Bose's file keeps
// Bose's name; an in-between step goes as Update.stu, the name the stick
// route and Bose's USB updater use for it.
func (a *App) firmwareStepFile(ctx context.Context, step bosefw.Step) (path, name string, cleanup func(), err error) {
	cleanup = func() {}
	if step.InnerSize <= 0 || step.InnerCRC32 == 0 {
		return "", "", cleanup, fwErrf(fwErrNoChecksum, "no size and checksum known for step %s", step.ID)
	}
	if step.Source == bosefw.SourceBose {
		a.emitLadder(step.ID, fwPhaseDownload, 0, step.InnerSize)
		p, ferr := a.fetchBoseFileWith(ctx, "", bosefw.File{Name: step.FileName, URL: step.URL, Length: step.InnerSize, CRC: step.InnerCRC32},
			a.ladderProgress(step.ID, fwPhaseDownload, step.InnerSize))
		if ferr != nil {
			if errors.Is(ferr, errBoseFileMismatch) {
				return "", "", cleanup, fwErrWrap(fwErrBadFile, ferr)
			}
			return "", "", cleanup, fwErrWrap(fwErrDownload, ferr)
		}
		return p, step.FileName, cleanup, nil
	}
	zipPath, ferr := a.fetchArchiveZip(ctx, step)
	if ferr != nil {
		if errors.Is(ferr, errFingerprint) {
			return "", "", cleanup, fwErrWrap(fwErrBadFile, ferr)
		}
		return "", "", cleanup, fwErrWrap(fwErrDownload, ferr)
	}
	out, ferr := a.extractToCache(ctx, step, zipPath)
	if ferr != nil {
		return "", "", cleanup, fwErrWrap(fwErrBadFile, ferr)
	}
	return out, sticksetup.FirmwareFileName, func() { _ = os.Remove(out) }, nil
}
