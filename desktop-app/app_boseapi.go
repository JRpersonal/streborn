package main

// This file was split out of app.go (wave-1 move-only refactor):
// box-native (:8090) Bose API calls that STR does not proxy.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// --- Box-native (:8090) controls that STR does not proxy ---------------
//
// Clock display and language live on the box's OWN Bose HTTP API (:8090),
// not STR's REST API. They must be driven server-side from here: the
// box's :8090 sends no CORS headers, so the previous frontend
// fetch(boseUrl('/clockDisplay'|'/language')) with a text/xml POST
// triggered a CORS preflight the box never answered and failed with
// "TypeError: Failed to fetch". :8090 is a Bose-owned port and stays
// externally reachable even on Series-I/BCO boxes where STR's :8888 is
// firewalled (verified live 2026-06-01), so a direct server-side call
// works on every model. (WLAN + presets etc. already go through STR's
// CORS-enabled :8888/:17008 API, so only these two needed moving.)
func (a *App) boseURL(host string) string { return fmt.Sprintf("http://%s:8090", host) }

func (a *App) boseGet(host, path string) (string, error) {
	ctx, cancel := context.WithTimeout(a.appCtx(), 4*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.boseURL(host)+path, nil)
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return string(b), nil
}

func (a *App) bosePostXML(host, path, body string) error {
	ctx, cancel := context.WithTimeout(a.appCtx(), 4*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.boseURL(host)+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "text/xml")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return readHTTPError(resp)
	}
	return nil
}

// xmlTagOrAttr pulls the text content of <tag ...>VALUE</tag>, or if the
// element is self-closing, the value of one of the given attributes
// (enable/enabled/value). Cheap substring scan, no encoding/xml. Returns
// "" when nothing matches (caller shows "unknown").
func xmlTagOrAttr(xml, tag string, attrs ...string) string {
	open := "<" + tag
	i := strings.Index(xml, open)
	if i < 0 {
		return ""
	}
	gt := strings.IndexByte(xml[i:], '>')
	if gt < 0 {
		return ""
	}
	head := xml[i : i+gt+1]
	// Element with text content: <tag ...>VALUE</tag>
	if !strings.HasSuffix(strings.TrimSpace(head), "/>") {
		rest := xml[i+gt+1:]
		if end := strings.Index(rest, "</"+tag+">"); end >= 0 {
			if v := strings.TrimSpace(rest[:end]); v != "" {
				return v
			}
		}
	}
	// Self-closing / attribute form: <tag enable="VALUE"/>
	for _, at := range attrs {
		key := at + "=\""
		if j := strings.Index(head, key); j >= 0 {
			r := head[j+len(key):]
			if k := strings.IndexByte(r, '"'); k >= 0 {
				return r[:k]
			}
		}
	}
	return ""
}

// GetClockDisplay reads the box clock-display state (BETA, undocumented,
// not on every model). Live-verified schema 2026-06-01 (taigan):
// GET /clockDisplay -> <clockDisplay><clockConfig userEnable="false"
// timeFormat="..." .../></clockDisplay>. The on/off state is the
// userEnable attribute of the inner <clockConfig>. Returns "true"/
// "false" or "" if absent / endpoint unsupported.
func (a *App) GetClockDisplay(host string) (string, error) {
	body, err := a.boseGet(host, "/clockDisplay")
	if err != nil {
		return "", err
	}
	return xmlTagOrAttr(body, "clockConfig", "userEnable"), nil
}

// SetClockDisplay toggles the box clock display and sets the local-time
// offset + 12/24h format. The box rejects a bare <clockConfig .../>
// (HTTP 400 CLIENT_XML_ERROR); it requires the full
// <clockDisplay><clockConfig .../></clockDisplay> wrapper (live-verified
// 2026-06-01). The box keeps its UTC time from NTP but shows it raw
// (timezoneInfo stays NOT_SET); userOffsetMinute is the minutes EAST of
// UTC to add, so passing the desktop's current offset makes the speaker
// display local time. timeFormat picks 12h vs 24h. offsetMinutes is
// ignored by the box when userEnable is false but we always send a
// consistent config.
func (a *App) SetClockDisplay(host string, enable bool, timezone string, offsetMinutes int, format24 bool) error {
	// The speaker's own brightness goes along: whether the firmware resets an
	// omitted brightnessLevel to its default is untested, and switching the
	// clock on must not undo a dimmed clock (#1226). -1 when it has none.
	bright := -1
	if b, err := a.GetClockBrightness(host); err == nil {
		bright = b
	}
	return a.writeClockDisplay(host, enable, timezone, offsetMinutes, format24, bright)
}

