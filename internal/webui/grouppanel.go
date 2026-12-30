package webui

// A group's members show the main speaker's track on their displays (#1465).
//
// In a group the main speaker plays the stream and the firmware carries the
// audio to the members. The track on a speaker's display, though, is drawn by
// that speaker's own agent from what IT knows plays (displaytrack_panel.go),
// and a member knows nothing: its agent never sees the group's stream, so it
// kept drawing the last song of whatever it played itself before it joined.
// Seen in a multiroom diagnostic (ST20 main speaker, ST10 member): the member
// showed the group's station and, below it, a title from an earlier preset.
//
// So the main speaker tells its members what plays: on every change of its
// panel model (a new song, a new stream, the stream ending) and whenever its
// own zone changes (a member joined), it posts the model to every member's
// agent. A member that follows that speaker draws the main speaker's model
// instead of its own, through its own display settings (track or clock, which
// part of the song). Nothing is re-sent on a timer, and the audio stream is
// never touched: a member that cannot draw on its own panel simply keeps the
// note and draws nothing.
//
// Who the members are comes from the firmware alone: the speaker's own last
// zone frame when it names this speaker as the master, else a live /getZone.
// Never from STR's stored group document, which can name a speaker that is
// not in the group right now, and a speaker playing something of its own must
// not be told to show somebody else's song.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/netutil"
)

// groupPanelBody is what the main speaker posts to /api/group/now-playing.
type groupPanelBody struct {
	Master  string `json:"master"`
	Kind    string `json:"kind,omitempty"`
	Station string `json:"station,omitempty"`
	Artist  string `json:"artist,omitempty"`
	Title   string `json:"title,omitempty"`
	Raw     string `json:"raw,omitempty"`
	Ended   bool   `json:"ended,omitempty"`
	// Start numbers the main speaker's streams, so a member's brief track
	// display shows the same song again when a new stream starts with it.
	Start uint64 `json:"start,omitempty"`
}

// groupPanelNote is the main speaker's model as this speaker last received it.
// Guarded by panelMu.
type groupPanelNote struct {
	master string // the main speaker's deviceID, as it named itself
	from   string // the address the note came from
	model  panelModel
}

// groupPanelShare is the main speaker's side. Own mutex, never held while
// panelMu is.
type groupPanelShare struct {
	mu      sync.Mutex
	running bool
	again   bool
	// sent is the signature of the last round every member took; an equal
	// round is not sent again.
	sent string
	// selfID is this speaker's deviceID once it has answered.
	selfID string
}

// groupPanelMaxText bounds each text of a note: a display line, not a document.
const groupPanelMaxText = 512

var groupPanelClient = netutil.GuardedClient(3 * time.Second)

// followingGroupNoteLocked reports whether the stored note is the one to draw:
// this speaker follows the speaker that sent it. Before the first zone frame
// since the agent started the note's own arrival is the evidence, because the
// main speaker only sends to the members its firmware lists. Caller holds
// panelMu.
func (s *Server) followingGroupNoteLocked() bool {
	n := s.groupNote
	if n.master == "" {
		return false
	}
	return !s.zoneKnown || strings.EqualFold(s.zoneMaster, n.master)
}

// NoteBoxZoneMembers takes what the speaker's own firmware just announced
// about its zone (the gabbo zoneUpdated frame): the master's deviceID, empty
// when the zone is gone, and the members it lists. On the main speaker the
// members are its followers, so a joined member is told at once what plays;
// on a member the master decides whose track the display shows. Must not
// block: the bus read loop calls it.
func (s *Server) NoteBoxZoneMembers(master string, members []boxapi.ZoneMember) {
	master = strings.TrimSpace(master)
	s.panelMu.Lock()
	was := s.followingGroupNoteLocked()
	s.zoneKnown, s.zoneMaster = true, master
	s.zoneMembers = append([]boxapi.ZoneMember(nil), members...)
	now := s.followingGroupNoteLocked()
	s.panelMu.Unlock()
	// Every change of the zone sends the next round in full, also to a member
	// that was there before: it may have restarted in between and lost its
	// note, which the member list alone does not show.
	s.forgetGroupPanelSent()
	if was != now {
		// Joined the main speaker's group or left it: the display switches
		// between its track and this speaker's own.
		go s.refreshTrackPanel()
	}
	if master != "" {
		s.shareGroupPanel()
	}
}

