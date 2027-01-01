package webui

// RAM-first receive for a tight speaker.
//
// The deferred engine drop (prepareBinaryWriteDeferred + engineReclaimGate)
// keeps the Spotify engine until the body has filled the NAND to the margin.
// On a speaker that is only a little short that buys almost nothing: a BCO ST
// with 4.9 MB free and a 17.5 MB agent reached the margin after 1.8 MB, the
// engine went, and the transfer died at 3 MB anyway (2026-10-26). The speaker
// kept its old agent and lost Spotify, the exact outcome the deferral was for.
//
// So when statfs predicts the shortage and the speaker has the memory, the
// whole body goes into a RAM stage (the tmpfs the tier-3 swap already uses)
// first, hashed as it streams. Only once the last byte is in and the size
// checks pass is the engine dropped (reclaimEngineForWrite, with the engine
// stop hook and the dropped-for-update marker), and the staged binary is then
// copied onto the NAND temp path and installed exactly like a normal receive.
// A transfer that breaks off at any point before that leaves the engine and
// its marker alone and removes the stage.
//
// If the copy onto the NAND runs out of space even after the drop, the binary
// is still complete in the RAM stage, which is precisely what the tier-3 swap
// (armRAMStagedSwap) installs from, so the stage is handed over to the swap
// path and the result is reported as ramStaged instead of failing.
//
// Every RAM-first receive stages under its OWN name (ramFirstStagePrefix plus
// the PID and a sequence number), never at the shared swap path. The server
// sets no ReadTimeout, so a request whose link died can sit in its read until
// TCP gives up while the app's retry is already streaming; with one shared path
// the two would delete each other's stage, and the survivor would drop the
// engine and then find no stage to copy. A stage stays registered as in use
// until its install has passed the flash verify (releaseRAMFirstStage), so the
// leftover cleanup never takes a stage another receive still owns.

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/boxmem"
)

// ramFirstMemFloor is the MemAvailable that must remain AFTER the whole body
// sits in the RAM stage, or the route is not taken. The value and the field
// history behind it live in boxmem.RAMStageFloor, which the desktop app's SSH
// repair install shares, so the two RAM stages cannot drift apart. The engine
// is stopped right after the stage completes, which hands back its RSS on top
// of that.
const ramFirstMemFloor = boxmem.RAMStageFloor

// ramFirstStageSlack is the room the RAM stage directory must report beyond
// the binary itself, the same slack spillToRAMStage asks for.
const ramFirstStageSlack = 1 << 20

// ramFirstStagePrefix names the per-receive RAM-first stages, next to the
// swap's ramStageTarget in the same tmpfs.
const ramFirstStagePrefix = "streborn-ota.rf-"

// ramStageAvail and memAvailableKB are the two figures the route decision
// reads on a speaker (otaEffects.ramStageAvail, otaEffects.memAvailableKB).
func ramStageAvail(dir string) (int64, bool) {
	_, avail, ok := diskFree(dir)
	return avail, ok
}

func memAvailableKB() int64 {
	avail, _ := uploadMemKB()
	return avail
}

// ramFirstState is the receive routes' bookkeeping, part of otaState.
type ramFirstState struct {
	// ramFirstSeq numbers the RAM-first stages of this process.
	ramFirstSeq atomic.Uint64
	// ramFirstActive holds the RAM-first stages a receive or an install still
	// owns; the leftover cleanup skips them. The value is how many bytes the
	// stage still expects: memory that is spoken for, but that MemAvailable and
	// the free figure of the tmpfs still count as free. A spill registers the
	// shared swap stage here as well while it receives.
	ramFirstActiveMu sync.Mutex
	ramFirstActive   map[string]int64
	// receivesActive counts the agent receives in progress in this
	// process. The shared swap stage is only cleaned up by a receive that is
	// the only one, since a concurrent spill may be writing it.
	receivesActive atomic.Int32
	// tempOwner numbers the receives that write dst.new, which they all share.
	// The newest one owns the file (takeTemp). tempMu makes the question who
	// owns it and what follows from the answer one step: only the owner creates,
	// renames or removes the file, and removeStaleTemp removes it only while no
	// receive has it, each under tempMu.
	tempOwner atomic.Int64
	tempMu    sync.Mutex
	// tempFile is the file the newest create opened, under tempMu.
	tempFile *os.File
	// swapArmed is set once a tier-3 swap helper has been started: from then on
	// the shared swap stage belongs to that helper and this process neither
	// removes nor replaces it.
	swapArmed atomic.Bool
	// swapStageHeld is set while one receive writes the shared swap stage or
	// has its complete binary there on the way to the swap (claimSwapStage).
	swapStageHeld atomic.Bool
	// ramFirstStageFailed is set when writing a RAM-first stage failed on the
	// speaker's side (a full tmpfs, typically). The rest of this agent's life
	// takes the deferred route, so the app's retries do not keep running into
	// the same wall.
	ramFirstStageFailed atomic.Bool
}

