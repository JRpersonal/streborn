package webui

// The speaker display during playback, on a speaker whose panel STR can draw
// on itself (internal/oled, track.go).
//
// Two independent settings decide what STR draws there while one of its own
// sources plays (radio, Spotify through STR, the network library):
//
//	track on,  clock off  station on top, artist and title below
//	track on,  clock on   the same, with the time at the right of the top line
//	track off, clock on   station on top, the time large below
//	track off, clock off  STR leaves the panel to the speaker
//
// The settings reach beyond STR's own sources, to the speaker's Bluetooth and
// AUX inputs (inputScreenFor):
//
//	Bluetooth, track on, the phone sends a song   the input's name on top,
//	                                              artist and title below, the
//	                                              time in the corner with the
//	                                              clock on (oled.ShowSourceTrack)
//	clock on otherwise                            the input's name large, the
//	                                              time small on top
//	                                              (oled.ShowSourceClock)
//	anything else                                 the firmware's own screen
//
// The firmware's Bluetooth screen is not empty: with a phone that sends the
// song (AVRCP) it turns through artist, title and album by itself (seen on a
// SoundTouch 20, discussion #1305). STR used to put the clock alone over
// that, so switching the clock on took the titles away. The song comes from
// the speaker's own now-playing documents on the bus (panelBoxNowPlaying),
// never from a read of STR's. AUX carries no song and gets the clock or the
// firmware's picture.
//
// The old way of showing the track, re-sending the stream with the new title
// as metadata, makes the speaker re-buffer: about a second of silence at every
// song change. Where the panel is STR's to draw on, the setting takes this
// path instead and the audio stream is never touched. Everywhere else the
// re-buffer path stays exactly as it was, because it is the only channel those
// displays render, and the clock is not offered.
//
// What is on the panel is kept here as one model (panelModel), fed by every
// source that knows the current song: the radio stream's ICY titles, the
// Spotify engine's track changes and the library queue. Each change redraws
// from the model and the settings, so switching a setting or a source shows
// the right screen at once instead of at the next song.
//
// The panel is let go when the stream it belongs to is: the radio proxy no
// longer carrying the stream (HandleStreamEnded), standby or a source change
// away from STR (the agent's gabbo hooks), and both settings switched off.

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/streamproxy"
	"github.com/JRpersonal/streborn/internal/tzrules"
)

// trackPanelSink is the panel side of the setting.
type trackPanelSink interface {
	Supported() bool
	Show(oled.TrackText)
	ShowSourceClock(source string, t oled.TrackText)
	ShowSourceTrack(source string, t oled.TrackText)
	ClearSourceClock(source, reason string)
	Clear(reason string)
}

type oledTrackPanel struct{}

func (oledTrackPanel) Supported() bool       { return oled.TrackSupported() }
func (oledTrackPanel) Show(t oled.TrackText) { oled.ShowTrack(t) }
func (oledTrackPanel) Clear(reason string)   { oled.ClearTrack(reason) }
func (oledTrackPanel) ShowSourceClock(source string, t oled.TrackText) {
	oled.ShowSourceClock(source, t)
}
func (oledTrackPanel) ShowSourceTrack(source string, t oled.TrackText) {
	oled.ShowSourceTrack(source, t)
}
func (oledTrackPanel) ClearSourceClock(source, reason string) {
	oled.ClearSourceClock(source, reason)
}

func (s *Server) panelSink() trackPanelSink {
	if s.trackPanel != nil {
		return s.trackPanel
	}
	return oledTrackPanel{}
}

// trackOnPanel reports whether the track setting draws on the panel here
// (no re-buffering) rather than re-sending the stream.
func (s *Server) trackOnPanel() bool { return s.panelSink().Supported() }

// Kinds of playback the panel model knows.
const (
	panelRadio   = "radio"   // a stream with ICY titles, or one STR knows only by name
	panelSpotify = "spotify" // the Spotify engine's stream
	panelLibrary = "library" // a file from a network library
)

// panelModel is what plays, as far as the panel is concerned. Guarded by
// Server.panelMu.
type panelModel struct {
	kind string
	// station is the name on the top line: the Spotify preset or "Spotify",
	// the library folder. Empty for radio means the name STR started the
	// stream with (lastPlay).
	station string
	// artist and title of the current song; raw is the whole ICY StreamTitle
	// for radio, the fallback when the mode's part is missing.
	artist, title, raw string
	// ended: the radio stream this belonged to is gone (HandleStreamEnded),
	// or the library queue or single library file played out
	// (panelLibraryEnded). The panel stays off until a new title or a new
	// stream.
	ended bool
	// start counts the streams started (panelNewStream and its kin), so the
	// same station started again is a change for the brief track (#2230).
	start uint64
}

