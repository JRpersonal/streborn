package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/oled"
)

// waitPanel polls cond for up to two seconds: the redraws and the posts run on
// their own goroutines.
func waitPanel(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func lastShown(fp *fakeTrackPanel) (oled.TrackText, bool) {
	shown, _ := fp.snapshot()
	if len(shown) == 0 {
		return oled.TrackText{}, false
	}
	return shown[len(shown)-1], true
}

// mainSpeakerAddr is where the main speaker's notes come from: a private
// address, since the endpoint takes notes from the home network only.
const mainSpeakerAddr = "10.0.0.79:40000"

func postGroupNowPlaying(t *testing.T, s *Server, from string, b groupPanelBody) int {
	t.Helper()
	raw, _ := json.Marshal(b)
	req := httptest.NewRequest(http.MethodPost, "/api/group/now-playing", strings.NewReader(string(raw)))
	req.RemoteAddr = from
	rec := httptest.NewRecorder()
	s.handleGroupNowPlaying(rec, req)
	return rec.Code
}

// The field case: a member shows the group's station and, below it, a song
// it played itself before it joined. It has to show the main speaker's song.
func TestGroupMemberShowsTheMainSpeakersTrack(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	// What the member played itself before the group: its own stale song.
	s.HandleStreamTitle("Old Band - Earlier Song")
	s.NoteBoxZoneMembers(leaderID, []boxapi.ZoneMember{{DeviceID: livingID, IP: "192.0.2.44"}})

	code := postGroupNowPlaying(t, s, mainSpeakerAddr, groupPanelBody{
		Master: leaderID, Kind: panelRadio, Station: "Jazz FM", Artist: "Miles Davis", Title: "So What", Raw: "Miles Davis - So What",
	})
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	want := oled.TrackText{Station: "Jazz FM", Artist: "Miles Davis", Title: "So What"}
	waitPanel(t, "the main speaker's track on the panel", func() bool {
		got, ok := lastShown(fp)
		return ok && got == want
	})

	// A title from the member's own (gone) stream does not take the panel back.
	s.HandleStreamTitle("Old Band - Another Old Song")
	if got, _ := lastShown(fp); got != want {
		t.Errorf("the member's own stream overwrote the group's track: %+v", got)
	}

	// The next song on the main speaker reaches the member too.
	postGroupNowPlaying(t, s, mainSpeakerAddr, groupPanelBody{
		Master: leaderID, Kind: panelRadio, Station: "Jazz FM", Artist: "John Coltrane", Title: "Naima",
	})
	waitPanel(t, "the next song", func() bool {
		got, _ := lastShown(fp)
		return got.Title == "Naima" && got.Artist == "John Coltrane"
	})

	// Out of the group: the speaker's own model again.
	s.NoteBoxZoneMembers("", nil)
	waitPanel(t, "the speaker's own track after leaving", func() bool {
		got, _ := lastShown(fp)
		return got.Title == "Another Old Song"
	})
}

// The main speaker's stream ending takes the track off the member's panel
// rather than leaving the last song there.
func TestGroupMemberClearsWhenTheMainSpeakersStreamEnds(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.NoteBoxZoneMembers(leaderID, nil)
	postGroupNowPlaying(t, s, mainSpeakerAddr, groupPanelBody{Master: leaderID, Kind: panelRadio, Station: "Jazz FM", Title: "So What"})
	waitPanel(t, "the track", func() bool { _, ok := lastShown(fp); return ok })
	postGroupNowPlaying(t, s, mainSpeakerAddr, groupPanelBody{Master: leaderID, Kind: panelRadio, Station: "Jazz FM", Title: "So What", Ended: true})
	waitPanel(t, "the panel let go", func() bool {
		_, cleared := fp.snapshot()
		return len(cleared) > 0
	})
}

// The member's own stream ending (the one it played before it joined) does
// not take the group's track off its panel.
func TestGroupMemberKeepsTheTrackWhenItsOwnStreamEnds(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.HandleStreamTitle("Old Band - Earlier Song")
	s.NoteBoxZoneMembers(leaderID, nil)
	postGroupNowPlaying(t, s, mainSpeakerAddr, groupPanelBody{Master: leaderID, Kind: panelRadio, Station: "Jazz FM", Title: "So What"})
	waitPanel(t, "the track", func() bool { got, _ := lastShown(fp); return got.Title == "So What" })
	_, before := fp.snapshot()
	s.HandleStreamEnded()
	time.Sleep(50 * time.Millisecond)
	if _, cleared := fp.snapshot(); len(cleared) != len(before) {
		t.Errorf("the member's own stream ending took the group's track off: %v", cleared)
	}
}

// A note from a speaker this one does not follow is kept but not drawn.
func TestGroupNoteFromAnotherMainSpeakerIsNotDrawn(t *testing.T) {
	s, fp, _ := newTrackServer(t, true)
	s.NoteBoxZoneMembers(leaderID, nil)
	postGroupNowPlaying(t, s, "10.0.0.50:40000", groupPanelBody{Master: strangerID, Kind: panelRadio, Station: "Other", Title: "Not Ours"})
	time.Sleep(50 * time.Millisecond)
	if got, ok := lastShown(fp); ok && got.Title == "Not Ours" {
		t.Errorf("a stranger's track is on the panel: %+v", got)
	}
}

func TestGroupNowPlayingRefusals(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	if code := postGroupNowPlaying(t, s, "203.0.113.5:40000", groupPanelBody{Master: leaderID, Kind: panelRadio}); code != http.StatusForbidden {
		t.Errorf("a note from outside the LAN must be refused, got %d", code)
	}
	if code := postGroupNowPlaying(t, s, mainSpeakerAddr, groupPanelBody{Kind: panelRadio}); code != http.StatusBadRequest {
		t.Errorf("a note without its main speaker must be refused, got %d", code)
	}
	if code := postGroupNowPlaying(t, s, mainSpeakerAddr, groupPanelBody{Master: leaderID, Kind: "video"}); code != http.StatusBadRequest {
		t.Errorf("an unknown kind must be refused, got %d", code)
	}
}

// groupPosts records the notes a main speaker sent, by member address.
type groupPosts struct {
	mu    sync.Mutex
	posts map[string][]groupPanelBody
}

func (g *groupPosts) install(s *Server) {
	g.posts = map[string][]groupPanelBody{}
	s.groupPanelNoticeFn = func(_ context.Context, ip string, body []byte) bool {
		var b groupPanelBody
		_ = json.Unmarshal(body, &b)
		g.mu.Lock()
		g.posts[ip] = append(g.posts[ip], b)
		g.mu.Unlock()
		return true
	}
	s.rejoinSelfDeviceIDFn = func(context.Context) string { return leaderID }
}

func (g *groupPosts) last(ip string) (groupPanelBody, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.posts[ip]
	if len(p) == 0 {
		return groupPanelBody{}, 0
	}
	return p[len(p)-1], len(p)
}

// The main speaker tells every member what plays: when a member joins, and on
// every song change, and not again for the same song.
func TestMainSpeakerTellsItsMembersWhatPlays(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	var g groupPosts
	g.install(s)
	s.HandleStreamTitle("Queen - Under Pressure")

	// Its own zone frame lists the members.
	s.NoteBoxZoneMembers(leaderID, []boxapi.ZoneMember{{DeviceID: bathID, IP: "192.0.2.48"}, {DeviceID: livingID, IP: "192.0.2.44"}})
	for _, ip := range []string{"192.0.2.48", "192.0.2.44"} {
		waitPanel(t, "the note to "+ip, func() bool { b, _ := g.last(ip); return b.Title == "Under Pressure" })
		b, _ := g.last(ip)
		if b.Master != leaderID || b.Station != "Radio Bob" || b.Artist != "Queen" || b.Kind != panelRadio {
			t.Errorf("note to %s: %+v", ip, b)
		}
	}

	s.HandleStreamTitle("Queen - Bohemian Rhapsody")
	waitPanel(t, "the next song", func() bool { b, _ := g.last("192.0.2.48"); return b.Title == "Bohemian Rhapsody" })
	_, n := g.last("192.0.2.48")

	// The same model again (a redraw for a setting, a source frame) sends
	// nothing new.
	s.RefreshTrackPanel()
	time.Sleep(50 * time.Millisecond)
	if _, again := g.last("192.0.2.48"); again != n {
		t.Errorf("an unchanged song was sent again: %d posts, want %d", again, n)
	}

	// The stream ended: the members are told, so they do not keep the song.
	s.HandleStreamEnded()
	waitPanel(t, "the end", func() bool { b, _ := g.last("192.0.2.44"); return b.Ended })
}

// A speaker that cannot draw on its own panel still keeps the song for the
// members of the group it leads.
func TestMainSpeakerWithoutPanelStillTellsItsMembers(t *testing.T) {
	s, _, _ := newTrackServer(t, false)
	var g groupPosts
	g.install(s)
	s.NoteBoxZoneMembers(leaderID, []boxapi.ZoneMember{{DeviceID: bathID, IP: "192.0.2.48"}})
	s.HandleStreamTitle("Queen - Under Pressure")
	waitPanel(t, "the song", func() bool { b, _ := g.last("192.0.2.48"); return b.Title == "Under Pressure" })
}

// A speaker alone, or one that follows another, tells nobody.
func TestOnlyTheMainSpeakerTellsAnybody(t *testing.T) {
	s, _, _ := newTrackServer(t, true)
	var g groupPosts
	g.install(s)
	s.NoteBoxZoneMembers("", nil)
	s.HandleStreamTitle("Queen - Under Pressure")

	m, _, _ := newTrackServer(t, true)
	var gm groupPosts
	gm.install(m)
	m.rejoinSelfDeviceIDFn = func(context.Context) string { return livingID }
	m.NoteBoxZoneMembers(leaderID, []boxapi.ZoneMember{{DeviceID: livingID, IP: "192.0.2.44"}})
	m.HandleStreamTitle("Queen - Under Pressure")

	time.Sleep(100 * time.Millisecond)
	g.mu.Lock()
	gm.mu.Lock()
	defer g.mu.Unlock()
	defer gm.mu.Unlock()
	if len(g.posts) != 0 || len(gm.posts) != 0 {
		t.Errorf("only the main speaker of a group posts: alone %v, member %v", g.posts, gm.posts)
	}
}
