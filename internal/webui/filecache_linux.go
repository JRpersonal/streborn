package webui

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// dropFileCache tells the kernel that f's cached pages are not needed any
// more. Only synced pages can go. Best effort: without it the kernel frees
// them later, on its own.
func dropFileCache(f *os.File) {
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
}

// hasNoName reports whether f was removed: no path leads to it any more, and it
// exists only until its last handle is closed.
func hasNoName(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 0
}
