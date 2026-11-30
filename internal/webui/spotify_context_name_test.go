package webui

import (
	"strings"
	"testing"
)

// The /api/status body of a speaker playing a Spotify session started in the
// Spotify app (#2179, ST10 on v1.10.2): the activation hook pushed the
// slot-less stream with the fixed title "Spotify", and the speaker reports
// that and no station name.
const connectSpotifyNowPlaying = `<?xml version="1.0" encoding="UTF-8" ?><nowPlaying deviceID="device-id-here" source="UPNP" sourceAccount="UPnPUserName"><ContentItem source="UPNP" location="http://192.0.2.1:8888/spotify/stream.ogg" sourceAccount="UPnPUserName" isPresetable="false"><itemName>Spotify</itemName></ContentItem><track>Spotify</track><artist></artist><album></album><stationName></stationName><art artImageStatus="SHOW_DEFAULT_IMAGE" /><time total="0">377</time><playStatus>PLAY_STATE</playStatus><skipPreviousEnabled /><streamType>TRACK_ONDEMAND</streamType></nowPlaying>`

func TestStatusNamesTheSpotifyAppContext(t *testing.T) {
	t.Parallel()
	meta := &fakeSpotifyMeta{table: map[string][2]string{
		"spotify:playlist:chill": {"https://i.scdn.co/chill.jpg", "Jens Chill & Friends"},
	}}
	s := newConnectRecentServer(meta)
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Weightless", Artist: "Marconi Union",
		TrackURI: "spotify:track:t1", ContextURI: "spotify:playlist:chill"})

	got := string(s.withStationName([]byte(connectSpotifyNowPlaying)))
	if !strings.Contains(got, "<stationName>Jens Chill &amp; Friends</stationName>") {
		t.Fatalf("the playlist the Spotify app started is not named: %s", got)
	}
	if !strings.Contains(got, "<itemName>Spotify</itemName>") {
		t.Fatalf("the speaker's own itemName changed: %s", got)
	}

	// The user switches playlists in the Spotify app: the name follows.
	meta.table["spotify:album:a1"] = [2]string{"", "Brand New"}
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Intro", TrackURI: "spotify:track:t2", ContextURI: "spotify:album:a1"})
	got = string(s.withStationName([]byte(connectSpotifyNowPlaying)))
	if !strings.Contains(got, "<stationName>Brand New</stationName>") {
		t.Fatalf("the name did not follow the switch in the Spotify app: %s", got)
	}
}

func TestStatusLeavesSpotifyPlaceholderWhenNothingNamesIt(t *testing.T) {
	t.Parallel()
	cases := map[string]func(s *Server){
		"no Spotify song yet": func(*Server) {},
		// A song without a playlist opens the "Spotify" session card.
		"session without a playlist": func(s *Server) {
			s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Weightless", TrackURI: "spotify:track:t1"})
		},
		// Spotify answered no name: the card keeps the placeholder.
		"no name found": func(s *Server) {
			s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Weightless", ContextURI: "spotify:playlist:secret"})
		},
	}
	for name, setup := range cases {
		s := newConnectRecentServer(&fakeSpotifyMeta{})
		setup(s)
		if got := string(s.withStationName([]byte(connectSpotifyNowPlaying))); got != connectSpotifyNowPlaying {
			t.Errorf("%s: body changed: %s", name, got)
		}
	}
}

func TestStatusContextNameOnlyForTheSlotlessSpotifyStream(t *testing.T) {
	t.Parallel()
	meta := &fakeSpotifyMeta{table: map[string][2]string{
		"spotify:playlist:chill": {"", "Jens Chill"},
	}}
	s := newConnectRecentServer(meta)
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Weightless", ContextURI: "spotify:playlist:chill"})

	others := map[string]string{
		// A key's own stream carries the key's name already.
		"key stream": strings.Replace(connectSpotifyNowPlaying, "/spotify/stream.ogg", "/spotify/stream-3.ogg", 1),
		"radio":      strings.Replace(connectSpotifyNowPlaying, "/spotify/stream.ogg", "/stream/2", 1),
		"speaker names it": strings.Replace(connectSpotifyNowPlaying, "<stationName></stationName>",
			"<stationName>Own Name</stationName>", 1),
		"standby": `<nowPlaying source="STANDBY"><ContentItem source="STANDBY" isPresetable="false" /></nowPlaying>`,
	}
	for name, body := range others {
		if got := string(s.withStationName([]byte(body))); got != body {
			t.Errorf("%s: body changed: %s", name, got)
		}
	}
}
