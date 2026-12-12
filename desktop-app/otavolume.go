package main

// otavolume.go: a speaker keeps its volume through an STR update.
//
// An update restarts the speaker, and the firmware comes back at the level it
// stored itself, not at the one it played at. A level set over the network is
// often not the stored one: in the 2026-12-12 fleet roll an ST10 that a group
// main speaker had turned down to 0 ("volume set by a client vol=0") came
// back at 10, and on 2026-11-23 a Portable left at 5 came back at 30. A
// speaker that comes back louder than it was left is a bad surprise, and an
// audible one once something wakes it.
//
// So the level, the mute and the power state are read from the speaker's own
// API right before the upload (and before an install), and once the speaker
// is confirmed on the new build they are read again. A level that differs is
// written back through the agent (PUT /api/box/volume with afterUpdate):
//
//   - The write never wakes the speaker. A speaker in standby accepts it, but
//     its firmware sets its own power-on level when it is switched on, so the
//     agent also holds the level and sets it at the next power-on, through
//     the same power-on write the start volume uses (internal/webui
//     updatelevel.go). The reply says whether it did, for the journal.
//   - A configured start volume wins: it is the owner's own choice of the
//     level the speaker starts at, and the agent sets it at the next
//     power-on anyway. Nothing is written for such a speaker.
//   - The maximum volume wins: the level put back is held to it.
//   - A speaker that plays after the update (the agent carried on with what
//     it played) is never turned UP while it plays. The agent itself already
//     turns one that came back louder down to its old level
//     (resume_update.go); the write here then only confirms that.
//   - A level that did not change is not written at all. That is every
//     update that restarts only the agent ("post-OTA: restarting the agent
//     only, no box reboot" on the coprocessor Wi-Fi chassis), and every
//     speaker whose stored level was its level anyway.
//   - The mute is put back only on a speaker that is on: the mute is a key
//     press, and a key press is not something to send to a sleeping speaker.
//
// Every update that read a level writes one journal line with before, after
// and what was done.

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// speakerVolume is a speaker's level as its own API reports it.
type speakerVolume struct {
	// Level is the target volume, 0-100: the level the speaker is at or
	// going to.
	Level int
	Muted bool
	// Standby is true when the speaker is switched off (source STANDBY).
	Standby bool
	// Playing is true when it plays or is starting to (PLAY or BUFFERING).
	Playing bool
}

// describe names the reading for a journal line: "10", "0 standby",
// "25 muted playing".
func (v speakerVolume) describe() string {
	out := fmt.Sprint(v.Level)
	if v.Muted {
		out += " muted"
	}
	switch {
	case v.Standby:
		out += " standby"
	case v.Playing:
		out += " playing"
	}
	return out
}

// parseSpeakerVolume reads the speaker's /volume and /now_playing answers.
// The power state is optional: an unreadable now_playing leaves the speaker
// counted as in standby, the state in which nothing is turned up audibly and
// no key is pressed.
func parseSpeakerVolume(volXML, nowPlayingXML string) (speakerVolume, error) {
	var vol struct {
		Target int    `xml:"targetvolume"`
		Actual int    `xml:"actualvolume"`
		Mute   string `xml:"muteenabled"`
	}
	if err := xml.Unmarshal([]byte(volXML), &vol); err != nil {
		return speakerVolume{}, fmt.Errorf("volume: %w", err)
	}
	if !strings.Contains(volXML, "<targetvolume>") && !strings.Contains(volXML, "<actualvolume>") {
		return speakerVolume{}, fmt.Errorf("volume: the speaker's answer carries no level")
	}
	level := vol.Target
	if !strings.Contains(volXML, "<targetvolume>") {
		level = vol.Actual
	}
	out := speakerVolume{Level: level, Muted: strings.EqualFold(strings.TrimSpace(vol.Mute), "true"), Standby: true}
	var np struct {
		Source     string `xml:"source,attr"`
		PlayStatus string `xml:"playStatus"`
	}
	if nowPlayingXML != "" && xml.Unmarshal([]byte(nowPlayingXML), &np) == nil && np.Source != "" {
		out.Standby = strings.EqualFold(np.Source, "STANDBY")
		ps := strings.ToUpper(np.PlayStatus)
		out.Playing = !out.Standby && (ps == "PLAY_STATE" || ps == "BUFFERING_STATE")
	}
	return out, nil
}

// volumeKeepPlan is what to do with a speaker's level after its restart.
type volumeKeepPlan struct {
	// write: put level back. Otherwise why says why nothing is written.
	write bool
	level int
	why   string
	// mute: press the speaker's mute back on.
	mute bool
	// muteWhy says why a mute the speaker lost is not put back.
	muteWhy string
}

// planVolumeKeep decides what is written back. start and limit are the
// speaker's start volume and maximum volume, 0 when off.
func planVolumeKeep(before, after speakerVolume, start, limit int) volumeKeepPlan {
	var p volumeKeepPlan
	if before.Muted && !after.Muted {
		if after.Standby {
			p.muteWhy = "the mute is not put back on a speaker in standby (it is a key press)"
		} else {
			p.mute = true
		}
	}
	want := before.Level
	capped := false
	if limit > 0 && want > limit {
		want, capped = limit, true
	}
	switch {
	case start > 0:
		p.why = fmt.Sprintf("not written: the start volume %d is set and decides the level when the speaker is switched on", start)
	case after.Level == want && capped:
		p.why = fmt.Sprintf("unchanged at the maximum volume %d, nothing written", limit)
	case after.Level == want:
		p.why = "unchanged, nothing written"
	case after.Playing && after.Level < want:
		p.why = "not written: the speaker plays quieter than before, and it is not turned up while it plays"
	default:
		p.write, p.level = true, want
		if capped {
			p.why = fmt.Sprintf("held to the maximum volume %d", limit)
		}
	}
	return p
}

