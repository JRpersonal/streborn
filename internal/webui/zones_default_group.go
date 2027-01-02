package webui

// The permanent ("default") group. A firmware zone dies with every reboot and
// every standby, and the persisted zone document (internal/zones) so far fed
// only the guarded mirror re-push and an opt-in native tick that stayed off
// (zoneReconcileEnabled). This file makes the document what users keep asking
// for (#70; mail 2026-08-04; again 2026-08-26): the group the user formed IS
// the default group, and whenever its master starts music, the master re-forms
// it and wakes the stored members.
//
// The trigger is the play kick (kickMirrorAfterPlay), never a timer: an idle
// fleet is never touched, and the objection that killed the periodic native
// re-assert (solo speakers dragged back into the group every five minutes,
// Albrecht/Michal 2026-06-19) is answered by classifyMemberForRejoin below: a
// member that is deliberately playing its own source, or that belongs to
// another group, stays out. Dissolving the group deletes the document, which
// is the opt-out. Waking members on a play is sanctioned by design (Jens,
// 2026-08-26); preventing their later standby stays forbidden
// (feedback_never_prevent_deep_sleep) and nothing here holds a member awake.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

// rejoinAction is what the play-triggered re-form does with one stored member.
type rejoinAction int

const (
	rejoinJoin            rejoinAction = iota // idle, or already ours: goes (back) into the zone
	rejoinWake                                // standby: wake it first, then join
	rejoinSkipSolo                            // deliberately playing its own source: leave it alone
	rejoinSkipOtherZone                       // grouped under another master: not ours to take
	rejoinSkipUnreachable                     // not answering: nothing to do this round
	rejoinSkipSwitchedOff                     // switched off while it was being woken: stays off
)

func (a rejoinAction) String() string {
	switch a {
	case rejoinJoin:
		return "join"
	case rejoinWake:
		return "wake+join"
	case rejoinSkipSolo:
		return "skip-solo"
	case rejoinSkipOtherZone:
		return "skip-other-zone"
	case rejoinSkipSwitchedOff:
		return "skip-switched-off"
	default:
		return "skip-unreachable"
	}
}

// classifyMemberForRejoin decides from a member's own now_playing (source +
// play status) and its own zone master. Pure function: this is the decision
// the old periodic re-assert got wrong when it dragged solo players back.
//
// playKick says the master was just started by somebody on purpose. Then a
// member playing on its own joins too: starting the main speaker of a
// permanent group means "the whole group", and leaving a playing member out
// looked like the group had lost it (#1576). Every path without that intent
// (the periodic check, the re-form after a member reboots) keeps the solo
// player out, which is what #342 was about. A member grouped under another
// master stays out in every case.
func classifyMemberForRejoin(npSource, playStatus, memberZoneMaster, ourMaster string, playKick bool) rejoinAction {
	if npSource == "" {
		return rejoinSkipUnreachable
	}
	if npSource == "STANDBY" {
		return rejoinWake
	}
	if memberZoneMaster != "" {
		if memberZoneMaster == ourMaster {
			return rejoinJoin // already (partly) ours; the re-assert repairs it
		}
		return rejoinSkipOtherZone
	}
	// Standalone. Actually rendering audio means somebody chose that on
	// purpose; a source that merely sits selected but stopped is idle enough.
	if !playKick && (playStatus == "PLAY_STATE" || playStatus == "BUFFERING_STATE") {
		return rejoinSkipSolo
	}
	return rejoinJoin
}

// Seams for the tests: every real implementation reaches a speaker on a fixed
// port, which a test server on a random port can never be (same pattern as
// hushforupload.go and dissolvestragglers.go). A test installs the rejoin*Fn
// fields on its own Server; nil is production.

// rejoinReadNowPlaying reads what a member (or the master) plays right now.
func (s *Server) rejoinReadNowPlaying(ctx context.Context, ip string) nowPlayingSnapshot {
	if s.rejoinReadNowPlayingFn != nil {
		return s.rejoinReadNowPlayingFn(ctx, ip)
	}
	return fetchNowPlaying(ctx, ip)
}

// rejoinReadZoneMaster reads which master a member's firmware names, or ""
// when it names none or does not answer.
func (s *Server) rejoinReadZoneMaster(ctx context.Context, ip string) string {
	if s.rejoinReadZoneMasterFn != nil {
		return s.rejoinReadZoneMasterFn(ctx, ip)
	}
	z, err := boxapi.New(ip).GetZone(ctx)
	if err != nil {
		return ""
	}
	return z.Master
}

