// Over-the-air agent update for the desktop app: read the box's current agent
// version, push the embedded ARM binary, and bring the box back cleanly. The
// HTTP path (/api/agent/update) is used where the STR webui is reachable; the
// SSH path is the fallback for Series-I boxes whose only LAN-reachable HTTP
// listener is Bose's SoftwareUpdate with its 1.5 KB POST cap. The stick is
// refreshed (mount + fsck + binary copy) before the reboot so the NAND boot
// sync does not revert the box to the pre-OTA binary.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"streborn-app/agentbin"

	"github.com/JRpersonal/streborn/discovery"
	"github.com/JRpersonal/streborn/sticksetup"
	"github.com/JRpersonal/streborn/versioncmp"
)

// BoxAgentVersion queries the box's Stick Agent version.
// Returns {version, build}. Uses boxDo so it tries BOTH agent ports (:8888 and
// the :17008 redirect) with the self-healing cache, instead of forcing one port.
// This matters on rhino ST10s where the Bose firewall blocks :8888: the version
// probe (and the box-update banner) would otherwise read the box as unreachable
// even when its agent answers on the alternate port.
//
// After an update, the port that update went through is asked first on every
// call (postOTAPort). The port cache cannot do that job: a rebooting box fails
// the first probe, the failure evicts the cache, and from then on the caller's
// port decides the order. A record still carrying :17008 (or the stock :8090,
// which maps to :17008) then makes every poll of a SoundTouch 10 spend a full
// timeout on the port its firewall drops before trying the one that will
// answer.
func (a *App) BoxAgentVersion(host string, port int) (map[string]string, error) {
	if p, ok := a.postOTAPort(host); ok {
		port = p
	}
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/agent/version", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	a.noteSpeakerUptime(host, out["uptimeSec"])
	return out, nil
}

// errSpeakerNewerThanApp is what UpdateBoxAgent returns when the speaker's
// agent is newer than the agent embedded in this app: pushing would downgrade
// the speaker (#1154). The text is shown to the user as the update failure.
var errSpeakerNewerThanApp = errors.New("the speaker already runs a newer STR than this app; update the app first")

// errPiSpeakerUpdate is UpdateBoxAgent's refusal for the STR Raspberry Pi
// speaker: it is updated on the Pi itself, and the desktop app must not push
// a stick agent, stick refresh, or Spotify engine to it.
var errPiSpeakerUpdate = errors.New("the speaker is a Raspberry Pi; update STR on the Pi itself")

// agentDowngradeRefused reports whether an OTA from an app at appVer onto a
// speaker running boxVer must be refused because it would downgrade the
// speaker. Only the numeric version is compared (an equal version may be
// re-pushed as a repair). An unknown speaker version, or an unstamped dev
// build reporting the default "1.0.0", never blocks.
func agentDowngradeRefused(appVer, boxVer string) bool {
	appVer, boxVer = strings.TrimSpace(appVer), strings.TrimSpace(boxVer)
	if appVer == "" || boxVer == "" || strings.TrimPrefix(appVer, "v") == "1.0.0" {
		return false
	}
	if len(versioncmp.Parts(appVer)) == 0 || len(versioncmp.Parts(boxVer)) == 0 {
		return false
	}
	return versioncmp.Less(appVer, boxVer)
}

// recordNANDHeadroom logs the box's writable-volume headroom to the OTA journal
// before a push. The agent reports nandFreeBytes/nandTotalBytes from /api/agent/
// version (added 2026-06-24); a box on an older agent simply omits them, in which
// case we note "unknown". Best-effort and non-blocking: it never fails the OTA.
// need is the raw binary size (compression-credited via nandNeedCompressed), so
// the journal shows whether the second copy the atomic write requires can fit.
func (a *App) recordNANDHeadroom(host string, port int, need int64) {
	ver, err := a.BoxAgentVersion(host, port)
	if err != nil {
		a.recordOTA(host, "nand: headroom unknown (version read failed: "+err.Error()+")")
		return
	}
	free, total := ver["nandFreeBytes"], ver["nandTotalBytes"]
	if free == "" && total == "" {
		a.recordOTA(host, "nand: headroom unknown (agent predates the disk-usage report)")
		return
	}
	freeN, _ := strconv.ParseInt(free, 10, 64)
	a.recordOTA(host, nandHeadroomLine(free, total, freeN, need))
}

// nandHeadroomLine words the journal's headroom line. It names the figure the
// gate actually compares (the compression-credited on-flash need) next to the
// raw binary size. Until 2026-11-15 it printed only the raw size as "need", so
// "free=20900000B need=19660960B -> ok" read like 1.2 MB of headroom on a
// speaker that had more than 6 MB to spare.
func nandHeadroomLine(free, total string, freeN, rawNeed int64) string {
	onFlash := nandNeedCompressed(rawNeed)
	fits := "ok"
	if !nandFits(freeN, 0, onFlash) {
		fits = "TIGHT (a second copy for the atomic write may not fit)"
	}
	head := ""
	if freeN > 0 {
		head = fmt.Sprintf(", headroom=%dB", freeN-onFlash)
	}
	return fmt.Sprintf("nand: free=%sB total=%sB binary=%dB on-flash need=%dB (compression-credited, the figure the gate compares%s) -> %s",
		free, total, rawNeed, onFlash, head, fits)
}

// nandFits is the single "will it fit on the box's writable volume" decision
// behind every app-side OTA space check (agent-write headroom journal, the
// sidecar push gate, the pre-reboot staging gate). Deliberately fail-open: a
// box that reports no usable free figure (freeBytes <= 0 after the ParseInt
// of a missing/garbled nandFreeBytes) never blocks an operation, because
// older agents simply do not report the field. reclaimableBytes is space the
// write itself frees before it lands (the present engine dropped by the
// agent's sidecar reclaim cascade); needBytes already includes the caller's
// margin and MUST come through nandNeedCompressed (raw sizes over-refuse,
// see there).
// agentUploadAttempts is how often the agent binary is offered over HTTP before
// the flow reaches for SSH or gives up.
//
// The write on the box is atomic: the bytes go to a .new file which is then
// renamed over the live binary. That last step can fail for reasons that have
// nothing to do with this attempt, and a donor's SoundTouch 20 showed one
// (2026-08-11): "rename /mnt/nv/streborn/bin/streborn-armv7l.new ...: no such
// file or directory", on a box with 21 MB free. He retried by hand and it went
// through. A flow that gives up where the owner succeeds by pressing the same
// button again is doing less than the person in front of it.
//
// Only a clean server-side error is retried. A mid-upload connection drop keeps
// its SSH fallback, and a refusal (4xx, e.g. the LAN guard) is an answer, not an
// accident, so repeating it would only waste the owner's time.
const agentUploadAttempts = 3

// uploadAgentWithRetries pushes the agent over HTTP, retrying a server-side
// failure. Returns whether the whole body reached the box on the last attempt.
func (a *App) uploadAgentWithRetries(host string, port int, bin []byte) (bodySent bool, err error) {
	packed := a.packForSpeaker(host, port, bin)
	for attempt := 1; ; attempt++ {
		if packed != nil {
			bodySent, err = a.updateAgentPacked(host, port, packed)
			if err == nil || errors.Is(err, errSpeakerBusy) || !isCleanHTTPReject(err) {
				return bodySent, err
			}
			// Whatever the speaker did not like about it, the plain binary is
			// the way every agent knows.
			a.recordOTA(host, fmt.Sprintf("the speaker did not take the packed update (%v), sending it unpacked", err))
			a.logger.Info("update agent: packed upload refused, sending the plain binary", "host", host, "err", err)
			packed = nil
		}
		bodySent, err = a.updateAgentViaHTTP(host, port, bin)
		if err == nil || attempt >= agentUploadAttempts || errors.Is(err, errSpeakerBusy) || !isRetryableAgentWriteErr(err) {
			return bodySent, err
		}
		a.recordOTA(host, fmt.Sprintf("upload attempt %d of %d failed on the box (%v), trying again",
			attempt, agentUploadAttempts, err))
		a.logger.Info("update agent: retrying the upload after a box-side write failure",
			"host", host, "attempt", attempt, "err", err)
		time.Sleep(time.Duration(attempt) * 4 * time.Second)
	}
}

// errSpeakerBusy is what an update ends with when another one is running on the
// speaker: it is being received or written, took this one's place, or has just
// restarted the speaker. Nothing more is sent then, and nothing goes over SSH,
// which can restart the speaker while its storage holds half an agent. The
// token keeps the window from opening a fault report for it (boxbusy.go).
var errSpeakerBusy = errors.New(errBoxBusyToken + " another update is running on this speaker. Leave it plugged in, wait a few minutes and look at its version before you start the update again")

// speakerBusyCode is the code in the agent's refusal (internal/webui,
// agentWriteRefusal).
const speakerBusyCode = "agent-write-busy"

// How long an update waits for a busy speaker, and how often it asks. Long
// enough for a copy the speaker is writing (5 to 10 s) and for a dead upload to
// be given up (uploadStallLimit in the agent, 60 s). Variables for the tests.
var (
	speakerBusyWait  = 90 * time.Second
	speakerBusyEvery = 10 * time.Second
)

// uploadWaitingForBusy is uploadAgentWithRetries for a speaker that may be busy
// with an update already. It waits for that a short while and goes on only when
// the speaker comes out of it as it went in (before is the version answer the
// update started from, or the first one read here). A speaker that comes back
// with this very build is done; everything else is errSpeakerBusy. An upload
// that broke off is not repeated: once the speaker has let go of it, its own
// error comes back, and the caller can use SSH.
func (a *App) uploadWaitingForBusy(host string, port int, bin []byte, before map[string]string) (bodySent bool, err error) {
	// The port the preflight proved: one missed question below drops it from
	// the cache, and the upload must not go to the record's port then.
	port = a.agentPortInUse(host, port)
	var end time.Time // of the wait, once there is one
	wasBusy := false
	// Stick, engine and preflight took their time since before was read, and
	// another update can have come and gone in it.
	compare := before != nil
	var dropped error
	for {
		// Asked first: a refusal in the middle of the body can reach this side
		// as a dropped connection instead of an answer.
		busy, now := a.speakerWritesAgent(host, port, wasBusy)
		if before == nil {
			before = now
		}
		if !busy {
			compare = wasBusy || compare && now != nil
			if compare && runsThisBuild(now, before, bin) {
				a.recordOTA(host, "the speaker runs this build by now; nothing sent")
				return true, nil
			}
			if compare && !sameAgentAsBefore(before, now) {
				a.recordOTA(host, "another update came first, the speaker answers as "+describeAgentReading(now)+"; nothing sent")
				return false, errSpeakerBusy
			}
			if dropped != nil {
				return false, dropped
			}
			bodySent, err = a.uploadAgentWithRetries(host, port, bin)
			if err == nil || bodySent && !errors.Is(err, errSpeakerBusy) {
				return bodySent, err
			}
			if !errors.Is(err, errSpeakerBusy) {
				if busy, _ = a.speakerWritesAgent(host, port, wasBusy); !busy {
					return false, err
				}
				dropped = err
			}
		}
		if !wasBusy {
			wasBusy = true
			end = time.Now().Add(speakerBusyWait)
			a.recordOTA(host, "the speaker is busy with an update already; waiting for it")
			a.logger.Info("update agent: the speaker is busy with an update already, waiting", "host", host, "limitSec", int(speakerBusyWait.Seconds()))
		}
		if time.Now().Add(speakerBusyEvery).After(end) {
			return false, errSpeakerBusy
		}
		select {
		case <-a.appCtx().Done():
			return false, errSpeakerBusy
		case <-time.After(speakerBusyEvery):
		}
	}
}

// sameAgentAsBefore reports whether now comes from the speaker before came from,
// on the same agent. The update that was waited for can have restarted it with
// another one, or another speaker holds the address by now. The failed-swap mark
// may differ: the agent rewrites it when it has tried again itself.
func sameAgentAsBefore(before, now map[string]string) bool {
	if before == nil || now == nil {
		return false
	}
	return !identityFrom(before).contradicts(now) &&
		now["version"] == before["version"] && now["build"] == before["build"] &&
		now["agentRunningSha256"] == before["agentRunningSha256"]
}

// runsThisBuild reports whether the speaker came out of the wait with exactly
// the agent in bin, on its storage and not only in memory.
func runsThisBuild(now, before map[string]string, bin []byte) bool {
	running := now["agentRunningSha256"]
	if running == "" || running == before["agentRunningSha256"] || swapFailed(now) != "" || identityFrom(before).contradicts(now) {
		return false
	}
	sum := sha256.Sum256(bin)
	return strings.EqualFold(running, hex.EncodeToString(sum[:]))
}

// speakerWritesAgent asks the agent whether it, or its swap helper, is writing
// the agent on its storage right now, and returns the answer it read. An agent
// that does not know the field is not. silent is the verdict for a speaker that
// does not reply.
func (a *App) speakerWritesAgent(host string, port int, silent bool) (bool, map[string]string) {
	v, err := a.BoxAgentVersion(host, port)
	if err != nil {
		return silent, nil
	}
	return v["agentWriteBusy"] == "true", v
}

// agentServerSideErr matches the 5xx status streamPostBinary puts in front of
// an agent's refusal.
var agentServerSideErr = regexp.MustCompile(`status 5\d\d`)

// streamedUploadMinVersion is the first agent that streams an upload to disk.
// Older ones collect the whole body in RAM (growth-doubling ReadAll), and the
// speaker's watchdog reboots it under an agent- or engine-sized push, so they
// are updated over SSH and never handed the engine before the reboot.
const streamedUploadMinVersion = "v0.9.26"

// isRetryableAgentWriteErr reports whether the agent answered with a server-side
// error, which is the class worth offering again.
func isRetryableAgentWriteErr(err error) bool {
	if err == nil {
		return false
	}
	return agentServerSideErr.MatchString(err.Error())
}

func nandFits(freeBytes, reclaimableBytes, needBytes int64) bool {
	if freeBytes <= 0 {
		return true
	}
	return freeBytes+reclaimableBytes >= needBytes
}

