package main

// The window opens at the size it had when it was last closed (#2287). Users
// who like it narrow used to drag it back to the minimum after every start and
// every update, because each launch opened at the default 1240 x 740.
//
// Only the SIZE and the maximised state are kept, never the position. On
// Windows the runtime reads a position in virtual-desktop coordinates and
// writes it relative to the current monitor, so a position fed back in lands
// the window off the desktop on a second screen (#681, see fitWindowToScreen).
// The platform centres the window as before; fitWindowToScreen still shrinks
// it when a remembered size is larger than the screen it opens on.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	wailsrt "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	defaultWindowW = 1240
	defaultWindowH = 740
	minWindowW     = 1000
	// minWindowH lets the window shrink to the speaker list, the six keys
	// and the player (discussion #2513: a short window docked at the top of
	// the screen as a daily remote). Measured in the UI 2.0 frame at the
	// normal text size and the narrowest window: the second row of keys ends
	// 344 px below the tab row, the player is 76 px. The tab row is 49 px
	// where its labels fit one line (Windows, macOS, English), and 97 px
	// where they wrap at 1000 px (Linux fonts, longer labels), so a 536 px
	// page shows both rows of keys whole either way, and leaves the main
	// pane 200 px under three stacked notices (banners capped at 30vh). The
	// minimum counts the window's frame (Windows and macOS set the frame's
	// size, wails SetMinSize), so 32 px of title bar come on top. Everything
	// below the keys stays reachable: the main pane and the sidebar's
	// speaker list scroll on their own above the player (shell2.css). It
	// used to be 600.
	minWindowH = 568
	// maxWindowSide guards against a damaged file asking for an absurd window.
	maxWindowSide = 10000
)

// savedWindow is what window.json holds.
type savedWindow struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximised bool `json:"maximised,omitempty"`
}

// windowStatePath is window.json next to the webview profile, or "" when
// the platform has no config directory.
func windowStatePath() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		return ""
	}
	return filepath.Join(base, "ST Reborn", "window.json")
}

// loadWindowState returns the size to open with: the remembered one when the
// file holds a usable size, the defaults otherwise.
func loadWindowState(path string) savedWindow {
	def := savedWindow{Width: defaultWindowW, Height: defaultWindowH}
	if path == "" {
		return def
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	var s savedWindow
	if json.Unmarshal(b, &s) != nil {
		return def
	}
	return s.sane()
}

// sane clamps a remembered size into what the window accepts. A size that
// cannot be a real window (zero, negative, absurd) falls back to the default.
func (s savedWindow) sane() savedWindow {
	if s.Width <= 0 || s.Height <= 0 || s.Width > maxWindowSide || s.Height > maxWindowSide {
		return savedWindow{Width: defaultWindowW, Height: defaultWindowH, Maximised: s.Maximised}
	}
	s.Width = max(s.Width, minWindowW)
	s.Height = max(s.Height, minWindowH)
	return s
}

// saveWindowState writes the size best-effort; a failure only means the next
// start opens at the default size.
func saveWindowState(path string, s savedWindow) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(s.sane())
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// rememberWindow records the window's current size while the window still
// exists, i.e. from beforeClose and before an update relaunch. A maximised
// window keeps the size it had before, so un-maximising after the next start
// returns to it.
func (a *App) rememberWindow(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil && a.logger != nil {
			a.logger.Warn("could not read the window size to remember it", "panic", r)
		}
	}()
	if ctx == nil {
		return
	}
	path := windowStatePath()
	prev := loadWindowState(path)
	if wailsrt.WindowIsMinimised(ctx) {
		return // a minimised window reports no useful size
	}
	s := savedWindow{Width: prev.Width, Height: prev.Height}
	if wailsrt.WindowIsMaximised(ctx) {
		s.Maximised = true
	} else {
		s.Width, s.Height = wailsrt.WindowGetSize(ctx)
	}
	if err := saveWindowState(path, s); err != nil && a.logger != nil {
		a.logger.Warn("could not remember the window size", "err", err)
	}
}
