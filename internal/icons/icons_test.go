package icons

import (
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	cases := map[string]string{
		"copy":           "copy",
		"Copy":           "copy",
		"circle-check":   "circle-check",
		"CircleCheck":    "circle-check",
		"check-circle":   "check-circle", // a real lucide alias key
		"arrow-up-down":  "arrow-up-down",
		"user-circle-xx": "user-circle",
		"not-an-icon-xx": "",
	}
	for in, want := range cases {
		if got := Resolve(in); got != want {
			t.Errorf("Resolve(%q) = %q, want %q", in, got, want)
		}
	}
	if got := ResolveWithFallback("nope-nope", "finance"); got != "dollar-sign" {
		t.Errorf("fallback = %q", got)
	}
	if got := ResolveWithFallback("nope-nope", ""); got != "circle-dot" {
		t.Errorf("default fallback = %q", got)
	}
	svg := SVG("copy", 14, "")
	if !strings.HasPrefix(svg, `<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14"`) || !strings.Contains(svg, `class="lucide lucide-copy"`) {
		t.Errorf("svg = %s", svg)
	}
}