// rejoinWakeMember wakes a member through its own agent (wakeMemberAgentAt),
// for a /setZone that follows the moment the wake answers. False when the member
// was switched off while it woke, so it stays out of the group.
func (s *Server) rejoinWakeMember(ctx context.Context, ip string, logger *slog.Logger) bool {
	if s.rejoinWakeMemberFn != nil {
		s.rejoinWakeMemberFn(ctx, ip, logger)
		return true
	}
	return s.wakeMemberAgentAt(ctx, wakeMemberClient, ip, logger, memberWakePath)
}

// wakeForRejoin wakes a sleeping member and says what to do with it then.
func (s *Server) wakeForRejoin(ctx context.Context, ip string) rejoinAction {
	woken := s.rejoinWakeMember(ctx, ip, s.logger)
	s.noteMemberSwitchedOff(ip, !woken)
	if !woken {
		return rejoinSkipSwitchedOff
	}
	return rejoinJoin
}

// mirrorWakeMember wakes a member of a mirror group, which no /setZone
// follows: the mirror pass re-points it over UPnP, and only when it is idle.
// So it gets the full quiet wake that stops its resumed station first, not
// the zone-join one. Same test seam as rejoinWakeMember.
func (s *Server) mirrorWakeMember(ctx context.Context, ip string, logger *slog.Logger) {
	if s.rejoinWakeMemberFn != nil {
		s.rejoinWakeMemberFn(ctx, ip, logger)
		return
	}
	s.wakeMemberAgentAt(ctx, wakeMemberClient, ip, logger, memberWakePathNoJoin)
}

// rejoinLiveZone reads the master's live /getZone.
func (s *Server) rejoinLiveZone(ctx context.Context, host string) (boxapi.Zone, error) {
	if s.rejoinLiveZoneFn != nil {
		return s.rejoinLiveZoneFn(ctx, host)
	}
	return boxapi.New(host).GetZone(ctx)
}

// rejoinReadAgentUptime is how long the member's agent has been up, in
// seconds, or -1 when it does not answer. It tells a member that just
// rebooted (and therefore sits in standby through no choice of anyone)
// from one somebody switched off on purpose.
func (s *Server) rejoinReadAgentUptime(ctx context.Context, ip string) int {
	if s.rejoinReadAgentUptimeFn != nil {
		return s.rejoinReadAgentUptimeFn(ctx, ip)
	}
	return s.readAgentUptime(ctx, ip)
}

// rejoinSetZone drives the master's /setZone with the given members.
func (s *Server) rejoinSetZone(ctx context.Context, host string, master boxapi.ZoneMember, slaves []boxapi.ZoneMember) error {
	if s.rejoinSetZoneFn != nil {
		return s.rejoinSetZoneFn(ctx, host, master, slaves)
	}
	return boxapi.New(host).SetZone(ctx, master, slaves)
}

// rejoinSelfDeviceID is this speaker's own deviceID as its firmware reports
// it, or "" when /info does not answer.
func (s *Server) rejoinSelfDeviceID(ctx context.Context) string {
	if s.rejoinSelfDeviceIDFn != nil {
		return s.rejoinSelfDeviceIDFn(ctx)
	}
	if s.boxHost == "" {
		return ""
	}
	return s.localDeviceID(ctx, boxapi.New(s.boxHost), "")
}

// wakeMemberAgentAt wakes one stored member through its own agent
// (POST /api/box/wake, the same TAP wake the desktop app uses when enrolling a
// switched-off member, #70), asking with path (memberWakePath or
// memberWakePathNoJoin). The chassis decides the agent port, so both are
// tried; waking an already-awake box is a fast no-op on the member side.
// Returns false only when the member's agent says it was switched off while it
// woke (409, handleBoxWake). The other port is not asked then, nor after a
// timeout once the request went out: it leads to the same agent, and a second
// request would be a new wake. A port that never took the connection (a
// SoundTouch 10 may drop :17008) was not asked, so the other one still is.
func (s *Server) wakeMemberAgentAt(ctx context.Context, client *http.Client, ip string, logger *slog.Logger, path string) bool {
	start := time.Now()
	for _, port := range s.agentPorts(ip) {
		// quietifasleep=1: the member mutes itself for the wake and stops what
		// its firmware resumes, so the room does not get every member's own
		// last station for a few seconds before the zone takes over - but only
		// if it was asleep. The older spelling (quiet=1) is honoured by v0.9.74
		// and v0.9.75 without that condition, so a member of this group that is
		// already playing would be muted and stopped by its own re-form. An
		// agent that does not know this key does the plain wake instead.
		//
		var asked atomic.Bool
		trace := &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { asked.Store(true) }}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost,
			"http://"+net.JoinHostPort(ip, port)+path, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if ne := net.Error(nil); errors.As(err, &ne) && ne.Timeout() && asked.Load() {
			break // the agent may still be waking the speaker
		}
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			s.noteAgentPort(ip, port)
			logger.Info("default group: member woken for the group", "ip", ip, "port", port,
				"tookMs", time.Since(start).Milliseconds())
			return true
		}
		if resp.StatusCode == http.StatusConflict {
			logger.Info("default group: member was switched off while it was being woken, leaving it out", "ip", ip, "port", port)
			return false
		}
	}
	// Not fatal: an old agent without /api/box/wake still joins the zone once
	// the firmware pulls it in, it just starts silent until used (#70).
	logger.Info("default group: member wake not confirmed, joining it anyway", "ip", ip)
	return true
}

