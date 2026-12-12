package main

// Bose firmware update from the app: the one-click form of the firmware update
// guide (frontend/src/fwguide.js).
//
// The route is Bose's own. Every SoundTouch serves an update page on
// :17008/update.html that takes Bose's Update_*.stu file and flashes it; Bose's
// support articles send the owner there through the speaker's setup network.
// The page answers on the home network too, so the app can do the whole thing
// for a speaker it already sees: download Bose's file for this model from Bose's
// host, check it against the size and CRC in Bose's catalogue, post it to the
// page, and wait for the speaker to come back on the new version. Verified
// 27.0.3 -> 27.0.6 on a stock Portable on 2026-10-13.
//
// Not every speaker serves the page on :17008 from the home network. A stock
// SoundTouch 10 on Bose firmware 22.0.3 does not (#2439), but its web server on
// port 80 serves the same page at /update.html; on 27.0.6 the two are the same
// 9420-byte page, "Bonjour Update", whose form posts the file to the page's own
// address in the field "filename". The app tries :17008 first and port 80
// second, and posts to whatever the page's form names.
//
// On a speaker that runs STR, :17008 is redirected to the agent on the BCO
// chassis, so the file goes to the agent's /api/agent/bose-firmware, which
// hands it on to the update page over loopback. A flash rewrites the firmware
// only: /mnt/nv, and with it STR, came back untouched in the same test.
//
// The file is kept in the user's own cache folder so a second speaker of the
// same model does not download it again. It never leaves that machine: STR does
// not mirror or redistribute a Bose image.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	wailsrt "github.com/wailsapp/wails/v2/pkg/runtime"

	"streborn-app/bosefw"
)

// FirmwareFlashResult is what the update screen shows when the flash is over.
type FirmwareFlashResult struct {
	Before string `json:"before"` // short version before, e.g. "27.0.3"
	After  string `json:"after"`  // short version the speaker reports afterwards
	Via    string `json:"via"`    // "agent" or "page"
}

// Phases of a flash, in order, as sent in "firmware:progress" events.
const (
	fwPhaseDownload = "download"
	fwPhaseVerify   = "verify"
	fwPhaseUpload   = "upload"
	fwPhaseInstall  = "install" // file is in, the speaker flashes and restarts
	fwPhaseDone     = "done"
)

// Timings of the wait after the upload. The Portable took about 50 s from
// COMPLETED to answering again on stock, about 90 s with STR.
var (
	fwRestartDownWait = 6 * time.Minute // until the speaker goes away to restart
	fwRestartUpWait   = 6 * time.Minute // until it answers again
	fwPollEvery       = 3 * time.Second
)

// fwUploadReplyWait bounds how long the update page may take to answer once
// the whole file is in. The page sometimes closes the connection without an
// answer instead; with every byte delivered that is not a failure.
var fwUploadReplyWait = 120 * time.Second

// fwDownloadPrefix is the only place a firmware file is fetched from; a var
// for tests.
var fwDownloadPrefix = "https://downloads.bose.com/"

// fwCacheDir is where downloaded Bose files are kept; a var for tests.
var fwCacheDir = func() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "streborn", "bosefw"), nil
}

// fwErrToken marks a flash error the frontend translates: the error reads
// "FW_ERR:<code>: <English detail for the log>", and fwguide.js
// (FW_ERR_TOKEN) shows the sentence for <code> in the user's language instead
// of the English text (#2439). Keep the codes in step with FW_ERR_CODES there.
const fwErrToken = "FW_ERR:"

// Error codes of a flash, see fwErrToken.
const (
	fwErrUnreachable   = "unreachable"
	fwErrAlreadyLatest = "alreadyLatest"
	fwErrTooOld        = "tooOld"
	fwErrNoFile        = "noFile"
	fwErrNoChecksum    = "noChecksum"
	fwErrDownload      = "download"
	fwErrBadFile       = "badFile"
	fwErrAgentNoPage   = "agentNoPage"
	fwErrStrTooOld     = "strTooOld"
	fwErrNoPage        = "noPage"
	fwErrUploadStopped = "uploadStopped"
	fwErrRefused       = "refused"
	fwErrNoRestart     = "noRestart"
	fwErrNotBack       = "notBack"
	// fwErrNotNext: a ladder step that is not the next one for the version
	// the speaker reports now (FlashFirmwareStep), so it is not sent.
	fwErrNotNext = "notNext"
)

