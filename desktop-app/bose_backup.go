// The speaker's own Bose settings: a full copy before STR goes onto it (#2829).
//
// Next to the Deezer login (deezer_backup.go) and the presets
// (preset_preinstall.go), the install keeps a copy of everything the Bose
// firmware stores in its own settings folder: the logins of the music
// services, the presets, the name. A login from the Bose days cannot be
// renewed once it is lost, so the copy is taken as soon as the install has
// SSH and before anything is written.
//
// Rules:
//
//   - One copy per speaker, keyed by its device ID, and the first one stays.
//     Any later copy would hold what STR has changed since.
//   - The Wi-Fi files are left out. They carry the network's password, and
//     putting an old network back would take the speaker off the LAN.
//   - The copy holds logins: file 0600, folder 0700, on this computer only.
//     Nothing here logs its content, returns it to the frontend or adds it to
//     a diagnostic file. The log names counts and sizes.
//   - It never fails an install.
//
// "Remove STR" can put it back (restoreBoseSettings), only when the owner
// ticks the box: a speaker that is being given away must not get its old
// logins back.

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	boseBackupBegin = "STR_BOSE_COPY_BEGIN"
	boseBackupEnd   = "STR_BOSE_COPY_END"
	// boseBackupMaxBytes bounds the unpacked copy. The folder is about 100 KB
	// on a speaker that has been in use for years.
	boseBackupMaxBytes = 16 << 20
)

// boseBackupReadCmd prints the settings folder as one base64 archive. The
// Wi-Fi files are excluded on the speaker, so the password never leaves it.
// openssl stands in where BusyBox was built without base64.
const boseBackupReadCmd = `cd /mnt/nv/BoseApp-Persistence 2>/dev/null || exit 0
X=/tmp/str-bose-copy.x
printf '%s\n' '*NetworkProfiles*' '*AirplayConfiguration*' '*.lockfile' > "$X"
if [ -e /mnt/nv/streborn/run-override.sh ]; then echo STR_BOSE_COPY_WITH_STR; fi
echo ` + boseBackupBegin + `
if command -v base64 >/dev/null 2>&1; then tar cf - -X "$X" . 2>/dev/null | gzip -c | base64
else tar cf - -X "$X" . 2>/dev/null | gzip -c | openssl base64; fi
echo ` + boseBackupEnd + `
rm -f "$X"`

// boseRestoreCmd unpacks the archive on stdin over the settings folder. The
// firmware keeps its settings in memory and writes them out when it is told
// to stop, which would undo the copy, so it is frozen first: the restart that
// follows ends it without another write.
const boseRestoreCmd = `D=/mnt/nv/BoseApp-Persistence; T=$D/.str-restore
rm -rf "$T"; mkdir -p "$T" || exit 0
if ! gzip -dc | tar xf - -C "$T"; then rm -rf "$T"; echo STR_BOSE_RESTORE_FAILED; exit 0; fi
P=$(pidof BoseApp); [ -n "$P" ] && kill -STOP $P
N=0
for f in "$T"/*/*; do
  [ -f "$f" ] || continue
  R=${f#$T/}
  [ -d "$D/${R%/*}" ] || continue
  mv -f "$f" "$D/$R" && N=$((N+1))
done
rm -rf "$T"; sync
echo "STR_BOSE_RESTORE_DONE:$N"`

// Seams for the tests.
var (
	boseBackupSSHRead  = boxSSHOutput
	boseBackupSSHWrite = boxSSHUploadStdin
	boseBackupDirFn    = boseBackupDir
	boseBackupIDFn     = boseBackupDeviceID
	boseBackupSources  = func(host string) []byte { return readBoxAnswer(host, "/sources", "sources") }
	boseBackupPause    = 3 * time.Second
	boseAwaitLimit     = time.Minute
)

// boseBackupMeta lies next to the archive and says what it is a copy of.
type boseBackupMeta struct {
	DeviceID string    `json:"deviceID"`
	Name     string    `json:"name,omitempty"`
	Model    string    `json:"model,omitempty"`
	SavedAt  time.Time `json:"savedAt"`
	Files    int       `json:"files"`
	// WithSTR: STR was already on the speaker when the copy was taken.
	WithSTR bool `json:"withSTR,omitempty"`
	// Incomplete: the file with the logins of the music services was not among
	// what the speaker sent, and it lists such a service or did not say.
	Incomplete bool `json:"incomplete,omitempty"`
}

