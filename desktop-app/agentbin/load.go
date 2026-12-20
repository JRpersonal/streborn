//go:build strctl

package agentbin

import "sync"

// strctl embeds nothing: it downloads the agent and the Spotify engine of its
// own release, verifies them, and hands them over here before any install or
// update starts. Bytes and GoLibrespotBytes then answer exactly as they do in
// the desktop app, so every install and update path runs unchanged.
var (
	loadMu            sync.Mutex
	armBinary         []byte
	goLibrespotBinary []byte
)

// Load sets the agent and engine binaries for this run. It must be called
// before the first install or update reads them.
func Load(arm, engine []byte) {
	loadMu.Lock()
	defer loadMu.Unlock()
	armBinary = arm
	goLibrespotBinary = engine
}
