package webui

import (
	"os"

	"golang.org/x/sys/unix"
)

// dropFileCache tells the kernel that f's cached pages are not needed any
// more. Only synced pages can go. Best effort: without it the kernel frees
// them later, on its own.
func dropFileCache(f *os.File) {
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
}
