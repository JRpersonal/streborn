// Package pispeaker turns a Raspberry Pi into an STR speaker of its own
// (discussion #1670).
//
// A SoundTouch speaker runs the STR agent next to the Bose firmware: the
// firmware fetches a stream URL over UPnP and decodes it, and the agent
// answers the app's HTTP API. A Raspberry Pi has no Bose firmware, so this
// package supplies the missing half in software: it owns the player state
// (now playing, volume, mute, standby, presets, recently played) and serves
// the slice of the agent's HTTP API the ST Reborn app uses, so the Pi shows
// up in the app as an ordinary speaker and plays radio stations and direct
// stream URLs through the Pi's own audio output (HDMI, the headphone jack
// wired to a speaker's AUX input, a USB sound card or a Bluetooth sink).
//
// The phone remote page is the ordinary ST Reborn phone remote
// (internal/webui): the agent port serves the same page a SoundTouch speaker
// serves, and the page hides the keys it has no hardware for. What is
// deliberately not here: Spotify (needs the go-librespot sidecar), multiroom
// groups and stereo pairs, alarms, webhooks and over-the-air agent updates.
// The app's requests for those features get a clear refusal instead of a
// silent failure.
package pispeaker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recent"
	"github.com/JRpersonal/streborn/speakername"
)

// Playback states and sources, using the names the Bose firmware reports in
// its now_playing document so the desktop app's existing parsers work
// unchanged.
const (
	PlayState  = "PLAY_STATE"
	PauseState = "PAUSE_STATE"
	StopState  = "STOP_STATE"

	SourceUPNP    = "UPNP"
	SourceStandby = "STANDBY"
	SourceInvalid = "INVALID_SOURCE"

	// DefaultVolume is the level a fresh installation starts at.
	DefaultVolume = 35

	// defaultModel is shown in the app when no -model is configured.
	defaultModel = "Raspberry Pi"
	// defaultName is used when neither -name nor a saved rename exists.
	defaultName = "STR Pi Speaker"
)

// Config describes how a Speaker is built.
type Config struct {
	// Logger receives the speaker's diagnostics. Defaults to slog.Default().
	Logger *slog.Logger
	// DataDir holds settings.json, presets.json and recent.json. Required.
	DataDir string
	// Name is the initial display name, used only until the owner renames
	// the speaker in the app (renames are persisted in settings.json).
	Name string
	// Model is what the app shows as the speaker's model.
	Model string
	// DeviceID is the speaker's identity (12 uppercase hex characters by
	// convention, like a MAC without separators). Random when empty.
	DeviceID string
	// Region is the ISO 3166-1 alpha-2 country code used for radio search.
	Region string
	// Version and Build are reported by /api/agent/version.
	Version string
	Build   string
	// Player is the audio output. Defaults to SilentPlayer (no sound), which
	// is useful for tests and dry runs.
	Player Player
	// Presets and Recent override the stores loaded from DataDir. Tests use
	// this to supply in-memory stores.
	Presets *presets.Store
	Recent  *recent.Store
}

// Refusal is an error that carries the HTTP answer to give the app.
type Refusal struct {
	Status  int
	Code    string
	Message string
}

func (r *Refusal) Error() string { return r.Message }

func refuse(status int, code, msg string) *Refusal {
	return &Refusal{Status: status, Code: code, Message: msg}
}

// Track is the media the speaker is playing or last played.
type Track struct {
	URL         string
	Title       string
	Artist      string
	Album       string
	Art         string
	Homepage    string
	Mime        string
	DurationSec int
	// IsRadio marks an open-ended stream (a radio station): it has no end
	// and no duration, so it is filed in Recently played under "radio".
	IsRadio bool
}

// Snapshot is a consistent copy of the speaker state for the HTTP handlers.
type Snapshot struct {
	Name       string
	Model      string
	DeviceID   string
	Region     string
	Volume     int
	Muted      bool
	Source     string
	PlayStatus string
	Track      *Track
	Standby    bool
}

