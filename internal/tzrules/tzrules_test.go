package tzrules

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

// zoneContentSHA256 is the SHA-256 over every name and file in Go's
// lib/time/zoneinfo.zip (IANA DataVersion), in alphabetical order. The embedded
// archive holds the same entries in another order. gen_zoneinfo.go prints it
// when it writes the file.
const zoneContentSHA256 = "c2103d44ba26c572e95c369378147255407d8e74fbfdab753e6258cca938c3dd"

// The embedded archive must hold every zone of Go's, byte for byte.
func TestEmbeddedArchiveHoldsGosZones(t *testing.T) {
	data, err := zoneinfoZip()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(zr.File, func(a, b *zip.File) int { return strings.Compare(a.Name, b.Name) })
	sum := sha256.New()
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		zone, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(sum, "%s %d\n%s", f.Name, len(zone), zone)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != zoneContentSHA256 {
		t.Fatalf("the %d embedded zones: sha256 %s, want %s", len(zr.File), got, zoneContentSHA256)
	}
	if len(zoneinfoZipGz) >= len(data)/4 {
		t.Fatalf("embedded archive is %d bytes for %d inflated: not packed by gen_zoneinfo.go?", len(zoneinfoZipGz), len(data))
	}
}

// British Columbia stays on UTC-7 from November 2026 (IANA 2026b). This is the
// change the speaker's own 2022 zone files do not know, so it is the one that
// proves the embedded data is what Load reads.
func TestVancouverIsPermanentUTCMinus7(t *testing.T) {
	loc, err := Load("America/Vancouver")
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{
		time.Date(2026, 11, 9, 5, 38, 0, 0, time.UTC),
		time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC),
	} {
		if _, off := at.In(loc).Zone(); off != -7*3600 {
			t.Fatalf("America/Vancouver at %s: offset %d s, want -25200 (zone data older than 2026b?)", at, off)
		}
	}
}

func TestLoadKnownZonesAndEdges(t *testing.T) {
	for _, name := range []string{"", " ", "UTC"} {
		loc, err := Load(name)
		if err != nil || loc != time.UTC {
			t.Fatalf("Load(%q) = %v, %v; want UTC", name, loc, err)
		}
	}
	loc, err := Load("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	if _, off := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC).In(loc).Zone(); off != 2*3600 {
		t.Fatalf("Europe/Berlin summer offset %d", off)
	}
	again, err := Load("Europe/Berlin")
	if err != nil || again != loc {
		t.Fatalf("second Load should come from the cache: %v %v", again, err)
	}
	if _, err := Load("Not/AZone"); err == nil {
		t.Fatal("an unknown zone must be an error")
	}
}