// errReceiveSuperseded ends a receive whose temp file a later one has taken.
var errReceiveSuperseded = errors.New("a newer upload of the update has taken over")

// tempFile is one receive's hold on the shared dst.new. An upload that stalled
// ends (uploadStallLimit) while its own retry, or the app's push over SSH,
// already writes that file, so it must neither remove nor rename it then.
//
// Each receive writes a file of its own at that path (create), never into one
// that is already there. So what the owner has verified stays what it is until
// install puts it in place: a later upload can take the path from it, but not
// change the bytes.
//
// A push over SSH is another process: it opens the file by its name, truncates
// it and writes on in it next to the owner. install notices that only when the
// length differs. A mix of the right length is renamed over the agent, and the
// flash verify that follows every install (verifyBinaryOnFlash) finds what is
// wrong by then. It does not find what comes later: a "cat" that opened the
// file while it was the temp file goes on writing into it when it is the
// installed agent, also after the verify.
type tempFile struct {
	st   *ramFirstState
	path string
	id   int64
}

func (st *ramFirstState) takeTemp(path string) tempFile {
	return tempFile{st: st, path: path, id: st.tempOwner.Add(1)}
}

func (t tempFile) owned() bool { return t.st.tempOwner.Load() == t.id }

// create opens a new, empty file at the path, in place of whatever is there.
//
// The file of the upload before this one can still be open: that upload waits
// for its next bytes, or moves into RAM and receives the rest there. Removed but
// open, it would keep its room on the flash, which a tight speaker needs for
// this one, so it is emptied. Only through its own handle and only once no name
// leads to it: a push over SSH could have moved it over the agent, and emptying
// it by its name could hit a file that is about to be moved there.
func (t tempFile) create() (*os.File, error) {
	t.st.tempMu.Lock()
	defer t.st.tempMu.Unlock()
	if !t.owned() {
		return nil, uploadReadError{errReceiveSuperseded}
	}
	if t.st.swapArmed.Load() {
		// The helper is about to replace the agent, also one this installs.
		return nil, errSwapStageBusy
	}
	_ = os.Remove(t.path)
	if old := t.st.tempFile; old != nil && hasNoName(old) {
		_ = old.Truncate(0)
	}
	f, err := os.OpenFile(t.path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o755)
	t.st.tempFile = f
	return f, err
}

// is reports whether the file is still this receive's, whole: not taken by a
// later one, and with the written bytes, which a push over SSH would change.
// The caller holds tempMu.
func (t tempFile) is(written int64) bool {
	fi, err := os.Stat(t.path)
	return t.owned() && err == nil && fi.Size() == written
}

// remove deletes the file unless somebody else writes it.
func (t tempFile) remove(written int64) {
	t.st.tempMu.Lock()
	defer t.st.tempMu.Unlock()
	if t.is(written) {
		_ = os.Remove(t.path)
	}
}

// discard deletes the file, whatever is in it, unless a later receive has it.
func (t tempFile) discard() {
	t.st.tempMu.Lock()
	defer t.st.tempMu.Unlock()
	if t.owned() {
		_ = os.Remove(t.path)
	}
}

// install renames the complete file over dst (finishBinaryWrite).
func (t tempFile) install(dst string, written, need int64, st nandWriteState) error {
	t.st.tempMu.Lock()
	defer t.st.tempMu.Unlock()
	if !t.is(written) {
		return uploadReadError{errReceiveSuperseded}
	}
	return finishBinaryWrite(t.path, dst, filepath.Dir(dst), need, st)
}

// removeStaleTemp removes a temp file of the agent that an earlier process or
// upload left behind. mine is how many of the active receives are the caller's
// own (0 or 1). While another one runs, the file is that one's: its owner alone
// removes or replaces it. So it stays while the rescue agent or the swap helper
// writes the agent.
func (st *otaState) removeStaleTemp(path string, mine int32) {
	st.tempMu.Lock()
	defer st.tempMu.Unlock()
	if st.receivesActive.Load() > mine || st.agentWriteTaken() {
		return
	}
	_ = os.Remove(path)
}