// BoseBackupInfo is what the frontend learns about a copy.
type BoseBackupInfo struct {
	Found   bool   `json:"found"`
	SavedAt string `json:"savedAt"` // RFC 3339
	// Incomplete: the logins of the music services are missing in it.
	Incomplete bool `json:"incomplete,omitempty"`
}

// boseBackupDir is where the copies live on this computer.
func boseBackupDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ST Reborn", "bose-backups"), nil
}

var (
	boseDeviceIDRe = regexp.MustCompile(`<info[^>]*\bdeviceID="([0-9A-Fa-f]{6,32})"`)
	boseNameRe     = regexp.MustCompile(`<name>([^<]*)</name>`)
	boseTypeRe     = regexp.MustCompile(`<type>([^<]*)</type>`)
	// boseCopyNameRe is an entry this app writes back: a file one level below
	// the settings folder, in the folder of a numbered profile.
	boseCopyNameRe = regexp.MustCompile(`^[0-9]+/[^/\\]+$`)
	// boseRestoreNameRe are the files that go back: the music services with
	// their logins, the presets, what was played, the name and the account.
	// Everything else is state of the moment (volume, current source) or
	// belongs to the firmware version.
	boseRestoreNameRe = regexp.MustCompile(`^[0-9]+/((Sources|Presets|Recents|SystemConfigurationDB|Marge)\.xml|[A-Za-z_]+\.[^/\\]*\.xml)$`)
)

// boseBackupDeviceID asks the speaker who it is. Without an answer there is
// no copy and no way back: an address is reused, and logins must never land
// on another speaker.
func boseBackupDeviceID(host string) (id, name, model string) {
	doc := string(readBoxAnswer(host, "/info", "info"))
	m := boseDeviceIDRe.FindStringSubmatch(doc)
	if m == nil {
		return "", "", ""
	}
	if n := boseNameRe.FindStringSubmatch(doc); n != nil {
		name = n[1]
	}
	if n := boseTypeRe.FindStringSubmatch(doc); n != nil {
		model = n[1]
	}
	return strings.ToUpper(m[1]), name, model
}

// boseBackupPaths names the archive and its description.
func boseBackupPaths(deviceID string) (archive, meta string, err error) {
	keys := presetStashKeys(deviceID, "")
	if len(keys) == 0 {
		return "", "", errors.New("no device ID")
	}
	dir, err := boseBackupDirFn()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(dir, keys[0]+".tar.gz"), filepath.Join(dir, keys[0]+".json"), nil
}

// readBoseArchive unpacks an archive into its files, keyed by the path below
// the settings folder ("1/Sources.xml"). Anything that is not a plain file
// one level down is dropped, so a path can never leave the folder.
func readBoseArchive(blob []byte) (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	files := map[string][]byte{}
	tr := tar.NewReader(io.LimitReader(gz, boseBackupMaxBytes))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if h.Typeflag != tar.TypeReg || !boseCopyNameRe.MatchString(name) || boseWiFiFile(name) {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[name] = b
	}
}

// boseWiFiFile is the app's own check of the rule the speaker already
// applies: no file with the network's password in a copy.
func boseWiFiFile(name string) bool {
	return strings.Contains(name, "NetworkProfiles") || strings.Contains(name, "AirplayConfiguration")
}

// writeBoseArchive packs files the way readBoseArchive reads them.
func writeBoseArchive(files map[string][]byte, keep func(string) bool) ([]byte, int, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	n := 0
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !keep(name) {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(files[name])), Typeflag: tar.TypeReg, Format: tar.FormatGNU}); err != nil {
			return nil, 0, err
		}
		if _, err := tw.Write(files[name]); err != nil {
			return nil, 0, err
		}
		n++
	}
	if err := tw.Close(); err != nil {
		return nil, 0, err
	}
	if err := gz.Close(); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), n, nil
}

// boseArchiveFromOutput finds the base64 archive between the two markers.
func boseArchiveFromOutput(out string) ([]byte, error) {
	i := strings.Index(out, boseBackupBegin)
	j := strings.LastIndex(out, boseBackupEnd)
	if i < 0 || j < i {
		return nil, errors.New("no copy in the speaker's answer")
	}
	return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(out[i+len(boseBackupBegin):j]), ""))
}

