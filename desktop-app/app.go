// STR Desktop App: finds all sticks on the LAN via mDNS, lists them
// and controls them via REST API. Wails app, backend is Go, frontend HTML/JS.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"sync"
	"time"

	"streborn-app/agentbin"

	"github.com/JRpersonal/streborn/dlna"
	"github.com/JRpersonal/streborn/stationicon"
	"github.com/JRpersonal/streborn/sticksetup"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/JRpersonal/streborn/anonymise"
)

// App is the central state struct.
type App struct {
	ctx       context.Context
	logger    *slog.Logger
	lastCrash crashState // whether the last session crashed (crashdetect.go)
	logFile   *os.File   // kept so ExportDiagnosticLogs can Sync before reading
	// logSink holds the session's log lines until startup claims str.log
	// (logfile.go, sessionLog). nil for strctl and tests.
	logSink    *sessionLog
	httpClient *http.Client

	// groupWakes records the speakers WakeBox brought out of standby, read by
	// FormZone (app_groupwake.go).
	groupWakes groupWakeLog

	// probeSTRFn/portOpenFn are the network probes RefreshKnownBoxes feeds
	// into classifyKnownBox (probeSTR and portOpen when nil). Injectable so
	// tests can assert the live/offline eviction contract without sockets:
	// the pre-98883aa regression (an offline box merged back into the cache
	// every cycle, so it never expired) was invisible to tests exactly
	// because these calls were hard-wired.
	probeSTRFn func(ctx context.Context, host string) (BoxInfo, bool)
	portOpenFn func(host string, port int, timeoutMs int) bool
	// probeStockFn is the /info read of a speaker that waits for its firmware
	// update (probeStock when nil).
	probeStockFn func(ctx context.Context, host string) (BoxInfo, bool)

	// The look at another speaker's list (peer_catchup.go).
	peerCatchupMu   sync.Mutex
	peerCatchupAt   time.Time
	peerCatchupTurn int

	// Install progress: the current network-install phase and start time, read by
	// the shared waitForSSHOpen/waitForAgent heartbeat loops so they emit
	// phase-labeled, elapsed-stamped install:progress events through the long
	// silent stretches (the 3-5 min :17000 unlock, the up-to-240s agent wait).
	// installMargeHits, when non-nil, returns the factory-reset bootstrap's
	// marge-callback count so the UI can flag a firewall block (0 callbacks) instead
	// of dying silently. Single-flight in practice (the frontend
	// networkInstallRunning guard serialises installs).
	installPhase     string
	installStart     time.Time
	installMargeHits func() int64
	// installWaitUntil is, PER SPEAKER, when a failed unlock's extra wait ends at
	// the latest (recoverFailedUnlock), for the progress line. Absent outside that
	// wait. A sync.Map keyed by host, not one value per app: two speakers whose
	// recovery runs at once each have their own deadline, and the heartbeat for
	// one must not read or count down the other's (M3). The watch goroutine and
	// the heartbeat read it while recoverFailedUnlock writes it.
	installWaitUntil sync.Map // host -> time.Time
	// installUnplugHint is set per speaker while STR is asking the owner to pull
	// its power, because it ignored "sys reboot" (confirmRestart, H1). The
	// progress line shows the unplug message for that speaker only.
	installUnplugHint sync.Map // host -> bool
	// unlockSeams replaces the unlock's ports, shell and waits in tests
	// (unlockwatch.go). Nil in the app.
	unlockSeams *unlockSeams
	// progressSink, when set, receives every install:progress payload before it
	// goes to the window. Nil in the app: strctl, which has no window, hears the
	// request to unplug a speaker here (strctl.go), and tests assert what the UI
	// would show.
	progressSink func(InstallProgress)
	// installSawSetup records that the agent wait observed the SPEAKER'S OWN
	// out-of-box setup phase at least once while it ran (#873). It is App
	// state for the same reason installPhase is: the wait sets it, and both
	// the heartbeat and the verdict at the end of the wait read it without
	// every call site having to carry it. A speaker that flapped through setup
	// during the wait and is silent at the end is still a speaker in setup,
	// and that is the only moment at which anything can know it.
	installSawSetup bool

	// lateWatch tracks the install late-watchers (installwait.go) so they can
	// be stopped and joined. At runtime they end with the app context; tests
	// call stopLateWatchers in their cleanup so no watcher outlives the test
	// (#1547).
	lateWatch lateWatchers

	// instSeams and instPolicy replace the install's production wiring and
	// waits (install_seams.go). Nil in the app; only tests set them, before
	// the code under test runs.
	instSeams  *installSeams
	instPolicy *installPolicy

	// portCache maps a box host to the agent port last seen answering it.
	// BCO boxes (Portable/taigan, ST20-spotty) expose the agent only on
	// the redirected :17008, classic boxes answer :8888 directly, and mDNS
	// announces :8888 either way, so a box record can carry the wrong
	// port. boxDo tries the cached/known port, falls back to the other on
	// any transport failure, and caches whichever connects. This is
	// self-healing: if the box froze and the app got pinned to a port that
	// no longer answers (observed: a freeze made :17008 time out, discovery
	// fell back to the announced :8888 and never retried :17008), the next
	// call simply fails over and re-pins to the working port.
	portMu    sync.Mutex
	portCache map[string]int
	// portAt is when each portCache entry last answered. The PC-side
	// verdicts (pcnetwork.go) read it: a speaker that answered this app a
	// minute ago proves the path from this PC into the home network works,
	// so a VPN kill switch or a missing macOS permission cannot be why a
	// different speaker is silent.
	portAt map[string]time.Time

	// uninstalling holds the hosts whose STR removal is in progress or done in
	// this app session (host -> struct{}). The post-update Spotify engine
	// delivery consults it: an update that deferred the engine (NAND tight)
	// finishes that delivery minutes later, and when the user has started
	// removing STR from the speaker in the meantime, the app pushed 16 MB of
	// engine onto a speaker it was about to wipe and told the user "Spotify
	// engine installed" mid-uninstall (bundle of 2026-09-06: uninstall started
	// 14:33:43, engine delivered 14:33:53, STR removed 14:34:06).
	uninstalling sync.Map

	// restartRequested holds, per host, when that speaker last accepted a
	// restart request (host -> time.Time), so a failed connection right after
	// it reads as "still restarting" instead of firewall advice
	// (app_restarting.go, #1768).
	restartRequested sync.Map

	// firewall caches the Windows Firewall check (firewall.go): it runs once
	// at start-up and again only when the UI asks for it.
	firewall firewallState

	// osHint is the "your system was updated and no speaker answers" hint
	// (osupdatehint.go): worked out once per start, cleared once a speaker
	// answers again.
	osHint osUpdateHintState

	// speakerCheck rate-limits CheckSpeaker (speakercheck.go): one probe set
	// per speaker at a time, and a result reused for a few seconds so a
	// double click does not probe the speaker twice.
	speakerCheck speakerCheckGate

	// libraryServers caches the result of the most recent
	// ListMediaServers call so subsequent BrowseLibrary calls can
	// resolve a UDN to a Server without a fresh SSDP sweep on every
	// folder click. Cleared and rebuilt on ListMediaServers.
	libraryMu      sync.Mutex
	libraryServers map[string]dlna.Server
	// usbNotices are the music sticks the last Library scan found in a speaker
	// but could not offer (library_usb.go). Guarded by libraryMu.
	usbNotices []LibraryUSBNotice

	// userLocale is the active UI language (BCP-47, e.g. "de"/"en")
	// reported by the frontend via SetAppLocale. Server-side
	// provisioning paths that set the box display language (the
	// Setup-AP push) map it to a Bose sysLanguage so we never force a
	// hardcoded language on the user. Guarded because Wails dispatches
	// method calls from arbitrary goroutines.
	localeMu   sync.RWMutex
	userLocale string

	// discCache keeps recently-discovered boxes so a single missed mDNS
	// or TCP cycle does not make a box flicker out of the list and back.
	// mDNS multicast drops, a box mid-reboot, or marginal Wi-Fi (all
	// observed live on a spotty ST20, #90) otherwise cause the box
	// to vanish and radio/presets to fail with "Failed to fetch" until
	// the next cycle re-finds it. See mergeDiscoveryCache.
	discMu    sync.Mutex
	discCache map[string]discEntry
	// libraryAskTurn counts the Library scans that asked the speakers for
	// music servers (speakersToAsk). Guarded by discMu.
	libraryAskTurn int
	// knownSpeakersWritten fingerprints the last-persisted known-speakers
	// set, so unchanged discovery cycles do not send it to the speakers again;
	// knownSpeakersSaved fingerprints the whole file, so they skip the write.
	knownSpeakersMu sync.Mutex
	// renameKnownSpeakersFn replaces os.Rename in tests; nil otherwise.
	renameKnownSpeakersFn func(from, to string) error
	knownSpeakersWritten  string
	knownSpeakersSaved    string
	// remembered is known-speakers.json as the app found it at its start, until
	// a search tells which of its speakers are missing
	// (discovery_remembered.go). Guarded by discMu.
	remembered       []knownSpeaker
	rememberedLoaded bool
	// firstSearch is closed once the first speaker search of this run has
	// ended, and nil before one began. Guarded by discMu.
	firstSearch chan struct{}

	// otaPinned maps a speaker IP to the time STR last initiated an agent OTA
	// on it. During the post-OTA reboot the agent is down while the box's stock
	// Bose port still answers, so discovery would briefly reclassify the box as
	// stock and offer a USB reinstall (#108). Because STR itself triggered the
	// update, it KNOWS that IP runs STR: while the pin is fresh, discovery forces
	// the box to stay classified as STR regardless of what the half-booted box
	// reports. Guarded by discMu (same lock as discCache, always held together).
	otaPinned map[string]time.Time
	// otaPinnedID is the deviceID of the speaker each otaPinned address was
	// pinned for, when discovery knew it. It lets the pin step aside when
	// that speaker turns up at a new address, or another speaker answers at
	// the pinned one, instead of holding a record for a speaker that is gone
	// from it (field case 2026-10-26).
	otaPinnedID map[string]string

	// otaVerify remembers, per speaker IP, which agent port the last update
	// went through and whether its verify window ended without a verdict, so
	// the post-OTA version poll asks the right port first and a discovery
	// sighting can correct an "unreachable" journal line later. See
	// otaverify.go. Its own lock: it is touched from the update flow, the
	// version poll and the discovery cycle, none of which should wait on the
	// others.
	otaVerifyMu sync.Mutex
	otaVerify   map[string]otaVerifyMemo

	// strKnown remembers every box we have positively confirmed as running STR,
	// keyed by its stable Bose deviceID (not its IP). The IP-keyed discCache and
	// otaPinned above cannot protect a box across a DHCP change: a runtime Wi-Fi
	// change, and especially a 2.4<->5 GHz band switch, can move the speaker to a
	// new lease, so it reappears under a brand-new discovery key with no STR
	// history. On a LAN where mDNS is dead (many Fritz!Box setups announce
	// nothing for _streborn._tcp; observed live 2026-07-05 with instancesFromMDNS=0
	// every cycle) the /24 sweep then sees only the box's stock :8090 before its
	// agent is reachable again, and Settings tells the user to reinstall a speaker
	// that never lost STR. deviceID survives the IP change, so a stock sighting of
	// a device we recently knew as STR is relabelled STR. Guarded by discMu.
	strKnown map[string]discEntry

	// stockPinned maps a speaker IP to the time this app removed STR from it
	// (UninstallSTR). It is the mirror image of otaPinned: the app KNOWS the box
	// is back on its stock Bose firmware, so for stockPinGrace any discovery
	// source that still calls the box STR without a live agent probe behind it
	// (a stale mDNS record cached by the OS, the sticky cache's own STR
	// promotion of a stock sighting) is corrected to stock. Only an agent that
	// actually answers (a reinstall) lifts the pin early. Guarded by discMu.
	stockPinned map[string]time.Time

	// resetTombstones maps the address of a speaker this app just reset to
	// factory settings (TrueFactoryReset) to when, and to the speaker's ids.
	// For resetTombstoneTTL discovery ignores that speaker while it goes down
	// into setup mode (see discovery_tombstone.go). Guarded by discMu.
	resetTombstones map[string]resetTombstone

	// wifiReads is the last Wi-Fi reading (/networkInfo, and /netStats on a
	// coprocessor speaker) per speaker address, so the speaker list's Wi-Fi
	// symbol asks each speaker at most every wifiReadMaxAge (wifisignal.go).
	// wifiFetchFn replaces the HTTP read of one :8090 path in tests. Guarded
	// by wifiMu.
	wifiMu      sync.Mutex
	wifiReads   map[string]wifiReading
	wifiFetchFn func(ctx context.Context, host, path string) ([]byte, error)

	// logoCache memoises resolved station-logo URLs (ResolveStationLogo)
	// so the same station is validated against DuckDuckGo at most once per
	// app run. Value "" means "no real logo, draw a monogram".
	logoMu    sync.Mutex
	logoCache map[string]string
	// lanArtMiss holds, per ResolveStationLogo key, until when a media-server
	// cover that failed to load is answered "" without asking the server
	// again (lanArtMissTTL). Guarded by logoMu.
	lanArtMiss map[string]time.Time
	// logoSoft holds, per ResolveStationLogo key, an answer reached while one
	// of the lookups got no reply at all (timeout, network down). It is kept
	// only until logoSoftTTL, then the logo is looked up again (#1898).
	// Guarded by logoMu.
	logoSoft map[string]softLogo
	// logoUnconfirmed records the station logos whose failed check was logged
	// already (noteUnconfirmedLogo), so each is logged once per run. Guarded
	// by logoMu.
	logoUnconfirmed map[string]bool
	// homeIcons caches, per station homepage host, the large icon the page
	// declares (stationicon, homepageIcon). Created on first use, guarded by
	// logoMu; homeIconFind replaces the lookup in tests.
	homeIcons    *stationicon.Cache
	homeIconFind stationicon.FindFunc

	// lanArtLog remembers which media-server covers already logged their
	// failure, so a broken cover is explained once, not on every redraw.
	lanArtLog lanArtLogged

	// uploadTaps lets the fleet update's gate watch a speaker's upload
	// progress, so the next push can start the moment this one's bytes are on
	// the wire (otaorchestrate.go). Fed by transferProgress.report.
	uploadTaps progressTaps
}

