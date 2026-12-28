package main

// This file was split out of app.go (wave-1 move-only refactor):
// app version/info and the app update check.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"streborn-app/agentbin"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/versioncmp"
)

// AppVersion returns the semver version of the running app.
func (a *App) AppVersion() string { return appVersion }

// AppInfo returns app metadata (version, build, author, URLs) for
// the About dialog, footer and auto-update check.
//
// UpdateManifestURL points to a small JSON file of the form
//
//	{"version":"1.1.0","build":"2026-06-01-0900","downloadUrl":"https://.../app-windows-amd64.exe","notes":"..."}
//
// On startup the app checks whether the remote version is greater than its
// own and then shows an update banner. Empty = auto-update off.
type AppInfo struct {
	Version           string `json:"version"`
	Build             string `json:"build"`
	Author            string `json:"author"`
	GitHubURL         string `json:"githubUrl"`
	WebsiteURL        string `json:"websiteUrl"`
	DonateSlogan      string `json:"donateSlogan"`
	UpdateManifestURL string `json:"updateManifestUrl"`
	// AgentSha256 is the hex SHA256 of the ARM agent this build carries. It is
	// what decides whether a speaker is current, because it is the only answer
	// that cannot drift: the speaker reports the same hash for the binary it
	// runs (agentBinarySha256).
	//
	// The version and build stamp alone were not enough, and v0.9.88 is why.
	// The release workflow took its build stamp inside a three-leg matrix, so
	// the app was stamped 2026-09-26-2023 while the agent it embeds and pushes
	// carried 2026-09-26-2022, one minute apart, same commit. Every speaker on
	// earth then looked permanently out of date to its own app, and a retry ran
	// the full wait and ended in "the update did not take effect", which was
	// false. The stamp is fixed at the source too, but a clock should not have
	// been the authority in the first place.
	AgentSha256 string `json:"agentSha256"`
	// InstalledViaWinget is true for a copy winget installed. Its update asks
	// winget first (UpdateViaWinget) and falls back to the in-app download and
	// swap whenever winget does not offer the version. See winget.go.
	InstalledViaWinget bool `json:"installedViaWinget"`
	// LinuxPackage is "deb" or "rpm" for a Linux copy a package installed, empty
	// otherwise. Such a copy hands its update to the system's package
	// installer, and the banner says so (see linuxpkg.go).
	LinuxPackage string `json:"linuxPackage"`
	// No agent-binary size here on purpose. It used to be exported so the
	// frontend could run its own pre-OTA storage check, and that check compared
	// the RAW size against the box's free figure and told a user his update
	// needed 13.9 MB when the real, compression-credited need was about 10.7 MB
	// (2026-08-22). The verdict now comes from BoxStoragePreflight, which goes
	// through the same nandNeedCompressed gate as the push itself; handing the
	// raw size back to the UI again would only invite that second, wrong
	// implementation to grow back.
}

// Versions are set via -ldflags X in the build; defaults are for
// development only.
var (
	appVersion = "1.0.0"
	appBuild   = "dev"
)

func (a *App) AppInfo() AppInfo {
	_, viaWinget := wingetManagedExe()
	return AppInfo{
		InstalledViaWinget: viaWinget,
		LinuxPackage:       linuxPackage(),
		Version:            appVersion,
		Build:              appBuild,
		AgentSha256:        embeddedAgentSha256(),
		Author:             "Jens Roggenfelder (JRpersonal)",
		GitHubURL:          "https://github.com/JRpersonal/streborn",
		WebsiteURL:         "https://st-reborn.de",
		// There is no DonateURL here. The donation links live in the frontend,
		// in donate.js DONATE_URLS, because the UI renders three branded
		// buttons rather than one link and each needs its own provider. A
		// DonateURL field sat here for months, always empty, under a comment
		// promising it would be "populated once the PayPal link on the website
		// is live". PayPal has been live in the app the whole time and nothing
		// ever read the field, so the only thing it did was send readers
		// looking for a link that was already three files away.
		// DonateSlogan is left empty so the frontend renders the
		// locale-aware fallback from the i18n bundle. Hardcoding
		// German here would shadow the bundle for every locale.
		DonateSlogan: "",
		// Update endpoint on the website (separate repo). CheckAppUpdate
		// appends the running client's context (?v=&b=&os=&arch=&lang=) so
		// the server can pick the right OS download and localized notes,
		// then returns a small JSON manifest. See CheckAppUpdate for the
		// request/response contract.
		UpdateManifestURL: "https://st-reborn.de/api/update-check.php",
	}
}

