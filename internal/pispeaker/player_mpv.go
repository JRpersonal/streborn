package pispeaker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// MPVOptions configures the mpv-backed Player. mpv is the preferred engine:
// one long-lived process (started lazily on the first Play) controlled over
// its JSON IPC socket, so volume, pause, stop and "stream ended" need no
// process restarts and the audio device never gets a second opener.
type MPVOptions struct {
	// Binary is the mpv executable. Empty means "mpv" from PATH.
	Binary string
	// AudioDevice is passed as --audio-device when set (for example
	// "alsa/hdmi" or "pulse/alsa_output.hdmi-stereo"); empty uses mpv's
	// system default.
	AudioDevice string
	// OnEnd runs on a fresh goroutine when a stream reaches its end or the
	// decoder fails. The Speaker uses it to move to STOPPED.
	OnEnd  func()
	Logger *slog.Logger
}

// mpvRun is one mpv process plus the IPC connection to it.
type mpvRun struct {
	cmd    *exec.Cmd
	conn   net.Conn
	enc    *json.Encoder
	exited chan struct{} // closed after cmd.Wait returned and run was unlinked
}

type mpvReply struct {
	Error     string          `json:"error"`
	Data      json.RawMessage `json:"data"`
	Event     string          `json:"event"`
	Reason    string          `json:"reason"`
	FileError string          `json:"file_error"`
	RequestID int             `json:"request_id"`
}

type mpvPlayer struct {
	opts   MPVOptions
	logger *slog.Logger

	mu     sync.Mutex // serialises commands; callers of commandLocked hold it
	volume int
	muted  bool
	run    *mpvRun
	closed bool

	// rmu guards the reply routing only. readLoop uses rmu, never mu: a
	// command waits for its reply while mu is held, so taking mu in readLoop
	// would block the reply and turn every command into a timeout.
	rmu      sync.Mutex
	pending  map[int]chan mpvReply
	nextID   int
	playWait chan mpvReply
}

// NewMPVPlayer returns a Player that drives mpv, or an error when mpv is not
// installed. No process is started until the first Play.
func NewMPVPlayer(opts MPVOptions) (*mpvPlayer, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Binary == "" {
		bin, err := exec.LookPath("mpv")
		if err != nil {
			return nil, errors.New("mpv not found in PATH (install it with: sudo apt install mpv)")
		}
		opts.Binary = bin
	}
	return &mpvPlayer{
		opts:    opts,
		logger:  opts.Logger,
		volume:  100,
		pending: map[int]chan mpvReply{},
	}, nil
}

// mpvArgs builds the command line for the long-lived idle mpv process.
func mpvArgs(sock string, volume int, muted bool, audioDevice string) []string {
	args := []string{
		"--no-config",
		"--ytdl=no",
		"--idle=yes",
		"--no-video",
		"--no-terminal",
		"--input-ipc-server=" + sock,
		fmt.Sprintf("--volume=%d", clampVolume(volume)),
	}
	if muted {
		args = append(args, "--mute=yes")
	}
	if audioDevice != "" {
		args = append(args, "--audio-device="+audioDevice)
	}
	return args
}

