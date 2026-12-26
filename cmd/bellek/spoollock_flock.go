//go:build darwin || linux

package main

import (
	"errors"
	"os"
	"syscall"
)

func lockHeld(dir *os.File) bool {
	return errors.Is(syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}
