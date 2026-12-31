// Diagnostic-log export. Bundles the desktop app log file plus
// per-known-box snapshots (Bose /info, STR /api/status, STR
// /api/agent/version, the live multiroom zone) into a single zip
// that the user can attach to a GitHub issue.
//
// All output is anonymized for public sharing by default:
//   - Real LAN IPs in the box list and inside the log are masked to
//     192.0.2.x (the same scheme tools/Diagnose-STR.ps1 uses).
//   - MAC addresses, device IDs, serial numbers, and friendly names
//     in box snapshots are replaced with the first 8 hex chars of
//     their SHA256.
//
// SSIDs and Wi-Fi passwords never leave the host: the export does
// not include /etc/wpa_supplicant.conf, presets.json, or any other
// stick-side state, and the desktop app's slog output is filtered
// for SSID hints before being copied into the zip.

package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/JRpersonal/streborn/anonymise"
	"github.com/JRpersonal/streborn/sticksetup"
)

// LogExportRequest is the JSON the frontend hands to the export
// method.
type LogExportRequest struct {
	// SavePath is the absolute path the resulting zip should be
	// written to. Picked by the user via the Wails SaveFile dialog.
	SavePath string `json:"savePath"`
	// BoxHosts is the list of box LAN IPs the desktop app currently
	// knows about. The exporter probes each for fresh JSON state.
	BoxHosts []string `json:"boxHosts"`
	// Anonymize masks IPs / hashes IDs / scrubs SSIDs from log
	// before writing. Default true for safe public sharing.
	Anonymize bool `json:"anonymize"`
}

// LogExportResult is the JSON the export method returns.
type LogExportResult struct {
	SavePath string `json:"savePath"`
	Bytes    int64  `json:"bytes"`
}

