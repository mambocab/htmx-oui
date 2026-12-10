package lang

import (
	"encoding/json"
	"testing"
)

//go:generate node testdata/gen-eval-cases.mjs

// evalJSON evaluates src with no tools and returns {root, errors} as JSON,
// in the shape of lang-diff's eval mode (runtime errors only, empty fields
// absent).
func evalJSON(t *testing.T, lib *Library, src string) string {
	t.Helper()
	rt := NewRuntime(lib, nil)
	defer rt.Close()
	rt.SetSource(src, false)
	r := rt.Evaluate()
	out := NewObject()
	if r.Root != nil {
		out.Set("root", r.Root)
	} else {
		out.Set("root", nil)
	}
	errs := []Value{}
	for _, e := range r.Errors {
		if e.Source != SourceRuntime {
			continue
		}
		o := ObjectOf("code", e.Code, "message", e.Message)
		for _, f := range [][2]string{{"statementId", e.StatementID}, {"component", e.Component}, {"path", e.Path}} {
			if f[1] != "" {
				o.Set(f[0], f[1])
			}
		}
		errs = append(errs, o)
	}
	out.Set("errors", errs)
	return string(AppendJSON(nil, out))
}

// canonEval normalizes an evaluation as lang-diff does: keys sorted, and
// hasDynamicProps and AST componentIds dropped.
func canonEval(t *testing.T, s string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad JSON %s: %v", s, err)
	}
	var norm func(any) any
	norm = func(x any) any {
		switch x := x.(type) {
		case []any:
			for i := range x {
				x[i] = norm(x[i])
			}
		case map[string]any:
			_, ast := x["k"]
			for k, e := range x {
				if k == "hasDynamicProps" || k == "componentId" && ast {
					delete(x, k)
					continue
				}
				x[k] = norm(e)
			}
		}
		return x
	}
	out, _ := json.Marshal(norm(v))
	return string(out)
}

// knownEvalDeviations are cases that differ from upstream on purpose or for
// now, with the reason.
var knownEvalDeviations = map[string]string{
	"@Round(1.55, 1.5)": "a non-integer number of decimals uses Go's math.Pow, which can differ from V8's Math.pow in the last place",
}

// TestEvalMatchesUpstream evaluates the programs of eval_cases_test.go (the
// builtins and @Each) and compares the trees with upstream's.
func TestEvalMatchesUpstream(t *testing.T) {
	lib := loadDefaultLibrary(t)
	for _, c := range evalCases {
		got, want := canonEval(t, evalJSON(t, lib, c.src)), canonEval(t, c.want)
		if why, ok := knownEvalDeviations[c.name]; ok {
			if got == want {
				t.Errorf("%s now matches upstream: remove it from knownEvalDeviations", c.name)
			} else {
				t.Logf("%s: known deviation: %s", c.name, why)
			}
			continue
		}
		if got != want {
			t.Errorf("%s: evaluation differs from upstream\nprogram:\n%s\nupstream: %s\nours:     %s", c.name, c.src, want, got)
		}
	}
}