// removeStaleTemps removes the temp files of interrupted writes in the agent's
// directory dir.
func (st *otaState) removeStaleTemps(dir string, mine int32) {
	temps, _ := filepath.Glob(filepath.Join(dir, "*.new"))
	for _, p := range temps {
		if filepath.Base(p) == filepath.Base(agentBinNANDPath)+".new" {
			st.removeStaleTemp(p, mine)
			continue
		}
		_ = os.Remove(p)
	}
}

// errSwapStageBusy answers an upload that needs the shared swap stage while
// another one has it.
var errSwapStageBusy = errors.New("another update is already waiting in this speaker's memory")

// claimSwapStage takes the shared swap stage for one receive. False while
// another receive has it or an armed helper is about to copy from it: opening
// it then would truncate the binary that replaces the agent on the NAND.
func (st *ramFirstState) claimSwapStage() bool {
	return !st.swapArmed.Load() && st.swapStageHeld.CompareAndSwap(false, true)
}

// releaseSwapStage gives the stage back after the holder removed it.
func (st *ramFirstState) releaseSwapStage() { st.swapStageHeld.Store(false) }

// copyStageToNAND copies the complete RAM stage into the NAND temp file out,
// syncs and closes it. Called through otaEffects.stageToNAND, so a test can
// make the NAND refuse the copy.
//
// The copy is written and synced in steps of nandCopyStep, and the pages of
// each step are handed back to the kernel. In one go the kernel could collect
// most of the agent as unwritten pages while a second copy of it already sat
// in the RAM stage. Two SoundTouch 20 updated from the phone while they played
// went into the copy with about 16 MB left and restarted in the middle of it,
// on their old version (#1798, #2821). A speaker with 17.6 MB left took 9.3 s
// for a copy the others did in 4.5 s.
//
// Before each step it asks whether out is still the file at its name. A newer
// upload replaces that file, but the open one keeps its room on the NAND until
// it is closed, and a tight volume does not hold both.
func copyStageToNAND(stage string, out *os.File, buf []byte) error {
	in, err := os.Open(stage)
	if err != nil {
		_ = out.Close()
		return fmt.Errorf("open RAM stage: %w", err)
	}
	defer func() { _ = in.Close() }()
	for err == nil {
		if !isFileAtItsName(out) {
			err = errReceiveSuperseded
			break
		}
		var n int64
		// The struct hides ReadFrom, so the bytes go through buf and the step
		// is really written when it is synced.
		n, err = io.CopyBuffer(struct{ io.Writer }{out}, io.LimitReader(in, nandCopyStep), buf)
		if err != nil || n == 0 {
			break
		}
		// The last step's sync is also the fsync before close (#381).
		if err = out.Sync(); err == nil {
			dropFileCache(out)
		}
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// isFileAtItsName reports whether the name f was opened by still leads to f.
func isFileAtItsName(f *os.File) bool {
	open, err := f.Stat()
	if err != nil {
		return false
	}
	named, err := os.Stat(f.Name())
	return err == nil && os.SameFile(open, named)
}

// nandCopyStep is how much of the agent copyStageToNAND writes between two
// syncs, and so the most it can leave waiting in memory.
const nandCopyStep = 1 << 20

// newRAMFirstStage returns a fresh stage path for one receive of need bytes,
// next to the swap stage swapStage, and registers it as in use. The caller
// holds ramFirstActiveMu.
func (st *ramFirstState) newRAMFirstStage(swapStage string, need int64) string {
	p := filepath.Join(filepath.Dir(swapStage),
		fmt.Sprintf("%s%d-%d", ramFirstStagePrefix, os.Getpid(), st.ramFirstSeq.Add(1)))
	st.expectLocked(p, need)
	return p
}

// expectLocked registers a stage that expects need bytes.
func (st *ramFirstState) expectLocked(p string, need int64) {
	if st.ramFirstActive == nil {
		st.ramFirstActive = map[string]int64{}
	}
	st.ramFirstActive[p] = max(need, 0)
}

// stageGot counts n bytes that have reached the stage p.
func (st *ramFirstState) stageGot(p string, n int64) {
	st.ramFirstActiveMu.Lock()
	defer st.ramFirstActiveMu.Unlock()
	if left, ok := st.ramFirstActive[p]; ok {
		st.ramFirstActive[p] = max(left-n, 0)
	}
}

// expectedLocked is what all stages together still expect.
func (st *ramFirstState) expectedLocked() int64 {
	var sum int64
	for _, left := range st.ramFirstActive {
		sum += left
	}
	return sum
}

// releaseRAMFirstStage removes a RAM-first stage and drops its registration.
// Safe to call with "" and more than once.
func (st *ramFirstState) releaseRAMFirstStage(p string) {
	if p == "" {
		return
	}
	_ = os.Remove(p)
	st.forgetRAMFirstStage(p)
}

// forgetRAMFirstStage drops the registration of a stage without touching any
// file (used once the stage has been renamed onto the swap path).
func (st *ramFirstState) forgetRAMFirstStage(p string) {
	st.ramFirstActiveMu.Lock()
	delete(st.ramFirstActive, p)
	st.ramFirstActiveMu.Unlock()
}

// removeStaleRAMFirstStages removes the RAM-first stages in dir that no
// receive of this process owns, and returns how many it removed.
func (st *ramFirstState) removeStaleRAMFirstStages(dir string) int {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	st.ramFirstActiveMu.Lock()
	defer st.ramFirstActiveMu.Unlock()
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), ramFirstStagePrefix) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if _, ok := st.ramFirstActive[p]; ok {
			continue
		}
		if os.Remove(p) == nil {
			removed++
		}
	}
	return removed
}