// memberWakePath is the wake the main speaker of a permanent group asks a
// member for before its /setZone: quiet if it was asleep, with the zone join
// to follow at once.
//
// zonejoin=1 lets the member skip the self-wake grace (nothing was pressed
// over there) and answer without watching its resumed station for 5 s; the
// join replaces that station (wakeJoinFollows). Those two waits were 7 of the
// ~10 s a member took to join after the main speaker was switched on
// (2026-11-26). An agent that does not know the key does the full quiet wake
// as before.
//
// memberWakePathNoJoin is the same wake without the key, for the mirror group,
// which no /setZone follows (mirrorWakeMember).
const (
	memberWakePath       = "/api/box/wake?quietifasleep=1&zonejoin=1"
	memberWakePathNoJoin = "/api/box/wake?quietifasleep=1"
)

// wakeMemberClient allows the full WakeAndWait on the member side (up to ~10 s)
// without stalling forever on a dead address.
var wakeMemberClient = &http.Client{Timeout: 12 * time.Second}

// defaultGroupFormCooldown keeps repeated play kicks (a user zapping through
// presets) from driving the firmware with back-to-back setZone rounds.
const defaultGroupFormCooldown = 30 * time.Second

// groupMemberFirmwareID reads the SoundTouch deviceID a speaker's own firmware
// reports at ip, or "" when it does not answer. A seam for the tests.
var groupMemberFirmwareID = func(ctx context.Context, ip string) string {
	ictx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	info, err := boxapi.New(ip).GetInfo(ictx)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(info.DeviceID)
}

// refreshGroupIPs finds members whose stored address no longer answers as that
// member and looks for them among the speakers the agent knows, returning z
// with the current addresses (and storing them). A member the router gave a
// new address was otherwise skipped as unreachable on every play from then on
// (#2006: "ST10 ungroups", mesh, DHCP renewal).
//
// The match is by the deviceID each speaker's FIRMWARE reports, read from its
// /info, never by the peer list's deviceID: on a two-chip chassis the list
// carries the Wi-Fi chip's MAC while the group stores the SoundTouch ID (the
// field test of the first version of this fix on 2026-11-20: a SoundTouch 10
// listed under one MAC while its firmware reported the other, so nothing
// ever matched). Only peers
// that answered the last sweep are asked, all at once, two seconds each.
func (s *Server) refreshGroupIPs(z zones.Zone) zones.Zone {
	if s.cachedPeersFn == nil || len(z.Slaves) == 0 {
		return z
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	missing := map[string]bool{}
	for _, m := range z.Slaves {
		if m.DeviceID == "" {
			continue
		}
		if id := groupMemberFirmwareID(ctx, m.IP); m.IP == "" || !strings.EqualFold(id, m.DeviceID) {
			missing[strings.ToUpper(m.DeviceID)] = true
		}
	}
	if len(missing) == 0 {
		return z
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		fresh = map[string]string{}
	)
	for _, p := range s.cachedPeersFn() {
		if !p.Reachable || p.IP == "" {
			continue
		}
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			if id := strings.ToUpper(groupMemberFirmwareID(ctx, ip)); id != "" && missing[id] {
				mu.Lock()
				fresh[id] = ip
				mu.Unlock()
			}
		}(p.IP)
	}
	wg.Wait()
	nz, n := zones.ApplyIPs(z, fresh)
	if n == 0 {
		return z
	}
	for i, m := range nz.Slaves {
		if m.IP != z.Slaves[i].IP {
			s.logger.Info("group: member has a new address, using it", "deviceID", m.DeviceID, "was", z.Slaves[i].IP, "now", m.IP)
		}
	}
	if s.zones != nil {
		if _, err := s.zones.RefreshIPs(fresh); err != nil {
			s.logger.Warn("group: could not store the new member addresses", "err", err)
		}
	}
	return nz
}

