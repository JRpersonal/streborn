// Box settings endpoints proxied to the Bose API.

package webui

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/upnp"
	"github.com/JRpersonal/streborn/internal/wlanlive"
	"github.com/JRpersonal/streborn/speakername"
)

// guessErrorReason converts the technical UPnP / network error into a
// human-readable hint. The box's SOAP responses are heavily wrapped in
// XML and not directly understandable.
func guessErrorReason(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "402") || strings.Contains(s, "No URI"):
		return "The stream could not be loaded. Some stations serve playlist files (.pls/.m3u) or HTTPS streams that the speaker cannot play directly. Try a different station."
	case strings.Contains(s, "no such host") || strings.Contains(s, "lookup"):
		return "Could not reach the stream URL server."
	case strings.Contains(s, "timeout"):
		return "Speaker did not respond. It may be in standby — try again."
	case strings.Contains(s, "connection refused"):
		return "Speaker refused the connection."
	default:
		return s
	}
}

// isGroupedRejection reports whether a UPnP play failure is the box refusing
// transport control because it is currently a FOLLOWER in a multiroom zone /
// stereo group: the firmware answers SetAVTransportURI with UPnP error 501
// "Can't control member of group" (#70). Matched on the fault description
// (the code 501 alone is the generic "Action Failed").
func isGroupedRejection(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "member of group")
}

// IsGroupedRejection is isGroupedRejection for the agent, whose hardware
// preset path needs the same answer and had no way to ask for it.
//
// Every app-driven play has consulted this since #70. The key press on the
// speaker itself consulted nothing, so a press on a grouped follower ran the
// full verify loop against a refusal that can never succeed: five more
// identical pushes over about 25 seconds, then a recall-exhausted mark, and
// two of those in a row latch the speaker as wedged, which paints a red banner
// on a speaker that is simply following its group (#528).
func IsGroupedRejection(err error) bool { return isGroupedRejection(err) }

// isWrongStateRejection reports whether a play failure is the box refusing
// SetAVTransportURI because its OWN transport is in the wrong state: the
// firmware answers UPnP 501 "Action request came in wrong state" (also seen as
// UpnpRcvdContentItemInWrongState) while it still holds a ContentItem it cannot
// activate - a dead-cloud item, or the teardown of a recall that has not
// finished yet.
//
// Matched on the description, never on the code: this firmware answers 501 for
// several unrelated conditions, and the group refusal above is the other one.
//
// Both spellings count. The SOAP fault says "Action request came in wrong
// state" while the box's own gabbo frames call the same condition
// UpnpRcvdContentItemInWrongState, and an error can reach here carrying either.
func isWrongStateRejection(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "wrong state") || strings.Contains(s, "wrongstate")
}

// clearTransportForReplay forces the box's UPnP transport out of a stuck
// wrong-state: a Stop followed by an empty SetAVTransportURI so the firmware
// releases the ContentItem it keeps trying to self-activate. Best-effort, both
// calls are advisory and a wedged renderer may ACK them without acting, so
// neither error is fatal. Mirrors the hardware-recall repair in cmd/agent
// (clearTransportForRePush).
func (s *Server) clearTransportForReplay(ctx context.Context) {
	if s.renderer == nil {
		return
	}
	if err := s.renderer.Stop(ctx); err != nil {
		s.logger.Debug("wrong-state repair: transport stop returned (expected when nothing is playing)", "err", err)
	}
	if err := s.renderer.ClearURI(ctx); err != nil {
		s.logger.Debug("wrong-state repair: clear transport URI returned", "err", err)
	}
}

// playWithWrongStateRepair pushes a stream to the box and, when the box refuses
// it because its transport sits in the wrong state, empties that transport and
// pushes once more.
//
// Why this exists: the identical repair already ran for HARDWARE key presses
// (cmd/agent verifyPlayURL), but a play started from the app went straight out
// as SetAVTransportURI + Play and the raw SOAP fault was handed to the user.
// Field report 2026-08-05 (DLF Nova, v0.9.34): the first Play answered 501
// "Action request came in wrong state" and the speaker stayed silent, the
// second attempt played. That is exactly the state a Stop + ClearURI clears, so
// the user should not have to be the retry loop.
//
// One retry, not a loop: if an emptied transport still refuses, the cause is
// not the stuck ContentItem and hammering it would only delay the error the
// caller needs to show.
func (s *Server) playWithWrongStateRepair(ctx context.Context, url, title, art, mime string) error {
	return s.playTrackWithWrongStateRepair(ctx, url, title, art, mime, upnp.TrackMeta{})
}

// playTrackWithWrongStateRepair is playWithWrongStateRepair for a file whose
// length is known. A zero TrackMeta reproduces the old behaviour exactly, which
// is what every caller that has nothing to say about length passes.
//
// Both the app's station play and the radio preset recall come through here,
// so this is also where a native station the speaker is playing is stopped
// and the switch over to the stream is checked (pushOverNativeStation, #1065).
func (s *Server) playTrackWithWrongStateRepair(ctx context.Context, url, title, art, mime string, track upnp.TrackMeta) error {
	return s.pushOverNativeStation(ctx, title, func() error {
		return s.pushWithWrongStateRepair(ctx, url, title, art, mime, track)
	})
}