// Version ordering (the update check below, the OTA downgrade guard, the
// update intent) goes through versioncmp.Less: the one rule shared with the
// speaker's self-update, documented there.

// CheckAppUpdate fetches the UpdateManifestURL and returns the manifest
// when the remote version is strictly newer than the running one.
//
// Request: GET UpdateManifestURL with the running client's context as
// query parameters (all non-identifying, no device/network data):
//
//	v     running app version    e.g. v0.6.5
//	b     build stamp            e.g. 2026-06-01-1150
//	os    runtime GOOS           windows | darwin | linux
//	arch  runtime GOARCH         amd64 | arm64
//	lang  active UI locale       e.g. de | en | uk (omitted if unset)
//
// Response: a small JSON object with string fields. version is required;
// downloadUrl and notes are optional. The server may either always return
// the latest release (the client filters with versionLess below) or only
// respond with a body when v is older. Example:
//
//	{"version":"v0.6.6","build":"...","downloadUrl":"https://st-reborn.de/download/windows","notes":"..."}
func (a *App) CheckAppUpdate() (result map[string]string, err error) {
	// A failed check must be visible in the log. Somebody on whose machine
	// this request always fails (firewall, AV proxy, DNS) otherwise presses
	// the manual check for weeks, sees nothing, and reads the silence as "no
	// update exists"; the exported log is the only place the real reason can
	// surface. Declared before the recover defer so it runs after it and
	// also logs a recovered panic.
	defer func() {
		if err != nil && a.logger != nil {
			a.logger.Warn("app update check failed", "err", err)
		}
	}()
	// The update check is best-effort and must never take the app down.
	// Any unforeseen panic (a malformed response that trips a code path,
	// a nil deref, etc.) is recovered here and reported as a plain error,
	// so an unreachable or garbage endpoint can only ever mean "no banner".
	defer func() {
		if r := recover(); r != nil {
			if a.logger != nil {
				a.logger.Warn("CheckAppUpdate recovered from panic", "panic", r)
			}
			result, err = nil, fmt.Errorf("update check failed")
		}
	}()
	// Kill switch to A/B test whether the startup update check is behind a
	// report (e.g. a macOS start crash). With STR_NO_UPDATE_CHECK set
	// the check is a no-op, so a user can run with it fully off and see if
	// the crash persists.
	if strings.TrimSpace(os.Getenv("STR_NO_UPDATE_CHECK")) != "" {
		return map[string]string{}, nil
	}
	info := a.AppInfo()
	ctx, cancel := context.WithTimeout(a.appCtx(), 6*time.Second)
	defer cancel()
	req, err := a.updateCheckRequest(ctx, nil)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return map[string]string{}, nil
	}
	// Use the pure-Go update client (embedded RootCAs + PreferGo), NOT the
	// shared httpClient. The shared one leaves TLS verification to the
	// platform, which on macOS runs through cgo (Security.framework) and
	// crashed an old Mac on this very call (#102). See updateHTTPClient.
	resp, err := updateHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest status %d", resp.StatusCode)
	}
	var m map[string]string
	// Read cap is generous on purpose: the server caps notes at 1500
	// *characters*, which in heavy multi-byte text (emoji/CJK) can be
	// several KB. 4 KB risked truncating the JSON mid-notes and failing
	// the decode (no banner); 16 KB leaves comfortable headroom.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&m); err != nil {
		return nil, err
	}
	rv := m["version"]
	// Only a release tag counts. Anything else is not something STR
	// published, and the version is later used to build download addresses.
	if rv != "" && !validReleaseVersion(rv) {
		if a.logger != nil {
			a.logger.Warn("app update check: ignoring a version that is not a release tag", "version", rv)
		}
		return map[string]string{}, nil
	}
	// Only surface the banner when the remote version is strictly newer
	// than the running one; equal or older (e.g. a dev build ahead of the
	// published tag) stays silent.
	if a.logger != nil {
		a.logger.Info("app update check done", "running", info.Version, "published", rv)
	}
	if rv == "" || !versioncmp.Less(info.Version, rv) {
		return map[string]string{}, nil
	}
	return m, nil
}

