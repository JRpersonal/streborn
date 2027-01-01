package main

// This file was split out of app.go (wave-1 move-only refactor):
// now-playing readouts: stream bitrate/title, track position, and Spotify now playing.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// StreamBitrate returns the agent's currently-detected stream bitrate in
// kbit/s (icy-br, or a throughput sample), or 0 if none/unavailable.
// Routed through boxDo so it self-heals across :8888 / :17008 like every
// other box call. The frontend previously did a raw fetch pinned to
// box.port, which silently failed on BCO speakers (Portable, ST20-spotty)
// reachable only on :17008, so the live bitrate never showed there.
func (a *App) StreamBitrate(host string, port int) int {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/stream/bitrate", "", "")
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	var out struct {
		Bitrate int `json:"bitrate"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0
	}
	return out.Bitrate
}

// TrackPos is where the speaker is inside the current track, and how long that
// track is. A Duration of 0 means "no end", which is what radio reports and is
// a normal answer, not a failure: the UI then shows the elapsed time without a
// bar (#399). Both are -1 when the speaker could not be asked at all, so the
// caller can leave the previous reading alone instead of snapping the bar back
// to zero on one missed poll.
//
// Seekable is the speaker's own answer to "can this track be jumped in": true
// only for a music-library file it fetches itself (discussion #1207). The
// frontend makes the bar clickable on this and never guesses it from the
// source. An agent that predates the field leaves it false.
//
// Clock is where the reading came from (#2253): "speaker" (the speaker's own
// AVTransport, or its now_playing time for a track it plays itself, such as
// its own Spotify entry), "spotify" (the go-librespot engine's position in
// the song) or "none", when what plays has no position at all (Bluetooth,
// AUX, AirPlay, a TV input). With "none" both numbers are -1 like a failed read, and the
// frontend shows no playing time for the track. An agent before #2253 sends
// no clock, read as "".
type TrackPos struct {
	PositionSec int    `json:"positionSec"`
	DurationSec int    `json:"durationSec"`
	Seekable    bool   `json:"seekable"`
	Clock       string `json:"clock"`
}

// TrackPosition reads both at once.
//
// ONE struct, not two return values, and that is the whole bug fix. Wails
// cannot express a bound method with two results: for an output count of two
// it keeps the FIRST and treats the second as an error, so a second int is
// dropped before it ever leaves Go (internal/binding/boundMethod.go). The
// generated signature said Promise<number|number>, which hid it in plain
// sight, and the frontend destructured the answer as a pair, which throws on a
// plain number and was swallowed by the catch around the poll.
//
// So the desktop progress bar never had a duration and never drew. Worse, the
// elapsed time it did show was not a reading at all: the poll failed on every
// tick, so the clock was pure client-side extrapolation from zero. Reported
// three times, diagnosed wrong twice, because the duration genuinely IS sent
// when the track starts and the phone page, which fetches /api/position itself
// and reads the fields by name, has always drawn the bar correctly (#845).
//
// Routed through boxDo like the other agent reads, so it self-heals across
// :8888 and :17008.
func (a *App) TrackPosition(host string, port int) TrackPos {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/position", "", "")
	if err != nil {
		return TrackPos{PositionSec: -1, DurationSec: -1}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return TrackPos{PositionSec: -1, DurationSec: -1}
	}
	var out struct {
		OK       bool   `json:"ok"`
		Position int    `json:"positionSec"`
		Duration int    `json:"durationSec"`
		Seekable bool   `json:"seekable"`
		Clock    string `json:"clock"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return TrackPos{PositionSec: -1, DurationSec: -1}
	}
	if !out.OK {
		return TrackPos{PositionSec: -1, DurationSec: -1, Clock: out.Clock}
	}
	return TrackPos{PositionSec: out.Position, DurationSec: out.Duration, Seekable: out.Seekable, Clock: out.Clock}
}

