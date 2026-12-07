package webui

// Music from a USB stick plugged into the speaker (Ideas #1136, v1).
//
// The agent serves a FAT32 music stick as one more media server: a small,
// lazy UPnP ContentDirectory under :8888/usb/ (internal/usbmedia). It is not
// announced over SSDP; it is listed in /api/library/servers, where the phone
// page and the desktop app find it, and every existing library path (browse,
// play, folder queues, library keys, Recently played) uses it like any NAS.
//
// The rules (docs/streaming/usb-stick.md):
//
//   - Nothing on the stick is ever written. Where the firmware mounted it
//     (/media/sda1, read-write, iocharset=iso8859-1; live on the ST10 and the
//     Portable) the agent reads from that mount and, once the stick is
//     classified as a music stick, switches that mount to read-only in place
//     (mount -o remount,ro): a stick pulled from a read-write mount came back
//     with a dirty FAT, and sticks have been damaged that way. Never an
//     install stick, never a stick whose classification failed, and the
//     firmware's mount is never unmounted. Where nothing mounted the stick,
//     the agent mounts it itself READ-ONLY at usbMusicMountDir, and only when
//     a user opens the Library, never at boot. File names are read in the
//     mount's iocharset (usbmedia/charset.go).
//   - A stick with any STR or Bose marker (usbmedia.InstallMarkers) is an
//     install stick and is never served, music on it or not. The marker may
//     sit on any partition: a stick formatted on a Mac carries a small EFI
//     partition first and the files on the second (#2096), so every mounted
//     partition is looked at, and a look that may not mount waits until the
//     firmware has mounted them all before it serves or remounts anything.
//   - The partition served is the first one that is not an EFI system
//     partition (usbPickPartition): on a Mac-formatted stick that is
//     sda2, where the music is. A stick with nothing but an EFI system
//     partition is not served.
//   - No timer and no poll. The state is looked at when the agent starts
//     (detection only, no mount), when the kernel logs a USB disk attached or
//     gone (OnUSBDiskLine, from the syslog the agent follows anyway), and
//     when a client asks: the server list, a browse, a file. Each look is a
//     sysfs glob and one read of /proc/mounts; the stick itself is only read
//     when its state changed. Every look also remounts a firmware mount of a
//     music stick read-only if it is still read-write.
//   - Each change of state is logged once at INFO. Requests are not logged.
//
// The speaker's own renderer is handed http://127.0.0.1:8888/usb/file/...
// (usbLoopbackURL): on a whitelisted chassis the box cannot reach its own LAN
// address on :17008, because the PREROUTING redirect does not apply to local
// traffic.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/dlna"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/usbmedia"
)

// Seams for the tests. On the speaker they are the real system paths.
var (
	usbMusicSysRoot  = "/sys"
	usbProcRoot      = "/proc"
	usbDevRoot       = "/dev"
	usbMusicMountDir = "/tmp/str-music"
	// usbMountFn mounts dev read-only at dir.
	usbMountFn = mountMusicStickReadOnly
	// usbUnmountFn undoes a mount the agent made itself.
	usbUnmountFn = func(dir string) error { return runQuiet("umount", "-l", dir) }
	// usbRemountROFn switches the firmware's mount at dir to read-only in
	// place. busybox mount; vfat takes a remount to ro on a 3.14 kernel as
	// long as no file on it is open for writing, which nothing of STR's ever
	// is. The result is checked in /proc/mounts afterwards, not assumed.
	usbRemountROFn = func(dir string) error { return runQuiet("mount", "-o", "remount,ro", dir) }
	// usbSettleDelays pace the looks after the kernel attached a USB disk:
	// the firmware mounts it a moment after the kernel line, so one event
	// looks up to four times over about ten seconds, then stops.
	usbSettleDelays = []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second}
	// usbOwnIPsFn lists this speaker's own addresses.
	usbOwnIPsFn = ownInterfaceIPs
	// usbLoopbackBase is where the agent reaches its own /usb/ routes.
	usbLoopbackBase = "http://" + boxurl.Authority
)

// usbMusicChassis are the Bose chassis whose USB port hosts a stick at
// runtime: ST10 (rhino), ST20 (spotty), ST30 (mojo) and Portable (taigan).
// Wave, SA-4/SA-5, ST300, CineMate, Lifestyle and the Wireless Link Adapter
// have a setup or service port only (spike, section 1). A speaker this list
// does not name that still sees a USB disk says so instead of serving it.
var usbMusicChassis = map[string]bool{"rhino": true, "spotty": true, "mojo": true, "taigan": true}

// Why a stick is not served. The codes travel to the apps, which show one
// line per code in the user's language.
const (
	usbRefusalUnsupportedModel = "unsupported-model"
	usbRefusalInstallStick     = "install-stick"
	usbRefusalNotFAT32         = "not-fat32"
	usbRefusalBigClusters      = "big-clusters"
	usbRefusalUnreadable       = "unreadable"
)

