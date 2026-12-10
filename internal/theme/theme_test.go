package theme

import (
	"strings"
	"testing"

	"github.com/mambocab/htmx-oui/assets"
)

func TestParseResolvesAsThemeProvider(t *testing.T) {
	// Without darkTheme, lightTheme's overrides apply to both modes.
	th, warn, err := Parse([]byte(`{"lightTheme": {"interactiveAccentDefault": "red", "barChartPalette": ["#111", "#222"]}}`))
	if err != nil || len(warn) != 0 {
		t.Fatalf("err %v, warnings %v", err, warn)
	}
	if th.Dark["interactiveAccentDefault"] != "red" || th.Light["interactiveAccentDefault"] != "red" {
		t.Fatalf("light %v, dark %v", th.Light, th.Dark)
	}
	if got := th.CSS(Dark); got != "body { --openui-interactive-accent-default: red; }" {
		t.Fatalf("CSS(dark) = %q", got)
	}
	if !strings.Contains(th.JSON(), `"barChartPalette":["#111","#222"]`) {
		t.Fatalf("JSON() = %s", th.JSON())
	}

	// darkTheme replaces lightTheme's overrides in dark mode; system switches with the media query.
	th, _, err = Parse([]byte(`{"lightTheme": {"background": "white"}, "darkTheme": {"background": "black"}, "mode": "dark"}`))
	if err != nil {
		t.Fatal(err)
	}
	if th.Mode != Dark {
		t.Fatalf("mode %q", th.Mode)
	}
	want := "@media not all and (prefers-color-scheme: dark) { body { --openui-background: white; } }@media (prefers-color-scheme: dark) { body { --openui-background: black; } }"
	if got := th.CSS(System); got != want {
		t.Fatalf("CSS(system) = %q, want %q", got, want)
	}
}

func TestParseDeprecatedTheme(t *testing.T) {
	th, warn, err := Parse([]byte(`{"theme": {"background": "a"}}`))
	if err != nil || th.Light["background"] != "a" || len(warn) != 1 {
		t.Fatalf("theme alias: %v %v %v", th, warn, err)
	}
	th, warn, err = Parse([]byte(`{"theme": {"background": "a"}, "lightTheme": {"background": "b"}}`))
	if err != nil || th.Light["background"] != "b" || len(warn) != 1 {
		t.Fatalf("lightTheme wins: %v %v %v", th, warn, err)
	}
}

func TestParseWarnsLikeUpstream(t *testing.T) {
	th, warn, err := Parse([]byte(`{"lightTheme": {"interactiveAccentDefualt": "red", "radiusM": 4}}`))
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(warn, "\n")
	if !strings.Contains(joined, `unknown key "interactiveAccentDefualt" (did you mean "interactiveAccentDefault"?)`) ||
		!strings.Contains(joined, `"radiusM" has a non-string value`) {
		t.Fatalf("warnings: %s", joined)
	}
	// Unknown keys are written anyway (themeToCssVars does); non-strings are left out of the CSS.
	if got := th.CSS(Light); got != "body { --openui-interactive-accent-defualt: red; }" {
		t.Fatalf("CSS = %q", got)
	}
}

func TestParseRefuses(t *testing.T) {
	for _, src := range []string{
		`[]`,
		`{"lightTheme": "red"}`,
		`{"colors": {}}`,
		`{"mode": "system"}`,
		`{"cssSelector": ".scope"}`,
		`{"lightTheme": {"background": "red; } body { color: x"}}`,
		`{"lightTheme": {"background": "</style><script>"}}`,
		`{"lightTheme": {"barChartPalette": ["#111", 2]}}`,
		`{"lightTheme": {"x:y}</style>": "red"}}`,
	} {
		if _, _, err := Parse([]byte(src)); err == nil {
			t.Errorf("Parse(%s) accepted it", src)
		}
	}
}

func TestCSSVarNames(t *testing.T) {
	// upstream camelToKebab
	for k, want := range map[string]string{
		"textBodyXs":               "--openui-text-body-xs",
		"space2xs":                 "--openui-space-2xs",
		"spaceSM":                  "--openui-space-s-m",
		"shadow2xl":                "--openui-shadow-2xl",
		"textNeutralPrimary":       "--openui-text-neutral-primary",
		"fontVariationRegular":     "--openui-font-variation-regular",
		"interactiveAccentDefault": "--openui-interactive-accent-default",
	} {
		if got := cssVar(k); got != want {
			t.Errorf("cssVar(%s) = %s, want %s", k, got, want)
		}
	}
}

func TestDefaultsCoverUpstreamKeys(t *testing.T) {
	if Default(Light)["background"] == nil || Default(Dark)["background"] == Default(Light)["background"] {
		t.Fatal("assets/upstream/theme.json lacks the default themes")
	}
	// Every default token's CSS variable is one openui.css defines (cssVar names them as
	// upstream does).
	css, err := assets.FS.ReadFile("upstream/openui.css")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range Default(Light) {
		if _, ok := v.(string); ok && !strings.Contains(string(css), cssVar(k)+":") {
			t.Errorf("openui.css has no %s (key %s)", cssVar(k), k)
		}
	}
}

func TestNilTheme(t *testing.T) {
	var th *Theme
	if th.HeadHTML(System) != "" {
		t.Fatal("nil theme writes head HTML")
	}
}
