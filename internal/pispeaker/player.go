package pispeaker

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Player is the audio output of the Raspberry Pi speaker. mpv is the real
// implementation (player_mpv.go); ffplay is the fallback (player_ffplay.go);
// SilentPlayer is for tests and dry runs.
//
// Implementations must be safe to call from the Speaker while it holds its
// own lock, and must never call OnEnd synchronously from inside a method
// (dispatch it on a new goroutine instead), or the Speaker would deadlock.
type Player interface {
	// Play starts streaming url, replacing whatever played before.
	Play(ctx context.Context, url string) error
	// Stop halts playback and keeps the player usable for the next Play.
	Stop() error
	// Pause pauses the current stream.
	Pause() error
	// Resume continues a paused stream.
	Resume() error
	// SetVolume sets the software volume, 0-100.
	SetVolume(percent int) error
	// SetMuted mutes or unmutes the output.
	SetMuted(muted bool) error
	// Position reports where the stream is and its length when known.
	// ok is false when no clock is available (stopped, or a player without
	// position support).
	Position() (pos, dur time.Duration, ok bool)
	// Close releases the player and its audio device.
	Close() error
}

// SilentPlayer is a Player that keeps time but produces no sound. It is what
// "-player none" selects: the speaker answers the app, presets and state
// changes work, and the log shows what would play.
type SilentPlayer struct {
	logger  *slog.Logger
	mu      sync.Mutex
	volume  int
	muted   bool
	playing bool
	started time.Time
}

// NewSilentPlayer returns a SilentPlayer.
func NewSilentPlayer(logger *slog.Logger) *SilentPlayer {
	if logger == nil {
		logger = slog.Default()
	}
	return &SilentPlayer{logger: logger, volume: 100}
}

func (p *SilentPlayer) Play(_ context.Context, url string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.playing = true
	p.started = time.Now()
	p.logger.Info("silent player: play (no audio output configured)", "url", url, "volume", p.volume, "muted", p.muted)
	return nil
}

func (p *SilentPlayer) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.playing = false
	return nil
}

func (p *SilentPlayer) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.playing {
		p.playing = false
	}
	return nil
}

func (p *SilentPlayer) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.playing = true
	p.started = time.Now()
	return nil
}

func (p *SilentPlayer) SetVolume(percent int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.volume = percent
	return nil
}

func (p *SilentPlayer) SetMuted(muted bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.muted = muted
	return nil
}

func (p *SilentPlayer) Position() (time.Duration, time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.playing {
		return 0, 0, false
	}
	return time.Since(p.started), 0, true
}

func (p *SilentPlayer) Close() error { return nil }
