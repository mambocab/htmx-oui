//go:build unix

package server

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lockDir takes an exclusive lock on stateDir/daemon.lock for as long as the daemon runs, so
// that two daemons started at the same moment cannot both serve the directory. busy is true
// when another process holds it. The lock goes with the open file (flock), so a killed daemon
// leaves none behind.
func lockDir(stateDir string) (release func(), busy bool, err error) {
	f, err := os.OpenFile(filepath.Join(stateDir, "daemon.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return func() { f.Close() }, false, nil
}