// writeClockDisplay is the direct /clockDisplay write. brightness -1 leaves
// the attribute out; a speaker that refuses the attribute (a 4xx) is written
// again without it, so the on/off and the format still land.
func (a *App) writeClockDisplay(host string, enable bool, timezone string, offsetMinutes int, format24 bool, brightness int) error {
	body := clockDisplayXML(enable, timezone, offsetMinutes, format24, brightness)
	err := a.bosePostXML(host, "/clockDisplay", body)
	if err != nil && brightness >= 0 && clientRefused(err) {
		a.logger.Warn("clock display: the speaker refused the write with a brightness, writing it again without", "host", host, "err", err)
		err = a.bosePostXML(host, "/clockDisplay", clockDisplayXML(enable, timezone, offsetMinutes, format24, -1))
	}
	return err
}

// clientRefused reports whether a bosePostXML error is the speaker's 4xx
// (readHTTPError's "status 4xx: ...").
func clientRefused(err error) bool { return strings.HasPrefix(err.Error(), "status 4") }

// GetClockBrightness reads the speaker's standby clock brightness
// (brightnessLevel 0 to 100, 70 out of the box). -1 when the speaker does not
// report one.
func (a *App) GetClockBrightness(host string) (int, error) {
	body, err := a.boseGet(host, "/clockDisplay")
	if err != nil {
		return -1, err
	}
	v := strings.TrimSpace(xmlTagOrAttr(body, "clockConfig", "brightnessLevel"))
	n, err := strconv.Atoi(v)
	if v == "" || err != nil {
		return -1, nil
	}
	return min(max(n, 0), 100), nil
}

// SetStandbyClock writes the speaker's standby clock through the STR agent,
// which stores the choice on the speaker and puts it back after every start
// and when the firmware drops it (#979). brightness is 0 to 100, -1 leaves
// it. The answer is the agent's ({ok, result{brightnessHonoured, ...}}). An
// agent older than the endpoint, or one that cannot be reached, gets the
// direct firmware write instead ({ok, fallback:true}).
func (a *App) SetStandbyClock(host string, port int, enable bool, timezone string, offsetMinutes int, format24 bool, brightness int) (map[string]any, error) {
	if timezone != "" {
		offsetMinutes = 0
	}
	req := map[string]any{"enabled": enable, "timezone": timezone, "offsetMinutes": offsetMinutes, "format24": format24}
	if brightness >= 0 {
		req["brightness"] = min(brightness, 100)
	}
	body, _ := json.Marshal(req)
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/standby-clock", "application/json", string(body))
	if err == nil {
		defer resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK:
			var out map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				return map[string]any{"ok": true}, nil
			}
			return out, nil
		case resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed:
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			return nil, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
	}
	a.logger.Info("clock display: the agent does not keep the clock (older agent or not reachable), writing the speaker directly", "host", host, "agentErr", err)
	if brightness < 0 {
		if b, berr := a.GetClockBrightness(host); berr == nil {
			brightness = b
		}
	}
	if err := a.writeClockDisplay(host, enable, timezone, offsetMinutes, format24, brightness); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "fallback": true}, nil
}

// SetClockBrightness changes only the standby clock's brightness (0 to 100),
// leaving on/off, zone and format as they are. Through the agent, which keeps
// it with the rest of the clock setting; an older agent gets a direct write
// built from what the speaker reports now.
func (a *App) SetClockBrightness(host string, port int, brightness int) (map[string]any, error) {
	brightness = min(max(brightness, 0), 100)
	body, _ := json.Marshal(map[string]any{"brightness": brightness})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/standby-clock", "application/json", string(body))
	if err == nil {
		defer resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK:
			var out map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				return map[string]any{"ok": true}, nil
			}
			return out, nil
		case resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed:
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			return nil, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
	}
	cur, gerr := a.boseGet(host, "/clockDisplay")
	if gerr != nil {
		return nil, gerr
	}
	enable := strings.TrimSpace(xmlTagOrAttr(cur, "clockConfig", "userEnable")) == "true"
	tz := xmlTagOrAttr(cur, "clockConfig", "timezoneInfo")
	if tz == "NOT_SET" {
		tz = ""
	}
	off, _ := strconv.Atoi(strings.TrimSpace(xmlTagOrAttr(cur, "clockConfig", "userOffsetMinute")))
	format24 := !strings.Contains(xmlTagOrAttr(cur, "clockConfig", "timeFormat"), "12HOUR")
	if err := a.bosePostXML(host, "/clockDisplay", clockDisplayXML(enable, tz, off, format24, brightness)); err != nil {
		return nil, err
	}
	out := map[string]any{"ok": true, "fallback": true}
	if b, berr := a.GetClockBrightness(host); berr == nil && b >= 0 {
		out["result"] = map[string]any{"brightnessHonoured": b == brightness}
	}
	return out, nil
}

