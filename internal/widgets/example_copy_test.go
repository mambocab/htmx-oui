package widgets

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The skill ships its own copy of the Sparkline example so it works outside the repository.
// It must stay identical to examples/widgets, which the widget checks run against.
func TestSkillExampleMatchesRepoExample(t *testing.T) {
	for _, f := range []string{"Sparkline.js", "Sparkline.json"} {
		a, err := os.ReadFile(filepath.Join("..", "..", "examples", "widgets", "widgets", f))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join("..", "..", "skills", "htmx-oui", "example", "widgets", "widgets", f))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Errorf("skills/htmx-oui/example/widgets/widgets/%s differs from examples/widgets/widgets/%s", f, f)
		}
	}
}