// ExportDiagnosticLogs collects the app log + per-box state and
// writes a zip to req.SavePath. Returns the path + size for the
// frontend to show in a "saved" toast.
func (a *App) ExportDiagnosticLogs(req LogExportRequest) (LogExportResult, error) {
	if req.SavePath == "" {
		return LogExportResult{}, fmt.Errorf("savePath is required")
	}

	// Capture every box snapshot up front so the README and manifest can
	// name each box's model and agent version in the first lines of the
	// bundle. Reporters rename their uploads by hand to carry exactly this
	// (issue #435: "st20--0.9.18--str-diagnostic-...zip") because neither
	// the filename nor the README said which box, which STR version, when.
	hosts := append([]string{}, req.BoxHosts...)
	sort.Strings(hosts) // stable ordering so subsequent runs diff cleanly
	snaps := make([]boxSnapshot, len(hosts))
	entries := make([]boxIndexEntry, len(hosts))
	var boxSummary strings.Builder
	for i, host := range hosts {
		snap := captureBoxSnapshot(host)
		entry := boxIndexEntry{Index: i, Host: host}
		if !snap.ReachableSSH && !snap.Reachable8090 && !snap.Reachable8888 && !snap.Reachable8091 {
			entry.Offline = true
			// WARN, not Info: an offline box means this bundle carries no
			// on-box evidence for it, which support must see immediately.
			a.logger.Warn("log export: box unreachable on every port, its snapshot carries no on-box data",
				"host", entry.Host, "boxIndex", i)
		}
		if m, ok := snap.STRAgentVer["model"].(string); ok {
			entry.Model = strings.TrimSpace(m)
		}
		if v, ok := snap.STRAgentVer["version"].(string); ok {
			entry.AgentVersion = strings.TrimSpace(v)
		}
		if req.Anonymize {
			entry.Host = maskIP(host)
			snap = anonymizeSnapshot(snap)
		}
		snaps[i] = snap
		entries[i] = entry
		switch {
		case entry.Offline:
			fmt.Fprintf(&boxSummary, "  box-%d  %-15s  unreachable at export time\n", i, entry.Host)
		case entry.AgentVersion == "":
			fmt.Fprintf(&boxSummary, "  box-%d  %-15s  no STR agent detected\n", i, entry.Host)
		default:
			fmt.Fprintf(&boxSummary, "  box-%d  %-15s  %s  STR %s\n", i, entry.Host, entry.Model, entry.AgentVersion)
		}
	}

	f, err := os.Create(req.SavePath)
	if err != nil {
		return LogExportResult{}, fmt.Errorf("create zip: %w", err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)

	// 1. README so the human opening the zip understands what is in it.
	readme := fmt.Sprintf(`STR Reborn diagnostic bundle
============================
Created:     %s
OS:          %s/%s
App version: %s
Anonymized:  %v
Boxes asked: %d
%s
Contents:
  README.txt            this file
  app.log               desktop app log, THIS session (rolling, up to 2 MB)
  app.prev*.log         the previous sessions, newest first. The one that
                        matters is often not the most recent: noticing a
                        problem usually means restarting the app first.
  box-<n>.json          per-box snapshot (Bose /info + /sources + STR /api/status + /api/agent/version + /api/box/zone)
                        plus the agent's debugState: its own log, the NAND and stick listings, and
                        two copies out of the speaker firmware's RAM-only syslog ring:
                          box_syslog_events  classified firmware events (playback failure reasons,
                                             standby/wake, power, Wi-Fi signal, marge complaints, overload)
                          box_syslog_tail    the most recent firmware log lines, spam dropped
                        The agent hashes Wi-Fi names in both before they leave the speaker.
  stick-<n>/setup.log   FAT32 setup.log if an STR stick is plugged into this PC
  stick-<n>/_meta.json  drive metadata (path, label, free space)
  manifest.json         summary

Privacy:
  When Anonymized=true (default):
    LAN addresses      masked to 192.0.2.x
    MAC / device id    MAC#<hash> / DEV#<hash>
    speaker names      NAME#<hash>
    machine names      HOST#<hash>, for .local names, service instance
                       names and the host in a media server name; the
                       product stays (MinimServer[HOST#...]), and a
                       Windows Media Player account becomes ACCT#<hash>
    UPnP UUIDs         UUID#<hash>, whole, so two reports can still be
                       compared on them
    streaming accounts ACCT#<hash>, including mail addresses and a
                       Spotify account written anywhere in a log line
    account details    names, birthday, country and pictures of a music
                       service login replaced with ***
    Wi-Fi              network names and keys removed, not hashed
    this PC's account  replaced with <user>, in a path or anywhere else
  The hashes are salted with a value this installation keeps and never
  puts in a bundle, so the same speaker carries the same token across
  reports while nobody else can turn a token back into an address.
  Even so, please skim the files before attaching to a public issue.
`, time.Now().UTC().Format(time.RFC3339), runtime.GOOS, runtime.GOARCH, appVersion, req.Anonymize, len(req.BoxHosts), boxSummary.String())
	if err := writeZipEntry(zw, "README.txt", []byte(readme)); err != nil {
		return LogExportResult{}, err
	}

	// 2. App log (truncated + sanitized). Flush the live writer
	// first so anything slog buffered for this session lands on
	// disk before we read it back.
	if a.logFile != nil {
		_ = a.logFile.Sync()
	}
	logBytes, _ := os.ReadFile(LogFilePath())
	if req.Anonymize {
		logBytes = sanitizeLog(logBytes)
	}
	if err := writeZipEntry(zw, "app.log", logBytes); err != nil {
		return LogExportResult{}, err
	}

	// 2b. The kept previous sessions + the persistent OTA journal. app.log above
	// is only the CURRENT session, so an update failure exported later has lost
	// the attempt that caused it.
	//
	// All of them, not just the last one, because the act of noticing a problem
	// is usually a restart: somebody whose update looks stuck restarts the app,
	// which is reasonable and also what used to push the interesting run out of
	// the single slot that was kept. A reporter whose speakers lost their
	// Spotify engine across four re-pushes sent a bundle in which none of those
	// four runs survived (2026-09-27).
	//
	// Every speaker-update attempt with its outcome is in ota-history.log, which
	// is never rotated away. All best-effort, omitted when absent.
	for i, prevPath := range PreviousLogPaths() {
		prev, perr := os.ReadFile(prevPath)
		if perr != nil || len(prev) == 0 {
			continue
		}
		if req.Anonymize {
			prev = sanitizeLog(prev)
		}
		// The first one keeps its old name so anything that reads a bundle by
		// that name still finds it.
		name := "app.prev.log"
		if i > 0 {
			name = fmt.Sprintf("app.prev.%d.log", i+1)
		}
		_ = writeZipEntry(zw, name, prev)
	}
	if oj, oerr := os.ReadFile(otaJournalPath()); oerr == nil && len(oj) > 0 {
		if req.Anonymize {
			oj = sanitizeLog(oj)
		}
		_ = writeZipEntry(zw, "ota-history.log", oj)
	}

	// 3. Per-box snapshots (captured up front, before the README).
	manifest := struct {
		Timestamp string          `json:"timestamp"`
		OS        string          `json:"os"`
		Arch      string          `json:"arch"`
		Anonymize bool            `json:"anonymize"`
		Boxes     []boxIndexEntry `json:"boxes"`
	}{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Anonymize: req.Anonymize,
		Boxes:     entries,
	}
	for i := range snaps {
		b, _ := json.MarshalIndent(snaps[i], "", "  ")
		if err := writeZipEntry(zw, fmt.Sprintf("box-%d.json", i), b); err != nil {
			return LogExportResult{}, err
		}
	}
	// 4. Host-side stick pickup. When the user pulls the stick out of
	// the box and plugs it into the PC running the desktop app, the
	// stick's FAT32 setup.log holds the full multi-boot trace of the
	// run.sh state machine. That trace is the ONLY useful signal when
	// the box is currently unreachable (Setup-AP, dead WLAN, swapped
	// to a different network) and the SSH fallback in captureBoxSnapshot
	// returns nothing. Without this pickup we kept asking users to
	// open Explorer / Finder and attach files manually. Now they just
	// leave the stick plugged in and the diagnostic ZIP grabs it.
	//
	// We enumerate every removable drive, look for a marker file that
	// proves it is an STR stick (setup.log, version.txt, or run.sh),
	// then bundle each candidate as stick-<n>/<file>. SSID-scrub runs
	// over setup.log when anonymize=true since the credentials JSON
	// the wizard wrote can leak the password otherwise.
	stickIndex := 0
	if drives, derr := sticksetup.ListDrives(); derr == nil {
		for _, d := range drives {
			if !d.Removable || d.Path == "" {
				continue
			}
			markers := []string{"setup.log", "version.txt", "run.sh"}
			isStick := false
			for _, m := range markers {
				if _, err := os.Stat(filepath.Join(d.Path, m)); err == nil {
					isStick = true
					break
				}
			}
			if !isStick {
				continue
			}
			// 1 MB cap per file — setup.log can grow with cumulative boots
			// (a stick visiting many boxes can run into many MB). The tail
			// is what matters anyway; cap from the end via stat + offset.
			pull := []string{"setup.log", "version.txt", "wlan-mode", "boot.log"}
			for _, name := range pull {
				src := filepath.Join(d.Path, name)
				info, ierr := os.Stat(src)
				if ierr != nil {
					continue
				}
				body, rerr := readTail(src, info.Size(), 1024*1024)
				if rerr != nil {
					continue
				}
				if req.Anonymize && (name == "setup.log" || name == "boot.log") {
					body = sanitizeLog(body)
				}
				zipName := fmt.Sprintf("stick-%d/%s", stickIndex, name)
				if werr := writeZipEntry(zw, zipName, body); werr != nil {
					return LogExportResult{}, werr
				}
			}
			// Drive metadata for the manifest so the receiver knows
			// which physical stick the files came from.
			mbBytes, _ := json.MarshalIndent(stickMeta(d, req.Anonymize), "", "  ")
			if err := writeZipEntry(zw, fmt.Sprintf("stick-%d/_meta.json", stickIndex), mbBytes); err != nil {
				return LogExportResult{}, err
			}
			stickIndex++
		}
	} else {
		a.logger.Warn("log export: ListDrives failed, no host-side stick pickup", "err", derr)
	}

	mb, _ := json.MarshalIndent(manifest, "", "  ")
	if err := writeZipEntry(zw, "manifest.json", mb); err != nil {
		return LogExportResult{}, err
	}
	if err := zw.Close(); err != nil {
		return LogExportResult{}, err
	}

	size, err := closeZipFile(f, req.SavePath)
	if err != nil {
		a.logger.Warn("log export: the zip could not be completed", "path", req.SavePath, "err", err)
		return LogExportResult{}, err
	}
	a.logger.Info("log export written", "path", req.SavePath, "bytes", size, "boxes", len(hosts), "sticksFromHost", stickIndex)
	return LogExportResult{SavePath: req.SavePath, Bytes: size}, nil
}

// zipOutFile is the part of *os.File closeZipFile needs.
type zipOutFile interface {
	Stat() (os.FileInfo, error)
	Close() error
}

// closeZipFile closes the finished bundle and returns its size. The close is
// where a full disk or a vanished network share finally reports that the last
// bytes never landed: dropped, the export claimed success for a zip that does
// not open. A size that cannot be read from the open file is read from the
// path instead.
func closeZipFile(f zipOutFile, path string) (int64, error) {
	st, statErr := f.Stat()
	if err := f.Close(); err != nil {
		return 0, fmt.Errorf("write zip: %w", err)
	}
	if statErr != nil {
		if st, statErr = os.Stat(path); statErr != nil {
			return 0, fmt.Errorf("the zip was written but cannot be read back: %w", statErr)
		}
	}
	return st.Size(), nil
}

// stickMeta is the stick-<n>/_meta.json of one drive. Anonymised, it names
// neither the volume label nor the mount path, which on Linux and macOS
// contains that label and on Linux the account name too
// (/media/<account>/<label>, /Volumes/<label>).
func stickMeta(d sticksetup.Drive, anonymize bool) map[string]any {
	drivePath, driveLabel := d.Path, d.Label
	if anonymize {
		drivePath, driveLabel = anonymizeDrivePath(d.Path), ""
	}
	return map[string]any{
		"drivePath":  drivePath,
		"driveLabel": driveLabel,
		"filesystem": d.Filesystem,
		"totalBytes": d.TotalBytes,
		"freeBytes":  d.FreeBytes,
	}
}

// drivePathRemoved stands where the personal part of a mount path was.
const drivePathRemoved = "<removed>"

// windowsDriveRootRegex matches a bare drive letter root ("E:", "E:\", "E:/").
var windowsDriveRootRegex = regexp.MustCompile(`^[A-Za-z]:[\\/]?$`)

// isMountParent reports whether el is one of the folders removable media are
// mounted under. They say how the stick was mounted and nothing about its
// owner, so they stay.
func isMountParent(el string) bool {
	switch el {
	case "media", "mnt", "run", "Volumes":
		return true
	}
	return false
}

// anonymizeDrivePath keeps what a mount path says about HOW the stick is
// mounted and drops the rest: a Windows drive letter stays whole, a Unix path
// keeps its leading mount folders ("/media", "/run/media", "/Volumes") and
// loses everything from the first other element on. The last element is the
// mount point itself and never stays, whatever it is called. A plain string
// function, not filepath, so a bundle is scrubbed the same on every platform.
func anonymizeDrivePath(p string) string {
	if p == "" || windowsDriveRootRegex.MatchString(p) {
		return p
	}
	if !strings.HasPrefix(p, "/") {
		return drivePathRemoved
	}
	els := strings.Split(strings.Trim(p, "/"), "/")
	kept := ""
	for _, el := range els[:len(els)-1] {
		if !isMountParent(el) {
			break
		}
		kept += "/" + el
	}
	return kept + "/" + drivePathRemoved
}

// readTail returns the last cap bytes of the file at path. When the
// file is smaller than cap, returns the whole file. Used so a stick
// that has visited many boxes does not blow the zip up with
// historical boot traces nobody is going to read.
func readTail(path string, size, cap int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if size > cap {
		if _, err := f.Seek(size-cap, 0); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(f)
}

// sshFallbackLogCap bounds each SSH-pulled box log to its last
// sshFallbackLogCap bytes. The on-box `tail -c` already trims most files, but
// this client-side cap is the durable guard: it keeps the bundle sane even if a
// field is added without a `tail -c` limit or a BusyBox `tail` ignores -c. We
// keep the TAIL because the most recent lines (listener bring-up, the failure
// itself) matter most. 64 KB is 8x the HTTP /api/debug/state per-file cap
// (internal/webui handleDebugState, maxRead = 8*1024): the SSH path exists for
// the "agent never bound 8888" case where a little more early-boot history
// helps, but 64 KB is two orders of magnitude under the previous 5 MB that
// ballooned one bundle to 609 KB.
const sshFallbackLogCap = 64 * 1024

// tailString returns the last cap bytes of s, prefixed with a truncation
// marker, matching the HTTP path's readTail closure.
func tailString(s string, cap int) string {
	if len(s) <= cap {
		return s
	}
	return "...(truncated to last " + strconv.Itoa(cap) + " bytes)\n" + s[len(s)-cap:]
}

type boxIndexEntry struct {
	Index int    `json:"index"`
	Host  string `json:"host"`
	// Offline marks a snapshot captured while the box answered on NO port at
	// all: its box-<n>.json is empty of on-box data. Without the marker such a
	// bundle silently looked complete - a reporter exported four bundles of a
	// flapping box and every one carried zero on-box evidence.
	Offline bool `json:"offline,omitempty"`
	// Model / AgentVersion are copied out of /api/agent/version so the
	// manifest (and the README box list built from the same entries)
	// identifies each box without opening its box-<n>.json. Model and
	// version are not personal identifiers, so they survive anonymize.
	Model        string `json:"model,omitempty"`
	AgentVersion string `json:"agentVersion,omitempty"`
}

type boxSnapshot struct {
	Host     string `json:"host"`
	BoseInfo string `json:"boseInfoXml"`
	// BoseSources is the firmware's own /sources list: every input and service
	// slot the box has, with the source name, the account, the READY/UNAVAILABLE
	// status and the isLocal flag. It is the only record of what a box can
	// actually switch to, and its absence has already cost us a diagnosis: a
	// CineMate 130 owner reported that the "offer every input" feature still
	// showed him Bluetooth alone (discussion #577), and his bundle could not say
	// why, because nothing in it described his inputs. What a soundbar reports
	// for its HDMI sockets is exactly the evidence the filter in
	// internal/webui/assets/index.html (isPhysicalInput) was written without.
	//
	// It also settles source questions in general: /sources status is a
	// connection indicator, not a capability, so seeing the real list stops us
	// reading UNAVAILABLE as "this box cannot do that".
	BoseSources string `json:"boseSourcesXml,omitempty"`
	// BoxSnapshot is the agent's write-once capture of the box as it was BEFORE
	// STR took over its cloud endpoints: the presets and sources it had, and
	// which of those are account-linked services STR cannot serve itself.
	//
	// It answers the one question BoseSources cannot. A box with no Deezer
	// entry in /sources looks identical whether it never had one or whether the
	// account takeover dropped it, and only the snapshot says which. That
	// distinction is what a reporter's mail asks every time, and no bundle has
	// ever carried it, which is why the Deezer path is still unverified: a
	// Deezer preset points straight at api.deezer.com with no Bose host in it,
	// so the speaker plays it from a token it holds itself, and whether STR can
	// hand that back depends entirely on what was captured before the takeover.
	// A snapshot that lists the service also means the re-advertise file was
	// seeded from it, since the capture does both in one step.
	//
	// It names linked accounts, so it goes through the same anonymisation as
	// /sources.
	BoxSnapshot string         `json:"strBoxSnapshotJson,omitempty"`
	STRStatus   string         `json:"strStatusJson"`
	STRAgentVer map[string]any `json:"strAgentVersion"`
	// STRZone is the box's live multiroom zone (GET /api/box/zone via the
	// agent), best-effort and empty when the agent is down or predates the
	// zone API. Group bugs (#70) were previously undiagnosable from a bundle
	// because nothing recorded who was master/member at export time.
	STRZone string `json:"strZoneJson,omitempty"`
	// WifiNetworks is every Wi-Fi network the speaker has stored, as tags
	// hashed with THIS machine's salt. The agent's own wlan_configured tags
	// use each speaker's salt, so they tell one speaker's networks apart but
	// cannot say whether two speakers share a network; these can. Never a
	// name, whether or not the bundle is anonymised.
	WifiNetworks  []bundleWiFi `json:"wifiNetworks,omitempty"`
	ReachableSSH  bool         `json:"reachableSSH"`
	Reachable8090 bool         `json:"reachable8090"`
	Reachable8888 bool         `json:"reachable8888"`
	// Reachable8091 is the box's UPnP/DLNA media-renderer port, served by a
	// separate firmware process from the Bose REST API (:8090) and the STR
	// agent. A box that answers here but nowhere else is ON the network with a
	// WEDGED control stack (the Portable "renderer up, control crashed" state),
	// not off the network. Without this probe the bundle reported such a box as
	// fully unreachable, which read as "box is off / off Wi-Fi" and sent the
	// user down the wrong recovery path (Andi M., 06.07.2026).
	Reachable8091 bool `json:"reachable8091"`
	// STRDetected is the authoritative "STR is actually installed and serving
	// here" signal: true only when /api/agent/version returned a real version
	// string. Reachable8888 alone is misleading because it probes :17008, where
	// a STOCK scm box's own Bose SoftwareUpdate service also TCP-accepts, so
	// reachable8888=true even with no STR present (this is what made the Wave /
	// SA-4 / scm-ST30 look like a "broken STR agent" when they were plain stock).
	STRDetected bool `json:"strDetected"`
	// DebugState is /api/debug/state on 8888, if reachable. Contains
	// the boot-race trace (setup.log, boot.log, agent_log_tail).
	// Always present when the STR agent is up — the single most
	// useful field for diagnosing failed installs that did succeed
	// far enough for the agent to bind 8888 but then misbehave.
	DebugState map[string]any `json:"debugState,omitempty"`
	// SSHFallback holds box-side files pulled over SSH when the STR
	// agent is NOT up (port 8888 closed) but SSH is reachable.
	// Without this the user has zero visibility into why install
	// did not bring up the agent — and that is exactly the failure
	// mode we have been chasing on ST20 reports.
	SSHFallback *sshFallback `json:"sshFallback,omitempty"`
}

// sshFallback bundles the box-side text files we pull when we can
// ssh in but the STR agent never bound port 8888. Each field is a
// best-effort tail; an "ERR: ..." string surfaces if the file was
// not present or unreadable.
type sshFallback struct {
	BootLog      string `json:"bootLog"`
	SetupLog     string `json:"setupLog"`
	PreviousLog  string `json:"previousLog"`
	AgentLogTail string `json:"agentLogTail"`
	// AgentLogNAND is the NAND-persisted /mnt/nv/streborn/agent.log
	// which gets the entire slog output, mirrored from stderr. Unlike
	// AgentLogTail (8 KB tail of /tmp/streborn-agent.log on tmpfs)
	// this survives reboot and we pull a much larger tail so the
	// listener-bring-up phase logs are always in the bundle.
	AgentLogNAND   string `json:"agentLogNand"`
	StickListing   string `json:"stickListing"`
	MediaListing   string `json:"mediaListing"`
	NVListing      string `json:"nvListing"`
	ProcMounts     string `json:"procMounts"`
	UptimeSeconds  string `json:"uptimeSeconds"`
	RunningProcs   string `json:"runningProcs"`
	StickInstallSh string `json:"stickInstallShPresent"`
	// Network interface state pulled because "no wlan, only eth0"
	// turned out to be the actual cause of #60's failing ST20 and
	// only became visible after we asked the user to SSH manually.
	// Including this in the bundle by default means future reports
	// of the same shape arrive already diagnosed.
	IPLinkShow  string   `json:"ipLinkShow"`
	SysClassNet string   `json:"sysClassNet"`
	ProcNetDev  string   `json:"procNetDev"`
	DmesgWlan   string   `json:"dmesgWlan"`
	WlanMode    string   `json:"wlanMode"`
	Probed      []string `json:"probedMountPaths"`
}

// stampSnapshotAge writes the capture's age into the document, in days, so a
// reader does not have to convert an epoch to find out they are looking at
// history.
//
// This file is the state of the speaker BEFORE STR took it over, written once
// at install and never again. It sits in the bundle next to live readings and
// looks exactly like them. On 2026-09-27 a triage read its six stations as the
// speaker's current presets and spent a while wondering why they did not match
// anything else; the capture was three weeks old.
//
// Best-effort in both directions: a body that is not JSON, or carries no
// capturedAt, is handed back exactly as it came. Mangling evidence to annotate
// it would be the worse trade.
func stampSnapshotAge(body string) string {
	if strings.TrimSpace(body) == "" {
		return body
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return body
	}
	sec, ok := m["capturedAt"].(float64)
	if !ok || sec <= 0 {
		return body
	}
	at := time.Unix(int64(sec), 0)
	m["_note"] = "this is the speaker's state BEFORE STR was installed, captured once and never updated; it is history, not a current reading"
	m["_capturedAtLocal"] = at.Format(time.RFC3339)
	m["_ageDays"] = int(time.Since(at).Hours() / 24)
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return string(out)
}

func captureBoxSnapshot(host string) boxSnapshot {
	s := boxSnapshot{Host: host}
	s.Reachable8090 = portOpen(host, 8090, 1200)
	// STR's external webui port depends on the chassis: Series-II / sm2 boxes
	// (ST10 rhino, ST30 mojo, Wave lisa) serve STR DIRECTLY on :8888, made
	// LAN-reachable by the stick's iptables INPUT ACCEPT rule with no :17008
	// REDIRECT; BCO/whitelisted chassis (Portable taigan, ST20 spotty) expose
	// STR ONLY on the REDIRECTed :17008 (their own :8888 is loopback-only). Probe
	// BOTH, exactly like discovery's probeSTR, and use whichever answers. A
	// :17008-only probe here falsely reported every healthy sm2 box as
	// reachable8888=false / strDetected=false (Kai's ST10 + Wave bundle,
	// 2026-07-09, both sm2 yet both flagged STR-absent while actually running).
	// Reachable8888 keeps its name for schema continuity but now means "STR's
	// webui reachable on either external port".
	strPort := 0
	if portOpen(host, 8888, 1200) {
		strPort = 8888
	} else if portOpen(host, 17008, 1200) {
		strPort = 17008
	}
	s.Reachable8888 = strPort != 0
	s.ReachableSSH = portOpen(host, 22, 1200)
	// :8091 is the UPnP/DLNA media renderer, a separate firmware process. When
	// :8090 is dead but :8091 answers, the box is online with a wedged control
	// stack rather than off the network - the discriminator that keeps a
	// diagnostic bundle from looking like a dead box (see field comment).
	s.Reachable8091 = portOpen(host, 8091, 1200)
	if s.Reachable8090 {
		s.BoseInfo = httpGetText(fmt.Sprintf("http://%s:8090/info", host), 4096)
		// 16 KB, not the 4 KB /info gets: a speaker's list is ~1.5 KB, but a
		// soundbar adds a sourceItem per socket and every linked service, and
		// truncating this one costs the entries at the end of the list, which is
		// where the firmware puts the ones we have never seen.
		s.BoseSources = httpGetText(fmt.Sprintf("http://%s:8090/sources", host), 16*1024)
	}
	if s.Reachable8888 {
		base := fmt.Sprintf("http://%s:%d", host, strPort)
		s.STRStatus = httpGetText(base+"/api/status", 4096)
		// The pre-takeover capture. Best-effort: agents older than the snapshot
		// answer 404, and a box whose capture never completed answers
		// {"captured":false}, which is itself worth having in the bundle.
		s.BoxSnapshot = stampSnapshotAge(httpGetText(base+"/api/box/snapshot", 16*1024))
		// Live multiroom zone, best-effort (empty on stock boxes, agents
		// without the zone API, or a zone read the box firmware rejects).
		// 10 s, not the 4 s default: agents up to v0.9.49 answer this after
		// ~6 s on scm/BCO chassis (the firmware /getGroup hang), which is why
		// no group bundle from those fleets ever carried strZoneJson.
		s.STRZone = httpGetTextTimeout(base+"/api/box/zone", 4096, 10*time.Second)
		// Stored Wi-Fi networks, tagged here (agents without the endpoint
		// answer 404 and leave this empty).
		s.WifiNetworks = bundleWiFiFrom(httpGetTextTimeout(base+"/api/box/wlan/networks", 16*1024, 15*time.Second))
		// 8 KB: this one Unmarshals the body, so a cap that truncates it makes
		// the parse fail and STRDetected go false, i.e. the bundle of a box
		// carrying several agent flags would claim STR is not installed on it.
		raw := httpGetText(base+"/api/agent/version", 8192)
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &s.STRAgentVer)
		}
		// Authoritative STR-present check: a real STR agent answers with a
		// non-empty "version". A stock scm box's :17008 SoftwareUpdate replies
		// with something else (or nothing parseable), so STRAgentVer stays empty.
		if v, ok := s.STRAgentVer["version"].(string); ok && strings.TrimSpace(v) != "" {
			s.STRDetected = true
		}
		// /api/debug/state holds the boot-race trace (setup.log,
		// boot.log, agent_log_tail). Single most useful payload for
		// "agent came up but is misbehaving" diagnostics.
		//
		// 1 MB, not 256 KB. httpGetTextTimeout TRUNCATES at the cap, and a
		// truncated body is not valid JSON, so the old cap silently dropped the
		// entire debugState from the bundle. The payload has grown past it: two
		// dozen inline fields, several at their own 8 KB tail cap, the NAND
		// agent log at 96 KB, the boot-marker log at 48 KB, the box setup tail,
		// plus every RegisterDebugSection provider. A box that actually had a
		// setup episode is the box whose tails are FULL, so the very bundle
		// that has to settle the question was the likeliest to arrive empty.
		// The app's own boxOwnLogTail already reads this endpoint under a 4 MB
		// limit; 256 KB was the odd one out.
		const debugStateCap = 1 << 20
		// The speaker masks this payload unless asked for the raw form. Ask,
		// because this bundle runs its own, wider anonymisation over the whole
		// snapshot below (addresses, accounts, zone members, XML names), and
		// because an export with anonymize=false is meant to be raw.
		debugRaw := httpGetTextTimeout(base+"/api/debug/state?raw=1", debugStateCap, 20*time.Second)
		if debugRaw != "" {
			var ds map[string]any
			if err := json.Unmarshal([]byte(debugRaw), &ds); err == nil {
				s.DebugState = ds
			} else {
				// Never drop it silently. A reader who sees no debugState must
				// be able to tell "the box did not answer" from "the answer did
				// not parse", and the byte count says at a glance whether the
				// cap was hit again.
				slog.Warn("diagnostic bundle: /api/debug/state did not parse", "bytes", len(debugRaw), "err", err)
				s.DebugState = map[string]any{
					"_parseError": err.Error(),
					"_rawBytes":   len(debugRaw),
				}
			}
		}
	}
	// SSH fallback: when 8888 is NOT up but SSH is, pull the box-
	// side logs over ssh. This is the failure mode every recent
	// ST20 report has exhibited — without these tails we are
	// guessing. Best-effort: if ssh is not installed locally or
	// negotiation fails, the field stays nil and the bundle still
	// contains everything else.
	// SSH-fallback gate. We previously only triggered when :17008 was
	// TCP-closed, but a 2026-05-30 v0.5.23 bundle exposed the
	// hole: on a scm/spotty ST20 with STR installed, :17008 stays
	// TCP-open because Bose's own SoftwareUpdate listens there. If
	// the LD_PRELOAD shim has not (yet) hijacked the process, the
	// STR JSON probes return empty bodies — same evidence as "STR
	// API just down" — but the old gate skipped the SSH pull
	// entirely. Net result: zero diagnostic content for the exact
	// scenario we most need to debug. We now also pull SSH-side when
	// the box failed to surface STR JSON at /api/agent/version,
	// which is the authoritative "STR alive externally" signal.
	strAlive := len(s.STRAgentVer) > 0
	if s.ReachableSSH && (!s.Reachable8888 || !strAlive) {
		s.SSHFallback = pullSSHFallback(host)
	}
	return s
}