// fwError is a flash error with the code the frontend translates.
type fwError struct {
	code string
	err  error
}

func (e *fwError) Error() string { return fwErrToken + e.code + ": " + e.err.Error() }
func (e *fwError) Unwrap() error { return e.err }

// fwErrf builds a coded flash error; %w in format wraps as in fmt.Errorf.
func fwErrf(code, format string, args ...any) error {
	return &fwError{code: code, err: fmt.Errorf(format, args...)}
}

// fwErrWrap gives err a code unless it already carries one.
func fwErrWrap(code string, err error) error {
	var fe *fwError
	if err == nil || errors.As(err, &fe) {
		return err
	}
	return &fwError{code: code, err: err}
}

// FlashBoseFirmware brings a speaker on the LAN to Bose's last firmware.
// force also reflashes a speaker that is already on it (used for testing; the
// app offers the update only to an outdated speaker).
func (a *App) FlashBoseFirmware(host string, force bool) (FirmwareFlashResult, error) {
	tr := newFwTrace("network")
	res, err := a.flashBoseFirmwareTraced(a.appCtx(), host, force, tr)
	// The journal line (app_fwjournal.go), so the one-click update is in the
	// diagnostic file and not only in the rolling app log.
	kind := "firmware-bose"
	if force {
		kind = "firmware-bose-forced"
	}
	a.journalFirmware(host, kind, "bose-"+latestBoseFirmware, latestBoseFirmware, res, tr, err)
	if err != nil {
		a.fwLog().Warn("bose firmware: update failed", "host", host, "err", err)
	} else {
		a.fwLog().Info("bose firmware: update done", "host", host, "before", res.Before, "after", res.After, "via", res.Via)
	}
	return res, err
}

func (a *App) flashBoseFirmware(ctx context.Context, host string, force bool) (FirmwareFlashResult, error) {
	return a.flashBoseFirmwareTraced(ctx, host, force, nil)
}

