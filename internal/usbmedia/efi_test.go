package usbmedia

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
)

// basicDataGUID is EBD0A0A2-B9E5-4433-87C0-68B6B72699C7 on disk, the type a
// Mac gives the FAT data partition of a stick it formats.
var basicDataGUID = [16]byte{0xA2, 0xA0, 0xD0, 0xEB, 0xE5, 0xB9, 0x33, 0x44, 0x87, 0xC0, 0x68, 0xB6, 0xB7, 0x26, 0x99, 0xC7}

// gptDisk is the start of a disk with a protective MBR and a GUID partition
// map whose entries have the given types, for sector size ss.
func gptDisk(ss int, types ...[16]byte) []byte {
	img := make([]byte, ss*2+128*128)
	img[446+4] = mbrTypeGPTProtective
	img[510], img[511] = 0x55, 0xAA
	h := img[ss : ss+92]
	copy(h, "EFI PART")
	binary.LittleEndian.PutUint32(h[8:], 0x00010000)
	binary.LittleEndian.PutUint32(h[12:], 92)
	binary.LittleEndian.PutUint64(h[72:], 2)
	binary.LittleEndian.PutUint32(h[80:], 128)
	binary.LittleEndian.PutUint32(h[84:], 128)
	for i, t := range types {
		copy(img[2*ss+i*128:], t[:])
	}
	binary.LittleEndian.PutUint32(h[16:], crc32.ChecksumIEEE(h))
	return img
}

func mbrDisk(types ...byte) []byte {
	img := make([]byte, 512)
	for i, t := range types {
		img[446+16*i+4] = t
	}
	img[510], img[511] = 0x55, 0xAA
	return img
}

func TestIsESPReadsThePartitionTable(t *testing.T) {
	esp := espTypeGUID
	cases := []struct {
		name    string
		img     []byte
		n       int
		want    bool
		wantErr bool
	}{
		{"Mac stick, EFI partition", gptDisk(512, esp, basicDataGUID), 1, true, false},
		{"Mac stick, data partition", gptDisk(512, esp, basicDataGUID), 2, false, false},
		{"4 KB sectors", gptDisk(4096, esp, basicDataGUID), 1, true, false},
		{"GPT, empty entry", gptDisk(512, esp), 2, false, false},
		{"MBR FAT32", mbrDisk(0x0C), 1, false, false},
		{"MBR ESP", mbrDisk(0xEF, 0x0C), 1, true, false},
		{"MBR second slot", mbrDisk(0xEF, 0x0C), 2, false, false},
		{"MBR logical partition", mbrDisk(0x0C), 5, false, true},
		{"no MBR signature", make([]byte, 1024), 1, false, true},
		{"too short", []byte{1, 2, 3}, 1, false, true},
		{"partition 0", mbrDisk(0xEF), 0, false, true},
		{"beyond the GPT entries", gptDisk(512, esp), 200, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := IsESP(bytes.NewReader(c.img), c.n)
			if got != c.want || (err != nil) != c.wantErr {
				t.Fatalf("IsESP = %v, %v; want %v, error %v", got, err, c.want, c.wantErr)
			}
			if err != nil && !errors.Is(err, ErrNoPartitionTable) {
				t.Fatalf("the error must say the table cannot tell: %v", err)
			}
		})
	}

	// A header whose checksum does not match is not trusted.
	bad := gptDisk(512, esp, basicDataGUID)
	bad[512+40] ^= 0xFF
	if got, err := IsESP(bytes.NewReader(bad), 1); got || err == nil {
		t.Fatalf("a corrupt GPT header: %v, %v", got, err)
	}
}

func TestIsESPDevice(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sda")
	if err := os.WriteFile(p, gptDisk(512, espTypeGUID, basicDataGUID), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := IsESPDevice(p, 1); !ok || err != nil {
		t.Fatalf("IsESPDevice = %v, %v", ok, err)
	}
	if _, err := IsESPDevice(filepath.Join(dir, "sdb"), 1); !errors.Is(err, ErrNoPartitionTable) {
		t.Fatalf("a missing disk node: %v", err)
	}
}

func TestPartitionNumber(t *testing.T) {
	for in, want := range map[string]struct {
		disk string
		n    int
		ok   bool
	}{
		"sda1":  {"sda", 1, true},
		"sdb12": {"sdb", 12, true},
		"sda":   {"sda", 0, false},
		"sda0":  {"sda0", 0, false},
		"1":     {"1", 0, false},
	} {
		disk, n, ok := PartitionNumber(in)
		if disk != want.disk || n != want.n || ok != want.ok {
			t.Errorf("%q: got %q %d %v, want %+v", in, disk, n, ok, want)
		}
	}
}

func TestLooksLikeESP(t *testing.T) {
	efiOnly := t.TempDir()
	if err := os.MkdirAll(filepath.Join(efiOnly, "EFI", "BOOT"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(efiOnly, ".fseventsd"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	music := t.TempDir()
	if err := os.MkdirAll(filepath.Join(music, "EFI"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(music, "a.mp3"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const mac = 200 << 20
	cases := []struct {
		name  string
		label string
		size  int64
		root  string
		want  bool
	}{
		{"Mac EFI partition, mounted", "EFI", mac, efiOnly, true},
		{"empty EFI partition, mounted", "efi", mac, t.TempDir(), true},
		{"Mac EFI partition, not mounted", "EFI", mac, "", true},
		{"size unknown, not mounted", "EFI", 0, "", false},
		{"size unknown, mounted", "EFI", 0, efiOnly, true},
		{"music next to an EFI folder", "EFI", mac, music, false},
		{"another label", "MUSIC", mac, efiOnly, false},
		{"no label", "", mac, efiOnly, false},
		{"too big for an EFI partition", "EFI", 8 << 30, efiOnly, false},
	}
	for _, c := range cases {
		if got := LooksLikeESP(c.label, c.size, c.root); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