// swapHelperRunning reports whether another process's command line names the
// swap stage, which is how the detached tier-3 helper (sh -c <script>) shows
// up. procRoot is where it looks for processes (otaPaths.procRoot). When the
// process table cannot be read it answers true, so the caller keeps the stage.
func swapHelperRunning(procRoot, stage string) bool {
	ents, err := os.ReadDir(procRoot)
	if err != nil {
		return true
	}
	self := fmt.Sprint(os.Getpid())
	needle := []byte(stage)
	for _, e := range ents {
		name := e.Name()
		if name == "" || name[0] < '0' || name[0] > '9' || name == self {
			continue
		}
		b, err := os.ReadFile(filepath.Join(procRoot, name, "cmdline"))
		if err == nil && bytes.Contains(b, needle) {
			return true
		}
	}
	return false
}

// CleanStaleRAMStages runs once at agent start. An agent that was killed or
// crashed mid-receive leaves its stage in tmpfs, where it cannot be reclaimed
// (the speakers have no swap) and would hold up to ~18 MB of the memory the
// respawned agent and BoseApp run in. Every RAM-first stage goes, since no
// receive of this new process owns one yet. The shared swap stage goes only
// when no swap helper is reading it: the helper waits for the old agent to
// exit, and a watchdog respawn can start this agent while it still copies.
// The rescue agent's binary (ota_rescue.go) goes the same way, once neither
// this process nor any other runs or supervises it.
func CleanStaleRAMStages(logger *slog.Logger) {
	cleanStaleRAMStages(processOTAState, &productionOTAEffects, logger)
}

// cleanStaleRAMStages is CleanStaleRAMStages for the given state and effects.
func cleanStaleRAMStages(st *otaState, fx *otaEffects, logger *slog.Logger) {
	ramStageTarget, procRoot := fx.paths.ramStageTarget, fx.paths.procRoot
	dir := filepath.Dir(ramStageTarget)
	n := st.removeStaleRAMFirstStages(dir)
	swapStage := false
	if _, err := os.Stat(ramStageTarget); err == nil && !swapHelperRunning(procRoot, ramStageTarget) {
		swapStage = os.Remove(ramStageTarget) == nil
	}
	rescue := false
	if _, err := os.Stat(fx.paths.ramRescueBin); err == nil && !runningAsRescue(fx) && !swapHelperRunning(procRoot, fx.paths.ramRescueBin) {
		rescue = os.Remove(fx.paths.ramRescueBin) == nil
		_ = os.Remove(filepath.Dir(fx.paths.ramRescueBin))
	}
	if n > 0 || swapStage || rescue {
		logger.Info("removed RAM stages left behind by an earlier agent",
			"ramFirstStages", n, "swapStage", swapStage, "rescueBinary", rescue, "dir", dir)
	}
}