// formDefaultGroupOnPlay re-forms the persisted group because this master just
// started music. Wakes stored members in parallel, skips members that are
// deliberately elsewhere, then one native setZone when the live zone does not
// already carry every qualifying member.
func (s *Server) formDefaultGroupOnPlay(z zones.Zone) {
	if !z.Permanent {
		// Opt-in (Jens, 2026-08-26): a group formed without the permanent
		// choice keeps the old behaviour, nothing re-forms or wakes on play.
		return
	}
	// The cooldown is only looked at here, not stamped: a kick whose master
	// turns out not to be playing (a Spotify start that first failed with
	// INVALID_SOURCE and plays on the retry seconds later) must not burn the
	// window the real start's kick needs. Before this, that retry's kick
	// landed inside the cooldown and the group never formed (#1353).
	s.defaultFormMu.Lock()
	since := time.Since(s.lastDefaultFormAt)
	s.defaultFormMu.Unlock()
	if since < defaultGroupFormCooldown {
		// Logged: a skipped re-form used to leave no trace at all, and a member
		// that stayed behind read as a bug with no cause in the bundle.
		s.logger.Info("default group: formed moments ago, not forming again",
			"sinceMs", since.Milliseconds(), "cooldownMs", defaultGroupFormCooldown.Milliseconds())
		return
	}

	if s.playKickWaitsForClip() {
		return // a kick from before the clip
	}

	// Own context: member wakes legitimately take ~10 s each (in parallel),
	// and the kick that got us here has long returned.
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Second gate, on the master's own live state: whatever the kick was
	// read from, nobody is woken unless this speaker is audibly playing right
	// now. The kick runs seconds after the event, so a real start is in
	// PLAY_STATE by then; a source flip in STOP_STATE (a reboot re-registering
	// its presets) is not. Without this the whole group woke, and every
	// member resumed its last station, at 03:28 after a fleet update
	// (2026-09-06).
	if np := s.rejoinReadNowPlaying(ctx, s.boxHost); np.PlayStatus != "PLAY_STATE" && np.PlayStatus != "BUFFERING_STATE" {
		s.logger.Info("default group: master is not playing, leaving the members alone",
			"source", np.Source, "playStatus", np.PlayStatus)
		return
	}
	// The master plays: claim the cooldown now, re-checked under the lock so
	// two kicks that passed the gate together still drive one round only.
	s.defaultFormMu.Lock()
	if time.Since(s.lastDefaultFormAt) < defaultGroupFormCooldown {
		s.defaultFormMu.Unlock()
		return
	}
	s.lastDefaultFormAt = time.Now()
	s.defaultFormMu.Unlock()
	s.defaultFormRound.Add(1)

	type verdict struct {
		m     zones.Member
		act   rejoinAction
		woken bool
	}
	verdicts := make([]verdict, len(z.Slaves))
	var wg sync.WaitGroup
	for i, m := range z.Slaves {
		wg.Add(1)
		go func(i int, m zones.Member) {
			defer wg.Done()
			mctx, mcancel := context.WithTimeout(ctx, 20*time.Second)
			defer mcancel()
			np := s.rejoinReadNowPlaying(mctx, m.IP)
			act := classifyMemberForRejoin(np.Source, np.PlayStatus, s.rejoinReadZoneMaster(mctx, m.IP), z.Master, true)
			woken := act == rejoinWake
			if woken {
				act = s.wakeForRejoin(mctx, m.IP)
			}
			verdicts[i] = verdict{m: m, act: act, woken: woken && act == rejoinJoin}
		}(i, m)
	}
	wg.Wait()

	joiners := make([]boxapi.ZoneMember, 0, len(z.Slaves))
	var woken []string
	for _, v := range verdicts {
		if v.woken {
			woken = append(woken, v.m.IP)
		}
		s.logger.Info("default group: member classified", "ip", v.m.IP, "action", v.act.String())
		if v.act == rejoinJoin {
			joiners = append(joiners, boxapi.ZoneMember{DeviceID: v.m.DeviceID, IP: v.m.IP})
		}
	}
	if len(joiners) == 0 {
		return
	}
	master := boxapi.ZoneMember{DeviceID: z.Master, IP: z.MasterIP}
	// A stereo pair is one member, by its pair master: never half of it on its
	// own (zoneformpairs.go).
	joiners = s.pairUnitJoiners(ctx, master, joiners)
	// Already complete? Then the firmware is left alone.
	if live, err := s.rejoinLiveZone(ctx, s.boxHost); err == nil && zoneCarries(live, z.Master, joiners) {
		return
	}
	if s.defaultGroupSwitchedOff(started) || s.defaultGroupOvertaken(ctx, true, started) || s.defaultGroupOpened(z.Master) {
		// No group was formed, so the next play must not run into the cooldown.
		s.defaultFormMu.Lock()
		s.lastDefaultFormAt = time.Time{}
		s.defaultFormMu.Unlock()
		s.putWokenMembersBack(woken)
		return
	}
	if err := s.rejoinSetZone(ctx, s.boxHost, master, joiners); err != nil {
		s.logger.Warn("default group: re-form on play failed", "err", err, "members", len(joiners))
		return
	}
	s.logger.Info("default group: re-formed on play", "members", len(joiners))
	s.holdDefaultGroupOnce(master, joiners)
}

