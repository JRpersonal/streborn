//go:build windows

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// tryLockFile takes an exclusive, non-blocking lock on one byte at offset.
// held is true when another handle (this process or another) holds it. Windows
// releases the lock when the handle closes, which includes the process ending.
func tryLockFile(f *os.File, offset int64) (held bool, err error) {
	ol := new(windows.Overlapped)
	ol.Offset = uint32(offset)
	ol.OffsetHigh = uint32(offset >> 32)
	err = windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, ol)
	if err != nil {
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

func unlockFile(f *os.File, offset int64) {
	ol := new(windows.Overlapped)
	ol.Offset = uint32(offset)
	ol.OffsetHigh = uint32(offset >> 32)
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, ol)
}
