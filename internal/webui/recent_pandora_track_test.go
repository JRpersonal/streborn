package webui

import (
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recent"
)

// pandoraFrame is a <nowPlaying> document as the speaker's bus carries it
// while its own Pandora client plays location (shape from the #2374 bundle,
// ids replaced).
func pandoraFrame(location, station, track, artist string) []byte {
	return []byte(`<nowPlaying deviceID="device-id-here" source="PANDORA" sourceAccount="account-id-here">` +
		`<ContentItem source="PANDORA" type="stationurl" location="` + location + `" sourceAccount="account-id-here" isPresetable="true">` +
		`<itemName>` + station + `</itemName><containerArt>https://www.pandora.com/img/shuffle_art_500W_500H.png</containerArt></ContentItem>` +
		`<track>` + track + `</track><artist>` + artist + `</artist><album>Some Album</album>` +
		`<stationName>` + station + `</stationName><time total="558">214</time><rating>NONE</rating>` +
		`<skipEnabled /><rateEnabled /><playStatus>PLAY_STATE</playStatus></nowPlaying>`)
}

func notePandoraKey(s *Server, location, name string) {
	s.NoteRecentPreset(presets.Preset{Slot: 5, Type: presets.TypeNative, Name: name, Native: &presets.NativeItem{
		Source: "PANDORA", Location: location, ItemType: "stationurl",
	}})
}

// The songs the speaker's own Pandora client plays are listed under the
// station's card in Recently played, artist first, like an internet station's
// (#2384). The several frames one song produces stay one row.
func TestPandoraSongsAreListedUnderTheirCard(t *testing.T) {
	s := &Server{recent: recent.New()}
	notePandoraKey(s, "111", "Shuffle")
	s.recentNotePandoraTrack(pandoraFrame("111", "Shuffle", "I Have A Savior (Live)", "CeCe Winans"))
	s.recentNotePandoraTrack(pandoraFrame("111", "Shuffle", "I Have A Savior (Live)", "CeCe Winans"))
	s.recentNotePandoraTrack(pandoraFrame("111", "Shuffle", "Bridge &amp; Water", "Simon &amp; Garfunkel"))
	all := s.recent.All()
	if len(all) != 2 {
		t.Fatalf("recent = %+v, want two song rows", all)
	}
	want := []string{"CeCe Winans - I Have A Savior (Live)", "Simon & Garfunkel - Bridge & Water"}
	for i, e := range all {
		if e.Source != "pandora" || e.CardKey != "pandora:111" || e.CardURL != "111" || e.CardName != "Shuffle" ||
			e.ItemType != "stationurl" || e.Track != want[i] {
			t.Fatalf("row %d = %+v, want track %q under pandora:111", i, e, want[i])
		}
	}
}

// Nothing is filed under the wrong card or without one: another station's
// frame, another source, a <track> that repeats the station, no card at all.
func TestPandoraSongNeedsItsOwnCard(t *testing.T) {
	s := &Server{recent: recent.New()}
	s.recentNotePandoraTrack(pandoraFrame("111", "Shuffle", "Song", "Artist"))
	if all := s.recent.All(); len(all) != 0 {
		t.Fatalf("song filed without a card: %+v", all)
	}
	notePandoraKey(s, "111", "Shuffle")
	s.recentNotePandoraTrack(pandoraFrame("222", "Jazz Radio", "Song", "Artist"))
	s.recentNotePandoraTrack(pandoraFrame("111", "Shuffle", "Shuffle", ""))
	s.recentNotePandoraTrack(pandoraFrame("111", "Shuffle", "", ""))
	s.recentNotePandoraTrack([]byte(strings.ReplaceAll(string(pandoraFrame("111", "Shuffle", "Song", "Artist")), "PANDORA", "LOCAL_INTERNET_RADIO")))
	s.recentNotePandoraTrack(nil)
	all := s.recent.All()
	if len(all) != 1 || all[0].Track != "" {
		t.Fatalf("recent = %+v, want the bare card", all)
	}
	(&Server{}).recentNotePandoraTrack(pandoraFrame("111", "Shuffle", "Song", "Artist")) // no store: no panic
}

// A song still named for a beat after a station change belongs to the old
// station, not the new one (#755 for radio).
func TestPandoraSongCarriedOverAStationChangeIsDropped(t *testing.T) {
	s := &Server{recent: recent.New()}
	notePandoraKey(s, "111", "Shuffle")
	s.recentNotePandoraTrack(pandoraFrame("111", "Shuffle", "Old Song", "A"))
	notePandoraKey(s, "222", "Lang Lang Radio")
	s.recentNotePandoraTrack(pandoraFrame("222", "Lang Lang Radio", "Old Song", "A"))
	s.recentNotePandoraTrack(pandoraFrame("222", "Lang Lang Radio", "New Song", "B"))
	var under222 []string
	for _, e := range s.recent.All() {
		if e.CardKey == "pandora:222" {
			under222 = append(under222, e.Track)
		}
	}
	if len(under222) != 1 || under222[0] != "B - New Song" {
		t.Fatalf("rows under pandora:222 = %q, want only the new song", under222)
	}
}

// The bus hook files the song: the agent hands every <nowPlaying> it reads
// there to NoteBoxNowPlaying.
func TestNoteBoxNowPlayingFilesThePandoraSong(t *testing.T) {
	s, _ := newPlayTestServer(t)
	s.recent = recent.New()
	notePandoraKey(s, "111", "Shuffle")
	s.NoteBoxNowPlaying(pandoraFrame("111", "Shuffle", "Song", "Artist"))
	if all := s.recent.All(); len(all) != 1 || all[0].Track != "Artist - Song" {
		t.Fatalf("recent = %+v", all)
	}
}