// defaultGroupOpened is the last look at the record before a /setZone nobody
// asked for by name: waking the members takes up to 20 s, and meanwhile somebody
// may have opened the lock on the group of master, or formed another one.
func (s *Server) defaultGroupOpened(master string) bool {
	if s.zones == nil {
		return false
	}
	if z, ok := s.zones.Get(); ok && z.Permanent && strings.EqualFold(z.Master, master) {
		return false
	}
	s.logger.Info("default group: it is no longer the permanent group, not forming it")
	return true
}

// holdDefaultGroupOnce checks once, shortly after a re-form, that the zone still
// carries the members it was formed with, and forms it one more time when it
// does not. Only once: a member that keeps falling out has a reason of its own,
// and driving the firmware in a loop would only hide it. The master must still
// be playing, or the user has moved on and the group is left as it is. The
// wait before the look is on the zone clock (zoneTiming.defaultGroupHoldCheckAfter).
func (s *Server) holdDefaultGroupOnce(master boxapi.ZoneMember, joiners []boxapi.ZoneMember) {
	time.Sleep(s.zoneTimes().defaultGroupHoldCheckAfter)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	live, err := s.rejoinLiveZone(ctx, s.boxHost)
	if err != nil {
		// Unreadable is not evidence the group fell apart.
		return
	}
	if zoneCarries(live, master.DeviceID, joiners) {
		return
	}
	if np := s.rejoinReadNowPlaying(ctx, s.boxHost); np.PlayStatus != "PLAY_STATE" && np.PlayStatus != "BUFFERING_STATE" {
		s.logger.Info("default group: the zone fell apart after forming, but the master stopped playing, leaving it",
			"source", np.Source, "playStatus", np.PlayStatus)
		return
	}
	if s.clipOnIdleSpeaker() {
		return // what plays is a clip, the play that formed the group is over
	}
	if s.defaultGroupOpened(master.DeviceID) {
		return
	}
	s.logger.Warn("default group: the zone fell apart right after forming, forming it once more",
		"liveMaster", live.Master, "liveMembers", len(live.Members), "members", len(joiners))
	if err := s.rejoinSetZone(ctx, s.boxHost, master, joiners); err != nil {
		s.logger.Warn("default group: forming it once more failed", "err", err, "members", len(joiners))
		return
	}
	s.logger.Info("default group: formed once more after it fell apart", "members", len(joiners))
}

// zoneCarries reports whether live is led by master and holds every joiner.
func zoneCarries(live boxapi.Zone, master string, joiners []boxapi.ZoneMember) bool {
	if live.Master != master {
		return false
	}
	have := make(map[string]bool, len(live.Members))
	for _, m := range live.Members {
		have[m.DeviceID] = true
	}
	for _, j := range joiners {
		if !have[j.DeviceID] {
			return false
		}
	}
	return true
}

// wakeStoredMembersForPlay wakes every stored member that reports STANDBY, in
// parallel, and returns once they answered or timed out. The mirror pass that
// follows then re-points the just-woken members in the same round. Members
// that are awake, busy or unreachable are left exactly as they are.
func (s *Server) wakeStoredMembersForPlay(z zones.Zone) {
	if !z.Permanent {
		return // opt-in, see formDefaultGroupOnPlay
	}
	// Stamping up front is fine here, unlike formDefaultGroupOnPlay: there is
	// no master-playing gate after it that could bail, and a kick skipped by
	// the cooldown loses nothing because the mirror pass that follows runs
	// regardless and the members woken by the earlier kick are awake already.
	s.defaultFormMu.Lock()
	if time.Since(s.lastDefaultFormAt) < defaultGroupFormCooldown {
		s.defaultFormMu.Unlock()
		return
	}
	s.lastDefaultFormAt = time.Now()
	s.defaultFormMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, m := range z.Slaves {
		wg.Add(1)
		go func(m zones.Member) {
			defer wg.Done()
			mctx, mcancel := context.WithTimeout(ctx, 20*time.Second)
			defer mcancel()
			if s.rejoinReadNowPlaying(mctx, m.IP).Source == "STANDBY" {
				s.mirrorWakeMember(mctx, m.IP, s.logger)
			}
		}(m)
	}
	wg.Wait()
}

// KickDefaultGroup is the exported play trigger for callers outside the
// package (the gabbo handler firing on a hardware-key or Connect start). The
// firmware's play edge means the speaker already plays, so a native permanent
// group re-forms after a short wait (kickDefaultGroupOnPlayEdge); every other
// group keeps the debounce of an app-driven play.
func (s *Server) KickDefaultGroup() { s.kickDefaultGroupOnPlayEdge() }