// panelState is the panel bookkeeping; embedded in Server.
type panelState struct {
	panelMu sync.Mutex
	panel   panelModel
	// spotifyNow is the Spotify engine's current song (track, artist), kept
	// even while something else plays.
	spotifyNow [2]string
	// spotifyCover is the album cover URL of spotifyNow, kept alongside it and
	// served under the identical staleness gate (CurrentSpotifyMeta) so a
	// companion app can render the real cover during a Spotify preset-key play.
	spotifyCover string
	// boxSource is the source the speaker last switched to (the agent's
	// gabbo hook, PanelSourceChanged); empty until the first switch.
	boxSource string
	// btNow is the song the speaker reports on its Bluetooth input (artist,
	// title), from its own now-playing documents; empty when the phone sends
	// none. Forgotten when the speaker leaves Bluetooth.
	btNow [2]string
	inputArtURL string
	inputCover  []byte
	artGen      uint64
	lastArtPull time.Time
	coverErr    string
	// The zone as the speaker's own firmware last announced it
	// (NoteBoxZoneMembers): the master's deviceID ("" alone) and the members
	// it lists. zoneKnown is false until the first announcement since the
	// agent started.
	zoneKnown   bool
	zoneMaster  string
	zoneMembers []boxapi.ZoneMember
	// groupNote is what the main speaker of this speaker's group last said
	// plays (grouppanel.go); drawn instead of panel while this speaker
	// follows that main speaker.
	groupNote groupPanelNote

	// The speaker's own clock setting (time format and zone), read from
	// /clockDisplay for the time STR draws (speakerClock).
	clockMu    sync.Mutex
	clock      speakerClockSetting
	clockKnown bool
	clockAt    time.Time // the last successful read
	clockTried time.Time
	clockRead  func() (speakerClockSetting, bool) // test seam; nil reads the speaker

	// The brief track (#2230): with the track setting's "at each change"
	// choice the song stands on the panel for briefTrackShow after each
	// change and then goes off. briefKey is the song the window belongs to,
	// briefUntil its end, briefTimer redraws the panel then.
	briefKey   string
	briefUntil time.Time
	briefTimer *time.Timer
	briefDur   time.Duration // test seam; zero is briefTrackShow
	// starts numbers the streams started, for panelModel.start
	starts uint64
}

// briefTrackShow is how long the brief track stays on the panel after a
// change of song or station: long enough to read artist and title once.
const briefTrackShow = 10 * time.Second

// spotifyPanelName is the top line for Spotify started from the Spotify app,
// where STR knows no preset name.
const spotifyPanelName = "Spotify"

// panelNewStream is setLastPlay's: a different stream started. Its name is
// all STR knows until the first song arrives.
func (s *Server) panelNewStream(boxURL, title string) {
	m := panelModel{kind: panelRadio}
	if strings.Contains(boxURL, "/spotify/") {
		m = panelModel{kind: panelSpotify, station: title}
	}
	s.panelMu.Lock()
	s.starts++
	m.start = s.starts
	s.panel = m
	s.panelMu.Unlock()
	s.refreshTrackPanel()
}

// panelStale reports whether the panel model has nothing to show for the
// stream on record: empty since the agent started, or that stream ended.
func (s *Server) panelStale() bool {
	s.panelMu.Lock()
	defer s.panelMu.Unlock()
	return s.panel.kind == "" || s.panel.ended
}

// panelSameStreamAgain is the stream on record started again while the panel
// had nothing for it. The station's last known song comes along: the stream
// proxy reports a title only when it changes, so the song still playing
// would otherwise wait for the next one. A song that changed in between
// arrives with the stream's first metadata block and replaces it.
func (s *Server) panelSameStreamAgain(boxURL, title, lastSong string) {
	m := panelModel{kind: panelRadio}
	if strings.Contains(boxURL, "/spotify/") {
		// the engine's song is kept even while nothing of STR's plays
		s.panelMu.Lock()
		track, artist := s.spotifyNow[0], s.spotifyNow[1]
		s.panelMu.Unlock()
		m = panelModel{kind: panelSpotify, station: title, artist: artist, title: track, raw: joinArtistTitle(artist, track)}
	} else if lastSong != "" {
		m.artist, m.title = splitStreamTitle(lastSong)
		m.raw = strings.TrimSpace(lastSong)
	}
	s.panelMu.Lock()
	s.starts++
	m.start = s.starts
	s.panel = m
	s.panelMu.Unlock()
	s.refreshTrackPanel()
}

// panelRadioTitle is a new ICY StreamTitle. A title arriving while Spotify or
// the library plays is a late one from the stream before and is dropped.
func (s *Server) panelRadioTitle(raw string) {
	s.panelMu.Lock()
	if s.panel.kind == panelSpotify || s.panel.kind == panelLibrary {
		s.panelMu.Unlock()
		return
	}
	artist, title := splitStreamTitle(raw)
	s.panel.kind = panelRadio
	s.panel.artist, s.panel.title, s.panel.raw = artist, title, strings.TrimSpace(raw)
	s.panel.ended = false
	s.panelMu.Unlock()
	s.refreshTrackPanel()
}

