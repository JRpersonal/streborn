// The lock on a playing group: POST /api/box/zone/permanent turns the group
// that plays into the permanent one, or back into one for now. Only the saved
// record changes. No speaker is woken, stopped, re-formed or turned up.

package webui

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/groupkeys"
	"github.com/JRpersonal/streborn/internal/zones"
)

// zonePermanentReq is the body of POST /api/box/zone/permanent.
type zonePermanentReq struct {
	Permanent *bool `json:"permanent"`
	// Undo asks for the records as they were before the last toggle (a member
	// that is away, guests, a group set aside), whatever the lock was then: a
	// page that was behind may have drawn it the other way round. When anything
	// changed since, it is a plain toggle; when the lock already is as asked,
	// nothing changes.
	Undo bool `json:"undo"`
}

// zonePermanentAnswer is its reply, always under a 200.
type zonePermanentAnswer struct {
	OK        bool               `json:"ok"`
	Permanent *bool              `json:"permanent,omitempty"`
	Members   []rememberedMember `json:"members,omitzero"`
	Code      string             `json:"code,omitempty"`
	Error     string             `json:"error,omitempty"`
}

// zonePermanentUndo is the last toggle, in memory only.
type zonePermanentUndo struct {
	before, after zones.Snapshot
	live          string          // liveZoneKey at the toggle
	autostart     map[string]bool // the saved groups' automatic start it changed, as it was
}

func (s *Server) handleZonePermanent(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req zonePermanentReq
	if !decodeJSONRequest(w, r, 4*1024, &req) {
		return
	}
	if req.Permanent == nil {
		http.Error(w, `"permanent" is required`, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, s.setGroupPermanent(r.Context(), phoneStereoLocalIP(r), *req.Permanent, req.Undo))
}

// setGroupPermanent is the service behind the handler. localIP is this
// speaker's own address, as the caller reached it.
func (s *Server) setGroupPermanent(ctx context.Context, localIP string, want, undo bool) zonePermanentAnswer {
	fail := func(code, msg string) zonePermanentAnswer {
		s.logger.Info("zone: the group's lock was not changed", "permanent", want, "code", code, "err", msg)
		return zonePermanentAnswer{Code: code, Error: msg}
	}
	// A form or a dissolve that runs finishes first, so this acts on what it
	// leaves behind.
	s.zoneFormSerial.Lock()
	defer s.zoneFormSerial.Unlock()
	if err := ctx.Err(); err != nil {
		return fail("save-failed", "the caller gave up")
	}
	if s.zones == nil {
		return fail("save-failed", "this speaker cannot save groups")
	}
	rctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	live, err := s.fetchZone(rctx, s.boxHost)
	if err != nil {
		return fail("save-failed", "the speaker did not say who it plays with: "+err.Error())
	}
	doc, hasDoc := s.zones.Get()
	pairDoc := hasDoc && doc.Stereo
	if strings.TrimSpace(live.Master) == "" {
		if pairDoc || s.readStereoPair(rctx) != nil {
			return fail("stereo-pair", "")
		}
		return fail("no-group", "")
	}
	self := s.fetchDeviceID(rctx, s.boxHost)
	if self == "" {
		return fail("save-failed", "the speaker did not say who it is")
	}
	group := zoneFromLive(live, self, localIP)
	switch {
	case !strings.EqualFold(strings.TrimSpace(live.Master), self), len(group.Slaves) == 0:
		return fail("no-group", "")
	case pairDoc:
		// A pair never leads a group, and its record must not be overwritten.
		return fail("stereo-pair", "")
	}

	before, liveKey := s.zones.Snapshot(), liveZoneKey(group)
	changed, undone := false, false
	u := s.zonePermanentUndo
	// Another device may have turned the lock since. When it already is as asked
	// there is nothing to take back, and a plain toggle would touch the guests or
	// the group set aside.
	settled := undo && s.groupLockClosed() == want
	if undo && !settled && u != nil && u.live == liveKey {
		undone, err = s.zones.RestoreIf(u.after, u.before)
		changed = undone
	}
	if err == nil && !undone && !settled {
		if want {
			changed, err = s.zones.MakePermanent(group)
		} else {
			changed, err = s.zones.MakeTemporary()
		}
	}
	if err != nil {
		s.logger.Warn("zone: could not save the group's lock", "permanent", want, "err", err)
		return fail("save-failed", err.Error())
	}
	saved, _ := s.zones.Get()
	closed := s.groupLockClosed()
	if closed && !saved.Permanent {
		saved, _ = s.zones.Standing() // the permanent group below its guests
	}
	if changed {
		// The firmware just confirmed this group, so no earlier doubt about its
		// record may be spent on it (boxInZone).
		s.forgetZoneDocDoubt()
		leader := groupkeys.Member{DeviceID: self, IP: saved.MasterIP}
		if undone {
			s.zonePermanentUndo = nil
			err = s.groupKeys.PutAutostartBack(leader, u.autostart)
		} else {
			name := ""
			if closed {
				name = saved.Name
			}
			next := &zonePermanentUndo{before: before, after: s.zones.Snapshot(), live: liveKey}
			next.autostart, err = s.groupKeys.NoteFixedGroup(leader, name)
			s.zonePermanentUndo = next
		}
		if err != nil {
			s.logger.Warn("zone: could not bring the saved groups in line with the lock", "err", err)
		}
	}
	s.logger.Info("zone: the group's lock was set, what plays goes on", "permanent", closed, "undo", undone,
		"changed", changed, "master", self, "live", len(group.Slaves), "saved", len(saved.Slaves), "name", saved.Name)
	return zonePermanentAnswer{OK: true, Permanent: &closed, Members: s.zoneMembersNamed(saved)}
}

// groupLockClosed reports whether the playing group is the permanent one, with
// or without guests.
func (s *Server) groupLockClosed() bool {
	z, ok := s.zones.Get()
	return (ok && z.Permanent && !z.Stereo) || s.zones.PermanentWithGuests()
}

// zoneFromLive is the record of a live firmware zone this speaker leads. Some
// firmware lists the main speaker among its members; it is left out.
func zoneFromLive(live boxapi.Zone, self, localIP string) zones.Zone {
	if localIP == "" {
		localIP = strings.TrimSpace(live.SenderIP)
	}
	z := zones.Zone{Master: self, MasterIP: localIP, Mode: "native"}
	for _, m := range live.Members {
		if m.IP == "" && m.DeviceID == "" || strings.EqualFold(m.DeviceID, self) || (m.IP != "" && m.IP == localIP) {
			continue
		}
		z.Slaves = append(z.Slaves, zones.Member{DeviceID: m.DeviceID, IP: m.IP})
	}
	return z
}

// liveZoneKey names who plays together, whatever the order.
func liveZoneKey(z zones.Zone) string {
	ids := make([]string, 0, len(z.Slaves))
	for _, m := range z.Slaves {
		ids = append(ids, strings.ToUpper(m.DeviceID)+"@"+m.IP)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}