// ubifsCompressedFraction is the compression credit the app-side space gates
// apply before comparing a binary against the box's reported free space.
// UBIFS on the speakers compresses transparently (LZO; measured ~1.5-1.6x on
// Go binaries, live-calibrated 2026-07-10), so a write lands on flash at
// roughly 55-65% of its logical size — while the free figure UBIFS reports
// via statfs/df is deliberately PESSIMISTIC (it assumes incompressible data
// so df never over-reports). Gating the raw size against that pessimistic
// free refused engine pushes that would actually land: agent plus engine
// already fit a 26.7 MB ST20 NAND. 0.7 stays above the measured ratio for
// safety.
const ubifsCompressedFraction = 0.7

// nandNeedMargin is the small fixed headroom nandNeedCompressed adds on top
// of the compression-credited footprint: UBIFS metadata plus slack for the
// brief window where an atomic write's temp copy overlaps the rename.
const nandNeedMargin = 1024 * 1024

// nandNeedCompressed converts a raw (uncompressed) byte count into the NAND
// footprint the space gates compare against the box's reported free figure:
// the compression-credited size plus a fixed margin. Every app-side gate must
// derive its need through this helper — the agent-side write is the
// authoritative check (it sees the real volume), so these gates are only a
// cheap pre-filter that must refuse none but the clearly hopeless pushes.
func nandNeedCompressed(rawLen int64) int64 {
	return int64(float64(rawLen)*ubifsCompressedFraction) + nandNeedMargin
}

// engineCompressedFraction is the compression credit for the Spotify engine
// alone. The general 0.7 is a guess that has to hold for any file; the engine
// has been measured. Two SoundTouch 20 (scm, 27.4 MB volume) on v1.5.6,
// 2026-11-11: 12,455,936 B reported free without the engine, 3,559,424 B with
// it, so the 16,580,792 B engine took 8.9 MB of the reported figure, a ratio
// of 0.54 (0.56 on a SoundTouch 30 in July). At 0.7 the gate asked for
// 12,655,130 B and refused the engine on the first of those speakers by
// 199 kB, with more than 3 MB to spare, and every agent release takes
// another ~75 kB off that free figure, so each release pushed more of the
// small-volume speakers below the line. 0.6 stays above both measurements.
const engineCompressedFraction = 0.6

// engineNeedCompressed is nandNeedCompressed for the Spotify engine: the
// free space an engine delivery asks for on a speaker that has no engine, or
// whose old engine is credited separately (reclaimableEngineBytes). Only the
// engine-only gates use it (the delivery over HTTP and the engine push over
// SSH); the agent update and the pre-reboot staging keep the general figure.
func engineNeedCompressed(rawLen int64) int64 {
	return int64(float64(rawLen)*engineCompressedFraction) + nandNeedMargin
}

// sshEngineNeedKB is engineNeedCompressed in df's kB, for the engine push
// over SSH, so both routes ask the same for the same file.
func sshEngineNeedKB(rawLen int64) int64 {
	return (engineNeedCompressed(rawLen) + 1023) / 1024
}

// reclaimableEngineBytes is how much NAND the agent's sidecar write frees
// before the new engine lands: a present engine is dropped first (the
// reclaim cascade), so gating on the raw free figure alone would refuse an
// engine UPDATE on a tight box forever even though the swap fits. An agent
// that predates the size report gets embeddedEngineSize as the estimate
// (engine builds differ only marginally in size).
func reclaimableEngineBytes(ver map[string]string, embeddedEngineSize int64) int64 {
	if ver["goLibrespot"] != "present" {
		return 0
	}
	if sz, err := strconv.ParseInt(ver["goLibrespotSizeBytes"], 10, 64); err == nil && sz > 0 {
		return sz
	}
	return embeddedEngineSize
}

// StoragePreflight is the answer to "is this speaker's storage too tight for
// the agent update", plus the numbers the confirmation dialog shows and the
// foreign-software fields it names. It exists so the dialog RENDERS a verdict
// instead of computing a second one.
//
// Until 2026-08-23 the frontend re-derived this in JavaScript and got it wrong
// twice. It compared the RAW embedded agent size against the box's free
// figure, so a user was told his update "needs about 13.9 MB" when the
// compression-credited need (nandNeedCompressed) is about 10.7 MB, and he was
// left hunting for 3 MB that were never required (screenshot, 2026-08-22). And
// its engine credit only counted goLibrespotSizeBytes, so a speaker whose agent
// is too old to report that field got zero reclaim credit and was called tight
// even with a full engine sitting on it, ready to be dropped by the reclaim
// cascade. Both differences are gone by construction now: this is the same
// nandFits/nandNeedCompressed/reclaimableEngineBytes trio every other app-side
// space gate goes through.
type StoragePreflight struct {
	// Tight is the only verdict. False means "do not warn", including every
	// unknown case (nandFits fails open).
	Tight bool `json:"tight"`
	// FreeBytes is what the box reported, verbatim, so the dialog shows the
	// speaker's own figure and not a derived one.
	FreeBytes int64 `json:"freeBytes"`
	// NeedBytes is the compression-credited footprint of the update, i.e. what
	// the write really costs the volume, not the size of the binary in the app.
	NeedBytes int64 `json:"needBytes"`
	// ReclaimableBytes is the headroom the update frees before it needs it (a
	// present engine). Carried for the OTA journal and for support questions
	// about why a seemingly tight box was not warned about.
	ReclaimableBytes int64 `json:"reclaimableBytes"`
	// ConflictingMod and ForeignDirs are passed through untouched from the
	// agent's version report so the dialog can name the other SoundTouch
	// software with ONE round trip. The name mapping stays in the frontend
	// (foreignSoftwareLabel), which is where the display table lives.
	ConflictingMod string `json:"conflictingMod,omitempty"`
	// ForeignCloudURL: the speaker is set to ask a non-stock Bose cloud address
	// (a leftover from a rival mod), so STR's redirect never catches it (#986).
	ForeignCloudURL string `json:"foreignCloudURL,omitempty"`
	ForeignDirs     string `json:"foreignDirs,omitempty"`
}

// storagePreflight is the pure decision behind BoxStoragePreflight, kept
// separate from the HTTP read so the field shapes agents actually send are
// testable.
//
// agentLen <= 0 is the dev build with the empty go:embed stub: there is no
// binary to push, so nothing is tight (the same guard agentbin.Available()
// gives the rest of the app). Note the asymmetry that comes with it: on a dev
// build engineLen is a 0-byte stub too, so the reclaim fallback for old agents
// contributes nothing and a dev build can read TIGHTER than a release build.
// That is inherent to running without the embeds, not a bug to chase.
func storagePreflight(ver map[string]string, agentLen, engineLen int64) StoragePreflight {
	pf := StoragePreflight{
		ConflictingMod:  ver["conflictingMod"],
		ForeignCloudURL: ver["foreignCloudURL"],
		ForeignDirs:     ver["foreignDirs"],
	}
	// Same ParseInt-and-ignore-the-error sequence as every other gate: a
	// missing or garbled nandFreeBytes lands on 0, which nandFits reads as
	// "unknown, do not block".
	pf.FreeBytes, _ = strconv.ParseInt(ver["nandFreeBytes"], 10, 64)
	if agentLen <= 0 {
		return pf
	}
	pf.NeedBytes = nandNeedCompressed(agentLen)
	pf.ReclaimableBytes = reclaimableEngineBytes(ver, engineLen)
	pf.Tight = !nandFits(pf.FreeBytes, pf.ReclaimableBytes, pf.NeedBytes)
	return pf
}

// BoxStoragePreflight reads the box's agent version and returns the storage
// verdict for the update confirmation dialog. The caller swallows the error:
// a speaker that cannot be asked keeps the fail-open contract of every other
// space gate and is never blocked from updating.
func (a *App) BoxStoragePreflight(host string, port int) (StoragePreflight, error) {
	ver, err := a.BoxAgentVersion(host, port)
	if err != nil {
		return StoragePreflight{}, err
	}
	return storagePreflight(ver, int64(len(agentbin.Bytes())), int64(len(agentbin.GoLibrespotBytes()))), nil
}

// errInsufficientNAND marks a push refused by the NAND space gate. Free
// space cannot change within an OTA's retry window, so retry loops stop on
// it instead of backing off and re-asking a question whose answer stays no.
var errInsufficientNAND = errors.New("insufficient NAND space")

// nandFullError is the typed form of errInsufficientNAND: the speaker refused
// a write for lack of space, with the figures when they are known. It is
// returned wherever that verdict is reached (the app-side sidecar gate, the
// agent answering HTTP 507, the SSH upload preamble's df refusal) so callers
// ask errors.Is(err, errInsufficientNAND) instead of matching "507",
// "insufficient nand" or "no space" in the text. Error() keeps the texts
// those matches used to see: the install verify and the update still match
// them (spaceRefusal in otaorchestrate.go, which wants "status 507" as a
// status, not three digits inside a port number: #1768), and a 507 reply keeps its
// "status 507: <body>" form, which the retry and connection-drop classifiers
// key on ("status ").
type nandFullError struct {
	// free, reclaimable and need are bytes; all zero when unknown (a 507 from
	// the agent names them in its body, not in a form worth parsing).
	free, reclaimable, need int64
	// status is the HTTP status the agent answered, 0 off the HTTP path.
	status int
	// detail is the agent's reply body, or the SSH path's context.
	detail string
}

func (e *nandFullError) Error() string {
	if e.status != 0 {
		return fmt.Sprintf("status %d: %s", e.status, e.detail)
	}
	s := errInsufficientNAND.Error()
	if e.need > 0 {
		s += fmt.Sprintf(" (free=%d reclaimable=%d need=%d)", e.free, e.reclaimable, e.need)
	}
	if e.detail != "" {
		s += ": " + e.detail
	}
	return s
}

// Is makes errors.Is(err, errInsufficientNAND) true for every nandFullError.
func (e *nandFullError) Is(target error) bool { return target == errInsufficientNAND }

// httpReplyMeansNANDFull reports whether an agent's non-2xx reply is the
// speaker refusing for space: a 507, or (an older agent) a 5xx whose body
// names the condition. This is the one place the reply text is matched; from
// here on the verdict travels as a nandFullError.
func httpReplyMeansNANDFull(status int, body string) bool {
	if status == http.StatusInsufficientStorage {
		return true
	}
	low := strings.ToLower(body)
	return strings.Contains(low, "insufficient nand") || strings.Contains(low, "no space")
}

// UpdateBoxAgent ships the embedded ARM binary to the speaker. Preferred
// path is HTTP POST to /api/agent/update on host:port — but only when a
// preflight confirms STR's agent really answers there. On Series-I boxes
// (scm/spotty, taigan) where the LD_PRELOAD shim has not hijacked
// SoftwareUpdate's :17008 listener, that port belongs to Bose's own
// SoftwareUpdate HTTP service. Its work buffer is 1.5 KB, and the 10 MB
// agent binary returns "Request Too Large" (verified live 2026-05-30 on
// a scm/spotty ST20 diagnostic bundle — see [[bose-http-buffer]]).
//
// On preflight failure we fall back to SSH: stream the binary via stdin
// into /mnt/nv/streborn/bin/streborn-armv7l.new, size-verify, atomic-
// rename, SIGTERM the running agent. run.sh's boot watchdog respawns it
// from the new file within seconds.
func (a *App) UpdateBoxAgent(host string, port int) (err error) {
	release, busyErr := writesInFlight.claim(host, "an update")
	if busyErr != nil {
		a.recordOTA(host, "start: refused, "+busyErr.Error())
		return busyErr
	}
	defer release()
	// Check the speaker's version first: a Raspberry Pi speaker takes its
	// updates on the Pi itself, and must be refused before any stick, sidecar,
	// or upload work starts (and even when this build has no embedded binary).
	ver, verr := a.BoxAgentVersion(host, port)
	if verr == nil && strings.EqualFold(strings.TrimSpace(ver["piSpeaker"]), "true") {
		a.recordOTA(host, "start: refused, the speaker is a Raspberry Pi; update STR on the Pi itself")
		return errPiSpeakerUpdate
	}
	bin := agentbin.Bytes()
	if len(bin) == 0 {
		a.recordOTA(host, "start: aborted, no embedded agent binary in this build")
		return fmt.Errorf("no embedded stick binary available")
	}
	a.recordOTA(host, fmt.Sprintf("start: port=%d bytes=%d app=%s build=%s", port, len(bin), appVersion, appBuild))
	// Never push an older agent over a newer one. The frontend only offers a
	// speaker update when the app is newer, but an older app on a second
	// computer (#1154) must not be able to downgrade a speaker through any
	// other path either. Refused before anything touches the speaker. A failed
	// version read does not block: the guard is defense in depth, and the
	// pre-v0.9.26 SSH detour below needs the same read anyway.
	if verr == nil {
		if bv := strings.TrimSpace(ver["version"]); agentDowngradeRefused(appVersion, bv) {
			a.recordOTA(host, "start: refused, speaker runs agent "+bv+", newer than this app's "+appVersion+"; update the app first")
			return errSpeakerNewerThanApp
		}
	}
	// Remember which port this update talks to the box on, so the post-OTA
	// version poll asks that port first (see otaverify.go). The caller's port
	// is the first guess; the preflight below replaces it with the proven one.
	a.rememberOTAPort(host, a.agentPortInUse(host, port))
	// Record the box's NAND headroom before the push so a "no space left on
	// device" failure is diagnosable from the journal (the ~31 MB writable volume
	// must hold a second ~10 MB copy during the atomic write). Older agents do not
	// report these fields; absent means "unknown", never blocks the OTA. The agent
	// also embeds a full inventory in the failure error itself (#ST30, 2026-06-24).
	a.recordNANDHeadroom(host, port, int64(len(bin)))
	// Record the final outcome to the persistent OTA journal so an update-failure
	// report is diagnosable even if the user exports the diagnostic in a later
	// session: str.log is rotated away on the next launch, this journal is not.
	//
	// v0.9.7: the old single "no error" line read as success even when the box
	// was unreachable over HTTP AND SSH — a dead box's ota-history then ended
	// on an apparent success (#381/#119 forensics). The upload phase now
	// journals what it actually knows, and the frontend's version poll writes
	// the real end-to-end verdict via RecordOTAOutcome/ClassifyOTAResult.
	// p carries the outcome note: what an exit that could not confirm the
	// upload has to say in place of the default line (agentPush.unconfirmed).
	p := &agentPush{a: a, host: host, port: port, bin: bin, before: ver}
	defer func() {
		switch {
		case err != nil:
			a.recordOTA(host, "outcome: reported failure: "+err.Error())
			// The stick refresh asked the speaker to open SSH, and what closes it
			// again is this update's own reboot. There is no reboot now, so take
			// it back. A speaker the user deliberately opted in stays open; the
			// agent decides that, not us.
			a.closeAgentSSH(host, port)
			// The attempt failed before anything landed on the box, so the
			// post-OTA pin's premise is gone; keeping it would annotate the
			// box as mid-update for the full grace window (#775).
			// Not when another update is running: its restart is still to come.
			if !errors.Is(err, errSpeakerBusy) {
				a.clearPostOTA(host)
				a.forgetOTAVerify(host)
			}
		case p.outcomeNote != "":
			a.recordOTA(host, "outcome: "+p.outcomeNote)
		default:
			a.recordOTA(host, "outcome: upload accepted; success is decided by the version poll (a later outcome line records its verdict)")
		}
	}()
	// Refresh the USB stick BEFORE the OTA push, while the box is still fully up.
	// The push reboots the box ~1s after the binary swap (updateAgentViaSSH), and
	// doing the stick write afterwards raced that reboot: the going-down
	// filesystem failed the write mid-set with an "Input/output error" (live
	// 2026-06-11), so the stick kept its old files and the next boot's
	// stick->NAND sync reverted the freshly OTA'd binary. Done first, the stick
	// carries the new file set before the reboot, so the boot-sync keeps NAND on
	// the new version. Best-effort: a stick failure does not block the OTA. The
	// post-OTA discovery pin is set here too so it covers the whole window.
	a.notePostOTA(host)
	a.refreshStick(host, port)
	// Remember the multiroom group this speaker is in BEFORE the push, because
	// the reboot two steps down wipes the firmware zone and nothing else in the
	// flow would know a group had ever existed (otazonerestore.go).
	a.noteZoneBeforeOTA(host, port)

	// Which chassis this is, from the speaker's own /info, remembered for the
	// verdict at the end of the verify window (a coprocessor speaker that hung
	// in its restart answers nothing by then). A fresh update starts with no
	// unplug advice on record.
	unplugAdviceLedger.Delete(host)
	chassis, chassisWhy := a.readChassis(host)

	// Phase zero: an agent older than v1.3.0 on the coprocessor Wi-Fi chassis
	// ends every update with a box reboot that this chassis often does not
	// come back from. Go around it: SSH, then restart only the agent
	// (ota_oldbco.go). Ahead of the pre-v0.9.26 detour below, whose SSH path
	// reboots as well. A failure there falls through to the normal path.
	if verr == nil && p.restartOnlyOldBCOAgent(ver, chassis, chassisWhy) {
		return nil
	}

	// Phase one: an agent too old to survive the HTTP push gets the update
	// over SSH. A failure there falls through to the normal path.
	if verr == nil && p.oldAgentViaSSH(ver) {
		return nil
	}

	// Deliver the go-librespot Spotify sidecar BEFORE the agent binary push, and
	// copy everything onto the box so it reboots exactly once with all files
	// already in place — no post-reboot re-install (better UX). The agent binary
	// push reboots the box ~1.5 s after its reply, so the sidecar must be on disk
	// before that. When the box already runs a sidecar-capable agent we stage AND
	// verify the sidecar here, retrying transient drops, and only then push the
	// rebooting binary. The historical reason the sidecar shipped only via the
	// stick->NAND boot sync was that an OTA-only box (e.g. a SoundTouch 30 whose
	// USB port underpowers the stick) had a synced login but no engine, so
	// Spotify silently never played (#45/#105). A box still on a pre-v0.8.22 agent
	// has no /api/agent/sidecar endpoint and cannot be staged over HTTP at all;
	// that one-time transition is the only case left to the post-OTA
	// EnsureSpotifyEngine re-delivery (#240). Best-effort: a sidecar problem must
	// never block the (more important) agent update.
	a.stageSidecarBeforeReboot(host, port)

	// Phase two: the preflight, which settles the update by itself when it
	// fails (SSH instead, or no route at all).
	if done, perr := p.preflightOrSSH(); done {
		return perr
	}
	// Phase three: the upload, with SSH behind it.
	return p.uploadOrSSH()
}