// usbMusicSnapshot is the stick state, as the debug state and the server list
// see it. A JSON-encoded Go value (webui.RegisterDebugSection).
type usbMusicSnapshot struct {
	Present bool   `json:"present"`
	Variant string `json:"variant,omitempty"`
	// Device is the partition served or looked at ("sda1"; "sda2" on a
	// Mac-formatted stick, whose sda1 is its EFI system partition).
	Device       string `json:"device,omitempty"`
	Filesystem   string `json:"filesystem,omitempty"`
	FATType      string `json:"fat_type,omitempty"`
	ClusterBytes int    `json:"cluster_bytes,omitempty"`
	MountDir     string `json:"mount_dir,omitempty"`
	// MountedBy is "firmware" (Bose udev or the boot script) or "agent" (the
	// read-only mount STR made itself).
	MountedBy    string `json:"mounted_by,omitempty"`
	MountOptions string `json:"mount_options,omitempty"`
	// VolumeLabel is the stick's FAT volume label, read once when it starts
	// being served ("" when it has none).
	VolumeLabel string `json:"volume_label,omitempty"`
	// NameCharset is the charset file names are read in while served: "utf8",
	// "iso8859-1" (the firmware's own mount), "iso8859-15" or "unknown".
	NameCharset string `json:"name_charset,omitempty"`
	// Classification is "music" or "install" once the stick was looked at.
	Classification string `json:"classification,omitempty"`
	Served         bool   `json:"served"`
	Refusal        string `json:"refusal,omitempty"`
	// WaitingForLibrary is a FAT stick nothing mounted yet: the agent mounts
	// it the first time a user opens the Library.
	WaitingForLibrary bool `json:"waiting_for_library,omitempty"`
	// OtherPartitions are the stick's partitions other than Device, each
	// as "sda2 /media/sda2" or "sda2 not mounted". An install marker on any
	// of them makes the whole stick an install stick (#2096).
	OtherPartitions []string `json:"other_partitions,omitempty"`
	// SkippedEFI are the EFI system partitions passed over to find the one
	// to serve, each with how it was recognised: "sda1 partition-type" (the
	// GPT type GUID or MBR type 0xEF) or "sda1 label-efi" (the fallback when
	// the partition table could not be read, usbmedia.LooksLikeESP).
	SkippedEFI []string `json:"skipped_efi,omitempty"`
	// EFIOnly: every partition of the stick is an EFI system partition, so
	// there is nothing to serve. Not a refusal: no line in the Library.
	EFIOnly bool `json:"efi_only,omitempty"`
	// WaitingForPartitions: the partition to serve is mounted, but another one
	// is not yet, so a look that may not mount decides nothing (no serving,
	// no remount) until the firmware has mounted it, or a user opens the
	// Library.
	WaitingForPartitions bool `json:"waiting_for_partitions,omitempty"`
	// RootFolders and RootFiles are known once a client listed the top level;
	// the stick is never counted on its own.
	RootListed  bool   `json:"root_listed"`
	RootFolders int    `json:"root_folders,omitempty"`
	RootFiles   int    `json:"root_files,omitempty"`
	Browses     int    `json:"browses"`
	FileReads   int    `json:"file_reads"`
	LastError   string `json:"last_error,omitempty"`
	// RemountedRO: STR switched the firmware's read-write mount of this
	// music stick to read-only, and /proc/mounts shows it read-only.
	// RemountError is why the last attempt failed, while the mount is still
	// read-write; the stick is served from it all the same.
	RemountedRO  bool   `json:"remounted_ro"`
	RemountError string `json:"remount_error,omitempty"`
	// LastKernelEvent is the last USB disk line the kernel logged that the
	// agent looked at the stick for ("attached" or "gone"), with its time.
	LastKernelEvent   string    `json:"last_kernel_event,omitempty"`
	LastKernelEventAt time.Time `json:"last_kernel_event_at,omitzero"`
	// LastDecoderError is the last stick file the speaker could not decode
	// (AUDIO_ERROR_DECODER), with the error's name (usbhires.go).
	LastDecoderError string    `json:"last_decoder_error,omitempty"`
	CheckedAt        time.Time `json:"checked_at"`
	Checks           int       `json:"checks"`
}

// usbMusicState is the one stick this agent serves, or none.
type usbMusicState struct {
	mu       sync.Mutex
	lib      *usbmedia.Library
	dev      string // "sda1" while served
	dir      string
	ownMount bool
	// others is the served stick's other partitions and their mounts
	// (usbOtherPartitions): a change looks at the stick again.
	others string
	// label is the served stick's volume label (usbmedia.ReadVolumeLabel).
	label    string
	updateID uint32
	snap     usbMusicSnapshot
	logged   string
	// remount is the read-only remount of the firmware's mount of the stick
	// being served (usbEnsureReadOnlyLocked).
	remount usbRemountState
	// settling is set while one kernel attach line's looks are running, so
	// the next lines of the same insert do not start another round.
	settling bool
	// kernelEvent and kernelEventAt are the last kernel USB disk line.
	kernelEvent   string
	kernelEventAt time.Time
	// decodeURL, decodeTitle and decodeAt are the last stick file the
	// speaker could not decode, decodeErr the line the debug state shows.
	decodeURL   string
	decodeTitle string
	decodeAt    time.Time
	decodeErr   string
}

// usbRemountState is the read-only remount of one firmware mount.
type usbRemountState struct {
	dev, dir string
	done     bool
	err      string
	at       time.Time
	loggedOK bool
	// loggedErr is the error last logged, so a failure is logged once, not
	// on every look.
	loggedErr string
}

// usbRemountRetryGap is how soon a failed remount may be tried again. Only a
// look tries it (a client, the kernel line, the agent start), never a timer.
const usbRemountRetryGap = time.Minute

// USBMusicDebug is the "usb_music" debug-state section. Reading it looks at
// the stick (detection only, it never mounts), so a bundle shows a stick that
// was plugged in after the agent started even if nobody opened the Library.
//
// It also carries the kernel's own USB lines (KernelUSB). A stick that never
// enumerates leaves nothing in sysfs, /proc/mounts or the agent log, so
// without them a bundle cannot tell "no stick in the port" from "the port
// gave the stick no power" (musb VBUS_ERROR, live on a mojo ST30 in #119,
// 2026-11-23). dmesg is read once per bundle, never on a timer.
func (s *Server) USBMusicDebug() any {
	v := usbMusicDebugView{
		usbMusicSnapshot: s.usbRefresh(false),
		KernelUSB:        usbKernelLines(),
	}
	s.usb.mu.Lock()
	if s.usb.lib != nil {
		v.TagReads = s.usb.lib.TagReads()
	}
	s.usb.mu.Unlock()
	return v
}