// ramFirstRoute decides, for a write where statfs predicted a NAND shortage,
// whether the body is received into RAM first (the answer is the stage for it,
// which the caller releases with releaseRAMFirstStage) or streamed onto the NAND
// with the deferred engine drop (""). Every decision is logged.
//
// The question and the claim on the memory are one step: uploads that start
// close together would otherwise all find the same memory free. What the other
// stages still expect counts as used. A single upload finds nothing expected.
func (s *Server) ramFirstRoute(need int64) (stage string) {
	st, fx := s.otaSt(), s.otaFx()
	stageDir := filepath.Dir(fx.paths.ramStageTarget)
	// Stages left behind by an earlier attempt would only make the figures
	// lie. The stage of a receive still running (a stalled request whose retry
	// this is) is kept, and the shared swap stage is only removed when no other
	// receive is running and no swap is armed.
	st.removeStaleRAMFirstStages(stageDir)
	if st.receivesActive.Load() <= 1 && !st.swapArmed.Load() && !st.swapStageHeld.Load() {
		_ = os.Remove(fx.paths.ramStageTarget)
	}
	st.ramFirstActiveMu.Lock()
	defer st.ramFirstActiveMu.Unlock()
	stageAvail, stageOK := fx.ramStageAvail(stageDir)
	memKB := fx.memAvailableKB()
	expected := st.expectedLocked()
	reason := ""
	switch {
	case need <= 0:
		reason = "upload size unknown"
	case st.ramFirstStageFailed.Load():
		reason = "an earlier RAM-first stage write failed"
	case !stageOK:
		reason = "RAM stage free space unknown"
	case stageAvail-expected < need+ramFirstStageSlack:
		reason = "RAM stage too small"
	case memKB < 0:
		reason = "MemAvailable unknown"
	case memKB*1024-expected < need+ramFirstMemFloor:
		reason = "MemAvailable would fall below the floor once the body is staged"
	}
	route := "ram-first"
	if reason != "" {
		route = "deferred"
	} else {
		stage = st.newRAMFirstStage(fx.paths.ramStageTarget, need)
	}
	slog.Info("OTA write: statfs predicts a NAND shortage, choosing the receive route",
		"route", route, "reason", reason, "needKB", need/1024,
		"memAvailableKB", memKB, "memFloorKB", ramFirstMemFloor/1024,
		"stageDir", stageDir, "stageAvailKB", stageAvail/1024, "stageAvailKnown", stageOK,
		"otherUploadsExpectKB", expected/1024)
	return stage
}

// errRAMFirstStageWrite marks a failure writing the RAM-first stage itself,
// as opposed to reading the body.
var errRAMFirstStageWrite = errors.New("RAM-first stage")

