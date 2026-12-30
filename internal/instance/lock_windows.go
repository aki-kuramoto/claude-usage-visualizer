//go:build windows

package instance

import (
	"os"

	"golang.org/x/sys/windows"
)

// tryLock locks f, for this process alone or shared, without waiting. On
// Windows nobody else can read what is locked, so the lock is on one byte far
// past the contents.
func tryLock(f *os.File, alone bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if alone {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{OffsetHigh: 1})
	if err == windows.ERROR_LOCK_VIOLATION || err == windows.ERROR_IO_PENDING {
		return errLocked
	}
	return err
}
