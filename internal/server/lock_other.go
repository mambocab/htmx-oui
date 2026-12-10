//go:build !unix

package server

// lockDir does nothing here (Windows has no flock in the standard library): two daemons
// started at the same moment on one directory can both start there. The daemon.json check
// in Run still refuses a second daemon started after the first is up.
func lockDir(stateDir string) (release func(), busy bool, err error) {
	return func() {}, false, nil
}
