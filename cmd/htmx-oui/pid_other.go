//go:build !unix

package main

// pidRunning reports whether a process with this pid exists. Without a cheap check here, the
// daemon's address decides (findDaemon).
func pidRunning(pid int) bool { return pid > 0 }