// agentPush is one UpdateBoxAgent call past its preamble: the speaker, the
// binary, and the three phases that deliver it. Each phase logs and journals
// exactly what UpdateBoxAgent did when they were one function.
type agentPush struct {
	a    *App
	host string
	port int
	bin  []byte
	// before is the version answer the update started from, nil without one.
	before map[string]string
	// outcomeNote, when set, is the journal's outcome line for a call that
	// returns nil without knowing the upload landed.
	outcomeNote string
}

// unconfirmed is the one exit for a push that ends without an error and
// without proof: nothing failed cleanly, so the caller's version poll decides.
// It logs why, sets the journal's outcome line to an UNCONFIRMED one that
// cannot be read as a success, and returns nil for UpdateBoxAgent to return.
func (p *agentPush) unconfirmed(what, logMsg string, logArgs ...any) error {
	p.a.logger.Info(logMsg, logArgs...)
	p.outcomeNote = "UNCONFIRMED: " + what + " — this line is NOT a success"
	return nil
}

// oldAgentViaSSH is the detour for an agent that predates the streamed upload
// path. It reports whether the update was delivered over SSH; false means the
// agent is not that old, or the detour failed and the normal path runs.
//
// Pre-v0.9.26 agents cannot SURVIVE the HTTP push: they collect an upload
// via growth-doubling ReadAll, so the ~13.6 MB agent body peaks near 27 MB
// of RAM and the box's watchdog reboots the SPEAKER mid-receive or
// mid-apply. Field case 2026-08-18: an ST20 on v0.9.14 looped forever -
// upload, crash, reboot, still old, app correctly re-offers, repeat. For
// those agents the update goes over SSH instead: ask the OLD agent to open
// sshd via its tiny /api/agent/enable-ssh POST (present since long before
// v0.9.14; costs no memory), then stream the binary to NAND over SSH with
// the old agent's dying upload path never involved. The sshd marker lives
// in tmpfs, so SSH closes itself again on the post-swap reboot. Any
// failure here falls through to the normal HTTP path, which is exactly
// today's behaviour - this detour can only improve things.
func (p *agentPush) oldAgentViaSSH(ver map[string]string) bool {
	a, host, port, bin := p.a, p.host, p.port, p.bin
	bv := strings.TrimSpace(ver["version"])
	if bv == "" || !versioncmp.Less(bv, streamedUploadMinVersion) {
		return false
	}
	a.recordOTA(host, "agent "+bv+" predates the streamed upload path ("+streamedUploadMinVersion+"): updating over SSH, the old agent dies receiving large HTTP bodies")
	a.logger.Info("update agent: old agent, using SSH instead of the HTTP push", "host", host, "agent", bv)
	a.enableAgentSSH(host, port)
	sshErr := a.updateAgentViaSSH(host, bin)
	if sshErr == nil {
		a.logger.Info("update agent: SSH-OTA for old agent succeeded", "host", host, "bytes", len(bin))
		return true
	}
	a.recordOTA(host, "old-agent SSH update failed, falling back to the HTTP path: "+sshErr.Error())
	a.logger.Warn("update agent: SSH-OTA for old agent failed, falling back to HTTP", "host", host, "err", sshErr)
	return false
}

// preflightOrSSH asks whether STR's agent really answers on the port. When it
// does, done is false and the upload is next. When it does not, the update is
// settled here and done is true: delivered over SSH (nil), refused because
// this computer has no network route (the preflight's error), deferred to the
// version poll (nil, UNCONFIRMED), or failed on both paths.
func (p *agentPush) preflightOrSSH() (done bool, err error) {
	a, host, port, bin := p.a, p.host, p.port, p.bin
	perr := a.updateAgentPreflight(host, port)
	if perr != nil {
		perr = a.preflightSettleRetry(host, port, perr)
	}
	if perr != nil && noNetworkHere(perr) {
		// Same reasoning as the settle window above, one level up: SSH runs over
		// the same missing route. Worse, the SSH path opens :17000 on a BCO
		// chassis and REBOOTS the speaker to do it, so escalating here would
		// restart a healthy speaker over a laptop's Wi-Fi dropping out.
		a.recordOTA(host, "no network route from this computer; not escalating to SSH: "+perr.Error())
		a.logger.Warn("update agent: no local network route, refusing the SSH escalation", "host", host, "reason", perr)
		return true, perr
	}
	if perr != nil {
		a.recordOTA(host, "HTTP preflight rejected -> trying SSH: "+perr.Error())
		a.logger.Warn("update agent: HTTP preflight rejected, switching to SSH-OTA",
			"host", host, "port", port, "reason", perr)
		if sshErr := a.updateAgentViaSSH(host, bin); sshErr != nil {
			// A preflight TIMEOUT (slow link, or an HTTP-inspecting security
			// suite such as Norton stalling the probe) is not proof the box is
			// unupdatable. If SSH is also unavailable, defer to the caller's
			// post-OTA version poll rather than surfacing a raw "context
			// deadline exceeded" failure (the box may still be reachable and
			// updatable on a later, faster attempt). This is what two reporters
			// hit: the agent was healthy yet the app showed "Update failed".
			if isTimeoutLikeErr(perr) {
				return true, p.unconfirmed("box answered neither HTTP nor SSH; nothing was uploaded, deferred to the version poll",
					"update agent: preflight timed out and SSH unavailable; deferring to the post-OTA version poll", "host", host, "preflightErr", perr, "sshErr", sshErr)
			}
			return true, fmt.Errorf("HTTP preflight rejected the listener at :%d and SSH fallback also failed: %w (preflight: %w)", port, sshErr, perr)
		}
		a.logger.Info("update agent: SSH-OTA succeeded", "host", host, "bytes", len(bin))
		return true, nil
	}
	return false, nil
}

// uploadOrSSH sends the binary over HTTP and falls back to SSH when that
// fails in a way SSH can still fix.
func (p *agentPush) uploadOrSSH() (err error) {
	a, host, port, bin := p.a, p.host, p.port, p.bin
	// The speaker restarts now. The pin set before the push can have run out
	// during a slow upload, and the list must still know why it goes silent.
	defer func() {
		if err == nil {
			a.noteRestartRequested(host)
		}
	}()
	// The preflight pinned the port that actually answers; that is the port
	// the upload goes through and the one the verify must ask first.
	a.rememberOTAPort(host, a.agentPortInUse(host, port))
	if bodySent, err := a.uploadWaitingForBusy(host, port, bin, p.before); err != nil {
		if errors.Is(err, errSpeakerBusy) {
			a.recordOTA(host, "not going over SSH, which can restart the speaker while it writes its agent: "+err.Error())
			a.logger.Warn("update agent: the speaker was writing its agent; no SSH fallback", "host", host, "err", err)
			return err
		}
		// A connection drop AFTER the whole binary reached the box is the
		// self-replacing agent applying it and rebooting, which severs the reply
		// before the 200 can arrive. The binary is on the box and the version
		// poll will confirm the new build, so falling back to SSH here is not just
		// unnecessary, it is harmful on BCO/taigan: with plain SSH closed, the SSH
		// path opens it via the :17000 telnet-enable unlock, which itself REBOOTS
		// the box a second time (live 2026-07-25 Portable: the app sat on
		// "uploading" for ~3.5 min through an HTTP reset + a :17000 unlock reboot +
		// SSH-OTA, all to redo an update the first upload had already delivered).
		// Only a drop MID-upload (binary did not fully land) or a clean rejection
		// still needs the SSH fallback.
		if bodySent && isConnDropErr(err) {
			a.recordOTA(host, "HTTP reply lost after the full binary uploaded (agent applying + rebooting); deferring to the version poll instead of SSH")
			return p.unconfirmed("full binary delivered, HTTP reply lost to the reboot; deferred to the version poll",
				"update agent: full upload delivered, reply lost to the agent's reboot; skipping SSH fallback, deferring to the post-OTA version poll", "host", host, "httpErr", err)
		}
		a.recordOTA(host, "HTTP upload failed -> trying SSH: "+err.Error())
		// The small preflight GET can pass while the 10 MB POST still fails: on
		// BCO the :17008 REDIRECT path closes the connection mid-upload (live
		// 2026-06-11, "connection forcibly closed"). Fall back to SSH-OTA instead
		// of surfacing the error. SSH writes .new and size-verifies before the
		// atomic rename, so a mid-upload failure never corrupts the live binary.
		a.logger.Warn("update agent: HTTP OTA failed, falling back to SSH-OTA", "host", host, "err", err)
		if sshErr := a.updateAgentViaSSH(host, bin); sshErr != nil {
			// A transport-level HTTP drop (connection forcibly closed / reset /
			// EOF) is what a SUCCESSFUL self-replacing OTA looks like: the agent
			// received the binary and restarted, closing the socket before it
			// could answer 200, and that restart reboots the box, which is why the
			// SSH fallback then raced the reboot and also failed. The box is on
			// its way to the new version (the caller polls /api/agent/version to
			// confirm, and refreshStick wrote the new files to the stick as a
			// stick->NAND safety net). Reporting a hard failure here produced the
			// false "Update failed, unplug the speaker" that appeared right before
			// the reboot that updated the box fine. Only a CLEAN HTTP rejection
			// (status >= 400, binary refused so it definitely did not apply) plus
			// an SSH failure is a real, report-worthy failure.
			if isConnDropErr(err) {
				return p.unconfirmed("HTTP dropped mid-upload (the agent may be applying it) and SSH raced the reboot; deferred to the version poll",
					"update agent: HTTP connection dropped (agent restarting) and SSH raced the reboot; deferring to the post-OTA version poll", "host", host, "httpErr", err, "sshErr", sshErr)
			}
			// A 507 means the speaker's storage is full and its (old) agent
			// cannot free space by itself, and the SSH recovery could not open
			// SSH either (no :17000, or the unlock failed). Tell the user the
			// one thing that always works — a one-time USB-stick update — rather
			// than a raw "status 507".
			if errors.Is(err, errInsufficientNAND) {
				return fmt.Errorf("the speaker's storage is full and it is on an older STR version that cannot free space over the network. Update this speaker once from a USB stick (that cleans up the storage and installs the current version); after that, updates manage the space themselves. Details: %w", err)
			}
			return fmt.Errorf("HTTP OTA failed (%w) and the SSH fallback also failed: %w", err, sshErr)
		}
		a.logger.Info("update agent: SSH-OTA succeeded after HTTP failure", "host", host, "bytes", len(bin))
	}
	return nil
}