// NewApp creates a new App instance.
func NewApp() *App {
	// Log level: INFO by default; set STR_DEBUG=1 in the environment (dev/support
	// sessions) to get DEBUG detail without shipping verbose logs in releases.
	logLevel := slog.LevelInfo
	if os.Getenv("STR_DEBUG") != "" {
		logLevel = slog.LevelDebug
	}
	logger, logSink := newFileLogger(logLevel)
	return &App{
		logger:         logger,
		logSink:        logSink,
		httpClient:     &http.Client{Timeout: 6 * time.Second},
		libraryServers: map[string]dlna.Server{},
	}
}

// appCtx returns the Wails runtime context, or context.Background() before
// startup has set it. A bound App method can run before startup (Wails dispatches
// from arbitrary goroutines), and context.WithTimeout panics on a nil parent, so
// every timeout/request that parents on a.ctx must go through here.
func (a *App) appCtx() context.Context {
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// Only the process that won the single-instance lock gets here, so only it
	// rotates the logs and opens str.log; a second launch the lock turned away
	// exits inside wails.Run without touching them (#2694).
	a.claimSessionLog()
	// Clear any leftover "<exe>.old" from a previous self-update (#71),
	// and the installers the update cache no longer needs.
	a.cleanupOldBinary()
	a.pruneStagedUpdates(appVersion)
	// Neither the downloaded portable exe nor winget makes a Start menu entry;
	// every Windows copy gets one here, once (see startmenu.go). Off the
	// startup path: it runs a hidden PowerShell.
	go a.ensureStartMenuShortcut()
	// Whether Windows Firewall blocks this app (firewall.go), once, off the
	// startup path: it walks the whole rule list. The UI reads the cached result.
	go a.CheckFirewall(false)
	// Whether the system was updated since the last start (osupdatehint.go),
	// read before the first discovery can change the known speaker list.
	go a.GetOSUpdateHint()
	// The salt behind every pseudonym in an exported bundle. Generated once for
	// this installation and kept beside the app's own state, never inside a
	// bundle: without it the DEV# and MAC# tokens were a 24-bit sweep away from
	// the real addresses, and a list of common room names recovered 14% of the
	// speaker names in a 72-bundle corpus (#971). A failure here leaves the old
	// unsalted behaviour rather than breaking an export, so it is logged and
	// carried on from.
	if dir, err := os.UserConfigDir(); err == nil {
		if serr := anonymise.LoadOrCreateSalt(filepath.Join(dir, "ST Reborn")); serr != nil {
			a.logger.Warn("could not establish the bundle anonymisation salt", "err", serr)
		}
	}
	// The account name of this machine, so it can be struck from a bundle
	// wherever it sits rather than only inside a /Users/ or /home/ path. Six of
	// those 72 bundles carried a first name in a stick or library path on
	// another drive, where no pattern had anything to anchor on. The exporting
	// machine does not have to guess at its own owner, and short or generic
	// names are ignored inside SetLocalNames.
	var names []string
	if u, uerr := user.Current(); uerr == nil {
		names = append(names, u.Username)
		if u.Name != "" {
			names = append(names, u.Name)
		}
	}
	if home, herr := os.UserHomeDir(); herr == nil {
		names = append(names, home)
	}
	anonymise.SetLocalNames(names...)
	// Route the dlna package's logs through our file logger so the
	// per-interface SSDP M-SEARCH summary lines land in str.log next
	// to the STR discovery cycles. Without this, a media server scan
	// that returns zero results is indistinguishable from "no servers
	// on the LAN" in the diagnostic bundle.
	dlna.Logger = a.logger.With("comp", "dlna")
	// Passive SSDP NOTIFY listener, running for the whole app lifetime.
	// A media server on THIS PC (e.g. Windows Media Player sharing)
	// announces itself via multicast NOTIFY but does not answer
	// same-host M-SEARCH (on Windows, unicast to the shared :1900 is
	// swallowed by the SSDP Discovery service), so without this the
	// Library tab never finds it (#341). DiscoverServers merges what
	// the listener has heard into every scan.
	dlna.StartAnnounceListener(ctx)
	// A media server coming back clears the red mark its keys got while it
	// was off (#1890, mediaserveralive.go).
	watchMediaServerAlives(ctx)
	// Same for sticksetup, so USB-stick discovery timing (a slow search
	// while Windows finishes mounting a freshly inserted stick) is visible
	// in the diagnostic bundle instead of an unexplained UI hang.
	sticksetup.Logger = a.logger.With("comp", "sticksetup")
	// And for the SSH client cache, so its one-time slow-handshake WARN (a
	// router that drops the sshd's reverse-DNS queries taxes every new
	// connection) lands in the diagnostic bundle next to the install steps
	// it explains.
	boxSSHClients.setLogger(a.logger.With("comp", "boxssh"))
	// Every upload to a speaker records how fast it went (uploadrate.go).
	rateSink := a.recordUploadRate
	uploadRateSink.Store(&rateSink)
	// Verbose startup line so users always see SOMETHING in the
	// log when they hit "Save diagnostic logs", even on a session
	// where they did not poke any features that emit further logs.
	// Where the app runs from, and whether it can replace itself there. A Mac
	// that keeps asking its owner to drag the app into Applications does so for
	// one of four reasons, and until now none of them was written down
	// anywhere: the answer was computed, used, and thrown away, so a thread
	// about it ran on guesses for three days (#916).
	selfPath, selfReason, selfOK := SelfUpdateState()
	a.logger.Info("Desktop App started",
		"version", appVersion,
		"build", appBuild,
		"logFile", LogFilePath(),
		"appPath", selfPath,
		"selfUpdate", selfOK,
		"selfUpdateReason", selfReason,
		"exeUUID", executableUUID(),
		"wingetManaged", wingetManagedFlag(),
		"agentbinAvailable", agentbin.Available())
	go a.healWingetRecord()
	a.fitWindowToScreen()
}