// PanelSpotifyTrack is the Spotify engine's "the song changed". It is kept
// even while something else plays, so Spotify started from the app later
// shows its song at once. cover is the album art URL, kept beside the song so
// CurrentSpotifyMeta can hand it to a companion app under the same gate.
func (s *Server) PanelSpotifyTrack(track, artist, cover string) {
	s.panelMu.Lock()
	s.spotifyNow = [2]string{track, artist}
	s.spotifyCover = cover
	isSpotify := s.panel.kind == panelSpotify
	if isSpotify {
		s.panel.artist, s.panel.title, s.panel.raw = artist, track, joinArtistTitle(artist, track)
	}
	s.panelMu.Unlock()
	if isSpotify {
		s.refreshTrackPanel()
	}
}

// panelUPnPSource is the firmware's source name the speaker is on while STR
// plays its own streams through UPnP, the Spotify relay among them. A stop,
// standby or a switch to Bluetooth/AUX moves boxSource off it.
const panelUPnPSource = "UPNP"

// CurrentSpotifyMeta returns the live Spotify song while Spotify is the
// speaker's current playback, and (zero, false) otherwise. Title is
// "Artist - Title" (just the title when the engine named no artist); Track,
// Artist and Art carry the components so a companion app can render the real
// cover. It is the fallback the stream proxy's /api/stream/title consults when
// the radio StreamTitle is empty, which is the case during a Spotify preset-key
// play: the Spotify stream runs through the proxy with no ICY metadata, yet the
// engine knows the song. Requested by a companion-app developer so remote apps
// show the song and its cover then.
//
// Staleness: spotifyNow (and its cover) are kept even after playback stops (so
// Spotify started from the app later shows at once), so returning them blindly
// would serve a stale song after Stop or standby. The whole reply is gated on
// the panel model instead of a timestamp, which a long track would outlive:
// Spotify must be the active kind (a switch to radio or a library file changes
// panel.kind) and not ended, AND the speaker must still be on the UPnP source
// it plays Spotify through (a stop, standby or a switch to Bluetooth/AUX moves
// boxSource off it via PanelSourceChanged). Each of those turns the fallback
// off at once. The cover rides the exact same gate: it is read from the same
// locked state only when the gate passes, so it can never outlive the song.
func (s *Server) CurrentSpotifyMeta() (streamproxy.SpotifyTitleMeta, bool) {
	s.panelMu.Lock()
	defer s.panelMu.Unlock()
	if s.panel.kind != panelSpotify || s.panel.ended || s.boxSource != panelUPnPSource {
		return streamproxy.SpotifyTitleMeta{}, false
	}
	track, artist := s.spotifyNow[0], s.spotifyNow[1]
	if track == "" {
		return streamproxy.SpotifyTitleMeta{}, false
	}
	return streamproxy.SpotifyTitleMeta{
		Title:  joinArtistTitle(artist, track),
		Track:  track,
		Artist: artist,
		Art:    s.spotifyCover,
	}, true
}

// PanelSpotifyActive is "the speaker was just pointed at the Spotify stream"
// from the Spotify app: the panel shows the engine's current song.
func (s *Server) PanelSpotifyActive() {
	s.panelMu.Lock()
	track, artist := s.spotifyNow[0], s.spotifyNow[1]
	s.starts++
	s.panel = panelModel{kind: panelSpotify, station: spotifyPanelName, artist: artist, title: track, raw: joinArtistTitle(artist, track), start: s.starts}
	s.panelMu.Unlock()
	s.refreshTrackPanel()
}

// panelLibraryTrack is a library file that started: folder is the queue's
// folder name ("" for a single file), the song by artist and title.
func (s *Server) panelLibraryTrack(folder, artist, title string) {
	s.panelMu.Lock()
	s.panel = panelModel{kind: panelLibrary, station: folder, artist: artist, title: title, raw: joinArtistTitle(artist, title)}
	s.panelMu.Unlock()
	s.refreshTrackPanel()
}

func joinArtistTitle(artist, title string) string {
	if artist == "" {
		return title
	}
	if title == "" {
		return artist
	}
	return artist + " - " + title
}

// panelText is what the panel shows for the model and the two settings;
// false when STR leaves the panel to the speaker.
func (s *Server) panelText() (oled.TrackText, bool) {
	trackOn, clockOn := s.displayTrackEnabled(), s.displayClockEnabled()
	if !trackOn && !clockOn {
		return oled.TrackText{}, false
	}
	s.panelMu.Lock()
	m := s.panel
	// A member of a group shows what the main speaker plays (#1465): its own
	// model holds whatever it played before it joined. The main speaker has
	// already put its station's name in.
	fromMain := s.followingGroupNoteLocked()
	if fromMain {
		m = s.groupNote.model
	}
	s.panelMu.Unlock()
	if m.ended || m.kind == "" {
		return oled.TrackText{}, false
	}
	if m.kind == panelRadio && !fromMain {
		if lp := s.play.current(); lp != nil {
			m.station = lp.title
		}
	}
	if trackOn && s.displayTrackBrief() {
		// the track only for a few seconds after each change: then the
		// clock alone when it was switched on by hand, or nothing at all
		trackOn = s.briefTrackShowing(strings.Join([]string{m.kind, strconv.FormatUint(m.start, 10), m.station, m.artist, m.title, m.raw}, "\x00"))
		if !trackOn {
			clockOn = s.displayClockAfterBrief()
		}
		if !trackOn && !clockOn {
			return oled.TrackText{}, false
		}
	}
	t := oled.TrackText{Station: m.station}
	if trackOn {
		switch s.displayTrackMode() {
		case "title":
			t.Title = m.title
		case "artist":
			t.Title = m.artist
		default:
			t.Artist, t.Title = m.artist, m.title
		}
		if t.Title == "" {
			t.Artist, t.Title = "", m.raw
		}
		// Nothing known about the song (a station without titles, the first
		// seconds of a stream): its name is the screen.
		if t.Title == "" {
			t.Station, t.Title = "", m.station
		}
	}
	if clockOn {
		c := s.speakerClock()
		t.Clock, t.Hour12, t.Zone = true, c.hour12, c.zone
	}
	if t.Station == "" && t.Artist == "" && t.Title == "" && !t.Clock {
		return oled.TrackText{}, false
	}
	return t, true
}