// usbMusicDebugView is the usb_music section: the snapshot the apps also get,
// plus what only a bundle needs.
type usbMusicDebugView struct {
	usbMusicSnapshot
	KernelUSB []string `json:"kernel_usb,omitempty"`
	// TagReads is how many songs of the served stick had their tag read
	// (usbmedia.Library.AddTags), cached reads not counted.
	TagReads int64 `json:"tag_reads,omitempty"`
}

// usbDmesgFn reads the kernel ring buffer. A seam for the tests.
var usbDmesgFn = func() ([]byte, error) { return exec.Command("dmesg").Output() }

// usbKernelLinePattern keeps the lines about the USB host port and a disk on
// it. usbKernelLines leaves out the g_ether gadget lines (usb0, which carry a
// MAC) and the stick's serial number.
var usbKernelLinePattern = regexp.MustCompile(`(?i)musb|vbus|over-?current|\busb \d+-|usb-storage|scsi|\bsd[a-z]\d*\b|fat-fs|\bhub \d`)

// usbKernelKeep is how many of the newest matching lines a bundle carries.
const usbKernelKeep = 24

// usbKernelLines returns the newest USB lines of the kernel ring buffer.
func usbKernelLines() []string {
	out, err := usbDmesgFn()
	if err != nil {
		return nil
	}
	var keep []string
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.Contains(l, "g_ether") || strings.Contains(l, "usb0:") ||
			strings.Contains(l, "SerialNumber") {
			continue
		}
		if usbKernelLinePattern.MatchString(l) {
			keep = append(keep, l)
		}
	}
	if len(keep) > usbKernelKeep {
		keep = keep[len(keep)-usbKernelKeep:]
	}
	return keep
}

// USBMusicStartupCheck looks at the stick once when the agent starts, so the
// log and the debug state say what is plugged in. It never mounts: at boot the
// install scripts may still be looking at the stick themselves. A firmware
// mount of a stick classified as a music stick (no STR or Bose marker, which
// is also what makes the boot scripts leave it alone, #2027) is switched to
// read-only here, as on every look.
func (s *Server) USBMusicStartupCheck() {
	s.usbRefresh(false)
}