// sshFallbackMinFieldTimeout floors every per-field SSH timeout in
// pullSSHFallback. The per-field ms values below are sized for the command's
// own runtime, but on a LAN where the box's sshd stalls ~10.5 s on reverse DNS
// (see boxssh.go) a fresh connection alone eats a 3-15 s budget before the
// command starts, and the field came back empty even for /proc/uptime — the
// exact "sshFallback fields empty" signature of the 2026-07-10 diagnostic. The
// client cache means only the first field here pays a handshake, but the export
// runs in the background, so flooring every field at 30 s costs nothing on a
// healthy LAN and lets every field clear one slow handshake on an affected one.
const sshFallbackMinFieldTimeout = 30 * time.Second

// pullSSHFallback fetches the diagnostic tails over SSH using the
// same legacy-algorithm flags install_str.go uses. Total time
// budgeted so a misbehaving box does not stall the whole diagnostic
// export. Each command runs with its own timeout (floored at
// sshFallbackMinFieldTimeout) so a single hang does not consume the budget.
func pullSSHFallback(host string) *sshFallback {
	type field struct {
		name string
		cmd  string
		ms   int
		dest *string
	}
	out := &sshFallback{}
	// Probed path list mirrors install_str.go stickProbePaths plus
	// a free /media + /mnt scan so we always know where the stick
	// landed (or that it never mounted at all).
	out.Probed = []string{"/media/sda1", "/media/sdb1", "/media/sdc1",
		"/media/sdd1", "/mnt/sda1", "/mnt/usb",
		"/run/media/sda1"}
	fields := []field{
		// Each log field is tailed to sshFallbackLogCap (64 KB): enough
		// to cover the listener bring-up / OOB-marker phase that the SSH
		// fallback exists to diagnose, without the multi-hundred-KB
		// bundles the old 5 MB tail produced (one ST20 bundle hit
		// setupLog=277 KB + agentLogNand=264 KB = 609 KB total). The
		// matching client-side tailString cap below is the durable guard
		// if a BusyBox tail ignores -c. Files smaller than the cap
		// transfer in whole. This mirrors the HTTP /api/debug/state 8 KB
		// per-file cap (handleDebugState), scaled up 8x for the
		// failed-install case.
		{"bootLog", "tail -c 65536 /mnt/nv/streborn/boot.log 2>/dev/null", 15000, &out.BootLog},
		{"setupLog", "tail -c 65536 /mnt/nv/streborn/setup.log 2>/dev/null", 30000, &out.SetupLog},
		{"previousLog", "tail -c 65536 /mnt/nv/streborn/previous.log 2>/dev/null", 15000, &out.PreviousLog},
		{"agentLogTail", "tail -c 65536 /tmp/streborn-agent.log 2>/dev/null", 15000, &out.AgentLogTail},
		// NAND-persisted agent log (/mnt/nv/streborn/agent.log, the
		// io.MultiWriter target newLogger opens): same 64 KB tail.
		{"agentLogNand", "tail -c 65536 /mnt/nv/streborn/agent.log 2>/dev/null", 30000, &out.AgentLogNAND},
		{"stickListing", "ls -la /media/sda1 2>&1 | head -50", 5000, &out.StickListing},
		{"mediaListing", "ls -la /media /mnt /run/media 2>&1 | head -80", 5000, &out.MediaListing},
		{"nvListing", "ls -la /mnt/nv/streborn 2>&1 | head -40", 5000, &out.NVListing},
		{"procMounts", "cat /proc/mounts 2>/dev/null | head -40", 5000, &out.ProcMounts},
		{"uptimeSeconds", "awk '{print int($1)}' /proc/uptime 2>/dev/null", 4000, &out.UptimeSeconds},
		{"runningProcs", "ps 2>/dev/null | head -40", 5000, &out.RunningProcs},
		{"stickInstall", "for p in /media/sda1 /media/sdb1 /media/sdc1 /media/sdd1 /mnt/sda1 /mnt/usb /run/media/sda1; do " +
			`if [ -e "$p/install.sh" ]; then echo "INSTALL_SH_AT=$p"; fi; done`,
			5000, &out.StickInstallSh},
		// Network state. ip link show is the canonical "what
		// interfaces does the kernel know about" view; /sys/class/net
		// catches the case where ip is missing on a stripped
		// BusyBox. /proc/net/dev cross-checks that and shows packet
		// counters so we can tell whether eth0 ever saw traffic.
		// dmesg | grep wlan picks up driver load failures from the
		// 2014-era SMSC chip on older ST20s that booted without a
		// radio in #60.
		{"ipLinkShow", "ip link show 2>&1 | head -40", 4000, &out.IPLinkShow},
		{"sysClassNet", "ls /sys/class/net 2>&1", 3000, &out.SysClassNet},
		{"procNetDev", "cat /proc/net/dev 2>/dev/null | head -20", 3000, &out.ProcNetDev},
		{"dmesgWlan", "dmesg 2>/dev/null | grep -iE 'wlan|wifi|smsc|wireless|brcm|mt76|cfg80211|mac80211' | tail -30", 5000, &out.DmesgWlan},
		{"wlanMode", "cat /mnt/nv/streborn/wlan-mode 2>/dev/null", 3000, &out.WlanMode},
	}
	// Fields whose body is a log tail get a hard client-side cap; the rest
	// (directory/process/network listings) are already bounded by `| head -N`
	// on the box.
	logFields := map[string]bool{
		"bootLog": true, "setupLog": true, "previousLog": true,
		"agentLogTail": true, "agentLogNand": true,
	}
	for _, f := range fields {
		timeout := time.Duration(f.ms) * time.Millisecond
		if timeout < sshFallbackMinFieldTimeout {
			timeout = sshFallbackMinFieldTimeout
		}
		txt, _ := boxSSHOutput(host, f.cmd, timeout)
		txt = strings.TrimSpace(txt)
		if logFields[f.name] {
			txt = tailString(txt, sshFallbackLogCap)
		}
		*f.dest = txt
	}
	return out
}

