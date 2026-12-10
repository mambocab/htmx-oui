// Package theme reads the theme and mode the host chooses for its pages, as an upstream app
// passes them to ThemeProvider and useThemeModePreference (docs/adr/0012-theme-and-mode.md).
package theme

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/mambocab/htmx-oui/assets"
)

// Modes a host can choose: a pinned mode, or "system" to follow the browser's
// prefers-color-scheme (useThemeModePreference's choices).
const (
	Light  = "light"
	Dark   = "dark"
	System = "system"
)

// ValidMode reports whether m is a mode a page can be rendered in ("light" or "dark").
func ValidMode(m string) bool { return m == Light || m == Dark }

// Theme is a ThemeProvider configuration: the token overrides for each mode, merged onto
// upstream's defaults. Dark is darkTheme, or lightTheme's overrides when the file has none,
// as ThemeProvider resolves them. The zero value is upstream's default theme.
type Theme struct {
	// Mode is the file's "mode" ("" when it has none).
	Mode  string
	Light map[string]any
	Dark  map[string]any
}

type defaults struct {
	Light            map[string]any `json:"light"`
	Dark             map[string]any `json:"dark"`
	ChartPaletteKeys []string       `json:"chartPaletteKeys"`
}

var (
	defOnce sync.Once
	def     defaults
	known   map[string]bool
)

func loadDefaults() {
	defOnce.Do(func() {
		b, err := assets.FS.ReadFile("upstream/theme.json")
		if err == nil {
			err = json.Unmarshal(b, &def)
		}
		if err != nil {
			panic("theme: assets/upstream/theme.json: " + fmt.Sprint(err))
		}
		known = map[string]bool{}
		for k := range def.Light {
			known[k] = true
		}
		for _, k := range def.ChartPaletteKeys {
			known[k] = true
		}
	})
}

// Default returns upstream's default theme for mode (defaultLightTheme or defaultDarkTheme).
func Default(mode string) map[string]any {
	loadDefaults()
	if mode == Dark {
		return def.Dark
	}
	return def.Light
}

// Load reads a theme file: the JSON of ThemeProvider's props. Warnings are what upstream's
// development build warns about (unknown keys, values that aren't strings); the values are
// used all the same, as upstream uses them.
func Load(path string) (*Theme, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	t, warn, err := Parse(b)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, w := range warn {
		warn[i] = path + ": " + w
	}
	return t, warn, nil
}

// Parse reads a theme file's content (see Load).
func Parse(b []byte) (*Theme, []string, error) {
	loadDefaults()
	var raw map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&raw); err != nil {
		return nil, nil, fmt.Errorf("not a JSON object of ThemeProvider props: %v", err)
	}
	if raw == nil {
		return nil, nil, fmt.Errorf("not a JSON object of ThemeProvider props")
	}
	t := &Theme{}
	var warn []string
	tokens := func(prop string) (map[string]any, error) {
		m := map[string]any{}
		r, ok := raw[prop]
		if !ok {
			return nil, nil
		}
		if err := json.Unmarshal(r, &m); err != nil || m == nil {
			return nil, fmt.Errorf("%s must be an object of theme tokens", prop)
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := m[k]
			if !tokenName.MatchString(k) {
				return nil, fmt.Errorf("%s: %q is not a theme key (letters and digits)", prop, k)
			}
			if !known[k] {
				warn = append(warn, fmt.Sprintf("%s has the unknown key %q%s", prop, k, suggest(k)))
			}
			switch x := v.(type) {
			case string:
				if strings.ContainsAny(x, "<{};") {
					return nil, fmt.Errorf("%s.%s: a value may not contain <, {, } or ;", prop, k)
				}
			case []any:
				for _, e := range x {
					if s, ok := e.(string); !ok || strings.ContainsAny(s, "<{};") {
						return nil, fmt.Errorf("%s.%s: a palette is a list of colors (strings without <, {, } or ;)", prop, k)
					}
				}
			case nil:
				delete(m, k) // undefined in JS: the default stays
			default:
				warn = append(warn, fmt.Sprintf("%s key %q has a non-string value; all theme values should be strings", prop, k))
			}
		}
		return m, nil
	}
	for k := range raw {
		switch k {
		case "lightTheme", "darkTheme", "theme", "mode", "cssSelector":
		default:
			return nil, nil, fmt.Errorf("unknown property %q (ThemeProvider takes mode, lightTheme, darkTheme, theme and cssSelector)", k)
		}
	}
	if r, ok := raw["mode"]; ok {
		if err := json.Unmarshal(r, &t.Mode); err != nil || !ValidMode(t.Mode) {
			return nil, nil, fmt.Errorf(`mode must be "light" or "dark"`)
		}
	}
	if r, ok := raw["cssSelector"]; ok {
		var sel string
		if err := json.Unmarshal(r, &sel); err != nil || (sel != "body" && sel != "") {
			return nil, nil, fmt.Errorf(`cssSelector can only be "body": a page has one theme scope`)
		}
	}
	light, err := tokens("lightTheme")
	if err != nil {
		return nil, nil, err
	}
	old, err := tokens("theme")
	if err != nil {
		return nil, nil, err
	}
	if old != nil {
		if light != nil {
			warn = append(warn, `both "theme" and "lightTheme" are given; "lightTheme" is used ("theme" is deprecated)`)
		} else {
			warn = append(warn, `"theme" is deprecated; use "lightTheme"`)
			light = old
		}
	}
	dark, err := tokens("darkTheme")
	if err != nil {
		return nil, nil, err
	}
	if dark == nil {
		dark = light
	}
	t.Light, t.Dark = light, dark
	return t, warn, nil
}