// receiveRAMFirst receives the whole body into its RAM stage, then drops
// the engine, copies the stage onto tmp and installs it over dst. See the file
// comment for the order and why. On success the stage is still in place and
// named by receivedAgent.ramFirstStage: the caller keeps it until the flash
// verify has passed (a mismatch is re-copied from it instead of making the app
// send the whole binary again) and then calls releaseRAMFirstStage. On every
// other way out, a panic included, the stage and its claim are released here.
func (s *Server) receiveRAMFirst(stage, tmp, dst, dir string, src io.Reader, h hash.Hash, buf []byte, need, maxSize int64) (got receivedAgent, err error) {
	ota, fx := s.otaSt(), s.otaFx()
	defer func() {
		if got.ramFirstStage == "" {
			ota.releaseRAMFirstStage(stage)
		}
	}()
	start := time.Now()
	n, err := streamIntoRAMStage(stage, src, h, buf, maxSize, func(n int64) { ota.stageGot(stage, n) })
	ota.stageGot(stage, need) // complete or broken off: nothing more is coming
	if err != nil {
		if errors.Is(err, errRAMFirstStageWrite) {
			ota.ramFirstStageFailed.Store(true)
		}
		slog.Info("OTA write: RAM-first receive stopped before the Spotify engine was touched; stage removed",
			"bytes", n, "err", err)
		return receivedAgent{size: n}, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	memKB := fx.memAvailableKB()
	slog.Info("OTA write: the whole body is in the RAM stage, dropping the Spotify engine now",
		"bytes", n, "needKB", need/1024, "memAvailableKB", memKB,
		"receiveMs", time.Since(start).Milliseconds())
	dropStart := time.Now()
	st := s.reclaimEngineForWrite(dir, n)
	dropMs := time.Since(dropStart).Milliseconds()

	copyStart := time.Now()
	temp := ota.takeTemp(tmp) // an upload still streaming into the file stops there
	out, werr := temp.create()
	if werr == nil {
		werr = fx.stageToNAND(stage, out, buf)
	}
	if werr == nil {
		werr = temp.install(dst, n, n, st)
	} else {
		if !errors.Is(werr, errReceiveSuperseded) {
			temp.discard()
		}
		werr = classifyNANDWriteErr("copy RAM stage", werr, dir, n, st.engineStopped, st.engineReclaim, st.predictedFull)
	}
	if errors.Is(werr, errReceiveSuperseded) || werr != nil && !temp.owned() {
		// Somebody else has the file now, whatever went wrong with it here.
		return receivedAgent{size: n}, uploadReadError{errReceiveSuperseded}
	}
	if werr != nil {
		if errors.Is(werr, errInsufficientNAND) {
			if herr := s.handStageToSwap(stage); herr != nil {
				slog.Warn("OTA write: the NAND refused the copy from the RAM stage and the stage could not be handed to the swap",
					"bytes", n, "err", werr, "handoffErr", herr)
				return receivedAgent{size: n}, fmt.Errorf("%w (hand over to the swap: %w)", werr, herr)
			}
			// The binary is complete in the stage: the tier-3 swap needs only
			// a single copy on the NAND.
			slog.Warn("OTA write: the NAND refused the copy from the RAM stage even after the engine drop; taking the RAM-staged swap",
				"bytes", n, "err", werr)
			return receivedAgent{sum: sum, size: n, ramStaged: true, temp: temp}, nil
		}
		return receivedAgent{size: n}, werr
	}
	slog.Info("OTA write: RAM-first receive copied onto the NAND; the stage stays until the flash verify",
		"bytes", n, "engineDropMs", dropMs, "copyMs", time.Since(copyStart).Milliseconds())
	return receivedAgent{sum: sum, size: n, ramFirstStage: stage}, nil
}

// handStageToSwap moves a complete RAM-first stage onto the shared swap path
// that armRAMStagedSwap and its helper read, and claims it. It refuses while
// another receive or a running helper has that stage.
func (s *Server) handStageToSwap(stage string) error {
	ota := s.otaSt()
	if !ota.claimSwapStage() {
		return errSwapStageBusy
	}
	if err := os.Rename(stage, s.otaFx().paths.ramStageTarget); err != nil {
		ota.releaseSwapStage()
		return err
	}
	ota.forgetRAMFirstStage(stage)
	return nil
}

// reinstallFromRAMFirstStage copies a RAM-first stage onto dst once more (via
// dst.new, fsynced, renamed, directory synced) after the flash verify of the
// first copy failed. The engine is already gone, so no reclaim runs.
func (s *Server) reinstallFromRAMFirstStage(stage, dst string) error {
	ota := s.otaSt()
	ota.receivesActive.Add(1) // removeStaleTemp leaves the file alone
	defer ota.receivesActive.Add(-1)
	temp := ota.takeTemp(dst + ".new")
	fi, err := os.Stat(stage)
	if err != nil {
		return err
	}
	out, err := temp.create()
	if err != nil {
		return err
	}
	if err = s.otaFx().stageToNAND(stage, out, make([]byte, 32*1024)); err != nil {
		if !errors.Is(err, errReceiveSuperseded) {
			temp.discard()
		}
		return err
	}
	return temp.install(dst, fi.Size(), fi.Size(), nandWriteState{})
}

// streamIntoRAMStage writes src into stage, hashing into h, and enforces the
// size limits. It returns the bytes received; on error the caller removes the
// stage. A failure on the speaker's side wraps errRAMFirstStageWrite. wrote is
// called with the bytes of each write.
func streamIntoRAMStage(stage string, src io.Reader, h hash.Hash, buf []byte, maxSize int64, wrote func(int64)) (int64, error) {
	out, err := os.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errRAMFirstStageWrite, err)
	}
	var n int64
	for {
		nr, rerr := src.Read(buf)
		if nr > 0 {
			if n+int64(nr) > maxSize {
				_ = out.Close()
				return n + int64(nr), errUploadTooBig
			}
			h.Write(buf[:nr])
			if _, werr := out.Write(buf[:nr]); werr != nil {
				_ = out.Close()
				return n, fmt.Errorf("%w: %w", errRAMFirstStageWrite, werr)
			}
			n += int64(nr)
			wrote(int64(nr))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = out.Close()
			return n, uploadReadError{rerr}
		}
	}
	if err := out.Close(); err != nil {
		return n, fmt.Errorf("%w: %w", errRAMFirstStageWrite, err)
	}
	if n < 1024 {
		return n, errUploadTooSmall
	}
	return n, nil
}