// clockDisplayXML builds the /clockDisplay POST body. brightness -1 leaves
// brightnessLevel out.
func clockDisplayXML(enable bool, timezone string, offsetMinutes int, format24 bool, brightness int) string {
	tf := "TIME_FORMAT_12HOUR_ID"
	if format24 {
		tf = "TIME_FORMAT_24HOUR_ID"
	}
	// timezoneInfo is the real IANA zone (e.g. "Europe/Berlin"), the same
	// thing the Bose iOS app sets (live-verified 2026-06-01); with it the
	// speaker handles DST itself from its own tz database. We also send
	// the current userOffsetMinute as a correct-now fallback. timezone ""
	// leaves it unset.
	tz := timezone
	off := offsetMinutes
	if tz == "" {
		tz = "NOT_SET" // no zone: fall back to the raw offset shift
	} else {
		// With a real IANA zone the box derives the offset (incl DST)
		// itself. Sending userOffsetMinute on TOP would DOUBLE-shift the
		// clock: live 2026-06-01, timezoneInfo=Europe/Berlin (+2) plus
		// userOffsetMinute=120 (+2) showed 06:00 instead of 04:00. So
		// whenever a zone is set, the offset must be 0.
		off = 0
	}
	bright := ""
	if brightness >= 0 {
		bright = fmt.Sprintf(` brightnessLevel="%d"`, min(brightness, 100))
	}
	return fmt.Sprintf(
		`<clockDisplay><clockConfig userEnable="%t" timezoneInfo="%s" userOffsetMinute="%d" timeFormat="%s"%s /></clockDisplay>`,
		enable, tz, off, tf, bright)
}

// GetClockFormat24 reports whether the box clock is currently in 24h
// mode, so the UI can preselect the right radio. "" GET -> false (12h
// default). Separate tiny method to avoid changing GetClockDisplay's
// return shape (its string drives the on/off label).
func (a *App) GetClockFormat24(host string) (bool, error) {
	body, err := a.boseGet(host, "/clockDisplay")
	if err != nil {
		return false, err
	}
	return strings.Contains(xmlTagOrAttr(body, "clockConfig", "timeFormat"), "24HOUR"), nil
}

// GetBoxLanguage reads the box sysLanguage integer (as a string), or "".
func (a *App) GetBoxLanguage(host string) (string, error) {
	body, err := a.boseGet(host, "/language")
	if err != nil {
		return "", err
	}
	return xmlTagOrAttr(body, "sysLanguage"), nil
}

// SetBoxLanguage sets the box sysLanguage integer (see project_bose_language_enum).
func (a *App) SetBoxLanguage(host string, value int) error {
	return a.bosePostXML(host, "/language", fmt.Sprintf(`<sysLanguage>%d</sysLanguage>`, value))
}

