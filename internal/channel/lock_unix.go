//go:build !windows

package channel

import (
	"os"
	"syscall"
)

// lockFile takes an exclusive advisory lock (flock), the same lock PHP's
// flock(LOCK_EX) uses, so Go and PHP writers serialize with each other.
func lockFile(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }

func unlockFile(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
