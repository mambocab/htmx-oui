package extras

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every NAME.md in the directory but README.md is a prompt with a one-line summary, listed in
// name order; Get prints the body without the front matter and refuses other names.
func TestPrompts(t *testing.T) {
	ps, err := List()
	if err != nil {
		t.Fatal(err)
	}
	mds, _ := filepath.Glob("*.md")
	if len(ps) != len(mds)-1 {
		t.Fatalf("%d prompts listed, %d .md files besides README.md", len(ps), len(mds)-1)
	}
	for i, p := range ps {
		if i > 0 && ps[i-1].Name >= p.Name {
			t.Errorf("not sorted: %s before %s", ps[i-1].Name, p.Name)
		}
		if strings.Contains(p.Summary, "\n") || len(p.Summary) > 160 {
			t.Errorf("%s: summary is not one short line: %q", p.Name, p.Summary)
		}
		if !strings.HasPrefix(p.Body, "# ") || strings.Contains(p.Body[:20], "summary:") {
			t.Errorf("%s: body does not start at its heading: %.40q", p.Name, p.Body)
		}
		b, _ := os.ReadFile(p.Name + ".md")
		if !strings.HasSuffix(string(b), p.Body) {
			t.Errorf("%s: body is not the file's text after the front matter", p.Name)
		}
	}
	for _, want := range []string{"visualizer-pad", "zoomable-views"} {
		if _, err := Get(want); err != nil {
			t.Errorf("Get(%q): %v", want, err)
		}
	}
	for _, bad := range []string{"", "README", "nope", "../extras/zoomable-views", "zoomable-views.md"} {
		if _, err := Get(bad); err == nil {
			t.Errorf("Get(%q) succeeded", bad)
		}
	}
}