// RecordOTAOutcome writes the frontend's final OTA poll verdict into the
// per-host OTA journal. Before v0.9.7 the journal's last word on a push was
// the upload-phase "no error" line even when the box never came back, which
// made two dead-box reports read as successes (#381/#119). Bound for the
// frontend, which calls it when its version poll resolves.
func (a *App) RecordOTAOutcome(host, verdict string) {
	if len(verdict) > 300 {
		verdict = verdict[:300]
	}
	a.recordOTA(host, "outcome: "+verdict)
	if strings.HasPrefix(verdict, "confirmed") {
		a.forgetOTAVerify(host)
	}
}

// ClassifyOTAResult probes the box after the frontend's post-OTA version poll
// gave up, classifies WHY the update did not confirm, and journals the
// verdict. The classification is what lets the app stop re-push loops: a box
// that keeps reporting the old version after a successful upload used to get
// pushed and rebooted forever (#381 meierchen006). Returns one of:
//
//	"confirmed"          box runs this app's build after all (late reboot)
//	"landed-not-running" pushed binary IS on the box's disk, old version runs
//	                     — a boot rollback / swap failure; re-pushing the same
//	                     bytes cannot help
//	"swap-failed"        the box reports a failed tier-3 binary swap
//	"not-landed"         box answers with the old version and does not have
//	                     the pushed binary on disk
//	"unreachable"        box does not answer at all
//	"no-network-here"    this computer has no network (ENETUNREACH), so the
//	                     box was never asked; not evidence against it
//	"agent-gone"         the SPEAKER answers (its own Bose web API is up) but
//	                     STR's agent is not running on it. A power cycle is the
//	                     fix, and it is the only thing that is.
//	"box-in-setup"       the SPEAKER answers and is running the firmware's own
//	                     out-of-box setup. It leaves the network for minutes at
//	                     a time in that state, so the update may well have
//	                     landed; confirmLateOTA corrects this on its own.
func (a *App) ClassifyOTAResult(host string, port int) string {
	ver, err := a.BoxAgentVersion(host, port)
	if err != nil {
		// Ask the SPEAKER, not our agent. A box that answers its own Bose web
		// API is demonstrably powered, on the LAN, and reachable from this PC,
		// so every word of the firewall/Wi-Fi advice is wrong for it - the one
		// thing missing is STR. Juergen's 2026-08-22 batch update ended with
		// three speakers in exactly this state, and the report told him to go
		// looking through his antivirus settings while the speakers sat there
		// answering Bose's ports the whole time. He power-cycled one on
		// instinct and it came straight back.
		//
		// This must be a REAL HTTP exchange, never a bare TCP connect: on the
		// whitelisted chassis Bose's own SoftwareUpdate daemon accepts a
		// connection on :17008 and then never answers, which is what made the
		// verify probe time out rather than fail fast in the first place.
		// This computer has no network at all (the ENETUNREACH family): the
		// request never left it, so the speaker was not judged. A laptop that
		// slept or lost its Wi-Fi inside the verify window used to read as a
		// dark speaker here, and the app then walked its owner through power
		// supplies and a factory reset of a healthy box (#963 is the same
		// mistake in the preflight). Its own verdict, so the window says
		// "reconnect this computer" and the loop breaker does not count it.
		if noNetworkHere(err) {
			a.recordOTA(host, "outcome: NOT CONFIRMED - this computer had no network connection when the verify window ended (the system reports the speaker's network as unreachable); the speaker was not judged, a later discovery sighting adds a corrective line: "+err.Error())
			a.noteOTAUnconfirmed(host, "no-network-here")
			return "no-network-here"
		}
		if a.boxAnswersBoseAPI(host) {
			// Before blaming the agent, ask what the SPEAKER is doing. A box in
			// its own out-of-box setup answers :8090 between the phases in
			// which it is off the network entirely, and telling that user to
			// power-cycle a speaker that is mid-setup is both wrong and the
			// one piece of advice that can make it worse. Reporter A's update
			// had in fact succeeded while the journal said the opposite (#873).
			//
			// The oob verdict only. A source merely stuck on SETUP (#367) means
			// a speaker that is fully on the network with no agent running on
			// it, which IS agent-gone, and the dead agent is exactly what
			// leaves the source stuck: reading it as a setup phase would
			// replace the one correct answer (power cycle) with "wait".
			if oob, _ := a.readBoxSetupState(host); oob {
				a.recordOTA(host, "outcome: NOT CONFIRMED - the speaker is running its OWN out-of-box setup and drops off the network while it does; the update may well have landed, a later sighting on the new build adds a corrective line: "+err.Error())
				a.noteOTAUnconfirmed(host, "box-in-setup")
				return "box-in-setup"
			}
			a.recordOTA(host, "outcome: NOT CONFIRMED - the speaker is up and answering its Bose web API on :8090, but STR's agent is not running on it; a power cycle is needed: "+err.Error())
			a.noteOTAUnconfirmed(host, "agent-gone")
			return "agent-gone"
		}
		// err leads with the port the update went through (postOTAPort puts
		// it first, boxDo reports the first port's failure) and names the
		// other port in an "also tried" clause. A box that is off the network
		// for the whole window and then turns up in discovery on the new build
		// gets a corrective line from confirmLateOTA.
		//
		// A coprocessor Wi-Fi speaker (scm, wlan-mode "bco") that hung in its
		// own restart looks like this from outside: its Wi-Fi chip answers
		// ping, every port is closed, and only a power cut brings it back.
		// Waiting the half hour the generic checklist suggests does nothing
		// for it, so its owner is told to unplug it (UpdateOutcome.UnplugFirst).
		bcoAllClosed := false
		if otaChassisOf(host) == chassisBCO {
			open := openPorts(host, darkProbePorts, 2*time.Second)
			bcoAllClosed = len(open) == 0
			if bcoAllClosed {
				unplugAdviceLedger.Store(host, time.Now())
			} else {
				a.recordOTA(host, "coprocessor Wi-Fi speaker unreachable on the agent ports, but these ports still answer: "+portList(open))
			}
		}
		a.recordOTA(host, unreachableVerdictLine(bcoAllClosed, err.Error()))
		a.noteOTAUnconfirmed(host, "unreachable")
		return "unreachable"
	}
	verdict, line := otaTarget{sha: embeddedAgentSha256(), build: appBuild, version: appVersion}.classify(ver)
	a.recordOTA(host, line)
	if verdict == "confirmed" {
		a.forgetOTAVerify(host)
		// The group restore does NOT hang here. ClassifyOTAResult is reached only
		// when the verify window expired without a confirmation, so a speaker that
		// came back on time would never have triggered it. The frontend calls
		// RestoreGroupAfterUpdate at the one point every confirmed update passes
		// through (otazonerestore.go).
	}
	return verdict
}

// boxAnswersBoseAPI reports whether the SPEAKER's own web server is alive, as
// opposed to STR's agent. /info is the cheapest endpoint the Bose firmware
// serves and it answers on every model and every chassis, firewalled or not,
// which is exactly why STR's discovery leans on it.
//
// Used to tell two failures apart that look identical from the agent's port:
// a speaker that is off the network (or behind a firewall) and a speaker that
// is perfectly fine with only STR missing. Those need opposite advice, and
// giving the wrong one costs the user an evening.
func (a *App) boxAnswersBoseAPI(host string) bool {
	if host == "" {
		return false
	}
	_, err := a.boseGet(host, "/info")
	return err == nil
}

// pushSidecarIfNeeded delivers the embedded go-librespot Spotify sidecar to the
// box over HTTP (POST /api/agent/sidecar) when the box is missing it or has a
// different build, and verifies it actually landed. Returns nil when the engine
// is already current or was delivered and confirmed; returns an error when a
// push was needed but did not land. The agent-OTA caller treats it as
// best-effort (the error is ignored, the OTA still proceeds); EnsureSpotifyEngine
// surfaces the outcome. The ~10 MB transfer is gated on the box's reported
// content hash so a steady state (sidecar already current) costs just one cheap
// version GET and sends zero sidecar bytes.
func (a *App) pushSidecarIfNeeded(host string, port int) (delivered bool, err error) {
	delivered, err = a.pushSidecar(host, port)
	if errors.Is(err, errSidecarUpdateInFlight) || errors.Is(err, errSidecarPiSpeaker) {
		// Not a failure for these callers: the update that holds the latch
		// re-delivers the engine once the new version reports itself, and a
		// Raspberry Pi speaker is never sent an engine at all.
		return false, nil
	}
	return delivered, err
}

// errSidecarUpdateInFlight is pushSidecar's answer when the speaker refused the
// engine with its 409 update-in-flight: nothing landed, and nothing can until
// the agent update that holds the latch has either restarted the speaker or
// given up. Only EnsureSpotifyEngine passes it on (as
// EngineDeferredUpdateInFlight); pushSidecarIfNeeded's callers keep reading it
// as "nothing to do now".
var errSidecarUpdateInFlight = errors.New("sidecar: the speaker reports an agent update in flight")

// errSidecarPiSpeaker is pushSidecar's answer for the STR Raspberry Pi speaker
// (piSpeaker "true" on /api/agent/version): it has no Spotify engine and the
// app never installs one on it. Nothing was sent. ensureSpotifyEngine maps it
// to engineSkipped; pushSidecarIfNeeded treats it as nothing to do.
var errSidecarPiSpeaker = errors.New("sidecar: the speaker is a Raspberry Pi and takes no Spotify engine")

// pushSidecar is pushSidecarIfNeeded without the update-in-flight mapping.
func (a *App) pushSidecar(host string, port int) (delivered bool, err error) {
	if !agentbin.GoLibrespotAvailable() {
		// Dev build (empty stub): nothing real to deliver. Never write 0 bytes.
		a.recordOTA(host, "sidecar: skipped, no embedded go-librespot in this build")
		return false, nil
	}
	bin := agentbin.GoLibrespotBytes()
	sum := sha256.Sum256(bin)
	want := hex.EncodeToString(sum[:])

	// Ask the box what it already has. boxDo self-heals across :8888/:17008 and
	// caches the working port for the agent OTA that follows.
	ver, verErr := a.BoxAgentVersion(host, port)
	if verErr == nil {
		if ver["piSpeaker"] == "true" {
			// The Raspberry Pi speaker has no Spotify engine and is never sent
			// one: stop before any upload or space pre-flight.
			a.recordOTA(host, "sidecar: skipped, the speaker is a Raspberry Pi (no Spotify engine)")
			return false, errSidecarPiSpeaker
		}
		if ver["goLibrespot"] == "present" && ver["goLibrespotSha256"] == want {
			a.recordOTA(host, "sidecar: box already has the current go-librespot, skipping ~10 MB push")
			return false, nil
		}
	} else {
		// STR's agent is not answering. Pushing blind would stream ~16 MB at
		// whatever owns the port instead - during the post-reboot window on
		// whitelisted chassis that is Bose's OWN SoftwareUpdate daemon on
		// :17008, and each bogus push repaints the speaker's update display
		// ("0% uploading", #270). The push can never land without the agent,
		// so fail fast; callers retry with a cheap version GET. Pre-sidecar
		// agents still answer /api/agent/version, so gating on the probe
		// loses nothing.
		a.recordOTA(host, "sidecar: agent version probe failed, not pushing blind: "+verErr.Error())
		return false, fmt.Errorf("sidecar: agent unreachable (version probe failed): %w", verErr)
	}

	// Space pre-flight (#270 deqw). Never stream ~16 MB the box clearly cannot
	// hold: the agent rejects it and every retry re-uploads the whole engine,
	// which flashes the speaker ("0% uploading") and reboots it. Spotify stays
	// enabled for everyone - this only skips a doomed, thrashing push. If the box
	// reports too little free NAND, log the shortfall and stop; the full /mnt/nv
	// breakdown is in the diagnostic bundle (nv_root_listing / disk_usage) so
	// leftovers eating the space can be spotted, and the agent's own supervise
	// loop delivers the engine once space frees.
	//
	// A present-but-outdated engine counts as free space (see
	// reclaimableEngineBytes): the agent's sidecar write drops the old engine
	// before writing the new one. The need is compression-credited with the
	// engine's own measured ratio (engineNeedCompressed): UBIFS lands the
	// write well below the raw size while its free figure is pessimistic, so
	// gating on raw bytes refused engines that fit. This gate is only a cheap
	// pre-filter - the agent-side write is the authoritative check.
	freeN, _ := strconv.ParseInt(ver["nandFreeBytes"], 10, 64)
	reclaimable := reclaimableEngineBytes(ver, int64(len(bin)))
	need := engineNeedCompressed(int64(len(bin)))
	if !nandFits(freeN, reclaimable, need) {
		totalKB := int64(0)
		if t, e := strconv.ParseInt(ver["nandTotalBytes"], 10, 64); e == nil {
			totalKB = t / 1024
		}
		a.recordOTA(host, fmt.Sprintf("sidecar: not enough NAND for the engine right now (free=%dKB reclaimable=%dKB total=%dKB, need~%dKB) - skipping the upload to avoid thrashing; the agent will deliver it once space frees. See the diagnostic bundle's /mnt/nv listing for leftovers.", freeN/1024, reclaimable/1024, totalKB, need/1024))
		a.logger.Warn("sidecar push: insufficient NAND, skipping the upload to avoid the retry thrash", "host", host, "freeBytes", freeN, "reclaimableBytes", reclaimable, "needBytes", need)
		return false, fmt.Errorf("sidecar: %w", &nandFullError{free: freeN, reclaimable: reclaimable, need: need})
	}

	a.recordOTA(host, fmt.Sprintf("sidecar: pushing go-librespot (%d bytes, sha %s)", len(bin), want[:12]))
	if _, _, err := a.streamPostBinary(host, port, "/api/agent/sidecar", bin); err != nil {
		// The speaker refuses the engine while its own update is running,
		// because that update reclaims the engine's space and would delete what
		// we just delivered. Not a failure: deliver it again once the new
		// version reports itself. Anything else is a real problem.
		if strings.Contains(err.Error(), "update-in-flight") {
			a.recordOTA(host, "sidecar: the speaker is mid-update and would discard the engine; delivering it after the restart")
			a.logger.Info("sidecar push deferred: the speaker reports an update in flight", "host", host)
			return false, errSidecarUpdateInFlight
		}
		a.recordOTA(host, "sidecar: push failed (agent OTA still proceeds): "+err.Error())
		a.logger.Warn("sidecar push failed; agent OTA continues, Spotify may stay unavailable until next OTA", "host", host, "err", err)
		return false, fmt.Errorf("sidecar upload failed: %w", err)
	}
	// Verify the push actually landed. A pre-v0.8.22 agent has NO
	// /api/agent/sidecar route, so its ServeMux falls through to the "/" index
	// handler and answers 200 with the web UI: streamPostBinary then reports a
	// false success and the 16 MB body is discarded. That is the gap that left a
	// SoundTouch 30 upgraded from an older agent without the engine despite a
	// "delivered" log (#237). Re-read the version and require the box to now
	// report the engine present with our content hash; otherwise treat it as not
	// delivered so the caller retries once the box is on the new, capable agent.
	if ver, err := a.BoxAgentVersion(host, port); err != nil {
		a.recordOTA(host, "sidecar: delivered but could not verify (version read failed): "+err.Error())
		a.logger.Warn("sidecar push: delivered but post-push version read failed", "host", host, "err", err)
		return false, fmt.Errorf("sidecar verify failed: %w", err)
	} else if ver["goLibrespot"] != "present" || ver["goLibrespotSha256"] != want {
		a.recordOTA(host, "sidecar: push did not land (agent has no sidecar endpoint yet); will retry after the box is on the new agent")
		a.logger.Warn("sidecar push did not land; box still reports the engine missing/mismatched (old agent without the sidecar endpoint)",
			"host", host, "goLibrespot", ver["goLibrespot"])
		return false, fmt.Errorf("sidecar did not land: box reports goLibrespot=%q", ver["goLibrespot"])
	}
	a.recordOTA(host, "sidecar: go-librespot delivered")
	a.logger.Info("sidecar push: go-librespot delivered over OTA", "host", host, "bytes", len(bin))
	return true, nil
}