// pushWithWrongStateRepair is the push and the one clean-slate retry behind
// playTrackWithWrongStateRepair.
func (s *Server) pushWithWrongStateRepair(ctx context.Context, url, title, art, mime string, track upnp.TrackMeta) error {
	push := func() error {
		if mime != "" {
			return s.renderer.PlayURLTrack(ctx, url, title, art, mime, track)
		}
		return s.renderer.PlayURL(ctx, url, title, art)
	}
	err := push()
	if !isWrongStateRejection(err) {
		return err
	}
	s.logger.Warn("play: the speaker refused the stream in a wrong transport state, clearing the transport and pushing again",
		"title", title, "err", err)
	s.clearTransportForReplay(ctx)
	if err := push(); err != nil {
		return err
	}
	s.logger.Info("play: the clean-slate retry started the stream the box had just refused", "title", title)
	return nil
}

// writeGroupedPlayError answers a play request the box rejected as a group
// follower (#70) with a structured 409 instead of the raw SOAP fault, so the
// app can tell the user to drive the group's lead speaker (and offer to jump
// there) rather than showing an inscrutable UPnP error. The master hint is
// best-effort and omitted when unknown.
func (s *Server) writeGroupedPlayError(w http.ResponseWriter, err error) {
	writePlayRefusal(w, s.groupedPlayRefusal(err))
}

// groupedPlayRefusal is writeGroupedPlayError without the wire: the 409
// box-grouped refusal with the best-effort master hint.
func (s *Server) groupedPlayRefusal(err error) *playRefusal {
	resp := map[string]string{"error": "box-grouped"}
	if master := s.groupMasterHint(); master != "" {
		resp["master"] = master
	}
	s.logger.Info("play rejected: box is a grouped follower, answering 409 box-grouped",
		"master", resp["master"], "err", err)
	return &playRefusal{Status: http.StatusConflict, Error: "box-grouped", JSON: resp}
}

// groupMasterHint resolves the current zone master (deviceID, falling back to
// the master's LAN IP) from the box's own /getZone, with a short budget so a
// slow firmware cannot stall the error response. Empty when unknown.
func (s *Server) groupMasterHint() string {
	if s.boxHost == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	z, err := boxapi.New(s.boxHost).GetZone(ctx)
	if err != nil {
		return ""
	}
	if z.Master != "" {
		return z.Master
	}
	return z.SenderIP
}

// ---- Box Settings (Bose API Proxy) ----

// handleBoxSettings returns info + volume + bass + network + sources
// combined as JSON.
func (s *Server) handleBoxSettings(w http.ResponseWriter, r *http.Request) {
	if s.boxHost == "" {
		http.Error(w, "box host not configured", http.StatusServiceUnavailable)
		return
	}
	c := boxapi.New(s.boxHost)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	settings, err := c.LoadSettings(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// Has the owner moved the speaker elsewhere since STR last set its Wi-Fi?
	// Checked before the display is built, so a retired record is never shown
	// (wlansupersede.go). File reads only, plus the interfaces just fetched.
	s.reconcileWlanIntent(settings.Network.Interfaces)
	var live *wlanlive.Status
	if iface, mech := detectWlanMechanism(); mech == "wpa" {
		if st := wlanlive.Read(ctx, iface); st.Associated {
			live = &st
		}
	}
	// A coprocessor speaker shows only eth0, which is its Wi-Fi chip or a
	// cable; /netStats says which, and carries the live signal. One short read,
	// only on that shape and only when the settings are asked for.
	if coprocessorShape(settings.Network.Interfaces) {
		if d, err := s.readNetStats(ctx); err == nil {
			annotateFromNetStats(settings.Network.Interfaces, d)
		}
	}
	gabbo := ""
	if s.wifiSignalFn != nil {
		gabbo = s.wifiSignalFn()
	}
	annotateNetworkForDisplay(settings.Network.Interfaces, live, gabbo, strConfiguredSSID())
	// A console's adapter cannot switch it to the television, so the Input
	// card offers no TV button there (consoleinput.go, #2591).
	s.hideConsoleInput(&settings)
	writeJSON(w, http.StatusOK, settings)
}

// ssidAfter extracts the first ssid="..." attribute value that appears at
// or after the given anchor substring in s, or "" if none.
func ssidAfter(s, anchor string) string {
	i := strings.Index(s, anchor)
	if i < 0 {
		return ""
	}
	r := s[i:]
	j := strings.Index(r, `ssid="`)
	if j < 0 {
		return ""
	}
	r = r[j+len(`ssid="`):]
	if k := strings.IndexByte(r, '"'); k >= 0 {
		return r[:k]
	}
	return ""
}

// handleBoxName PUT sets the box name. Body {"name":"..."}.
func (s *Server) handleBoxName(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPut) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSONRequest(w, r, 1024, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		http.Error(w, "name empty", http.StatusBadRequest)
		return
	}
	// The name the speaker will actually store: "&", "<", ">" and invalid
	// UTF-8 take its UPnP renderer down on the next boot (#1582), so they are
	// replaced here (boxapi.SetName applies the same rule) and the reply
	// carries the stored form for the app to show.
	name := speakername.Sanitise(req.Name)
	if name == "" {
		http.Error(w, "name empty", http.StatusBadRequest)
		return
	}
	previous := ""
	if s.boxNameFn != nil {
		previous, _ = s.boxNameFn()
	}
	c := boxapi.New(s.boxHost)
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	if err := c.SetName(ctx, name); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// A rename used to leave no trace on either end, so a user asking why a
	// speaker carries another room's name could not be answered from a bundle.
	// The line names the caller and its client; the anonymiser hashes old and
	// new with the same salt as every other name token, so they stay
	// comparable.
	s.logger.Info("speaker name changed on request", "old", previous, "new", name,
		"from", r.RemoteAddr, "ua", r.UserAgent())
	s.NoteBoxName(name, false)
	// On /name POST Bose also resets the margeURL back to default —
	// trigger AutoPair so the pair state is immediately re-established.
	if s.autoPair != nil {
		go s.autoPair.TriggerNow(context.Background())
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "name": name})
}

