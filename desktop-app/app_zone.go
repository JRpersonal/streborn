package main

// This file was split out of app.go (wave-1 move-only refactor):
// multiroom zones, stereo pairs, and cross-box Spotify login sync.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ---- Multiroom zone (#70, BETA) ----

// ZoneMember is a speaker in a multiroom zone: its stable deviceID and LAN IP.
type ZoneMember struct {
	DeviceID string `json:"deviceID"`
	IP       string `json:"ip"`
}

// ZoneSpec is the form-a-zone request the desktop sends to the master's agent.
type ZoneSpec struct {
	Master ZoneMember   `json:"master"`
	Slaves []ZoneMember `json:"slaves"`
	Name   string       `json:"name"`
	Stereo bool         `json:"stereo"`
	// Mode is "native" (firmware sync) or "mirror" (each speaker pulls the same
	// stream). Empty defaults to native on the agent.
	Mode string `json:"mode"`
	// Permanent opts the group into the play-triggered re-form with member
	// wake (#70): when the master starts music, the group comes along.
	Permanent bool `json:"permanent"`
	// DefineOnly persists a permanent group as a TEMPLATE without forming the
	// live firmware zone: no wake, no /setZone, no stream re-push. It exists
	// because forming a group has to wake the master, and a woken master resumes
	// its last source, so "create a permanent group" used to start playback in
	// every room the moment it was created (2026-08-31). A permanent group forms
	// itself on the next play (formDefaultGroupOnPlay), so defining it should be
	// silent. Only meaningful together with Permanent.
	DefineOnly bool `json:"defineOnly"`
}