// claimSessionLog makes this process the owner of str.log: rotate the kept
// sessions and write the lines logged so far. A no-op without a session log
// (strctl, tests) and on a second call.
func (a *App) claimSessionLog() {
	if a.logSink == nil {
		return
	}
	// First, while str.log is still the last session's (crashdetect.go).
	a.checkLastCrash()
	if f := a.logSink.claim(); f != nil {
		a.logFile = f
	}
}

// fitWindowToScreen keeps the title bar reachable.
//
// The configured window size is in device-independent pixels, and a scaled
// display has far fewer of them than its resolution suggests: 1920x1080 at
// 150% leaves 1280x720, minus the taskbar. A window taller than that, centred
// by the platform, ends up with its top edge above the screen, and then it
// cannot be dragged, moved or maximised, because the bar you would grab is
// off-screen (live 2026-08-15, caused by raising the default height to 820).
//
// So the window is measured against the screen it is on and, when it does not
// fit, shrunk to fit and pinned to the top edge. Pinning to the top rather
// than centring is deliberate: losing a strip at the bottom costs content,
// losing the strip at the top costs control of the window.
//
// Entirely best-effort. A screen the runtime cannot report leaves the window
// exactly as the platform placed it.
func (a *App) fitWindowToScreen() {
	defer func() {
		if r := recover(); r != nil {
			a.logger.Warn("could not fit the window to the screen", "panic", r)
		}
	}()
	screens, err := runtime.ScreenGetAll(a.ctx)
	if err != nil || len(screens) == 0 {
		return
	}
	screen := screens[0]
	for _, s := range screens {
		if s.IsCurrent {
			screen = s
			break
		}
	}
	// Size is the screen in LOGICAL pixels, which is the same space the window
	// is measured in. The older Width and Height fields are physical pixels on
	// Windows, so on a scaled display they described a screen larger than the
	// one the window lives on and the shrink below almost never triggered.
	// Falling back to them keeps this working if Size ever comes back empty.
	screenW, screenH := screen.Size.Width, screen.Size.Height
	if screenW <= 0 || screenH <= 0 {
		screenW, screenH = screen.Width, screen.Height //nolint:staticcheck // documented fallback
	}
	if screenW <= 0 || screenH <= 0 {
		return
	}
	w, h := runtime.WindowGetSize(a.ctx)
	// Leave room for the taskbar and the window frame. ScreenGetAll reports the
	// full screen rather than the work area, so this is deliberately generous;
	// the pinning below is what keeps the title bar reachable.
	const chrome = 80
	newW, newH := fitWindowSize(w, h, screenW, screenH, chrome)
	path := windowStatePath()
	if saved := loadWindowState(path); maximiseOnce(saved, w, h, screenW, screenH, chrome) {
		// After the shrink below, so that un-maximising returns to a size that fits.
		defer func() {
			runtime.WindowMaximise(a.ctx)
			saved.Maximised, saved.AutoMaximised = true, true
			if err := saveWindowState(path, saved); err != nil {
				a.logger.Warn("could not remember the window size", "err", err)
			}
			a.logger.Info("small screen: the window opens maximised", "screenW", screenW, "screenH", screenH)
		}()
	}
	if newW == w && newH == h {
		// The window already fits. Leave it exactly where the platform put it.
		//
		// It used to be repositioned unconditionally, and that is what made the
		// app unusable on a second monitor (#681: "window flickers when opening,
		// immediately disappears"). The two runtime calls are NOT in the same
		// coordinate space on Windows. WindowGetPosition returns
		// GetWindowRect().Left, an absolute virtual-desktop coordinate, while
		// WindowSetPosition ends in winc's ControlBase.SetPos, which does
		// SetWindowPos(..., workRect.Left+x, ...) and therefore treats x as an
		// offset INTO the current monitor's work area. Reading absolute and
		// writing relative adds the monitor origin a second time: a window
		// centred on a screen at +1920 reads x=2260 and is re-placed at 4180,
		// past the end of the desktop. With one screen workRect.Left is 0 and
		// the bug is invisible, which is why it survived several releases.
		//
		// Wails creates the window with CW_USEDEFAULT and then centres it, so
		// which monitor it lands on varies per launch. That is the reporter's
		// "sometimes it works".
		return
	}
	runtime.WindowSetSize(a.ctx, newW, newH)
	// The window did not fit, so it may well be hanging off the bottom with its
	// title bar out of reach, which is the whole reason this function exists.
	// (0, 0) is the one position that is correct in BOTH spaces: on Windows it
	// resolves to the current monitor's work-area top-left, and on macOS and
	// Linux WindowSetPosition passes straight through to the platform setter.
	// Never feed a value read back from WindowGetPosition into it.
	runtime.WindowSetPosition(a.ctx, 0, 0)
	a.logger.Info("window shrunk to fit the screen and pinned to the work-area corner",
		"screenW", screenW, "screenH", screenH,
		"fromW", w, "fromH", h, "toW", newW, "toH", newH)
}