// handleBoxVolume PUT sets the volume. Body {"value":N}.
func (s *Server) handleBoxVolume(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet, http.MethodPut) {
		return
	}
	c := boxapi.New(s.boxHost)
	// GET returns the current volume so home automation / a status display can
	// read the level (and do relative up/down) without parsing the heavier
	// /api/box/settings blob.
	if r.Method == http.MethodGet {
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		v, err := c.GetVolume(ctx)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		s.NoteBoxMute(v.Muted)
		writeJSON(w, http.StatusOK, map[string]any{"value": v.Actual, "target": v.Target, "muted": v.Muted})
		return
	}
	// PUT sets the absolute volume (0-100).
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	var req struct {
		Value int `json:"value"`
		// AfterUpdate: the desktop app puts back the level the speaker had
		// before an STR update restarted it (updatelevel.go).
		AfterUpdate bool `json:"afterUpdate"`
	}
	if !decodeJSONRequest(w, r, 256, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	// A slider pushed past the ceiling stops at it, and the reply says where,
	// so the app and the phone page can show the level the speaker really has.
	req.Value = s.capVolume(req.Value)
	if req.AfterUpdate {
		s.putBackUpdateLevel(ctx, w, r, req.Value)
		return
	}
	// Names the writer in the log, and tells a wake's restore who changed the
	// level meanwhile (noteClientVolumeWrite).
	s.noteClientVolumeWrite(r, req.Value)
	// A level written through STR is never a key press on the speaker: in a
	// permanent group it stays with this speaker (groupvolumefollow.go).
	s.noteOwnVolumeWrite(req.Value)
	// The slider is a person's hand all the same: right after a station
	// started it corrects that station's level (stationvolume.go).
	s.noteStationVolumeUser(r, req.Value)
	if err := s.writeOwnLevel(ctx, req.Value); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// The level asked for here is the one the speaker is meant to play at,
	// also when it was set while the speaker sleeps: it is what a later wake
	// of STR's own puts back (noteLevelWritten).
	s.noteLevelWritten(req.Value)
	s.noteSingleLevel(s.boxHost, req.Value)
	// A level set now is newer than the one an update handed over.
	s.dropUpdateLevel("a newer level was set through STR's volume API")
	writeJSON(w, http.StatusOK, map[string]int{"value": req.Value})
}

// handleBoxSource PUT switches the box to another source: AUX,
// BLUETOOTH or STANDBY. Body {"source":"AUX"}.
//
// Bose /select expects a ContentItem XML. We build it depending on the
// source. STANDBY has its own ContentItem without sourceAccount.
func (s *Server) handleBoxSource(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPut) {
		return
	}
	var req struct {
		Source        string `json:"source"`
		SourceAccount string `json:"sourceAccount"`
	}
	if !decodeJSONRequest(w, r, 256, &req) {
		return
	}
	src := strings.ToUpper(strings.TrimSpace(req.Source))
	if src == "" {
		http.Error(w, "source missing", http.StatusBadRequest)
		return
	}
	// The listener picked a source (or the power-off below): a later Stop
	// has no console input to hand back (consoleinput.go).
	s.consoleIn.forget()

	// Special case STANDBY: no ContentItem source at Bose, boxStandby is the
	// real power-off.
	if src == "STANDBY" {
		if msg := s.boxStandby(r, "source"); msg != "" {
			http.Error(w, msg, http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"source": "STANDBY"})
		return
	}

	body, ok := s.contentItemForSource(r.Context(), src, req.SourceAccount)
	if !ok {
		http.Error(w, "unsupported source: "+src, http.StatusBadRequest)
		return
	}
	// The listener leaves STR's stream for an input: that is a deliberate
	// stop, so the re-push watchdog must not read the dropped stream as one
	// to bring back. Without it a CineMate's TV press had the radio back two
	// seconds later ("re-push: box dropped the stream while idle, resuming",
	// #2591).
	s.NoteUserStop()
	status, respBody, err := s.selectSource(r.Context(), body)
	if err != nil {
		http.Error(w, "box unreachable: "+err.Error(), http.StatusBadGateway)
		return
	}
	if status >= 400 {
		// A speaker that lacks the requested hardware source (e.g. the
		// ST20 variants without Bluetooth) rejects /select with a 1005
		// UNKNOWN_SOURCE_ERROR. Surface that as a machine-readable reason
		// so the client can show a friendly localized message instead of
		// the raw Bose error XML.
		if strings.Contains(string(respBody), "UNKNOWN_SOURCE_ERROR") {
			// A CineMate's adapter leaves its TV input out of /sources and
			// refuses it the same way; the remote's AUX key is how the
			// listener gets there by hand (consoleinput.go). Only a LOCAL
			// that stays counts: on a CineMate 120 the key gave 16 ms to 2 s
			// of LOCAL and then INVALID_SOURCE, the console never followed
			// (#2591), and answering 200 for that told the listener it had.
			if src == "LOCAL" && s.consoleInputKey(r.Context(), "AUX_INPUT") == nil {
				if s.localHolds(r.Context()) {
					s.logger.Info("input: the speaker refused LOCAL through /select, the AUX key got it there")
					s.standbyStop.forgetSwitchOff()
					s.stopQueueIfActive("the speaker was switched to " + src)
					writeJSON(w, http.StatusOK, map[string]string{"source": src, "via": "key"})
					return
				}
				s.noteConsoleTVUnreachable("input")
				writeJSON(w, http.StatusConflict, map[string]string{
					"error":  "console_input_unreachable",
					"source": src,
				})
				return
			}
			writeJSON(w, http.StatusConflict, map[string]string{
				"error":  "source_unavailable",
				"source": src,
			})
			return
		}
		http.Error(w, "box error: "+string(respBody), http.StatusBadGateway)
		return
	}
	s.standbyStop.forgetSwitchOff()
	// The input replaces a running library queue (#1366): left active, its
	// watcher pushed the next track over AUX or Bluetooth.
	s.stopQueueIfActive("the speaker was switched to " + src)
	// The bus reports a switch the remote makes the same way. This line tells
	// the two apart, and which socket of a soundbar was asked for (#3004).
	args := []any{"source", src}
	if src == "PRODUCT" {
		// The account sent, which is the speaker's own: the request may leave
		// it out (contentItemForSource).
		var sent struct {
			Account string `xml:"sourceAccount,attr"`
		}
		_ = xml.Unmarshal([]byte(body), &sent)
		args = append(args, "account", sent.Account)
	}
	s.logger.Info("input: selected on a request to STR (app, phone page or another client)", args...)
	writeJSON(w, http.StatusOK, map[string]string{"source": src})
}

