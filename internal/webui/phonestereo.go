package webui

// Making and separating a stereo pair from the phone page (#2796).
//
// The pairing itself is the one the desktop app uses: formZone with stereo
// set, on the speaker that becomes LEFT (zones_stereo_pair.go), and
// DELETE /api/box/zone?stereo=1. What the desktop app adds around it is reach.
// Only two SoundTouch 10s can pair, and two SoundTouch 10s cannot reach each
// other's STR agent, only each other's firmware on :8090. So the app asks both
// agents whether their speaker is free and carries the pair record to the
// second half. On the phone the page does that, because the phone reaches both.
//
// The page is served by one of the two and calls the other, so this path
// answers another speaker's page the way /api/agent/self-update does (same
// origin rule, selfUpdateCORS). What such a page can ask for is kept narrow:
//
//   - "pair" takes only a partner this speaker knows from its peer list, or
//     the speaker that served the calling page itself, and both must be a
//     SoundTouch 10 that is in no pair and no group;
//   - "record" and "clear" carry no document. The speaker reads the firmware
//     and writes down what it finds, so a page can neither plant a pair that
//     does not exist nor drop the record of one that does.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/marge"
)

// phoneStereoPath is the endpoint of the phone page's stereo pair.
const phoneStereoPath = "/api/box/stereo"

const (
	// phoneStereoInfoTTL is how long a peer's model is trusted: a model never
	// changes, the speaker behind an address can.
	phoneStereoInfoTTL = 10 * time.Minute
	// phoneStereoReadBudget bounds one firmware read of this file.
	phoneStereoReadBudget = 3 * time.Second
)

// Why this speaker cannot be paired right now ("block" in the GET answer,
// "code" in a refusal).
const (
	stereoBlockModel      = "model"
	stereoBlockPair       = "pair"
	stereoBlockGroup      = "group"
	stereoBlockSavedGroup = "saved-group"
	stereoBlockNoAnswer   = "no-answer"
)

// phoneStereoSeen is what a peer's own /info said, and when.
type phoneStereoSeen struct {
	deviceID string
	model    string
	at       time.Time
}

// phoneStereoCandidate is a speaker the page may offer as the second half.
type phoneStereoCandidate struct {
	Name     string `json:"name"`
	IP       string `json:"ip"`
	URL      string `json:"url"`
	DeviceID string `json:"deviceID,omitempty"`
}

// phoneStereoState is the answer of GET /api/box/stereo.
type phoneStereoState struct {
	Supported bool   `json:"supported"`
	DeviceID  string `json:"deviceID,omitempty"`
	IP        string `json:"ip,omitempty"`
	// CanPair is true when this speaker may become half of a pair now; Block
	// says why not.
	CanPair bool   `json:"canPair"`
	Block   string `json:"block,omitempty"`
	// Pair is the pair the firmware holds, whoever made it (STR or the Bose
	// app) and whichever half this speaker is.
	Pair *boxapi.Group `json:"pair,omitempty"`
	// Candidates are the reachable SoundTouch 10s in the peer list, only with
	// ?candidates=1 (the speaker's own page).
	Candidates []phoneStereoCandidate `json:"candidates,omitempty"`
}

// handlePhoneStereo serves GET and POST /api/box/stereo.
func (s *Server) handlePhoneStereo(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "stereo pairing is LAN only")
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.phoneStereoStatus(r.Context(), phoneStereoLocalIP(r), r.URL.Query().Get("candidates") == "1"))
		return
	}
	if selfUpdateForeignOrigin(r) {
		s.logger.Warn("stereo: refused a request from a foreign page", "origin", r.Header.Get("Origin"), "remote", r.RemoteAddr)
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	var req struct {
		Action  string `json:"action"`
		Partner string `json:"partner"`
		Name    string `json:"name"`
	}
	if !decodeJSONRequest(w, r, 4096, &req) {
		return
	}
	// One at a time: a second tap, or the other half's clean-up, must not run
	// into a pairing that is still on its way.
	if !s.phoneStereoMu.TryLock() {
		phoneStereoRefuse(w, "busy", "a stereo pairing is already running on this speaker")
		return
	}
	defer s.phoneStereoMu.Unlock()
	// Detached: a phone that locks its screen halfway drops the connection, and
	// a pairing cut off in the middle is the half-formed pair nobody can use.
	ctx := context.WithoutCancel(r.Context())
	switch req.Action {
	case "pair":
		s.phoneStereoPair(ctx, w, r, strings.TrimSpace(req.Partner), strings.TrimSpace(req.Name))
	case "record":
		s.phoneStereoRecord(ctx, w)
	case "clear":
		s.phoneStereoClear(ctx, w)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

func phoneStereoRefuse(w http.ResponseWriter, code, msg string) {
	writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "code": code, "error": msg})
}