// fitWindowSize is the pure half of fitWindowToScreen: how large may the window
// be on a screen of this size. chrome is the room left for the taskbar and the
// window frame, deliberately generous because ScreenGetAll reports the full
// screen rather than the work area.
//
// Separated out so the "it already fits, do not touch it" case has a test. That
// case is load-bearing: repositioning a window that fitted is what pushed it off
// a second monitor entirely (#681).
func fitWindowSize(w, h, screenW, screenH, chrome int) (int, int) {
	maxH := screenH - chrome
	maxW := screenW
	newW, newH := w, h
	if newH > maxH {
		newH = maxH
	}
	if newW > maxW {
		newW = maxW
	}
	return newW, newH
}

// LogClientError records an error the frontend caught (a global
// window onerror or an unhandledrejection) into str.log. Frontend
// JavaScript crashes do not otherwise reach the file logger, so
// without this a startup "flashes up and quits" leaves no trace to
// diagnose. Best-effort, never throws back into JS.
func (a *App) LogClientError(msg string) {
	if a.logger != nil {
		a.logger.Error("frontend error", "detail", msg)
	}
}

// setInstallWaitUntil marks when host's failed-unlock recovery will stop
// waiting, so the progress line can count down. clearInstallWaitUntil ends it.
// Keyed by host so a second speaker's recovery never overwrites this one's (M3).
func (a *App) setInstallWaitUntil(host string, t time.Time) { a.installWaitUntil.Store(host, t) }
func (a *App) clearInstallWaitUntil(host string)            { a.installWaitUntil.Delete(host) }

// installWaitUntilAbs is the absolute deadline host's recovery is waiting to,
// if one runs. Read once by awaitShell so its cap is fixed, not recomputed (M2).
func (a *App) installWaitUntilAbs(host string) (time.Time, bool) {
	v, ok := a.installWaitUntil.Load(host)
	if !ok {
		return time.Time{}, false
	}
	return v.(time.Time), true
}

// setUnplugHint marks (or clears) that host's unlock is waiting for the owner
// to pull its power after it ignored the restart. Per host, so only that
// speaker's progress line asks for it.
func (a *App) setUnplugHint(host string, on bool) {
	if on {
		a.installUnplugHint.Store(host, true)
		return
	}
	a.installUnplugHint.Delete(host)
}

// unplugHintActive reports whether host's unlock is asking for a power pull.
func (a *App) unplugHintActive(host string) bool {
	_, ok := a.installUnplugHint.Load(host)
	return ok
}

// installWaitRemaining is how long host's recovery still has, or 0 when none
// runs (or it is already over).
func (a *App) installWaitRemaining(host string) time.Duration {
	until, ok := a.installWaitUntilAbs(host)
	if !ok {
		return 0
	}
	if d := time.Until(until); d > 0 {
		return d
	}
	return 0
}
