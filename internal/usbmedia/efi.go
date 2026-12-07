package usbmedia

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"strings"
)

// EFI system partitions (#2096). A stick formatted on a Mac (GUID partition
// map) carries a small EFI system partition first (sda1, FAT, label "EFI",
// about 200 MB, normally empty or holding only an EFI folder) and the user's
// files on the second partition. Serving the first partition of such a stick
// shows an empty library, so the agent skips an EFI system partition and
// serves the next one.
//
// The partition table decides (IsESP): the GPT partition type GUID
// C12A7328-F81F-11D2-BA4B-00A0C93EC93B, or MBR partition type 0xEF. It is read
// from the whole-disk device node (/dev/sda), not from sysfs: the speaker's
// 3.14 kernel exposes no partition type there, and Bose's udev keeps no blkid
// database. The read is small and bounded: the MBR sector, the GPT header and
// the one 128-byte entry of the partition asked about. Only when the table
// cannot tell (the disk node cannot be opened, no MBR signature, a GPT header
// whose checksum does not match) does the caller fall back to LooksLikeESP.

// espTypeGUID is C12A7328-F81F-11D2-BA4B-00A0C93EC93B in its on-disk byte
// order: the first three fields little-endian, the last two as written.
var espTypeGUID = [16]byte{
	0x28, 0x73, 0x2A, 0xC1, 0x1F, 0xF8, 0xD2, 0x11,
	0xBA, 0x4B, 0x00, 0xA0, 0xC9, 0x3E, 0xC9, 0x3B,
}

const (
	mbrTypeESP           = 0xEF
	mbrTypeGPTProtective = 0xEE
	gptHeaderMinSize     = 92
	gptMaxEntrySize      = 4096
	// espMaxBytes bounds LooksLikeESP: an EFI system partition is 100 to 300
	// MB in practice (a Mac makes 200 MiB); a FAT partition above 1 GiB is
	// someone's data, whatever its label says.
	espMaxBytes = 1 << 30
)

// ErrNoPartitionTable is returned by IsESP when the disk's partition table
// cannot say what a partition is.
var ErrNoPartitionTable = errors.New("usbmedia: no readable partition table")

// PartitionNumber splits a partition device name into its disk and its number
// ("sda2" is "sda", 2). A name without a number (a disk without a partition
// table, "sda") returns ok false.
func PartitionNumber(part string) (disk string, n int, ok bool) {
	disk = strings.TrimRight(part, "0123456789")
	if disk == part || disk == "" {
		return part, 0, false
	}
	if _, err := fmt.Sscanf(part[len(disk):], "%d", &n); err != nil || n < 1 {
		return part, 0, false
	}
	return disk, n, true
}

// IsESP reports whether partition n (1-based, the N of "sdaN") of the disk on
// r is an EFI system partition, by the partition table. err wraps
// ErrNoPartitionTable when the table cannot tell.
func IsESP(r io.ReaderAt, n int) (bool, error) {
	if n < 1 {
		return false, fmt.Errorf("%w: partition number %d", ErrNoPartitionTable, n)
	}
	mbr := make([]byte, 512)
	if _, err := r.ReadAt(mbr, 0); err != nil {
		return false, fmt.Errorf("%w: %w", ErrNoPartitionTable, err)
	}
	if mbr[510] != 0x55 || mbr[511] != 0xAA {
		return false, fmt.Errorf("%w: no MBR signature", ErrNoPartitionTable)
	}
	protective := false
	for i := 0; i < 4; i++ {
		if mbr[446+16*i+4] == mbrTypeGPTProtective {
			protective = true
		}
	}
	if !protective {
		// A plain MBR: the kernel numbers the four primary slots 1 to 4. An
		// ESP is never a logical partition, but say "cannot tell" rather than
		// guess.
		if n > 4 {
			return false, fmt.Errorf("%w: logical partition %d", ErrNoPartitionTable, n)
		}
		return mbr[446+16*(n-1)+4] == mbrTypeESP, nil
	}
	// The GPT header is at LBA 1. Sticks have 512-byte sectors; 4 KB native
	// sector disks put it at 4096.
	for _, ss := range []int64{512, 4096} {
		ok, found, err := gptEntryIsESP(r, ss, n)
		if found {
			return ok, err
		}
	}
	return false, fmt.Errorf("%w: protective MBR without a valid GPT header", ErrNoPartitionTable)
}

// gptEntryIsESP reads the GPT header at LBA 1 for sector size ss and the entry
// of partition n. found is false when there is no valid header at ss.
func gptEntryIsESP(r io.ReaderAt, ss int64, n int) (isESP, found bool, err error) {
	hdr := make([]byte, 512)
	if _, err := r.ReadAt(hdr, ss); err != nil && !errors.Is(err, io.EOF) {
		return false, false, nil
	}
	if string(hdr[:8]) != "EFI PART" {
		return false, false, nil
	}
	size := binary.LittleEndian.Uint32(hdr[12:16])
	if size < gptHeaderMinSize || size > uint32(len(hdr)) {
		return false, false, nil
	}
	want := binary.LittleEndian.Uint32(hdr[16:20])
	check := append([]byte(nil), hdr[:size]...)
	copy(check[16:20], []byte{0, 0, 0, 0})
	if crc32.ChecksumIEEE(check) != want {
		return false, false, nil
	}
	entriesLBA := binary.LittleEndian.Uint64(hdr[72:80])
	count := binary.LittleEndian.Uint32(hdr[80:84])
	entrySize := binary.LittleEndian.Uint32(hdr[84:88])
	if entriesLBA < 2 || entrySize < 128 || entrySize > gptMaxEntrySize || entrySize%8 != 0 {
		return false, true, fmt.Errorf("%w: GPT header with entries at LBA %d, size %d", ErrNoPartitionTable, entriesLBA, entrySize)
	}
	if uint32(n) > count {
		return false, true, fmt.Errorf("%w: partition %d beyond the %d GPT entries", ErrNoPartitionTable, n, count)
	}
	typ := make([]byte, 16)
	off := int64(entriesLBA)*ss + int64(n-1)*int64(entrySize)
	if _, err := r.ReadAt(typ, off); err != nil {
		return false, true, fmt.Errorf("%w: GPT entry %d: %w", ErrNoPartitionTable, n, err)
	}
	return bytes.Equal(typ, espTypeGUID[:]), true, nil
}

// IsESPDevice opens the whole-disk device node read-only and asks IsESP.
func IsESPDevice(diskPath string, n int) (bool, error) {
	f, err := os.Open(diskPath)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrNoPartitionTable, err)
	}
	defer func() { _ = f.Close() }()
	return IsESP(f, n)
}

// LooksLikeESP is the fallback for a disk whose partition table could not be
// read: the FAT volume label is "EFI" (what a Mac writes), the partition is
// at most 1 GiB (sizeBytes, 0 when unknown), and, when it is mounted at root
// (root not ""), its top level holds nothing but an EFI folder and hidden
// entries. Each condition alone also fits a music stick; together they do not.
func LooksLikeESP(label string, sizeBytes int64, root string) bool {
	if !strings.EqualFold(strings.TrimSpace(label), "EFI") {
		return false
	}
	if sizeBytes > espMaxBytes {
		return false
	}
	if root == "" {
		// Not mounted: label and size are all there is. A label alone is not
		// enough.
		return sizeBytes > 0
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if hidden(e.Name()) {
			continue
		}
		if e.IsDir() && strings.EqualFold(e.Name(), "EFI") {
			continue
		}
		return false
	}
	return true
}