// GetZoneState reads the live multiroom zone the speaker reports
// (GET /api/box/zone) -> {master, senderIP, members[]}. Self-heals across
// :8888/:17008 like the other box calls.
func (a *App) GetZoneState(host string, port int) (map[string]any, error) {
	// 10 s, not the shared 6 s: agents up to v0.9.49 chained the firmware's
	// /getGroup — which HANGS on scm/BCO chassis — into this read, so their
	// answer arrives after ~6.0-6.1 s and the shared client always gave up a
	// hair first. Net effect: no non-ST10 speaker ever delivered a live zone
	// to the app and the group screens ran on optimistic data alone (the
	// two-screens-disagree family, 2026-08-18). Newer agents answer in ~2 s
	// worst case; the headroom keeps the poll working against older ones.
	resp, err := a.boxDoTimeout(host, port, http.MethodGet, "/api/box/zone", "", "", 10*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readHTTPError(resp)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// memberReadiness is the result of the pre-form readiness gate: which members
// answered their STR agent (reachable + /api/agent/version) within the budget,
// and which were still mid-restart and not safe to enroll. NotReady carries the
// LAN IPs so the UI can name the speaker that is still starting (#70: a member
// that had only been up ~57s after an OTA was enrolled into a zone it then never
// joined, leaving a silently-incomplete group).
type memberReadiness struct {
	Ready    []string
	NotReady []string
}

// strInSlice reports whether v is in s.
func strInSlice(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// ensureZoneMembersReady probes the master and every slave IP for a live STR
// agent before a zone is formed. It reuses probeSTRWithRetry, the same probe
// discovery uses, so a box that is briefly busy right after an OTA reboot gets a
// few attempts to answer (a member that has only been up ~57s, its agent still
// starting). A member that answers is "ready"; one that never does is reported
// rather than enrolled, so the caller can form the group with only the ready
// members and tell the user which speaker is still starting. Empty IPs are
// skipped (cannot be probed) and left for the caller to pass through.
func (a *App) ensureZoneMembersReady(ips []string) memberReadiness {
	// Probe every member AT THE SAME TIME. Each still gets its own 8 s budget,
	// but the gate now costs one member's time instead of the sum of all of
	// them.
	//
	// The old loop was sequential, on the assumption that a ready speaker
	// answers in well under a second. That holds for a speaker that is already
	// awake, and not for one that just came out of standby, which is the
	// NORMAL case here because the group form wakes them first. Measured with
	// five speakers on 2026-08-16: 13.5 seconds of probing between the last
	// speaker waking and the group forming, while the forming itself took 1.1.
	type result struct {
		ip string
		ok bool
	}
	out := make([]result, len(ips))
	var wg sync.WaitGroup
	for i, ip := range ips {
		if ip == "" {
			continue
		}
		wg.Add(1)
		go func(i int, ip string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(a.appCtx(), 8*time.Second)
			defer cancel()
			_, ok := probeSTRWithRetry(ctx, ip, 3)
			out[i] = result{ip: ip, ok: ok}
		}(i, ip)
	}
	wg.Wait()
	// Collected in the caller's order, so the log and the reported lists do not
	// depend on which speaker happened to answer first.
	var res memberReadiness
	for _, r := range out {
		if r.ip == "" {
			continue
		}
		if r.ok {
			res.Ready = append(res.Ready, r.ip)
		} else {
			a.logger.Warn("zone: member not STR-ready, will not enroll it (mid-restart?)", "ip", r.ip)
			res.NotReady = append(res.NotReady, r.ip)
		}
	}
	return res
}

// stereoPairDoc is the stereo pair an agent reports on its zone GET (the
// firmware /getGroup it carries as `stereo`): the pair master's deviceID and
// both halves with their addresses.
type stereoPairDoc struct {
	MasterDeviceID string `json:"masterDeviceID"`
	Members        []struct {
		DeviceID string `json:"deviceID"`
		IP       string `json:"ip"`
		Role     string `json:"role"`
	} `json:"members"`
}

// pairMaster returns the member the pair is addressed by in a group: the
// half named as masterDeviceID, else the LEFT half (the master by Bose
// convention). ok is false when neither carries an address.
func (p *stereoPairDoc) pairMaster() (ZoneMember, bool) {
	if p == nil {
		return ZoneMember{}, false
	}
	for _, m := range p.Members {
		if m.IP != "" && m.DeviceID != "" && strings.EqualFold(m.DeviceID, p.MasterDeviceID) {
			return ZoneMember{DeviceID: m.DeviceID, IP: m.IP}, true
		}
	}
	for _, m := range p.Members {
		if m.IP != "" && strings.EqualFold(m.Role, "LEFT") {
			return ZoneMember{DeviceID: m.DeviceID, IP: m.IP}, true
		}
	}
	return ZoneMember{}, false
}

// boxStereoPair returns the live stereo pair the agent at host reports for
// its box, or nil. Best-effort: an unreachable or old agent answers nil, so
// the guard can never block a fleet it cannot assess.
func (a *App) boxStereoPair(host string, port int) *stereoPairDoc {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/box/zone", "", "")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var out struct {
		Stereo json.RawMessage `json:"stereo"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&out) != nil {
		return nil
	}
	raw := strings.TrimSpace(string(out.Stereo))
	if raw == "" || raw == "null" {
		return nil
	}
	var doc stereoPairDoc
	if json.Unmarshal(out.Stereo, &doc) != nil {
		// A stereo field that is not the document (a very old agent): still a
		// pair, just one that cannot be addressed by its master.
		return &stereoPairDoc{}
	}
	return &doc
}

// boxInStereoPair reports whether the agent at host reports a live stereo
// pair for its box.
func (a *App) boxInStereoPair(host string, port int) bool {
	return a.boxStereoPair(host, port) != nil
}

// pairUnitSlaves maps the requested group members onto what the leader's
// zone call can take, the way the Bose app forms the same group: a stereo
// pair joins as ONE member, named by its pair master. A pair's other half
// asked for on its own means the pair, so it is replaced by the pair master
// (enrolled on its own it served two masters and played out of step with
// its pair, #792); every speaker appears once. pairOf answers the pair a
// member's agent reports, or nil. mapped lists the halves that were
// replaced; unaddressable lists pair halves whose pair names no master that
// could be addressed, which are left out.
func pairUnitSlaves(slaves []ZoneMember, pairOf func(ip string) *stereoPairDoc) (out []ZoneMember, mapped, unaddressable []string) {
	same := func(x, y ZoneMember) bool {
		return (x.IP != "" && x.IP == y.IP) || (x.DeviceID != "" && strings.EqualFold(x.DeviceID, y.DeviceID))
	}
	out = make([]ZoneMember, 0, len(slaves))
	for _, sl := range slaves {
		unit := sl
		if sl.IP != "" {
			if p := pairOf(sl.IP); p != nil {
				pm, ok := p.pairMaster()
				switch {
				case !ok:
					unaddressable = append(unaddressable, sl.IP)
					continue
				case !same(pm, sl):
					mapped = append(mapped, sl.IP)
					unit = pm
				}
			}
		}
		dup := false
		for _, o := range out {
			if same(o, unit) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, unit)
		}
	}
	return out, mapped, unaddressable
}

// FormZone forms (or replaces) a multiroom zone with masterHost as the master and
// the given slaves (#70 beta). POSTed to the master's agent, which drives the
// native Bose /setZone and persists it so the zone auto-reforms after a reboot.
func (a *App) FormZone(masterHost string, masterPort int, spec ZoneSpec) (result map[string]any, err error) {
	// Log every attempt + outcome here on the app side: the agent logs the
	// firmware /setZone & /addGroup responses on the box, but a remote user's
	// diagnostic bundle ships only app.log, so without this an alpha stereo-pair
	// failure (e.g. the firmware refusing /addGroup) left no trace at all. The
	// error returned to the frontend already carries the agent's "addGroup: ..."
	// / "setZone: ..." text, so this records the real firmware reason.
	slaveIDs := make([]string, 0, len(spec.Slaves))
	for _, m := range spec.Slaves {
		slaveIDs = append(slaveIDs, m.DeviceID+"@"+m.IP)
	}
	a.logger.Info("FormZone: forming (stereo=alpha, zone=beta)", "masterHost", masterHost,
		"master", spec.Master.DeviceID, "masterIP", spec.Master.IP, "slaves", len(spec.Slaves),
		"slaveList", strings.Join(slaveIDs, ","), "stereo", spec.Stereo, "mode", spec.Mode)
	defer func() {
		if err != nil {
			a.logger.Warn("FormZone: failed", "stereo", spec.Stereo, "master", spec.Master.DeviceID, "err", err)
		} else {
			a.logger.Info("FormZone: done", "stereo", spec.Stereo, "master", spec.Master.DeviceID, "result", result)
		}
	}()
	if spec.Master.DeviceID == "" || len(spec.Slaves) == 0 {
		return nil, fmt.Errorf("a master and at least one slave are required")
	}
	// Stereo pairs (#792), for NATIVE zones only. A pair can JOIN a group and
	// cannot LEAD one, both log-proven in one 12-speaker household:
	//   - a zone stacked on a pair master never starts the firmware's audio
	//     distribution (the master fetches the stream but never renders it,
	//     dying in a repeating 60-second 3103 AUDIO_ERROR_TIMEOUT loop),
	//     measured identically when the Bose app formed that shape
	//     (2026-08-30), so it is refused;
	//   - a pair as a MEMBER, named by its pair master only, is what the Bose
	//     app does and it plays: a SoundTouch 30 leading a pair of SoundTouch
	//     10s, all three on the same station, no audio error (bundle
	//     2026-11-15). The pair's other half on its own served two masters,
	//     so it is mapped onto the pair.
	// Before the readiness gate, so the member it probes is the pair master.
	// The master's agent applies the same rules and is the authority.
	var inPair []string
	if !spec.Stereo {
		if a.boxInStereoPair(masterHost, masterPort) {
			a.logger.Warn("FormZone: refused, the main speaker is half of a live stereo pair (a pair can join a group but not lead one, #792)", "master", spec.Master.DeviceID)
			return map[string]any{"ok": false, "inPair": []string{spec.Master.IP}, "code": "pair-cannot-lead",
				"error": "the main speaker is half of a stereo pair; a stereo pair can join a group but cannot lead one"}, nil
		}
		slaves, mapped, unaddressable := pairUnitSlaves(spec.Slaves, func(ip string) *stereoPairDoc { return a.boxStereoPair(ip, 0) })
		if len(mapped) > 0 {
			a.logger.Info("FormZone: a stereo pair joins the group as one member, addressed by its pair master", "mapped", strings.Join(mapped, ","))
		}
		if len(unaddressable) > 0 {
			a.logger.Warn("FormZone: dropping a pair half whose pair names no master the group could address", "ips", strings.Join(unaddressable, ","))
			inPair = unaddressable
		}
		// A pair master that is the main speaker itself cannot be a member:
		// that is the leader's own pair, refused above.
		keep := make([]ZoneMember, 0, len(slaves))
		for _, sl := range slaves {
			if sl.IP != "" && sl.IP == spec.Master.IP {
				continue
			}
			keep = append(keep, sl)
		}
		spec.Slaves = keep
		if len(spec.Slaves) == 0 {
			return map[string]any{"ok": false, "inPair": inPair, "error": "no speaker is left to group"}, nil
		}
	}
	// Readiness gate (#70): never form a zone against a member whose STR agent is
	// still starting. The master must be ready to drive /setZone at all; a slave
	// that is mid-restart would be silently dropped by the firmware, leaving an
	// incomplete group the user thinks succeeded.
	ips := make([]string, 0, len(spec.Slaves)+1)
	ips = append(ips, spec.Master.IP)
	for _, sl := range spec.Slaves {
		ips = append(ips, sl.IP)
	}
	readiness := a.ensureZoneMembersReady(ips)
	if spec.Master.IP != "" && !strInSlice(readiness.Ready, spec.Master.IP) {
		return nil, fmt.Errorf("box_not_ready: master")
	}
	// Drop slaves that are not ready from this attempt but report them, so the UI
	// can name the speaker that is still starting. The agent-side zone reconcile
	// and the next discovery cycle pick them up once they answer. A slave with no
	// known IP cannot be probed and is passed through unchanged.
	notReady := make([]string, 0)
	readySlaves := make([]ZoneMember, 0, len(spec.Slaves))
	for _, sl := range spec.Slaves {
		if sl.IP == "" || strInSlice(readiness.Ready, sl.IP) {
			readySlaves = append(readySlaves, sl)
		} else {
			notReady = append(notReady, sl.IP)
		}
	}
	spec.Slaves = readySlaves
	if len(spec.Slaves) == 0 {
		return map[string]any{"ok": false, "notReady": notReady}, nil
	}
	if len(inPair) > 0 {
		defer func() {
			if result != nil {
				result["inPair"] = inPair
			}
		}()
	}
	b, err := json.Marshal(zoneFormPayload(spec, a.groupWakes.recent(spec.Slaves, time.Now())))
	if err != nil {
		return nil, err
	}
	// Zone forming needs its own budget: the agent wakes the speaker first, which
	// can take most of the default 6 s on its own, and a timeout here leaves the
	// user with a failure message for a group the box actually went on to form.
	budget := zoneCallTimeout
	if spec.Stereo {
		budget = stereoZoneCallTimeout
	}
	resp, err := a.boxDoTimeout(masterHost, masterPort, http.MethodPost, "/api/box/zone", "application/json", string(b), budget)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		// The agent refuses a group led by half of a stereo pair with a coded
		// 409 (pair-cannot-lead). It is a refusal with a reason, not a failure,
		// so it reaches the view the way the app's own refusal above does.
		var refusal map[string]any
		if json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&refusal) == nil && refusal["code"] == "pair-cannot-lead" {
			return refusal, nil
		}
		return nil, fmt.Errorf("status %d: the speaker refused the group", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, readHTTPError(resp)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if out == nil {
		out = map[string]any{}
	}
	if len(notReady) > 0 {
		out["notReady"] = notReady
	}
	// Stereo pairs: the master's agent installs ONE canonical pair document on
	// both members' marges so the RIGHT box cannot re-create the record with
	// itself as master (the divergence that desyncs pairs after standby). The
	// agent cannot reach the partner's agent between series-I speakers (their
	// firewall drops agent-to-agent HTTP), so when it reports the direct push
	// failed, the app relays the document — the PC reaches every agent.
	if spec.Stereo {
		// A pairing the agent undid because it did not form on both speakers
		// (stereoverify.go) carries reason + partnerMargeCleared: relay the
		// partner's record clear instead of a document for a pair that is gone.
		if reason, _ := out["reason"].(string); reason != "" {
			a.logger.Warn("stereo: the pair did not form on both speakers and was undone",
				"master", spec.Master.DeviceID, "reason", reason, "masterStatus", out["masterStatus"])
			a.relayStereoPairClear(out)
		} else {
			a.relayStereoGroupDoc(out)
		}
	}
	return out, nil
}

// relayStereoGroupDoc pushes the canonical stereo-pair document (returned by
// the master agent's pairing response) to the partner's agent when the master
// could not deliver it directly. Best-effort: the pair itself already formed;
// a failed relay only leaves the partner's marge record uncorrected until the
// next pairing action or app-driven repair.
func (a *App) relayStereoGroupDoc(out map[string]any) {
	synced, _ := out["partnerMargeSynced"].(bool)
	doc, _ := out["canonicalGroup"].(string)
	partnerIP, _ := out["partnerIP"].(string)
	if synced || doc == "" || partnerIP == "" {
		return
	}
	resp, err := a.boxDo(partnerIP, 0, http.MethodPost, "/api/marge/group", "application/xml", doc)
	if err != nil {
		a.logger.Warn("stereo: relaying the pair document to the partner agent failed", "partnerIP", partnerIP, "err", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		a.logger.Warn("stereo: partner agent rejected the pair document relay", "partnerIP", partnerIP, "status", resp.StatusCode)
		return
	}
	// An agent that predates /api/marge/group answers via its catch-all index:
	// 200 + text/html. Only the endpoint's JSON reply proves the record landed
	// (same false-success class as the /spotify/credential path fix).
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		a.logger.Warn("stereo: partner agent is too old for the pair-document relay (answered non-JSON), update the partner speaker", "partnerIP", partnerIP, "contentType", ct)
		return
	}
	a.logger.Info("stereo: pair document relayed to the partner agent", "partnerIP", partnerIP)
	out["partnerMargeSynced"] = true
}

// DissolveZone tears down the multiroom zone led by masterHost (#70 beta).
// Logged with the outcome: group bugs reported from the field were previously
// undiagnosable because the app log never said which zone operations ran.
// DissolveZone returns the agent's own verdict so the UI can tell the three
// outcomes apart instead of treating every HTTP 200 as success: a real dissolve
// (ok:true), an incomplete one (ok:false, remaining), and a no-op where there
// was nothing to dissolve (nothing:true). The last is why pressing Ungroup with
// no group used to show a green "Group dissolved" (#843): the app discarded this
// body and assumed success.
func (a *App) DissolveZone(masterHost string, masterPort int) (map[string]any, error) {
	// Same budget as forming: dissolving also wakes the members first, and a
	// timeout here is what leaves a half-dissolved group behind (#442).
	resp, err := a.boxDoTimeout(masterHost, masterPort, http.MethodDelete, "/api/box/zone", "", "", zoneCallTimeout)
	if err != nil {
		a.logger.Info("zone: dissolve failed", "master", masterHost, "err", err)
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		herr := readHTTPError(resp)
		a.logger.Info("zone: dissolve rejected", "master", masterHost, "err", herr)
		return nil, herr
	}
	// A dissolved stereo pair must also drop the partner's marge pair record;
	// the agent tries directly and reports whether the app needs to relay the
	// delete (series-I speakers cannot reach each other's agents).
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	a.relayStereoPairClear(out)
	a.logger.Info("zone: dissolved", "master", masterHost, "nothing", out["nothing"], "ok", out["ok"])
	return out, nil
}

// ForgetPermanentGroup takes the group apart AND deletes the saved template, so
// it does not form itself again the next time the main speaker plays.
//
// Deliberately separate from DissolveZone rather than a flag on it. The two are
// different intents: "not right now" and "never again". Dissolve is reached
// from several places (the x on a live frame, the Multi-Room button, the
// stereo path) and every one of them means the first; only the x on a saved
// group's own dashed frame means the second, and until now it silently did the
// first, so a saved group could not be deleted from the app at all (#119).
func (a *App) ForgetPermanentGroup(masterHost string, masterPort int) (map[string]any, error) {
	resp, err := a.boxDoTimeout(masterHost, masterPort, http.MethodDelete, "/api/box/zone?forget=1", "", "", zoneCallTimeout)
	if err != nil {
		a.logger.Info("zone: forgetting the saved group failed", "master", masterHost, "err", err)
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		herr := readHTTPError(resp)
		a.logger.Info("zone: forgetting the saved group rejected", "master", masterHost, "err", herr)
		return nil, herr
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	a.relayStereoPairClear(out)
	a.logger.Info("zone: saved group deleted", "master", masterHost)
	return out, nil
}

// SetGroupPermanent turns the group that plays on masterHost into a fixed one
// (permanent true) or back into one for now (false). Only the saved record
// changes: nothing stops, wakes, or forms again. undo asks the speaker to put
// back exactly what it had saved before its last change; permanent is then the
// state from before it.
//
// The agent's answer goes back as it is: ok with the new state and the saved
// followers, or ok:false with a code (no-group, stereo-pair, save-failed). An
// agent without the endpoint answers the POST with its catch-all page, 200 and
// HTML, which must not read as done: it comes back as ok:false with the code
// too-old. An error means that the speaker gave no answer at all.
func (a *App) SetGroupPermanent(masterHost string, masterPort int, permanent, undo bool) (map[string]any, error) {
	req := map[string]bool{"permanent": permanent}
	if undo {
		req["undo"] = true
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	// The budget of a group form, not the shared 6 s: the agent does one group
	// change at a time, so this one may wait behind a form that runs.
	resp, err := a.boxDoTimeout(masterHost, masterPort, http.MethodPost, "/api/box/zone/permanent", "application/json", string(body), zoneCallTimeout)
	if err != nil {
		a.logger.Warn("zone: changing the fixed group failed", "master", masterHost, "permanent", permanent, "err", err)
		return nil, err
	}
	defer resp.Body.Close()
	tooOld := func() (map[string]any, error) {
		a.logger.Warn("zone: the speaker's STR cannot change a fixed group, it needs an update", "master", masterHost,
			"permanent", permanent, "status", resp.StatusCode, "contentType", resp.Header.Get("Content-Type"))
		return map[string]any{"ok": false, "code": "too-old"}, nil
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return tooOld()
	}
	if resp.StatusCode != http.StatusOK {
		herr := readHTTPError(resp)
		a.logger.Warn("zone: changing the fixed group rejected", "master", masterHost, "permanent", permanent, "err", herr)
		return nil, herr
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		return tooOld()
	}
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&out); err != nil {
		a.logger.Warn("zone: unreadable answer about the fixed group", "master", masterHost, "permanent", permanent, "err", err)
		return nil, fmt.Errorf("the speaker's answer could not be read: %w", err)
	}
	// Only an explicit ok counts as done.
	if ok, _ := out["ok"].(bool); !ok {
		if out == nil {
			out = map[string]any{}
		}
		out["ok"] = false
		a.logger.Warn("zone: the speaker did not change the fixed group", "master", masterHost, "permanent", permanent, "code", out["code"], "error", out["error"])
		return out, nil
	}
	a.logger.Info("zone: fixed group changed", "master", masterHost, "permanent", out["permanent"])
	return out, nil
}

// relayStereoPairClear relays the pair-record DELETE to the partner's agent
// when a stereo dissolve response says the agent could not clear it directly.
func (a *App) relayStereoPairClear(out map[string]any) {
	if stereo, _ := out["stereo"].(bool); !stereo {
		return
	}
	if cleared, _ := out["partnerMargeCleared"].(bool); cleared {
		return
	}
	partnerIP, _ := out["partnerIP"].(string)
	if partnerIP == "" {
		return
	}
	dresp, derr := a.boxDo(partnerIP, 0, http.MethodDelete, "/api/marge/group", "", "")
	switch {
	case derr != nil:
		a.logger.Warn("stereo: clearing the partner's pair record failed", "partnerIP", partnerIP, "err", derr)
	// The catch-all index of a pre-relay agent answers 200+HTML; only the
	// endpoint's JSON reply proves the clear happened.
	case dresp.StatusCode != http.StatusOK,
		!strings.HasPrefix(dresp.Header.Get("Content-Type"), "application/json"):
		a.logger.Warn("stereo: partner agent did not confirm the pair-record clear (too old, or an error)",
			"partnerIP", partnerIP, "status", dresp.StatusCode, "contentType", dresp.Header.Get("Content-Type"))
		dresp.Body.Close()
	default:
		dresp.Body.Close()
		a.logger.Info("stereo: pair record cleared on the partner agent (relay)", "partnerIP", partnerIP)
	}
}

// DissolveStereoPair undoes a stereo pair from either member. It is the
// stereo-intent variant of DissolveZone: the agent only escalates a dissolve
// to the firmware's /getGroup teardown when the caller explicitly asked for a
// pair to be undone (?stereo=1), so a plain multiroom dissolve can never
// destroy a stereo pair as a side effect.
// SetStereoPairName writes the pair's display name onto one member's agent,
// which stores it in the marge group record: the very record the Bose app
// reads and edits, so one rename shows the same name in STR and in the Bose
// app instead of a bare "Stereo pair (L+R)" (field report, 2026-08-30). The
// frontend calls this for BOTH members, because each member's marge holds its
// own copy of the pair document.
func (a *App) PushStereoPairNameToBox(host string, port int, name string) error {
	body, _ := json.Marshal(map[string]string{"name": name})
	// Longer than the shared 6 s: since #1752 the agent also tells the
	// firmware (group read, /info read, /updateGroup, up to 7 s) so the
	// speaker's own Spotify entry follows the rename.
	resp, err := a.boxDoTimeout(host, port, http.MethodPost, "/api/box/zone/stereo-name", "application/json", string(body), 15*time.Second)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return readHTTPError(resp)
	}
	return nil
}

func (a *App) DissolveStereoPair(host string, port int) error {
	resp, err := a.boxDoTimeout(host, port, http.MethodDelete, "/api/box/zone?stereo=1", "", "", stereoZoneCallTimeout)
	if err != nil {
		a.logger.Info("stereo: dissolve failed", "host", host, "err", err)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		herr := readHTTPError(resp)
		a.logger.Info("stereo: dissolve rejected", "host", host, "err", herr)
		return herr
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	// The agent answers 200 {"ok":true,"nothing":true} when the speaker was not
	// in a pair at all. Reporting that as "pair undone" is how a user came to
	// press undo twice, get a success message twice, and still find the pair
	// intact in the Bose app: both calls had gone to an uninvolved speaker
	// (field, 2026-08-04). Say what actually happened.
	if nothing, _ := out["nothing"].(bool); nothing {
		// noPair means the agent asked the pair authority and got a no, so the
		// speaker may well be in a multiroom GROUP instead. Name that, because
		// "Undo stereo pair" taking a group apart and reporting a pair undone is
		// #907, and the log has to say which of the two answers arrived.
		if noPair, _ := out["noPair"].(bool); noPair {
			inZone, _ := out["inZone"].(bool)
			a.logger.Info("stereo: no pair on this speaker, nothing was changed", "host", host, "inZone", inZone)
			return fmt.Errorf("stereo-not-paired")
		}
		a.logger.Info("stereo: nothing to dissolve, this speaker is not in a pair", "host", host)
		return fmt.Errorf("stereo-not-paired")
	}
	// Only `nothing` used to be inspected, so an incomplete teardown (ok:false)
	// was reported to the user as a pair undone as well.
	if ok, present := out["ok"].(bool); present && !ok {
		a.logger.Info("stereo: dissolve not confirmed by the speaker", "host", host)
		return fmt.Errorf("stereo-undo-unconfirmed")
	}
	a.relayStereoPairClear(out)
	a.logger.Info("stereo: pair dissolved", "host", host)
	return nil
}

// SpotifySyncTarget is one speaker to copy the Spotify login TO.
type SpotifySyncTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	Name string `json:"name"`
}

// SyncSpotifyLogin copies the go-librespot Spotify credential from whichever
// speaker is already logged into Spotify to all the others, so the user logs in
// ONCE and recall then works on every speaker (#45 root cause: a saved Spotify
// preset with account="" because the box was never logged in). It auto-detects
// the source (the first speaker that returns a stored credential) so the user
// only taps one button. The credential moves only between the user's own
// discovered speakers, over the LAN, never off-device.
func (a *App) SyncSpotifyLogin(boxes []SpotifySyncTarget) (map[string]any, error) {
	return a.syncSpotifyLogin("", boxes)
}

// SyncSpotifyLoginFrom is SyncSpotifyLogin with the source named: the login
// stored on sourceHost is the one copied, and no other speaker is asked for
// one. A household with two Spotify accounts on its speakers picks which of
// them goes everywhere, instead of getting whichever speaker happened to be
// first in the list (Jens, 2026-11-29).
func (a *App) SyncSpotifyLoginFrom(sourceHost string, boxes []SpotifySyncTarget) (map[string]any, error) {
	sourceHost = strings.TrimSpace(sourceHost)
	if sourceHost == "" {
		return nil, fmt.Errorf("no speaker named to copy the Spotify login from")
	}
	return a.syncSpotifyLogin(sourceHost, boxes)
}

// SpotifyStoredLogin says which Spotify account one speaker holds a login for.
// Account is the account's id as the login names it, empty when the speaker
// holds none or did not answer. The login itself never leaves the function
// that reads it.
type SpotifyStoredLogin struct {
	Host    string `json:"host"`
	Account string `json:"account"`
	// Accounts is every login the speaker holds, the one it plays with marked
	// Active, on an agent that can list them (All); nil on an older one, which
	// can only name the login it plays with (Jens, 2026-12-20).
	Accounts []SpotifyHeldLogin `json:"accounts,omitempty"`
	All      bool               `json:"all"`
}

// SpotifyHeldLogin is one Spotify login a speaker holds: the account's id, its
// name when the speaker learned it, and whether the speaker plays with it.
type SpotifyHeldLogin struct {
	Account string `json:"account"`
	Active  bool   `json:"active"`
	Name    string `json:"name,omitempty"`
	// Plan is "premium", "free" or "open" as the speaker knows it, "" otherwise.
	Plan string `json:"plan,omitempty"`
}

// spotifyStoredLoginTimeout bounds one speaker's answer: this is read for a
// list on screen, and one sleeping speaker must not hold the list back.
const spotifyStoredLoginTimeout = 4 * time.Second

// SpotifyStoredLogins asks every speaker which account its stored Spotify
// login belongs to, all at once. The Spotify view could only name the account
// of a speaker that is signed in right now; one that merely keeps a login for
// later said "a login is stored" and not whose, so nobody could tell what the
// copy button was about to spread (Jens, 2026-11-29). It reads the same
// endpoint the copy reads and keeps the account id alone. Nothing is logged:
// the id is personal.
func (a *App) SpotifyStoredLogins(boxes []SpotifySyncTarget) []SpotifyStoredLogin {
	out := make([]SpotifyStoredLogin, len(boxes))
	var wg sync.WaitGroup
	for i, b := range boxes {
		out[i].Host = b.Host
		if b.Host == "" {
			continue
		}
		wg.Add(1)
		go func(i int, b SpotifySyncTarget) {
			defer wg.Done()
			// ?accounts=1 lists every login on an agent that keeps more than
			// one (never the logins themselves); an older agent ignores the
			// query and answers its active login, as it always did.
			resp, err := a.boxDoTimeout(b.Host, b.Port, http.MethodGet, "/spotify/credential?accounts=1", "", "", spotifyStoredLoginTimeout)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return
			}
			var reply struct {
				Username string `json:"username"`
				All      bool   `json:"all"`
				Accounts []struct {
					Username string `json:"username"`
					Active   bool   `json:"active"`
					Name     string `json:"name"`
					Plan     string `json:"plan"`
				} `json:"accounts"`
			}
			if json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&reply) != nil {
				return
			}
			if !reply.All {
				out[i].Account = strings.TrimSpace(reply.Username)
				return
			}
			out[i].All = true
			out[i].Accounts = []SpotifyHeldLogin{}
			for _, l := range reply.Accounts {
				id := strings.TrimSpace(l.Username)
				if id == "" {
					continue
				}
				out[i].Accounts = append(out[i].Accounts, SpotifyHeldLogin{Account: id, Active: l.Active, Name: strings.TrimSpace(l.Name), Plan: l.Plan})
			}
			// Account stays the login the speaker plays with, or the first one
			// it keeps when it plays with none, as the older answer named it.
			for _, l := range out[i].Accounts {
				if l.Active {
					out[i].Account = l.Account
				}
			}
			if out[i].Account == "" && len(out[i].Accounts) > 0 {
				out[i].Account = out[i].Accounts[0].Account
			}
		}(i, b)
	}
	wg.Wait()
	return out
}

// syncSpotifyLogin does the copy. only names the one speaker to read the login
// from; empty means the first speaker that has one.
func (a *App) syncSpotifyLogin(only string, boxes []SpotifySyncTarget) (map[string]any, error) {
	var cred []byte
	var sourceHost, sourceName string
	for _, b := range boxes {
		if b.Host == "" || (only != "" && b.Host != only) {
			continue
		}
		resp, err := a.boxDo(b.Host, b.Port, http.MethodGet, "/spotify/credential", "", "")
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		ok := resp.StatusCode == http.StatusOK
		resp.Body.Close()
		if ok && len(data) > 0 {
			cred = data
			sourceHost = b.Host
			sourceName = b.Name
			if sourceName == "" {
				sourceName = b.Host
			}
			break
		}
	}
	if len(cred) == 0 && only != "" {
		return nil, fmt.Errorf("the chosen speaker has no Spotify login stored any more. Check the speakers again, then copy")
	}
	if len(cred) == 0 {
		return nil, fmt.Errorf("no speaker is logged into Spotify yet. Log one speaker into Spotify first (pick it in the Spotify app and play a track), then sync")
	}
	synced := make([]string, 0, len(boxes))
	failed := map[string]string{}
	for _, b := range boxes {
		if b.Host == "" || b.Host == sourceHost {
			continue
		}
		label := b.Name
		if label == "" {
			label = b.Host
		}
		r2, err := a.boxDo(b.Host, b.Port, http.MethodPost, "/spotify/credential", "application/octet-stream", string(cred))
		if err != nil {
			failed[label] = err.Error()
			continue
		}
		ok := r2.StatusCode == http.StatusOK
		r2.Body.Close()
		if ok {
			synced = append(synced, label)
		} else {
			failed[label] = r2.Status
		}
	}
	a.logger.Info("spotify: synced login to speakers", "source", sourceName, "chosen", only != "", "synced", len(synced), "failed", len(failed))
	return map[string]any{"source": sourceName, "synced": synced, "failed": failed}, nil
}

// spotifyForgetTimeout bounds the removal: the speaker stops its Spotify engine
// and waits up to 5 s for it to exit before the files go.
const spotifyForgetTimeout = 15 * time.Second

// ForgetSpotifyLogins removes every Spotify login one speaker holds (#2434,
// #2533): the login it plays with, the copies it keeps per account for keys
// saved by another account, and what it knows about those accounts. The
// speaker's Spotify engine starts again without a login, so the next person
// who picks the speaker in the Spotify app logs it in again. Keys stay.
//
// The answer carries "accounts" (how many accounts had a login there) on
// success, or "tooOld": true when the speaker's agent has no removal yet, so
// the app can ask for an update instead of reporting a failure. Nothing about
// the accounts is logged.
func (a *App) ForgetSpotifyLogins(host string, port int) (map[string]any, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, fmt.Errorf("no speaker named")
	}
	resp, err := a.boxDoTimeout(host, port, http.MethodDelete, "/spotify/credential", "", "", spotifyForgetTimeout)
	if err != nil {
		a.logger.Info("spotify: removing the logins from a speaker failed", "host", host, "err", err)
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotFound {
		a.logger.Info("spotify: this speaker's agent cannot remove its Spotify logins yet", "host", host, "status", resp.StatusCode)
		return map[string]any{"tooOld": true}, nil
	}
	var out map[string]any
	derr := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&out)
	if resp.StatusCode != http.StatusOK || derr != nil {
		msg := resp.Status
		if e, ok := out["error"].(string); ok && e != "" {
			msg = e
		}
		a.logger.Info("spotify: removing the logins from a speaker was not completed", "host", host, "status", resp.StatusCode, "err", msg)
		return nil, fmt.Errorf("%s", msg)
	}
	a.logger.Info("spotify: removed the Spotify logins from a speaker", "host", host, "accounts", out["accounts"])
	return out, nil
}

// ForgetSpotifyLogin removes the login of one account from one speaker and
// keeps the others there (#2584). "tooOld": true when the speaker's agent has
// no such removal; it then changed nothing.
func (a *App) ForgetSpotifyLogin(host string, port int, account string) (map[string]any, error) {
	host, account = strings.TrimSpace(host), strings.TrimSpace(account)
	if host == "" || account == "" {
		return nil, fmt.Errorf("no speaker or account named")
	}
	body, err := json.Marshal(map[string]string{"account": account})
	if err != nil {
		return nil, err
	}
	resp, err := a.boxDoTimeout(host, port, http.MethodPost, "/api/spotify/forget-login", "application/json", string(body), spotifyForgetTimeout)
	if err != nil {
		a.logger.Info("spotify: removing one login from a speaker failed", "host", host, "err", err)
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	derr := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&out)
	msg, _ := out["error"].(string)
	// An older agent answers the path with 404, 405 or its index page.
	if msg == "" && (derr != nil || out["ok"] != true) {
		a.logger.Info("spotify: this speaker's agent cannot remove a single Spotify login yet", "host", host, "status", resp.StatusCode)
		return map[string]any{"tooOld": true}, nil
	}
	if resp.StatusCode != http.StatusOK {
		a.logger.Info("spotify: removing one login from a speaker was not completed", "host", host, "status", resp.StatusCode, "err", msg)
		return nil, fmt.Errorf("%s", msg)
	}
	a.logger.Info("spotify: removed one Spotify login from a speaker", "host", host, "removed", out["removed"])
	return out, nil
}

// RemoveGroupMember takes ONE speaker out of a saved permanent group, leaving
// the rest of the group as it is.
//
// The only control a saved group had was the x that deletes the whole thing,
// which became a problem the moment the stereo section started telling people
// to "remove two of them from their group first, then pair them": the app could
// not do it (#938). A saved group is only a document, so this edits the stored
// membership and wakes nothing.
//
// An agent too old to have the endpoint answers its index page or a 404, and
// neither decodes as JSON. That is reported as such rather than as a failure to
// remove, because the two need different things from the user.
func (a *App) RemoveGroupMember(masterHost string, masterPort int, memberIP string) (map[string]any, error) {
	memberIP = strings.TrimSpace(memberIP)
	if memberIP == "" {
		return nil, fmt.Errorf("no speaker named to remove")
	}
	path := "/api/box/zone/member?ip=" + url.QueryEscape(memberIP)
	resp, err := a.boxDoTimeout(masterHost, masterPort, http.MethodDelete, path, "", "", zoneCallTimeout)
	if err != nil {
		a.logger.Info("zone: removing a member from the saved group failed",
			"master", masterHost, "member", memberIP, "err", err)
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		a.logger.Info("zone: this speaker's agent has no member removal yet",
			"master", masterHost, "status", resp.StatusCode)
		return nil, fmt.Errorf("update %s first: its agent cannot remove a single speaker from a group yet", masterHost)
	}
	if resp.StatusCode != http.StatusOK {
		herr := readHTTPError(resp)
		a.logger.Info("zone: removing a member was rejected",
			"master", masterHost, "member", memberIP, "err", herr)
		return nil, herr
	}
	var out map[string]any
	if derr := json.NewDecoder(resp.Body).Decode(&out); derr != nil {
		// An older agent has no route here, so the mux answers with the index
		// page and the decode fails on its first character.
		a.logger.Info("zone: member removal answered something that is not JSON, treating the agent as too old",
			"master", masterHost, "err", derr)
		return nil, fmt.Errorf("update %s first: its agent cannot remove a single speaker from a group yet", masterHost)
	}
	a.logger.Info("zone: a speaker was taken out of the saved group",
		"master", masterHost, "member", memberIP, "remaining", out["remaining"], "groupGone", out["groupGone"])
	return out, nil
}