// refreshTrackPanel draws the model with the current settings, or lets the
// panel go when there is nothing to draw. A no-op on a speaker without a
// supported panel.
func (s *Server) refreshTrackPanel() { s.refreshTrackPanelBecause("nothing to show") }

// refreshTrackPanelBecause is refreshTrackPanel with the reason logged when
// the panel is let go.
func (s *Server) refreshTrackPanelBecause(reason string) {
	go s.pullAirPlayArt()
	// The members of a group this speaker leads draw the same model on
	// their panels (grouppanel.go); told only when it changed. First, and on
	// a speaker without a panel too: its members may have one.
	s.shareGroupPanel()
	p := s.panelSink()
	if !p.Supported() {
		return
	}
	if src, label, ok := s.panelInput(); ok {
		// one of the speaker's own inputs: its song, the clock or the
		// firmware's screen
		switch kind, t := s.inputPanelText(src, label); kind {
		case onInputTrack:
			p.ShowSourceTrack(src, t)
		case onInputClock:
			p.ShowSourceClock(src, t)
		default:
			// nothing of STR's to show here (any more): end the input screen,
			// but only that. src was read a moment ago; when the speaker has
			// left the input since, the screen now up belongs to the new
			// source and stays.
			//
			// The firmware gets its flip thread back and draws its own screen
			// the next time it has something to draw (a new song from the
			// phone, a volume change); until then the panel can stay black,
			// which the look after the release logs (oled darkwatch.go). STR
			// has nothing that asks a playing speaker to repaint: the one
			// nudge it has is a standby request, for a speaker in standby
			// only.
			p.ClearSourceClock(src, reason)
		}
		return
	}
	if t, ok := s.panelText(); ok {
		p.Show(t)
		return
	}
	p.Clear(reason)
}

// briefTrackShowing reports whether the brief track window for the song key
// is open. A key it has not seen before opens a new window of briefTrackShow
// and sets a timer that redraws the panel when it closes. Takes panelMu.
func (s *Server) briefTrackShowing(key string) bool {
	now := time.Now()
	s.panelMu.Lock()
	defer s.panelMu.Unlock()
	if key != s.briefKey {
		d := s.briefDur
		if d <= 0 {
			d = briefTrackShow
		}
		s.briefKey, s.briefUntil = key, now.Add(d)
		if s.briefTimer != nil {
			s.briefTimer.Stop()
		}
		s.briefTimer = time.AfterFunc(d, s.briefTrackOver)
	}
	return now.Before(s.briefUntil)
}

// briefTrackOver is the brief track's timer: the window closed, so the panel
// is drawn again, now without the track.
func (s *Server) briefTrackOver() {
	s.logger.Debug("display brief track time over")
	s.refreshTrackPanelBecause("brief track shown")
}

// restartBriefTrack makes the next draw open a new brief track window, so a
// setting changed while music plays shows the song once at once.
func (s *Server) restartBriefTrack() {
	s.panelMu.Lock()
	s.briefKey = ""
	s.panelMu.Unlock()
}

// panelInput reports whether the speaker is on one of its own inputs where
// the clock may stand in for the firmware's picture (oled.SourceClockLabel),
// with the firmware's source name and the label shown on top.
func (s *Server) panelInput() (src, label string, ok bool) {
	s.panelMu.Lock()
	src = s.boxSource
	s.panelMu.Unlock()
	label, ok = oled.SourceClockLabel(src)
	return src, label, ok
}

// bluetoothSource is the firmware's name of the Bluetooth input, the one
// input that reports a song.
const bluetoothSource = "BLUETOOTH"
const airplaySource = "AIRPLAY"

func inputReportsSong(src string) bool {
	return src == bluetoothSource || src == airplaySource
}

// inputScreen is what STR does with the panel on one of the speaker's inputs.
type inputScreen int

const (
	// onInputFirmware leaves the panel to the firmware's own screen.
	onInputFirmware inputScreen = iota
	// onInputClock is the input's name on top and the time large.
	onInputClock
	// onInputTrack is the input's name on top, artist and title below, and the
	// time in the corner with the clock on.
	onInputTrack
)