// suggest returns ` (did you mean "x"?)` for the known key nearest k, as createTheme does.
func suggest(k string) string {
	best, dist := "", 4
	for c := range known {
		if d := levenshtein(k, c); d < dist || (d == dist && c < best) {
			best, dist = c, d
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(" (did you mean %q?)", best)
}

func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1]
			} else {
				cur[j] = 1 + min(prev[j], cur[j-1], prev[j-1])
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

var tokenName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

var camelA = regexp.MustCompile(`([a-z])([A-Z])`)
var camelB = regexp.MustCompile(`([A-Z])([A-Z])`)
var camelC = regexp.MustCompile(`([a-z])(\d)`)

// cssVar is upstream's camelToKebab with the --openui- prefix.
func cssVar(k string) string {
	k = camelA.ReplaceAllString(k, "$1-$2")
	k = camelB.ReplaceAllString(k, "$1-$2")
	k = camelC.ReplaceAllString(k, "$1-$2")
	return "--openui-" + strings.ToLower(k)
}

func decls(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if _, ok := v.(string); ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(cssVar(k) + ": " + m[k].(string) + "; ")
	}
	return b.String()
}

// CSS is the style rule for the page's token overrides in mode ("light", "dark" or "system";
// "system" switches with prefers-color-scheme). "" when there is nothing to override.
func (t *Theme) CSS(mode string) string {
	if t == nil {
		return ""
	}
	light, dark := decls(t.Light), decls(t.Dark)
	var b strings.Builder
	switch mode {
	case Dark:
		if dark != "" {
			b.WriteString("body { " + dark + "}")
		}
	case Light:
		if light != "" {
			b.WriteString("body { " + light + "}")
		}
	default:
		// Each mode's overrides only in that mode: a token lightTheme sets and darkTheme
		// doesn't keeps its dark default in dark mode. The two queries split as
		// useSystemThemeMode does: dark when "(prefers-color-scheme: dark)" matches.
		if light != "" {
			b.WriteString("@media not all and (prefers-color-scheme: dark) { body { " + light + "} }")
		}
		if dark != "" {
			b.WriteString("@media (prefers-color-scheme: dark) { body { " + dark + "} }")
		}
	}
	return b.String()
}

// JSON is what the charts read for useTheme().theme: the overrides of each mode, as
// {"light": {...}, "dark": {...}}. "" when there are none.
func (t *Theme) JSON() string {
	if t == nil || (len(t.Light) == 0 && len(t.Dark) == 0) {
		return ""
	}
	b, _ := json.Marshal(map[string]any{"light": nonNil(t.Light), "dark": nonNil(t.Dark)})
	// Inside a <script type="application/json"> element: "</" and "<!--" must not appear.
	return strings.NewReplacer("<", `<`).Replace(string(b))
}

func nonNil(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// HeadHTML is what a page's <head> carries for t in mode: the token style and the charts'
// theme data. Empty for the default theme.
func (t *Theme) HeadHTML(mode string) string {
	var b strings.Builder
	if css := t.CSS(mode); css != "" {
		b.WriteString(`<style data-oui-theme="">` + css + "</style>\n")
	}
	if j := t.JSON(); j != "" {
		b.WriteString(`<script type="application/json" id="oui-theme">` + j + "</script>\n")
	}
	return b.String()
}
