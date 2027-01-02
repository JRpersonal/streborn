// Reading the group: GET /api/box/zone, the answer it gives, the members a
// stored group remembers, and the back-off for a /getGroup that hangs.
// Split out of zones_stereo.go.

package webui

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

func (s *Server) handleZoneGet(w http.ResponseWriter, r *http.Request) {
	c := boxapi.New(s.boxHost)
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	z, err := c.GetZone(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// A stereo pair is a firmware GROUP, not a zone, so /getZone says nothing
	// about it: a paired speaker reports {"members":[]} exactly like a
	// standalone one. That left the desktop app unable to see which speakers
	// were paired, so its pair controls just offered the first two candidates
	// and its "undo pair" went to whichever speaker the multiroom master
	// selection happened to point at. A user with three SoundTouch 10s pressed
	// undo twice, both times against a speaker that was not in the pair, and
	// the pair stayed up while the app reported success (field, 2026-08-04).
	//
	// Reported alongside the zone so one poll answers both. Best-effort: a box
	// that does not answer /getGroup simply reports no pair, which is what
	// every caller assumed until now anyway.
	// Embedded, so the zone fields keep their exact previous JSON shape
	// (omitempty and all) and only gain a sibling.
	// A FOLLOWER's own /getZone lists only itself, so a caller asking one
	// speaker saw a group of one while the group had five members. The
	// desktop app reads this endpoint, which is why it showed some speakers
	// and not others depending on which one it happened to ask (live
	// 2026-08-15). The leader has the full list, and a follower carries its
	// address, so it is fetched and reported here. The speaker's OWN master
	// and sender fields are kept, so nothing that relies on them changes.
	if full, ok := s.leaderZone(ctx, z); ok {
		z.Members = full
	}
	out := zoneAnswer{Zone: z, PermanentToggle: true}
	if len(z.Members) == 0 {
		out.Remembered = s.rememberedZoneMembers()
	}
	// Live or not: the desktop marks a permanent group's frame with it, so
	// the user can tell a group that will come back by itself from one that
	// ends with the next standby (Jens, 2026-09-06).
	out.SetAside = s.setAsideGroup()
	out.PermanentWithGuests = s.zones != nil && s.zones.PermanentWithGuests()
	if s.zones != nil {
		if sz, ok := s.zones.Get(); ok && sz.Permanent && !sz.Stereo {
			out.Permanent = true
			if len(z.Members) > 0 && strings.EqualFold(z.Master, sz.Master) {
				out.NotJoined = notJoinedMembers(z.Members, s.rememberedZoneMembers())
			}
		}
	}
	// The pair read gets its own SHORT budget, never the zone's. The firmware's
	// /getGroup HANGS on scm/BCO chassis — no refusal, just silence (12 s and
	// counting on an awake scm ST30, 2026-08-18, while its /getZone answered in
	// 28 ms). Chained on the zone ctx it ate the whole 6 s budget, the desktop
	// app's 6 s client always gave up first, and so no non-ST10 speaker EVER
	// delivered a live zone to the app: both group screens then ran on
	// optimistic data alone (the two-screens-disagree family). After a
	// few consecutive hangs the read is paused for a while — the answer cannot
	// change while the firmware refuses to give one.
	out.Stereo = s.readStereoPair(r.Context())
	// A pair whose other half is gone is the one state that makes a healthy,
	// reachable speaker refuse to play anything at all. Re-asked in the
	// background so the app's warning clears on the next poll once a partner
	// that was only missed answers; the zone read itself never waits for it.
	if ip, id := s.zonePartnerGone(); ip != "" {
		out.PairPartnerGone, out.PairPartnerGoneID = ip, id
	}
	writeJSON(w, http.StatusOK, out)
}

// readStereoPair asks the firmware for the stereo pair this speaker is in, on
// the short budget explained in handleZoneGet. nil when there is none, when the
// model cannot have one, and when the speaker does not say.
func (s *Server) readStereoPair(ctx context.Context) *boxapi.Group {
	if !s.mayHoldStereoPair() || !s.groupReadAllowed() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	g, err := boxapi.New(s.boxHost).GetGroup(ctx)
	s.noteGroupReadResult(err)
	if err != nil {
		return nil
	}
	var pair *boxapi.Group
	if g.ID != "" || len(g.Members) > 0 {
		pair = &g
	}
	s.noteStereoSeen(pair)
	return pair
}

// zoneAnswer is what GET /api/box/zone returns. Named rather than anonymous so
// its JSON shape can be asserted without a live speaker on :8090.
type zoneAnswer struct {
	boxapi.Zone
	Stereo *boxapi.Group `json:"stereo,omitempty"`
	// Remembered is the persisted zone membership (zones.json) when NO zone is
	// live: the follower IPs and names, so a client can offer "play together
	// again" with one tap. The desktop always showed the remembered group; the
	// phone page could not, and a three-speaker household read that as the group
	// being gone (mail report, 2026-08-25). Only the desktop's own store, no
	// probes.
	Remembered []rememberedMember `json:"remembered,omitempty"`
	// Permanent says the remembered group is the user's durable choice (re-formed
	// on the master's next play). The desktop shows such a group as a stored
	// frame when it is not live, so the user can see it exists and remove it;
	// without the flag the group was invisible between plays (2026-09-06).
	Permanent bool `json:"permanent,omitempty"`
	// PermanentWithGuests says the permanent group plays complete, with speakers
	// on top that were added for now: a lock is drawn closed for it. Permanent
	// stays false, because the record that plays is not the permanent one, and
	// clients that save or re-send a group by that flag (the settings backup,
	// the group kept over an update, docs/CONTROL-API.md) would otherwise make
	// the guests permanent.
	PermanentWithGuests bool `json:"permanentWithGuests,omitempty"`
	// PermanentToggle says this agent has POST /api/box/zone/permanent.
	PermanentToggle bool `json:"permanentToggle"`
	// NotJoined lists the stored members of a live permanent group that are
	// not in it right now (asleep and not woken, unreachable, or grouped under
	// another speaker). Without it the app drew only the live zone, and a
	// member that stayed out read as removed from the group, then came back
	// once the group ended (#1576).
	NotJoined []rememberedMember `json:"notJoined,omitempty"`
	// SetAside is the permanent group a temporary group set aside (zones.Store.Set):
	// it comes back by itself when the temporary group ends without forget, and
	// a POST with permanent:true replaces it. Without it a client forming a group
	// while nothing was live could only ask the user blindly whether to replace
	// a durable group it could not see (SoundRebornRemote, 2026-11-17).
	SetAside *setAsideAnswer `json:"setAside,omitempty"`
	// PairPartnerGone names the other half of a stereo pair that did not answer.
	// While a pair is incomplete the firmware refuses every source activation, so
	// the speaker wakes and is back in standby five seconds later and nothing it
	// plays ever starts. Without this the app can only report that the speaker is
	// not responding, which sends the owner looking at his speaker, his network
	// and his presets (2026-09-29: a partner absent since 11 September, over
	// eighty failed presses).
	PairPartnerGone   string `json:"pairPartnerGone,omitempty"`
	PairPartnerGoneID string `json:"pairPartnerGoneId,omitempty"`
}

// setAsideAnswer is the set-aside permanent group as GET /api/box/zone reports it.
type setAsideAnswer struct {
	Master  string             `json:"master"`
	Name    string             `json:"name,omitempty"`
	Members []rememberedMember `json:"members"`
}

// setAsideGroup is the permanent group set aside under the current one, nil
// when there is none.
func (s *Server) setAsideGroup() *setAsideAnswer {
	if s.zones == nil {
		return nil
	}
	z, ok := s.zones.Standing()
	if !ok || z.Stereo {
		return nil
	}
	return &setAsideAnswer{Master: z.Master, Name: z.Name, Members: s.zoneMembersNamed(z)}
}

// rememberedMember is one follower of the persisted (not currently live) zone.
type rememberedMember struct {
	IP       string `json:"ip"`
	DeviceID string `json:"deviceID,omitempty"`
	Name     string `json:"name,omitempty"`
}

// notJoinedMembers returns the stored members missing from the live member
// list, matched by deviceID and, for a member stored without one, by address.
func notJoinedMembers(live []boxapi.ZoneMember, stored []rememberedMember) []rememberedMember {
	var out []rememberedMember
	for _, m := range stored {
		in := false
		for _, l := range live {
			if (m.DeviceID != "" && strings.EqualFold(m.DeviceID, l.DeviceID)) || (m.IP != "" && m.IP == l.IP) {
				in = true
				break
			}
		}
		if !in {
			out = append(out, m)
		}
	}
	return out
}

// rememberedZoneMembers reads the persisted zone from the store and returns
// its follower IPs, named from the peer roster where a name is known. Empty
// when this box is not the remembered master, or remembers no zone, or the
// remembered pair is a stereo pair (re-forming that is the pair flow's job).
func (s *Server) rememberedZoneMembers() []rememberedMember {
	if s.zones == nil {
		return nil
	}
	z, ok := s.zones.Get()
	if !ok || z.Stereo || len(z.Slaves) == 0 {
		return nil
	}
	return s.zoneMembersNamed(z)
}

// zoneMembersNamed lists a stored group's followers with the names the peer
// roster knows them by.
func (s *Server) zoneMembersNamed(z zones.Zone) []rememberedMember {
	names := map[string]string{}
	if s.peersFn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		for _, p := range s.peersFn(ctx) {
			names[p.IP] = p.Name
		}
		cancel()
	}
	out := make([]rememberedMember, 0, len(z.Slaves))
	for _, m := range z.Slaves {
		if m.IP == "" {
			continue
		}
		out = append(out, rememberedMember{IP: m.IP, DeviceID: m.DeviceID, Name: names[m.IP]})
	}
	return out
}