// inputScreenFor decides the screen on the input src from the two display
// settings and whether the input reports a song (an artist or a title). Only
// Bluetooth does; there the song wins over the clock alone, because that is
// what the firmware's own screen shows and what radio gives with both
// settings on. Without a song the clock setting decides alone, as it always
// did, and with nothing to show the panel is the firmware's.
func inputScreenFor(src string, clockOn, trackOn, hasSong bool) inputScreen {
	switch {
	case inputReportsSong(src) && trackOn && hasSong:
		return onInputTrack
	case clockOn:
		return onInputClock
	}
	return onInputFirmware
}

// inputPanelKind is inputScreenFor for this server, with the song the input
// reports and the clock setting. It asks the speaker nothing.
func (s *Server) inputPanelKind(src string) (kind inputScreen, artist, title string, clockOn bool) {
	trackOn, clockOn := s.displayTrackEnabled(), s.displayClockEnabled()
	if inputReportsSong(src) {
		s.panelMu.Lock()
		artist, title = s.btNow[0], s.btNow[1]
		s.panelMu.Unlock()
		if trackOn && (artist != "" || title != "") && s.displayTrackBrief() {
			// the phone's song only for a few seconds after each change
			trackOn = s.briefTrackShowing(strings.Join([]string{src, artist, title}, "\x00"))
			if !trackOn {
				clockOn = s.displayClockAfterBrief()
			}
		}
	}
	return inputScreenFor(src, clockOn, trackOn, artist != "" || title != ""), artist, title, clockOn
}

// inputPanelText is the screen for the input src with its text. label is the
// input's name on top. May ask the speaker for its time format.
func (s *Server) inputPanelText(src, label string) (inputScreen, oled.TrackText) {
	kind, artist, title, clockOn := s.inputPanelKind(src)
	if kind == onInputFirmware {
		return kind, oled.TrackText{}
	}
	t := oled.TrackText{Station: label}
	if kind == onInputTrack {
		// the same parts the track mode picks on STR's own sources
		switch s.displayTrackMode() {
		case "title":
			t.Title = title
		case "artist":
			t.Title = artist
		default:
			t.Artist, t.Title = artist, title
		}
		if t.Title == "" {
			t.Artist, t.Title = "", joinArtistTitle(artist, title)
		}
	}
	if clockOn {
		c := s.speakerClock()
		t.Clock, t.Hour12, t.Zone = true, c.hour12, c.zone
	}
	if kind == onInputTrack {
		s.panelMu.Lock()
		cover := s.inputCover
		s.panelMu.Unlock()
		if len(cover) == oled.CoverSize*oled.CoverSize && s.displayCoverLayout() == "art" {
			t.Cover, t.CoverW, t.CoverH = string(cover), oled.CoverSize, oled.CoverSize
			t.CoverOnly = true
			t.Artist, t.Title, t.Station = "", "", ""
		}
	}
	return kind, t
}

// panelBoxNowPlaying takes a <nowPlaying> document the speaker's own bus
// just carried (NoteBoxNowPlaying). On the Bluetooth input it holds the song
// the phone sends: the firmware fills <artist> and <track> from AVRCP, the
// same fields its own Bluetooth screen turns through. A song that changed
// while the speaker is on Bluetooth redraws the panel; a document without
// one (the phone disconnected, an app that sends no titles) takes the song
// off again. Documents of every other source are not this model's business.
// Must not block: the bus read loop calls it, and the redraw may ask the
// speaker for its time format.
func (s *Server) panelBoxNowPlaying(raw []byte) {
	if !bytes.Contains(raw, []byte(`"`+bluetoothSource+`"`)) && !bytes.Contains(raw, []byte(`"`+airplaySource+`"`)) {
		return
	}
	np := boxapi.ParseNowPlaying(raw)
	if np == nil || !inputReportsSong(np.Source) {
		return
	}
	song := [2]string{strings.TrimSpace(np.Artist), strings.TrimSpace(np.Track)}
	art := strings.TrimSpace(np.Art)
	if np.ArtStatus != "" && np.ArtStatus != "IMAGE_PRESENT" {
		art = ""
	}
	s.panelMu.Lock()
	changed := s.btNow != song
	s.btNow = song
	onInput := s.boxSource == np.Source
	artChanged := art != s.inputArtURL
	s.panelMu.Unlock()
	if artChanged {
		s.wantCover(art)
	}
	if (changed || artChanged) && onInput && s.trackOnPanel() {
		go s.refreshTrackPanel()
	}
}

