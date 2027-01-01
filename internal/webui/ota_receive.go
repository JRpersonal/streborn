package webui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Receiving an agent update without holding it in memory (#1083).
//
// The agent-update endpoint used to read the whole upload into one buffer
// before writing it, because its fallback tiers (EROFS retry, RAM-staged swap,
// flash-verify rewrite, stick refresh) all wanted the bytes afterwards. That
// buffer is the size of the agent, about 16 MB, and Go's collector lets the
// heap grow to roughly twice the live set before it runs, so the agent that
// RECEIVED an update briefly sat at 40+ MB. meierchen006 measured it on
// 2026-10-04 while v0.9.95 received v1.0.1: an ST20 went from 19.0 to 42.9 MB
// with MemAvailable falling from 32.3 to 7.5 MB, an ST300 from 16.9 to 42.4 MB.
// On a speaker that is short of memory to begin with, that is the same cliff
// the first #1083 fix took away from the start-up path.
//
// The bytes now go straight to the temp file the atomic write uses, through a
// 32 KB window, exactly as the engine (sidecar) upload already does. Each tier
// that used to need the buffer gets its bytes another way:
//
//   - read-only NAND: checked and remounted BEFORE the body is read, while the
//     upload can still go anywhere; a write that fails read-only afterwards
//     answers 507 and the app sends the update again (it retries every 5xx).
//   - NAND full mid-stream (tier 3): the part already written is copied from
//     the NAND temp file into the RAM stage and the rest of the body follows it
//     there, so the swap helper finds a complete binary. That costs the same
//     tmpfs space the tier always needed, but no agent heap.
//   - flash verify: compares against the hash taken while streaming. A mismatch
//     can no longer be rewritten from memory, so it answers 500 and the app's
//     retry delivers fresh bytes.
//   - stick refresh: copies from the file on NAND (or the RAM stage), streamed.

// errUploadTooBig and errUploadTooSmall reject a body by size. Checked while
// streaming, before anything is renamed over the running agent's binary.
var (
	errUploadTooBig   = errors.New("binary too big")
	errUploadTooSmall = errors.New("binary too small")
)

// uploadReadError marks a failure READING the request body (the caller went
// away or stalled), as opposed to a failure writing it on the speaker. The
// handler answers the two differently: one is the network's, one the box's.
type uploadReadError struct{ err error }

func (e uploadReadError) Error() string { return "read: " + e.err.Error() }
func (e uploadReadError) Unwrap() error { return e.err }

// receivedAgent describes where a streamed agent upload ended up.
type receivedAgent struct {
	sum       string // hex SHA256 of the complete upload
	size      int64
	ramStaged bool // NAND filled up mid-stream; the binary is complete at otaPaths.ramStageTarget
	// ramFirstStage is the RAM-first stage dst was copied from, kept for the
	// flash verify; the caller releases it (releaseRAMFirstStage).
	ramFirstStage string
	// temp is a ramStaged upload's hold on dst.new: the swap is armed only
	// while no newer upload has taken it.
	temp tempFile
}

// receiveAgentBinary streams src into dst (atomically, via the temp file and
// rename the buffered write used) and returns the hash of what it received.
// Peak memory is the 32 KB window. When the NAND runs out of space the upload
// is moved to the RAM stage instead and receivedAgent.ramStaged is set; dst is
// then untouched and the caller arms the tier-3 swap.
func (s *Server) receiveAgentBinary(dst string, src io.Reader, need, maxSize int64) (receivedAgent, error) {
	ota := s.otaSt()
	ota.receivesActive.Add(1)
	defer ota.receivesActive.Add(-1)
	h := sha256.New()
	buf := make([]byte, 32*1024)

	// Deferred: a tight speaker keeps its Spotify engine until the body has
	// actually filled the volume to the margin (prepareBinaryWriteDeferred), so
	// a transfer that dies early does not cost the speaker Spotify.
	tmp, dir, st, err := s.prepareBinaryWriteDeferred(dst, need)
	if err != nil {
		return receivedAgent{}, err
	}
	// RAM first: when the speaker has the memory, the whole body lands in the
	// RAM stage before the engine is touched at all (ota_ramfirst.go).
	if st.enginePending {
		if stage := s.ramFirstRoute(need); stage != "" {
			return s.receiveRAMFirst(stage, tmp, dst, dir, src, h, buf, need, maxSize)
		}
	}
	gate := &engineReclaimGate{s: s, dir: dir, need: need}
	temp := ota.takeTemp(tmp)
	f, err := temp.create()
	if err != nil && isNoSpaceErr(err) && st.enginePending {
		gate.run(&st, 0, true)
		f, err = temp.create()
	}
	if errors.Is(err, errReceiveSuperseded) || errors.Is(err, errSwapStageBusy) {
		return receivedAgent{}, err
	}
	if err != nil {
		cerr := classifyNANDWriteErr("open tmp", err, dir, need, st.engineStopped, st.engineReclaim, st.predictedFull)
		if errors.Is(cerr, errInsufficientNAND) {
			return s.spillToRAMStage(temp, nil, 0, nil, src, h, buf, need, maxSize, cerr)
		}
		return receivedAgent{}, cerr
	}

	var n int64
	for {
		nr, rerr := src.Read(buf)
		if nr > 0 {
			if n+int64(nr) > maxSize {
				_ = f.Close()
				temp.remove(n)
				return receivedAgent{size: n + int64(nr)}, errUploadTooBig
			}
			if !temp.owned() {
				_ = f.Close()
				return receivedAgent{size: n}, uploadReadError{errReceiveSuperseded}
			}
			h.Write(buf[:nr])
			if gate.due(&st, nr) {
				gate.run(&st, n, false)
			}
			nw, werr := f.Write(buf[:nr])
			n += int64(nw)
			if werr != nil && isNoSpaceErr(werr) && st.enginePending {
				// The filesystem ran out before statfs reached the margin (it
				// can, it is only an estimate). Make the room the up-front
				// reclaim would have made and finish this chunk.
				gate.run(&st, n, true)
				var nw2 int
				nw2, werr = f.Write(buf[nw:nr])
				nw += nw2
				n += int64(nw2)
			}
			if werr != nil {
				if isNoSpaceErr(werr) {
					cerr := classifyNANDWriteErr("write tmp", werr, dir, need, st.engineStopped, st.engineReclaim, st.predictedFull)
					res, serr := s.spillToRAMStage(temp, f, n, buf[nw:nr], src, h, buf, need, maxSize, cerr)
					_ = f.Close()
					temp.remove(n)
					return res, serr
				}
				_ = f.Close()
				temp.remove(n)
				return receivedAgent{size: n}, classifyNANDWriteErr("write tmp", werr, dir, need, st.engineStopped, st.engineReclaim, st.predictedFull)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			temp.remove(n)
			return receivedAgent{size: n}, uploadReadError{rerr}
		}
	}
	if n < 1024 {
		_ = f.Close()
		temp.remove(n)
		return receivedAgent{size: n}, errUploadTooSmall
	}
	// fsync before close: an unsynced write does not survive the reboot that
	// follows an OTA (#381).
	err = f.Sync()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		temp.remove(n)
		return receivedAgent{size: n}, classifyNANDWriteErr("write tmp", err, dir, need, st.engineStopped, st.engineReclaim, st.predictedFull)
	}
	if err := temp.install(dst, n, need, st); err != nil {
		return receivedAgent{size: n}, err
	}
	return receivedAgent{sum: hex.EncodeToString(h.Sum(nil)), size: n}, nil
}

// spillToRAMStage moves an upload that the NAND could not hold into the RAM
// stage: the first `written` bytes from part, its open NAND temp file (nil:
// none), then the bytes of the current read that did not fit, then the rest of
// src. h has
// already seen everything read so far and keeps hashing what follows. nandErr
// is the original no-space error, returned when the stage cannot take the
// binary either, so the answer still describes the NAND. The stage is claimed
// for this receive and stays claimed when the whole upload is in it.
//
// temp is the upload's hold on dst.new. A newer upload that takes it ends this
// one: that upload has emptied part, and the swap would put this older binary
// over the newer one. armRAMStagedSwap asks once more.
func (s *Server) spillToRAMStage(temp tempFile, part *os.File, written int64, pending []byte, src io.Reader, h hash.Hash, buf []byte, need, maxSize int64, nandErr error) (got receivedAgent, err error) {
	superseded := uploadReadError{errReceiveSuperseded}
	defer func() {
		// Whatever failed after that: the app repeats a 507, and this must end.
		// A body of the wrong size is wrong either way.
		if err != nil && !temp.owned() && !errors.Is(err, errUploadTooBig) && !errors.Is(err, errUploadTooSmall) {
			err = superseded
		}
	}()
	if !temp.owned() {
		return receivedAgent{}, superseded
	}
	fx := s.otaFx()
	stage := fx.paths.ramStageTarget
	stageDir := filepath.Dir(stage)
	_, avail, availOK := diskFree(stageDir)
	if need > 0 && availOK && avail < need+ramFirstStageSlack {
		return receivedAgent{}, fmt.Errorf("%w (RAM stage %s too small: need %d, avail %d)", nandErr, stageDir, need, avail)
	}
	ota := s.otaSt()
	if !ota.claimSwapStage() {
		return receivedAgent{}, fmt.Errorf("%w (RAM stage: %w)", nandErr, errSwapStageBusy)
	}
	var out *os.File
	defer func() { // a panic included
		if got.ramStaged {
			return
		}
		if out != nil {
			_ = out.Close()
			_ = os.Remove(stage)
		}
		ota.releaseSwapStage()
	}()
	// What other uploads still expect is not free. A single one finds nothing
	// expected and is never refused here: the swap is its last way.
	ota.ramFirstActiveMu.Lock()
	expected, memKB := ota.expectedLocked(), fx.memAvailableKB()
	if expected > 0 && (availOK && avail-expected < need+ramFirstStageSlack ||
		memKB > 0 && memKB*1024-expected < need+ramFirstMemFloor) {
		ota.ramFirstActiveMu.Unlock()
		return receivedAgent{}, fmt.Errorf("%w (RAM stage: other uploads still expect %d bytes: %w)", nandErr, expected, errSwapStageBusy)
	}
	ota.expectLocked(stage, need)
	ota.ramFirstActiveMu.Unlock()
	defer ota.forgetRAMFirstStage(stage)

	out, err = os.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return receivedAgent{}, fmt.Errorf("%w (RAM stage: %w)", nandErr, err)
	}
	var n int64
	if part != nil && written > 0 {
		// Through the upload's own handle: at the name there can be a newer
		// upload's file by now. pending aliases buf, so buf is not used here.
		c, err := io.Copy(out, io.NewSectionReader(part, 0, written))
		if err != nil || c != written {
			return receivedAgent{}, fmt.Errorf("%w (RAM stage: copy partial write: %d of %d bytes, %w)", nandErr, c, written, err)
		}
		n = c
		ota.stageGot(stage, c)
	}
	if len(pending) > 0 {
		// pending aliases buf; write it before buf is reused below.
		if _, err := out.Write(pending); err != nil {
			return receivedAgent{}, fmt.Errorf("%w (RAM stage: %w)", nandErr, err)
		}
		n += int64(len(pending))
	}
	for {
		nr, rerr := src.Read(buf)
		if !temp.owned() {
			return receivedAgent{}, superseded
		}
		if nr > 0 {
			if n+int64(nr) > maxSize {
				return receivedAgent{}, errUploadTooBig
			}
			h.Write(buf[:nr])
			if _, werr := out.Write(buf[:nr]); werr != nil {
				return receivedAgent{}, fmt.Errorf("%w (RAM stage: %w)", nandErr, werr)
			}
			n += int64(nr)
			ota.stageGot(stage, int64(nr))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return receivedAgent{}, uploadReadError{rerr}
		}
	}
	if n < 1024 {
		return receivedAgent{}, errUploadTooSmall
	}
	if err := out.Close(); err != nil {
		return receivedAgent{}, fmt.Errorf("%w (RAM stage: %w)", nandErr, err)
	}
	return receivedAgent{sum: hex.EncodeToString(h.Sum(nil)), size: n, ramStaged: true, temp: temp}, nil
}

// selfPeakKB returns this process's VmHWM (peak resident set) in KB, or -1.
// Logged with every finished upload, so a measurement like the one in #1083
// can be read from the agent log instead of sampled by hand.
func selfPeakKB() int64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "VmHWM:" {
			if v, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				return v
			}
		}
	}
	return -1
}