// mayHoldStereoPair reports whether this speaker can be half of a stereo pair
// at all. Bose pairs only two SoundTouch 10s, so on every other model the
// /getGroup read can only ever answer "no pair", and on the scm/BCO chassis
// (ST20, ST30, Portable) it never answers at all: each try is a request that
// hangs on BoseApp's web server. A fresh ST20 asked three times every five
// minutes went silent on :8090 for 5 s to 3 min shortly after each burst
// (2026-11-15), and with it the app's status and network view and the Wi-Fi
// light. An unknown model keeps the read, so a pair is never missed for a
// name the agent has not learned yet.
func (s *Server) mayHoldStereoPair() bool {
	if s.boxNameFn == nil {
		return true
	}
	_, model := s.boxNameFn()
	return ModelMayHoldStereoPair(model)
}

// ModelMayHoldStereoPair is the model rule of mayHoldStereoPair. Exported for
// the agent's startup check of a restored pair record.
func ModelMayHoldStereoPair(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return m == "" || strings.Contains(m, "soundtouch 10")
}

// groupReadAllowed reports whether the stereo /getGroup read should be tried,
// i.e. it is not currently paused after consecutive firmware hangs.
func (s *Server) groupReadAllowed() bool {
	s.groupReadMu.Lock()
	defer s.groupReadMu.Unlock()
	return time.Now().After(s.groupReadSkipUntil)
}

// noteGroupReadResult tracks consecutive /getGroup timeouts and pauses the
// read once the firmware has proven it will not answer. The pause is short
// (5 min): a deep-standby speaker hangs this endpoint too and must get its
// pair read back soon after waking.
func (s *Server) noteGroupReadResult(err error) {
	s.groupReadMu.Lock()
	defer s.groupReadMu.Unlock()
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		s.groupReadFails = 0
		return
	}
	s.groupReadFails++
	if s.groupReadFails < 3 {
		return
	}
	s.groupReadSkipUntil = time.Now().Add(5 * time.Minute)
	s.groupReadFails = 0
	s.logger.Info("zone: the firmware's /getGroup keeps hanging (seen on several chassis, sm2 ST20 included), pausing the stereo-pair read",
		"pauseMin", 5)
}
