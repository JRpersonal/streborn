//go:build !strctl

package main

import (
	"embed"
	"net"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// webviewDataDir returns a stable, version-independent folder for the WebView2
// user-data profile on Windows. Without it WebView2 derives the profile from the
// running executable, and because STR shipped versioned executables up to
// v1.0.1 (STR-Windows-vX.Y.Z.exe; since then STR-Windows.exe, and a second
// download is still a different path) every new file got a fresh profile, wiping ALL
// webview localStorage: radio favorites (str.favStations), the selected UI
// language, the last selected speaker, the radio search-country filter, the
// cached box list, and the setup region. Pinning the profile next to the
// existing durable app state (UserConfigDir/ST Reborn, where app-state.json
// already lives) keeps that state across updates. Returns "" on error so Wails
// falls back to its default path.
func webviewDataDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		return ""
	}
	dir := filepath.Join(base, "ST Reborn", "webview")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	return dir
}

// The embed below requires frontend/dist to exist at build time.
// An empty frontend/dist/.gitkeep is tracked so a fresh clone can
// run `go build` even without `wails build` first; the real Vite
// output replaces it during the desktop-app build pipeline.
//
//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// Last-resort crash trace. A panic that escapes wails.Run (or
	// happens during app construction) would otherwise vanish in a
	// production build with no console. Record it to str.log, then
	// re-panic so the OS still files its own crash report
	// (e.g. macOS DiagnosticReports).
	defer func() {
		if r := recover(); r != nil {
			logCrash("main", r)
			panic(r)
		}
	}()

	// Started through UAC as the elevated firewall step (firewall.go): do that
	// one job and exit, before any window or single-instance lock exists.
	if handled, code := firewallHelperMain(os.Args[1:]); handled {
		os.Exit(code)
	}

	// Force Go's pure-Go DNS resolver instead of the cgo one. On macOS the
	// default cgo resolver (getaddrinfo) crashed the app a few seconds after
	// launch when the startup update check resolved st-reborn.de, the app's
	// only external host (reported: crash gone with the update check
	// disabled, and it leaves no Go panic trace because a cgo SIGSEGV is not
	// recoverable). The pure-Go resolver avoids that native code path. It
	// resolves public names like st-reborn.de fine on all three platforms.
	net.DefaultResolver.PreferGo = true

	win := loadWindowState(windowStatePath())
	winStart := options.Normal
	if win.Maximised {
		winStart = options.Maximised
	}

	// Create an instance of the app structure
	app := NewApp()

	// Create application with options
	err := wails.Run(&options.App{
		Title: "ST Reborn " + appVersion,
		// The window opens wide enough for the donate rail, and cannot be
		// dragged narrower than it needs.
		//
		// The rail is an overlay pinned to the left edge and appears from
		// 1200 CSS px, which the layout needs for a 720 px column plus the
		// 160 px rail and its margins. The window used to open at 1100, i.e.
		// below its own threshold, so a fresh install never showed the rail at
		// all and users only met it after widening the window by hand
		// (discussion #597).
		// The minimums stay well below the opening size. A minimum is a trap
		// on a scaled display, where 1920x1080 at 150% leaves 1280x720 device
		// independent pixels: a window that cannot be made smaller than the
		// screen cannot be moved back onto it either. fitWindowToScreen in
		// app.go is the second half of this, and pins the top edge.
		// The size is the one the window had when it was last closed
		// (windowsize.go, #2287), 1240 x 740 on a first start.
		Width:            win.Width,
		Height:           win.Height,
		MinWidth:         minWindowW,
		MinHeight:        minWindowH,
		WindowStartState: winStart,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 27, G: 38, B: 54, A: 1},
		// Without this, production builds suppress the webview's context menu
		// entirely (wails gates it on debug || this option), so right-click
		// paste/copy in text fields was dead for users (Hermann, Win11,
		// 2026-08-26; reproduced locally). With it, the wails runtime still
		// limits the menu to editable fields and selected text, which is the
		// behaviour we want: no browser menu on the app chrome.
		EnableDefaultContextMenu: true,
		// Pin the WebView2 profile to a stable path so localStorage (favorites,
		// language, last speaker, search country, cached boxes, setup region)
		// survives updates instead of resetting with every versioned executable.
		Windows: &windows.Options{
			WebviewUserDataPath: webviewDataDir(),
		},
		OnStartup: app.startup,
		// Refuse to close while an update is running. A binary only reaches a
		// speaker while this flow is on screen (standing rule, 2026-07-29: no
		// background delivery, ever), so closing the window mid-update is the one
		// way to leave a speaker half-finished, and it used to happen silently.
		// The user can still close, they are just told what it costs first.
		OnBeforeClose: app.beforeClose,
		// Single-instance guard. Two running app instances would each poll
		// the speaker, doubling (or worse) the request rate the Bose
		// firmware app already struggles with. The UniqueId is a FIXED
		// string with no version or build stamp in it on purpose: the lock
		// is an OS-level named mutex (Windows) / lock file (mac, Linux)
		// keyed on this id, so it must collide even when the two instances
		// are different builds (e.g. an old copy still open while the user
		// launches a freshly updated one). When a second instance starts it
		// exits immediately and hands its launch over to the first, which
		// just raises and focuses its existing window.
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "de.st-reborn.desktop.singleinstance",
			OnSecondInstanceLaunch: func(data options.SecondInstanceData) {
				if app.ctx == nil {
					return
				}
				// The launch that was turned away leaves nothing in the log files
				// itself (sessionLog in logfile.go), so it is noted here.
				app.logger.Info("another launch was handed to this window")
				// If the user double-clicked a freshly downloaded NEWER build while
				// this older one is running, hand off to it (quit + start the new
				// one) instead of just raising this old window, which would leave
				// them stuck on the old version (#71 follow-up). Only triggers for a
				// different file whose filename version is strictly newer.
				if app.tryHandOffTo(resolveSecondInstanceExe(data.Args, data.WorkingDirectory)) {
					return
				}
				runtime.WindowUnminimise(app.ctx)
				runtime.Show(app.ctx)
				// Brief always-on-top pulse to force the window to the
				// foreground across platforms, then release it so it does
				// not stay pinned above everything else.
				runtime.WindowSetAlwaysOnTop(app.ctx, true)
				runtime.WindowSetAlwaysOnTop(app.ctx, false)
			},
		},
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}