// stageSidecarBeforeReboot delivers the Spotify sidecar to the box during an
// agent OTA, BEFORE the agent binary push triggers the single reboot, so the box
// comes up with the engine already in place and needs no post-reboot re-install.
//
// It only blocks/retries when staging can actually succeed pre-reboot:
//   - Sidecar-capable agent (reports the goLibrespot field, has the
//     /api/agent/sidecar endpoint): stage and verify here, retrying transient
//     drops, so the file is on disk before the reboot.
//   - Pre-v0.8.22 agent (no goLibrespot field, no endpoint): the sidecar cannot
//     be staged over HTTP at all because the *running* agent has no code to
//     receive it (the new binary on disk only takes effect after the reboot). So
//     that one-time transition is left to the post-OTA EnsureSpotifyEngine
//     re-delivery (#240); blocking here would just waste the OTA window.
//
// Never fatal: a sidecar problem must not block the agent update.
func (a *App) stageSidecarBeforeReboot(host string, port int) {
	if !agentbin.GoLibrespotAvailable() {
		// Dev build (empty stub): nothing real to deliver.
		return
	}
	ver, err := a.BoxAgentVersion(host, port)
	if err != nil {
		// Can't tell whether the agent is sidecar-capable; one best-effort
		// attempt, then leave anything unresolved to the post-OTA re-delivery.
		_, _ = a.pushSidecarIfNeeded(host, port)
		return
	}
	if _, capable := ver["goLibrespot"]; !capable {
		a.recordOTA(host, "sidecar: box on a pre-sidecar agent, cannot stage over HTTP pre-reboot; will deliver after the box is on the new agent")
		return
	}
	// Version gate (field 2026-08-18, an ST20 stuck on v0.9.14 in an endless
	// update loop): agents before v0.9.26 collect an upload via growth-doubling
	// io.ReadAll, so the ~16 MB engine body peaks near 33 MB of RAM and the
	// watchdog reboots the SPEAKER mid-push — every retry then led with the
	// engine push and killed the box before the agent update could even start.
	// Those agents must never be fed the engine pre-reboot; the post-reboot
	// delivery to the NEW agent (which streams to disk) is the path that works.
	if bv := strings.TrimSpace(ver["version"]); bv != "" && versioncmp.Less(bv, streamedUploadMinVersion) {
		a.recordOTA(host, "sidecar: box agent "+bv+" predates the streamed upload path ("+streamedUploadMinVersion+") and dies under a 16 MB push; deferring the engine to the post-reboot delivery")
		a.logger.Info("stageSidecarBeforeReboot: agent too old for a pre-reboot engine push, deferring to post-OTA delivery",
			"host", host, "agent", bv)
		return
	}
	// Space gate (#ST30 Daniel). Staging the ~10 MB sidecar pre-reboot lands it
	// on disk BEFORE the agent .new (~12 MB) is written, so on a tight box (e.g. a
	// SoundTouch 30, ~31 MB NAND) the two second copies cannot coexist and the
	// agent OTA then dies with "no space left on device". When the box cannot hold
	// the agent AND the sidecar second copy together, skip the pre-reboot staging:
	// the agent updates alone (it fits with the sidecar out of the way), and the
	// post-OTA EnsureSpotifyEngine delivers the engine after the reboot, when the
	// old agent's blocks have been reclaimed. Only a real, reported free figure
	// gates this; an unknown free (older agent) keeps the previous behaviour
	// (nandFits fails open). The combined need is compression-credited
	// (nandNeedCompressed) so the pessimistic UBIFS free figure does not defer
	// a staging that would land; only clearly hopeless stagings are skipped.
	agentLen := int64(len(agentbin.Bytes()))
	sidecarLen := int64(len(agentbin.GoLibrespotBytes()))
	freeN, _ := strconv.ParseInt(ver["nandFreeBytes"], 10, 64)
	// v0.9.7, safe over fast (#381 rollout day): the PRE-reboot gate gets NO
	// old-engine reclaim credit and no benefit of the doubt. Crediting the
	// present engine's blocks as headroom let a 16.5 MB engine stream start
	// at boxes with 5-8 MB free (the agent drops the old engine mid-cascade,
	// the fresh engine is then re-dropped by the agent .new write, and the
	// box crash-rebooted or wedged mid-upload on rollout day — Rettcom's ST30
	// and deqw's ST20, 2026-07-12). Pre-reboot staging is an optimization
	// only: whenever the box is remotely tight, defer the engine to the
	// post-reboot EnsureSpotifyEngine, which runs after the old agent's
	// blocks are genuinely reclaimed and is the path that reliably works.
	// The reclaim credit remains valid there (pushSidecarIfNeeded).
	agentTight := freeN > 0 && freeN < agentLen
	need := nandNeedCompressed(agentLen + sidecarLen)
	if agentTight || !nandFits(freeN, 0, need) {
		a.recordOTA(host, fmt.Sprintf("sidecar: NAND tight (free=%dKB, agent %dKB + engine %dKB), deferring the engine to the post-reboot delivery so the agent update fits and the box is not driven into the ground mid-upload", freeN/1024, agentLen/1024, sidecarLen/1024))
		a.logger.Info("stageSidecarBeforeReboot: NAND tight; deferring the engine to post-OTA EnsureSpotifyEngine",
			"host", host, "free", freeN, "needCompressed", need, "agentLen", agentLen, "sidecarLen", sidecarLen, "agentTight", agentTight)
		return
	}
	for attempt := 1; attempt <= otaSidecarEnsureAttempts; attempt++ {
		_, err := a.pushSidecarIfNeeded(host, port)
		if err == nil {
			return
		}
		if errors.Is(err, errInsufficientNAND) {
			// Free space cannot change within this 75 s retry window, so
			// retrying is pure thrash; the push gate already journaled the
			// shortfall and the post-OTA delivery runs after the reboot has
			// reclaimed the old agent's blocks.
			return
		}
		if isCleanHTTPReject(err) {
			// The agent looked at the upload and said no (4xx/5xx). Re-sending
			// the identical 16 MB cannot change that answer; a past storm
			// re-streamed the engine ~30 times in 8 minutes at a box that kept
			// answering 500 (deqw, 2026-07-09). Leave it to the post-reboot
			// delivery.
			a.recordOTA(host, "sidecar: box cleanly rejected the upload, not retrying pre-reboot: "+err.Error())
			return
		}
		if attempt < otaSidecarEnsureAttempts {
			a.logger.Info("stageSidecarBeforeReboot: pre-reboot sidecar push not landed yet, retrying",
				"host", host, "attempt", attempt, "err", err)
			time.Sleep(otaSidecarEnsureBackoff(attempt))
		} else {
			a.recordOTA(host, "sidecar: pre-reboot staging still failing after retries; will retry after the box is on the new agent: "+err.Error())
		}
	}
}

// EngineSkippedUninstalling is EnsureSpotifyEngine's answer when STR is being
// removed from the speaker: nothing was sent, nothing must be announced.
const EngineSkippedUninstalling = "skipped: STR is being removed from this speaker"

// EngineDeferredUpdateInFlight is EnsureSpotifyEngine's answer when the
// speaker refused the engine because an agent update is still writing (its
// 409 update-in-flight). Nothing was sent; ask again once that update has
// restarted the speaker or given up.
const EngineDeferredUpdateInFlight = "deferred: an agent update is in flight on the speaker"

// engineResult is what one EnsureSpotifyEngine call did, for the Go callers.
// The window gets the same answer as the string it has always read
// (String); Go code compares the value, never the text.
type engineResult int

const (
	// engineNone is the zero value: no result, returned beside an error.
	engineNone engineResult = iota
	// engineCurrent: the speaker already had this build's engine. Nothing sent.
	engineCurrent
	// engineInstalled: the engine was sent and is active (hot-swapped, or
	// present after the activation reboot).
	engineInstalled
	// engineStaged: the engine was sent and is on the speaker's disk, but the
	// reboot that activates it could not be triggered.
	engineStaged
	// engineNotEmbedded: this build carries only the engine stub.
	engineNotEmbedded
	// engineSkipped: STR is being removed from the speaker. Nothing sent.
	engineSkipped
	// engineDeferred: the speaker refused with its update-in-flight latch.
	// Nothing sent.
	engineDeferred
)

// String is the answer the bound EnsureSpotifyEngine hands to the window.
// The frontend matches these texts, so they are a contract.
func (r engineResult) String() string {
	switch r {
	case engineCurrent:
		return "current"
	case engineInstalled:
		return "ok"
	case engineStaged:
		return "engine-staged-reboot-failed"
	case engineNotEmbedded:
		return "no embedded engine in this build"
	case engineSkipped:
		return EngineSkippedUninstalling
	case engineDeferred:
		return EngineDeferredUpdateInFlight
	default:
		return ""
	}
}

// sent reports whether engine bytes went out to the speaker.
func (r engineResult) sent() bool {
	return r == engineInstalled || r == engineStaged
}

// inPlace reports whether the speaker now runs this build's engine: it was
// already current, or it was sent and is active. A staged engine is on the
// disk but not running, and every other result sent nothing.
func (r engineResult) inPlace() bool {
	return r == engineCurrent || r == engineInstalled
}

// isUninstalling reports whether UninstallSTR has started (or finished) for
// host in this session.
func (a *App) isUninstalling(host string) bool {
	_, ok := a.uninstalling.Load(host)
	return ok
}

// EnsureSpotifyEngine makes sure the go-librespot Spotify sidecar is present on
// the box, delivering it over the air when missing. It is the post-upgrade
// reconcile for #237: the sidecar is normally pushed during the agent OTA, but a
// box upgraded FROM a pre-v0.8.22 agent received that push on an old agent with
// no sidecar endpoint, so it silently no-op'd and the box came up on the new
// agent with a synced Spotify login but no engine (Spotify then failed with the
// "tap this speaker in Spotify once" hint). The desktop calls this right after
// the post-OTA version poll confirms the box is on the new, sidecar-capable
// agent: the push now lands and the engine is activated.
//
// Activation depends on the agent's capability. A hot-swap-capable agent
// (engineHotSwap=true, #240) restarts go-librespot in place the instant the
// sidecar write lands, so the engine is live with no reboot at all. An older
// agent binds the binary only at process start, so an already-running or
// never-started go-librespot is not picked up live, which is why Pierre had to
// reboot the box by hand after the update (#240, 2026-06-25); for that case this
// reboots the box a SECOND time, as part of the same OTA, to bring the engine up
// cleanly. Idempotent and cheap when the engine is already current (one version
// GET, zero bytes, no reboot). Bound for the frontend; only called as part of an
// update, so any reboot stays inside the OTA process.
//
// It blocks until the box is back up with the engine present (bounded by
// otaEngineRebootWait) so the caller reports success only once Spotify can
// actually play; the UI shows the "finishing + restarting" step meanwhile. On a
// transient drop right after a reboot it returns the error so the caller's retry
// loop tries again while keeping the user informed.
func (a *App) EnsureSpotifyEngine(host string, port int) (string, error) {
	res, err := a.ensureSpotifyEngine(host, port)
	return res.String(), err
}