// The scrubbers moved to the shared anonymise package when the speaker
// itself needed them (the phone diagnostic button). Kept as file-local
// names so every call site here reads as before.
var (
	scrubPII        = anonymise.ScrubPII
	scrubIdentities = anonymise.ScrubIdentities
	redactSSIDs     = anonymise.RedactSSIDs
	maskIP          = anonymise.MaskIP
	hashShort       = anonymise.HashShort
	// The judgement that tells an account identity from a socket label, and the
	// masker that writes the ACCT# token. Shared with the text pass, which needs
	// exactly the same judgement over a log attribute (#971, hole 4).
	looksLikeAccountIdentity = anonymise.LooksLikeAccountIdentity
	maskAccount              = anonymise.MaskAccount
)

func sanitizeLog(b []byte) []byte {
	return []byte(scrubPII(string(b)))
}

func anonymizeSnapshot(s boxSnapshot) boxSnapshot {
	s.Host = maskIP(s.Host)
	s.BoseInfo = anonymizeBoseInfoXML(s.BoseInfo)
	// /sources names the linked streaming accounts, so it needs its own pass:
	// the shared one would leave a Deezer id and its nickname in the clear.
	s.BoseSources = anonymizeBoseSourcesXML(s.BoseSources)
	// The pre-takeover capture names the same linked accounts as /sources, in
	// JSON rather than XML, so it needs the equivalent pass.
	s.BoxSnapshot = anonymizeBoxSnapshotJSON(s.BoxSnapshot)
	s.STRStatus = anonymizeText(s.STRStatus)
	// The zone JSON carries member IPs and device IDs, and speaker/pair names
	// under plain "name" keys that the friendlyName-keyed scrub deliberately
	// skips; those need the structured pass or they ship in the clear.
	s.STRZone = anonymizeZoneJSON(s.STRZone)
	// /api/agent/version carries the user-chosen friendlyName ("Bose Wit"), which
	// was previously copied into the bundle verbatim. Round-trip the parsed map
	// through scrubPII so friendlyName (and any device ID it grows) is hashed like
	// everything else. Model/version/build are left intact.
	if len(s.STRAgentVer) > 0 {
		if b, err := json.Marshal(s.STRAgentVer); err == nil {
			var m map[string]any
			if json.Unmarshal([]byte(scrubPII(string(b))), &m) == nil {
				s.STRAgentVer = m
			}
		}
	}
	if s.DebugState != nil {
		s.DebugState = anonymizeDebugState(s.DebugState)
	}
	if s.SSHFallback != nil {
		s.SSHFallback.BootLog = anonymizeText(s.SSHFallback.BootLog)
		s.SSHFallback.SetupLog = anonymizeText(s.SSHFallback.SetupLog)
		s.SSHFallback.PreviousLog = anonymizeText(s.SSHFallback.PreviousLog)
		s.SSHFallback.AgentLogTail = anonymizeText(s.SSHFallback.AgentLogTail)
		s.SSHFallback.AgentLogNAND = anonymizeText(s.SSHFallback.AgentLogNAND)
		s.SSHFallback.StickListing = anonymizeText(s.SSHFallback.StickListing)
		s.SSHFallback.MediaListing = anonymizeText(s.SSHFallback.MediaListing)
		s.SSHFallback.NVListing = anonymizeText(s.SSHFallback.NVListing)
		s.SSHFallback.ProcMounts = anonymizeText(s.SSHFallback.ProcMounts)
		s.SSHFallback.RunningProcs = anonymizeText(s.SSHFallback.RunningProcs)
		s.SSHFallback.StickInstallSh = anonymizeText(s.SSHFallback.StickInstallSh)
		s.SSHFallback.IPLinkShow = anonymizeText(s.SSHFallback.IPLinkShow)
		s.SSHFallback.SysClassNet = anonymizeText(s.SSHFallback.SysClassNet)
		s.SSHFallback.ProcNetDev = anonymizeText(s.SSHFallback.ProcNetDev)
		s.SSHFallback.DmesgWlan = anonymizeText(s.SSHFallback.DmesgWlan)
		s.SSHFallback.WlanMode = anonymizeText(s.SSHFallback.WlanMode)
	}
	return s
}

