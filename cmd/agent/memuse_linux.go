//go:build linux

package main

import (
	"io/fs"
	"path/filepath"
	"syscall"
)

// memUseWalkMax bounds the search for big files on the RAM file systems.
const memUseWalkMax = 5000

// tmpfsUse returns how much each RAM file system holds. STR binds single
// files of /tmp over others (/etc/hosts, the certificate bundle), and each of
// those shows up as a mount of its own, so a file system already seen is
// skipped.
func tmpfsUse(mounts []string) []sizedName {
	seen := map[uint64]bool{}
	var out []sizedName
	for _, m := range mounts {
		var id syscall.Stat_t
		var st syscall.Statfs_t
		if syscall.Stat(m, &id) != nil || seen[id.Dev] || syscall.Statfs(m, &st) != nil {
			continue
		}
		seen[id.Dev] = true
		out = append(out, sizedName{Name: m, KB: int64(st.Blocks-st.Bfree) * int64(st.Bsize) / 1024})
	}
	return out
}

// tmpfsFiles lists the files on the given file systems with the memory they
// take. It never leaves a file system: a USB stick mounted below /media or
// /tmp is not walked.
func tmpfsFiles(mounts []sizedName) []sizedName {
	var out []sizedName
	left := memUseWalkMax
	for _, m := range mounts {
		var root syscall.Stat_t
		if syscall.Stat(m.Name, &root) != nil {
			continue
		}
		_ = filepath.WalkDir(m.Name, func(path string, d fs.DirEntry, err error) error {
			if left--; left < 0 {
				return filepath.SkipAll
			}
			if err != nil {
				return nil // gone or unreadable: the rest still counts
			}
			var st syscall.Stat_t
			if syscall.Lstat(path, &st) != nil {
				return nil
			}
			if st.Dev != root.Dev {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() {
				out = append(out, sizedName{Name: path, KB: st.Blocks / 2})
			}
			return nil
		})
	}
	return out
}
