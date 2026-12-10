package main

// The Speaker settings "Restart speaker" button and the storm banner's
// restart (#1893 follow-up).
//
// RebootBox asks the agent for a plain `reboot`, and on some speakers that is
// the one restart not to make: an scm module with the warm-reset fault hangs
// in the boot after any software reboot until it has been without power for
// hours. The agent's /api/box/restart (internal/webui/boxrestart.go) decides
// per speaker: a full reboot, or on that chassis (coprocessor Wi-Fi, scm
// module, SMSC bridge) a restart of the agent alone. These two methods are
// the app's side of it, with RebootBox as the fallback for an agent that
// predates the endpoint.
//
// The other flows that end in a restart (a restored preset store, a cloud
// address, a repaired name, the rival-tool cleanup, the SSH close after the
// stick is out) need the Bose firmware itself to start again, which an agent
// restart cannot give them. On a speaker the plan marks agent-only they do not
// restart it by software at all (Jens' decision of 2026-12-10): each finishes
// its own part and the app asks the owner to unplug the speaker for about ten
// seconds (a Portable: charger, hold AUX), the restart such a module survives.
// restartNeedsUnplug is that question; an agent without the plan keeps the
// full reboot it always got.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Restart modes the agent answers with.
const (
	restartModeSpeaker = "speaker"
	restartModeAgent   = "agent"
)

// restartAnswer is the agent's /api/box/restart body, a plan (GET), the
// restart it started (POST) or its refusal.
type restartAnswer struct {
	Mode    string `json:"mode"`
	Battery bool   `json:"battery"`
	Reason  string `json:"reason"`
	Error   string `json:"error"`
	Detail  string `json:"detail"`
}

// agentLacksRestart reports whether resp is an agent without /api/box/restart:
// a 404 or 405, or the phone page its catch-all route serves for any path.
func agentLacksRestart(resp *http.Response) bool {
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return true
	}
	return !strings.Contains(resp.Header.Get("Content-Type"), "json")
}

// readRestartAnswer decodes a JSON answer of the endpoint.
func readRestartAnswer(resp *http.Response) (restartAnswer, error) {
	var ra restartAnswer
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err := json.Unmarshal(b, &ra); err != nil {
		return ra, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return ra, nil
}

// restartResult is what the frontend gets: mode "speaker" or "agent", "" when
// the agent cannot say (an older agent).
func restartResult(mode string, battery, fallback bool) map[string]any {
	return map[string]any{"mode": mode, "battery": battery, "fallback": fallback}
}

// SpeakerRestartPlan asks the agent what "Restart speaker" does on this
// speaker, so the confirmation can say it before the press. Mode "" means the
// agent predates the endpoint; RestartSpeaker then reboots as before.
func (a *App) SpeakerRestartPlan(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/restart", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if agentLacksRestart(resp) {
		return restartResult("", false, false), nil
	}
	if resp.StatusCode >= 400 {
		return nil, readHTTPError(resp)
	}
	ra, err := readRestartAnswer(resp)
	if err != nil {
		return nil, err
	}
	return restartResult(ra.Mode, ra.Battery, false), nil
}

// restartNeedsUnplug reports whether a flow that ends in a restart must leave
// the restart to the owner on this speaker (unplug, or on a battery speaker
// the AUX key), because the agent's plan restarts ST Reborn alone there. No
// answer and an agent without the plan both mean the old full reboot.
func (a *App) restartNeedsUnplug(host string, port int) (unplug, battery bool) {
	plan, err := a.SpeakerRestartPlan(host, port)
	if err != nil || plan == nil || plan["mode"] != restartModeAgent {
		return false, false
	}
	b, _ := plan["battery"].(bool)
	return true, b
}

// RestartSpeaker restarts a speaker the way the agent decides for its chassis
// and records it in the journal like rebootBoxFor does. An agent without the
// endpoint gets the old full reboot (fallback true).
func (a *App) RestartSpeaker(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/restart", "application/json", "")
	if err != nil {
		a.recordOTA(host, "restart: STR asked the speaker to restart (the user asked for it) and the request failed: "+err.Error())
		return nil, err
	}
	defer resp.Body.Close()
	if agentLacksRestart(resp) {
		a.recordOTA(host, "restart: the agent has no chassis-aware restart yet, using the full reboot")
		if rerr := a.rebootBoxFor(host, port, "the user asked for it"); rerr != nil {
			return nil, rerr
		}
		return restartResult(restartModeSpeaker, false, true), nil
	}
	ra, rerr := readRestartAnswer(resp)
	if resp.StatusCode >= 400 {
		if rerr != nil {
			a.recordOTA(host, "restart: STR asked the speaker to restart (the user asked for it) and it refused: "+rerr.Error())
			return nil, rerr
		}
		switch ra.Error {
		case "restarting":
			// A restart from another remote is already on its way: the
			// speaker is doing what was asked.
			a.noteRestartRequested(host)
			return restartResult("", false, false), nil
		case "updating":
			err = fmt.Errorf("the speaker is installing an update; try again once it is done")
		default:
			err = fmt.Errorf("status %d: %s %s", resp.StatusCode, ra.Error, ra.Detail)
		}
		a.recordOTA(host, "restart: STR asked the speaker to restart (the user asked for it) and it refused: "+err.Error())
		return nil, err
	}
	if rerr != nil {
		return nil, rerr
	}
	if ra.Mode == restartModeAgent {
		a.recordOTA(host, "restart: STR asked the speaker to restart (the user asked for it); on this chassis only the STR agent restarts, a software reboot can leave it dark")
	} else {
		a.recordOTA(host, "reboot: STR asked the speaker to restart (the user asked for it)")
		// The box is going down: drop a cached SSH connection to it.
		boxSSHClients.invalidateHost(host)
	}
	// For the next few minutes a failed connection to it is the restart, not
	// a firewall (app_restarting.go).
	a.noteRestartRequested(host)
	return restartResult(ra.Mode, ra.Battery, false), nil
}