// phoneStereoLocalIP is this speaker's own LAN address, as the caller reached it.
func phoneStereoLocalIP(r *http.Request) string {
	if ip := requestLocalIP(r); ip != nil && isLANPeer(ip.String()) {
		return ip.String()
	}
	return ""
}

func (s *Server) fetchInfo(ctx context.Context, host string) (boxapi.Info, error) {
	if s.fetchInfoFn != nil {
		return s.fetchInfoFn(ctx, host)
	}
	return boxapi.New(host).GetInfo(ctx)
}

// healthyPair reports a complete pair the firmware does not complain about. A
// GROUP_ERROR leftover is no pair to protect: pairing again heals it.
func healthyPair(g boxapi.Group) bool {
	return len(g.Members) == 2 && !strings.EqualFold(strings.TrimSpace(g.Status), "GROUP_ERROR")
}

// phoneStereoStatus answers whether this speaker can be paired and with whom.
// On any model but a SoundTouch 10 it asks nobody anything.
func (s *Server) phoneStereoStatus(ctx context.Context, localIP string, candidates bool) phoneStereoState {
	st := phoneStereoState{Supported: true, IP: localIP}
	if !s.mayHoldStereoPair() {
		st.Block = stereoBlockModel
		return st
	}
	ictx, icancel := context.WithTimeout(ctx, phoneStereoReadBudget)
	info, err := s.fetchInfo(ictx, s.boxHost)
	icancel()
	if err != nil {
		st.Block = stereoBlockNoAnswer
		return st
	}
	st.DeviceID = strings.TrimSpace(info.DeviceID)
	if !pairableModel.MatchString(info.Type) {
		st.Block = stereoBlockModel
		return st
	}
	gctx, gcancel := context.WithTimeout(ctx, phoneStereoReadBudget)
	g, err := s.fetchGroup(gctx, s.boxHost)
	gcancel()
	switch {
	case err != nil:
		st.Block = stereoBlockNoAnswer
	case groupIsPair(g):
		st.Pair = &g
		if healthyPair(g) {
			st.Block = stereoBlockPair
		}
	}
	if st.Block == "" {
		st.Block = s.phoneStereoGroupBlock(ctx)
	}
	st.CanPair = st.Block == ""
	if candidates && st.Pair == nil {
		st.Candidates = s.phoneStereoCandidates(ctx)
	}
	return st
}

// phoneStereoGroupBlock says whether a group stands in the way: a live one, or
// a saved permanent one that the pair would overwrite (storedGroupBlocksPair).
func (s *Server) phoneStereoGroupBlock(ctx context.Context) string {
	if blocked, _ := s.storedGroupBlocksPair(); blocked {
		return stereoBlockSavedGroup
	}
	zctx, cancel := context.WithTimeout(ctx, phoneStereoReadBudget)
	defer cancel()
	if z, err := s.fetchZone(zctx, s.boxHost); err == nil && (strings.TrimSpace(z.Master) != "" || len(z.Members) > 0) {
		return stereoBlockGroup
	}
	return ""
}