// anonymizeBoxSnapshotJSON hashes the linked-account identities in the
// pre-takeover capture and leaves everything else, so the bundle still says
// which services and presets the box had.
//
// Deliberately conservative in one direction: a value that does not look like
// an account identity survives, because the point of carrying this file is to
// read the source names (DEEZER, AMAZON) and preset slots, and hashing those
// would make it useless. Anything unparseable is dropped rather than passed
// through, since a blob we cannot walk is a blob we cannot promise is clean.
func anonymizeBoxSnapshotJSON(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(scrubPII(s)), &v); err != nil {
		return `{"note":"snapshot omitted: not parseable as JSON, so it could not be checked for account identities"}`
	}
	out, err := json.Marshal(hashAccountFields(v))
	if err != nil {
		return ""
	}
	return string(out)
}

// hashAccountFields walks the decoded JSON and replaces the account-bearing
// string fields that look personal.
//
// The account decides for its own object, exactly as in the /sources pass: a
// display name like "DeezerUser" is a nickname that no pattern catches on its
// own, but it belongs to the same listener as the id next to it. A preset's
// "name" is the station or playlist title rather than a nickname, so it is
// judged on its own merits and normally survives, which is what lets a bundle
// still show WHICH preset was lost.
//
// An account field is judged by its KEY (anonymise.AccountValueIsPersonal), the
// rule every other pass uses: a short legacy Spotify username has no shape a
// value-only judgement can see (#2451).
func hashAccountFields(v any) any {
	switch t := v.(type) {
	case map[string]any:
		personal := anonymise.ObjectNamesAccount(t)
		for k, inner := range t {
			s, isStr := inner.(string)
			switch {
			case isStr && anonymise.IsAccountKey(k) && anonymise.AccountValueIsPersonal(k, s):
				t[k] = maskAccount(s)
			case isStr && k == "displayName" && (personal || looksLikeAccountIdentity(s)):
				t[k] = maskAccount(s)
			case isStr && k == "name" && looksLikeAccountIdentity(s):
				t[k] = maskAccount(s)
			default:
				t[k] = hashAccountFields(inner)
			}
		}
		return t
	case []any:
		for i := range t {
			t[i] = hashAccountFields(t[i])
		}
		return t
	}
	return v
}

