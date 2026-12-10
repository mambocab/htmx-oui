package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FuzzRender renders text as `render --standalone` does (go test -fuzz; scripts/check.sh's
// go-fuzz suite runs it for a short while). It must not panic, and no component may fail with
// a Go runtime error: upstream's error boundary hides a component that throws, so a render
// error alone is allowed, but a nil dereference or an index out of range is ours. Without
// -fuzz it renders its seeds, the fidelity corpus (-short: every tenth program).
func FuzzRender(f *testing.F) {
	files, _ := filepath.Glob("../../testdata/fidelity/*/*.oui")
	if len(files) < 50 {
		f.Fatalf("only %d seed programs found; the corpus glob is out of date", len(files))
	}
	for i, p := range files {
		if testing.Short() && i%10 != 0 {
			continue // -short: every tenth program
		}
		if b, err := os.ReadFile(p); err == nil {
			f.Add(string(b))
		}
	}
	s, err := New(Options{Dir: f.TempDir(), Static: true, Logf: func(string, ...any) {}})
	if err != nil {
		f.Fatal(err)
	}
	// Load the text engine (upstream's JS for markdown, code highlighting and formatting) before
	// fuzzing: under -fuzz every package, goja included, is built with coverage instrumentation
	// and the load takes about 10 s, which the first input that needs the engine would otherwise
	// pay, and the fuzzing worker treats an input that runs 10 s as hung.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := s.text.WaitPrimed(ctx); err != nil {
		f.Fatalf("text engine did not load: %v", err)
	}
	f.Fuzz(func(t *testing.T, src string) {
		html, errs, err := s.RenderStatic("p", src, true, 2*time.Second)
		if err != nil {
			t.Fatalf("render failed: %v\nprogram: %q", err, src)
		}
		if !strings.Contains(html, "</html>") {
			t.Fatalf("no whole page rendered\nprogram: %q", src)
		}
		for _, e := range errs {
			if e.Source == "render" && (strings.Contains(e.Message, "runtime error") || strings.Contains(e.Message, "invalid memory")) {
				t.Fatalf("%s failed with a Go runtime error: %s\nprogram: %q", e.Component, e.Message, src)
			}
		}
	})
}
