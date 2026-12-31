package webui

import (
	"compress/gzip"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// OTA stick refresh (discussion #381).
//
// run.sh's boot sync is deliberately unconditional: a stick that is inserted
// at boot wins, every time - its agent binary is copied over the NAND cache
// with no version check ("what I just put on the stick is what the box runs").
// That model breaks the HTTP-OTA when the install stick was simply left in the
// speaker: the OTA writes the new binary to NAND, the post-OTA reboot runs the
// stick->NAND sync, and the stick's OLD binary silently reverts the update.
// The box then keeps reporting the old version, the desktop app pushes the
// update again, and the user sees an update that never sticks (#381: three
// installs and four reboots for one v0.9.5 update).
//
// The desktop app already rewrites a still-inserted stick over SSH before the
// push (ota.go refreshStick), but SSH is stick-gated and often closed, and the
// stick can be unmountable from outside. The agent runs ON the box and needs
// neither: after the NAND write succeeds, refreshStickAgentBinary puts the
// same bytes onto the stick so the boot sync installs the NEW version. Both
// paths are best-effort and idempotent (identical content is skipped), so
// they complement rather than fight each other.

// refreshStickAgentBinary writes the freshly OTA'd agent binary onto a
// still-inserted STR stick, atomically (temp + rename) and flushed to the
// device, so the next boot's unconditional stick->NAND sync installs the same
// version instead of reverting the OTA. Called on the post-OTA reboot path,
// BEFORE the reboot command, so the write always completes first. Best-effort:
// a stickless box or a failed write only logs; the NAND update stands either
// way (it just will not survive the next boot with a stale stick inserted).
//
// src is the freshly written binary (on NAND, or in the RAM stage for a tier-3
// swap) and wantSum its hex SHA256. Both the comparison and the copy stream
// through a small buffer: reading the stick's copy and the new binary whole
// held two agents in memory at once on a box that had just received a third
// (#1083).
//
// reboots says a speaker reboot follows. Only then is the stick detached; a
// speaker that restarts just its agent (otarestart.go) would not see the stick
// again until somebody pulls it out and puts it back in.
func refreshStickAgentBinary(src, wantSum string, reboots bool, logger *slog.Logger) {
	mnt := stickMountDir()
	if mnt == "" {
		return
	}
	dst := filepath.Join(mnt, "streborn-armv7l")
	// Skip identical content: the desktop app's SSH stick refresh may already
	// have rewritten the stick before this OTA, and FAT flash wear is real.
	if cur, err := fileSHA256(dst); err == nil && cur == wantSum {
		logger.Info("OTA stick refresh: stick already carries this binary, nothing to write", "path", dst)
		return
	}
	tmp := dst + ".new"
	n, err := copyFileSynced(src, tmp, 0o755)
	if err != nil {
		_ = os.Remove(tmp)
		logger.Warn("OTA stick refresh: write failed; the inserted stick keeps its OLD binary and the next boot's stick->NAND sync will revert this update - remove the stick or re-prepare it (#381)",
			"path", dst, "err", err)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		logger.Warn("OTA stick refresh: rename failed; the inserted stick keeps its OLD binary and the next boot's stick->NAND sync will revert this update - remove the stick or re-prepare it (#381)",
			"path", dst, "err", err)
		return
	}
	// Durably commit to the stick before the reboot. A plain sync flushes only
	// the kernel page cache; on these boxes the write then still sits in the USB
	// controller's own volatile cache, and the post-OTA reboot cuts USB power
	// dirty, so the stick reverts to its last cleanly-ejected image and the boot
	// sync copies the OLD binary back over NAND - the very #381 loop this exists
	// to stop (project_durable_stick_write, live-verified). The load-bearing step
	// is `echo 1 > /sys/block/<disk>/device/delete`, which drives the kernel's
	// SCSI SYNCHRONIZE CACHE - exactly what the desktop app's SSH unmountStick
	// does. Safe here because the running agent executes from the NAND cache, not
	// the stick, so detaching the stick device does not kill it, and the reboot
	// follows immediately. Best-effort throughout. Without a reboot the stick
	// keeps its power and writes its own cache out by itself, so the sync is
	// enough and the stick stays mounted.
	_ = exec.Command("sync").Run()
	if disk := stickDiskBase(mnt); reboots && disk != "" {
		_ = exec.Command("umount", mnt).Run()
		del := filepath.Join(sysBlockRoot, disk, "device", "delete")
		if err := os.WriteFile(del, []byte("1\n"), 0o644); err != nil {
			logger.Warn("OTA stick refresh: could not force the USB cache commit; a stale stick could still revert this OTA on the next boot (#381)", "disk", disk, "err", err)
		}
	}
	logger.Info("OTA stick refresh: stick binary updated so the boot sync keeps this OTA", "path", dst, "bytes", n)
}

// stickDiskBase returns the whole-disk name (e.g. "sda") for a stick mount path
// that stickMountDir built as mediaRoot/<disk>1, so the durable device/delete
// node can be addressed. "" if the path does not have that shape.
func stickDiskBase(mnt string) string {
	if mnt == "" {
		return ""
	}
	base := strings.TrimRight(filepath.Base(mnt), "0123456789") // "sda1" -> "sda"
	if base == "." || base == "/" || base == "" {
		return ""
	}
	return base
}

// copyFileSynced copies src to dst through a 64 KB window and fsyncs dst, so
// the stick refresh never holds a whole agent binary in memory (#1083).
func copyFileSynced(src, dst string, perm os.FileMode) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	var r io.Reader = in
	if isPackedFile(src) {
		// The stick gets the agent itself (ota_packed.go).
		if _, err = in.Seek(packedHeaderSize, io.SeekStart); err == nil {
			r, err = gzip.NewReader(in)
		}
		if err != nil {
			return 0, err
		}
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return 0, err
	}
	n, err := io.CopyBuffer(out, r, make([]byte, 64*1024))
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return n, err
}