// usbRefresh brings the state up to date and returns it. allowMount lets it
// mount a FAT stick nothing mounted yet (a user is opening the Library).
func (s *Server) usbRefresh(allowMount bool) usbMusicSnapshot {
	u := &s.usb
	u.mu.Lock()
	defer u.mu.Unlock()
	prev := u.snap
	snap := usbMusicSnapshot{
		Variant:   usbVariant(),
		CheckedAt: time.Now(),
		Checks:    prev.Checks + 1,
		Browses:   prev.Browses,
		FileReads: prev.FileReads,
	}
	snap.LastKernelEvent, snap.LastKernelEventAt = u.kernelEvent, u.kernelEventAt
	snap.LastDecoderError = u.decodeErr
	parts := usbmedia.Partitions(usbMusicSysRoot)
	if len(parts) == 0 {
		s.usbDropLocked("the stick was removed")
		u.remount = usbRemountState{}
		s.usbCommitLocked(snap)
		return snap
	}
	snap.Present = true
	snap.Device = parts[0]
	if snap.Variant != "" && !usbMusicChassis[snap.Variant] {
		s.usbDropLocked("this speaker cannot host a stick")
		snap.Refusal = usbRefusalUnsupportedModel
		s.usbCommitLocked(snap)
		return snap
	}
	mountsRaw, _ := os.ReadFile(filepath.Join(usbProcRoot, "mounts"))
	mounts := usbmedia.ParseMounts(string(mountsRaw))

	// Still the stick that is being served, from the same partition and
	// mount, with the same other partitions: nothing to read again, the
	// partition table included.
	if u.lib != nil && slices.Contains(parts, u.dev) {
		m, mounted := usbmedia.MountOf(mounts, u.dev)
		others := usbOtherPartitions(usbWithout(parts, u.dev), mounts)
		if mounted && m.Dir == u.dir && u.others == others.sig {
			keep := prev
			keep.CheckedAt, keep.Checks, keep.Variant = snap.CheckedAt, snap.Checks, snap.Variant
			keep.LastKernelEvent, keep.LastKernelEventAt = snap.LastKernelEvent, snap.LastKernelEventAt
			keep.LastDecoderError = snap.LastDecoderError
			keep.MountOptions = m.Options
			s.usbEnsureReadOnlyLocked(&keep, m)
			u.snap = keep
			return keep
		}
	}
	s.usbDropLocked("the stick changed")

	// One partition is served: the first one that is not an EFI system
	// partition. Sticks practically always carry exactly one partition; a
	// stick formatted on a Mac carries its EFI partition first and the music
	// on the second (#2096). Every other partition is only looked at for an
	// install marker.
	part, skipped := usbPickPartition(parts, mounts)
	snap.SkippedEFI = skipped
	if part != "" {
		snap.Device = part
	}
	var m usbmedia.Mount
	mounted := false
	if part != "" {
		m, mounted = usbmedia.MountOf(mounts, part)
	}
	others := usbOtherPartitions(usbWithout(parts, part), mounts)
	snap.OtherPartitions = others.lines

	// An install marker on any other mounted partition makes the whole stick
	// an install stick, before anything on the partition to serve is served or
	// remounted. A Mac formats a stick with a small EFI partition first
	// (sda1) and the files on the second (sda2): the first one alone looks
	// like a music stick (#2096).
	for _, o := range others.mounted {
		kind, err := usbmedia.Classify(o.dir)
		if err != nil {
			snap.Refusal, snap.LastError = usbRefusalUnreadable, "partition "+o.name+": "+err.Error()
			s.usbCommitLocked(snap)
			return snap
		}
		if kind == usbmedia.KindInstall {
			snap.Classification, snap.Refusal = kind.String(), usbRefusalInstallStick
			switch {
			case mounted && m.Dir == usbMusicMountDir:
				// An install stick belongs to the boot scripts: nothing of
				// STR's stays mounted on it.
				_ = usbUnmountFn(m.Dir)
			case mounted:
				snap.MountDir, snap.MountOptions, snap.MountedBy = m.Dir, m.Options, "firmware"
			}
			s.usbCommitLocked(snap)
			return snap
		}
	}

	// Nothing but an EFI system partition: no music to serve, nothing to
	// mount or remount.
	if part == "" {
		snap.EFIOnly = true
		s.usbCommitLocked(snap)
		return snap
	}

	vol, verr := usbmedia.SniffDevice(filepath.Join(usbDevRoot, part))
	if verr == nil {
		snap.Filesystem, snap.FATType, snap.ClusterBytes = vol.FS, vol.FATType, vol.ClusterBytes
	}
	if mounted {
		snap.MountDir, snap.MountOptions = m.Dir, m.Options
		snap.MountedBy = "firmware"
		if m.Dir == usbMusicMountDir {
			snap.MountedBy = "agent"
		}
		if !usbmedia.FATMountTypes[m.FSType] {
			snap.Filesystem = m.FSType
			snap.Refusal = usbRefusalNotFAT32
			s.usbCommitLocked(snap)
			return snap
		}
		if snap.Filesystem == "" {
			snap.Filesystem = usbmedia.FSFAT
		}
	} else {
		switch {
		case verr != nil:
			snap.Refusal, snap.LastError = usbRefusalUnreadable, verr.Error()
		case vol.FS != usbmedia.FSFAT:
			snap.Refusal = usbRefusalNotFAT32
		}
		if snap.Refusal != "" {
			s.usbCommitLocked(snap)
			return snap
		}
	}
	if verr == nil && vol.ClusterBytes > usbmedia.MaxClusterBytes {
		snap.Refusal = usbRefusalBigClusters
		s.usbCommitLocked(snap)
		return snap
	}

	// The firmware mounts the partitions of a stick one after the other. A
	// look that may not mount (the agent start, a kernel line, the debug
	// state) serves and remounts nothing while one of them is not mounted
	// yet: it may carry the install marker. The kernel line's round of looks
	// comes back for it; opening the Library decides with what is there.
	if mounted && !allowMount && others.unmounted {
		snap.MountDir, snap.MountOptions = m.Dir, m.Options
		snap.MountedBy = "firmware"
		if m.Dir == usbMusicMountDir {
			snap.MountedBy = "agent"
		}
		snap.WaitingForPartitions = true
		s.usbCommitLocked(snap)
		return snap
	}

	dir := m.Dir
	own := mounted && m.Dir == usbMusicMountDir
	if !mounted {
		if !allowMount {
			snap.WaitingForLibrary = true
			s.usbCommitLocked(snap)
			return snap
		}
		if err := os.MkdirAll(usbMusicMountDir, 0o755); err != nil {
			snap.Refusal, snap.LastError = usbRefusalUnreadable, err.Error()
			s.usbCommitLocked(snap)
			return snap
		}
		if err := usbMountFn(filepath.Join(usbDevRoot, part), usbMusicMountDir); err != nil {
			snap.Refusal, snap.LastError = usbRefusalUnreadable, err.Error()
			s.usbCommitLocked(snap)
			return snap
		}
		dir, own = usbMusicMountDir, true
		snap.MountDir, snap.MountedBy, snap.MountOptions = dir, "agent", "ro"
		// The options the kernel actually applied, the name charset among
		// them: which of the two mounts took is only known from here.
		if raw, err := os.ReadFile(filepath.Join(usbProcRoot, "mounts")); err == nil {
			if am, ok := usbmedia.MountOf(usbmedia.ParseMounts(string(raw)), part); ok && am.Dir == dir {
				snap.MountOptions = am.Options
			}
		}
	}

	kind, cerr := usbmedia.Classify(dir)
	snap.Classification = kind.String()
	if cerr != nil {
		snap.Classification = ""
		snap.Refusal, snap.LastError = usbRefusalUnreadable, cerr.Error()
	} else if kind == usbmedia.KindInstall {
		snap.Refusal = usbRefusalInstallStick
	}
	if snap.Refusal != "" {
		// An install stick belongs to the boot scripts: a mount STR made is
		// taken away again at once, so nothing of STR's sits on it.
		if own {
			_ = usbUnmountFn(dir)
			snap.MountDir, snap.MountedBy, snap.MountOptions = "", "", ""
		}
		s.usbCommitLocked(snap)
		return snap
	}
	// File names come in the mount's iocharset: the firmware's own mount is
	// iso8859-1, so they are decoded from it (usbmedia/charset.go).
	lib, err := usbmedia.OpenMounted(dir, snap.MountOptions)
	if err != nil {
		snap.Refusal, snap.LastError = usbRefusalUnreadable, err.Error()
		if own {
			_ = usbUnmountFn(dir)
		}
		s.usbCommitLocked(snap)
		return snap
	}
	u.lib, u.dev, u.dir, u.ownMount, u.others = lib, part, dir, own, others.sig
	// The label names the stick in the Library ("USB stick MUSIC (Kitchen)").
	// Read once per stick served, from the device: at most the boot sector and
	// one cluster of the root directory (usbmedia/label.go).
	u.label = usbmedia.ReadVolumeLabelDevice(filepath.Join(usbDevRoot, part))
	u.updateID++
	snap.Served = true
	snap.VolumeLabel = u.label
	snap.NameCharset = lib.Charset()
	if snap.NameCharset == "" {
		snap.NameCharset = "unknown"
	}
	if mounted && !own {
		s.usbEnsureReadOnlyLocked(&snap, m)
	}
	s.usbCommitLocked(snap)
	return snap
}