// settingsDoc is the on-disk settings.json. Pointers distinguish "not set"
// from a real zero value (volume 0, unmuted).
type settingsDoc struct {
	Name   string `json:"name,omitempty"`
	Volume *int   `json:"volume,omitempty"`
	Muted  *bool  `json:"muted,omitempty"`
	Region string `json:"region,omitempty"`
}

// Speaker is one Raspberry Pi acting as an STR speaker.
type Speaker struct {
	logger   *slog.Logger
	dataDir  string
	model    string
	deviceID string
	version  string
	build    string
	presets  *presets.Store
	recent   *recent.Store
	player   Player

	// streamSourceHTTPClient replaces the guarded client of the phone page's
	// stream source calls in tests whose stream server is an httptest server
	// on loopback, which the guard refuses. nil means streamSourceClient
	// (http.go).
	streamSourceHTTPClient *http.Client

	// opMu serialises playback control while the player may wait on the
	// network. The state lock mu is never held across those waits, so status
	// and version requests stay fast.
	opMu       sync.Mutex
	mu         sync.Mutex
	name       string
	region     string
	volume     int
	muted      bool
	standby    bool
	source     string
	playStatus string
	cur        *Track
	playError  string
	playStart  time.Time
	onRename   func(name string)
}

// New loads the stores and settings from cfg.DataDir and returns a ready
// speaker. Nothing is played and no port is opened until the caller runs the
// HTTP handlers.
func New(cfg Config) (*Speaker, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		return nil, errors.New("pispeaker: data directory required")
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	s := &Speaker{
		logger:     cfg.Logger,
		dataDir:    cfg.DataDir,
		model:      strings.TrimSpace(cfg.Model),
		deviceID:   strings.ToUpper(strings.TrimSpace(cfg.DeviceID)),
		version:    cfg.Version,
		build:      cfg.Build,
		name:       strings.TrimSpace(cfg.Name),
		region:     strings.ToUpper(strings.TrimSpace(cfg.Region)),
		volume:     DefaultVolume,
		source:     SourceInvalid,
		playStatus: StopState,
	}
	if s.model == "" {
		s.model = defaultModel
	}
	if s.deviceID == "" {
		s.deviceID = RandomDeviceID()
	}
	if s.version == "" {
		s.version = "1.0.0"
	}
	// settings.json: a missing file is a fresh install; a broken file is
	// logged and replaced by the defaults rather than refusing to start.
	if b, err := os.ReadFile(s.settingsPath()); err == nil {
		var doc settingsDoc
		if jerr := json.Unmarshal(b, &doc); jerr != nil {
			s.logger.Warn("settings.json is unreadable, using defaults", "err", jerr)
		} else {
			if n := speakername.Sanitise(doc.Name); n != "" {
				s.name = n
			}
			if doc.Volume != nil {
				s.volume = clampVolume(*doc.Volume)
			}
			if doc.Muted != nil {
				s.muted = *doc.Muted
			}
			if r := strings.ToUpper(strings.TrimSpace(doc.Region)); r != "" {
				s.region = r
			}
		}
	} else if !os.IsNotExist(err) {
		s.logger.Warn("settings.json could not be read, using defaults", "err", err)
	}
	if s.name == "" {
		s.name = defaultName
	}

	if cfg.Presets != nil {
		s.presets = cfg.Presets
	} else {
		st, err := presets.Load(s.presetsPath())
		if err != nil {
			s.logger.Warn("presets.json could not be loaded, starting with none", "err", err)
		}
		if st == nil {
			st = presets.New()
		}
		s.presets = st
	}
	if cfg.Recent != nil {
		s.recent = cfg.Recent
	} else {
		rs, err := recent.Load(s.recentPath())
		if err != nil {
			s.logger.Warn("recent.json could not be loaded, starting empty", "err", err)
		}
		if rs == nil {
			rs = recent.New()
		}
		s.recent = rs
	}

	if cfg.Player != nil {
		s.player = cfg.Player
	} else {
		s.player = NewSilentPlayer(s.logger)
	}
	// The player keeps its own volume and mute between streams: hand it the
	// restored values now so the very first stream starts at the right level.
	_ = s.player.SetVolume(s.volume)
	_ = s.player.SetMuted(s.muted)
	return s, nil
}