// ensureSpotifyEngine is EnsureSpotifyEngine for the Go callers: the same
// step, answering with the typed result.
func (a *App) ensureSpotifyEngine(host string, port int) (engineResult, error) {
	if a.isUninstalling(host) {
		// The user is removing STR from this speaker: do not push an engine
		// onto it and do not announce one. The update flow treats this like
		// "nothing to deliver" and stays quiet.
		a.logger.Info("ensure spotify engine: STR is being removed from this speaker, skipping the engine delivery", "host", host)
		return engineSkipped, nil
	}
	if !agentbin.GoLibrespotAvailable() {
		return engineNotEmbedded, nil
	}
	delivered, err := a.pushSidecar(host, port)
	if errors.Is(err, errSidecarPiSpeaker) {
		// The Raspberry Pi speaker takes no Spotify engine. Like the
		// uninstall skip above: report it as skipped, not as a failure or as
		// "current".
		a.logger.Info("ensure spotify engine: speaker is a Raspberry Pi, skipping the engine delivery", "host", host)
		return engineSkipped, nil
	}
	if errors.Is(err, errSidecarUpdateInFlight) {
		// Nothing was sent and the engine is NOT current. Answering "current"
		// here, as this used to, told the restore after a failed update that
		// the delivery had gone through when the speaker had only said "not
		// yet".
		return engineDeferred, nil
	}
	if err != nil {
		return engineNone, err
	}
	if !delivered {
		// Engine already current: the running agent is supervising it, no
		// reboot. Distinct return value so callers can tell "nothing to do"
		// from "delivered now" (the UI only announces the latter).
		return engineCurrent, nil
	}
	// Hot-swap path (#240): a sidecar-capable agent that advertises engineHotSwap
	// restarts go-librespot in place the moment the sidecar write lands, so the
	// freshly delivered engine is already active and no box reboot is needed. This
	// removes the manual restart Pierre and Daniel had to do after an update. Only
	// an older agent that binds the binary at process start (no engineHotSwap)
	// falls back to the activation reboot below. The version read here is cheap and
	// uses the port boxDo already cached during the sidecar push.
	if ver, verr := a.BoxAgentVersion(host, port); verr == nil && ver["engineHotSwap"] == "true" {
		a.recordOTA(host, "engine: delivered and hot-swapped live by the agent, no reboot needed")
		a.logger.Info("ensure spotify engine: engine delivered and hot-swapped live, skipping the activation reboot", "host", host)
		return engineInstalled, nil
	}
	// Reboot the box once more, as part of this same OTA, so the fresh agent picks
	// up the new engine at start instead of leaving the user to restart by hand.
	// notePostOTA keeps discovery pinning the box across the restart.
	a.recordOTA(host, "engine: delivered, rebooting box once more to activate it")
	a.notePostOTA(host)
	if rerr := a.RebootBox(host, port); rerr != nil {
		// The engine is staged on disk and will come up on the next restart, so do
		// not hard-fail; report it so the UI can fall back to a manual restart hint.
		a.logger.Warn("ensure spotify engine: activation reboot could not be triggered; engine staged, needs a restart", "host", host, "err", rerr)
		return engineStaged, nil
	}
	// Wait for the box to return with the engine present.
	deadline := time.Now().Add(otaEngineRebootWait)
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)
		if ver, e := a.BoxAgentVersion(host, port); e == nil && ver["goLibrespot"] == "present" {
			a.recordOTA(host, "engine: present after the activation reboot")
			return engineInstalled, nil
		}
	}
	// Did not confirm in time (slow reboot, or a changed IP after DHCP): the engine
	// is delivered and will be live once the box finishes; let the caller poll on.
	return engineNone, fmt.Errorf("engine delivered and box rebooted, but it did not report the engine present within %s", otaEngineRebootWait)
}

// otaEngineRebootWait bounds how long EnsureSpotifyEngine waits for the box to
// come back with the engine present after the activation reboot. Generous
// because a BCO box reboot plus the agent coming up can take well over a minute.
const otaEngineRebootWait = 3 * time.Minute

// otaSidecarEnsureAttempts bounds the pre-reboot sidecar staging retry in
// stageSidecarBeforeReboot. With otaSidecarEnsureBackoff the cumulative wait
// across attempts is 3+6+12+24+30 = 75 s, comfortably inside the 4-minute
// otaRebootGrace, so a transient drop while staging the engine before the reboot
// is retried without giving up too early.
const otaSidecarEnsureAttempts = 6

// otaSidecarEnsureBackoff is the wait before the next sidecar staging attempt:
// 3s, 6s, 12s, 24s, then capped at 30s. Exponential so a box that is nearly
// ready is retried quickly, with a cap so a slow box is not hammered.
func otaSidecarEnsureBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := 3 * time.Second << (attempt - 1)
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// refreshStick is a best-effort step run as part of an agent OTA, BEFORE the
// binary swap reboots the box (see UpdateBoxAgent): if the STR USB stick is
// still inserted in the speaker, rewrite its program files (agent binary,
// run.sh, rc.local, shim, version.txt, ...) so the next boot's stick->NAND sync
// does not revert the freshly OTA'd binary back to the stick's older one
// (project_deploy_stick_overwrites_nand). The write is durable-flushed so it
// survives the reboot (project_durable_stick_write). Never fatal: a failure here
// is logged and the OTA still proceeds.
func (a *App) refreshStick(host string, port int) {
	a.refreshStickWith(host, stickRefreshSteps{
		version:  func() (map[string]string, error) { return a.BoxAgentVersion(host, port) },
		openSSH:  func() { a.enableAgentSSH(host, port) },
		closeSSH: func() { a.closeAgentSSH(host, port) },
		write:    func() { a.writeStickFiles(host) },
	})
}

// stickRefreshSteps are the side effects of a stick refresh, as functions so
// the decision and the open/close pairing can be tested without a speaker.
type stickRefreshSteps struct {
	version  func() (map[string]string, error)
	openSSH  func()
	closeSSH func()
	write    func()
}

// stickRefreshNeeded decides from the agent's version answer whether a stick
// refresh is worth opening SSH for. An agent from this change on reports usbStick: on
// "absent" there is nothing to refresh. An older agent does not report it, and
// an unreachable one tells us nothing, so both keep the old behaviour and probe
// over SSH: skipping them would leave a stick with older files that reverts the
// update on the next boot.
func stickRefreshNeeded(ver map[string]string, err error) (bool, string) {
	if err != nil {
		return true, "agent version unknown, probing over SSH"
	}
	switch strings.TrimSpace(ver["usbStick"]) {
	case "absent":
		return false, "no USB stick in the speaker"
	case "present":
		return true, "USB stick reported by the agent"
	}
	return true, "agent does not report USB sticks, probing over SSH"
}

// refreshStickWith opens SSH only when a stick may be there, and closes it again
// right after the refresh on every path. Before 2026-10-04 SSH was opened on
// every update and stayed open until the reboot, so the app's "SSH access to
// this speaker is open" warning flashed on speakers without any stick (Jens'
// ST30 after the v1.0.2 update). Closing straight after the write keeps the
// window as short as the refresh itself; the agent refuses to close a port the
// owner opted into, so this cannot shut SSH somebody wants open.
func (a *App) refreshStickWith(host string, st stickRefreshSteps) {
	ver, err := st.version()
	need, why := stickRefreshNeeded(ver, err)
	if !need {
		a.logger.Info("OTA stick refresh: skipped, SSH stays closed", "host", host, "why", why)
		return
	}
	a.logger.Info("OTA stick refresh: opening SSH for the stick", "host", host, "why", why)
	// Every step below rides on SSH, and since the SSH opt-in (v0.9.91) a
	// speaker keeps its port closed unless it was asked. The marker the agent
	// writes lives in tmpfs, so even if the close below does not land, the OTA
	// reboot a few steps down closes SSH by itself.
	st.openSSH()
	defer st.closeSSH()
	st.write()
}

// writeStickFiles mounts the STR stick over SSH and rewrites its program files.
// SSH must already be open; the caller closes it again.
func (a *App) writeStickFiles(host string) {
	// Locate the stick and make sure it is mounted before writing. Some
	// speakers (the Portable, live 2026-06-11) do NOT auto-mount the USB stick
	// at /media/sda1 after boot: /dev/sda1 was present and carried the full STR
	// file set, but nothing was mounted there, so the old probe
	// "test -f /media/sda1/install.sh" wrongly concluded "no stick" and skipped
	// the refresh. The stick then kept its OLD program files and the next boot's
	// stick->NAND sync reverted the freshly OTA'd binary, leaving the box on the
	// old version (so the update appeared not to "stick" and the app's
	// version-poll never confirmed). Mount it ourselves so the refresh runs.
	mp, dev, ok := a.mountStick(host)
	if !ok {
		// mountStick already logged the specific reason (probe/mount failure, or
		// no stick found with the block devices it did see).
		return
	}
	v := appVersion
	if appBuild != "" && appBuild != "dev" {
		v = appVersion + "+" + appBuild
	}
	files, err := sticksetup.StickFileSet(agentbin.Bytes(), agentbin.GoLibrespotBytes(), v)
	if err != nil {
		a.logger.Warn("OTA stick refresh: could not assemble stick file set", "err", err)
		a.unmountStick(host, mp, dev)
		return
	}
	for name, data := range files {
		// File names in the stick set are flat and safe (alphanumeric, '.', '-').
		if out, werr := boxSSHUploadStdin(host, "cat > "+mp+"/"+name, bytes.NewReader(data), 120*time.Second); werr != nil {
			a.logger.Warn("OTA stick refresh: write failed, stick left as-is (OTA still applied to NAND)",
				"file", name, "err", werr, "out", strings.TrimSpace(out))
			a.unmountStick(host, mp, dev)
			return
		}
	}
	a.logger.Info("OTA stick refresh: stick rewritten", "host", host, "mount", mp, "files", len(files), "version", v)
	// Durable flush + detach so the writes survive the imminent reboot.
	a.unmountStick(host, mp, dev)
}

// mountStickScript is the POSIX-sh (busybox) script mountStick runs over SSH:
// no awk/bashisms. For each candidate stick device it first makes sure the
// stick is STR's, then unmounts any existing mount, fscks it, mounts it fresh
// at /tmp/str-stick and keeps the one that carries an STR program file.
//
// A stick that is NOT STR's (a music stick left in the speaker) is never
// unmounted, fscked or mounted read-write. A mounted one is judged where it is
// mounted; an unmounted one gets a read-only look first and is skipped when
// that look finds no marker. Only when the read-only look finds a marker, or
// cannot be made at all, does the fsck + fresh mount below run, as before.
//
// The fsck is essential (live 2026-06-11, Portable): the speaker does NOT
// cleanly unmount the stick, so its FAT is left dirty ("Volume was not
// properly unmounted"). A fresh RW mount is fine for a small write, but the
// 11 MB agent binary trips a FAT inconsistency partway and the default
// errors=remount-ro flips the filesystem read-only, so the next file write
// fails with "Input/output error" and the stick is left half-updated. The
// box then boot-syncs its OLD files back onto NAND, reverting the OTA. A
// fsck.vfat -a clears the dirty FAT first so the whole set writes cleanly
// (verified live: an 11 MB write that failed before succeeded after fsck).
// Every partition of a stick is a candidate, not only the first: a GPT stick
// carries an EFI system partition first and STR's files on the second (#2597).
// The boot scripts read such a stick, so a refresh that missed it would leave
// its old files to undo the update at the next boot.
//
// A stick that has sat in the box since a previous session is sometimes not
// re-enumerated as a block node after a reboot/standby, so the device probe
// found nothing and we wrongly logged "no stick" (Jens, live 2026-06-17:
// "USB stick detection is still unreliable; the inserted stick may need
// re-mounting before the OTA"). So before probing we nudge the SCSI layer to
// rescan, then run the device loop up to 3 times with a 1 s settle so a stick
// that appears a beat late is still caught. The marker check matches the
// agent's stickReallyMounted (#179): any STR program file, not just
// install.sh, so a stick written by any sticksetup vintage is recognised. The
// devices actually seen are echoed for diagnostics when the probe still finds
// nothing.
const mountStickScript = `PATH=/usr/sbin:/sbin:/usr/bin:/bin:$PATH
MP=""; DEV=""; SEEN=""
mkdir -p /tmp/str-stick
# Best-effort USB/SCSI re-enumeration for a stick inserted but not yet showing
# a block node. Ignored where the scan node is absent.
for h in /sys/class/scsi_host/host*/scan; do [ -e "$h" ] && echo "- - -" > "$h" 2>/dev/null; done
has_marker() { [ -f "$1/install.sh" ] || [ -f "$1/version.txt" ] || [ -f "$1/run.sh" ] || [ -f "$1/streborn-armv7l" ]; }
attempt=1
while [ "$attempt" -le 3 ]; do
  for dev in /dev/sd[a-d][0-9] /dev/sda /dev/sdb; do
    [ -b "$dev" ] || continue
    case " $SEEN " in *" $dev "*) ;; *) SEEN="$SEEN $dev" ;; esac
    cur=$(grep "^$dev " /proc/mounts | cut -d' ' -f2 | head -1)
    if [ -n "$cur" ]; then
      # Mounted but not STR's (a music stick): leave it exactly as it is.
      has_marker "$cur" || continue
      umount "$cur" 2>/dev/null
      # Still mounted (umount busy)? Use that mount as-is; do NOT fsck a mounted FS
      # or mount the same device twice (a double vfat mount corrupts writes).
      cur2=$(grep "^$dev " /proc/mounts | cut -d' ' -f2 | head -1)
      if [ -n "$cur2" ]; then
        if has_marker "$cur2"; then MP="$cur2"; DEV="$dev"; break; fi
        continue
      fi
    fi
    # Device is unmounted now: fsck the (possibly dirty) FAT, then mount fresh.
    umount /tmp/str-stick 2>/dev/null
    # One that was not mounted at all gets a read-only look first, so a stick
    # that is not STR's is never fscked or mounted read-write. When even the
    # read-only mount fails, go on as before: that is the dirty stick the fsck
    # is there for.
    if [ -z "$cur" ] && mount -t vfat -o ro "$dev" /tmp/str-stick 2>/dev/null; then
      if has_marker /tmp/str-stick; then look=str; else look=foreign; fi
      umount /tmp/str-stick 2>/dev/null || continue
      [ "$look" = str ] || continue
    fi
    fsck.vfat -a "$dev" >/dev/null 2>&1 || dosfsck -a -w "$dev" >/dev/null 2>&1
    if mount -t vfat "$dev" /tmp/str-stick 2>/dev/null; then
      if has_marker /tmp/str-stick; then MP=/tmp/str-stick; DEV="$dev"; break; fi
      umount /tmp/str-stick 2>/dev/null
    fi
  done
  [ -n "$MP" ] && break
  attempt=$((attempt+1))
  sleep 1
done
echo "STR_STICK_SEEN=$SEEN"
if [ -n "$MP" ]; then echo "STR_STICK_MP=$MP"; echo "STR_STICK_DEV=$DEV"; else echo STR_STICK_NONE; fi`

// mountStick locates the STR USB stick on the box and ensures it is mounted,
// returning the mount point and backing block device (e.g. /dev/sda1). It
// reuses an existing vfat mount that already carries install.sh; otherwise it
// mounts the first candidate vfat partition that does at /tmp/str-stick. ok is
// false when no STR stick is present. The mount persists across the SSH session
// so the subsequent per-file writes reach it.
func (a *App) mountStick(host string) (mountPoint, device string, ok bool) {
	out, err := boxSSHOutput(host, mountStickScript, 45*time.Second)
	if err != nil {
		a.logger.Info("OTA stick refresh: stick probe/mount failed", "host", host, "err", err, "out", strings.TrimSpace(out))
		return "", "", false
	}
	mp := lineValue(out, "STR_STICK_MP=")
	dev := lineValue(out, "STR_STICK_DEV=")
	if mp == "" {
		// Surface which block devices were present so a bundle shows whether the
		// stick simply was not inserted vs. inserted-but-unreadable.
		a.logger.Info("OTA stick refresh: no STR stick found on the box, nothing to refresh",
			"host", host, "devicesSeen", strings.TrimSpace(lineValue(out, "STR_STICK_SEEN=")))
		return "", "", false
	}
	a.logger.Info("OTA stick refresh: stick mounted", "host", host, "mount", mp, "device", dev)
	return mp, dev, true
}