// usbEnsureReadOnlyLocked switches the firmware's read-write mount of a music
// stick to read-only, once, and records the result in snap. Only a stick the
// firmware mounted (the agent's own mount is read-only from the start) and
// only one classified as a music stick: an install or recovery stick keeps its
// read-write mount for STR's own scripts, and a stick whose classification
// failed never gets here. The mount is never unmounted, and nothing is held
// open on it beyond the directory handle serving already has.
//
// A failure is logged once and the stick is served from the read-write mount
// as before; it is tried again on a later look, at most once a minute.
func (s *Server) usbEnsureReadOnlyLocked(snap *usbMusicSnapshot, m usbmedia.Mount) {
	u := &s.usb
	if snap.MountedBy != "firmware" || snap.Classification != usbmedia.KindMusic.String() || !snap.Served {
		return
	}
	r := &u.remount
	if r.dev != snap.Device || r.dir != m.Dir {
		*r = usbRemountState{dev: snap.Device, dir: m.Dir}
	}
	if m.ReadOnly() {
		snap.RemountedRO, snap.RemountError = r.done, ""
		return
	}
	if r.err != "" && time.Since(r.at) < usbRemountRetryGap {
		snap.RemountedRO, snap.RemountError = false, r.err
		return
	}
	err := usbRemountROFn(m.Dir)
	r.at = time.Now()
	if err == nil {
		// What the kernel applied, not what was asked for.
		raw, rerr := os.ReadFile(filepath.Join(usbProcRoot, "mounts"))
		if rerr == nil {
			if am, ok := usbmedia.MountOf(usbmedia.ParseMounts(string(raw)), snap.Device); ok && am.Dir == m.Dir {
				snap.MountOptions = am.Options
				if !am.ReadOnly() {
					err = fmt.Errorf("the mount is still read-write after the remount (%s)", am.Options)
				}
			}
		}
	}
	if err != nil {
		r.done, r.err = false, err.Error()
		snap.RemountedRO, snap.RemountError = false, r.err
		if r.loggedErr != r.err {
			r.loggedErr = r.err
			s.logger.Warn("usb music: could not switch the firmware's mount of the music stick to read-only; serving it from the read-write mount",
				"device", snap.Device, "mount", m.Dir, "options", m.Options, "err", err)
		}
		return
	}
	r.done, r.err = true, ""
	snap.RemountedRO, snap.RemountError = true, ""
	if !r.loggedOK {
		r.loggedOK = true
		s.logger.Info("usb music: switched the firmware's mount of the music stick to read-only",
			"device", snap.Device, "mount", m.Dir, "options", snap.MountOptions)
	}
}

// OnUSBDiskLine is the kernel's syslog line about a USB disk (boxlog
// usbdisk.go): attached is true for an attach or a FAT mount line, false for a
// USB disconnect. It runs on the syslog reader's goroutine and returns at once.
//
// An attach starts one round of looks (usbSettleDelays, about ten seconds in
// all), because the firmware mounts the stick a moment after the kernel line:
// the round ends at the first look that finds the stick served or refused, and
// at the latest after the last delay. Further lines of the same insert while a
// round runs start nothing. A look never mounts anything itself (that waits
// for the Library, as at the agent start), but it does switch the firmware's
// mount of a music stick to read-only. A disconnect is one look, which stops
// serving a pulled stick and takes away a mount the agent made.
func (s *Server) OnUSBDiskLine(attached bool) {
	u := &s.usb
	u.mu.Lock()
	u.kernelEventAt = time.Now()
	u.kernelEvent = "gone"
	if attached {
		u.kernelEvent = "attached"
	}
	if !attached {
		u.mu.Unlock()
		go s.usbRefresh(false)
		return
	}
	if u.settling {
		u.mu.Unlock()
		return
	}
	u.settling = true
	delays := append([]time.Duration(nil), usbSettleDelays...)
	u.mu.Unlock()
	go s.usbSettleAfterAttach(delays)
}

// usbSettleAfterAttach is the round of looks one attach line starts.
func (s *Server) usbSettleAfterAttach(delays []time.Duration) {
	defer func() {
		s.usb.mu.Lock()
		s.usb.settling = false
		s.usb.mu.Unlock()
	}()
	var snap usbMusicSnapshot
	looks := 0
	for _, d := range delays {
		time.Sleep(d)
		snap = s.usbRefresh(false)
		looks++
		if snap.Present && (snap.Served || snap.Refusal != "" || snap.EFIOnly) {
			break
		}
	}
	s.logger.Info("usb music: looked at the stick after the kernel attached a USB disk",
		"looks", looks, "present", snap.Present, "served", snap.Served, "refusal", snap.Refusal,
		"waitingForLibrary", snap.WaitingForLibrary, "remountedRO", snap.RemountedRO)
}

// usbDropLocked stops serving, closes the stick and takes away a mount the
// agent made itself (a pulled stick leaves a stale mount behind otherwise).
func (s *Server) usbDropLocked(why string) {
	u := &s.usb
	if u.lib == nil && !u.ownMount {
		return
	}
	if u.lib != nil {
		_ = u.lib.Close()
	}
	if u.ownMount {
		if err := usbUnmountFn(u.dir); err != nil {
			s.logger.Info("usb music: could not take the read-only mount away", "dir", u.dir, "err", err)
		}
	}
	s.logger.Info("usb music: no longer serving the stick", "why", why, "device", u.dev)
	u.lib, u.dev, u.dir, u.ownMount, u.label, u.others = nil, "", "", false, "", ""
}

// usbPartitions is what usbOtherPartitions found.
type usbPartitions struct {
	// lines are the snapshot's OtherPartitions.
	lines []string
	// sig changes when a partition comes, goes, or is mounted elsewhere.
	sig string
	// mounted are the partitions that are mounted, in order.
	mounted []usbPartitionMount
	// unmounted is set when at least one of them is not mounted.
	unmounted bool
}