func (s *Speaker) settingsPath() string { return filepath.Join(s.dataDir, "settings.json") }
func (s *Speaker) presetsPath() string  { return filepath.Join(s.dataDir, "presets.json") }
func (s *Speaker) recentPath() string   { return filepath.Join(s.dataDir, "recent.json") }

// Name is the current display name.
func (s *Speaker) Name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.name
}

// Model is the model string shown in the app.
func (s *Speaker) Model() string { return s.model }

// DeviceID is the speaker's stable identity.
func (s *Speaker) DeviceID() string { return s.deviceID }

// Version is the agent version reported to the app.
func (s *Speaker) Version() string { return s.version }

// Build is the build stamp reported to the app.
func (s *Speaker) Build() string { return s.build }

// Region is the configured ISO country code (may be empty).
func (s *Speaker) Region() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.region
}

// Presets exposes the preset store (the HTTP handlers use it).
func (s *Speaker) Presets() *presets.Store { return s.presets }

// Recent exposes the recently-played ring.
func (s *Speaker) Recent() *recent.Store { return s.recent }

// SetOnRename registers a callback invoked after a successful rename, so the
// mDNS announcement can follow (the main command uses it for that).
func (s *Speaker) SetOnRename(fn func(name string)) {
	s.mu.Lock()
	s.onRename = fn
	s.mu.Unlock()
}

// Snapshot returns a copy of the current state.
func (s *Speaker) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := Snapshot{
		Name:       s.name,
		Model:      s.model,
		DeviceID:   s.deviceID,
		Region:     s.region,
		Volume:     s.volume,
		Muted:      s.muted,
		Source:     s.source,
		PlayStatus: s.playStatus,
		Standby:    s.standby,
	}
	if s.cur != nil {
		t := *s.cur
		snap.Track = &t
	}
	return snap
}

// Play starts streaming t through the player. Any stream already playing is
// replaced. A player failure is returned as a *Refusal (502) and leaves the
// previous state visible in PlayError.
func (s *Speaker) Play(ctx context.Context, t Track) error {
	t.URL = strings.TrimSpace(t.URL)
	if !isHTTPURL(t.URL) {
		return refuse(http.StatusBadRequest, "stream-url-invalid", "This speaker can only play http(s) stream URLs.")
	}
	t.Title = strings.TrimSpace(t.Title)
	if t.Title == "" {
		t.Title = hostOf(t.URL)
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.playLocked(ctx, t)
}

// playLocked opens t without holding s.mu: opening a stream can wait several
// seconds for the player, and status reads must not queue behind it. Caller
// holds s.opMu.
func (s *Speaker) playLocked(ctx context.Context, t Track) error {
	err := s.player.Play(ctx, t.URL)
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if stopErr := s.player.Stop(); stopErr != nil {
			s.logger.Warn("play: player stop after failed start failed", "err", stopErr)
		}
		s.mu.Lock()
		s.playError = err.Error()
		// The player may already have dropped the old station before the new
		// one failed, so the status must say stopped, not playing.
		s.playStatus = StopState
		s.mu.Unlock()
		s.logger.Warn("play: audio player could not start the stream", "url", t.URL, "err", err)
		return refuse(http.StatusBadGateway, "player-failed", "The audio player on the Raspberry Pi could not start the stream: "+err.Error())
	}
	s.mu.Lock()
	cur := t
	s.cur = &cur
	s.standby = false
	s.source = SourceUPNP
	s.playStatus = PlayState
	s.playError = ""
	s.playStart = time.Now()
	s.fileRecentLocked(&cur)
	s.mu.Unlock()
	s.logger.Info("play: started", "title", cur.Title, "url", cur.URL, "radio", cur.IsRadio)
	return nil
}

