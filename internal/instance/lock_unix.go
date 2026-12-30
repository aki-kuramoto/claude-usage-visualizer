//go:build unix

package instance

import (
	"os"
	"syscall"
)

// tryLock locks f, for this process alone or shared, without waiting. The
// lock belongs to the open file, which Go does not hand on to the programs
// it starts, so none of them can keep it.
func tryLock(f *os.File, alone bool) error {
	how := syscall.LOCK_SH
	if alone {
		how = syscall.LOCK_EX
	}
	for {
		switch err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB); err {
		case syscall.EINTR:
		case syscall.EWOULDBLOCK:
			return errLocked
		default:
			return err
		}
	}
}
