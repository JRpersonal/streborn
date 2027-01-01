package webui

// Announcements on a whole group (#2007).
//
// POST /api/announce with "group":true plays the announcement on every speaker
// of the group this speaker is in, and each speaker puts back its own volume
// and what it played. The speakers of a group do not all hear an announcement
// the same way, and that decides who is sent what:
//
//   - The main speaker plays the clip itself, through the normal cycle
//     (runAnnouncement).
//   - A speaker in the main speaker's LIVE firmware group (a native multiroom
//     zone) already hears whatever the main speaker plays: the firmware sends
//     it the main speaker's audio. It is "carried". Pushing a clip of its own
//     at it would only fail, because a zone follower refuses a UPnP play of
//     its own ("Can't control member of group"), and its restore would then
//     stop it. Only its volume is set for the clip and put back after, when
//     the request asks for a volume.
//   - The other half of a stereo pair is carried the same way, and its
//     volume is left alone: the firmware levels a pair itself.
//   - Every other stored member (a mirror group, whose followers pull the
//     main speaker's radio stream and would not hear a clip; a member that is
//     asleep or plays something of its own right now) gets the clip pushed to
//     its own agent (POST /api/announce/clip) and runs the whole cycle there:
//     wake, clip, its own volume and its own resume or standby.
//
// A request that lands on a speaker that does not lead its group is handed to
// the speaker that does, so every member is reached from one place. The
// announcement is fetched only once, by the speaker that took the request:
// the clip itself travels, so a text is not sent to the TTS service once per
// room, and the rooms all play the same bytes.
//
// Timing: the main speaker starts its own cycle and the pushes at the same
// moment. A member starts its cycle as soon as its push arrives, so the rooms
// start within the time each speaker needs to stop what it plays (well under
// a second apart on a healthy network, more for a speaker that has to wake).
// It is not sample-synchronous and does not try to be.
//
// A member whose agent does not answer is skipped and named in the answer; it
// never holds the others up for longer than one push attempt per port.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/netutil"
	"github.com/JRpersonal/streborn/internal/zones"
)

// announceClip is one announcement as the speaker that took the request
// fetched it: the audio WITHOUT the silent lead-in (every speaker adds its
// own when it plays it), its MIME, the title and the volume asked for.
type announceClip struct {
	audio  []byte
	mime   string
	title  string
	volume int
}

// Statuses of one speaker in the group part of the answer.
const (
	// groupAnnouncePlaying: its own agent took the clip and plays it.
	groupAnnouncePlaying = "playing"
	// groupAnnounceCarried: it hears the main speaker's clip through the
	// firmware group or the stereo pair.
	groupAnnounceCarried = "carried"
	// groupAnnounceUnreachable: no agent answered on either port.
	groupAnnounceUnreachable = "unreachable"
	// groupAnnounceRefused: its agent answered, with a refusal.
	groupAnnounceRefused = "refused"
)