// PlaySlot recalls a stored preset. Radio presets (and presets saved without
// a type) play their stream URL. Spotify, folder and native-service presets
// are refused with a clear message: their engines do not exist on a Pi.
func (s *Speaker) PlaySlot(ctx context.Context, slot int) (presets.Preset, error) {
	if !presets.ValidSlot(slot) {
		return presets.Preset{}, refuse(http.StatusBadRequest, "invalid-slot", "invalid slot, must be 1-12")
	}
	p, ok := s.presets.Get(slot)
	if !ok {
		// 409, not 404: the desktop app reads any 404 under /api/ as "this
		// is not an STR agent" and drops the speaker's cached port.
		return presets.Preset{}, refuse(http.StatusConflict, "preset-not-configured", "preset not configured")
	}
	switch p.Type {
	case "", "radio":
		if !isHTTPURL(p.StreamURL) {
			return presets.Preset{}, refuse(http.StatusUnprocessableEntity, "stream-url-invalid", "This preset has no playable stream.")
		}
		err := s.Play(ctx, Track{
			URL:         p.StreamURL,
			Title:       p.Name,
			Artist:      p.Artist,
			Album:       p.Album,
			Art:         p.Art,
			Homepage:    p.Homepage,
			DurationSec: p.DurationSec,
			IsRadio:     p.DurationSec <= 0,
		})
		return p, err
	case "spotify":
		return presets.Preset{}, refuse(http.StatusUnprocessableEntity, "unsupported-on-pi",
			"Spotify presets are not supported on the Raspberry Pi speaker. It plays internet radio and direct stream URLs.")
	case "queue":
		return presets.Preset{}, refuse(http.StatusUnprocessableEntity, "unsupported-on-pi",
			"Folder presets are not supported on the Raspberry Pi speaker. Play a single track from the Library instead.")
	case presets.TypeNative:
		return presets.Preset{}, refuse(http.StatusUnprocessableEntity, "unsupported-on-pi",
			"This music service is not available on the Raspberry Pi speaker.")
	default:
		return presets.Preset{}, refuse(http.StatusUnprocessableEntity, "unsupported-on-pi",
			"This preset type is not supported on the Raspberry Pi speaker.")
	}
}

// Stop halts playback but keeps the last track, so Resume (or switching the
// speaker back on) plays it again.
func (s *Speaker) Stop() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	if s.standby {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if err := s.player.Stop(); err != nil {
		return refuse(http.StatusBadGateway, "player-failed", "The audio player did not stop: "+err.Error())
	}
	s.mu.Lock()
	if s.cur != nil {
		s.source = SourceUPNP
	}
	s.playStatus = StopState
	s.mu.Unlock()
	s.logger.Info("playback stopped")
	return nil
}

// Pause pauses a playing stream. On any other state it is a no-op.
func (s *Speaker) Pause() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	if s.standby || s.playStatus != PlayState {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if err := s.player.Pause(); err != nil {
		return refuse(http.StatusBadGateway, "player-failed", "The audio player did not pause: "+err.Error())
	}
	s.mu.Lock()
	if s.playStatus == PlayState {
		s.playStatus = PauseState
	}
	s.mu.Unlock()
	s.logger.Info("playback paused")
	return nil
}

// Resume continues a paused stream, or restarts the last stopped track.
func (s *Speaker) Resume(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	if s.standby {
		s.mu.Unlock()
		return s.powerLocked(ctx, true)
	}
	if s.playStatus == PlayState {
		s.mu.Unlock()
		return nil
	}
	if s.cur == nil {
		s.mu.Unlock()
		return refuse(http.StatusConflict, "nothing-to-resume", "Nothing to resume: no station has played yet.")
	}
	paused := s.playStatus == PauseState
	cur := *s.cur
	s.mu.Unlock()
	if paused {
		if err := s.player.Resume(); err == nil {
			s.mu.Lock()
			if s.playStatus == PauseState {
				s.playStatus = PlayState
				s.playError = ""
			}
			s.mu.Unlock()
			return nil
		}
		// The player lost the paused stream (an ffplay fallback, or a
		// recycled engine): start the track again instead of failing.
	}
	err := s.player.Play(ctx, cur.URL)
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if stopErr := s.player.Stop(); stopErr != nil {
			s.logger.Warn("resume: player stop after failed start failed", "err", stopErr)
		}
		s.mu.Lock()
		s.playError = err.Error()
		s.playStatus = StopState
		s.mu.Unlock()
		s.logger.Warn("resume: audio player could not start the stream", "url", cur.URL, "err", err)
		return refuse(http.StatusBadGateway, "player-failed", "The audio player on the Raspberry Pi could not resume the stream: "+err.Error())
	}
	s.mu.Lock()
	s.source = SourceUPNP
	s.playStatus = PlayState
	s.playError = ""
	s.playStart = time.Now()
	s.mu.Unlock()
	s.logger.Info("playback resumed", "title", cur.Title)
	return nil
}

