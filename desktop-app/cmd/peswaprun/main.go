// Command peswaprun marks a Windows program so that Windows loads it whole
// before it runs when it is started from a network share or a removable drive.
//
// Windows otherwise reads a program's pages from its file as they are needed.
// Started from a NAS, the app died with 0xc0000006 (in-page error) each time the
// connection to the share hiccuped, six times in half an hour (2026-12-29).
//
// It runs before the signature is applied, which covers these bits.
package main

import (
	"encoding/binary"
	"fmt"
	"os"
)

const (
	removableRunFromSwap = 0x0400 // IMAGE_FILE_REMOVABLE_RUN_FROM_SWAP
	netRunFromSwap       = 0x0800 // IMAGE_FILE_NET_RUN_FROM_SWAP
)

// mark sets both flags in a PE image, in place.
func mark(b []byte) error {
	if len(b) < 0x40 || b[0] != 'M' || b[1] != 'Z' {
		return fmt.Errorf("not a Windows program")
	}
	pe := int64(binary.LittleEndian.Uint32(b[0x3c:]))
	if pe+24 > int64(len(b)) || string(b[pe:pe+4]) != "PE\x00\x00" {
		return fmt.Errorf("no PE header")
	}
	at := b[pe+4+18:]
	binary.LittleEndian.PutUint16(at, binary.LittleEndian.Uint16(at)|removableRunFromSwap|netRunFromSwap)
	return nil
}

func run(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := mark(b); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return os.WriteFile(path, b, 0o755)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: peswaprun <program.exe>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "peswaprun:", err)
		os.Exit(1)
	}
}