// flashBoseFirmwareTraced is flashBoseFirmware with what the journal records
// going into tr (nil: nothing).
func (a *App) flashBoseFirmwareTraced(ctx context.Context, host string, force bool, tr *fwTrace) (FirmwareFlashResult, error) {
	var res FirmwareFlashResult
	host = strings.TrimSpace(host)
	if host == "" {
		return res, fmt.Errorf("host is required")
	}
	// One writer per speaker, see boxbusy.go: a flash restarts the speaker, so
	// it must not start under a running install, update or removal, and none
	// of those may start under it.
	release, busyErr := writesInFlight.claim(host, "a firmware update")
	if busyErr != nil {
		return res, busyErr
	}
	defer release()
	fi, err := a.GetBoxFirmware(host)
	if err != nil {
		return res, fwErrf(fwErrUnreachable, "the speaker does not answer: %w", err)
	}
	if !fi.Reachable {
		return res, fwErrf(fwErrUnreachable, "the speaker does not answer")
	}
	res.Before = fi.Short
	if !fi.Outdated && !force {
		return res, fwErrf(fwErrAlreadyLatest, "the speaker already runs Bose's last firmware %s", latestBoseFirmware)
	}
	// Below 15 Bose's last file stalls on an empty progress bar or ends in a
	// restart loop (docs/FIRMWARE-UPDATE.md, section 2), whatever the guide
	// on screen offered: refuse before anything is downloaded or sent.
	if !bosefw.DirectJumpOK(fi.Firmware) {
		return res, fwErrf(fwErrTooOld, "firmware %s is too old to take Bose's last firmware in one go: it needs in-between updates first, as the firmware guide shows", fi.Short)
	}
	entries, _ := boseCatalogue.Entries(ctx)
	files := bosefw.Match(entries, fi.Model, fi.ModuleType, fi.Variant)
	if len(files) != 1 {
		return res, fwErrf(fwErrNoFile, "no single Bose file matches this speaker (%s, %s, %s): use the steps in the guide", fi.Model, fi.ModuleType, fi.Variant)
	}
	file := files[0]
	if file.Length <= 0 || file.CRC == 0 {
		return res, fwErrf(fwErrNoChecksum, "the catalogue from Bose gives no size and checksum for %s, so the app cannot check the download", file.Name)
	}
	a.fwLog().Info("bose firmware: update started", "host", host, "model", fi.Model, "moduleType", fi.ModuleType,
		"variant", fi.Variant, "from", fi.Firmware, "file", file.Name, "force", force)
	tr.setFile(file.Name, file.Length)
	tr.setPhase(fwPhaseDownload)

	path, err := a.fetchBoseFile(ctx, host, file)
	if err != nil {
		if errors.Is(err, errBoseFileMismatch) {
			return res, fwErrWrap(fwErrBadFile, err)
		}
		return res, fwErrWrap(fwErrDownload, err)
	}

	tr.setPhase("page")
	target, err := a.firmwareUploadTarget(ctx, host)
	if err != nil {
		return res, err
	}
	res.Via = target.via
	tr.setPhase(fwPhaseUpload)
	a.fwLog().Info("bose firmware: uploading", "host", host, "via", target.via, "url", target.url, "field", target.field)
	// The same "firmware:progress" events as uploadBoseFile sends on its own,
	// with the byte count going to the journal's trace as well.
	pp := a.newPhaseProgress(host, fwPhaseUpload, uploadBodySize(target.field, file.Name, file.Length))
	if err := a.uploadBoseFileWith(ctx, host, target.url, target.field, path, file.Name, tr.observe(pp.report)); err != nil {
		return res, err
	}

	tr.setPhase(fwPhaseInstall)
	a.emitFirmwareProgress(host, fwPhaseInstall, 0, 0)
	after, err := a.waitFirmwareRestart(ctx, host)
	if err != nil {
		return res, err
	}
	res.After = after
	tr.setPhase(fwPhaseDone)
	a.emitFirmwareProgress(host, fwPhaseDone, 0, 0)
	return res, nil
}

// emitFirmwareProgress sends one "firmware:progress" event. Byte progress
// inside a phase goes through transferProgress with the same event name.
func (a *App) emitFirmwareProgress(host, phase string, done, total int64) {
	if a == nil || a.ctx == nil {
		return
	}
	wailsrt.EventsEmit(a.appCtx(), "firmware:progress", map[string]any{
		"host": host, "phase": phase, "pct": -1, "done": done, "total": total,
	})
}

// phaseProgress is a transferProgress that tags its events with a phase.
type phaseProgress struct {
	app   *App
	host  string
	phase string
	tp    *transferProgress
}

func (a *App) newPhaseProgress(host, phase string, total int64) *phaseProgress {
	return &phaseProgress{app: a, host: host, phase: phase, tp: newTransferProgress(nil, "", total, host)}
}

func (p *phaseProgress) report(done int64) {
	tp := p.tp
	now := time.Now()
	pct := -1
	if tp.total > 0 {
		pct = int(done * 100 / tp.total)
	}
	if pct == tp.lastPct && now.Sub(tp.lastEmit) < 250*time.Millisecond {
		return
	}
	tp.lastEmit, tp.lastPct = now, pct
	if p.app == nil || p.app.ctx == nil {
		return
	}
	var bps int64
	if el := now.Sub(tp.start).Seconds(); el > 0 {
		bps = int64(float64(done) / el)
	}
	wailsrt.EventsEmit(p.app.appCtx(), "firmware:progress", map[string]any{
		"host": p.host, "phase": p.phase, "pct": pct, "bytesPerSec": bps, "done": done, "total": tp.total,
	})
}

// errBoseFileMismatch marks a download from Bose that is not the file the
// catalogue names (size or CRC-32).
var errBoseFileMismatch = errors.New("does not match Bose's catalogue")