// shareGroupPanel tells the members of the group this speaker leads what it
// plays, when that changed since they were last told. Returns at once; the
// posts run on one goroutine at a time, and a change that arrives during a
// round runs one more round after it.
func (s *Server) shareGroupPanel() {
	s.panelMu.Lock()
	// Alone, by the speaker's own word: nobody to tell. A member never
	// passes the main speaker's note on.
	skip := (s.zoneKnown && s.zoneMaster == "") || s.followingGroupNoteLocked()
	s.panelMu.Unlock()
	if skip {
		return
	}
	g := &s.groupShare
	g.mu.Lock()
	if g.running {
		g.again = true
		g.mu.Unlock()
		return
	}
	g.running = true
	g.mu.Unlock()
	go func() {
		for {
			s.shareGroupPanelRound()
			g.mu.Lock()
			if !g.again {
				g.running = false
				g.mu.Unlock()
				return
			}
			g.again = false
			g.mu.Unlock()
		}
	}()
}

// shareGroupPanelRound is one round: find the members, and post the model to
// each of them unless they already have exactly this.
func (s *Server) shareGroupPanelRound() {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	self := s.groupPanelSelfID(ctx)
	if self == "" {
		return
	}
	ips := s.groupPanelMembers(ctx, self)
	g := &s.groupShare
	if len(ips) == 0 {
		g.mu.Lock()
		g.sent = ""
		g.mu.Unlock()
		return
	}
	body := s.groupPanelBodyFor(self)
	raw, err := json.Marshal(body)
	if err != nil {
		return
	}
	sig := string(raw) + "|" + strings.Join(ips, ",")
	g.mu.Lock()
	same := g.sent == sig
	g.mu.Unlock()
	if same {
		return
	}
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		delivered int
	)
	for _, ip := range ips {
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			if s.sendGroupPanel(ctx, ip, raw) {
				mu.Lock()
				delivered++
				mu.Unlock()
			}
		}(ip)
	}
	wg.Wait()
	g.mu.Lock()
	if delivered == len(ips) {
		g.sent = sig
	} else {
		// A member that missed it gets the next change in full, with the rest.
		g.sent = ""
	}
	g.mu.Unlock()
	s.logger.Info("group display: told the members what plays, so their displays show this speaker's track",
		"kind", body.Kind, "station", body.Station, "title", body.Title, "ended", body.Ended,
		"members", len(ips), "delivered", delivered)
}

// groupPanelBodyFor is this speaker's own panel model as the members get it:
// the radio station's name resolved here, where the stream was started.
func (s *Server) groupPanelBodyFor(self string) groupPanelBody {
	s.panelMu.Lock()
	m := s.panel
	s.panelMu.Unlock()
	if m.kind == panelRadio {
		if lp := s.play.current(); lp != nil {
			m.station = lp.title
		}
	}
	return groupPanelBody{
		Master: self, Kind: m.kind, Station: m.station,
		Artist: m.artist, Title: m.title, Raw: m.raw, Ended: m.ended, Start: m.start,
	}
}