// groupFormHushWindow covers one whole alarm fire: the wake (alarmWakeTimeout,
// 20 s), during which the FIRMWARE's own power-on resume of yesterday's station
// already reports a play start over gabbo, then the recall, the box actually
// starting, and the 6 s the kick itself waits before it is sent.
//
// A window rather than something exact because there is nothing to be exact
// with: the firmware's event says only "this speaker started playing", with no
// indication of what started it, and the resume above fires it before the alarm
// has recalled anything. The cost is that a play the USER starts inside the same
// window is not auto-formed either; it comes back on their next play or on the
// five-minute reconcile tick.
const groupFormHushWindow = 90 * time.Second

// hushGroupForm suppresses the play-triggered group re-form for d. It does not
// touch the stored group in any way: the document is not read, written or
// dissolved, and the group forms again as usual once the window passes.
func (s *Server) hushGroupForm(d time.Duration) {
	s.groupFormHushUntil.Store(time.Now().Add(d).UnixNano())
}

// groupFormHushed reports whether a hush is in force right now.
func (s *Server) groupFormHushed() bool {
	until := s.groupFormHushUntil.Load()
	return until != 0 && time.Now().UnixNano() < until
}

// readAgentUptime asks a member's agent for its uptime on either agent port.
func (s *Server) readAgentUptime(ctx context.Context, ip string) int {
	for _, port := range s.agentPorts(ip) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(ip, port)+"/api/agent/version", nil)
		if err != nil {
			continue
		}
		resp, err := rejoinVersionClient.Do(req)
		if err != nil {
			continue
		}
		var v struct {
			UptimeSec string `json:"uptimeSec"`
		}
		err = json.NewDecoder(resp.Body).Decode(&v)
		resp.Body.Close()
		if err != nil {
			continue
		}
		if n, err := strconv.Atoi(v.UptimeSec); err == nil {
			s.noteAgentPort(ip, port)
			return n
		}
	}
	return -1
}

var rejoinVersionClient = &http.Client{Timeout: 4 * time.Second}

// rejoinFreshBootWindow is how long after a member's agent started its standby
// still counts as "just rebooted" rather than "switched off by someone". A
// speaker rebooted by an update, a power cut or a watchdog comes up in standby
// and is taken back into the group; one that has been up for an hour and sits
// in standby was put there, and is left alone.
const rejoinFreshBootWindow = 10 * time.Minute

