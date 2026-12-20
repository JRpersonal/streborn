//go:build darwin

package main

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// currentOSVersion names this Mac's system version, "macOS 27.3", as
// sw_vers reports it. An update that resets the Local Network permission
// (#2671, macOS 27.3) moves this number.
func currentOSVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output()
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(out))
	if v == "" {
		return ""
	}
	return "macOS " + v
}