// groupPanelMembers lists the addresses of the followers of the group this
// speaker leads, or none when it leads none. The speaker's own last zone
// frame first; without one that names this speaker, a live read, which is
// also kept as the zone the speaker is in.
func (s *Server) groupPanelMembers(ctx context.Context, self string) []string {
	s.panelMu.Lock()
	known, master := s.zoneKnown, s.zoneMaster
	members := append([]boxapi.ZoneMember(nil), s.zoneMembers...)
	s.panelMu.Unlock()
	if known && master != "" && !strings.EqualFold(master, self) {
		return nil // this speaker follows another
	}
	if !known || len(members) == 0 {
		if s.boxHost == "" {
			return nil
		}
		z, err := s.fetchZone(ctx, s.boxHost)
		if err != nil {
			return nil
		}
		master, members = strings.TrimSpace(z.Master), z.Members
		s.panelMu.Lock()
		if !s.zoneKnown {
			// What the firmware says now stands in for the frame this agent
			// has not seen yet; the next frame replaces it.
			s.zoneKnown, s.zoneMaster = true, master
			s.zoneMembers = append([]boxapi.ZoneMember(nil), members...)
		}
		s.panelMu.Unlock()
		if !strings.EqualFold(master, self) {
			return nil
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range members {
		ip := strings.TrimSpace(m.IP)
		if ip == "" || ip == s.boxHost || seen[ip] || strings.EqualFold(strings.TrimSpace(m.DeviceID), self) {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
	}
	sort.Strings(out)
	return out
}

// forgetGroupPanelSent makes the next round go out even when nothing in the
// model or the member list changed.
func (s *Server) forgetGroupPanelSent() {
	s.groupShare.mu.Lock()
	s.groupShare.sent = ""
	s.groupShare.mu.Unlock()
}

// groupPanelMemberStarted is for a peer agent's start notice
// (zones_member_started.go): a member that restarted lost what it was told,
// so it is told again.
func (s *Server) groupPanelMemberStarted() {
	s.forgetGroupPanelSent()
	s.shareGroupPanel()
}

// groupPanelSelfID is this speaker's deviceID, asked once.
func (s *Server) groupPanelSelfID(ctx context.Context) string {
	g := &s.groupShare
	g.mu.Lock()
	id := g.selfID
	g.mu.Unlock()
	if id != "" {
		return id
	}
	id = strings.TrimSpace(s.rejoinSelfDeviceID(ctx))
	if id != "" {
		g.mu.Lock()
		g.selfID = id
		g.mu.Unlock()
	}
	return id
}

// sendGroupPanel posts the note to one member's agent, on either agent port
// (the chassis decides which one answers).
func (s *Server) sendGroupPanel(ctx context.Context, ip string, body []byte) bool {
	if s.groupPanelNoticeFn != nil {
		return s.groupPanelNoticeFn(ctx, ip, body)
	}
	if !isLANPeer(ip) {
		return false
	}
	for _, port := range s.agentPorts(ip) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"http://"+net.JoinHostPort(ip, port)+"/api/group/now-playing", strings.NewReader(string(body)))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := groupPanelClient.Do(req)
		if err != nil {
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			s.noteAgentPort(ip, port)
			return true
		}
	}
	return false
}

// handleGroupNowPlaying receives the main speaker's note of what it plays
// (POST /api/group/now-playing). LAN only. It is stored, and the display is
// redrawn when this speaker follows the sender.
func (s *Server) handleGroupNowPlaying(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	var in groupPanelBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil || strings.TrimSpace(in.Master) == "" {
		http.Error(w, "name the main speaker", http.StatusBadRequest)
		return
	}
	switch in.Kind {
	case "", panelRadio, panelSpotify, panelLibrary:
	default:
		http.Error(w, "unknown kind", http.StatusBadRequest)
		return
	}
	from, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		from = r.RemoteAddr
	}
	note := groupPanelNote{
		master: strings.TrimSpace(in.Master),
		from:   from,
		model: panelModel{
			kind: in.Kind, station: clipText(in.Station), artist: clipText(in.Artist),
			title: clipText(in.Title), raw: clipText(in.Raw), ended: in.Ended, start: in.Start,
		},
	}
	s.panelMu.Lock()
	changed := s.groupNote.master != note.master || s.groupNote.model != note.model
	s.groupNote = note
	follows := s.followingGroupNoteLocked()
	s.panelMu.Unlock()
	if changed {
		s.logger.Info("group display: the main speaker said what plays",
			"master", note.master, "from", from, "kind", in.Kind, "title", note.model.title, "ended", in.Ended, "follows", follows)
		if follows {
			go s.refreshTrackPanel()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "follows": follows})
}

// clipText bounds one text of a note (groupPanelMaxText), on a rune boundary.
func clipText(v string) string {
	v = strings.TrimSpace(v)
	if len(v) <= groupPanelMaxText {
		return v
	}
	r := []rune(v)
	if len(r) > groupPanelMaxText {
		r = r[:groupPanelMaxText]
	}
	return string(r)
}
