// Package icons renders lucide icons the way upstream's IconWrapper resolves them
// (react-ui components/_shared/icons): exact keys, kebab-case candidates for Pascal/camel input,
// word permutations of every key, progressively shorter prefixes, then a category fallback.
package icons

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/mambocab/htmx-oui/assets"
)

type data struct {
	Version  string               `json:"version"`
	SvgAttrs string               `json:"svgAttrs"`
	Icons    map[string][2]string `json:"icons"`
}

var (
	once     sync.Once
	d        data
	resolved map[string]string // permutation/exact key -> canonical key
)

func load() {
	once.Do(func() {
		b, err := assets.FS.ReadFile("upstream/lucide.json")
		if err != nil {
			panic(err)
		}
		if err := json.Unmarshal(b, &d); err != nil {
			panic(err)
		}
		// Permutation aliases first, then exact keys on top (an exact key always wins).
		resolved = map[string]string{}
		for key := range d.Icons {
			for _, p := range permutations(key) {
				if _, ok := resolved[p]; !ok {
					resolved[p] = key
				}
			}
		}
		// Go map iteration is random, so two keys whose permutations collide must resolve the way
		// upstream's insertion order does: Object.entries order of the catalog, last write wins.
		keys := sortedKeys(d.Icons)
		for _, key := range keys {
			for _, p := range permutations(key) {
				resolved[p] = key
			}
		}
		for _, key := range keys {
			resolved[key] = key
		}
	})
}

func sortedKeys(m map[string][2]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	// lucide's dynamicIconImports is generated in sorted key order.
	sort.Strings(out)
	return out
}

func permutations(key string) []string {
	var words []string
	for _, w := range strings.Split(strings.TrimSpace(key), "-") {
		if w != "" {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return []string{""}
	}
	if len(words) > 7 { // 8! = 40320 per key: upstream computes it, but no lucide key is that long
		return []string{strings.Join(words, "-")}
	}
	var out []string
	for _, p := range arrayPermutations(words) {
		out = append(out, strings.Join(p, "-"))
	}
	return out
}

// arrayPermutations mirrors upstream's getArrayPermutations, including its output order.
func arrayPermutations(arr []string) [][]string {
	if len(arr) == 0 {
		return [][]string{{}}
	}
	first, rest := arr[0], arr[1:]
	var all [][]string
	for _, perm := range arrayPermutations(rest) {
		for i := 0; i <= len(perm); i++ {
			p := make([]string, 0, len(perm)+1)
			p = append(p, perm[:i]...)
			p = append(p, first)
			p = append(p, perm[i:]...)
			all = append(all, p)
		}
	}
	return all
}

var (
	reSpaceUnderscore = regexp.MustCompile(`[\s_]+`)
	reAcronym         = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
	reCamel           = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	reLetterDigit     = regexp.MustCompile(`([A-Za-z])(\d)`)
	reDimension       = regexp.MustCompile(`(\d)x-(\d)`)
)

// KebabCandidates mirrors toKebabIconCandidates.
func KebabCandidates(name string) []string {
	base := strings.TrimSpace(name)
	base = reSpaceUnderscore.ReplaceAllString(base, "-")
	base = replaceGroups(reAcronym, base, "$1-$2")
	base = replaceGroups(reCamel, base, "$1-$2")
	base = replaceGroups(reLetterDigit, base, "$1-$2")
	base = strings.ToLower(base)
	// (\d)(?=\d) -> "$1-"
	var ds strings.Builder
	for i := 0; i < len(base); i++ {
		ds.WriteByte(base[i])
		if isDigit(base[i]) && i+1 < len(base) && isDigit(base[i+1]) {
			ds.WriteByte('-')
		}
	}
	compact := reDimension.ReplaceAllString(base, "${1}x$2")
	split := reDimension.ReplaceAllString(base, "$1-x-$2")
	var out []string
	seen := map[string]bool{}
	for _, c := range []string{base, ds.String(), compact, split} {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// replaceGroups is JS s.replace(re, repl) for a global re and a repl made of $1 and $2. Braces
// keep Go from reading "$1x" as a group named "1x".
func replaceGroups(re *regexp.Regexp, s, repl string) string {
	return re.ReplaceAllString(s, strings.ReplaceAll(strings.ReplaceAll(repl, "$1", "${1}"), "$2", "${2}"))
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// Resolve mirrors getIconImport: the canonical icon key for a requested name, or "".
func Resolve(name string) string {
	load()
	cands := KebabCandidates(name)
	for _, c := range append([]string{name}, cands...) {
		if k, ok := resolved[c]; ok {
			return k
		}
	}
	first := name
	if len(cands) > 0 {
		first = cands[0]
	}
	parts := strings.Split(first, "-")
	variations := []string{parts[0]}
	last := parts[0]
	for _, p := range parts[1:] {
		last = last + "-" + p
		variations = append(variations, last)
	}
	for i := len(variations) - 1; i >= 0; i-- {
		if k, ok := resolved[variations[i]]; ok {
			return k
		}
	}
	return ""
}

var categoryFallbacks = map[string]string{
	"accessibility": "accessibility", "account": "user", "animals": "cat", "arrows": "arrow-right",
	"brands": "box", "buildings": "building", "charts": "chart-line", "communication": "message-square",
	"connectivity": "wifi", "cursors": "mouse-pointer", "design": "palette", "development": "code",
	"devices": "smartphone", "emoji": "smile", "files": "file", "finance": "dollar-sign",
	"food-beverage": "cooking-pot", "gaming": "gamepad", "home": "house", "layout": "layout",
	"mail": "mail", "math": "calculator", "medical": "heart-pulse", "multimedia": "music",
	"nature": "tree-pine", "navigation": "map-pin", "notifications": "bell", "people": "users",
	"photography": "camera", "science": "microscope", "seasons": "sun", "security": "shield",
	"shapes": "circle", "shopping": "shopping-cart", "social": "share-2", "sports": "trophy",
	"sustainability": "leaf", "text": "type", "time": "clock", "tools": "wrench",
	"transportation": "car", "travel": "plane", "weather": "cloud",
}

// FallbackName mirrors getFallbackIconName.
func FallbackName(category string) string {
	if n, ok := categoryFallbacks[strings.ToLower(strings.TrimSpace(category))]; ok {
		return n
	}
	return "circle-dot"
}

// ResolveWithFallback mirrors IconWrapper: the name, else the category fallback ("" if neither
// resolves, which renders nothing).
func ResolveWithFallback(name, category string) string {
	if k := Resolve(name); k != "" {
		return k
	}
	return Resolve(FallbackName(category))
}

// SVG renders a lucide-react icon with the given size and extra class names (lucide-react
// merges className after its own classes).
func SVG(key string, size float64, extraClass string) string {
	load()
	ic, ok := d.Icons[key]
	if !ok {
		return ""
	}
	cls := ic[0]
	if extraClass != "" {
		cls += " " + extraClass
	}
	s := strconv.FormatFloat(size, 'f', -1, 64)
	attrs := strings.NewReplacer("{size}", s, "{class}", escapeAttr(cls)).Replace(d.SvgAttrs)
	return "<svg " + attrs + ">" + ic[1] + "</svg>"
}

func escapeAttr(s string) string {
	return strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;").Replace(s)
}