// unmountStick flushes the stick writes to flash and detaches it so they survive
// the imminent post-OTA reboot: a plain write to a vfat stick sits in the USB
// controller cache and is otherwise lost (project_durable_stick_write). The
// SYNCHRONIZE CACHE + STOP UNIT via the block device's "delete" node commits it;
// the stick re-mounts (updated) on the next boot, when the stick->NAND sync runs.
func (a *App) unmountStick(host, mountPoint, device string) {
	cmd := "sync; umount " + mountPoint + " 2>/dev/null"
	if base := blockDeviceBase(device); base != "" {
		cmd += "; echo 1 > /sys/block/" + base + "/device/delete 2>/dev/null"
	}
	_ = boxSSHFireAndForget(host, cmd, 8*time.Second)
}

// lineValue returns the text after prefix on the first line that starts with it,
// trimmed, or "".
func lineValue(out, prefix string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	return ""
}

// blockDeviceBase maps a partition device path to its whole-disk basename for the
// /sys/block/<name>/device/delete flush: "/dev/sda1" -> "sda". Returns "" for an
// empty or unrecognised device.
func blockDeviceBase(device string) string {
	d := strings.TrimPrefix(device, "/dev/")
	if d == "" || strings.ContainsAny(d, "/ ") {
		return ""
	}
	// Strip a trailing partition number (sda1 -> sda). USB sticks are sd*.
	return strings.TrimRight(d, "0123456789")
}

// isConnDropErr reports whether an HTTP OTA error is a transport-level
// connection drop (the agent restarting after it accepted the binary, or a BCO
// :17008 redirect closing mid-stream) rather than a clean HTTP rejection.
// updateAgentViaHTTP returns a "status N: ..." error only for a real >= 400
// response (binary received and refused, so it definitely did not apply);
// anything else came from client.Do and is a drop. On a drop the OTA may well
// have landed, so the outcome is decided by the post-OTA version poll, not by
// surfacing a hard failure.
func isConnDropErr(err error) bool {
	if err == nil {
		return false
	}
	return !strings.Contains(err.Error(), "status ")
}

// isCleanHTTPReject reports whether an OTA push error carries a real HTTP
// >= 400 status: the box received the upload and refused it, so re-sending
// the identical bytes cannot change the answer and retry loops must stop
// (a 2026-07-09 storm re-streamed the 16 MB engine ~30 times at a box that
// kept answering 500). streamPostBinary formats these as "status N: ...".
func isCleanHTTPReject(err error) bool {
	return err != nil && strings.Contains(err.Error(), "status ")
}

