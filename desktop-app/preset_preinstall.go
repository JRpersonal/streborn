// The speaker's own presets: saved before an install changes anything.
//
// The agent records the speaker's presets at its first start, and it serves
// them back to the firmware so a Deezer key survives STR's takeover. That
// first start comes after the install has restarted the speaker, and on a
// Wireless Link Adapter the firmware's first account sync with STR won the
// race: it replaced its own preset list with STR's empty answer before the
// agent had read it, and every Deezer key was gone (#2124, 2026-12-20).
//
// So, like the Deezer login (deezer_backup.go), the install reads the
// speaker's /presets and /sources while it is still stock, as soon as it has
// SSH and before anything is written, and
//
//   - keeps a copy of the presets on this computer, and
//   - leaves both answers on the speaker's NAND for the agent
//     (internal/boxsnapshot, LoadPreinstall), which seeds its snapshot, the
//     reflect file and the preserved box-owned keys from them before it
//     answers the firmware at all.
//
// Neither file holds a password or a token; the sources list names the
// service accounts, which is why the copy here is still 0600.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The agent reads these paths (internal/boxsnapshot/preinstall.go).
const (
	boxPreinstallPresetsPath = "/mnt/nv/streborn/preinstall-presets.xml"
	boxPreinstallSourcesPath = "/mnt/nv/streborn/preinstall-sources.xml"
)

// preinstallMaxBytes bounds one answer; a full preset list is a few KB.
const preinstallMaxBytes = 256 << 10

// Seams for the tests.
var (
	preinstallHTTPGet  = preinstallFetch
	preinstallSSHRead  = boxSSHOutput
	preinstallSSHWrite = boxSSHUploadStdin
	preinstallDirFn    = presetBackupDir
)

// presetBackupDir is where the copies live on this computer.
func presetBackupDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ST Reborn", "preset-backups"), nil
}

// preinstallFetch reads one answer of the speaker's own API on :8090.
func preinstallFetch(host, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:8090%s", host, path), nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", path, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, preinstallMaxBytes))
}

// presetCountRe counts the <preset ...> elements of a /presets answer.
var presetCountRe = regexp.MustCompile(`<preset[\s>]`)

// readBoxAnswer gets one :8090 answer, over the LAN first and, when this
// computer cannot reach :8090, from the speaker itself over the SSH session
// the install already holds. root names the element a usable answer carries.
func readBoxAnswer(host, path, root string) []byte {
	if b, err := preinstallHTTPGet(host, path); err == nil && bytes.Contains(b, []byte("<"+root)) {
		return b
	}
	out, _ := preinstallSSHRead(host, "wget -q -O - http://127.0.0.1:8090"+path+" 2>/dev/null", 15*time.Second)
	if i := strings.Index(out, "<"+root); i >= 0 {
		return []byte(out[i:])
	}
	return nil
}

// seedPreinstallCmd writes stdin to path unless a copy with content is
// already there: the first copy is the one taken before STR, a reinstall must
// not replace it with the keys STR wrote since.
func seedPreinstallCmd(path string) string {
	return `F=` + path + `; if [ -s "$F" ]; then echo STR_PREINSTALL_EXISTS; else ` +
		`mkdir -p /mnt/nv/streborn && cat > "$F.tmp" && mv "$F.tmp" "$F" && sync && echo STR_PREINSTALL_WRITTEN; fi`
}

// savePresetBackup writes the copy into dir (file 0600, folder 0700), named
// after the speaker and the content, so the same list is kept once.
func savePresetBackup(dir, host string, doc []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	sum := sha256.Sum256(doc)
	safe := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '.' || r == '-' {
			return r
		}
		return '_'
	}, host)
	path := filepath.Join(dir, "presets-"+safe+"-"+hex.EncodeToString(sum[:4])+".xml")
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, doc) {
		return path, nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, doc, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// preserveBoxPresets is the install's preset step: called once SSH answers
// and before anything is written to the speaker. It never fails the install.
// It reports how many presets the speaker listed.
func (a *App) preserveBoxPresets(host string) int {
	presetsDoc := readBoxAnswer(host, "/presets", "presets")
	n := len(presetCountRe.FindAll(presetsDoc, -1))
	if n == 0 {
		a.logger.Info("preset-backup: the speaker lists no presets, nothing to keep", "host", host, "read", presetsDoc != nil)
		return 0
	}
	saved := ""
	if dir, err := preinstallDirFn(); err != nil {
		a.logger.Warn("preset-backup: no folder for the copy on this computer", "err", err)
	} else if p, err := savePresetBackup(dir, host, presetsDoc); err != nil {
		a.logger.Warn("preset-backup: the presets could not be saved on this computer", "host", host, "err", err)
	} else {
		saved = filepath.Base(p)
	}
	onSpeaker := a.seedPreinstallFile(host, boxPreinstallPresetsPath, presetsDoc)
	if src := readBoxAnswer(host, "/sources", "sources"); src != nil {
		a.seedPreinstallFile(host, boxPreinstallSourcesPath, src)
	}
	a.logger.Info("preset-backup: the speaker's presets are kept before the install changes anything",
		"host", host, "presets", n, "copyOnThisComputer", saved, "onSpeaker", onSpeaker)
	return n
}

// seedPreinstallFile leaves doc at path on the speaker (write-once) and says
// what happened: written, already-there or failed.
func (a *App) seedPreinstallFile(host, path string, doc []byte) string {
	res, err := preinstallSSHWrite(host, seedPreinstallCmd(path), bytes.NewReader(doc), 20*time.Second)
	switch {
	case strings.Contains(res, "STR_PREINSTALL_WRITTEN"):
		return "written"
	case strings.Contains(res, "STR_PREINSTALL_EXISTS"):
		return "already-there"
	default:
		a.logger.Warn("preset-backup: the copy could not be written to the speaker", "host", host, "path", path, "err", err)
		return "failed"
	}
}