// PanelSourceChanged is for the agent's gabbo hook: the speaker switched to
// src. Switching to Bluetooth or AUX puts STR's screen up there when the
// settings ask for one; leaving them is the hook's own business (the panel
// side drops the input screen on any switch, and a return to STR's source
// redraws via RefreshTrackPanel). Does not block: it runs on the gabbo read
// loop, and the redraw may ask the speaker for its time format.
func (s *Server) PanelSourceChanged(src string) {
	s.panelMu.Lock()
	s.boxSource = src
	if !inputReportsSong(src) {
		s.btNow = [2]string{}
		s.inputArtURL = ""
		s.inputCover = nil
		s.artGen++
	}
	s.panelMu.Unlock()
	if _, ok := oled.SourceClockLabel(src); !ok || !s.trackOnPanel() {
		return
	}
	// With nothing of STR's to show there is nothing to do: the panel side
	// has already let go on the switch, and the firmware's screen stays.
	if kind, _, _, _ := s.inputPanelKind(src); kind != onInputFirmware {
		go s.refreshTrackPanel()
	}
}

// RefreshTrackPanel is for the agent's gabbo hook: the speaker is back on one
// of STR's sources, so the screen for what plays comes back without waiting
// for the next song.
func (s *Server) RefreshTrackPanel() { s.refreshTrackPanel() }

// showTrackOnPanelNow redraws right after a display setting changed. It does
// not ask the speaker whether it plays: BoseApp is the part that stops
// answering for minutes at a time (measured on a Portable, 2026-10-13
// 18:26, 160 s), and a setting switched on in such a window then stayed
// invisible until the next song. The panel side already keeps off a speaker
// in standby or on another source (oled.SetTrackSource), and the model is
// empty until something of STR's played.
func (s *Server) showTrackOnPanelNow() {
	s.refreshTrackPanel()
}

// applyPanelSetting shows the change of a display setting at once: the new
// screen while the speaker plays, or the panel handed back when both are off.
// Async, so the POST returns before any box I/O.
func (s *Server) applyPanelSetting() {
	if !s.trackOnPanel() {
		return
	}
	if !s.displayTrackEnabled() && !s.displayClockEnabled() {
		go s.clearTrackPanel("setting off")
		return
	}
	go s.showTrackOnPanelNow()
}

// clearTrackPanel takes the track off the panel. Cheap when nothing shows;
// a no-op on a speaker without a supported panel.
func (s *Server) clearTrackPanel(reason string) {
	p := s.panelSink()
	if !p.Supported() {
		return
	}
	p.Clear(reason)
}

// HandleStreamEnded is the stream proxy's "the stream the title belonged to
// has ended" (no successor within its grace): whatever plays next is not that
// radio track any more. Spotify and the library do not run through the proxy,
// so a radio stream ending behind them leaves their screen alone.
func (s *Server) HandleStreamEnded() {
	s.panelMu.Lock()
	radio := s.panel.kind == panelRadio
	if radio {
		s.panel.ended = true
	}
	// A member of a group shows the main speaker's track, not its own
	// stream's: the stream it played before it joined ending is no reason to
	// take that off (#1465).
	following := s.followingGroupNoteLocked()
	s.panelMu.Unlock()
	// The members of a group this speaker leads let the song go too.
	s.shareGroupPanel()
	if following {
		return
	}
	if _, _, onInput := s.panelInput(); onInput {
		// the speaker left the stream for Bluetooth or AUX: whatever the
		// panel shows there is not the radio's to end
		return
	}
	if radio {
		s.clearTrackPanel("stream ended")
	}
}

// panelLibraryEnded is the library's HandleStreamEnded: the last track of a
// queue or a single library file finished and STR stopped the speaker. The
// library model is marked ended, so no later redraw (a source frame read as
// STR's source coming back, a setting switched, the brief track's timer) puts
// that song back on the panel; it stays off until something new plays. A
// field case (ST20, v1.19.0): about 20 s after an album ended, STR's own
// preset re-sync made the speaker announce LOCAL_INTERNET_RADIO, the redraw
// that follows found the library model still live, and the last song stood on
// the panel with the clock until standby. A model of another kind (a radio or
// Spotify stream started since) is not the library's to end.
func (s *Server) panelLibraryEnded(reason string) {
	s.panelMu.Lock()
	library := s.panel.kind == panelLibrary && !s.panel.ended
	if library {
		s.panel.ended = true
	}
	following := s.followingGroupNoteLocked()
	s.panelMu.Unlock()
	if !library {
		return
	}
	// The members of a group this speaker leads let the song go too.
	s.shareGroupPanel()
	if following {
		return
	}
	if _, _, onInput := s.panelInput(); onInput {
		// the speaker is on Bluetooth or AUX: that screen is not the
		// library's to end
		return
	}
	s.clearTrackPanel(reason)
}

// ClearTrackPanel is for the agent's gabbo hooks: a stop, standby or a source
// change away from STR takes the track off the panel.
func (s *Server) ClearTrackPanel(reason string) { s.clearTrackPanel(reason) }

// ---- the clock setting ----

// defaultDisplayClockPath is the NAND flag file for "show the time on the
// speaker display during playback" (default off); "1" means on.
const defaultDisplayClockPath = "/mnt/nv/streborn/display-clock-on-playback"

// clockPathFor keeps a test override of displayTrackPath and the clock flag
// together, like modePathFor.
func clockPathFor(enabledPath string) string {
	if enabledPath == "" || enabledPath == defaultDisplayTrackPath {
		return defaultDisplayClockPath
	}
	return enabledPath + ".clock"
}