// fetchBoseFile returns the local path of Bose's file, downloading it when the
// cache does not already hold a copy that matches the catalogue.
func (a *App) fetchBoseFile(ctx context.Context, host string, f bosefw.File) (string, error) {
	return a.fetchBoseFileWith(ctx, host, f, nil)
}

// fetchBoseFileWith is fetchBoseFile with the download's byte count going to
// onProgress instead of the "firmware:progress" event (the firmware ladder
// reports on its own event).
func (a *App) fetchBoseFileWith(ctx context.Context, host string, f bosefw.File, onProgress func(int64)) (string, error) {
	if !strings.HasPrefix(f.URL, fwDownloadPrefix) || strings.ContainsAny(f.Name, `/\`) {
		return "", fmt.Errorf("refusing a firmware link outside Bose's download host")
	}
	dir, err := fwCacheDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, f.Name)
	a.emitFirmwareProgress(host, fwPhaseVerify, 0, f.Length)
	want := fileFingerprint{size: f.Length, crc: f.CRC, checkCRC: true}
	if verifyFile(path, want) == nil {
		a.fwLog().Info("bose firmware: using the copy already downloaded", "file", f.Name)
		return path, nil
	}
	if onProgress == nil {
		// Made on the first byte, as before: the rate it reports counts from
		// the start of the body, not from the connection setup.
		var pp *phaseProgress
		onProgress = func(n int64) {
			if pp == nil {
				pp = a.newPhaseProgress(host, fwPhaseDownload, f.Length)
			}
			pp.report(n)
		}
	}
	crc := crc32.NewIEEE()
	n, err := fetchVerified(ctx, verifiedDownload{
		url: f.URL, dst: path, size: f.Length, source: "Bose",
		headerWait: 30 * time.Second, stallAfter: 60 * time.Second,
		sum: crc, onProgress: onProgress,
		alreadyThere: func() bool { return verifyFile(path, want) == nil },
		check: func(n int64) error {
			if n != f.Length || crc.Sum32() != f.CRC {
				return fmt.Errorf("the downloaded file %w (%d bytes, CRC %08x; expected %d bytes, CRC %08x)", errBoseFileMismatch, n, crc.Sum32(), f.Length, f.CRC)
			}
			return nil
		},
	})
	if err != nil {
		return "", err
	}
	a.fwLog().Info("bose firmware: downloaded and checked", "file", f.Name, "bytes", n)
	return path, nil
}

// fwTarget is where the update file goes and in which form field.
type fwTarget struct {
	url   string
	field string
	via   string // "agent" or "page"
}

// fwUploadField is the update page's file field, as Bose's form names it.
const fwUploadField = "filename"

// fwUpdatePageURLs lists where Bose's update page may answer on the home
// network, in the order they are tried: :17008, which Bose's own articles
// name, then port 80, where a SoundTouch 10 on 22.0.3 serves it (#2439). A var
// for tests.
var fwUpdatePageURLs = func(host string) []string {
	h := host
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	return []string{
		"http://" + net.JoinHostPort(host, "17008") + "/update.html",
		"http://" + h + "/update.html",
	}
}

// firmwareUploadTarget picks where the file goes: the agent's hand-over
// endpoint when STR runs on the speaker and the update page answers behind it,
// otherwise Bose's update page itself, on :17008 or on port 80.
func (a *App) firmwareUploadTarget(ctx context.Context, host string) (fwTarget, error) {
	if resp, err := a.boxDoTimeout(host, 8888, http.MethodGet, "/api/agent/bose-firmware", "", "", 8*time.Second); err == nil {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && strings.Contains(string(b), `"available":true`) {
			return fwTarget{url: a.baseURL(host, 8888) + "/api/agent/bose-firmware", field: fwUploadField, via: "agent"}, nil
		}
		if resp.StatusCode == http.StatusOK && strings.HasPrefix(strings.TrimSpace(string(b)), "{") {
			return fwTarget{}, fwErrf(fwErrAgentNoPage, "STR answers on the speaker, but Bose's update page behind it does not")
		}
		if resp.StatusCode == http.StatusOK {
			// An agent from before this endpoint serves its web UI for any
			// unknown path, and its port 17008 is not Bose's page any more.
			return fwTarget{}, fwErrf(fwErrStrTooOld, "STR on this speaker is too old for the firmware update from the app: update STR first")
		}
	}
	pages := fwUpdatePageURLs(host)
	for _, page := range pages {
		post, field, ok := probeUpdatePage(ctx, page)
		if !ok {
			a.fwLog().Info("bose firmware: no update page here", "host", host, "page", page)
			continue
		}
		a.fwLog().Info("bose firmware: update page found", "host", host, "page", page, "post", post, "field", field)
		return fwTarget{url: post, field: field, via: "page"}, nil
	}
	return fwTarget{}, fwErrf(fwErrNoPage, "the speaker's update page does not answer (tried %s); if STR is installed on it, update STR first", strings.Join(pages, ", "))
}

// probeUpdatePage reads the page at pageURL and, when it is Bose's update
// page, returns where its form sends the file and in which field. Bose's form
// has no action (its script posts to the page's own address), so the page's
// address is the default; an action that leads to another host is ignored.
func probeUpdatePage(ctx context.Context, pageURL string) (post, field string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return "", "", false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	// The form sits in the page's script, past several KB of styles.
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	page := string(b)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Update") {
		return "", "", false
	}
	return updateFormTarget(pageURL, page), updateFormField(page), true
}

var (
	reFormTag   = regexp.MustCompile(`(?is)<form\b[^>]*>`)
	reInputTag  = regexp.MustCompile(`(?is)<input\b[^>]*>`)
	reActionAt  = regexp.MustCompile(`(?is)\baction\s*=\s*["']([^"']*)["']`)
	reNameAt    = regexp.MustCompile(`(?is)\bname\s*=\s*["']([^"']+)["']`)
	reFileInput = regexp.MustCompile(`(?is)\btype\s*=\s*["']?file\b`)
)

// updateFormTarget is the address the page's upload form posts to.
func updateFormTarget(pageURL, page string) string {
	m := reActionAt.FindStringSubmatch(reFormTag.FindString(page))
	if m == nil || strings.TrimSpace(m[1]) == "" {
		return pageURL
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		return pageURL
	}
	to, err := base.Parse(strings.TrimSpace(m[1]))
	if err != nil || to.Scheme != base.Scheme || to.Host != base.Host {
		return pageURL
	}
	return to.String()
}

// updateFormField is the name of the page's file field, Bose's "filename"
// when the page does not say.
func updateFormField(page string) string {
	for _, in := range reInputTag.FindAllString(page, -1) {
		if !reFileInput.MatchString(in) {
			continue
		}
		if m := reNameAt.FindStringSubmatch(in); m != nil {
			return m[1]
		}
	}
	return fwUploadField
}

// uploadBoseFile posts the file the way the update page's own form does:
// multipart/form-data, in the page's file field (Bose's "filename"), Bose's
// file name unchanged (the page reads the version from it). The body is streamed with an exact length so the
// agent can pass it on without holding it.
func (a *App) uploadBoseFile(ctx context.Context, host, target, field, path, name string) error {
	return a.uploadBoseFileWith(ctx, host, target, field, path, name, nil)
}

// uploadBoseFileWith is uploadBoseFile with the byte count going to
// onProgress instead of the "firmware:progress" event (a ladder step reports
// on the ladder's own event).
func (a *App) uploadBoseFileWith(ctx context.Context, host, target, field, path, name string, onProgress func(int64)) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return err
	}
	if field == "" {
		field = fwUploadField
	}
	head, tail, ctype := multipartFrame(field, name)
	total := int64(len(head)) + st.Size() + int64(len(tail))

	uctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if onProgress == nil {
		onProgress = a.newPhaseProgress(host, fwPhaseUpload, total).report
	}
	var sent atomic.Int64
	body := io.MultiReader(bytes.NewReader(head), fh, bytes.NewReader(tail))
	counted := &countingReader{r: body, onProgress: func(n int64) {
		sent.Store(n)
		onProgress(n)
	}}
	// Same trickle guard as the agent upload (streamPostBinary): every 30 s the
	// count must have grown by a real amount while the body is still going.
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		last := int64(0)
		for {
			select {
			case <-uctx.Done():
				return
			case <-t.C:
				cur := sent.Load()
				if cur >= total {
					return
				}
				if cur-last < 64*1024 {
					cancel()
					return
				}
				last = cur
			}
		}
	}()
	req, err := http.NewRequestWithContext(uctx, http.MethodPost, target, counted)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ctype)
	req.ContentLength = total
	client := &http.Client{Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ResponseHeaderTimeout: fwUploadReplyWait,
	}}
	resp, err := client.Do(req)
	if err != nil {
		if sent.Load() >= total && ctx.Err() == nil && uploadReplyLost(err) {
			// Every byte is in; the page dropped or kept the connection without
			// answering. The restart wait decides whether it took the file.
			a.fwLog().Info("bose firmware: file sent, the update page did not answer", "host", host, "err", err)
			return nil
		}
		return fwErrf(fwErrUploadStopped, "upload to the speaker stopped after %d of %d bytes: %w", sent.Load(), total, err)
	}
	defer resp.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fwErrf(fwErrRefused, "the speaker refused the file (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(reply)))
	}
	a.fwLog().Info("bose firmware: file accepted", "host", host, "status", resp.StatusCode, "bytes", total)
	return nil
}

