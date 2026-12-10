package lang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fuzz targets (go test -fuzz; scripts/check.sh's go-fuzz suite runs each for a short while).
// Without -fuzz they run their seeds: the fidelity corpus and the conformance fixtures.
// A failing input is saved under testdata/fuzz/FuzzNAME/ and rerun by plain go test.

// fuzzSeeds adds every program of the repository's corpora to f.
func fuzzSeeds(f *testing.F) {
	n := 0
	for _, pat := range []string{"../../testdata/fidelity/*/*.oui", "../../testdata/upstream-spec/fixtures/*/*/*/input.oui"} {
		files, _ := filepath.Glob(pat)
		for _, p := range files {
			if b, err := os.ReadFile(p); err == nil {
				f.Add(string(b))
				n++
			}
		}
	}
	if n < 50 {
		f.Fatalf("only %d seed programs found; the corpus globs are out of date", n)
	}
}

// Parse never panics, and gives the same result twice.
func FuzzParse(f *testing.F) {
	fuzzSeeds(f)
	lib := loadDefaultLibrary(f)
	f.Fuzz(func(t *testing.T, src string) {
		a := programJSON(Parse(src, lib))
		if b := programJSON(Parse(src, lib)); a != b {
			t.Fatalf("two parses of the same text differ:\n%s\n%s", a, b)
		}
	})
}

// The streaming parser ends with the same program however the text is cut into chunks, and
// never panics on the way. (Its end is not always the batch parse: upstream's streaming
// parser counts a statement defined twice twice, and calls some unparseable text complete
// where the batch parser calls it incomplete; lang-diff compares both with upstream.)
func FuzzStreamParse(f *testing.F) {
	fuzzSeeds(f)
	lib := loadDefaultLibrary(f)
	f.Fuzz(func(t *testing.T, src string) {
		whole := NewStreamParser(lib)
		whole.Push(src)
		want := programJSON(whole.End())
		sp := NewStreamParser(lib)
		a, b := len(src)/3, 2*len(src)/3
		for _, c := range []string{src[:a], src[a:b], src[b:]} {
			sp.Push(c)
		}
		if got := programJSON(sp.End()); got != want {
			t.Fatalf("streamed in chunks cut at bytes %d and %d, the end differs from the text pushed at once\nprogram: %q\nchunks: %s\nat once: %s",
				a, b, src, got, want)
		}
		// Set with a text that does not extend the buffer starts over.
		short := strings.TrimSuffix(src, "\n")
		again := NewStreamParser(lib)
		again.Push(short)
		if got := programJSON(sp.Set(short, true)); got != programJSON(again.End()) {
			t.Fatalf("Set after a finished stream differs from a new stream of the same text\nprogram: %q", short)
		}
	})
}