// updateCheckRequest builds a request to the update endpoint, with the same
// anonymous facts every time (version, build, OS, CPU, UI language) plus extra.
// nil without an error when no endpoint is configured.
func (a *App) updateCheckRequest(ctx context.Context, extra map[string]string) (*http.Request, error) {
	info := a.AppInfo()
	reqURL := info.UpdateManifestURL
	// Dev/staging override: point the update check at a different
	// manifest (a local mock or the staging endpoint) without
	// rebuilding the baked-in production URL. Empty/unset uses the
	// shipped URL, so this is inert in normal operation.
	if override := strings.TrimSpace(os.Getenv("STR_UPDATE_MANIFEST_URL")); override != "" {
		reqURL = override
	}
	if reqURL == "" {
		return nil, nil
	}
	if u, perr := url.Parse(reqURL); perr == nil {
		q := u.Query()
		q.Set("v", info.Version)
		q.Set("b", info.Build)
		q.Set("os", runtime.GOOS)
		q.Set("arch", runtime.GOARCH)
		if loc := a.appLocale(); loc != "" {
			q.Set("lang", loc)
		}
		for k, v := range extra {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
		reqURL = u.String()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	// Stable, identifiable agent string so the server can filter bots and
	// keep meaningful update-check stats.
	req.Header.Set("User-Agent", "STReborn-Desktop/"+info.Version+" ("+runtime.GOOS+"; "+runtime.GOARCH+")")
	return req, nil
}

// How an app update was fetched, as reportUpdateDownload names it.
const (
	updateViaApp    = "app"
	updateViaWinget = "winget"
)

// reportUpdateDownload tells the update endpoint that this app fetched version
// as an update. GitHub's download counter cannot tell an update from a first
// install, so this is what keeps the two apart in the statistics. It carries
// what the update check already sends plus the new version and the way it came,
// respects the same opt-out, and never holds up or fails the update: the
// caller starts it in the background and a lost report is a lost count.
func (a *App) reportUpdateDownload(version, via string) {
	defer func() {
		if r := recover(); r != nil && a.logger != nil {
			a.logger.Warn("update download report recovered from panic", "panic", r)
		}
	}()
	if strings.TrimSpace(os.Getenv("STR_NO_UPDATE_CHECK")) != "" {
		return
	}
	// Not appCtx: the app quits to install the update and would cancel this.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := a.updateCheckRequest(ctx, map[string]string{"ev": "update-download", "to": version, "via": via})
	if err != nil || req == nil {
		return
	}
	resp, err := updateHTTPClient().Do(req)
	if err != nil {
		if a.logger != nil {
			a.logger.Info("update download report not delivered", "err", err)
		}
		return
	}
	_ = resp.Body.Close()
}

// embeddedAgentSha256 is the hash of the ARM agent compiled into this build,
// computed once. An empty string on a dev build whose embed slot is the tracked
// stub, which is correct: nothing to compare against, so the caller falls back
// to the version and stamp.
var embeddedAgentShaOnce = sync.OnceValue(func() string {
	b := agentbin.Bytes()
	if len(b) == 0 {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
})

func embeddedAgentSha256() string { return embeddedAgentShaOnce() }
