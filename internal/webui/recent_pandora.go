package webui

import (
	"bytes"
	"strings"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/recent"
)

// recentNotePandoraTrack hangs the song the speaker's own Pandora client
// announces under the current Pandora card in Recently played, the way an
// internet station's ICY title hangs under its card (#2384). raw is a
// <nowPlaying> document off the speaker's bus: the firmware sends one per
// song (EVT_NOW_PLAYING_UPDATED after each new Pandora track URL), with the
// song in <track> and <artist> while <stationName> keeps the station
// ("Shuffle" or "Lang Lang Radio").
//
// Only a document for the station the card names counts, so a song is never
// filed under another station's card, and nothing is filed before STR has
// recorded the card (a station started from the app, the phone page or a key).
// A <track> that only repeats the station is no song. The store folds a
// repeat of the newest row, so the several frames one song produces (play,
// pause, the art arriving) stay one row.
func (s *Server) recentNotePandoraTrack(raw []byte) {
	if s.recent == nil || !bytes.Contains(raw, []byte("PANDORA")) {
		return
	}
	np := boxapi.ParseNowPlaying(raw)
	if !strings.EqualFold(np.Source, pandoraSource) && !strings.EqualFold(np.ContentItem.Source, pandoraSource) {
		return
	}
	location := strings.TrimSpace(np.ContentItem.Location)
	track := pandoraSongLine(np)
	if location == "" || track == "" {
		return
	}
	s.recentMu.Lock()
	c := s.recentPandoraCard
	if c.key == "" || c.url != location {
		s.recentMu.Unlock()
		return
	}
	// The first song after a station change that is still the previous
	// station's last one is a carry-over, not this station's song (#755 for
	// radio). The guard stays armed until a different song arrives.
	stale := s.recentPandoraLastTrack == "" && track == s.recentPandoraStaleTrack
	if !stale {
		s.recentPandoraLastTrack = track
		s.recentPandoraStaleTrack = ""
	}
	s.recentMu.Unlock()
	if stale {
		return
	}
	s.recent.Add(recent.Entry{Source: "pandora", CardKey: c.key, CardName: c.name, CardArt: c.art, CardURL: c.url, ItemType: c.itemType, Track: track})
}

// pandoraSongLine is the song of a Pandora now-playing document as a
// Recently-played row names it: "Artist - Title" like a station's song, the
// title alone without an artist, and "" for no <track> or one that only
// repeats the station.
func pandoraSongLine(np *boxapi.NowPlaying) string {
	track := strings.TrimSpace(np.Track)
	if track == "" {
		return ""
	}
	for _, station := range []string{np.StationName, np.ContentItem.ItemName} {
		if strings.EqualFold(strings.TrimSpace(station), track) {
			return ""
		}
	}
	if artist := strings.TrimSpace(np.Artist); artist != "" {
		return artist + " - " + track
	}
	return track
}