// volumeKeeper is the speaker I/O of keeping the level; seamed for the
// update sequence's fake speaker. A nil keeper keeps nothing.
type volumeKeeper struct {
	read func(host string) (speakerVolume, error)
	// limits reads the start volume and the maximum volume, 0 when off or
	// unreadable.
	limits func(host string, port int) (start, limit int)
	// putBack writes level through the agent; applied is the level the
	// speaker took, held whether the agent keeps it for the next power-on.
	putBack  func(host string, port int, level int) (applied int, held bool, err error)
	setMuted func(host string, port int, muted bool) error
}

// keep reads the level after the restart and puts the one from before back
// when it differs. It returns the journal line; empty when nothing was read
// before (the caller had no keeper, or did not ask).
func (k *volumeKeeper) keep(host string, port int, before *speakerVolume, beforeErr error) string {
	if k == nil {
		return ""
	}
	if before == nil {
		if beforeErr == nil {
			return ""
		}
		return "volume: not readable before the update (" + beforeErr.Error() + "), left as the speaker came back"
	}
	after, err := k.read(host)
	if err != nil {
		return "volume: before " + before.describe() + ", not readable after the restart (" + err.Error() + "), left as it is"
	}
	start, limit := 0, 0
	if k.limits != nil {
		start, limit = k.limits(host, port)
	}
	p := planVolumeKeep(*before, after, start, limit)
	line := "volume: before " + before.describe() + ", after the restart " + after.describe() + "; "
	if p.write {
		applied, held, perr := k.putBack(host, port, p.level)
		switch {
		case perr != nil:
			line += fmt.Sprintf("putting back %d failed: %v", p.level, perr)
		default:
			line += fmt.Sprintf("set back to %d", applied)
			if p.why != "" {
				line += " (" + p.why + ")"
			}
			if held {
				line += ", the speaker is in standby and its agent sets it at the next power-on"
			}
		}
	} else {
		line += p.why
	}
	switch {
	case p.mute:
		if merr := k.setMuted(host, port, true); merr != nil {
			line += "; muting it again failed: " + merr.Error()
		} else {
			line += "; muted again"
		}
	case p.muteWhy != "":
		line += "; " + p.muteWhy
	}
	return line
}

// volumeKeeper wires the keeper to the real speaker: its own API for the
// reading, the agent for everything written.
func (a *App) volumeKeeper() *volumeKeeper {
	return &volumeKeeper{
		read:     a.readSpeakerVolume,
		limits:   a.speakerVolumeLimits,
		putBack:  a.putBackSpeakerVolume,
		setMuted: a.setSpeakerMuted,
	}
}

// readSpeakerVolume reads the level, mute and power state from the speaker's
// own API (:8090), which answers on every chassis and also before STR is
// installed. Only the level is required.
func (a *App) readSpeakerVolume(host string) (speakerVolume, error) {
	vol, err := a.boseGetLimit(host, "/volume", 4096)
	if err != nil {
		return speakerVolume{}, err
	}
	np, _ := a.boseGetLimit(host, "/now_playing", 32*1024)
	return parseSpeakerVolume(vol, np)
}

// boseGetLimit is boseGet with a caller's size limit: now_playing carries
// art and station texts and outgrows boseGet's 4 KB.
func (a *App) boseGetLimit(host, path string, limit int64) (string, error) {
	ctx, cancel := context.WithTimeout(a.appCtx(), 4*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.boseURL(host)+path, nil)
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: status %d", path, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// speakerVolumeLimits reads the start volume and the maximum volume from the
// agent; either is 0 when it is off or cannot be read.
func (a *App) speakerVolumeLimits(host string, port int) (start, limit int) {
	num := func(m map[string]any, err error) int {
		if err != nil || m == nil {
			return 0
		}
		if f, ok := m["volume"].(float64); ok && f > 0 {
			return int(f)
		}
		return 0
	}
	return num(a.GetStartVolume(host, port)), num(a.GetMaxVolume(host, port))
}

// putBackSpeakerVolume writes the level from before the update through the
// agent, marked as such so the agent also holds it for the next power-on of
// a speaker in standby.
func (a *App) putBackSpeakerVolume(host string, port int, level int) (int, bool, error) {
	body, _ := json.Marshal(map[string]any{"value": level, "afterUpdate": true})
	resp, err := a.boxDo(host, port, http.MethodPut, "/api/box/volume", "application/json", string(body))
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, false, readHTTPError(resp)
	}
	var out struct {
		Value          *int `json:"value"`
		HeldForPowerOn bool `json:"heldForPowerOn"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&out) != nil || out.Value == nil {
		return level, false, nil
	}
	return *out.Value, out.HeldForPowerOn, nil
}

// setSpeakerMuted sets the speaker's mute through the agent, which presses
// the key only when the speaker is not muted already.
func (a *App) setSpeakerMuted(host string, port int, muted bool) error {
	body, _ := json.Marshal(map[string]bool{"muted": muted})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/mute", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return readHTTPError(resp)
	}
	return nil
}