// displayClockEnabled reports whether the time is shown during playback. Only
// meaningful where STR draws on the panel.
func (s *Server) displayClockEnabled() bool {
	// On by default where STR draws on the panel, like the track itself
	// (displayTrackEnabled); "0" keeps a user's "off".
	return readBoolFlag(clockPathFor(s.displayTrackPath), s.trackOnPanel())
}

// displayClockAfterBrief reports whether the clock stays on the panel once
// the brief track's window has closed (#2230). The brief choice promises a
// dark panel after the song, so the clock's default-on does not count there:
// only a clock the user switched on by hand (the flag file holding "1")
// stays. Everywhere else displayClockEnabled decides as before.
func (s *Server) displayClockAfterBrief() bool {
	return readBoolFlag(clockPathFor(s.displayTrackPath), false)
}

// displayClockReported is the clock setting as the apps' toggle shows it.
// With the track on and brief, a clock that is only on by default never
// shows after the window (displayClockAfterBrief), so the toggle says off to
// match the dark panel; switching it on writes "1" and the clock stays.
// Everywhere else it is displayClockEnabled.
func (s *Server) displayClockReported() bool {
	if s.displayTrackEnabled() && s.displayTrackBrief() {
		return s.displayClockAfterBrief()
	}
	return s.displayClockEnabled()
}

// defaultDisplayTrackBriefPath is the NAND flag file for the track setting's
// "only for a few seconds at each change" choice (#2230); "1" means brief,
// absent or "0" the track stays on the panel.
const defaultDisplayTrackBriefPath = "/mnt/nv/streborn/display-track-brief"

// briefPathFor keeps a test override of displayTrackPath and the brief flag
// together, like modePathFor.
func briefPathFor(enabledPath string) string {
	if enabledPath == "" || enabledPath == defaultDisplayTrackPath {
		return defaultDisplayTrackBriefPath
	}
	return enabledPath + ".brief"
}

const defaultDisplayCoverLayoutPath = "/mnt/nv/streborn/display-cover-layout"

func coverLayoutPathFor(enabledPath string) string {
	if enabledPath == "" || enabledPath == defaultDisplayTrackPath {
		return defaultDisplayCoverLayoutPath
	}
	return enabledPath + ".cover"
}

func (s *Server) displayCoverLayout() string {
	b, err := os.ReadFile(coverLayoutPathFor(s.displayTrackPath))
	if err != nil {
		return "art"
	}
	switch m := strings.ToLower(strings.TrimSpace(string(b))); m {
	case "text", "art":
		return m
	default:
		return "art"
	}
}

func (s *Server) persistCoverLayout(mode string) error {
	return persistFlagFile(coverLayoutPathFor(s.displayTrackPath), mode)
}

// displayTrackBrief reports whether the track shows only briefly after each
// change of song or station. Only meaningful where STR draws on the panel:
// the re-send path has nothing to take off again.
func (s *Server) displayTrackBrief() bool {
	return readBoolFlag(briefPathFor(s.displayTrackPath), false)
}

// clockRetry spaces out reads of the speaker's clock setting after one failed.
const clockRetry = 5 * time.Minute

// clockReread is how long a clock setting read from the speaker is kept
// before the next draw reads it again. The standby clock keeper rewrites a
// fixed offset at the next standby or wake once a zone's daylight saving
// moves it (internal/standbyclock), and the Bose app can change the zone; an
// hour keeps STR's time with those without reading on every song.
const clockReread = time.Hour

// speakerClockSetting is the part of the speaker's /clockDisplay setting the
// time STR draws follows.
type speakerClockSetting struct {
	hour12 bool
	zone   oled.ClockZone
	// zoneKey is timezoneInfo and userOffsetMinute as read, so a read that
	// changed nothing keeps the same zone (and the panel's cache with it).
	zoneKey string
}

// speakerClock reports the speaker's own clock setting (12 or 24 hours, and
// its zone), so STR's time reads the same as the speaker's standby clock.
// Read from the firmware once and kept for clockReread; a failed first read
// counts as 24 hours in the agent's time.Local and is tried again at most
// every few minutes, never in a loop. A failed re-read keeps the last one.
func (s *Server) speakerClock() speakerClockSetting {
	s.clockMu.Lock()
	defer s.clockMu.Unlock()
	if s.clockKnown && time.Since(s.clockAt) < clockReread {
		return s.clock
	}
	if !s.clockTried.IsZero() && time.Since(s.clockTried) < clockRetry {
		return s.clock
	}
	s.clockTried = time.Now()
	read := s.clockRead
	if read == nil {
		read = s.readSpeakerClock
	}
	if c, ok := read(); ok {
		if s.clockKnown && c.zoneKey == s.clock.zoneKey {
			c.zone = s.clock.zone
		}
		if !s.clockKnown || c.zoneKey != s.clock.zoneKey {
			s.logger.Debug("display clock: the speaker's clock setting", "hour12", c.hour12, "zone", c.zoneKey)
		}
		s.clock, s.clockKnown, s.clockAt = c, true, s.clockTried
	}
	return s.clock
}

