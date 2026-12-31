//go:build ignore

// gen_zoneinfo writes zoneinfo.zip.gz, the zone database the agent embeds, from
// Go's lib/time/zoneinfo.zip. Run it by hand when a Go release ships newer IANA
// data:
//
//	go -C internal/tzrules run gen_zoneinfo.go [path/to/zoneinfo.zip]
//
// Without a path it takes the zip of the Go that runs it. It prints the content
// digest for zoneContentSHA256 in the test.
//
// The entries are Go's, byte for byte, only in another order: sorted by their
// data read backwards, so zones that share their last rules stand next to each
// other. A zone and its aliases (Europe/Berlin, Arctic/Longyearbyen) are the
// same bytes, but in alphabetical order they lie further apart than the 32 KB
// gzip looks back. The order alone makes the file a fifth smaller; the agent
// looks entries up by name and never sees it.
package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

func pack(path string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()

	type entry struct {
		f         *zip.File
		data, key []byte
	}
	entries := make([]entry, 0, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
		key := slices.Clone(data)
		slices.Reverse(key)
		entries = append(entries, entry{f, data, key})
	}

	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.f.Name, b.f.Name) })
	sum := sha256.New()
	for _, e := range entries {
		_, _ = fmt.Fprintf(sum, "%s %d\n%s", e.f.Name, len(e.data), e.data)
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return bytes.Compare(a.key, b.key) })

	var out bytes.Buffer
	gw, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(gw)
	for _, e := range entries {
		if err := zw.Copy(e.f); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := gw.Close(); err != nil {
		return err
	}
	if err := os.WriteFile("zoneinfo.zip.gz", out.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Printf("%d entries, %d bytes, content sha256 %x\n", len(entries), out.Len(), sum.Sum(nil))
	return nil
}

func main() {
	path := filepath.Join(runtime.GOROOT(), "lib", "time", "zoneinfo.zip")
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	if err := pack(path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