// selectSource is the Input switch's /select: the status and body of the
// speaker's answer.
func (s *Server) selectSource(ctx context.Context, body string) (int, []byte, error) {
	if s.sourceSelectFn != nil {
		return s.sourceSelectFn(ctx, body)
	}
	client := &http.Client{Timeout: 6 * time.Second}
	url := fmt.Sprintf("http://%s:8090/select", s.boxHost)
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	httpReq.Header.Set("Content-Type", "text/xml")
	httpReq.Header.Set("User-Agent", "STR/1.0")
	resp, err := client.Do(httpReq)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return resp.StatusCode, respBody, nil
}

// loadBoxSettings reads the speaker's settings (info and sources).
func (s *Server) loadBoxSettings(ctx context.Context) (boxapi.Settings, error) {
	if s.boxSettingsFn != nil {
		return s.boxSettingsFn(ctx)
	}
	return boxapi.New(s.boxHost).LoadSettings(ctx)
}

// handleBoxPower is the mobile remote's single on/off control. Body {"on":bool}.
//
// "off" puts the box into Bose standby (GET /standby) - the real power-off. Users
// reported that Stop only pauses the stream and the speaker stays on (the box has
// no concept of "off" for a stream, Stop just halts the transport); standby is
// what actually switches it off, so the remote needs its own power control.
//
// "on" wakes the box from standby and brings the last station back, the same
// power-on resume a hardware power press gives. Because this is an explicit user
// press, it skips the ResumeLastPlay self-wake/zone guards and pushes the last
// stream directly; if nothing is remembered the bare wake still powers the box up.
func (s *Server) handleBoxPower(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		On bool `json:"on"`
	}
	if !decodeJSONRequest(w, r, 256, &req) {
		return
	}
	if !req.On {
		// Switched off: a Stop later has no console input to hand back.
		// The power button itself stays a plain standby (consoleinput.go).
		s.consoleIn.forget()
	}
	if s.boxHost == "" {
		http.Error(w, "box host not configured", http.StatusServiceUnavailable)
		return
	}
	if !req.On {
		if msg := s.boxStandby(r, "power"); msg != "" {
			http.Error(w, msg, http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"on": false})
		return
	}
	if s.renderer == nil {
		http.Error(w, "renderer not configured", http.StatusServiceUnavailable)
		return
	}
	// Power on: explicit user "play it again", so clear any deliberate-stop intent
	// (and anchor the standby-flip discriminator, #419), wake the box, then
	// re-push the last station from under the lock.
	s.NoteUserPlay()
	// Anchors the stand-down below: a key press or another play that arrives
	// while the speaker wakes is newer than this power-on (#2550).
	started := time.Now()
	var boxURL, title, art, mime string
	// folder is the music folder the power-off ended, when the last station is
	// still its track: it plays on from there instead of that one track
	// (#1765). Taken before the re-push mark below changes the record's time.
	var folder *queueResume
	if lp, _, ok := s.play.rearmForResume(0); ok {
		boxURL, title, art, mime = lp.boxURL, lp.title, lp.art, lp.mime
		folder = s.takeQueueResume(lp.boxURL, lp.ts)
	}
	// This push is an explicit "play it again", so it counts as STR's play
	// from the moment it starts, not only once it has landed. A group key on a
	// sleeping speaker forms the group (which opens the group-wake episode) and
	// then calls this endpoint; the late group-wake check fires four seconds
	// after the form and took a push that was still waking the box or talking
	// to :8091 for the firmware's own power-on resume, and stopped it.
	undo := func() {}
	if boxURL != "" {
		undo = s.play.noteRepushed(boxURL)
	}
	s.ensureBoxReady(r.Context())
	// The wake takes seconds, and the user may press a key in the meantime
	// (the app's power button and then key 3, #2550). That press pushes its
	// own stream while this one is still waiting; pushing the last station
	// after it put the speaker back on key 1 while key 3's playlist played
	// under key 1's name. So the push runs under the box command lock, the
	// one every recall holds while it pushes, and only when nothing newer
	// came in since the power-on was asked for.
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if why := s.powerOnResumeStandDown(started, boxURL); why != "" {
		undo()
		s.logger.Info("power on: a newer play took over while the speaker woke, not bringing the last station back",
			"reason", why, "title", title)
		writeJSON(w, http.StatusOK, map[string]bool{"on": true})
		return
	}
	if folder != nil {
		// Detached like every queue start (#252): the folder's first push must
		// reach the speaker also when the caller gave up waiting.
		playCtx, playCancel := context.WithTimeout(context.WithoutCancel(r.Context()), playDetachTimeout)
		err := s.resumeQueueLocked(playCtx, "power on", folder)
		playCancel()
		if err == nil {
			s.logger.Info("power on: continued the folder the speaker was playing", "url", boxURL, "title", title)
			writeJSON(w, http.StatusOK, map[string]bool{"on": true})
			return
		}
		s.logger.Warn("power on: the folder could not be started again, playing its last track alone", "err", err)
	}
	if boxURL != "" {
		if err := s.renderer.PlayURLMime(r.Context(), boxURL, title, art, mime); err != nil {
			s.logger.Warn("power on: resume of last station failed", "err", err)
			undo()
		} else {
			// Mark again: the firmware's own resume during the wake may have
			// replaced the record with a fromBox copy of the same stream.
			s.play.noteRepushed(boxURL)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"on": true})
}