type usbPartitionMount struct {
	name, dir string
}

// usbOtherPartitions looks up the mounts of the stick's partitions other than
// the one served. It reads nothing from the stick.
func usbOtherPartitions(parts []string, mounts []usbmedia.Mount) usbPartitions {
	var out usbPartitions
	for _, p := range parts {
		om, ok := usbmedia.MountOf(mounts, p)
		if !ok {
			out.unmounted = true
			out.lines = append(out.lines, p+" not mounted")
			out.sig += p + "=;"
			continue
		}
		out.mounted = append(out.mounted, usbPartitionMount{name: p, dir: om.Dir})
		out.lines = append(out.lines, p+" "+om.Dir)
		out.sig += p + "=" + om.Dir + ";"
	}
	return out
}

// usbWithout returns parts without part, in order.
func usbWithout(parts []string, part string) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != part {
			out = append(out, p)
		}
	}
	return out
}

// usbPickPartition returns the partition to serve: the first one that is not
// an EFI system partition, "" when every one is. skipped names the EFI system
// partitions passed over, with how each was recognised (usbMusicSnapshot).
//
// The partition table decides (usbmedia.IsESPDevice: the MBR sector, the GPT
// header and one entry of the whole-disk node, read-only). Only when it cannot
// be read does the fallback look at the volume label, the size in sysfs and,
// if the partition is mounted, its top level (usbmedia.LooksLikeESP). It stops
// at the first partition that is not an EFI system partition, so a plain stick
// costs one small read of its partition table.
func usbPickPartition(parts []string, mounts []usbmedia.Mount) (string, []string) {
	var skipped []string
	for _, p := range parts {
		disk, n, ok := usbmedia.PartitionNumber(p)
		if !ok {
			// A disk without a partition table: no EFI system partition.
			return p, skipped
		}
		esp, err := usbmedia.IsESPDevice(filepath.Join(usbDevRoot, disk), n)
		how := "partition-type"
		if err != nil {
			root := ""
			if pm, mounted := usbmedia.MountOf(mounts, p); mounted {
				root = pm.Dir
			}
			esp = usbmedia.LooksLikeESP(usbmedia.ReadVolumeLabelDevice(filepath.Join(usbDevRoot, p)),
				usbPartitionBytes(disk, p), root)
			how = "label-efi"
		}
		if !esp {
			return p, skipped
		}
		skipped = append(skipped, p+" "+how)
	}
	return "", skipped
}

// usbPartitionBytes is a partition's size from sysfs (512-byte units whatever
// the sector size), 0 when it cannot be read.
func usbPartitionBytes(disk, part string) int64 {
	b, err := os.ReadFile(filepath.Join(usbMusicSysRoot, "block", disk, part, "size"))
	if err != nil {
		return 0
	}
	var n int64
	if _, err := fmt.Sscanf(strings.TrimSpace(string(b)), "%d", &n); err != nil || n < 0 {
		return 0
	}
	return n * 512
}

// usbCommitLocked stores snap and logs it once if the state changed.
func (s *Server) usbCommitLocked(snap usbMusicSnapshot) {
	u := &s.usb
	u.snap = snap
	sig := fmt.Sprintf("%v|%s|%s|%s|%s|%v|%s|%v|%v|%s|%s|%v", snap.Present, snap.Device, snap.Filesystem,
		snap.MountDir, snap.Classification, snap.Served, snap.Refusal, snap.WaitingForLibrary,
		snap.WaitingForPartitions, strings.Join(snap.OtherPartitions, ","), strings.Join(snap.SkippedEFI, ","),
		snap.EFIOnly)
	if sig == u.logged {
		return
	}
	u.logged = sig
	switch {
	case !snap.Present:
		s.logger.Info("usb music: no USB stick in the speaker")
	case snap.Served:
		s.logger.Info("usb music: serving the music stick", "device", snap.Device, "fs", snap.Filesystem,
			"fat", snap.FATType, "clusterBytes", snap.ClusterBytes, "mount", snap.MountDir,
			"mountedBy", snap.MountedBy, "options", snap.MountOptions, "names", snap.NameCharset,
			"skippedEFI", snap.SkippedEFI)
	case snap.WaitingForLibrary:
		s.logger.Info("usb music: FAT stick found, not mounted yet; mounted read-only when the Library is opened",
			"device", snap.Device, "clusterBytes", snap.ClusterBytes)
	case snap.EFIOnly:
		s.logger.Info("usb music: the stick holds nothing but an EFI system partition, nothing to serve",
			"device", snap.Device, "skippedEFI", snap.SkippedEFI)
	case snap.WaitingForPartitions:
		s.logger.Info("usb music: not deciding yet, another partition of the stick is not mounted",
			"device", snap.Device, "mount", snap.MountDir, "others", snap.OtherPartitions)
	default:
		s.logger.Info("usb music: the stick is not served", "refusal", snap.Refusal, "device", snap.Device,
			"fs", snap.Filesystem, "class", snap.Classification, "mount", snap.MountDir,
			"variant", snap.Variant, "others", snap.OtherPartitions, "err", snap.LastError)
	}
}

// usbServed returns the served stick, refreshing the state first.
func (s *Server) usbServed(allowMount bool) (*usbmedia.Library, usbmedia.Info, bool) {
	s.usbRefresh(allowMount)
	s.usb.mu.Lock()
	lib, id := s.usb.lib, s.usb.updateID
	s.usb.mu.Unlock()
	if lib == nil {
		return nil, usbmedia.Info{}, false
	}
	return lib, usbmedia.Info{UDN: s.usbUDN(), FriendlyName: s.usbFriendlyName(), UpdateID: id}, true
}

