//go:build unix

package reconciler

import (
	"errors"
	"os"
	"syscall"
)

func flockExclusive(f *os.File) error {
	return tryFlock(f, syscall.LOCK_EX)
}

func flockShared(f *os.File) error {
	return tryFlock(f, syscall.LOCK_SH)
}

func tryFlock(f *os.File, mode int) error {
	err := syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrBusy
	}
	return err
}
