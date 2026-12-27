// Command streborn-pi runs a Raspberry Pi as an STR speaker of its own
// (discussion #1670): it announces itself on the LAN like an STR speaker,
// answers the slice of the agent API the ST Reborn app uses, and plays
// internet radio and direct stream URLs through the Pi's audio output (HDMI,
// the headphone jack wired to a speaker's AUX input, a USB sound card, ...).
//
// It is a standalone daemon, not the SoundTouch stick agent: nothing here
// touches /etc/hosts, sshd, the NAND or Bose firmware. See docs/PI-SPEAKER.md.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/JRpersonal/streborn/discovery"
	"github.com/JRpersonal/streborn/internal/pispeaker"
	"github.com/JRpersonal/streborn/internal/webui"
)

// Set by the Makefile (-ldflags "-X main.version=... -X main.buildStamp=...").
var (
	version    = "1.0.0"
	buildStamp = "dev"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "streborn-pi:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		name        = flag.String("name", "", "speaker name shown in the app (default: the Pi's hostname)")
		dataDir     = flag.String("data-dir", defaultDataDir(), "directory for settings.json, presets.json and recent.json")
		listen      = flag.String("listen", ":8888", "address for the ST Reborn agent API")
		boxListen   = flag.String("box-listen", ":8090", "address for the emulated Bose /info API (empty to disable)")
		mdns        = flag.Bool("mdns", true, "announce the speaker on the LAN with mDNS")
		playerKind  = flag.String("player", "auto", "audio player: auto, mpv, ffplay or none (no sound)")
		audioDevice = flag.String("audio-device", "", "mpv audio output device (for example alsa/hdmi or alsa/headphones); empty = system default")
		model       = flag.String("model", "Raspberry Pi", "speaker model shown in the app")
		region      = flag.String("region", "", "ISO country code for radio search (for example DE); empty = unset")
		deviceID    = flag.String("device-id", "", "device ID, 12 hex characters (default: derived from the first network adapter MAC)")
		logLevel    = flag.String("log-level", "info", "log level: debug, info, warn, error")
		showVersion = flag.Bool("version", false, "print the version and exit")
	)
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	logger := newLogger(*logLevel)

	// The player's OnEnd callback needs the speaker, and the speaker needs
	// the player: wire the callback through a variable that is set before
	// any stream can start.
	var sp *pispeaker.Speaker
	onEnd := func() {
		if sp != nil {
			sp.PlayerEnded()
		}
	}
	player, playerDesc, err := makePlayer(*playerKind, *audioDevice, logger, onEnd)
	if err != nil {
		return err
	}
	id := strings.ToUpper(strings.TrimSpace(*deviceID))
	if id == "" {
		id = deriveDeviceID()
	}
	nm := strings.TrimSpace(*name)
	if nm == "" {
		if h, herr := os.Hostname(); herr == nil && h != "" {
			nm = h
		}
	}
	sp, err = pispeaker.New(pispeaker.Config{
		Logger:   logger,
		DataDir:  *dataDir,
		Name:     nm,
		Model:    *model,
		DeviceID: id,
		Region:   *region,
		Version:  version,
		Build:    buildStamp,
		Player:   player,
	})
	if err != nil {
		return err
	}
	defer func() { _ = sp.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// mDNS announcement is best-effort: the app can always reach the speaker
	// by IP, and WatchAddresses registers again once a LAN address appears
	// (a Pi that boots before its Wi-Fi lease).
	if *mdns {
		ann, aerr := discovery.Announce(logger.With("comp", "discovery"), discovery.Config{
			Port:         listenPort(*listen),
			DeviceID:     sp.DeviceID(),
			BoxDeviceID:  sp.DeviceID(),
			FriendlyName: sp.Name(),
			Model:        sp.Model(),
			PiSpeaker:    true,
			Version:      version,
			Build:        buildStamp,
		})
		if aerr != nil {
			logger.Warn("mDNS announce failed; the app can still connect to this Pi by IP", "err", aerr)
		} else {
			defer ann.Close()
			sp.SetOnRename(func(n string) {
				if uerr := ann.UpdateFriendlyName(n); uerr != nil {
					logger.Warn("mDNS rename failed", "err", uerr)
				}
			})
			go ann.WatchAddresses(ctx, 15*time.Second, nil)
		}
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", *listen, err)
	}
	srv := &http.Server{Handler: webui.GuardHandler(logger, sp.Handler()), ReadHeaderTimeout: 5 * time.Second}
	errCh := make(chan error, 2)
	go func() {
		if serr := srv.Serve(ln); serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			errCh <- fmt.Errorf("agent API: %w", serr)
		}
	}()

	var boxSrv *http.Server
	if strings.TrimSpace(*boxListen) != "" {
		bln, berr := net.Listen("tcp", *boxListen)
		if berr != nil {
			_ = srv.Close()
			return fmt.Errorf("listen %s: %w", *boxListen, berr)
		}
		boxSrv = &http.Server{Handler: webui.GuardHandler(logger, sp.BoxHandler()), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if serr := boxSrv.Serve(bln); serr != nil && !errors.Is(serr, http.ErrServerClosed) {
				errCh <- fmt.Errorf("box info API: %w", serr)
			}
		}()
	}

	logger.Info("streborn-pi is running",
		"name", sp.Name(),
		"deviceID", sp.DeviceID(),
		"api", *listen,
		"boxInfo", *boxListen,
		"dataDir", *dataDir,
		"player", playerDesc,
		"version", version,
		"build", buildStamp,
	)

	var runErr error
	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case runErr = <-errCh:
		stop()
	}
	shCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shCtx)
	if boxSrv != nil {
		_ = boxSrv.Shutdown(shCtx)
	}
	return runErr
}