// writePrivateFile writes b to p in one step, readable by the owner only.
func writePrivateFile(p string, b []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// awaitBoseService waits until the Bose software says who the speaker is and
// lists its sources. After a restart SSH is up well before that, and the
// copies taken before the first write (presets, settings) ask both. A speaker
// that stays silent costs the install the limit and nothing else.
func (a *App) awaitBoseService(host string) bool {
	start := time.Now()
	for {
		id, _, _ := boseBackupIDFn(host)
		if id != "" && len(boseBackupSources(host)) > 0 {
			if d := time.Since(start); d > boseBackupPause {
				a.logger.Info("bose-backup: waited for the speaker's Bose software", "host", host, "seconds", int(d.Seconds()))
			}
			return true
		}
		if time.Since(start) >= boseAwaitLimit {
			a.logger.Warn("bose-backup: the speaker's Bose software does not answer, going on without it", "host", host, "knowsID", id != "")
			return false
		}
		time.Sleep(boseBackupPause)
	}
}

// readBoseSettings reads the settings folder once: its files, and whether STR
// was on the speaker already.
func readBoseSettings(host string) (files map[string][]byte, withSTR bool, err error) {
	out, sshErr := boseBackupSSHRead(host, boseBackupReadCmd, 40*time.Second)
	blob, err := boseArchiveFromOutput(out)
	if err != nil {
		// Never the output: it is the archive with the logins.
		return nil, false, fmt.Errorf("%w (ssh error: %v)", err, sshErr != nil)
	}
	files, err = readBoseArchive(blob)
	if err == nil && len(files) == 0 {
		err = errors.New("the copy is empty")
	}
	return files, strings.Contains(out, "STR_BOSE_COPY_WITH_STR"), err
}

// boseAccountRe finds the music services in a /sources answer.
var boseAccountRe = regexp.MustCompile(`source="(SPOTIFY|DEEZER|AMAZON|PANDORA|IHEARTRADIO|SIRIUSXM_EVEREST)" sourceAccount="([^"]+)"`)

// boseListsAccounts: the speaker names a music service with an account. The
// firmware's placeholders ("SpotifyConnectUserName") are none.
func boseListsAccounts(sources []byte) bool {
	for _, m := range boseAccountRe.FindAllSubmatch(sources, -1) {
		if !bytes.HasSuffix(m[2], []byte("UserName")) {
			return true
		}
	}
	return false
}

// boseHasLogins: the file that holds the services' logins is in the copy.
func boseHasLogins(files map[string][]byte) bool {
	for name, b := range files {
		if path.Base(name) == "Sources.xml" && len(b) > 0 {
			return true
		}
	}
	return false
}

// preserveBoseSettings is the install's full copy: called once SSH answers
// and before anything is written to the speaker. It never fails the install.
// It reports whether this computer holds a complete copy afterwards.
func (a *App) preserveBoseSettings(host string) bool {
	id, name, model := boseBackupIDFn(host)
	if id == "" {
		a.logger.Info("bose-backup: the speaker did not say who it is, no copy", "host", host)
		return false
	}
	archive, metaPath, err := boseBackupPaths(id)
	if err != nil {
		a.logger.Warn("bose-backup: no folder for the copy on this computer", "err", err)
		return false
	}
	// No answer about the sources is no proof that there are no logins: then
	// the copy has to hold their file as well to count as complete.
	sources := boseBackupSources(host)
	wantLogins := len(sources) == 0 || boseListsAccounts(sources)
	replacing := false
	if have, err := os.ReadFile(archive); err == nil {
		old, err := readBoseArchive(have)
		if err == nil && len(old) > 0 && (!wantLogins || boseHasLogins(old)) {
			a.logger.Info("bose-backup: a copy from an earlier install is there, it stays", "host", host)
			return true
		}
		a.logger.Info("bose-backup: the copy from an earlier install is incomplete, reading the speaker again", "host", host, "files", len(old), "err", err)
		replacing = true
	}
	files, withSTR, err := readBoseSettings(host)
	if err != nil || (wantLogins && !boseHasLogins(files)) {
		// The speaker may only just have started: once more before giving up.
		a.logger.Info("bose-backup: the first read was not complete, reading again", "host", host, "files", len(files), "err", err)
		time.Sleep(boseBackupPause)
		if f, w, err2 := readBoseSettings(host); err2 == nil {
			files, withSTR, err = f, w, nil
		}
	}
	if err != nil {
		a.logger.Warn("bose-backup: the speaker's settings could not be read, no copy", "host", host, "err", err)
		return false
	}
	incomplete := wantLogins && !boseHasLogins(files)
	if replacing && (incomplete || withSTR) {
		// What STR wrote since is no better than the first, partial copy.
		a.logger.Warn("bose-backup: no better copy than the incomplete one, it stays", "host", host, "withSTR", withSTR)
		return false
	}
	// Packed again from what was checked, so the file on disk holds nothing
	// else.
	blob, n, err := writeBoseArchive(files, func(string) bool { return true })
	if err != nil {
		a.logger.Warn("bose-backup: the copy could not be packed", "host", host, "err", err)
		return false
	}
	meta, err := json.MarshalIndent(boseBackupMeta{
		DeviceID: id, Name: name, Model: model, SavedAt: time.Now().UTC(), Files: n,
		WithSTR: withSTR, Incomplete: incomplete,
	}, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(archive), 0o700)
	}
	if err == nil {
		err = writePrivateFile(metaPath, meta)
	}
	if err == nil {
		err = writePrivateFile(archive, blob)
	}
	if err != nil {
		a.logger.Warn("bose-backup: the copy could not be saved on this computer", "host", host, "err", err)
		return false
	}
	if incomplete {
		a.logger.Warn("bose-backup: the speaker's Bose settings are kept, but without the logins of its music services", "host", host, "files", n)
		return false
	}
	a.logger.Info("bose-backup: the speaker's Bose settings are kept on this computer before the install changes anything",
		"host", host, "files", n, "bytes", len(blob))
	return true
}