// forgetSpeakerClock makes the next clock draw read the setting again: the
// clock setting was just switched, a cheap moment to pick up a change.
func (s *Server) forgetSpeakerClock() {
	s.clockMu.Lock()
	s.clockKnown, s.clockTried = false, time.Time{}
	s.clockMu.Unlock()
}

// readSpeakerClock asks the firmware's /clockDisplay for its clock setting.
func (s *Server) readSpeakerClock() (speakerClockSetting, bool) {
	if s.boxHost == "" {
		return speakerClockSetting{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+s.boxHost+":8090/clockDisplay", nil)
	if err != nil {
		return speakerClockSetting{}, false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return speakerClockSetting{}, false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil || resp.StatusCode != http.StatusOK {
		return speakerClockSetting{}, false
	}
	return parseClockDisplay(body)
}

// parseClockDisplay reads a /clockDisplay answer: timeFormat
// (TIME_FORMAT_12HOUR_ID or TIME_FORMAT_24HOUR_ID) and the zone
// (clockDisplayZone). ok is false without a timeFormat.
func parseClockDisplay(body []byte) (speakerClockSetting, bool) {
	var cd struct {
		Config struct {
			UserEnable       string `xml:"userEnable,attr"`
			TimeFormat       string `xml:"timeFormat,attr"`
			TimezoneInfo     string `xml:"timezoneInfo,attr"`
			UserOffsetMinute string `xml:"userOffsetMinute,attr"`
		} `xml:"clockConfig"`
	}
	if xml.Unmarshal(body, &cd) != nil || cd.Config.TimeFormat == "" {
		return speakerClockSetting{}, false
	}
	c := cd.Config
	return speakerClockSetting{
		hour12:  strings.Contains(c.TimeFormat, "12"),
		zone:    clockDisplayZone(c.TimezoneInfo, c.UserOffsetMinute, strings.TrimSpace(c.UserEnable) == "true"),
		zoneKey: strings.TrimSpace(c.TimezoneInfo) + " " + strings.TrimSpace(c.UserOffsetMinute),
	}, true
}

// clockDisplayZone is the zone the speaker's standby clock shows its time in,
// from its timezoneInfo and userOffsetMinute (minutes east of UTC), worked
// out the way the firmware does it:
//
//   - a real zone ("America/Vancouver") is resolved from STR's own zone data
//     (internal/tzrules), as the standby clock keeper measures it; where the
//     firmware's own rules for it are outdated the keeper has already
//     replaced it with a fixed offset. The firmware adds userOffsetMinute on
//     top even then (live 2026-06-01; desktop-app clockDisplayXML), so this
//     does too. STR and the Bose app write 0 there.
//   - NOT_SET is the raw UTC clock shifted by userOffsetMinute, which is how
//     the keeper writes the stand-in for an outdated zone (-420 for
//     Vancouver's permanent UTC-7).
//
// The zero ClockZone (the agent's time.Local, as before) when the setting
// says nothing usable: an unknown zone, an unreadable or implausible offset,
// or NOT_SET with no offset on a clock that is switched off, which is the
// firmware's out-of-box state and no setting of the owner's.
func clockDisplayZone(timezoneInfo, userOffsetMinute string, enabled bool) oled.ClockZone {
	tz := strings.TrimSpace(timezoneInfo)
	off, err := strconv.Atoi(strings.TrimSpace(userOffsetMinute))
	offOK := err == nil && off >= -14*60 && off <= 14*60
	if tz != "" && !strings.EqualFold(tz, "NOT_SET") {
		loc, lerr := tzrules.Load(tz)
		if lerr != nil {
			return oled.ClockZone{}
		}
		z := oled.ClockZone{Loc: loc}
		if offOK {
			z.ShiftMin = off
		}
		return z
	}
	if !offOK || (off == 0 && !enabled) {
		return oled.ClockZone{}
	}
	return oled.ClockZone{Loc: time.FixedZone(fixedZoneName(off), off*60)}
}

// fixedZoneName names a fixed offset the way a log reads it: "UTC-07:00".
func fixedZoneName(off int) string {
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	return fmt.Sprintf("UTC%s%02d:%02d", sign, off/60, off%60)
}

// handleDisplayClock reads or sets "show the time on the speaker display
// during playback" (default off). GET returns {supported, enabled}, where
// supported says STR draws on this speaker's panel (the setting does nothing
// elsewhere); POST {enabled} persists it and redraws at once.
func (s *Server) handleDisplayClock(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"supported": s.trackOnPanel(), "enabled": s.displayClockReported()})
	case http.MethodPost:
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if !decodeJSONRequest(w, r, 4096, &body) {
			return
		}
		val := "0"
		if body.Enabled {
			val = "1"
		}
		if err := persistFlagFile(clockPathFor(s.displayTrackPath), val); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = exec.Command("sync").Run()
		s.logger.Info("display-clock set", "enabled", body.Enabled)
		s.forgetSpeakerClock()
		s.applyPanelSetting()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": body.Enabled})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
