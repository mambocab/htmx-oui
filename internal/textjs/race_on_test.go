//go:build race

package textjs

// raceScale stretches the tests' time limits: the race detector makes goja about 10x slower,
// and a busy machine slower still.
const raceScale = 20
