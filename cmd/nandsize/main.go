// Command nandsize estimates how much flash a file takes on a speaker, for the
// agent size guard in build.yml. /mnt/nv is UBIFS, which compresses every 4 KiB
// block by itself, so the plain file size misleads: the linker rounds a
// segment up to 64 KiB, and that padding costs next to nothing on flash.
//
// It deflates block by block. UBIFS uses LZO, which packs less tightly, so the
// result compares two builds with each other and is not the exact footprint.
// It also moves a little with the Go version: compare builds with one toolchain.
//
//	go run ./cmd/nandsize [-max bytes] file
package main

import (
	"compress/flate"
	"flag"
	"fmt"
	"io"
	"os"
)

// blockSize is the unit UBIFS compresses (UBIFS_BLOCK_SIZE).
const blockSize = 4096

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// packedSize sums the deflated size of every block. A block that does not get
// smaller counts in full, the way UBIFS stores it.
func packedSize(r io.Reader) (raw, packed int64, err error) {
	var c counter
	zw, err := flate.NewWriter(&c, flate.DefaultCompression)
	if err != nil {
		return 0, 0, err
	}
	buf := make([]byte, blockSize)
	for {
		n, rerr := io.ReadFull(r, buf)
		if n > 0 {
			c.n = 0
			zw.Reset(&c)
			if _, err := zw.Write(buf[:n]); err != nil {
				return 0, 0, err
			}
			if err := zw.Close(); err != nil {
				return 0, 0, err
			}
			raw += int64(n)
			packed += min(c.n, int64(n))
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			return raw, packed, nil
		}
		if rerr != nil {
			return 0, 0, rerr
		}
	}
}

func run(path string, limit int64, out io.Writer) error {
	f, err := os.Open(path) //nolint:gosec // developer tool, the path is its argument
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	raw, packed, err := packedSize(f)
	if err != nil {
		return err
	}
	if raw == 0 {
		return fmt.Errorf("%s is empty", path)
	}
	_, _ = fmt.Fprintf(out, "%s: %d bytes packed (%d plain)", path, packed, raw)
	if limit > 0 {
		_, _ = fmt.Fprintf(out, ", ceiling %d packed, headroom %d", limit, limit-packed)
	}
	_, _ = fmt.Fprintln(out)
	if limit > 0 && packed > limit {
		return fmt.Errorf("%s packs to %d bytes, over the ceiling of %d", path, packed, limit)
	}
	return nil
}

func main() {
	limit := flag.Int64("max", 0, "fail when the packed size is over this many bytes")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: nandsize [-max bytes] file")
		os.Exit(2)
	}
	if err := run(flag.Arg(0), *limit, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "nandsize:", err)
		os.Exit(1)
	}
}
