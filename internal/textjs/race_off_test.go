//go:build !race

package textjs

// raceScale stretches the tests' time limits under the race detector (race_on_test.go).
const raceScale = 1
