// Command gen writes <file>.gz next to each file named on the command line, for
// a go:embed that reads it with gzembed.Inflate. Run it through `go generate`.
// It leaves a copy with the right content alone, so the committed bytes only
// change when the source does, not whenever a newer Go compresses differently.
package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"

	"github.com/JRpersonal/streborn/internal/gzembed"
)

func pack(src string) error {
	body, err := os.ReadFile(src) //nolint:gosec // developer tool, paths come from go:generate lines
	if err != nil {
		return err
	}
	dst := src + ".gz"
	if old, err := os.ReadFile(dst); err == nil { //nolint:gosec // see above
		if got, err := gzembed.Inflate(old); err == nil && bytes.Equal(got, body) {
			return nil
		}
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := zw.Write(body); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil { //nolint:gosec // a tracked source file
		return err
	}
	fmt.Printf("%s: %d bytes from %d\n", dst, buf.Len(), len(body))
	return nil
}

func main() {
	for _, src := range os.Args[1:] {
		if err := pack(src); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