func newLogger(level string) *slog.Logger {
	lvl := slog.LevelInfo
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
}

// makePlayer resolves -player into a Player. "auto" prefers mpv (JSON IPC:
// pause, volume and position without restarting the stream) and falls back
// to ffplay. "none" is the silent dry-run player.
func makePlayer(kind, audioDevice string, logger *slog.Logger, onEnd func()) (pispeaker.Player, string, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	newMPV := func(bin string) (pispeaker.Player, string, error) {
		pl, err := pispeaker.NewMPVPlayer(pispeaker.MPVOptions{
			Binary:      bin,
			AudioDevice: audioDevice,
			OnEnd:       onEnd,
			Logger:      logger.With("comp", "mpv"),
		})
		if err != nil {
			return nil, "", err
		}
		guard, err := pispeaker.NewGuardedPlayer(pl, logger.With("comp", "stream-proxy"))
		if err != nil {
			_ = pl.Close()
			return nil, "", err
		}
		return guard, "mpv (" + bin + ")", nil
	}
	newFFplay := func(bin string) (pispeaker.Player, string, error) {
		pl, err := pispeaker.NewFFplayPlayer(pispeaker.FFplayOptions{
			Binary: bin,
			OnEnd:  onEnd,
			Logger: logger.With("comp", "ffplay"),
		})
		if err != nil {
			return nil, "", err
		}
		guard, err := pispeaker.NewGuardedPlayer(pl, logger.With("comp", "stream-proxy"))
		if err != nil {
			_ = pl.Close()
			return nil, "", err
		}
		return guard, "ffplay (" + bin + ")", nil
	}
	switch kind {
	case "", "auto":
		if bin, err := exec.LookPath("mpv"); err == nil {
			return newMPV(bin)
		}
		if bin, err := exec.LookPath("ffplay"); err == nil {
			return newFFplay(bin)
		}
		return nil, "", errors.New("no audio player found: install mpv (sudo apt install mpv) or ffmpeg for ffplay, or pass -player none for a dry run")
	case "mpv":
		bin, err := exec.LookPath("mpv")
		if err != nil {
			return nil, "", errors.New("mpv not found in PATH (install it with: sudo apt install mpv)")
		}
		return newMPV(bin)
	case "ffplay":
		bin, err := exec.LookPath("ffplay")
		if err != nil {
			return nil, "", errors.New("ffplay not found in PATH (install it with: sudo apt install ffmpeg)")
		}
		return newFFplay(bin)
	case "none":
		return pispeaker.NewSilentPlayer(logger.With("comp", "player")), "none (no audio output)", nil
	default:
		return nil, "", fmt.Errorf("unknown -player %q (use auto, mpv, ffplay or none)", kind)
	}
}

// deriveDeviceID builds the speaker's identity from the first network adapter
// that has a MAC address, as 12 uppercase hex characters (the same shape the
// Bose firmware's deviceID has). Falls back to a random locally administered
// address when no adapter has one.
func deriveDeviceID() string {
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, in := range ifaces {
			if in.Flags&net.FlagLoopback != 0 || len(in.HardwareAddr) != 6 {
				continue
			}
			if in.Flags&net.FlagUp == 0 {
				continue
			}
			return strings.ToUpper(hex.EncodeToString(in.HardwareAddr))
		}
		for _, in := range ifaces {
			if in.Flags&net.FlagLoopback == 0 && len(in.HardwareAddr) == 6 {
				return strings.ToUpper(hex.EncodeToString(in.HardwareAddr))
			}
		}
	}
	return pispeaker.RandomDeviceID()
}

// defaultDataDir follows the XDG base directory convention on Linux
// (~/.config/streborn-pi) and works on other systems for dry runs.
func defaultDataDir() string {
	if d, err := os.UserConfigDir(); err == nil && d != "" {
		return filepath.Join(d, "streborn-pi")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".streborn-pi")
	}
	return "streborn-pi-data"
}

// listenPort extracts the TCP port from a listen address like ":8888" or
// "192.168.1.20:8888" for the mDNS record.
func listenPort(addr string) int {
	_, ps, err := net.SplitHostPort(addr)
	if err == nil {
		if n, nerr := strconv.Atoi(ps); nerr == nil && n > 0 {
			return n
		}
	}
	return 8888
}