// ensureLocked starts mpv when it is not running. Caller holds p.mu.
func (p *mpvPlayer) ensureLocked() error {
	if p.closed {
		return errors.New("player is closed")
	}
	if p.run != nil {
		return nil
	}
	sock := filepath.Join(os.TempDir(), fmt.Sprintf("streborn-pi-mpv-%d-%d.sock", os.Getpid(), time.Now().UnixNano()))
	_ = os.Remove(sock)
	cmd := exec.Command(p.opts.Binary, mpvArgs(sock, p.volume, p.muted, p.opts.AudioDevice)...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start mpv: %w", err)
	}
	exited := make(chan struct{})
	// Wait for mpv to create its IPC socket. The first start also opens the
	// audio device, which can take a moment on a Pi.
	deadline := time.Now().Add(8 * time.Second)
	var conn net.Conn
	var err error
	for {
		conn, err = net.DialTimeout("unix", sock, 300*time.Millisecond)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			go func() { _ = cmd.Wait(); close(exited) }()
			<-exited
			_ = os.Remove(sock)
			return fmt.Errorf("mpv IPC socket did not appear: %w", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	run := &mpvRun{cmd: cmd, conn: conn, enc: json.NewEncoder(conn), exited: exited}
	p.run = run
	// Channels left over from a previous run can never be answered now.
	p.dropPending()
	go p.readLoop(run)
	go p.waitLoop(run, sock)
	p.logger.Info("mpv started", "socket", sock, "volume", p.volume, "muted", p.muted, "audioDevice", p.opts.AudioDevice)
	return nil
}

// waitLoop reaps mpv and cleans up the run when the process exits on its own
// or is killed by Close.
func (p *mpvPlayer) waitLoop(run *mpvRun, sock string) {
	_ = run.cmd.Wait()
	_ = run.conn.Close()
	_ = os.Remove(sock)
	p.mu.Lock()
	if p.run == run {
		p.run = nil
		p.dropPending()
	}
	p.mu.Unlock()
	close(run.exited)
}

// dropPending closes and forgets every waiting command. Waking a waiter with
// a closed channel tells it that mpv exited.
func (p *mpvPlayer) dropPending() {
	p.rmu.Lock()
	for id, ch := range p.pending {
		close(ch)
		delete(p.pending, id)
	}
	if p.playWait != nil {
		close(p.playWait)
		p.playWait = nil
	}
	p.rmu.Unlock()
}

// readLoop dispatches mpv's JSON replies to the waiting command and forwards
// end-file events to OnEnd. A stream that fails to open (404, unsupported
// codec, network gone) ends with reason "error"; a finite file ends with
// "eof". Our own "stop" and "quit" reasons are ignored, as are "redirect"
// (mpv following an ICY redirect is still the same play).
func (p *mpvPlayer) readLoop(run *mpvRun) {
	defer p.dropPending()
	sc := bufio.NewScanner(run.conn)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var msg mpvReply
		if err := json.Unmarshal(sc.Bytes(), &msg); err != nil {
			continue
		}
		if msg.Event != "" {
			p.rmu.Lock()
			waiting := p.playWait != nil
			if waiting {
				select {
				case p.playWait <- msg:
				default:
				}
			}
			p.rmu.Unlock()
			if msg.Event == "end-file" && (msg.Reason == "eof" || msg.Reason == "error") && !waiting {
				if cb := p.opts.OnEnd; cb != nil {
					go cb()
				}
			}
			continue
		}
		if msg.RequestID == 0 {
			continue
		}
		// Deliver while holding rmu so a concurrent dropPending cannot close
		// the channel under the send. The channel has room for one reply, so
		// the send never blocks.
		p.rmu.Lock()
		ch := p.pending[msg.RequestID]
		delete(p.pending, msg.RequestID)
		if ch != nil {
			select {
			case ch <- msg:
			default:
			}
		}
		p.rmu.Unlock()
	}
}

// commandLocked sends one IPC command and waits for its reply. Caller holds
// p.mu.
func (p *mpvPlayer) commandLocked(args ...any) (mpvReply, error) {
	run := p.run
	if run == nil {
		return mpvReply{}, errors.New("mpv is not running")
	}
	ch := make(chan mpvReply, 1)
	p.rmu.Lock()
	p.nextID++
	id := p.nextID
	p.pending[id] = ch
	p.rmu.Unlock()
	req := map[string]any{"command": args, "request_id": id}
	if err := run.enc.Encode(req); err != nil {
		deletePending(p, id)
		return mpvReply{}, fmt.Errorf("mpv IPC write: %w", err)
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return mpvReply{}, errors.New("mpv exited")
		}
		if r.Error != "" && r.Error != "success" {
			return r, fmt.Errorf("mpv: %s", r.Error)
		}
		return r, nil
	case <-time.After(3 * time.Second):
		deletePending(p, id)
		return mpvReply{}, errors.New("mpv did not answer")
	}
}

