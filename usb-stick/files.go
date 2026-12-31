// Package usbstick embeds the SD stick template files via go:embed.
// The desktop app uses it to populate a fresh stick without the user
// needing the repo separately.
//
// There are two embeds on purpose. raw is the full stick set (scripts,
// configs and the ~0.8 MB str-shim.so) the desktop app writes; boot holds
// only the two boot files the speaker agent re-syncs onto the NAND
// (cmd/agent/bootstrap.go). The agent calls only BootFiles, so the linker
// drops raw from the agent binary, and the desktop app calls only
// Files/List/Read, so boot is dropped there. Do not add a package-level
// reference to raw (such as an init-time `var _ = Files()`): it would pull
// the whole set back into the agent, which runs on speakers with only a few
// MB of NAND left.
package usbstick

import (
	"bytes"
	"embed"
	"io/fs"
)

//go:embed *.sh *.local *.json *.txt *.so
var raw embed.FS

//go:embed run.sh rc.local
var boot embed.FS

// ShimName is the LD_PRELOAD shim built from shim/shim.c. The repository tracks
// only an empty stub under this name, so go:embed finds the file on a clean
// checkout; the release workflow and `make shim-embed` fill it. Whoever hands
// the stick set on must drop the file while IsShim says no.
const ShimName = "str-shim.so"

// minShimBytes is far below any real shim (about 800 KB) and only tells a
// finished build from a cut-off one. shim/check.sh uses the same limit.
const minShimBytes = 4096

// IsShim reports whether data is a filled shim, a 32-bit little-endian ARM
// shared object, and not the empty stub or a broken build.
func IsShim(data []byte) bool {
	return len(data) >= minShimBytes &&
		bytes.HasPrefix(data, []byte("\x7fELF\x01\x01\x01")) &&
		bytes.Equal(data[16:20], []byte{3, 0, 40, 0}) // ET_DYN, EM_ARM
}

// Files returns all embedded stick template files as an io/fs.FS.
// Iterate via fs.WalkDir.
func Files() fs.FS { return raw }

// BootFiles returns only run.sh and rc.local, the boot path files the agent
// keeps in sync on the speaker's NAND. Their bytes are identical to the same
// names in Files.
func BootFiles() fs.FS { return boot }

// List returns the names of all embedded files (without path).
func List() ([]string, error) {
	entries, err := raw.ReadDir(".")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Read returns the raw bytes of an embedded file.
func Read(name string) ([]byte, error) {
	return raw.ReadFile(name)
}