// boseBackupIDForHost is the speaker's device ID, from the app's memory first
// and from the speaker otherwise.
func (a *App) boseBackupIDForHost(host string) string {
	if id := a.deviceIDForHost(host); id != "" {
		return id
	}
	id, _, _ := boseBackupIDFn(host)
	return id
}

// BoseBackupFor says whether this computer holds the copy of the speaker's
// Bose settings that "Remove STR" can put back.
func (a *App) BoseBackupFor(host string) BoseBackupInfo {
	if host == "" {
		return BoseBackupInfo{}
	}
	archive, metaPath, err := boseBackupPaths(a.boseBackupIDForHost(host))
	if err != nil {
		return BoseBackupInfo{}
	}
	if _, err := os.Stat(archive); err != nil {
		return BoseBackupInfo{}
	}
	info := BoseBackupInfo{Found: true}
	var m boseBackupMeta
	if b, err := os.ReadFile(metaPath); err == nil && json.Unmarshal(b, &m) == nil {
		info.Incomplete = m.Incomplete
		if !m.SavedAt.IsZero() {
			info.SavedAt = m.SavedAt.Format(time.RFC3339)
		}
	}
	return info
}

// restoreBoseSettings puts the copy back over the SSH session the removal
// holds. The caller restarts the speaker right after: until then its firmware
// is frozen.
func (a *App) restoreBoseSettings(host, deviceID string) error {
	archive, _, err := boseBackupPaths(deviceID)
	if err != nil {
		return err
	}
	blob, err := os.ReadFile(archive)
	if err != nil {
		return errors.New("the copy could not be read on this computer")
	}
	files, err := readBoseArchive(blob)
	if err != nil {
		return fmt.Errorf("the copy is damaged: %w", err)
	}
	blob, n, err := writeBoseArchive(files, boseRestoreNameRe.MatchString)
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("the copy holds nothing to put back")
	}
	out, err := boseBackupSSHWrite(host, boseRestoreCmd, bytes.NewReader(blob), 30*time.Second)
	var done int
	if i := strings.Index(out, "STR_BOSE_RESTORE_DONE:"); i >= 0 {
		_, _ = fmt.Sscanf(out[i:], "STR_BOSE_RESTORE_DONE:%d", &done)
	}
	if done != n {
		return fmt.Errorf("%d of %d files were written (ssh error: %v)", done, n, err != nil)
	}
	a.logger.Info("bose-backup: the speaker's Bose settings are back", "host", host, "files", n)
	return nil
}