// powerOnResumeStandDown reports why the power-on endpoint must not push the
// last station it read before the wake (empty: push it). started is the
// moment the power-on was asked for, boxURL the station it means to bring
// back ("" when there is none, which pushes nothing anyway).
//
// Newer than the power-on, and so the speaker's to keep:
//   - a play asked for from outside the speaker: a key in the app, the phone
//     page or Home Assistant, a station, Spotify, a folder, an alarm
//     (stamped before it waits for the command lock, so a press still
//     pushing counts as much as one that is done),
//   - a play on record for another stream, a hardware key for example.
//
// Not newer: the firmware's own resume of a station during the wake. It
// arrives as a preset frame, the same frame a key on the speaker sends, and
// that frame calls NoteUserPlay; asked through userPlayedAfter, a plain
// power-on with no key pressed stood down and left the speaker to whatever
// the firmware resumed (field test, Portable, 2026-12-15). Its record is
// marked fromBox, so the URL check passes it too. Nor STR's own recoveries
// that recall a key through playSlot: they stamp no requested play.
func (s *Server) powerOnResumeStandDown(started time.Time, boxURL string) string {
	if boxURL == "" {
		return ""
	}
	if s.requestedPlaySince(started) {
		return "another play was asked for while the speaker woke"
	}
	if cur, ok := s.play.snapshot(); ok && cur.boxURL != boxURL && !cur.fromBox {
		return "another stream was started while the speaker woke"
	}
	return ""
}

// handleBoxBass PUT sets the bass value. Body {"value":N}. The answer carries
// the level that was sent, which a speaker with a step may have rounded.
func (s *Server) handleBoxBass(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPut) {
		return
	}
	var req struct {
		Value int `json:"value"`
	}
	if !decodeJSONRequest(w, r, 256, &req) {
		return
	}
	c := levelsClient(s.boxHost)
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	sent, err := c.SetBass(ctx, req.Value)
	s.noteBassWrite(req.Value, sent, err)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"value": sent})
}

// handleBoxReboot restarts the box via shell `reboot`. Used so that
// conf files from the stick (wlan / region / name) are applied on the
// run.sh boot path — this avoids a permanently running USB watcher
// polling loop.
func (s *Server) handleBoxReboot(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "reboot only allowed from LAN")
		return
	}
	s.logger.Info("Box reboot requested by user")
	writeJSON(w, http.StatusOK, map[string]string{"status": "rebooting"})
	// Execute 1s later so our HTTP response still gets out.
	go func() {
		time.Sleep(1 * time.Second)
		_ = exec.Command("reboot").Run()
	}()
}

// airplayOptGlob is where handleBoxAirplayOpt looks for the file, a var so
// the tests can move it.
var airplayOptGlob = airplayConfigGlob