// SeekTrack jumps to positionSec inside the playing music-library track, for
// a click on the progress bar (discussion #1207). The agent decides whether
// what plays can be positioned at all and answers with a reason when not
// (radio, Spotify, a paused speaker); that reason comes back as the error.
// Routed through boxDo like every other box call, so it reaches a speaker on
// :8888 and on :17008 alike.
func (a *App) SeekTrack(host string, port int, positionSec int) error {
	if positionSec < 0 {
		return fmt.Errorf("position %d is before the start of the track", positionSec)
	}
	b, _ := json.Marshal(map[string]int{"positionSec": positionSec})
	return a.queuePost(host, port, "/api/seek", string(b))
}

// QueueServerAlive tells a speaker's agent that a media server announced itself
// again (its SSDP alive, heard by this app), so the "music server not
// responding" line of a queue that server ended stops showing in the app and on
// the phone page (#1890). The agent asks no server itself. An older agent
// without the endpoint answers 404, which is ignored like any other failure:
// the line then clears on the next play, as before.
func (a *App) QueueServerAlive(host string, port int, location string) error {
	b, _ := json.Marshal(map[string]string{"location": location})
	return a.queuePost(host, port, "/api/queue/server-alive", string(b))
}

// SpotifyBitrate returns the bitrate the agent measured from the live
// go-librespot Ogg stream in kbit/s, or 0 if Spotify is idle/unavailable.
// Spotify presets carry no radio-browser bitrate, so the tile reads the
// real measured stream rate here instead of a hardcoded nominal. Routed
// through boxDo so it self-heals across :8888 / :17008 like StreamBitrate.
func (a *App) SpotifyBitrate(host string, port int) int {
	resp, err := a.boxDo(host, port, http.MethodGet, "/spotify/info", "", "")
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	var out struct {
		Bitrate int `json:"bitrate"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0
	}
	return out.Bitrate
}

// StreamTitle returns the live ICY StreamTitle the agent parsed from the radio
// stream currently proxied, or "" when the station sends no metadata. The app
// shows it next to the station name as the now-playing track. Routed through
// boxDo so it self-heals across :8888 / :17008 like StreamBitrate.
func (a *App) StreamTitle(host string, port int) string {
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/stream/title", "", "")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var out struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return ""
	}
	return out.Title
}

// StreamTitleState is the live radio title plus whether the station playing
// is flagged as sending "Title - Artist" (the agent then already turned the
// title round). Swapped is false on an agent that predates the flag.
type StreamTitleState struct {
	Title   string `json:"title"`
	Swapped bool   `json:"swapped"`
}

// StreamTitleInfo is StreamTitle with the station's swap flag, for the
// now-playing line and its "artist and title are the wrong way round" toggle.
func (a *App) StreamTitleInfo(host string, port int) StreamTitleState {
	var out StreamTitleState
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/stream/title", "", "")
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

// SetStreamTitleSwap flags (or unflags) the station playing now as sending its
// ICY title "Title - Artist". The agent keeps the flag per station on the
// speaker and returns the corrected live title, so the app can show it at once.
func (a *App) SetStreamTitleSwap(host string, port int, swap bool) (string, error) {
	body, _ := json.Marshal(map[string]bool{"swap": swap})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/stream/title-swap", "application/json", string(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.Title, nil
}

// SpotifyNowPlaying returns the live Spotify state for the UI: measured
// bitrate plus the current track title, artist and cover URL (from
// go-librespot's events). Empty fields when nothing is playing. Routed
// through boxDo so it self-heals across :8888 / :17008.
type SpotifyNow struct {
	Bitrate int    `json:"bitrate"`
	Track   string `json:"track"`
	Artist  string `json:"artist"`
	Cover   string `json:"cover"`
	Context string `json:"context"` // current playlist/album URI (for a long-press save)
	// TrackURI and AlbumURI are the spotify: URIs of the song and of the album
	// (the show for a podcast episode) its cover belongs to, for the links to
	// Spotify in the player. "" on an older agent or engine.
	TrackURI string `json:"trackUri,omitempty"`
	AlbumURI string `json:"albumUri,omitempty"`
	Account  string `json:"account"` // current go-librespot login
	// AccountNames maps every account id the speaker has learned a display name
	// for to that name (internal/spotify/accountnames.go). The app prints a
	// preset's account and the Spotify view's login list from it, never the id.
	// Without the field here the decode dropped it and no name ever arrived.
	AccountNames map[string]string `json:"accountNames,omitempty"`
	// PremiumRequired is true when the box's Spotify account is free/open, which
	// cannot do the autonomous on-demand playback a preset recall needs (#45). The
	// Spotify view shows a "recall needs Premium" note when set.
	PremiumRequired bool `json:"premiumRequired"`
	// AudioKeyRefused is true when Spotify just refused the audio key for a run
	// of tracks, which the listener sees as a playlist racing past in silence.
	// Nothing on the speaker causes it and nothing on the speaker fixes it, so
	// the app's job is only to say what happened.
	AudioKeyRefused bool `json:"audioKeyRefused"`
	// AccountRefused is the sticky form: Spotify refused the account the
	// speaker's engine is logged in as, and that account has not played through
	// the engine since (internal/spotify/accountrefused.go). It survives reboots
	// and clears only when the account streams audio, so the app can keep a
	// short notice up for as long as it is true. AccountRefusedName is the
	// account's display name when the speaker knows it. Both absent on an older
	// agent, which the app then reads as false and falls back to
	// AudioKeyRefused.
	AccountRefused     bool   `json:"accountRefused"`
	AccountRefusedName string `json:"accountRefusedName,omitempty"`
	// BlockedAccounts lists every account the speaker knows Spotify blocks,
	// the one logged in now or not (internal/spotify/blockedaccounts.go): by
	// id, which the app never prints, so it can name the account from
	// AccountNames on the Spotify page. nil on an older agent and when nothing
	// is blocked: no badge then.
	BlockedAccounts []SpotifyBlockedAccount `json:"blockedAccounts,omitempty"`
	// KeySaveGate is true on an agent that refuses to store a Spotify key no
	// account on the speaker could play (#2434). A save that went through on
	// such an agent was judged there, so the app drops its own after-save
	// notices. false on an older agent.
	KeySaveGate bool `json:"keySaveGate"`
	// CanRecall reports whether a Spotify preset key on this speaker could play
	// at all (a live session or a stored credential). A POINTER on purpose: an
	// agent older than this field sends nothing, and nil has to stay
	// distinguishable from a real false, or every speaker on an older agent
	// would silently be treated as unable to recall.
	CanRecall *bool `json:"canRecall"`
	// SavedLoginBlocked is "free" or "refused" when nobody is signed in on the
	// speaker and none of the Spotify logins it keeps can play
	// (internal/spotify/savedloginblocked.go). "" otherwise and on an older
	// agent.
	SavedLoginBlocked string `json:"savedLoginBlocked,omitempty"`
	// Product is the account plan the speaker read from Spotify ("premium",
	// "free", "open"), or "" when it could not find out (Spotify answering 429,
	// a token without the scope, no engine). The save gate shows a soft hint
	// on "" because premiumRequired false cannot tell Premium from "unknown".
	Product string `json:"product"`
	// PlayModes is the playlist's shuffle and repeat as the speaker's engine
	// has them now (#2058). nil on an agent older than the player's Spotify
	// shuffle and repeat buttons, and when the engine did not answer: the
	// buttons stay hidden then.
	PlayModes *SpotifyPlayModes `json:"playModes,omitempty"`
}

// SpotifyBlockedAccount is one account Spotify blocks on the speaker. Kind is
// "refused" (Spotify refuses its audio on (STR); Free when the speaker knows it
// is a free account), "loginRejected" (Spotify rejected its saved login) or
// "noLogin" (a key on the speaker is saved under the account and the speaker
// holds no login of it, discussion #1077). Passed through as it comes.
type SpotifyBlockedAccount struct {
	Account string `json:"account"`
	Kind    string `json:"kind"`
	Free    bool   `json:"free,omitempty"`
	// Premium: a refused account whose stored plan reads Premium. The key
	// badge's tooltip then adds that a Premium that ran out looks the same
	// (spotifykeyblock.js); without the field here the decode dropped it.
	Premium bool `json:"premium,omitempty"`
	// KeysPlay: a key saved under the account plays anyway, with another
	// account the speaker knows to work. The key cards leave the red badge
	// off such a key (#2353).
	KeysPlay bool `json:"keysPlay,omitempty"`
}

func (a *App) SpotifyNowPlaying(host string, port int) SpotifyNow {
	var out SpotifyNow
	resp, err := a.boxDo(host, port, http.MethodGet, "/spotify/info", "", "")
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

// SpotifyQualityState is the engine's streaming-quality preference as the UI
// needs it: the configured bitrate, and whether a change is still waiting for
// an engine restart (a change never interrupts running playback, #728).
//
// AutoSupported is true when the speaker's agent knows the plan-dependent
// default (320 kbps on Premium, 160 otherwise). Then Choice is the explicit
// per-speaker choice (0 while the default applies) and Reason says why Bitrate
// is what it is: "chosen", "premium-default", "free-default" or
// "plan-unknown". An older agent leaves all three empty.
type SpotifyQualityState struct {
	OK            bool   `json:"ok"`
	Bitrate       int    `json:"bitrate"`
	Pending       bool   `json:"pending"`
	Applied       bool   `json:"applied"`
	AutoSupported bool   `json:"autoSupported"`
	Choice        int    `json:"choice"`
	Reason        string `json:"reason"`
}

// spotifyQualityAnswer is what the agent's /spotify/quality sends back, for
// GET and POST alike. Choice is a pointer so a missing field (older agent)
// is distinguishable from 0 (automatic).
type spotifyQualityAnswer struct {
	OK      bool   `json:"ok"`
	Bitrate int    `json:"bitrate"`
	Pending bool   `json:"pending"`
	Applied bool   `json:"applied"`
	Choice  *int   `json:"choice"`
	Reason  string `json:"reason"`
}

func (q spotifyQualityAnswer) state() SpotifyQualityState {
	st := SpotifyQualityState{Bitrate: q.Bitrate, Pending: q.Pending, Applied: q.Applied, Reason: q.Reason}
	if q.Choice != nil {
		st.AutoSupported = true
		st.Choice = *q.Choice
	}
	return st
}

// SpotifyQuality reads the speaker's configured Spotify streaming bitrate
// (GET /spotify/quality). OK=false when the agent is unreachable or predates
// the endpoint.
func (a *App) SpotifyQuality(host string, port int) SpotifyQualityState {
	resp, err := a.boxDo(host, port, http.MethodGet, "/spotify/quality", "", "")
	if err != nil {
		return SpotifyQualityState{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SpotifyQualityState{}
	}
	var out spotifyQualityAnswer
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return SpotifyQualityState{}
	}
	st := out.state()
	st.OK = true
	return st
}

// SetSpotifyQuality sets the speaker's Spotify streaming bitrate
// (POST /spotify/quality). kbps 0 returns to the plan-dependent default (only
// on an agent with AutoSupported). Applied=false means the speaker stored the
// choice and applies it once playback stops.
func (a *App) SetSpotifyQuality(host string, port int, kbps int) SpotifyQualityState {
	body := fmt.Sprintf(`{"bitrate":%d}`, kbps)
	resp, err := a.boxDo(host, port, http.MethodPost, "/spotify/quality", "application/json", body)
	if err != nil {
		return SpotifyQualityState{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SpotifyQualityState{}
	}
	var out spotifyQualityAnswer
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return SpotifyQualityState{}
	}
	st := out.state()
	st.OK = out.OK
	// An older agent sends no "pending" on POST; applied is the source of truth.
	st.Pending = !out.Applied
	return st
}
