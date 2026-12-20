//go:build !windows && !darwin

package main

import (
	"bufio"
	"os"
	"strings"
)

// currentOSVersion names this Linux system: the distribution's PRETTY_NAME
// and the running kernel, "Ubuntu 24.04.2 LTS, kernel 6.8.0-51-generic".
// Either half alone is used when the other cannot be read.
func currentOSVersion() string {
	var parts []string
	if f, err := os.Open("/etc/os-release"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
				if v = strings.Trim(v, `"'`); v != "" {
					parts = append(parts, v)
				}
				break
			}
		}
		f.Close()
	}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		if k := strings.TrimSpace(string(b)); k != "" {
			parts = append(parts, "kernel "+k)
		}
	}
	return strings.Join(parts, ", ")
}
