package pispeaker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// FFplayOptions configures the ffplay-backed Player. ffplay (from FFmpeg) is
// the fallback when mpv is not installed: it has no IPC, so every volume or
// mute change restarts the stream with new flags, Pause stops the process and
// Resume starts the stream from its beginning, and there is no position
// report. For a radio speaker that is an acceptable trade for zero extra
// dependencies beyond the ffmpeg package many Pi images already have.
type FFplayOptions struct {
	// Binary is the ffplay executable. Empty means "ffplay" from PATH.
	Binary string
	// OnEnd runs on a fresh goroutine when ffplay exits without being asked
	// to (stream ended or the decoder gave up).
	OnEnd  func()
	Logger *slog.Logger
}

type ffplayPlayer struct {
	opts   FFplayOptions
	logger *slog.Logger

	mu       sync.Mutex
	volume   int
	muted    bool
	url      string
	paused   bool
	cmd      *exec.Cmd
	exited   chan struct{}
	stopping bool
}

// NewFFplayPlayer returns a Player that drives ffplay, or an error when
// ffplay is not installed.
func NewFFplayPlayer(opts FFplayOptions) (*ffplayPlayer, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Binary == "" {
		bin, err := exec.LookPath("ffplay")
		if err != nil {
			return nil, errors.New("ffplay not found in PATH (install it with: sudo apt install ffmpeg)")
		}
		opts.Binary = bin
	}
	return &ffplayPlayer{opts: opts, logger: opts.Logger, volume: 100}, nil
}

// ffplayArgs builds the command line for one stream. ffplay's -volume takes
// 0-100; mute is the same as volume 0 because ffplay has no mute flag.
func ffplayArgs(volume int, muted bool, url string) []string {
	vol := clampVolume(volume)
	if muted {
		vol = 0
	}
	return []string{
		"-nodisp",
		"-autoexit",
		"-loglevel", "quiet",
		"-volume", strconv.Itoa(vol),
		"-i", url,
	}
}

// ffplayStartupWindow is how long startLocked watches a freshly started
// ffplay for an immediate exit (missing audio device, bad stream, bad flags).
// ffplay has no IPC, so this is the only way to report a failed start as an
// error instead of a silent STOPPED state.
const ffplayStartupWindow = 500 * time.Millisecond

// startLocked launches ffplay for url. Caller holds p.mu.
func (p *ffplayPlayer) startLocked(url string) error {
	cmd := exec.Command(p.opts.Binary, ffplayArgs(p.volume, p.muted, url)...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	p.cmd = cmd
	p.exited = exited
	p.stopping = false
	go p.wait(cmd, exited)
	timer := time.NewTimer(ffplayStartupWindow)
	defer timer.Stop()
	select {
	case <-exited:
		// wait() closed exited after cmd.Wait(), so ProcessState is safe to
		// read. Clear our fields before releasing the lock so wait() does
		// not report this handled startup failure through OnEnd.
		reason := "exited"
		if cmd.ProcessState != nil {
			reason = cmd.ProcessState.String()
		}
		p.cmd = nil
		p.exited = nil
		p.stopping = false
		return fmt.Errorf("ffplay exited before the stream started: %s", reason)
	case <-timer.C:
	}
	p.logger.Info("ffplay started", "url", url, "volume", p.volume, "muted", p.muted)
	return nil
}

// wait reaps ffplay and reports an unrequested exit through OnEnd.
func (p *ffplayPlayer) wait(cmd *exec.Cmd, exited chan struct{}) {
	_ = cmd.Wait()
	close(exited)
	p.mu.Lock()
	if p.cmd == cmd {
		p.cmd = nil
		p.exited = nil
		stopping := p.stopping
		p.stopping = false
		p.mu.Unlock()
		if !stopping && p.opts.OnEnd != nil {
			go p.opts.OnEnd()
		}
		return
	}
	p.mu.Unlock()
}

// stopLocked kills the running ffplay, if any, and waits until it is reaped.
// Caller holds p.mu; the lock is released while waiting so wait() can run.
func (p *ffplayPlayer) stopLocked() {
	if p.cmd == nil {
		return
	}
	p.stopping = true
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	exited := p.exited
	p.mu.Unlock()
	<-exited
	p.mu.Lock()
	p.cmd = nil
	p.exited = nil
	p.stopping = false
}

func (p *ffplayPlayer) Play(_ context.Context, url string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
	p.url = url
	p.paused = false
	return p.startLocked(url)
}

func (p *ffplayPlayer) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
	p.paused = false
	return nil
}

func (p *ffplayPlayer) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
	p.paused = true
	return nil
}

func (p *ffplayPlayer) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.url == "" {
		return errors.New("nothing to resume")
	}
	if p.cmd != nil && !p.paused {
		return nil
	}
	p.paused = false
	return p.startLocked(p.url)
}

// SetVolume restarts the stream at the new level when one is loaded, because
// ffplay reads -volume only at startup. Muted streams stay silent.
func (p *ffplayPlayer) SetVolume(percent int) error {
	percent = clampVolume(percent)
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := p.volume != percent
	p.volume = percent
	if !changed || p.cmd == nil || p.paused || p.url == "" {
		return nil
	}
	p.stopLocked()
	return p.startLocked(p.url)
}

func (p *ffplayPlayer) SetMuted(muted bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := p.muted != muted
	p.muted = muted
	if !changed || p.cmd == nil || p.paused || p.url == "" {
		return nil
	}
	p.stopLocked()
	return p.startLocked(p.url)
}

// Position is unavailable: ffplay has no IPC and no machine-readable clock.
func (p *ffplayPlayer) Position() (pos, dur time.Duration, ok bool) {
	return 0, 0, false
}

func (p *ffplayPlayer) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
	p.url = ""
	p.paused = false
	return nil
}