// phoneStereoCandidates lists the SoundTouch 10s of the peer list that answer.
// They are asked through their firmware, and PeerLink.Reachable is ignored on
// purpose: it is a probe of the agent's web port, the one thing two SoundTouch
// 10s cannot reach on each other, so it can be false for just the right one.
func (s *Server) phoneStereoCandidates(ctx context.Context) []phoneStereoCandidate {
	if s.peersFn == nil {
		return nil
	}
	peers := s.peersFn(ctx)
	if len(peers) > fleetMaxPeers {
		peers = peers[:fleetMaxPeers]
	}
	seen := make([]phoneStereoSeen, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		ip, _ := fleetPeerAddr(p)
		if !isLANPeer(ip) {
			continue
		}
		wg.Add(1)
		go func(i int, ip string) {
			defer wg.Done()
			seen[i], _ = s.phoneStereoPeerInfo(ctx, ip)
		}(i, ip)
	}
	wg.Wait()
	var out []phoneStereoCandidate
	for i, p := range peers {
		if !pairableModel.MatchString(seen[i].model) {
			continue
		}
		ip, _ := fleetPeerAddr(p)
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = ip
		}
		out = append(out, phoneStereoCandidate{Name: name, IP: ip, URL: p.URL, DeviceID: seen[i].deviceID})
	}
	return out
}

// phoneStereoPeerInfo is a peer's model and id, from memory or its /info.
func (s *Server) phoneStereoPeerInfo(ctx context.Context, ip string) (phoneStereoSeen, bool) {
	s.phoneStereoInfoMu.Lock()
	got, ok := s.phoneStereoInfo[ip]
	s.phoneStereoInfoMu.Unlock()
	if ok && time.Since(got.at) < phoneStereoInfoTTL {
		return got, true
	}
	ictx, cancel := context.WithTimeout(ctx, phoneStereoReadBudget)
	defer cancel()
	info, err := s.fetchInfo(ictx, ip)
	if err != nil || strings.TrimSpace(info.Type) == "" {
		return phoneStereoSeen{}, false
	}
	got = phoneStereoSeen{deviceID: strings.TrimSpace(info.DeviceID), model: info.Type, at: time.Now()}
	s.phoneStereoInfoMu.Lock()
	if s.phoneStereoInfo == nil {
		s.phoneStereoInfo = map[string]phoneStereoSeen{}
	}
	s.phoneStereoInfo[ip] = got
	s.phoneStereoInfoMu.Unlock()
	return got, true
}

// phoneStereoKnownPartner reports whether ip may be paired with: a speaker in
// the peer list, or the one whose page is asking. The second is what makes
// "this speaker is the right one" work: the page then asks the LEFT speaker,
// which may never have seen its sister over mDNS.
func (s *Server) phoneStereoKnownPartner(ctx context.Context, r *http.Request, ip string) bool {
	if !isLANPeer(ip) {
		return false
	}
	if u, err := url.Parse(r.Header.Get("Origin")); err == nil && u.Hostname() == ip {
		return true
	}
	if s.peersFn == nil {
		return false
	}
	for _, p := range s.peersFn(ctx) {
		if pip, _ := fleetPeerAddr(p); pip == ip {
			return true
		}
	}
	return false
}

// phoneStereoPair makes this speaker LEFT and partner RIGHT.
func (s *Server) phoneStereoPair(ctx context.Context, w http.ResponseWriter, r *http.Request, partner, name string) {
	localIP := phoneStereoLocalIP(r)
	if partner == localIP || !s.phoneStereoKnownPartner(ctx, r, partner) {
		s.logger.Warn("stereo: refused a pairing from the phone page, the partner is not a known speaker", "partnerIP", partner, "from", r.RemoteAddr)
		phoneStereoRefuse(w, "unknown-partner", "the partner is not a speaker this one knows")
		return
	}
	st := s.phoneStereoStatus(ctx, localIP, false)
	if !st.CanPair {
		phoneStereoRefuse(w, st.Block, "this speaker cannot be paired now: "+st.Block)
		return
	}
	info, ok := s.phoneStereoPeerInfo(ctx, partner)
	if !ok {
		phoneStereoRefuse(w, "partner-"+stereoBlockNoAnswer, "the partner speaker did not answer")
		return
	}
	if !pairableModel.MatchString(info.model) {
		phoneStereoRefuse(w, "partner-"+stereoBlockModel, "only two SoundTouch 10 can be a stereo pair")
		return
	}
	// The firmware answers a second pairing with GROUP_ALREADY_EXISTS and the
	// pairing then clears the old pair on both speakers. Right for a leftover,
	// wrong for a pair somebody listens to, so that one is refused here. An
	// unreadable partner is refused too: nobody could say which it is.
	gctx, cancel := context.WithTimeout(ctx, phoneStereoReadBudget)
	g, err := s.fetchGroup(gctx, partner)
	cancel()
	if err != nil {
		phoneStereoRefuse(w, "partner-"+stereoBlockNoAnswer, "the partner speaker did not answer")
		return
	}
	if healthyPair(g) {
		phoneStereoRefuse(w, "partner-"+stereoBlockPair, "the partner speaker is already in a stereo pair")
		return
	}
	req := zoneFormReq{
		Master: zoneMemberReq{DeviceID: st.DeviceID, IP: localIP},
		Slaves: []zoneMemberReq{{DeviceID: info.deviceID, IP: partner}},
		Name:   clampRunes(name, 40), Stereo: true,
		from: r.RemoteAddr, ua: r.UserAgent(),
	}
	form := s.formZone
	if s.formZoneFn != nil {
		form = s.formZoneFn
	}
	writeZoneFormAnswer(w, form(ctx, req))
}