// GetAirplayOpt reads the BCO "AirPlay optimization" toggle from the STR
// agent on host:port. Returns {"supported":bool,"enabled":bool}. Only
// BCO speakers (Portable, ST20-spotty) support it; others report
// supported=false. See internal/webui handleBoxAirplayOpt.
func (a *App) GetAirplayOpt(host string, port int) (map[string]bool, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/airplay-opt", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]bool
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetAirplayOpt flips the AirPlay-optimization toggle. The agent
// rewrites BCOResetTimerEnabled and reboots the speaker to apply it
// (BoseApp reads the value at boot, like the iOS app), so the box drops
// off the LAN for ~60-120s after this returns.
//
// Except where its restart plan says ST Reborn alone (a software reboot can
// leave that chassis dark for hours): there it only saves the value and
// answers "unplug": true (and "battery" on a Portable), and the app asks the
// owner to restart the speaker by hand. The answer goes to the frontend as
// it came; an older agent answers "rebooting": true.
func (a *App) SetAirplayOpt(host string, port int, enabled bool) (map[string]any, error) {
	body, _ := json.Marshal(map[string]bool{"enabled": enabled})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/airplay-opt", "application/json", string(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	out := map[string]any{}
	_ = json.Unmarshal(b, &out)
	if out["unplug"] == true {
		a.recordOTA(host, "airplay-opt: saved; no restart from STR on this chassis (a software reboot can leave it dark), the user is asked to unplug the speaker to apply it")
	} else {
		a.recordOTA(host, "reboot: the speaker restarts to apply the AirPlay optimization (the user changed it)")
		a.noteRestartRequested(host)
		boxSSHClients.invalidateHost(host)
	}
	return out, nil
}

// GetResumeOnPowerOn reads the per-box "resume the last station on power-on"
// toggle from the STR agent. Returns {"supported":bool,"enabled":bool}; default
// is enabled. Routed through boxDo so it self-heals across :8888 / :17008 like
// the other box calls (a BCO speaker reachable only on :17008 still answers).
// See internal/webui handleResumeOnPowerOn.
func (a *App) GetResumeOnPowerOn(host string, port int) (map[string]bool, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/resume-on-power-on", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]bool
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetFolderKeysFromTop reads the per-box switch that starts every music
// folder or playlist key at track 1 instead of the track it stopped on
// (#2488; default off). Returns {"supported":bool,"enabled":bool}; an agent
// that predates the setting answers 404, which reaches the frontend as an
// error and keeps the switch out of sight. See internal/webui
// handleFolderKeysFromTop.
func (a *App) GetFolderKeysFromTop(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/folder-keys-from-top", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetFolderKeysFromTop switches it on or off for one box. The agent keeps it
// on NAND and applies it to the next key press.
func (a *App) SetFolderKeysFromTop(host string, port int, enabled bool) error {
	body, _ := json.Marshal(map[string]bool{"enabled": enabled})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/folder-keys-from-top", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// SetResumeOnPowerOn flips the power-on resume toggle on the box. The agent
// persists it to NAND and applies it live (no reboot needed): the next real
// power-on either resumes the last station or stays silent.
func (a *App) SetResumeOnPowerOn(host string, port int, enabled bool) error {
	body, _ := json.Marshal(map[string]bool{"enabled": enabled})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/resume-on-power-on", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// GetDisplayTrack reads the per-box "show the live radio track on the speaker
// display" opt-in (default off). Returns {supported, enabled, mode, onPanel}
// where mode is "both" | "title" | "artist" and onPanel says the agent draws the
// track on the speaker's panel itself (no re-buffering; absent on older agents).
func (a *App) GetDisplayTrack(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/display-track", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetDisplayTrack toggles the per-box "show the live radio track on the speaker
// display" opt-in and sets what it shows (mode: "both" | "title" | "artist").
// Without a panel the agent draws on, enabling it makes the box re-buffer (a
// brief audio dropout) on each text change.
func (a *App) SetDisplayTrack(host string, port int, enabled bool, mode string) error {
	body, _ := json.Marshal(map[string]any{"enabled": enabled, "mode": mode})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/display-track", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// SetDisplayTrackBrief sets how long the track stays on the speaker's panel:
// brief true shows it only for a few seconds after each change of song or
// station (#2230), false keeps it there. Sent alone, so the track's on/off and
// mode stay as they are. Agents older than the choice do not answer brief in
// GetDisplayTrack, and the app does not offer it there.
func (a *App) SetDisplayTrackBrief(host string, port int, brief bool) error {
	body, _ := json.Marshal(map[string]any{"brief": brief})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/display-track", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// GetDisplayClock reads the per-box "show the time on the speaker display
// during playback" setting (default off). Returns {supported, enabled}, where
// supported says the agent draws on this speaker's panel; absent (an error)
// on agents older than the setting.
func (a *App) GetDisplayClock(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/display-clock", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetDisplayClock switches the time on the speaker display during playback.
func (a *App) SetDisplayClock(host string, port int, enabled bool) error {
	body, _ := json.Marshal(map[string]any{"enabled": enabled})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/display-clock", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// GetDisplayMessages reads the per-box "short message on the speaker display
// when a key cannot play" switch (default on). Returns {enabled, hasDisplay,
// lastShown?}; hasDisplay is false on a speaker without a screen, where the
// setting does nothing and the app hides it.
func (a *App) GetDisplayMessages(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/display-messages", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetDisplayMessages switches the display messages on or off for one box.
func (a *App) SetDisplayMessages(host string, port int, enabled bool) error {
	body, _ := json.Marshal(map[string]any{"enabled": enabled})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/display-messages", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// GetDisplaySplash reads the per-box switch for STR's logo animation on the
// speaker display (default on). Returns {enabled, supported}; supported is
// false on a speaker whose panel the agent does not draw on, where the app
// hides the setting.
func (a *App) GetDisplaySplash(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/display-splash", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetDisplaySplash switches the logo animation on or off for one box.
func (a *App) SetDisplaySplash(host string, port int, enabled bool) error {
	body, _ := json.Marshal(map[string]any{"enabled": enabled})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/display-splash", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// GetDisplayNotices reads the per-box switch for STR's short notices on the
// speaker display (a saved key, an empty key, keys restored after a reboot;
// default on). Returns {enabled, supported}, the same shape as
// GetDisplaySplash; supported is false where the agent cannot draw on the
// panel, and the app hides the setting there.
func (a *App) GetDisplayNotices(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/display-notices", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetDisplayNotices switches the display notices on or off for one box.
func (a *App) SetDisplayNotices(host string, port int, enabled bool) error {
	body, _ := json.Marshal(map[string]any{"enabled": enabled})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/display-notices", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// GetBattery reads a Portable's battery from its agent: {supported, known,
// percent, state, warnTone, ...}. supported is false on every speaker without
// a battery, and the app hides the section there.
func (a *App) GetBattery(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/battery", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetBatteryWarnTone switches the low-battery chime on or off for one box.
func (a *App) SetBatteryWarnTone(host string, port int, enabled bool) error {
	body, _ := json.Marshal(map[string]any{"warnTone": enabled})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/battery", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// IdentifyBox asks a speaker to show HELLO and its name on its display, so the
// user can tell which box is which. Returns the agent's {shown, reason}; an
// agent from before the endpoint (404) answers {shown:false, reason:"old
// agent"}, a speaker without a display {shown:false, reason:"no display"}.
func (a *App) IdentifyBox(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/identify", "application/json", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return map[string]any{"shown": false, "reason": "old agent"}, nil
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// BoxPresetInfo is one of the box's OWN presets (incl. foreign sources like
// Deezer that STR did not set), from GET /api/box/presets.
type BoxPresetInfo struct {
	Slot          int    `json:"slot"`
	Source        string `json:"source"`
	Type          string `json:"type"`
	Location      string `json:"location"`
	SourceAccount string `json:"sourceAccount"`
	Name          string `json:"name"`
	// StrOrigin: the agent says STR itself wrote this slot (its proxy or
	// native station form). On a speaker whose store has nothing on the slot
	// that is a dead key left over from before a reinstall, which the grid
	// shows as such instead of as a playable speaker-side preset (#882).
	// Absent from agents before v0.9.76; the frontend then judges by the
	// location itself.
	StrOrigin bool `json:"strOrigin"`
	// Lost: the agent's verdict on a StrOrigin slot, nothing in the store and
	// no webhook-only key on it (#536 keeps such a key's placeholder out of
	// the store on purpose, and the frontend cannot tell it from a dead key
	// by the location). Meaningful only when StrOrigin is set; an agent that
	// sends the one sends the other.
	Lost bool `json:"lost"`
	// Row2Key: the agent's mark on a StrOrigin slot that is the placeholder
	// it keeps on a key with nothing on its single press but a station on its
	// double press (#1910). A single press plays the second row, so the grid
	// shows the key's single press as empty, never as a station on the
	// speaker. Absent from agents before the fix, which never wrote one.
	Row2Key bool `json:"row2Key"`
}

// BoxPresets reads the box's own preset list (incl. foreign sources). Empty until
// the box has reported a presetsUpdated frame at least once since the agent start.
func (a *App) BoxPresets(host string, port int) ([]BoxPresetInfo, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/presets", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out []BoxPresetInfo
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// BoxSnapshot returns the agent's pre-takeover snapshot of the box's presets +
// sources. Used to warn the user about account-linked cloud sources (Deezer,
// ...) that STR cannot carry over yet, and to show what was there. The shape is
// {captured:bool, lostServices:[], lostPresets:[], presets:[], sources:[]};
// returns {captured:false} when nothing was captured.
func (a *App) BoxSnapshot(host string, port int) (map[string]any, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/snapshot", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// RestoreBoxSnapshot (EXPERIMENTAL) asks the agent to write account-linked cloud
// presets (e.g. Deezer) back onto their original slots and re-advertise their
// sources, so the box plays them again via its cached account token. presetsXML
// is an optional box /presets dump the user saved; empty uses the agent's
// snapshot. Returns the agent's result (restored slots, services, failed,
// rebootRecommended).
func (a *App) RestoreBoxSnapshot(host string, port int, presetsXML string) (map[string]any, error) {
	body, _ := json.Marshal(map[string]string{"presetsXML": presetsXML})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/snapshot/restore", "application/json", string(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// RecallBoxPreset plays one of the box's own presets by pressing its hardware
// preset key, so a foreign preset (Deezer) plays via the box's cached account.
func (a *App) RecallBoxPreset(host string, port int, slot int) error {
	body, _ := json.Marshal(map[string]int{"slot": slot})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/presets/recall", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}