// uploadBodySize is the size of the request body uploadBoseFileWith sends for
// a file of fileSize bytes: the file and the form's framing around it.
func uploadBodySize(field, name string, fileSize int64) int64 {
	if field == "" {
		field = fwUploadField
	}
	head, tail, _ := multipartFrame(field, name)
	return int64(len(head)) + fileSize + int64(len(tail))
}

// uploadReplyLost reports whether err is the update page going quiet or
// closing after the body, as opposed to the upload itself failing.
func uploadReplyLost(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "connection reset") || strings.Contains(s, "EOF") ||
		strings.Contains(s, "timeout awaiting response headers") || strings.Contains(s, "forcibly closed")
}

// multipartFrame builds the multipart head and tail around one file field.
func multipartFrame(field, name string) (head, tail []byte, contentType string) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, name))
	h.Set("Content-Type", "application/octet-stream")
	_, _ = mw.CreatePart(h)
	head = append([]byte(nil), buf.Bytes()...)
	buf.Reset()
	_ = mw.Close()
	tail = append([]byte(nil), buf.Bytes()...)
	return head, tail, mw.FormDataContentType()
}

// waitFirmwareRestart waits for the speaker to go away to flash and come back,
// and returns the version it then reports.
func (a *App) waitFirmwareRestart(ctx context.Context, host string) (string, error) {
	// Two misses in a row count as gone: one slow answer from a busy speaker
	// must not be read as the restart.
	down := time.Now().Add(fwRestartDownWait)
	misses := 0
	for {
		if _, err := a.GetBoxFirmware(host); err != nil {
			misses++
			if misses >= 2 {
				break
			}
		} else {
			misses = 0
		}
		if time.Now().After(down) {
			return "", fwErrf(fwErrNoRestart, "the speaker took the file but did not restart; leave it powered for a few minutes and check its version")
		}
		if err := sleepCtx(ctx, fwPollEvery); err != nil {
			return "", err
		}
	}
	a.fwLog().Info("bose firmware: speaker is restarting", "host", host)
	up := time.Now().Add(fwRestartUpWait)
	for {
		// Right after the restart :8090/info answers before it lists the
		// components, so an answer without a version is not "back" yet.
		if fi, err := a.GetBoxFirmware(host); err == nil && fi.Reachable && fi.Short != "" {
			return fi.Short, nil
		}
		if time.Now().After(up) {
			return "", fwErrf(fwErrNotBack, "the speaker has not come back after its restart yet; leave it powered, it may still be installing")
		}
		if err := sleepCtx(ctx, fwPollEvery); err != nil {
			return "", err
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// fwLog is the app logger, or slog's default before startup and in tests.
func (a *App) fwLog() *slog.Logger {
	if a != nil && a.logger != nil {
		return a.logger
	}
	return slog.Default()
}
