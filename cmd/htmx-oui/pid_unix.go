//go:build unix

package main

import (
	"errors"
	"syscall"
)

// pidRunning reports whether a process with this pid exists.
func pidRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
