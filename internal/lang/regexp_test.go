package lang

import (
	"fmt"
	"regexp"
	"testing"
)

//go:generate node testdata/gen-regexp-cases.mjs --seed 1 --count 300

// needsBacktracking finds the JavaScript features RE2 lacks: lookaround and
// backreferences. compileJSRegexp refuses a pattern that uses them with
// errUnsupportedRegexp, and the pattern rule then lets every value pass where
// upstream checks the value (a known deviation).
var needsBacktracking = regexp.MustCompile(`\(\?<?[=!]|\\[1-9k]`)

// TestPatternRuleMatchesUpstream runs the pattern rule over the table that
// testdata/gen-regexp-cases.mjs built from upstream's validator.
func TestPatternRuleMatchesUpstream(t *testing.T) {
	unsupported := 0
	for _, c := range regexpCases {
		_, err := compileJSRegexp(c.pattern)
		switch {
		case err == errUnsupportedRegexp:
			unsupported++
			if !needsBacktracking.MatchString(c.pattern) {
				t.Errorf("pattern %q (%s): ours refuses it as unsupported, but it uses no lookaround or backreference", c.pattern, c.why)
			}
		case c.invalid && err == nil:
			t.Errorf("pattern %q (%s): upstream's RegExp rejects it, ours compiles", c.pattern, c.why)
		case !c.invalid && err != nil:
			t.Errorf("pattern %q (%s): ours fails to compile (%v), upstream's RegExp accepts it", c.pattern, c.why, err)
		}
		rejects := map[string]bool{}
		for _, v := range c.rejects {
			rejects[v] = true
		}
		for _, v := range regexpValues {
			got := builtInValidators["pattern"](v, c.pattern)
			want := ""
			if rejects[v] && err != errUnsupportedRegexp {
				want = "Invalid format"
			}
			if got != want {
				re, err := translateJSRegexp(c.pattern)
				t.Errorf("pattern %q (%s), value %q: got %q, upstream %q (ours: RE2 %q, error %v)",
					c.pattern, c.why, v, got, want, re, err)
			}
		}
	}
	t.Logf("%d patterns, %d values; %d patterns use lookaround or backreferences, which pass every value", len(regexpCases), len(regexpValues), unsupported)
}

func ExampleValidate_pattern() {
	rules := ParseStructuredRules(ObjectOf("pattern", `^[\p{L} ]+$`))
	fmt.Println(Validate("José Díaz", rules))
	fmt.Println(Validate("p{L}", rules))
	// Output:
	// Invalid format false
	//  true
}
