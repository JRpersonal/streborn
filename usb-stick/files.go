// Package usbstick embeds the SD stick template files via go:embed.
// The desktop app uses it to populate a fresh stick without the user
// needing the repo separately.
//
// There are two embeds on purpose. raw is the full stick set (scripts,
// configs and the ~0.9 MB str-shim.so) the desktop app writes; boot holds
// only the two boot files the speaker agent re-syncs onto the NAND
// (cmd/agent/bootstrap.go). The agent calls only BootFiles, so the linker
// drops raw from the agent binary, and the desktop app calls only
// Files/List/Read, so boot is dropped there. Do not add a package-level
// reference to raw (such as an init-time `var _ = Files()`): it would pull
// the whole set back into the agent, which runs on speakers with only a few
// MB of NAND left.
package usbstick

import (
	"embed"
	"io/fs"
)

//go:embed *.sh *.local *.json *.txt *.so
var raw embed.FS

//go:embed run.sh rc.local
var boot embed.FS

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