// usbNote records what a client read, for the debug state.
func (s *Server) usbNote(fn func(*usbMusicSnapshot)) {
	s.usb.mu.Lock()
	fn(&s.usb.snap)
	s.usb.mu.Unlock()
}

// usbUDN is the stick's UDN: one per speaker, stable across restarts, so a
// key saved from it, and the desktop app's list, keep finding it.
func (s *Server) usbUDN() string {
	id := ""
	if agentIdentityFn != nil {
		a, b := agentIdentityFn()
		id = a
		if id == "" {
			id = b
		}
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		id = "speaker"
	}
	return "uuid:str-usb-" + id
}

// isUSBUDN reports whether udn names this speaker's stick.
func (s *Server) isUSBUDN(udn string) bool {
	return udn != "" && udnKey(udn) == udnKey(s.usbUDN())
}

// usbFriendlyName is what a generic UPnP client calls the stick: "USB stick",
// its volume label when it has one, and the speaker's name. The STR apps show
// their own translated label, built from usbSpeakerName and usbLabel.
func (s *Server) usbFriendlyName() string {
	name := "USB stick"
	if l := s.usbLabel(); l != "" {
		name += " " + l
	}
	if sp := s.usbSpeakerName(); sp != "" {
		name += " (" + sp + ")"
	}
	return name
}

// usbSpeakerName is this speaker's own name, "" while it is not known.
func (s *Server) usbSpeakerName() string {
	if s.boxNameFn == nil {
		return ""
	}
	name, _ := s.boxNameFn()
	return strings.TrimSpace(name)
}

// usbLabel is the served stick's volume label, "" when none is served or it
// has none.
func (s *Server) usbLabel() string {
	s.usb.mu.Lock()
	defer s.usb.mu.Unlock()
	if s.usb.lib == nil {
		return ""
	}
	return s.usb.label
}

// usbResolve answers resolveMediaServer for the stick's UDN: the agent's own
// ContentDirectory over loopback, so every library path that browses a
// registered server browses the stick unchanged, and every URL it hands out is
// the loopback form the speaker can fetch. isUSB is false for any other UDN.
func (s *Server) usbResolve(udn string) (srv dlna.Server, isUSB, ok bool) {
	if !s.isUSBUDN(udn) {
		return dlna.Server{}, false, false
	}
	_, info, served := s.usbServed(true)
	if !served {
		return dlna.Server{}, true, false
	}
	return dlna.Server{
		UDN:           info.UDN,
		Location:      usbLoopbackBase + usbmedia.DescriptionPath,
		FriendlyName:  info.FriendlyName,
		Address:       strings.TrimPrefix(usbLoopbackBase, "http://"),
		CDSControlURL: usbLoopbackBase + usbmedia.ControlPath,
		CDSDeviceType: "urn:schemas-upnp-org:device:MediaServer:1",
	}, true, true
}

// usbServerEntry is the stick's line in /api/library/servers: a server to
// browse when one is served, or the reason it is not.
type usbServerEntry struct {
	UDN  string `json:"udn,omitempty"`
	Name string `json:"name"`
	// Kind is "usb", so a client can label it in its own language.
	Kind string `json:"kind"`
	// Location is the device description a client browses it through (the
	// desktop app). Built from the Host the client used, so it is reachable
	// from where the client sits (:8888 or :17008).
	Location string `json:"location,omitempty"`
	// Refusal is set instead of UDN when a stick is in but not served.
	Refusal string `json:"refusal,omitempty"`
	// Speaker is this speaker's own name, so a client can name the stick after
	// the speaker it is in even while it knows that speaker only by address.
	Speaker string `json:"speaker,omitempty"`
	// Label is the stick's volume label while it is served.
	Label string `json:"label,omitempty"`
}

// usbLibraryEntry returns the stick's line for a client that reached the
// agent at host, or false when no stick is in.
func (s *Server) usbLibraryEntry(host string) (usbServerEntry, bool) {
	snap := s.usbRefresh(true)
	if !snap.Present {
		return usbServerEntry{}, false
	}
	e := usbServerEntry{Name: s.usbFriendlyName(), Kind: "usb", Speaker: s.usbSpeakerName()}
	if !snap.Served {
		if snap.Refusal == "" {
			return usbServerEntry{}, false
		}
		e.Refusal = snap.Refusal
		return e, true
	}
	e.UDN = s.usbUDN()
	e.Label = s.usbLabel()
	if host != "" {
		e.Location = "http://" + host + usbmedia.DescriptionPath
	}
	return e, true
}

// handleUSB serves everything under /usb/: the device and service
// descriptions, the Browse control endpoint, the files and the covers. LAN
// only. As with any media server, everyone on the LAN can play the music on
// the stick; nothing else on it is reachable (usbmedia, os.Root, audio and
// cover names only).
func (s *Server) handleUSB(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "LAN only")
		return
	}
	lib, info, ok := s.usbServed(true)
	if !ok {
		if r.URL.Path == usbmedia.ControlPath {
			usbmedia.WriteFault(w, usbmedia.ErrCodeActionFailed, "No music stick in the speaker")
			return
		}
		http.Error(w, "no music stick in this speaker", http.StatusNotFound)
		return
	}
	base := "http://" + r.Host
	switch p := r.URL.Path; {
	case p == usbmedia.DescriptionPath:
		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		_, _ = w.Write(usbmedia.DeviceDescription(info))
	case p == usbmedia.SCPDPath:
		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		_, _ = w.Write([]byte(usbmedia.SCPD))
	case p == usbmedia.ControlPath:
		s.usbNote(func(sn *usbMusicSnapshot) { sn.Browses++ })
		lib.Control(w, r, base, info)
		s.usbNoteRoot(lib)
	case strings.HasPrefix(p, usbmedia.FilePrefix):
		if r.Method == http.MethodGet {
			s.usbNote(func(sn *usbMusicSnapshot) { sn.FileReads++ })
		}
		lib.ServeFile(w, r, usbmedia.FilePrefix)
	case strings.HasPrefix(p, usbmedia.ArtPrefix):
		lib.ServeFile(w, r, usbmedia.ArtPrefix)
	default:
		http.NotFound(w, r)
	}
}

