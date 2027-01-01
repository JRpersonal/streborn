package main

// Sharing ONE key onto chosen keys of other speakers (Jens, 2026-12-20: every
// key in the desktop app gets a Share button, an overview of all speakers and
// their keys, and a multi-select of target keys on different speakers). The
// copy of chosen keys (app_presets_keycopy.go) keeps every key on its own
// number; a share puts the one key onto whatever number the user picked on
// each target. Both run the same plan (planKeyCopy) and the same writes
// (putChosenKeys), so the duplicate guard, the row count and every refusal of
// the target's agent apply to a shared key exactly as to a copied one.

import (
	"fmt"
)

// KeyShareTarget is one key on one other speaker that the shared key goes to.
type KeyShareTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	// Slot is the target's key: 1..6, or 7..12 for the keys pressed twice.
	Slot int `json:"slot"`
}

// KeyShareStep is what a share would do on one target key, read without
// writing anything. Action is one of copy, replace, same, onOtherKey, notKept
// (the KeyCopyStep actions). Error is set instead when the target could not be
// read; the share itself then still tries and reports its own answer.
type KeyShareStep struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Slot     int    `json:"slot"`
	Name     string `json:"name"`
	Action   string `json:"action"`
	Replaces string `json:"replaces,omitempty"`
	OnSlot   int    `json:"onSlot,omitempty"`
	Error    string `json:"error,omitempty"`
}

// sharedKey is the source key srcSlot of src, renumbered to dstSlot: the very
// preset the target is sent, so a rename, a cover or a Spotify account goes
// along unchanged. ok is false when srcSlot holds no named key.
func sharedKey(src []Preset, srcSlot, dstSlot int) (Preset, bool) {
	for _, p := range src {
		if p.Slot == srcSlot && p.Name != "" {
			p.Slot = dstSlot
			return p, true
		}
	}
	return Preset{}, false
}

// validateKeyShare is the argument check the preview and the share share.
func validateKeyShare(srcHost string, srcSlot int, dstHost string, dstSlot int) error {
	if srcHost == "" || dstHost == "" {
		return fmt.Errorf("source and target host are required")
	}
	if srcHost == dstHost {
		return fmt.Errorf("source and target are the same speaker")
	}
	if srcSlot < 1 || srcSlot > 2*presetRowSize || dstSlot < 1 || dstSlot > 2*presetRowSize {
		return fmt.Errorf("key out of range")
	}
	return nil
}

// planKeyShare is planKeyCopy for one key renumbered onto dstSlot. Pure.
func planKeyShare(p Preset, dst []Preset, maxSlot int, perSlot bool) keyCopyPlan {
	return planKeyCopy([]Preset{p}, dst, []int{p.Slot}, maxSlot, perSlot)
}

// PreviewKeyShare says, per target key, what ShareKey would do there, and
// writes nothing. The source is read once; the targets one after another, so
// no speaker is asked twice at the same time.
func (a *App) PreviewKeyShare(srcHost string, srcPort int, srcSlot int, targets []KeyShareTarget) ([]KeyShareStep, error) {
	out := []KeyShareStep{}
	if srcHost == "" {
		return out, fmt.Errorf("source host is required")
	}
	src, err := a.GetPresets(srcHost, srcPort)
	if err != nil {
		return out, fmt.Errorf("%s: %w", keyCopySourceErrPrefix, err)
	}
	for _, tg := range targets {
		step := KeyShareStep{Host: tg.Host, Port: tg.Port, Slot: tg.Slot}
		if err := validateKeyShare(srcHost, srcSlot, tg.Host, tg.Slot); err != nil {
			step.Error = err.Error()
			out = append(out, step)
			continue
		}
		p, ok := sharedKey(src, srcSlot, tg.Slot)
		if !ok {
			return out, fmt.Errorf("key %s on the source is empty", presetKeyName(srcSlot))
		}
		step.Name = p.Name
		dst, derr := a.GetPresets(tg.Host, tg.Port)
		if derr != nil {
			step.Error = derr.Error()
			out = append(out, step)
			continue
		}
		plan := planKeyShare(p, dst, a.boxPresetMaxSlot(tg.Host, tg.Port), !a.presetBulkSupported(tg.Host, tg.Port))
		if len(plan.steps) > 0 {
			st := plan.steps[0]
			step.Action, step.Replaces, step.OnSlot = st.Action, st.Replaces, st.OnSlot
		}
		out = append(out, step)
	}
	a.logger.Info("share key: preview", "src", srcHost, "slot", srcSlot, "targets", len(targets))
	return out, nil
}

// ShareKey writes source key srcSlot onto key dstSlot of one other speaker,
// under the rules a copy of chosen keys follows (CopyPresetKeysAcrossBoxes):
// the plan decides, the target's agent judges the write, and the answer says
// copied, unchanged, already on another key, refused, or not kept. The Spotify
// login goes along for a Spotify key that is on the target afterwards, as it
// does for a copy, so the key can play there.
//
// The result names the TARGET's key (dstSlot) in every list.
func (a *App) ShareKey(srcHost string, srcPort int, srcSlot int, dstHost string, dstPort int, dstSlot int) (KeyCopyResult, error) {
	res := KeyCopyResult{Copied: []int{}, Skipped: []KeyCopySkip{}, NotKept: []int{}, Same: []int{}}
	if err := validateKeyShare(srcHost, srcSlot, dstHost, dstSlot); err != nil {
		return res, err
	}
	src, err := a.GetPresets(srcHost, srcPort)
	if err != nil {
		return res, fmt.Errorf("%s: %w", keyCopySourceErrPrefix, err)
	}
	p, ok := sharedKey(src, srcSlot, dstSlot)
	if !ok {
		return res, fmt.Errorf("key %s on the source is empty", presetKeyName(srcSlot))
	}
	if err := a.waitCopyTargetReady(dstHost, dstPort); err != nil {
		return res, err
	}
	dst, derr := a.GetPresets(dstHost, dstPort)
	if derr != nil {
		a.logger.Info("share key: could not read the target's keys, its agent judges the key",
			"dst", dstHost, "err", derr)
		dst = nil
	}
	plan := planKeyShare(p, dst, a.boxPresetMaxSlot(dstHost, dstPort), !a.presetBulkSupported(dstHost, dstPort))
	res = plan.result()
	if len(plan.write) > 0 {
		copied, skipped, werr := a.putChosenKeys(dstHost, dstPort, plan.write)
		for _, s := range copied {
			if !plan.refresh[s] {
				res.Copied = append(res.Copied, s)
			}
		}
		for _, s := range skipped {
			if plan.refresh[s.Slot] {
				a.logger.Warn("share key: setting the speaker's button of an unchanged key again was refused",
					"dst", dstHost, "slot", s.Slot, "onKey", s.OnSlot, "reason", s.Reason)
				continue
			}
			res.Skipped = append(res.Skipped, s)
		}
		a.logger.Info("share key: done", "src", srcHost, "srcSlot", srcSlot, "dst", dstHost, "dstSlot", dstSlot,
			"copied", res.Copied, "same", res.Same, "skipped", len(res.Skipped), "notKept", res.NotKept, "err", werr)
		if werr != nil && len(res.Copied) == 0 && len(plan.write) > len(plan.refresh) {
			return res, werr
		}
	}
	if p.Type == "spotify" && (len(res.Copied) > 0 || len(res.Same) > 0) {
		a.transferSpotifyLogins(srcHost, srcPort, dstHost, dstPort, spotifyAccountsOf([]Preset{p}))
	}
	return res, nil
}
