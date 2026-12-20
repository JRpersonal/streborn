//go:build strctl

package main

import (
	"net"
	"os"

	"streborn-app/agentbin"
)

// strctl's entry point: this package built with -tags strctl (make strctl).
// main.go, the window, is left out of that build.
func main() {
	// The pure-Go resolver, as in the app (main.go).
	net.DefaultResolver.PreferGo = true
	agentbinLoad = agentbin.Load
	args := os.Args[1:]
	os.Exit(runStrctl(args, strctlRealEnv(os.Stdout, os.Stderr, verboseFlag(args))))
}