// isTimeoutLikeErr reports whether an OTA error is a transport timeout or
// connection drop rather than a definite rejection. A timeout (including the
// "context deadline exceeded (Client.Timeout or context cancellation while
// reading body)" text Go emits, common when a slow link or an HTTP-inspecting
// security suite such as Norton stalls the transfer) does NOT mean the OTA
// failed: the binary may have landed and the box may be rebooting. Such cases
// are deferred to the caller's post-OTA /api/agent/version poll instead of
// being surfaced as a hard "Update failed". A clean ">= 400 status N" reply is
// the only HTTP outcome that proves the binary was refused, so it is excluded.
func isTimeoutLikeErr(err error) bool {
	if err == nil {
		return false
	}
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return true
	}
	if strings.Contains(err.Error(), "status ") {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"deadline exceeded", "client.timeout", "while reading body", "timeout", "connection reset", "broken pipe"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// updateAgentPreflight checks that /api/agent/version on host:port really
// answers as STR (JSON envelope containing a "version" key). A success
// here is the green light for the 10 MB HTTP POST. Any other response
// shape (HTML error, plain text, missing field, non-200) means the
// listener is something else — almost certainly Bose's SoftwareUpdate
// service on a Series-I box without an active shim, where the 1.5 KB
// POST buffer guarantees failure.
func (a *App) updateAgentPreflight(host string, port int) error {
	// boxDo tries both agent ports (:8888 and the :17008 redirect) and caches the
	// one that answers, so the subsequent updateAgentViaHTTP POST (which builds its
	// URL via baseURL -> cachedPort) targets that same working port. Forcing :8888
	// here would wrongly reject a box that only answers on the alternate port.
	resp, err := a.boxDo(host, port, http.MethodGet, "/api/agent/version", "", "")
	if err != nil {
		return fmt.Errorf("GET /api/agent/version on %s: %w", host, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	snip := string(body)
	if len(snip) > 200 {
		snip = snip[:200] + "..."
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d on %s — body=%q", resp.StatusCode, host, snip)
	}
	var probe map[string]any
	if jerr := json.Unmarshal(body, &probe); jerr != nil || probe["version"] == nil {
		return fmt.Errorf("%w on %s (ct=%q body=%q) — likely Bose SoftwareUpdate, agent OTA via HTTP would hit the 1.5 KB POST buffer",
			errPreflightNotSTR, host, resp.Header.Get("Content-Type"), snip)
	}
	return nil
}

// errPreflightNotSTR marks a preflight reply that positively identified a
// non-STR listener (a 200 whose body is not the agent's version JSON: Bose's
// own SoftwareUpdate service). That verdict is permanent for this boot, so
// the settle-retry below must not wait on it.
var errPreflightNotSTR = errors.New("listener is not STR")

// otaPreflightSettleWindow / otaPreflightSettleStep bound the preflight
// re-poll before the SSH-OTA escalation. A power-cycled speaker has its agent
// answering well inside two minutes; a genuinely shim-less box just spends
// this window before the SSH fallback it would have taken anyway.
const (
	otaPreflightSettleWindow = 2 * time.Minute
	otaPreflightSettleStep   = 10 * time.Second
)

// preflightSettleRetry re-polls a rejected preflight before the caller
// escalates to SSH-OTA. Live 2026-07-31 (support mail, "SoundTouch 79E31A"):
// the user power-cycled the speaker and clicked update ~15 s into the boot.
// The agent was not listening yet, the box's own :17008 listener answered the
// version read with a bare 400, and the app escalated straight to the SSH
// path — whose :17000 stick-free unlock REBOOTS the box and whose pre-clean
// drops the Spotify engine when NAND is tight — all for a speaker that would
// have answered normally a minute later. Waiting is strictly cheaper than
// that cascade. A positive Bose-SoftwareUpdate identification
// (errPreflightNotSTR) stays a hard rejection: on a shim-less Series-I box
// waiting cannot help.
func (a *App) preflightSettleRetry(host string, port int, perr error) error {
	if errors.Is(perr, errPreflightNotSTR) {
		return perr
	}
	// This machine has no route to the speaker's network, so the probe never
	// reached the wire. Two minutes of re-polling cannot change that, and the
	// SSH escalation behind it fails on the same syscall (a reporter,
	// 2026-09-10: the app waited the full window and then tried SSH, which
	// answered "ssh: connect to host ... port 22: Network is unreachable").
	if noNetworkHere(perr) {
		a.recordOTA(host, "preflight: this computer has no network route to the speaker, so nothing was sent; not waiting and not escalating")
		a.logger.Info("update agent: no local network route, skipping the settle window", "host", host, "err", perr)
		return perr
	}
	a.recordOTA(host, fmt.Sprintf("preflight rejected (%v) -> waiting up to %s for the speaker to settle (a booting speaker answers only once its agent is up) before anything invasive", perr, otaPreflightSettleWindow))
	a.logger.Info("update agent: preflight rejected, settle-polling before the SSH escalation", "host", host, "err", perr)
	deadline := time.Now().Add(otaPreflightSettleWindow)
	for time.Now().Before(deadline) {
		select {
		case <-a.appCtx().Done():
			return perr
		case <-time.After(otaPreflightSettleStep):
		}
		if err := a.updateAgentPreflight(host, port); err == nil {
			a.recordOTA(host, "preflight: speaker settled, continuing over HTTP")
			a.logger.Info("update agent: speaker settled during the preflight re-poll, staying on the HTTP path", "host", host)
			return nil
		} else if errors.Is(err, errPreflightNotSTR) {
			// The listener resolved into a definite non-STR identity; stop waiting.
			return err
		} else {
			perr = err
		}
	}
	a.recordOTA(host, "preflight: speaker did not settle within the window, falling back to SSH: "+perr.Error())
	return perr
}

func (a *App) updateAgentViaHTTP(host string, port int, bin []byte) (bodySent bool, err error) {
	return a.postAgent(host, port, bin, nil)
}

// updateAgentPacked is updateAgentViaHTTP for a packed update (otapacked.go).
func (a *App) updateAgentPacked(host string, port int, p *packedAgent) (bodySent bool, err error) {
	return a.postAgent(host, port, p.gz, p.header)
}

func (a *App) postAgent(host string, port int, bin []byte, header http.Header) (bodySent bool, err error) {
	body, sent, err := a.streamPost(host, port, "/api/agent/update", bin, header)
	if err != nil {
		return sent, err
	}
	// Journal which apply mode the agent chose (the 200 reply carries
	// {mode: "ram-staged"} on the tier-3 path). A RAM-staged swap has its own
	// failure modes (see the swap helper), so a later "version never changed"
	// report needs to show which path ran.
	if strings.Contains(body, "ram-staged") {
		a.recordOTA(host, "apply mode: ram-staged (tier 3 — agent exits, detached helper swaps the binary and reboots)")
	}
	return sent, nil
}

// streamPostBinary POSTs bin to path on the agent, streaming the body with a
// live progress event ("box:update:progress") and the same abort policy the
// agent OTA settled on: no total deadline (a 10 MB push to a busy box over slow
// Wi-Fi can take minutes), a 60 s upload-stall watchdog, and a bounded
// post-upload reply window. Shared by the agent-binary update and the
// go-librespot sidecar push so they cannot drift on transfer behavior.
func (a *App) streamPostBinary(host string, port int, path string, bin []byte) (reply string, bodySent bool, err error) {
	return a.streamPost(host, port, path, bin, nil)
}

// streamPost is streamPostBinary with extra request headers.
func (a *App) streamPost(host string, port int, path string, bin []byte, header http.Header) (reply string, bodySent bool, err error) {
	url := a.baseURL(host, port) + path
	// No total-transfer deadline. Streaming the ~10 MB agent to a busy box over slow
	// Wi-Fi can legitimately take minutes, and the old fixed 240 s cap killed
	// still-progressing uploads with "context deadline exceeded (Client.Timeout ...
	// while reading body)". The abort conditions instead: a genuine upload stall (no
	// bytes for 60 s), the box failing to begin its reply after the upload
	// (ResponseHeaderTimeout, which covers the NAND write on the modest ARM CPU), and
	// app shutdown (appCtx). Matches the in-app self-update download.
	ctx, cancel := context.WithCancel(a.appCtx())
	defer cancel()

	total := int64(len(bin))
	// Stream the body through a counting reader so the UI can show an upload
	// percentage and live throughput (the box reads the body as we send it),
	// instead of a blind "uploading" spinner that looks frozen on a slow link.
	prog := newTransferProgress(a, "box:update:progress", total, host)
	uploadDone := make(chan struct{})
	// finished is set once the whole body has been read by the transport. It
	// is atomic because the transport reads the body on its own goroutine,
	// and that goroutine can still be inside Read when Do has already
	// returned an error to this one.
	var finished atomic.Bool
	// transferred feeds the stall watchdog below with the cumulative byte
	// count the HTTP transport has consumed.
	var transferred atomic.Int64
	meter := newMeteredReader(bytes.NewReader(bin))
	defer func() {
		noteUpload(uploadRate{host: host, route: "http", what: path, sent: meter.n.Load(), total: total, dur: meter.took(), err: err})
	}()
	body := &countingReader{r: meter, onProgress: func(n int64) {
		prog.report(n)
		transferred.Store(n)
		if n >= total {
			// Body fully streamed. Stop the upload-stall watchdog so the box's
			// NAND-write + reply window (bounded by ResponseHeaderTimeout) is not
			// mistaken for a stall. The swap makes the close happen once.
			if finished.CompareAndSwap(false, true) {
				close(uploadDone)
			}
		}
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, body)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	for k := range header {
		req.Header.Set(k, header.Get(k))
	}
	req.ContentLength = total

	// Upload-stall watchdog. Two shapes of a dead transfer, both paid for:
	// total silence, and the TRICKLE - a Wi-Fi black hole where the OS keeps
	// retransmitting a few bytes at a time, so a beat-reset watchdog is fed
	// forever while nothing real moves (field 2026-08-19: an engine push sat
	// 15 minutes at 12.6 of 16.5 MB until macOS's own TCP give-up surfaced as
	// a broken pipe; the speaker had aborted 12 minutes earlier). The check is
	// therefore a progress RATE: every 30 s the transferred count must have
	// grown by a real amount, or the transfer is dead and waiting helps nobody.
	go func() {
		const window = 30 * time.Second
		const minProgress = 64 * 1024 // bytes per window; any live link beats this
		t := time.NewTicker(window)
		defer t.Stop()
		last := int64(0)
		for {
			select {
			case <-ctx.Done():
				return
			case <-uploadDone:
				return
			case <-t.C:
				cur := transferred.Load()
				if cur-last < minProgress {
					cancel()
					return
				}
				last = cur
			}
		}
	}()

	client := &http.Client{
		// No total Timeout (see above); only connect and post-upload-reply are bounded.
		Transport: &http.Transport{
			Proxy:                 speakerProxy,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ResponseHeaderTimeout: 180 * time.Second,
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		// finished tells the caller whether the whole binary reached the box
		// before the connection died: a drop AFTER a full upload is the
		// self-replacing agent rebooting, not a failed transfer.
		return "", finished.Load(), err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if httpReplyMeansNANDFull(resp.StatusCode, string(body)) {
			return "", finished.Load(), &nandFullError{status: resp.StatusCode, detail: string(body)}
		}
		if strings.Contains(string(body), speakerBusyCode) {
			return "", finished.Load(), fmt.Errorf("%w (status %d)", errSpeakerBusy, resp.StatusCode)
		}
		return "", finished.Load(), fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
	}
	// The success reply is small JSON (e.g. {mode: "ram-staged"}); return it so
	// the agent-update caller can journal the chosen apply mode.
	replyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return string(replyBytes), finished.Load(), nil
}

// updateAgentViaSSH streams bin into /mnt/nv/streborn/bin/streborn-armv7l
// over SSH, then SIGTERMs the running agent so run.sh's watchdog respawns
// it from the new file. Each step's failure is reported with concrete
// context so the desktop's error toast tells the user what to look at
// instead of "ssh: exit 1".
// closeAgentSSH takes back an SSH port STR opened for this boot. Used when an
// update failed before the reboot that would have closed it by itself. The
// agent refuses on a speaker whose owner opted in, so this cannot shut a port
// somebody wants open. Silent on an older agent that has no such endpoint:
// there the port closes on the next restart, as it always did.
func (a *App) closeAgentSSH(host string, port int) {
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/agent/ssh", "application/json", `{"closeNow":true}`)
	if err != nil {
		a.logger.Info("close-ssh: the speaker did not answer, the port closes on its next restart", "host", host, "err", err)
		return
	}
	defer resp.Body.Close()
	a.logger.Info("close-ssh: asked the speaker to close the port opened for the stick refresh", "host", host, "status", resp.StatusCode)
}

// enableAgentSSH asks the running agent to start the box's sshd via its
// /api/agent/enable-ssh endpoint (LAN-gated agent-side; the marker it writes
// lives in tmpfs, so sshd stays closed again after the next reboot). Used
// before an SSH-OTA against a pre-v0.9.26 agent whose HTTP upload path cannot
// be trusted with large bodies. Best-effort: updateAgentViaSSH retries its
// handshake and has its own :17000 escalation, so a failure here costs
// nothing.
func (a *App) enableAgentSSH(host string, port int) {
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/agent/enable-ssh", "application/json", "{}")
	if err != nil {
		a.logger.Info("enable-ssh: agent endpoint not reachable", "host", host, "err", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	a.logger.Info("enable-ssh: requested from agent", "host", host, "status", resp.StatusCode, "resp", strings.TrimSpace(string(body)))
	// Give sshd a moment to bind before the handshake probes start.
	time.Sleep(2 * time.Second)
}

// sshHandshakeFailure is the error for an SSH handshake that did not end in
// the STR_SSH_OK marker. That happens with an error (the connection did not
// come up) and without one (it did, and the speaker's shell answered something
// else or nothing), so the error is wrapped only when there is one.
func sshHandshakeFailure(err error, hello string) error {
	hello = strings.TrimSpace(hello)
	if err != nil {
		return fmt.Errorf("ssh handshake failed: %w (%s)", err, hello)
	}
	if hello == "" {
		return errors.New("ssh handshake failed: the speaker accepted the connection but did not answer")
	}
	return fmt.Errorf("ssh handshake failed: the speaker answered something unexpected (%s)", hello)
}

func (a *App) updateAgentViaSSH(host string, bin []byte) error {
	// 4 spaced attempts (sshHandshake): the OTA path runs when the box is
	// busiest, exactly where the one-shot 8 s attempt used to flake (#114).
	if hello, err := sshHandshake(host, 4); err != nil || !strings.Contains(hello, "STR_SSH_OK") {
		// SSH is closed (opt-in since v0.8.1). Before giving up, open it
		// stick-free via the box's :17000 setup port — the same unlock the
		// install path uses. This is the ONLY remote rescue for a box stuck
		// on a pre-reclaim agent (< v0.8.34, e.g. v0.8.32) whose NAND is full:
		// that old agent cannot free space during an HTTP update and SSH is
		// off, so the update otherwise dead-ends at "ssh handshake failed"
		// (Peter's ST10, 2026-07-09). Once SSH is open, the SSH upload command
		// below frees the NAND (drops the ~16 MB engine when tight) and pushes
		// the fresh agent, after which the box self-manages space. Only when
		// :17000 answers (ensureSSHOpen probes it and does nothing otherwise).
		// Stock cloud URLs are restored on both outcomes in there, so the
		// injected str-setup.invalid never leaves the box marge-checking a dead
		// host (the light-bar sweep), and a failed unlock also reboots the box.
		opened, _, _ := a.ensureSSHOpen(host, "", sshUnlockOptions{tag: "SSH-OTA"})
		if opened {
			a.logger.Info("SSH-OTA: SSH opened stick-free via :17000; continuing the update over SSH", "host", host)
		} else {
			if hello, err := sshHandshake(host, 2); err != nil || !strings.Contains(hello, "STR_SSH_OK") {
				return sshHandshakeFailure(err, hello)
			}
		}
	}
	// mkdir + cat in one ssh-with-stdin session so a missing parent dir on
	// a freshly-installed box does not need a separate round-trip. The
	// 120 s timeout covers a 10 MB upload over slow Wi-Fi with the
	// speaker's modest CPU spending time on SSH crypto.
	// Pre-clean before staging the .new so the SSH path is a real rescue on a full
	// box, not a second failure: drop a stranded SSH-repair staging dir (the ~28 MB
	// streborn-install that filled a ST30, #ST30 Daniel) and the same regenerable
	// junk the agent's reclaimNAND clears, then write the fresh temp. Mirrors
	// reclaimNAND + run.sh cleanup_nand; the agent runs from streborn/bin so the
	// staging dir is always safe to drop. Best-effort, folded into the one session.
	// When the NAND is still too tight for the agent .new after the cheap reclaim,
	// drop the ~16 MB go-librespot engine too (regenerable: the post-OTA
	// EnsureSpotifyEngine re-delivers it). Gated on a df check so a roomy box keeps
	// its engine and does not re-fetch it every SSH update (#119). Mirrors the
	// on-box reclaimSpotifyEngine second tier.
	preamble := sshAgentPushPreamble(sshPushNeedKB(int64(len(bin))))
	// sshPushFile streams to .new, reads the on-box byte count back (the
	// session can end "successfully" while the file never landed: stream cut,
	// ENOSPC, or a reboot racing the write; live 2026-07-31), content-verifies
	// (sha256sum, else md5sum, else size: consecutive releases are byte-equal
	// in size, so a stale same-size file would pass a size check) and only
	// then renames the verified file over the live agent and syncs (#381).
	if err := sshPushFile(host, agentBinaryPath, bin, sshPushOptions{preamble: preamble}); err != nil {
		return agentSSHPushError(err, len(bin))
	}
	// Always reboot after the binary swap. Jens 2026-06-01: an OTA that
	// only SIGTERMs the agent and relies on run.sh's watchdog respawn
	// leaves a dirty post-update state. The new binary came up but the
	// app showed no presets, because the boot-time preset push and the
	// leave-OOB full re-sync (cmd/agent reconcileOnce forceFull) only run
	// on a real boot, not on a live process restart; and OTA replaces
	// only the binary, so the NAND run.sh + rc.local otherwise stay at
	// the pre-OTA vintage (project_ota_only_replaces_binary). A clean
	// reboot fixes both: the new binary self-deploys its matching
	// run.sh/rc.local on boot AND the preset reconcile runs from clean.
	// Detached so the SSH session returns before the box drops off the
	// LAN. sync first so the just-renamed binary is flushed to NAND.
	// boxReboot is the shared hardened form (this OTA path is where that
	// form originated).
	//
	// Deliver the go-librespot sidecar over the SAME SSH session-class before
	// the reboot, so a box that fell to the SSH path (HTTP preflight rejected)
	// also gets Spotify. Best-effort: an SSH sidecar failure logs but never
	// fails the agent OTA. The reboot below brings up the fresh agent that picks
	// up the binary.
	a.pushSidecarViaSSH(host)
	_ = boxReboot(host)
	a.noteRestartRequested(host)
	return nil
}

// sshPushNeedKB is the free space, in the kB that df -k prints, the on-box
// space check of an SSH push asks for before it writes rawLen bytes to
// /mnt/nv. The agent update over SSH drops the Spotify engine below this
// figure; the engine push over SSH drops the old engine below it and gives up
// when the speaker is still below it afterwards.
//
// It is nandNeedCompressed in df's unit, rounded up. The check on the speaker
// compares against the same pessimistic UBIFS free figure the agent reports
// as nandFreeBytes, so it must credit compression like every other app-side
// gate. Until 2026-11-10 it asked for the raw size plus 2 MB: a speaker with
// 13 to 18 MB free was handed the 16 MB engine over HTTP and refused it over
// SSH, after the SSH preamble had already deleted the old one, and an agent
// update over SSH dropped the engine on speakers that had room for both.
// Measured on a SoundTouch Portable (TestLiveSSHEnginePushOnTightStorage):
// the engine landed and verified with the free figure set just above this
// need.
func sshPushNeedKB(rawLen int64) int64 {
	return (nandNeedCompressed(rawLen) + 1023) / 1024
}

// sshStopEngineCmd ends the running Spotify engine after an SSH push deleted
// its file to make room. A deleted file keeps its space for as long as a
// process has it open, so without this the deletion freed nothing while the
// engine ran: measured on a SoundTouch Portable on 2026-11-10, df read
// 9204 kB before the rm and 9216 kB after it, and 18596 kB once the engine
// process was gone. The engine push then gave up with STR_NO_SPACE having
// already deleted the old engine, and the agent push ran into a full NAND.
// The engine is being replaced or the speaker restarts right after, so
// nothing is lost by stopping it; the agent cannot restart it without its
// file. The sync and the pause let UBIFS report the space.
const sshStopEngineCmd = "killall go-librespot 2>/dev/null; sleep 2; sync;"

// pushSidecarViaSSH writes the embedded go-librespot sidecar to
// /mnt/nv/streborn/bin/go-librespot over SSH (the fallback delivery for boxes
// whose HTTP listener is Bose's, taken alongside updateAgentViaSSH). Mirrors the
// agent-binary upload: stream to .new, size-verify, chmod, atomic rename, then
// stamp the content hash. Best-effort: every failure is logged and swallowed.
func (a *App) pushSidecarViaSSH(host string) {
	if !agentbin.GoLibrespotAvailable() {
		return
	}
	// The Raspberry Pi speaker takes no Spotify engine; never write one to it.
	if ver, err := a.BoxAgentVersion(host, 0); err == nil && ver["piSpeaker"] == "true" {
		a.recordOTA(host, "sidecar: skipped, the speaker is a Raspberry Pi (no Spotify engine)")
		return
	}
	bin := agentbin.GoLibrespotBytes()
	const dst = "/mnt/nv/streborn/bin/go-librespot"
	// Space gate, mirroring updateAgentViaSSH's df check (#270): the .new copy
	// must fit NEXT TO whatever is on the NAND. When it does not, drop the old
	// engine first (regenerable - this push replaces it anyway) and re-check;
	// if the box still cannot hold it, skip instead of writing a truncated
	// binary into ENOSPC (that is what happened live on a tight ST20). The
	// post-OTA EnsureSpotifyEngine retries once space frees.
	needKB := sshEngineNeedKB(int64(len(bin)))
	preamble := fmt.Sprintf("free=$(df -k /mnt/nv 2>/dev/null | tail -1 | awk '{print $(NF-2)}'); "+
		"if [ \"${free:-0}\" -lt \"%d\" ]; then rm -f %s %s.sha256 2>/dev/null; %s fi; "+
		"free=$(df -k /mnt/nv 2>/dev/null | tail -1 | awk '{print $(NF-2)}'); "+
		"if [ \"${free:-0}\" -lt \"%d\" ]; then echo STR_NO_SPACE; exit 1; fi; ", needKB, dst, dst, sshStopEngineCmd, needKB)
	sum := sha256.Sum256(bin)
	sha := hex.EncodeToString(sum[:])
	// Content-verify (sha256sum, else md5sum, else size, same rationale as
	// the agent binary above) and sync so the engine survives the reboot that
	// follows the agent swap (an unsynced engine vanished across exactly that
	// reboot, deqw 2026-07-12). The content hash is stamped next to the engine
	// after the rename so the agent can report it.
	err := sshPushFile(host, dst, bin, sshPushOptions{
		preamble:    preamble,
		needBytes:   needKB * 1024,
		afterRename: fmt.Sprintf("printf %%s %s > %s.sha256", sha, dst),
	})
	var verifyErr *sshPushVerifyError
	switch {
	case err == nil:
		a.logger.Info("sidecar push (SSH): go-librespot delivered over OTA", "host", host, "bytes", len(bin))
	case errors.Is(err, errInsufficientNAND):
		a.logger.Warn("sidecar SSH push skipped: NAND cannot hold the engine (agent OTA still proceeds; delivered later once space frees)", "host", host, "needKB", needKB)
	case errors.As(err, &verifyErr):
		a.logger.Warn("sidecar SSH content-verify/rename failed (agent OTA still proceeds)", "host", host, "err", verifyErr.err, "out", strings.TrimSpace(verifyErr.out))
	default:
		a.logger.Warn("sidecar SSH upload failed (agent OTA still proceeds)", "host", host, "err", err)
	}
}

// agentBinaryPath is where the agent lives on the speaker's NAND; the SSH-OTA
// writes the new one next to it and renames it over.
const agentBinaryPath = "/mnt/nv/streborn/bin/streborn-armv7l"

// agentSSHPushError words an sshPushFile failure the way the SSH-OTA always
// reported it: these texts reach the user as the update failure.
func agentSSHPushError(err error, n int) error {
	var up *sshPushUploadError
	var short *sshPushShortError
	var ver *sshPushVerifyError
	switch {
	case errors.As(err, &up):
		return fmt.Errorf("ssh upload (%d bytes) failed: %w (%s)", n, up.err, strings.TrimSpace(up.out))
	case errors.As(err, &short):
		return fmt.Errorf("ssh upload did not land intact: expected %d bytes on the box, session said %q — NAND full or the stream was cut (the speaker keeps its current agent)", n, discovery.LastN(strings.TrimSpace(short.out), 160))
	case errors.As(err, &ver):
		return fmt.Errorf("ssh content-verify or rename failed: %w (%s)", ver.err, strings.TrimSpace(ver.out))
	}
	return err
}