// anonymizeText scrubs IPs, MACs, device IDs, friendly names, and SSID hints
// from a text blob using the same shared pass (scrubPII) as the app log. Used
// for box-side logs we pull over SSH and the /api/debug state so the user can
// safely attach them to a public GitHub issue.
// anonymizeZoneJSON hashes the speaker and pair names in the zone JSON. The
// zone's name fields live under plain "name" keys (remembered[].name,
// stereo.name), which the friendlyName-keyed scrub deliberately skips so it
// does not over-scrub radio or preset names, and so a household's speaker
// names shipped in the clear (found in a 2026-08-29 bundle: a real practice
// name in remembered[].name). In the ZONE document every "name" IS a speaker
// or pair name, so hashing them all over-scrubs nothing. Falls back to the
// plain text pass when the JSON does not parse.
func anonymizeZoneJSON(s string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err == nil {
		hashZoneNames(v)
		if b, err := json.Marshal(v); err == nil {
			s = string(b)
		}
	}
	return anonymizeText(s)
}

// hashZoneNames walks a decoded zone document and replaces every non-empty
// string under a "name" key with its NAME# hash, in place.
func hashZoneNames(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if k == "name" {
				if str, ok := val.(string); ok && str != "" {
					t[k] = "NAME#" + hashShort(str)
				}
				continue
			}
			hashZoneNames(val)
		}
	case []any:
		for _, item := range t {
			hashZoneNames(item)
		}
	}
}