// Power switches the speaker off (standby: the stream stops, the source reads
// STANDBY) or on (the last track plays again).
func (s *Speaker) Power(ctx context.Context, on bool) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.powerLocked(ctx, on)
}

// powerLocked switches standby without holding s.mu across player calls.
// Caller holds s.opMu.
func (s *Speaker) powerLocked(ctx context.Context, on bool) error {
	if !on {
		s.mu.Lock()
		if s.standby {
			s.mu.Unlock()
			return nil
		}
		s.mu.Unlock()
		if err := s.player.Stop(); err != nil {
			s.logger.Warn("power off: player stop failed", "err", err)
		}
		s.mu.Lock()
		s.standby = true
		s.source = SourceStandby
		s.playStatus = StopState
		s.mu.Unlock()
		s.logger.Info("standby")
		return nil
	}
	s.mu.Lock()
	if !s.standby {
		s.mu.Unlock()
		return nil
	}
	s.standby = false
	s.source = SourceUPNP
	s.playStatus = StopState
	var cur *Track
	if s.cur != nil {
		cp := *s.cur
		cur = &cp
	}
	s.mu.Unlock()
	if cur == nil {
		return nil
	}
	err := s.player.Play(ctx, cur.URL)
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if stopErr := s.player.Stop(); stopErr != nil {
			s.logger.Warn("wake: player stop after failed start failed", "err", stopErr)
		}
		s.mu.Lock()
		s.playError = err.Error()
		s.standby = true
		s.source = SourceStandby
		s.playStatus = StopState
		s.mu.Unlock()
		s.logger.Warn("wake: audio player could not start the stream", "url", cur.URL, "err", err)
		return refuse(http.StatusBadGateway, "player-failed", "The audio player on the Raspberry Pi could not start the stream: "+err.Error())
	}
	s.mu.Lock()
	s.playStatus = PlayState
	s.playError = ""
	s.playStart = time.Now()
	s.mu.Unlock()
	s.logger.Info("woke from standby", "title", cur.Title)
	return nil
}

// PlayerEnded is the players' callback for a stream that ended on its own
// (end of file, or a network error that stopped the decoder). It moves the
// speaker to STOPPED unless the user already stopped, paused or powered it
// off. Safe to call from any goroutine.
func (s *Speaker) PlayerEnded() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.standby || s.playStatus != PlayState {
		return
	}
	s.playStatus = StopState
	if s.source == "" || s.source == SourceInvalid {
		s.source = SourceUPNP
	}
	s.logger.Info("playback ended")
}

// SetVolume sets the player volume (0-100, clamped) and persists it.
func (s *Speaker) SetVolume(v int) int {
	v = clampVolume(v)
	s.opMu.Lock()
	s.mu.Lock()
	s.volume = v
	s.persistLocked()
	s.mu.Unlock()
	_ = s.player.SetVolume(v)
	s.opMu.Unlock()
	s.logger.Info("volume set", "value", v)
	return v
}

// SetMuted mutes or unmutes the player and persists the flag.
func (s *Speaker) SetMuted(muted bool) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	s.muted = muted
	s.persistLocked()
	s.mu.Unlock()
	err := s.player.SetMuted(muted)
	if err != nil {
		return refuse(http.StatusBadGateway, "player-failed", "The audio player did not take the mute change: "+err.Error())
	}
	s.logger.Info("mute set", "muted", muted)
	return nil
}