func deletePending(p *mpvPlayer, id int) {
	p.rmu.Lock()
	delete(p.pending, id)
	p.rmu.Unlock()
}

// mpvLoadTimeout bounds how long Play waits for mpv to report that the stream
// started and loaded. A slow internet station can need a few seconds.
const mpvLoadTimeout = 15 * time.Second

func (p *mpvPlayer) Play(ctx context.Context, url string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ensureLocked(); err != nil {
		return err
	}
	events := make(chan mpvReply, 64)
	p.rmu.Lock()
	p.playWait = events
	p.rmu.Unlock()
	defer func() {
		p.rmu.Lock()
		if p.playWait == events {
			p.playWait = nil
		}
		p.rmu.Unlock()
	}()
	// loadfile is asynchronous in mpv: the reply only means mpv accepted the
	// command. Wait for start-file and file-loaded before reporting success,
	// or for an end-file error when the URL cannot be opened.
	if _, err := p.commandLocked("loadfile", url, "replace"); err != nil {
		return err
	}
	if _, err := p.commandLocked("set_property", "pause", false); err != nil {
		return err
	}
	timer := time.NewTimer(mpvLoadTimeout)
	defer timer.Stop()
	started, loaded := false, false
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return errors.New("mpv exited while opening the stream")
			}
			switch ev.Event {
			case "start-file":
				started = true
			case "file-loaded":
				loaded = true
			case "end-file":
				switch ev.Reason {
				case "error":
					if ev.FileError != "" {
						return fmt.Errorf("mpv could not open the stream: %s", ev.FileError)
					}
					return errors.New("mpv could not open the stream")
				default:
					// stop/quit/eof/redirect can be the old track ending as
					// loadfile replaces it; keep waiting for the new file.
				}
			}
			if started && loaded {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("mpv did not load the stream within %s", mpvLoadTimeout)
		}
	}
}

func (p *mpvPlayer) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil {
		return nil
	}
	_, err := p.commandLocked("stop")
	return err
}

func (p *mpvPlayer) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil {
		return nil
	}
	_, err := p.commandLocked("set_property", "pause", true)
	return err
}

func (p *mpvPlayer) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil {
		return errors.New("mpv is not running")
	}
	_, err := p.commandLocked("set_property", "pause", false)
	return err
}

func (p *mpvPlayer) SetVolume(percent int) error {
	percent = clampVolume(percent)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.volume = percent
	if p.run == nil {
		return nil
	}
	_, err := p.commandLocked("set_property", "volume", percent)
	return err
}

func (p *mpvPlayer) SetMuted(muted bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.muted = muted
	if p.run == nil {
		return nil
	}
	_, err := p.commandLocked("set_property", "mute", muted)
	return err
}

func (p *mpvPlayer) Position() (time.Duration, time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil {
		return 0, 0, false
	}
	r, err := p.commandLocked("get_property", "time-pos")
	if err != nil {
		return 0, 0, false
	}
	var pos *float64
	if jerr := json.Unmarshal(r.Data, &pos); jerr != nil || pos == nil || *pos < 0 {
		return 0, 0, false
	}
	var dur time.Duration
	if r2, derr := p.commandLocked("get_property", "duration"); derr == nil {
		var d *float64
		if jerr := json.Unmarshal(r2.Data, &d); jerr == nil && d != nil && *d > 0 {
			dur = time.Duration(*d * float64(time.Second))
		}
	}
	return time.Duration(*pos * float64(time.Second)), dur, true
}

// Close asks mpv to quit, kills it when it does not exit promptly, and waits
// for the reaper so no child process is left behind on shutdown.
func (p *mpvPlayer) Close() error {
	p.mu.Lock()
	p.closed = true
	run := p.run
	p.mu.Unlock()
	if run == nil {
		return nil
	}
	_, _ = run.conn.Write([]byte("{\"command\":[\"quit\"]}\n"))
	select {
	case <-run.exited:
	case <-time.After(700 * time.Millisecond):
		if run.cmd.Process != nil {
			_ = run.cmd.Process.Kill()
		}
		<-run.exited
	}
	return nil
}