// The debug-state walker moved to the shared anonymise package when the
// speaker started masking its own answer. Aliased so the call sites here
// read as before.
var (
	anonymizeDebugState = anonymise.DebugState
	anonymizeText       = anonymise.ScrubPII
)

// The identifying fields of a Bose /info answer: deviceID="...",
// <macAddress>...</macAddress>, <serialNumber>...</serialNumber>,
// <name>...</name>, <margeAccountUUID>...</margeAccountUUID>. Compiled once;
// the export walks every speaker's /info through them.
var (
	boseInfoDeviceIDRegex  = regexp.MustCompile(`deviceID="([^"]+)"`)
	boseInfoMACRegex       = regexp.MustCompile(`<macAddress>([^<]+)</macAddress>`)
	boseInfoSerialRegex    = regexp.MustCompile(`<serialNumber>([^<]+)</serialNumber>`)
	boseInfoNameRegex      = regexp.MustCompile(`<name>([^<]+)</name>`)
	boseInfoMargeUUIDRegex = regexp.MustCompile(`<margeAccountUUID>([^<]+)</margeAccountUUID>`)
)

func anonymizeBoseInfoXML(xml string) string {
	if xml == "" {
		return ""
	}
	// The IP addresses (<ipAddress>...) are masked by anonymise.MaskIPs below.
	out := xml
	out = boseInfoDeviceIDRegex.ReplaceAllStringFunc(out, func(m string) string {
		v := strings.TrimSuffix(strings.TrimPrefix(m, `deviceID="`), `"`)
		return `deviceID="DEV#` + hashShort(v) + `"`
	})
	out = boseInfoMACRegex.ReplaceAllStringFunc(out, func(m string) string {
		v := strings.TrimSuffix(strings.TrimPrefix(m, `<macAddress>`), `</macAddress>`)
		return `<macAddress>MAC#` + hashShort(v) + `</macAddress>`
	})
	out = boseInfoSerialRegex.ReplaceAllStringFunc(out, func(m string) string {
		v := strings.TrimSuffix(strings.TrimPrefix(m, `<serialNumber>`), `</serialNumber>`)
		return `<serialNumber>SERIAL#` + hashShort(v) + `</serialNumber>`
	})
	out = boseInfoNameRegex.ReplaceAllStringFunc(out, func(m string) string {
		v := strings.TrimSuffix(strings.TrimPrefix(m, `<name>`), `</name>`)
		return `<name>NAME#` + hashShort(v) + `</name>`
	})
	out = boseInfoMargeUUIDRegex.ReplaceAllStringFunc(out, func(m string) string {
		v := strings.TrimSuffix(strings.TrimPrefix(m, `<margeAccountUUID>`), `</margeAccountUUID>`)
		return `<margeAccountUUID>MARGE#` + hashShort(v) + `</margeAccountUUID>`
	})
	out = anonymise.MaskIPs(out)
	return out
}

var sourceItemRegex = regexp.MustCompile(`<sourceItem\b[^>]*(?:/>|>[^<]*</sourceItem>)`)
var sourceAccountAttrRegex = regexp.MustCompile(`sourceAccount="([^"]*)"`)
var sourceItemTextRegex = regexp.MustCompile(`>([^<>]+)</sourceItem>`)
var allDigitsRegex = regexp.MustCompile(`^[0-9]{6,}$`)

// anonymizeBoseSourcesXML hashes the account identities in /sources and leaves
// the structure intact. The deviceID attribute, IPs and MACs are handled by the
// shared scrubPII pass; what is left is sourceAccount and the display name, and
// on a linked service the display name is the account nickname that belongs to
// the same person as the account id. So when the account is judged personal,
// its display name goes with it.
func anonymizeBoseSourcesXML(xml string) string {
	if xml == "" {
		return ""
	}
	return sourceItemRegex.ReplaceAllStringFunc(scrubPII(xml), func(item string) string {
		acct := ""
		if m := sourceAccountAttrRegex.FindStringSubmatch(item); m != nil {
			acct = m[1]
		}
		// The display name alone rarely looks personal ("DeezerUser" is a
		// nickname that no pattern catches), so the account decides for both.
		// Judged by the key, like every other account field (#2451).
		if !anonymise.AccountValueIsPersonal("sourceAccount", acct) && !looksLikeAccountIdentity(displayNameOf(item)) {
			return item
		}
		// maskAccount, not "ACCT#"+hashShort: scrubPII above has already
		// turned the account into its token, and hashing that token again gave
		// /sources a different ACCT# than the log lines naming the same account.
		// maskAccount hands a token back unchanged and hashes a raw value the
		// same way the log pass does (lower-cased), so one account is one token.
		item = sourceAccountAttrRegex.ReplaceAllString(item,
			`sourceAccount="`+maskAccount(acct)+`"`)
		return sourceItemTextRegex.ReplaceAllStringFunc(item, func(m string) string {
			v := sourceItemTextRegex.FindStringSubmatch(m)[1]
			return `>` + maskAccount(v) + `</sourceItem>`
		})
	})
}