// rejoinMissingMembers takes stored members back into a LIVE permanent group
// that lost them: the master is playing, the firmware zone lists fewer members
// than the document, and the missing ones are either idle or freshly rebooted.
// Runs on the periodic zone tick, so a member that rebooted for an update, or
// that lost the zone with a Wi-Fi hiccup, is back within minutes without the
// user pressing anything (Jens, 2026-09-06: a fleet update dropped the
// members one after another and they stayed out until the next play).
//
// What it deliberately does NOT do: wake a member that somebody switched off
// (standby with a long agent uptime), pull in a member playing its own source
// or grouped elsewhere (classifyMemberForRejoin), or touch anything while the
// master is silent. A zone that is gone altogether (a lone follower rebooted)
// is reformAfterMemberReboot's case. Returns true when a setZone was driven.
func (s *Server) rejoinMissingMembers(ctx context.Context, z zones.Zone) bool {
	if !z.Permanent || z.Stereo || len(z.Slaves) == 0 || s.boxHost == "" {
		return false
	}
	started := time.Now()
	live, err := s.rejoinLiveZone(ctx, s.boxHost)
	if err != nil || !strings.EqualFold(live.Master, z.Master) {
		return false // not leading a live zone right now: the play kick owns that case
	}
	have := make(map[string]boxapi.ZoneMember, len(live.Members))
	for _, m := range live.Members {
		have[strings.ToUpper(m.DeviceID)] = m
	}
	var missing []zones.Member
	for _, m := range z.Slaves {
		if _, ok := have[strings.ToUpper(m.DeviceID)]; !ok && m.IP != "" {
			missing = append(missing, m)
		}
	}
	if len(missing) == 0 {
		return false
	}
	if np := s.rejoinReadNowPlaying(ctx, s.boxHost); np.PlayStatus != "PLAY_STATE" && np.PlayStatus != "BUFFERING_STATE" {
		return false // nothing to bring anyone back to
	}
	joiners := make([]boxapi.ZoneMember, 0, len(live.Members)+len(missing))
	for _, m := range live.Members {
		joiners = append(joiners, boxapi.ZoneMember{DeviceID: m.DeviceID, IP: m.IP})
	}
	added := 0
	var woken []string
	for _, m := range missing {
		if s.defaultGroupSwitchedOff(started) {
			s.putWokenMembersBack(woken)
			return false
		}
		mctx, mcancel := context.WithTimeout(ctx, 20*time.Second)
		np := s.rejoinReadNowPlaying(mctx, m.IP)
		act := classifyMemberForRejoin(np.Source, np.PlayStatus, s.rejoinReadZoneMaster(mctx, m.IP), z.Master, false)
		if act == rejoinWake && s.memberStaysOff(m.IP) {
			act = rejoinSkipSwitchedOff
		}
		if act == rejoinWake {
			up := s.memberUptimeOrStartNotice(mctx, m.IP)
			if up < 0 {
				// No answer is not "switched off long ago": right after a
				// restart the firmware answers seconds before the agent does.
				// The member's agent reports in once it is up
				// (zones_member_started.go), and that runs this again.
				s.logger.Info("default group: missing member is in standby and its agent is not answering yet (still starting?), it is taken back when its agent reports in",
					"ip", m.IP, "agentUptimeSec", up)
				mcancel()
				continue
			}
			if time.Duration(up)*time.Second > rejoinFreshBootWindow {
				s.logger.Info("default group: missing member is in standby and was not just rebooted, leaving it off", "ip", m.IP, "agentUptimeSec", up)
				mcancel()
				continue
			}
			if act = s.wakeForRejoin(mctx, m.IP); act == rejoinJoin {
				woken = append(woken, m.IP)
			}
		}
		mcancel()
		s.logger.Info("default group: missing member classified", "ip", m.IP, "action", act.String())
		if act == rejoinJoin {
			joiners = append(joiners, boxapi.ZoneMember{DeviceID: m.DeviceID, IP: m.IP})
			added++
		}
	}
	if added == 0 {
		return false
	}
	master := boxapi.ZoneMember{DeviceID: z.Master, IP: z.MasterIP}
	joiners = s.pairUnitJoiners(ctx, master, joiners)
	if s.defaultGroupSwitchedOff(started) || s.defaultGroupOvertaken(ctx, true, started) || s.defaultGroupOpened(z.Master) {
		s.putWokenMembersBack(woken)
		return false
	}
	if err := s.rejoinSetZone(ctx, s.boxHost, master, joiners); err != nil {
		s.logger.Warn("default group: taking missing members back failed", "err", err, "added", added)
		return false
	}
	s.logger.Info("default group: missing members taken back into the live group", "added", added, "members", len(joiners))
	return true
}

// zoneLossRejoinWindow is how long after the firmware reported the zone gone
// the tick still treats that as "a member just rebooted" and re-forms the
// stored permanent group once. Matches rejoinFreshBootWindow: past it, the
// member that dropped out is no longer fresh either.
const zoneLossRejoinWindow = rejoinFreshBootWindow

// noteZoneDissolved stamps a firmware-reported zone dissolve (NoteBoxZoneState)
// for reformAfterMemberReboot.
func (s *Server) noteZoneDissolved() {
	s.zoneLossMu.Lock()
	s.zoneDissolvedAt = time.Now()
	s.zoneLossMu.Unlock()
	// The group the last play formed is gone (the main speaker was switched
	// off, or the firmware ended the zone), so the next play must form it
	// again even inside the cooldown. The cooldown only exists to keep a user
	// zapping through presets in a LIVE group from driving back-to-back
	// setZone rounds. Field bundle 2026-12-09: key 4, off 20 s later, key 4
	// again 5 s after that, and the member stayed behind because the second
	// play landed 25 s after the first form.
	s.defaultFormMu.Lock()
	s.lastDefaultFormAt = time.Time{}
	s.defaultFormMu.Unlock()
}