// handleBoxAirplayOpt reads or sets the "AirPlay optimization" setting,
// which is the iOS app's advanced toggle stored as the
// BCOResetTimerEnabled attribute on the <AirplayConfiguration> root in
// /mnt/nv/BoseApp-Persistence/<N>/AirplayConfiguration.xml (a BCO
// coprocessor keepalive). It exists only on BCO speakers (Portable,
// ST20-spotty); on other models the file is absent and GET reports
// supported=false. The value is read by BoseApp at boot, so a POST
// rewrites the attribute and reboots, exactly like the iOS app.
//
// Not by software where the restart plan says ST Reborn alone (boxrestart.go):
// a soft reboot can leave such a speaker dark for hours, and every speaker
// with this file is a coprocessor Wi-Fi chassis. There the POST saves the
// value and answers "unplug" (with battery), and the app asks the owner to
// unplug the speaker (a Portable: charger, hold AUX). Jens, 2026-12-10.
func (s *Server) handleBoxAirplayOpt(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	var path string
	if m, _ := filepath.Glob(airplayOptGlob); len(m) > 0 {
		path = m[0]
	}
	switch r.Method {
	case http.MethodGet:
		if path == "" {
			writeJSON(w, http.StatusOK, map[string]any{"supported": false})
			return
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"supported": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"supported": true,
			"enabled":   strings.Contains(string(raw), `BCOResetTimerEnabled="true"`),
		})
	case http.MethodPost:
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if !decodeJSONRequest(w, r, 4096, &body) {
			return
		}
		if path == "" {
			http.Error(w, "no AirplayConfiguration.xml (not a BCO speaker)", http.StatusBadRequest)
			return
		}
		val := "false"
		if body.Enabled {
			val = "true"
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			http.Error(w, "read: "+err.Error(), http.StatusInternalServerError)
			return
		}
		out := string(raw)
		switch {
		case strings.Contains(out, `BCOResetTimerEnabled="true"`):
			out = strings.ReplaceAll(out, `BCOResetTimerEnabled="true"`, `BCOResetTimerEnabled="`+val+`"`)
		case strings.Contains(out, `BCOResetTimerEnabled="false"`):
			out = strings.ReplaceAll(out, `BCOResetTimerEnabled="false"`, `BCOResetTimerEnabled="`+val+`"`)
		default:
			// Attribute absent (older file): add it to the root element.
			out = strings.Replace(out, "<AirplayConfiguration ", `<AirplayConfiguration BCOResetTimerEnabled="`+val+`" `, 1)
		}
		// writeFileAtomic, never writeFlagFile: a trailing newline must not be
		// appended to the XML BoseApp parses at boot.
		if err := writeFileAtomic(path, []byte(out)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = exec.Command("sync").Run()
		if plan := s.restartPlan(r.Context()); plan.Mode == restartModeAgent {
			s.logger.Info("airplay-opt set; no restart from here (a software reboot can leave this chassis dark), the owner is asked to unplug the speaker to apply it",
				"enabled", body.Enabled, "why", plan.Reason)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": body.Enabled, "rebooting": false, "unplug": true, "battery": plan.Battery})
			return
		}
		s.logger.Info("airplay-opt set, rebooting to apply", "enabled", body.Enabled)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": body.Enabled, "rebooting": true})
		// BoseApp reads BCOResetTimerEnabled at boot, so reboot to apply
		// (the iOS app does the same). Delay so the response flushes.
		reboot := s.otaFx().reboot
		go func() {
			time.Sleep(1500 * time.Millisecond)
			_ = reboot()
		}()
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleResumeOnPowerOn reads or sets the per-box "resume the last station when
// the speaker is switched on" preference (default ON). Stored as a plain flag
// file on NAND ("1" / "0"), like region.txt, so it survives reboots. GET returns
// {supported, enabled}; POST {enabled} persists it. This is the opt-out for the
// power-on resume: a real power press brings back the last stream unless the user
// turns it off here.
func (s *Server) handleResumeOnPowerOn(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"supported": true, "enabled": s.resumeOnPowerOnEnabled()})
	case http.MethodPost:
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if !decodeJSONRequest(w, r, 4096, &body) {
			return
		}
		path := s.resumeOnPowerOnPath
		if path == "" {
			path = defaultResumeOnPowerOnPath
		}
		val := "1"
		if !body.Enabled {
			val = "0"
		}
		if err := persistFlagFile(path, val); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = exec.Command("sync").Run()
		s.logger.Info("resume-on-power-on set", "enabled", body.Enabled)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": body.Enabled})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// displayTrackActiveNow reports whether the track-title setting can do anything
// on this speaker at this moment, and if not, why.
//
// While a speaker is a FOLLOWER in a group the firmware refuses every display
// write with UPnP 501 "Can't control member of group", so the stored setting is
// real but dormant, and only the group master's setting has any effect. The app
// used to report plain success either way, which told a reporter his change had
// taken when it could not (2026-09-29).
//
// An unreadable zone counts as active: the setting usually IS live, and claiming
// otherwise on a failed read would be a new kind of wrong answer.
func (s *Server) displayTrackActiveNow(ctx context.Context) (active bool, why string) {
	if s.boxHost == "" {
		return true, ""
	}
	c := boxapi.New(s.boxHost)
	zctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	z, err := c.GetZone(zctx)
	if err != nil {
		return true, ""
	}
	follower, known := zoneRoleFromMaster(z.Master, s.localDeviceID(zctx, c, ""))
	if !known || !follower {
		return true, ""
	}
	return false, "follower-in-group"
}

// handleDisplayTrack reads or sets the per-box "show the live radio track on the
// speaker's display" opt-in (default OFF). Stored as a plain NAND flag file
// ("1"/"0"). GET returns {supported, enabled, mode, brief, activeNow, onPanel};
// POST {enabled, mode, brief} persists what it carries (an absent enabled or
// brief keeps the stored one, so the brief choice can be sent alone). brief
// shows the track on the panel only for a few seconds after each change
// (#2230). On a speaker whose panel STR draws on (onPanel)
// the track is drawn there without touching the stream; elsewhere STR re-pushes
// the now-playing metadata on each ICY title change, which briefly re-buffers
// the box, so it is the user's explicit choice.
func (s *Server) handleDisplayTrack(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	switch r.Method {
	case http.MethodGet:
		active, why := s.displayTrackActiveNow(r.Context())
		enabled := s.displayTrackEnabled()
		writeJSON(w, http.StatusOK, map[string]any{
			// false where there is no display to show a title on: a Wave,
			// whose segment display shows neither STR's panel nor a title
			// (#1305), and a speaker without any display, an ST10, where the
			// setting could only cost audio gaps. One that was switched on
			// there stays offered so it can be switched off again.
			"supported": s.speakerHasDisplay() || (enabled && !s.segmentDisplayOnly()),
			"enabled":   enabled,
			"mode":      s.displayTrackMode(),
			// brief: the track shows only for a few seconds after each
			// change of song or station, then goes off (#2230). Acts only
			// where STR draws on the panel (onPanel).
			"brief": s.displayTrackBrief(),
			"cover": s.displayCoverLayout(),
			// activeNow says whether the setting can do anything on THIS speaker
			// right now. A follower in a group refuses every display write, so
			// the stored choice is real but dormant and only the master's
			// setting drives the group.
			"activeNow":   active,
			"inactiveWhy": why,
			// onPanel: STR draws the track on the speaker's panel itself, so
			// the music never re-buffers and the app needs no warning about
			// audio gaps. False (or absent, older agents) means the re-send
			// path with its one-second gap at each change.
			"onPanel": s.trackOnPanel(),
		})
	case http.MethodPost:
		var body struct {
			Enabled *bool  `json:"enabled"`
			Mode    string `json:"mode"`
			Brief   *bool  `json:"brief"`
			Cover   string `json:"cover"`
		}
		if !decodeJSONRequest(w, r, 4096, &body) {
			return
		}
		path := s.displayTrackPath
		if path == "" {
			path = defaultDisplayTrackPath
		}
		if body.Enabled != nil {
			if err := persistFlagFile(path, boolFlag(*body.Enabled)); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if body.Brief != nil {
			if err := persistFlagFile(briefPathFor(path), boolFlag(*body.Brief)); err != nil {
				http.Error(w, "brief: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
		// Persist the display mode too, when a valid one is supplied.
		mode := strings.ToLower(strings.TrimSpace(body.Mode))
		if mode == "title" || mode == "artist" || mode == "both" {
			if err := writeFlagFile(modePathFor(path), mode); err != nil {
				http.Error(w, "mode: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
		cover := strings.ToLower(strings.TrimSpace(body.Cover))
		if cover == "art" || cover == "text" {
			if err := s.persistCoverLayout(cover); err != nil {
				http.Error(w, "cover: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
		_ = exec.Command("sync").Run()
		enabled := s.displayTrackEnabled()
		s.logger.Info("display-track set", "enabled", enabled, "mode", s.displayTrackMode(), "brief", s.displayTrackBrief(), "cover", s.displayCoverLayout())
		// Update the speaker display right away instead of waiting for the next
		// song: enable / mode change shows the current title; disable reverts to
		// the box's default screen. Async so the POST returns before the box I/O.
		// On a panel STR draws on itself that is the panel and nothing else;
		// elsewhere the stream is re-sent with the new text.
		switch onPanel := s.trackOnPanel(); {
		case onPanel:
			// a change shows the song once, also in the brief choice
			s.restartBriefTrack()
			s.applyPanelSetting()
		case body.Enabled == nil:
			// the brief choice alone: nothing for the re-send path to do
		case enabled:
			go s.pushDisplayNow()
		default:
			go s.pushDisplayDefault()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": enabled, "mode": s.displayTrackMode(), "brief": s.displayTrackBrief(), "cover": s.displayCoverLayout()})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// boxStandby puts the box into Bose standby, the real power-off. /key POWER
// only triggers the LED animation, /standby is the real endpoint, and Bose
// expects **GET**, not POST (POST returns 400). Unlike Stop/Pause, which only
// halt the transport, this actually switches the speaker off.
//
// An app-initiated standby is a deliberate stop: the latch is armed BEFORE
// the call so the UPNP->STANDBY flip it causes is not classified as a
// spontaneous firmware drop and auto-resumed (#419).
//
// route names the endpoint that asked ("power" for /api/box/power, "source"
// for /api/box/source STANDBY), and the line carries who sent it: a group that
// came apart because its main speaker was switched off left no trace of which
// app or remote did it (#1659), and the desktop app, the phone remote and a
// third-party remote or home automation all reach this same handler.
//
// Returns "" on success, else the message for the handler's 502.
func (s *Server) boxStandby(r *http.Request, route string) string {
	// Always logged: a standby the app or the phone asked for must be told apart
	// from one the firmware took on its own (#1190), and nothing else on this
	// path logs when the Spotify engine is idle.
	from, ua := "", ""
	if r != nil {
		from, ua = r.RemoteAddr, r.UserAgent()
		if host, _, err := net.SplitHostPort(from); err == nil {
			from = host
		}
		if len(ua) > 120 {
			ua = ua[:120]
		}
	}
	s.logger.Info("standby requested by the app or phone", "route", route, "remote", from, "userAgent", ua)
	s.NoteUserStop()
	undo := s.standbyStop.noteSwitchedOff(time.Now())
	s.tellSpotifyUserStopped("standby")
	client := &http.Client{Timeout: 6 * time.Second, Transport: s.standbyTransport}
	resp, err := client.Get(fmt.Sprintf("http://%s:8090/standby", s.boxHost))
	if err != nil {
		undo()
		return "box unreachable: " + err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		undo()
		return "box error: " + string(respBody)
	}
	s.dropDeferredResume("switched off from the app or phone")
	return ""
}

// decodeOptionalJSONRequest is decodeJSONRequest for endpoints whose body may
// be left out on purpose (a bare POST means "the defaults"): an empty or
// whitespace-only body leaves v untouched and returns true, while malformed
// JSON still answers 400. Settings endpoints whose body is never optional use
// decodeJSONRequest, where an empty body is a 400 too: a toggle silently
// decoding to false and switching the setting off is exactly the bug.
func decodeOptionalJSONRequest[T any](w http.ResponseWriter, r *http.Request, maxBytes int64, v *T) bool {
	if r.Body == nil {
		return true
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes)).Decode(v)
	if err == nil || errors.Is(err, io.EOF) {
		return true
	}
	http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
	return false
}

// writeFileAtomic writes data to path durably (temp file, fsync, rename, see
// atomicfile), so neither a crash mid-write nor a power cut right after it
// leaves a torn or empty file. Not every caller followed up with a sync (the
// play mode never did), so the durability lives here and not with the callers.
func writeFileAtomic(path string, data []byte) error {
	return atomicfile.WriteFile(path, data, 0o644)
}

// readBoolFlag reads a one-line NAND flag file as a switch. A missing or
// unreadable file is def. Otherwise "1", "true", "on" and "yes" (any case,
// surrounding whitespace ignored) are true, "0", "false", "off" and "no" are
// false, and anything else (an empty or damaged file) is def again: garbage is
// not an instruction, for a default-on switch as much as for a default-off one.
func readBoolFlag(path string, def bool) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(string(b))) {
	case "1", "true", "on", "yes":
		return true
	case "0", "false", "off", "no":
		return false
	}
	return def
}

// boolFlag is the flag file text for on.
func boolFlag(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// writeFlagFile atomically writes a one-line value to a NAND flag file.
func writeFlagFile(path, val string) error {
	return writeFileAtomic(path, []byte(val+"\n"))
}

// persistFlagFile is writeFlagFile plus creating the directory, for handlers
// that may run before the flag's directory exists. The caller keeps the single
// trailing sync (a handler writing two flag files syncs ONCE, after both).
func persistFlagFile(path, val string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	return writeFlagFile(path, val)
}

// contentItemForSource builds the /select ContentItem for a source the user
// picked, and reports false for anything this speaker does not actually offer.
//
// It used to be a switch over AUX, LOCAL and BLUETOOTH, which is every input a
// speaker has and no input a soundbar has. A CineMate 130 owner (2026-08-08)
// has TV, CBL-Sat, BD-DVD, Game and Aux on the back of his box and could reach
// none of them from STR: once he switched to radio he had to get up and use the
// infrared remote to get his television sound back. The SoundTouch 300 has the
// same shape of inputs.
//
// The names cannot be hardcoded, and that is the whole lesson of the source
// handling elsewhere in this codebase: a CineMate calls its analogue input
// LOCAL where a SoundTouch 10 says AUX, an SA-5 answers AUX with sourceAccount
// AUX1 to AUX3, and a soundbar's HDMI inputs arrive as PRODUCT with the socket
// in sourceAccount. So the box's own /sources list decides.
//
// Validating against that list is also what makes this safe to accept from a
// client at all: source and sourceAccount end up inside an XML attribute, and
// echoing an arbitrary string there would let a caller write the ContentItem.
// Only values the speaker itself reported are ever used, and they are taken
// from the speaker's copy rather than from the request.
func (s *Server) contentItemForSource(ctx context.Context, src, account string) (string, bool) {
	item := func(source, acct string) string {
		if acct == "" {
			// No sourceAccount at all, which is how a CineMate describes its
			// own analogue input and the reason the AUX form cannot simply be
			// reused for it (#491).
			return `<ContentItem source="` + xmlAttr(source) + `"></ContentItem>`
		}
		return `<ContentItem source="` + xmlAttr(source) + `" sourceAccount="` + xmlAttr(acct) + `"></ContentItem>`
	}

	sctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if settings, err := s.loadBoxSettings(sctx); err == nil && len(settings.Sources) > 0 {
		for _, have := range settings.Sources {
			if !strings.EqualFold(have.Source, src) {
				continue
			}
			// An empty account in the request matches the box's entry for this
			// source, whatever it is: the phone sends what it was given, and a
			// source with exactly one account needs no disambiguation.
			if account != "" && !strings.EqualFold(have.SourceAccount, account) {
				continue
			}
			return item(have.Source, have.SourceAccount), true
		}
		// The TV input a CineMate plays but leaves out of the list is still
		// tried, so the listener hears whether the console followed: its
		// name is fixed, not the client's (consoleinput.go).
		if strings.EqualFold(src, "LOCAL") && s.acceptsConsoleInput(&settings) {
			return item("LOCAL", ""), true
		}
		// The box answered with a list and this source was not in it.
		return "", false
	}

	// The box's list could not be read. Fall back to the three forms that were
	// hardcoded before, so a speaker that is slow to answer /sources keeps the
	// inputs it has always had rather than losing them to a timeout.
	switch strings.ToUpper(src) {
	case "AUX":
		return `<ContentItem source="AUX" sourceAccount="AUX"></ContentItem>`, true
	case "LOCAL":
		return `<ContentItem source="LOCAL"></ContentItem>`, true
	case "BLUETOOTH", "BT":
		return `<ContentItem source="BLUETOOTH" sourceAccount=""></ContentItem>`, true
	}
	return "", false
}

// xmlAttr escapes a value for use inside a double-quoted XML attribute.
func xmlAttr(v string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(v))
	return strings.ReplaceAll(b.String(), `"`, "&#34;")
}

// handleBoxLanguage answers the speaker's display language, so the phone
// remote can follow it instead of the browser's.
//
// GET /api/box/language -> {"sysLanguage": 2}
func (s *Server) handleBoxLanguage(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	if s.boxHost == "" {
		http.Error(w, "box host not configured", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	n, err := boxapi.New(s.boxHost).GetSysLanguage(ctx)
	if err != nil {
		// Not an error worth showing: the page simply keeps the browser's
		// language, which is what it did before this existed.
		s.logger.Debug("box language not readable", "err", err)
		writeJSON(w, http.StatusOK, map[string]any{"sysLanguage": 0})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sysLanguage": n})
}
