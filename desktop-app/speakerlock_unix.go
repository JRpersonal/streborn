//go:build !windows

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// tryLockFile takes an exclusive, non-blocking POSIX record lock on one byte at
// offset. held is true when another open file (this process or another) holds
// it. fcntl locks are released by the kernel when the process exits.
//
// fcntl and not flock: flock is per open file description on Linux but per
// process on some BSDs, and a record lock on a single byte is what Windows'
// LockFileEx does on the other side.
func tryLockFile(f *os.File, offset int64) (held bool, err error) {
	lk := unix.Flock_t{Type: unix.F_WRLCK, Whence: 0, Start: offset, Len: 1}
	if err := unix.FcntlFlock(f.Fd(), unix.F_SETLK, &lk); err != nil {
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EACCES) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

func unlockFile(f *os.File, offset int64) {
	lk := unix.Flock_t{Type: unix.F_UNLCK, Whence: 0, Start: offset, Len: 1}
	_ = unix.FcntlFlock(f.Fd(), unix.F_SETLK, &lk)
}