// groupAnnounceMember is one speaker in the answer's "group" part.
type groupAnnounceMember struct {
	DeviceID string `json:"deviceID,omitempty"`
	IP       string `json:"ip,omitempty"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
}

// groupAnnouncePlan says who plays what. Built by planGroupAnnouncement.
type groupAnnouncePlan struct {
	grouped bool
	stereo  bool
	// leaderIP and leaderID are set when this speaker does not lead its
	// group: the announcement goes to the speaker that does.
	leaderIP, leaderID string
	// carried hear this speaker's clip through the firmware.
	carried []boxapi.ZoneMember
	// pushed play the clip on their own agent.
	pushed []boxapi.ZoneMember
}

// planGroupAnnouncement decides the plan from this speaker's own deviceID,
// the stored group document, the live firmware zone (empty when it could not
// be read) and the stereo role. Pure, so every case is a table row.
func planGroupAnnouncement(selfID string, doc zones.Zone, hasDoc bool, live boxapi.Zone, pair StereoFollower) groupAnnouncePlan {
	var p groupAnnouncePlan
	selfID = strings.TrimSpace(selfID)
	if selfID == "" {
		return p // roles cannot be told without it
	}
	is := func(id string) bool { return strings.EqualFold(strings.TrimSpace(id), selfID) }
	switch {
	case live.Master != "" && !is(live.Master):
		// A follower of a live firmware group: its main speaker leads.
		p.grouped, p.leaderID, p.leaderIP = true, live.Master, live.SenderIP
		if p.leaderIP == "" && hasDoc && strings.EqualFold(doc.Master, live.Master) {
			p.leaderIP = doc.MasterIP
		}
		return p
	case pair.Follower && (!hasDoc || doc.Stereo || !is(doc.Master)):
		// The following half of a stereo pair, which does not lead a
		// multiroom group of its own (followerLeadsZone).
		p.grouped, p.stereo, p.leaderID, p.leaderIP = true, true, pair.MasterID, pair.MasterIP
		return p
	case hasDoc && doc.Master != "" && !is(doc.Master):
		// A stored member: its main speaker knows the whole group.
		p.grouped, p.stereo, p.leaderID, p.leaderIP = true, doc.Stereo, doc.Master, doc.MasterIP
		return p
	}
	if hasDoc && doc.Stereo {
		p.grouped, p.stereo = len(doc.Slaves) > 0, true
		for _, m := range doc.Slaves {
			p.carried = append(p.carried, boxapi.ZoneMember{DeviceID: m.DeviceID, IP: m.IP, Role: m.Role})
		}
		return p
	}
	seen := map[string]bool{}
	key := func(id, ip string) string {
		if id = strings.ToUpper(strings.TrimSpace(id)); id != "" {
			return id
		}
		return strings.TrimSpace(ip)
	}
	if is(live.Master) {
		for _, m := range live.Members {
			if is(m.DeviceID) {
				continue
			}
			seen[key(m.DeviceID, m.IP)] = true
			p.carried = append(p.carried, m)
		}
	}
	if hasDoc && is(doc.Master) {
		for _, m := range doc.Slaves {
			k := key(m.DeviceID, m.IP)
			if k == "" || seen[k] || is(m.DeviceID) {
				continue
			}
			seen[k] = true
			p.pushed = append(p.pushed, boxapi.ZoneMember{DeviceID: m.DeviceID, IP: m.IP, Role: m.Role})
		}
	}
	p.grouped = len(p.carried)+len(p.pushed) > 0
	return p
}

// groupAnnouncePlanNow reads what planGroupAnnouncement needs. The live zone
// is read over loopback with a short budget; a failed read leaves every
// stored member to be pushed, and a member that turns out to follow the live
// group says so itself (announceFollowerRefusal) and is reported carried.
func (s *Server) groupAnnouncePlanNow(ctx context.Context) groupAnnouncePlan {
	selfID := s.rejoinSelfDeviceID(ctx)
	var doc zones.Zone
	hasDoc := false
	if s.zones != nil {
		doc, hasDoc = s.zones.Get()
	}
	var live boxapi.Zone
	if s.boxHost != "" || s.fetchZoneFn != nil {
		lctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		z, err := s.fetchZone(lctx, s.boxHost)
		cancel()
		if err == nil {
			live = z
		}
	}
	return planGroupAnnouncement(selfID, doc, hasDoc, live, s.stereoFollower())
}

// groupAnnounceBudget bounds everything a group announcement waits for before
// it answers: the plan reads, the members' volume reads and the pushes. The
// time the clip itself takes to travel comes on top (groupAnnounceLimit).
const groupAnnounceBudget = 6 * time.Second

// announcePushAttempt bounds one push to one port of one member, without the
// time the clip takes to travel (announcePushLimit). It is also the whole time
// a member has to accept the connection, so one that is off is given up on as
// fast for a long clip as for a short one.
const announcePushAttempt = 3 * time.Second

const (
	// announcePushRate is the slowest transfer, in bytes a second, a push
	// waits for. A Portable takes about 600 KB/s (docs/FIRMWARE-NOTES.md), and
	// the members of a group share the sender's Wi-Fi.
	announcePushRate = 250 << 10
	// announceTransferMax caps the time one clip gets to travel.
	announceTransferMax = 27 * time.Second
)

// announceTransfer is how long a clip of size bytes may take to travel once.
func announceTransfer(size int) time.Duration {
	d := time.Duration(size) * time.Second / announcePushRate
	if d > announceTransferMax {
		d = announceTransferMax
	}
	return d
}

// announcePushLimit bounds one push of size bytes. A main speaker that is
// handed a group announcement answers only once it has sent the clip on, so
// there the clip travels twice.
func announcePushLimit(size int, group bool) time.Duration {
	d := announcePushAttempt + announceTransfer(size)
	if group {
		d += announceTransfer(size)
	}
	return d
}

// groupAnnounceLimit is groupAnnounceBudget for a clip of size bytes. It
// leaves room for the longest push, the hand-over to the main speaker.
func groupAnnounceLimit(size int) time.Duration {
	return groupAnnounceBudget + 2*announceTransfer(size)
}

// announceHopHeader marks a group announcement one speaker handed to its
// group's main speaker. The main speaker never hands it on again, so two
// speakers that disagree about who leads cannot pass it back and forth.
const announceHopHeader = "X-STR-Announce-Hop"

// announceToGroup plays clip on the group of this speaker and writes the
// answer. hop is set when another speaker handed it here.
func (s *Server) announceToGroup(w http.ResponseWriter, r *http.Request, clip announceClip, hop bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), groupAnnounceLimit(len(clip.audio)))
	defer cancel()
	plan := s.groupAnnouncePlanNow(ctx)
	if plan.leaderIP != "" || plan.leaderID != "" {
		if hop {
			// Handed here as the main speaker, yet this speaker thinks it
			// follows: play it here, and hand it on to nobody.
			s.logger.Warn("announce: a group announcement was handed here, but this speaker does not lead its group; playing it here only",
				"leader", plan.leaderIP)
			answer := s.startAnnouncement(clip, nil, false)
			answer["group"] = map[string]any{"grouped": true, "members": []groupAnnounceMember{}}
			writeJSON(w, http.StatusOK, answer)
			return
		}
		s.forwardGroupAnnouncement(ctx, w, clip, plan)
		return
	}
	if !plan.grouped {
		s.logger.Info("announce: a group announcement on a speaker that is not in a group, playing it here")
		answer := s.startAnnouncement(clip, nil, false)
		answer["group"] = map[string]any{"grouped": false, "members": []groupAnnounceMember{}}
		writeJSON(w, http.StatusOK, answer)
		return
	}
	members := make([]groupAnnounceMember, 0, len(plan.carried)+len(plan.pushed))
	for _, m := range plan.carried {
		members = append(members, groupAnnounceMember{DeviceID: m.DeviceID, IP: m.IP, Status: groupAnnounceCarried})
	}
	// The carried members' own levels, read before anything plays, so they
	// can be put back. A stereo pair levels itself and is left out.
	var carried *carriedVolumes
	if clip.volume > 0 && !plan.stereo && len(plan.carried) > 0 {
		carried = s.readCarriedVolumes(ctx, plan.carried, clip.volume)
	}
	pushed := make([]groupAnnounceMember, len(plan.pushed))
	var wg sync.WaitGroup
	for i, m := range plan.pushed {
		wg.Add(1)
		go func(i int, m boxapi.ZoneMember) {
			defer wg.Done()
			pushed[i] = groupMemberFromPush(m, s.pushAnnounceClip(ctx, m.IP, clip, false))
		}(i, m)
	}
	answer := s.startAnnouncement(clip, carried, true)
	wg.Wait()
	members = append(members, pushed...)
	s.logger.Info("announce: group announcement", "stereo", plan.stereo, "carried", len(plan.carried),
		"pushed", len(plan.pushed), "members", groupAnnounceLog(members))
	answer["group"] = map[string]any{"grouped": true, "stereo": plan.stereo, "members": members}
	writeJSON(w, http.StatusOK, answer)
}

// forwardGroupAnnouncement hands the clip to the group's main speaker, which
// plays it on the whole group, this speaker included. When the main speaker
// does not take it, this speaker plays it alone, unless it is the following
// half of a stereo pair, which cannot play anything of its own.
func (s *Server) forwardGroupAnnouncement(ctx context.Context, w http.ResponseWriter, clip announceClip, plan groupAnnouncePlan) {
	res := s.pushAnnounceClip(ctx, plan.leaderIP, clip, true)
	leader := groupMemberFromPush(boxapi.ZoneMember{DeviceID: plan.leaderID, IP: plan.leaderIP}, res)
	if leader.Status == groupAnnouncePlaying {
		s.logger.Info("announce: handed the group announcement to the group's main speaker", "leader", plan.leaderIP)
		answer := res.body
		answer["forwardedTo"] = plan.leaderIP
		writeJSON(w, http.StatusOK, answer)
		return
	}
	s.logger.Warn("announce: the group's main speaker did not take the group announcement",
		"leader", plan.leaderIP, "status", leader.Status, "detail", leader.Detail)
	if plan.stereo {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  "the main speaker of this stereo pair did not take the announcement",
			"code":   "group-leader-unreachable",
			"leader": plan.leaderIP, "detail": leader.Detail,
		})
		return
	}
	answer := s.startAnnouncement(clip, nil, false)
	answer["group"] = map[string]any{"grouped": true, "members": []groupAnnounceMember{leader}}
	writeJSON(w, http.StatusOK, answer)
}

// groupAnnounceLog is the member list for one log line.
func groupAnnounceLog(ms []groupAnnounceMember) string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.IP+"="+m.Status)
	}
	return strings.Join(out, ",")
}

// announcePushResult is a member agent's answer to a pushed clip: status 0
// and err set when no agent answered at all.
type announcePushResult struct {
	status int
	body   map[string]any
	err    error
}

// groupMemberFromPush turns a member agent's answer into its entry.
func groupMemberFromPush(m boxapi.ZoneMember, res announcePushResult) groupAnnounceMember {
	out := groupAnnounceMember{DeviceID: m.DeviceID, IP: m.IP}
	switch {
	case res.err != nil:
		out.Status, out.Detail = groupAnnounceUnreachable, res.err.Error()
	case res.status == http.StatusOK && res.body["ok"] == true:
		out.Status = groupAnnouncePlaying
	case res.status == http.StatusConflict && res.body["error"] == "box-grouped":
		// It follows a firmware group or a stereo pair right now, so it hears
		// the main speaker's clip.
		out.Status = groupAnnounceCarried
	case res.status == http.StatusOK || res.status == http.StatusNotFound:
		// An agent from before group announcements: its unknown path falls
		// through to the phone page.
		out.Status, out.Detail = groupAnnounceRefused, "the STR version on this speaker cannot play a group announcement yet"
	default:
		out.Status = groupAnnounceRefused
		if e, ok := res.body["error"].(string); ok && e != "" {
			out.Detail = e
		} else {
			out.Detail = fmt.Sprintf("HTTP %d", res.status)
		}
	}
	return out
}

// announcePeerClient is the client for the pushes: guarded at dial time like
// every request aimed at another speaker (boxGetPeer). Only the connection has
// a fixed limit here; each push brings its own (announcePushLimit).
var announcePeerClient = func() *http.Client {
	c := netutil.GuardedClient(announcePushAttempt)
	c.Timeout = 0
	return c
}()

// pushAnnounceClip posts clip to the agent of the speaker at ip, on either
// agent port (the chassis decides which one answers). group asks that agent
// to play it on its whole group: the hand-over to a group's main speaker.
func (s *Server) pushAnnounceClip(ctx context.Context, ip string, clip announceClip, group bool) announcePushResult {
	if s.announcePushFn != nil {
		return s.announcePushFn(ctx, ip, clip, group)
	}
	if !isLANPeer(ip) {
		return announcePushResult{err: errors.New("no LAN address known for this speaker")}
	}
	q := url.Values{}
	q.Set("title", clip.title)
	if clip.volume > 0 {
		q.Set("volume", strconv.Itoa(clip.volume))
	}
	if group {
		q.Set("group", "1")
	}
	client := announcePeerClient
	if s.announcePeerHTTP != nil {
		client = s.announcePeerHTTP
	}
	attempt := func(port string) (announcePushResult, error) {
		actx, cancel := context.WithTimeout(ctx, announcePushLimit(len(clip.audio), group))
		defer cancel()
		req, err := http.NewRequestWithContext(actx, http.MethodPost,
			"http://"+net.JoinHostPort(ip, port)+"/api/announce/clip?"+q.Encode(), bytes.NewReader(clip.audio))
		if err != nil {
			return announcePushResult{}, err
		}
		req.Header.Set("Content-Type", clip.mime)
		if group {
			req.Header.Set(announceHopHeader, "1")
		}
		resp, err := client.Do(req)
		if err != nil {
			return announcePushResult{}, err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		out := map[string]any{}
		_ = json.Unmarshal(b, &out)
		if resp.StatusCode == http.StatusOK {
			s.noteAgentPort(ip, port)
		}
		return announcePushResult{status: resp.StatusCode, body: out}, nil
	}
	var lastErr error
	for _, port := range s.agentPorts(ip) {
		res, err := attempt(port)
		if err == nil {
			return res
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no agent answered")
	}
	return announcePushResult{err: lastErr}
}

// handleAnnounceClip plays an announcement whose audio is the request body
// (POST /api/announce/clip?title=...&volume=N, Content-Type audio/...). It is
// how the speaker that took a group announcement hands the clip to the other
// speakers, and an app can use it to play a clip it has in hand without
// serving it. With group=1 it is played on the whole group, as POST
// /api/announce with "group":true. LAN only.
func (s *Server) handleAnnounceClip(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	if s.renderer == nil || s.boxHost == "" {
		http.Error(w, "box not configured", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	volume := 0
	if v := strings.TrimSpace(q.Get("volume")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 100 {
			http.Error(w, "volume must be 1-100", http.StatusBadRequest)
			return
		}
		volume = n
	}
	audio, err := io.ReadAll(io.LimitReader(r.Body, maxAnnounceBytes+1))
	if err != nil {
		http.Error(w, "could not read the clip", http.StatusBadRequest)
		return
	}
	if len(audio) == 0 {
		http.Error(w, "the clip is empty", http.StatusBadRequest)
		return
	}
	if len(audio) > maxAnnounceBytes {
		http.Error(w, "announcement too large", http.StatusRequestEntityTooLarge)
		return
	}
	title := announceTitle(strings.TrimSpace(q.Get("title")))
	if title == "" {
		title = "Announcement"
	}
	audio, mime, err := playableAnnounceClip(s.logger, audio, announceClipMime(r.Header.Get("Content-Type")))
	if err != nil {
		code := http.StatusUnsupportedMediaType
		if errors.Is(err, errAnnounceWAVTooLong) {
			code = http.StatusRequestEntityTooLarge
		}
		http.Error(w, err.Error(), code)
		return
	}
	clip := announceClip{audio: audio, mime: mime, title: title, volume: volume}
	if q.Get("group") == "1" {
		s.announceToGroup(w, r, clip, r.Header.Get(announceHopHeader) == "1")
		return
	}
	if ref := s.announceFollowerRefusal(r.Context()); ref != nil {
		writePlayRefusal(w, ref)
		return
	}
	writeJSON(w, http.StatusOK, s.startAnnouncement(clip, nil, false))
}

// announceClipMime is the MIME of a posted clip: the request's audio type,
// audio/mpeg for anything that does not name a known one.
func announceClipMime(ct string) string {
	if mt := announceAudioType(ct); mt != "" {
		return mt
	}
	return "audio/mpeg"
}

// announceFollowerRefusal refuses a clip on a speaker that follows a group
// right now, with the 409 box-grouped every play path answers there: the
// following half of a stereo pair, or a follower of a live firmware group.
// Such a speaker hears its main speaker's clip already, and one of its own
// would be refused by its firmware and its restore would then stop it.
func (s *Server) announceFollowerRefusal(ctx context.Context) *playRefusal {
	if ref := s.stereoFollowerRefusal(); ref != nil {
		return ref
	}
	if s.boxHost == "" && s.fetchZoneFn == nil {
		return nil
	}
	selfID := s.rejoinSelfDeviceID(ctx)
	if selfID == "" {
		return nil
	}
	zctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	z, err := s.fetchZone(zctx, s.boxHost)
	cancel()
	if err != nil || z.Master == "" || strings.EqualFold(z.Master, selfID) {
		return nil
	}
	s.logger.Info("announce: this speaker follows a live group, its main speaker's clip reaches it; not playing one of its own",
		"master", z.Master)
	return jsonRefusal(http.StatusConflict, map[string]any{
		"error": "box-grouped", "master": z.Master, "masterIP": z.SenderIP,
	})
}

// carriedVolume is a carried member and the level it had before the clip.
type carriedVolume struct {
	ip   string
	prev int
}

// carriedVolumes are the levels of the carried members for one clip: set to
// volume while the main speaker's clip plays and put back after.
type carriedVolumes struct {
	volume  int
	members []carriedVolume
}

// readCarriedVolumes reads every carried member's level in parallel. A member
// whose level cannot be read is left alone for the whole clip: without its
// level there is nothing to put back.
func (s *Server) readCarriedVolumes(ctx context.Context, ms []boxapi.ZoneMember, volume int) *carriedVolumes {
	out := &carriedVolumes{volume: clampVolume(volume)}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, m := range ms {
		if _, ok := lanPeerAddr(m.IP); !ok {
			continue
		}
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			v, err := s.readMemberVolume(rctx, ip)
			cancel()
			if err != nil {
				s.logger.Info("announce: could not read a group member's volume, leaving it as it is", "member", ip, "err", err)
				return
			}
			mu.Lock()
			out.members = append(out.members, carriedVolume{ip: ip, prev: v.Target})
			mu.Unlock()
		}(m.IP)
	}
	wg.Wait()
	return out
}

// raise sets every carried member to the announcement volume. nil-safe.
func (c *carriedVolumes) raise(ctx context.Context, s *Server) {
	if c == nil {
		return
	}
	c.write(ctx, s, func(carriedVolume) int { return c.volume }, "announcement")
}

// restore puts every carried member's own level back. nil-safe.
func (c *carriedVolumes) restore(ctx context.Context, s *Server) {
	if c == nil {
		return
	}
	c.write(ctx, s, func(m carriedVolume) int { return m.prev }, "restore")
}

func (c *carriedVolumes) write(ctx context.Context, s *Server, level func(carriedVolume) int, what string) {
	var wg sync.WaitGroup
	for _, m := range c.members {
		addr, ok := lanPeerAddr(m.ip)
		if !ok {
			continue
		}
		wg.Add(1)
		go func(m carriedVolume) {
			defer wg.Done()
			wctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			if err := s.setMemberVolume(wctx, addr, level(m)); err != nil {
				s.logger.Warn("announce: a group member's volume could not be set", "member", m.ip, "what", what, "err", err)
			}
		}(m)
	}
	wg.Wait()
}