func displayNameOf(item string) string {
	if m := sourceItemTextRegex.FindStringSubmatch(item); m != nil {
		return m[1]
	}
	return ""
}

// === Small HTTP / port helpers ===

func portOpen(host string, port int, timeoutMs int) bool {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port),
		time.Duration(timeoutMs)*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func httpGetText(url string, max int64) string {
	return httpGetTextTimeout(url, max, 4*time.Second)
}

// httpGetTextTimeout is httpGetText with an explicit timeout. The 4 s default is
// right for the fast agent probes (/api/status, /api/agent/version), but the
// single most useful diagnostic payload - /api/debug/state - reads several log
// tails plus a NAND disk-usage walk, which can take much longer on a pegged box.
// That is exactly the box a trace is needed for: a live #342 bundle from a
// misbehaving scm ST20 came back with an EMPTY debugState (so we could not see
// what fired) because the box was busy in a re-select loop and the 4 s probe
// timed out, even though the fast /api/status probe on the same port succeeded.
// The debug fetch therefore gets a much longer budget so the on-box log makes it
// into the bundle even when the box is struggling.
func httpGetTextTimeout(url string, max int64, timeout time.Duration) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	cli := &http.Client{Timeout: timeout}
	resp, err := cli.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, max))
	return string(b)
}

func writeZipEntry(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// probeBoxIdentity fetches just model + agent version from one box, on
// whichever external STR port answers. Deliberately tiny and short-lived:
// it runs BEFORE the save dialog opens, so the user must not wait behind
// the full snapshot capture (that runs after they pick a path).
func probeBoxIdentity(host string) (model, version string) {
	strPort := 0
	if portOpen(host, 8888, 800) {
		strPort = 8888
	} else if portOpen(host, 17008, 800) {
		strPort = 17008
	}
	if strPort == 0 {
		return "", ""
	}
	raw := httpGetTextTimeout(fmt.Sprintf("http://%s:%d/api/agent/version", host, strPort), 1024, 2*time.Second)
	if raw == "" {
		return "", ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return "", ""
	}
	mo, _ := m["model"].(string)
	ve, _ := m["version"].(string)
	return strings.TrimSpace(mo), strings.TrimSpace(ve)
}

// shortModel compresses a Bose model string into a filename token:
// "SoundTouch 20" -> "ST20", "SoundTouch Portable" -> "Portable",
// "Bose Wave SoundTouch" -> "WaveSoundTouch". Empty when unknown.
func shortModel(model string) string {
	m := strings.TrimSpace(model)
	m = strings.TrimPrefix(m, "Bose ")
	if rest, ok := strings.CutPrefix(m, "SoundTouch"); ok {
		rest = strings.TrimSpace(rest)
		if rest != "" {
			if _, err := strconv.Atoi(rest); err == nil {
				return "ST" + rest
			}
			m = rest
		}
	}
	return filenameToken(strings.ReplaceAll(m, " ", ""))
}

// filenameToken keeps a string safe for a cross-platform filename:
// alphanumerics, dot, plus, underscore, hyphen; everything else becomes
// a hyphen. Capped so a weird model string cannot blow the name up.
func filenameToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '+', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := b.String()
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}

// diagnosticDefaultName builds the save-dialog default filename with the
// box model(s), STR agent version(s), and timestamp embedded, so the
// uploaded file self-identifies in a GitHub issue thread. Reporters were
// renaming bundles by hand to exactly this shape (issue #435). Boxes
// without a reachable STR agent contribute nothing; with no identified
// box at all the name falls back to the plain timestamp form.
func diagnosticDefaultName(hosts []string, now time.Time) string {
	// Probe all boxes concurrently: an offline box costs two 800 ms port
	// timeouts, and the dialog must not wait for them back to back.
	type identity struct{ model, version string }
	ids := make([]identity, len(hosts))
	var wg sync.WaitGroup
	for i, host := range hosts {
		wg.Add(1)
		go func(i int, host string) {
			defer wg.Done()
			mo, ve := probeBoxIdentity(host)
			ids[i] = identity{model: mo, version: ve}
		}(i, host)
	}
	wg.Wait()

	var models, versions []string
	seenM, seenV := map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		mo, ve := id.model, id.version
		if t := shortModel(mo); t != "" && !seenM[t] && len(models) < 3 {
			seenM[t] = true
			models = append(models, t)
		}
		if t := filenameToken(ve); t != "" && !seenV[t] && len(versions) < 3 {
			seenV[t] = true
			versions = append(versions, t)
		}
	}
	parts := []string{"str-diagnostic"}
	if len(models) > 0 {
		parts = append(parts, strings.Join(models, "+"))
	}
	if len(versions) > 0 {
		parts = append(parts, strings.Join(versions, "+"))
	}
	// The computer's own time: in UTC the name read like a wrong clock.
	parts = append(parts, now.Local().Format("20060102-150405"))
	return strings.Join(parts, "-") + ".zip"
}

// SaveDiagnosticBundle is the one-call frontend entry point: pops
// the OS save-file dialog with a sensible default filename, then
// writes the zip there. Returns the resulting path or empty string
// if the user cancelled. Anonymize defaults to true.
func (a *App) SaveDiagnosticBundle(boxHosts []string, anonymize bool) (LogExportResult, error) {
	defaultName := diagnosticDefaultName(boxHosts, time.Now())
	path, err := wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
		DefaultFilename: defaultName,
		Title:           "Save STR diagnostic bundle",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "Zip archive (*.zip)", Pattern: "*.zip"},
		},
	})
	if err != nil {
		return LogExportResult{}, err
	}
	if path == "" {
		return LogExportResult{}, nil // user cancelled
	}
	return a.ExportDiagnosticLogs(LogExportRequest{
		SavePath:  path,
		BoxHosts:  boxHosts,
		Anonymize: anonymize,
	})
}

// GetLogFilePath returns the path of the live app log so the
// frontend can show it in an "open log folder" link.
func (a *App) GetLogFilePath() string {
	return LogFilePath()
}

// bundleWiFi is one stored network in a bundle: its tag and the flags a
// diagnosis reads, never its name.
type bundleWiFi struct {
	Tag           string   `json:"tag"`
	Current       bool     `json:"current"`
	Open          bool     `json:"open"`
	PublicHotspot bool     `json:"publicHotspot"`
	STRTarget     bool     `json:"strTarget,omitempty"`
	Sources       []string `json:"sources,omitempty"`
}

// bundleWiFiFrom turns the agent's GET /api/box/wlan/networks answer (names
// in clear, for the owner's app) into tags. Anything unparsable yields nil.
func bundleWiFiFrom(body string) []bundleWiFi {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	var resp struct {
		Networks []struct {
			SSID          string   `json:"ssid"`
			Current       bool     `json:"current"`
			Open          bool     `json:"open"`
			PublicHotspot bool     `json:"publicHotspot"`
			STRTarget     bool     `json:"strTarget"`
			Sources       []string `json:"sources"`
		} `json:"networks"`
	}
	if json.Unmarshal([]byte(body), &resp) != nil {
		return nil
	}
	out := make([]bundleWiFi, 0, len(resp.Networks))
	for _, n := range resp.Networks {
		out = append(out, bundleWiFi{
			Tag: anonymise.SSIDTag(n.SSID), Current: n.Current, Open: n.Open,
			PublicHotspot: n.PublicHotspot, STRTarget: n.STRTarget, Sources: n.Sources,
		})
	}
	return out
}