// reformAfterMemberReboot covers what rejoinMissingMembers cannot: the zone is
// GONE. The master's firmware drops a follower that stops answering, and with
// a single follower that ends the whole zone, so a two-speaker permanent group
// whose follower restarted for an update stayed apart until the next play
// (field bundle, #1339). On the tick, with the master awake, a dissolve the
// firmware reported within zoneLossRejoinWindow, and a stored member whose
// agent is freshly started, the stored group is formed ONCE more with a single
// /setZone.
//
// Same rules as rejoinMissingMembers: members are classified the same way, a
// standby member is only woken when its agent was just started (never one
// somebody switched off), a stereo pair is never touched (it lives in marge),
// nothing here starts audio, and only a permanent group qualifies. At most one
// attempt per dissolve: the setZone's own teardown frame stamps a new dissolve,
// so the attempt also blocks the path for the rest of the window. Returns true
// when a setZone was driven.
func (s *Server) reformAfterMemberReboot(ctx context.Context, z zones.Zone) bool {
	if !z.Permanent || z.Stereo || z.Mirror() || len(z.Slaves) == 0 || s.boxHost == "" {
		return false
	}
	if s.groupFormHushed() || s.clipOnIdleSpeaker() {
		return false
	}
	started := time.Now()
	s.zoneLossMu.Lock()
	dissolvedAt, triedAt := s.zoneDissolvedAt, s.zoneLossRejoinTriedAt
	s.zoneLossMu.Unlock()
	if dissolvedAt.IsZero() || time.Since(dissolvedAt) > zoneLossRejoinWindow {
		return false // no recent firmware dissolve: nothing fell apart under us
	}
	if !triedAt.IsZero() && (!dissolvedAt.After(triedAt) || time.Since(triedAt) < zoneLossRejoinWindow) {
		return false // this dissolve (or the one our own setZone caused) had its attempt
	}
	live, err := s.rejoinLiveZone(ctx, s.boxHost)
	if err != nil || strings.TrimSpace(live.Master) != "" {
		return false // unreadable, or a zone exists: rejoinMissingMembers owns that
	}
	if self := s.rejoinSelfDeviceID(ctx); self == "" || !strings.EqualFold(self, z.Master) {
		return false // only the master re-forms; a member's copy of the document stays put
	}
	if np := s.rejoinReadNowPlaying(ctx, s.boxHost); np.Source == "" || np.Source == "STANDBY" {
		return false // the master is off or not answering: the next play re-forms it
	}

	joiners := make([]boxapi.ZoneMember, 0, len(z.Slaves))
	fresh := 0
	var woken []string
	for _, m := range z.Slaves {
		if m.IP == "" {
			continue
		}
		if s.defaultGroupSwitchedOff(started) {
			s.putWokenMembersBack(woken)
			return false
		}
		mctx, mcancel := context.WithTimeout(ctx, 20*time.Second)
		np := s.rejoinReadNowPlaying(mctx, m.IP)
		act := classifyMemberForRejoin(np.Source, np.PlayStatus, s.rejoinReadZoneMaster(mctx, m.IP), z.Master, false)
		if act == rejoinWake && s.memberStaysOff(m.IP) {
			act = rejoinSkipSwitchedOff
		}
		isFresh := false
		if act == rejoinWake || act == rejoinJoin {
			up := s.memberUptimeOrStartNotice(mctx, m.IP)
			isFresh = up >= 0 && time.Duration(up)*time.Second <= rejoinFreshBootWindow
			if act == rejoinWake {
				if up < 0 {
					// The field case of 2026-11-26 (11:24:18): the member's
					// firmware already answered STANDBY, its agent came up two
					// seconds later, and this silence was read as "not just
					// restarted". It is neither verdict: the attempt is not
					// used up, and the member's agent reports in once it is up
					// (zones_member_started.go), which runs this round again
					// at once instead of on the next tick.
					s.logger.Info("default group: member is in standby and its agent is not answering yet (still starting after a restart?), it is taken back when its agent reports in",
						"ip", m.IP, "agentUptimeSec", up)
					mcancel()
					continue
				}
				if !isFresh {
					s.logger.Info("default group: member is in standby and was not just rebooted, leaving it off", "ip", m.IP, "agentUptimeSec", up)
					mcancel()
					continue
				}
				if act = s.wakeForRejoin(mctx, m.IP); act == rejoinJoin {
					woken = append(woken, m.IP)
				}
			}
		}
		mcancel()
		s.logger.Info("default group: member of the dissolved group classified", "ip", m.IP, "action", act.String(), "fresh", isFresh)
		if act == rejoinJoin {
			joiners = append(joiners, boxapi.ZoneMember{DeviceID: m.DeviceID, IP: m.IP})
			if isFresh {
				fresh++
			}
		}
	}
	if fresh == 0 {
		// No member just restarted: the zone ended for another reason, and the
		// next play re-forms it as before.
		return false
	}
	if s.defaultGroupSwitchedOff(started) || s.defaultGroupOvertaken(ctx, false, started) || s.defaultGroupOpened(z.Master) {
		s.putWokenMembersBack(woken)
		return false
	}
	s.zoneLossMu.Lock()
	s.zoneLossRejoinTriedAt = time.Now()
	s.zoneLossMu.Unlock()
	master := boxapi.ZoneMember{DeviceID: z.Master, IP: z.MasterIP}
	joiners = s.pairUnitJoiners(ctx, master, joiners)
	if err := s.rejoinSetZone(ctx, s.boxHost, master, joiners); err != nil {
		s.logger.Warn("default group: re-forming the group after a member restarted failed", "err", err, "members", len(joiners))
		return false
	}
	s.logger.Info("default group: re-formed after a member restarted and the zone ended", "members", len(joiners), "restarted", fresh)
	return true
}