// usbNoteRoot fills the lazily known root counts the first time a client has
// listed the top level (one more read of that one directory, once per stick).
func (s *Server) usbNoteRoot(lib *usbmedia.Library) {
	s.usb.mu.Lock()
	listed := s.usb.snap.RootListed
	s.usb.mu.Unlock()
	if listed {
		return
	}
	page, _, err := lib.Browse("0", 0, 0)
	if err != nil {
		s.usbNote(func(sn *usbMusicSnapshot) { sn.LastError = err.Error() })
		return
	}
	folders, files := 0, 0
	for _, e := range page {
		if e.Folder {
			folders++
		} else {
			files++
		}
	}
	s.usbNote(func(sn *usbMusicSnapshot) {
		sn.RootListed, sn.RootFolders, sn.RootFiles = true, folders, files
	})
}

// usbLoopbackURL turns a URL that points at THIS speaker's stick through one
// of its LAN addresses (http://<lan ip>:8888/usb/... or :17008/usb/...) into
// the loopback form the speaker's own renderer can fetch. Anything else, the
// stick of another speaker included, is returned unchanged. Applied where a
// URL enters the agent to be played or stored on a key.
func usbLoopbackURL(raw string) string {
	if !strings.HasPrefix(strings.ToLower(raw), "http://") || !strings.Contains(raw, "/usb/") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(u.Path, "/usb/") {
		return raw
	}
	if u.Host == boxurl.Authority {
		return raw
	}
	switch u.Port() {
	case "8888", "17008":
	default:
		return raw
	}
	if !usbIsOwnHost(u.Hostname()) {
		return raw
	}
	out := usbLoopbackBase + u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

// usbIsOwnHost reports whether host is one of this speaker's own addresses.
func usbIsOwnHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	for _, own := range usbOwnIPsFn() {
		if own.Equal(ip) {
			return true
		}
	}
	return false
}

// isUSBLoopbackFile reports whether raw is a file on this speaker's own stick
// in the loopback form. Only those may be probed over loopback: the probe
// clients refuse loopback for every other URL (SSRF guard), and the stick's
// files are plain audio the agent itself serves.
//
// The prefix alone is not enough: "/usb/file/../../api/..." starts with it
// too, and the loopback client is unguarded. So the URL must also parse to
// exactly this speaker's loopback authority, carry no user info, and have a
// path that is already clean (no "..", also not percent-encoded).
func isUSBLoopbackFile(raw string) bool {
	if !strings.HasPrefix(raw, usbLoopbackBase+usbmedia.FilePrefix) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || strings.Contains(u.Path, "\\") {
		return false
	}
	base, err := url.Parse(usbLoopbackBase)
	if err != nil || u.Scheme != base.Scheme || u.Host != base.Host {
		return false
	}
	return strings.HasPrefix(u.Path, usbmedia.FilePrefix) && path.Clean(u.Path) == u.Path
}

// usbFileMIME returns the MIME a URL is played with when it is a file on this
// speaker's own stick in the loopback form (usbLoopbackURL first), derived
// from the extension exactly as the stick serves it; mime unchanged for every
// other URL. A stick file must always take the direct UPnP path: without a
// MIME a play went the radio way, through the stream proxy, whose SSRF guard
// rightly refuses this speaker's own address, and the speaker answered
// AUDIO_ERROR_BAD_URL. The proxy's guard stays as it is.
func usbFileMIME(raw, mime string) string {
	if !isUSBLoopbackFile(raw) {
		return mime
	}
	u, err := url.Parse(raw)
	if err != nil {
		return mime
	}
	if m := usbmedia.MIMEFor(u.Path); m != "" {
		return m
	}
	return mime
}

// usbProbeClient is the client a length probe of a stick file uses: plain, no
// SSRF guard, for exactly the URLs isUSBLoopbackFile accepts.
func usbProbeClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		// The client is unguarded on loopback, so it never follows a redirect
		// away from the stick file it was given.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func ownInterfaceIPs() []net.IP {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			out = append(out, n.IP)
		}
	}
	return out
}

// usbVariant is the chassis codename from /proc/variant, "" off the speaker.
func usbVariant() string {
	b, err := os.ReadFile(filepath.Join(usbProcRoot, "variant"))
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(string(b)))
}

// mountMusicStickReadOnly mounts a FAT stick read-only, with no way to run
// anything from it. UTF-8 file names first; a kernel built without that
// codepage gets the plain mount.
func mountMusicStickReadOnly(dev, dir string) error {
	const base = "ro,nosuid,nodev,noexec"
	if err := runQuiet("mount", "-t", "vfat", "-o", base+",iocharset=utf8", dev, dir); err == nil {
		return nil
	}
	return runQuiet("mount", "-t", "vfat", "-o", base, dev, dir)
}

// runQuiet runs a short system command with a deadline and returns its output
// as the error when it fails.
func runQuiet(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return err
		}
		return fmt.Errorf("%s: %w: %s", name, err, msg)
	}
	return nil
}

// usbLoopbackPreset applies usbLoopbackURL to everything a preset plays.
func usbLoopbackPreset(p *presets.Preset) {
	p.StreamURL = usbLoopbackURL(p.StreamURL)
	p.Art = usbLoopbackURL(p.Art)
	for i := range p.Items {
		p.Items[i].URL = usbLoopbackURL(p.Items[i].URL)
		p.Items[i].Art = usbLoopbackURL(p.Items[i].Art)
	}
}