// clampRunes cuts s to at most n characters.
func clampRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// phoneStereoRecord writes the canonical pair record on the RIGHT half, what
// the desktop app does by relaying the master's document. Nothing is taken
// from the caller: both firmwares have to name this speaker and the other one,
// and the other one's has to call itself the master.
func (s *Server) phoneStereoRecord(ctx context.Context, w http.ResponseWriter) {
	if s.margeGroupSet == nil {
		http.Error(w, "marge group bridge not wired", http.StatusNotImplemented)
		return
	}
	if s.zones != nil {
		if z, ok := s.zones.Get(); ok && z.Stereo {
			// This speaker formed the pair, so it is LEFT and already holds
			// the canonical record.
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "nothing": true})
			return
		}
	}
	unconfirmed := func(why string) {
		s.logger.Info("stereo: pair record not written, the firmware does not confirm it", "why", why)
		phoneStereoRefuse(w, "not-confirmed", why)
	}
	st := s.phoneStereoStatus(ctx, "", false)
	if st.Pair == nil || !healthyPair(*st.Pair) || st.DeviceID == "" {
		unconfirmed("this speaker is in no stereo pair")
		return
	}
	var self, other boxapi.ZoneMember
	for _, m := range st.Pair.Members {
		if strings.EqualFold(m.DeviceID, st.DeviceID) {
			self = m
		} else {
			other = m
		}
	}
	if self.DeviceID == "" || other.DeviceID == "" || !isLANPeer(other.IP) {
		unconfirmed("the pair does not name this speaker and its partner")
		return
	}
	gctx, cancel := context.WithTimeout(ctx, phoneStereoReadBudget)
	theirs, err := s.fetchGroup(gctx, other.IP)
	cancel()
	if err != nil || !pairNames(theirs, self.DeviceID, other.DeviceID) || !strings.EqualFold(theirs.MasterDeviceID, other.DeviceID) {
		unconfirmed("the other speaker does not lead this pair")
		return
	}
	if err := s.margeGroupSet(marge.CanonicalGroupXML(theirs.Name, other.DeviceID, other.IP, self.DeviceID, self.IP)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.logger.Info("stereo: pair record written for the right half (phone page)", "master", other.DeviceID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// phoneStereoClear drops what this speaker still stores about a pair its
// firmware no longer has: the half the pair was not separated on keeps its
// record, and the LEFT one also the pair document that stops its power-on
// resume.
func (s *Server) phoneStereoClear(ctx context.Context, w http.ResponseWriter) {
	gctx, cancel := context.WithTimeout(ctx, phoneStereoReadBudget)
	g, err := s.fetchGroup(gctx, s.boxHost)
	cancel()
	if err != nil {
		phoneStereoRefuse(w, stereoBlockNoAnswer, "the speaker did not answer")
		return
	}
	if groupIsPair(g) {
		phoneStereoRefuse(w, stereoBlockPair, "the speaker still has its stereo pair")
		return
	}
	if s.margeGroupClear != nil {
		s.margeGroupClear("the pair was separated from the phone page")
	}
	s.dropStereoDocAfterFailure("the pair was separated on the other speaker")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