// Rename changes the display name (sanitised the way the app expects) and
// notifies the rename callback, which re-announces it over mDNS.
func (s *Speaker) Rename(name string) (string, error) {
	name = speakername.Sanitise(name)
	if name == "" {
		return "", refuse(http.StatusBadRequest, "name-empty", "name empty")
	}
	s.mu.Lock()
	s.name = name
	s.persistLocked()
	cb := s.onRename
	s.mu.Unlock()
	if cb != nil {
		cb(name)
	}
	s.logger.Info("speaker renamed", "name", name)
	return name, nil
}

// SetRegion stores the ISO country code used for default radio language.
func (s *Speaker) SetRegion(cc string) (string, error) {
	cc = strings.ToUpper(strings.TrimSpace(cc))
	if len(cc) != 2 || cc[0] < 'A' || cc[0] > 'Z' || cc[1] < 'A' || cc[1] > 'Z' {
		return "", refuse(http.StatusBadRequest, "region-invalid", "country must be ISO 3166-1 alpha-2")
	}
	s.mu.Lock()
	s.region = cc
	s.persistLocked()
	s.mu.Unlock()
	return cc, nil
}

// Position reports where the current stream is, and the track length when it
// is known. ok is false when nothing with a running clock is loaded.
func (s *Speaker) Position() (posSec, durSec int, ok bool) {
	s.mu.Lock()
	status := s.playStatus
	track := s.cur
	standby := s.standby
	s.mu.Unlock()
	if standby || track == nil || (status != PlayState && status != PauseState) {
		return 0, 0, false
	}
	pos, dur, has := s.player.Position()
	if !has {
		return 0, 0, false
	}
	posSec = int(pos.Seconds())
	if posSec < 0 {
		posSec = 0
	}
	durSec = track.DurationSec
	if durSec <= 0 && dur > 0 && !track.IsRadio {
		durSec = int(dur.Seconds())
	}
	return posSec, durSec, true
}

// PlayError is the player's message from the last failed play, "" after a
// successful one. Shown on the status page and in /api/debug/state.
func (s *Speaker) PlayError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.playError
}

// Close flushes the recent ring and stops the audio player. The HTTP handlers
// must not be used afterwards.
func (s *Speaker) Close() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.recent != nil {
		_ = s.recent.Flush()
	}
	if s.player != nil {
		return s.player.Close()
	}
	return nil
}

// fileRecentLocked records a play in the recently-played ring. Caller holds
// s.mu.
func (s *Speaker) fileRecentLocked(t *Track) {
	if s.recent == nil || t.URL == "" {
		return
	}
	src := "radio"
	if !t.IsRadio {
		src = "upnp"
	}
	s.recent.Add(recent.Entry{
		TS:          time.Now().UTC().Format(time.RFC3339),
		Source:      src,
		CardKey:     t.URL,
		CardName:    t.Title,
		CardArt:     t.Art,
		CardURL:     t.URL,
		Track:       "",
		Homepage:    t.Homepage,
		Mime:        t.Mime,
		DurationSec: t.DurationSec,
		Artist:      t.Artist,
		Album:       t.Album,
	})
}

// persistLocked writes settings.json durably. A failure is logged, not
// returned: a full or read-only SD card must not make the speaker refuse a
// volume change. Caller holds s.mu.
func (s *Speaker) persistLocked() {
	vol, muted := s.volume, s.muted
	doc := settingsDoc{Name: s.name, Volume: &vol, Muted: &muted, Region: s.region}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		s.logger.Warn("settings: encode failed", "err", err)
		return
	}
	if err := atomicfile.WriteFile(s.settingsPath(), b, 0o644); err != nil {
		s.logger.Warn("settings: write failed", "err", err)
	}
}

func clampVolume(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func isHTTPURL(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return raw
	}
	return u.Hostname()
}

// RandomDeviceID returns 12 uppercase hex characters derived from
// crypto/rand, in the same shape as a MAC address without separators.
func RandomDeviceID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand never fails on supported platforms; keep a deterministic
		// fallback anyway so the speaker still starts.
		return "535452504900"
	}
	b[0] = (b[0] | 0x02) & 0xfe // locally administered, unicast
	return strings.ToUpper(hex.EncodeToString(b))
}
