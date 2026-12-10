package lang

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The conformance runner for testdata/upstream-spec/fixtures/1.0, a port of
// lang-core's conformance.test.ts (program and validation cases) and
// react-lang's conformance.interactions.test.tsx (interactions.json). The
// rules are in the fixtures' README.md.

const fixturesDir = "../../testdata/upstream-spec/fixtures/1.0"

func loadFixtureLibrary(t testing.TB) *Library {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixturesDir, "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	lib, err := LoadLibrarySpec(data)
	if err != nil {
		t.Fatal(err)
	}
	// library.json declares @Upper(text) without an implementation; the runner supplies it.
	if err := lib.RegisterFunction("Upper", func(args *Object) (Value, error) {
		v := args.Value("text")
		if v == nil {
			return "", nil
		}
		return strings.ToUpper(ToString(v)), nil
	}); err != nil {
		t.Fatal(err)
	}
	return lib
}

func subdirs(t testing.TB, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func readCase(t testing.TB, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(b)
	}
	return files
}

func mustJSON(t testing.TB, s string) Value {
	t.Helper()
	v, err := ParseJSON([]byte(s))
	if err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	return v
}

// The summarizer below follows the README section "How the tree is summarized".

type summarizer struct {
	lib *Library
	ev  func(*Node) Value
}

func (s summarizer) action(st ActionStep) Value {
	switch st.Type {
	case StepContinueConversation:
		args := []Value{st.Message}
		if st.HasContext && st.Context != nil {
			args = append(args, st.Context)
		}
		return ObjectOf("action", "ToAssistant", "args", args)
	case StepOpenURL:
		return ObjectOf("action", "OpenUrl", "args", []Value{st.URL})
	case StepSet:
		var v Value
		if st.ValueAST != nil {
			v = s.ev(st.ValueAST)
		}
		return ObjectOf("action", "Set", "args", []Value{st.Target, v})
	case StepReset:
		ts := []Value{}
		for _, x := range st.Targets {
			ts = append(ts, x)
		}
		return ObjectOf("action", "Reset", "args", ts)
	case StepRun:
		return ObjectOf("action", "Run", "args", []Value{st.StatementID})
	}
	params := st.Params
	if params == nil {
		params = NewObject()
	}
	var keys []string
	if def, ok := s.lib.actions[st.Name]; ok {
		props, _ := def.params.Value("properties").(*Object)
		if props != nil {
			keys = props.Keys()
		}
	} else {
		keys = params.Keys()
	}
	args := []Value{}
	for _, k := range keys {
		args = append(args, s.summarize(params.Value(k)))
	}
	return ObjectOf("action", st.Name, "args", args)
}

func (s summarizer) summarize(v Value) Value {
	switch x := v.(type) {
	case []Value:
		out := make([]Value, len(x))
		for i, e := range x {
			out[i] = s.summarize(e)
		}
		return out
	case *Element:
		props := NewObject()
		for _, k := range x.Props.Keys() {
			if sv := s.summarize(x.Props.Value(k)); sv != nil {
				props.Set(k, sv)
			}
		}
		return ObjectOf("type", x.Type, "props", props)
	case *ActionPlan:
		acts := []Value{}
		for _, st := range x.Steps {
			acts = append(acts, s.action(st))
		}
		return ObjectOf("actions", acts)
	case *Binding:
		return ObjectOf("$binding", x.Target)
	case *Object:
		out := NewObject()
		for _, k := range x.Keys() {
			out.Set(k, s.summarize(x.Value(k)))
		}
		return out
	}
	return v
}

type caseResult struct {
	tree         *Element
	root         Value
	errors       []Value
	errorObjects []Value
	unresolved   []string
	orphans      []string
	incomplete   bool
	state        Value
}

// evaluateResult evaluates the tree at stream end: no query has returned, so
// a query reads its defaults and a mutation is idle.
func evaluateResult(p *Program, lib *Library) caseResult {
	var ctx *evalContext
	ctx = &evalContext{
		lib: lib,
		getState: func(name string) Value {
			return p.StateDeclarations.Value(name)
		},
		resolveRef: func(name string) Value {
			for _, q := range p.Queries {
				if q.StatementID == name {
					if q.DefaultsAST != nil {
						return evaluate(q.DefaultsAST, ctx)
					}
					return nil
				}
			}
			for _, m := range p.Mutations {
				if m.StatementID == name {
					return ObjectOf("status", "idle", "data", nil, "error", nil)
				}
			}
			return nil
		},
	}
	te := &treeEval{ctx: ctx}
	tree := te.evaluateRoot(p)
	sm := summarizer{lib: lib, ev: func(n *Node) Value { return evaluate(n, ctx) }}
	r := caseResult{
		tree:       tree,
		unresolved: p.Meta.Unresolved,
		orphans:    p.Meta.Orphaned,
		incomplete: p.Meta.Incomplete,
		state:      p.StateDeclarations,
	}
	if tree != nil {
		r.root = sm.summarize(tree)
	}
	all := append(p.Errors(), te.errors...)
	for _, e := range all {
		b, _ := json.Marshal(e)
		o, _ := ParseJSON(b)
		r.errorObjects = append(r.errorObjects, o)
		var sid Value
		if e.StatementID != "" {
			sid = e.StatementID
		}
		r.errors = append(r.errors, ObjectOf("code", e.Code, "statementId", sid))
	}
	return r
}

// claims: each expected entry claims an actual entry that agrees on the keys
// it lists; entries listing more keys go first.
func claims(expected []Value, actual []Value) bool {
	pool := append([]Value{}, actual...)
	exp := append([]Value{}, expected...)
	sort.SliceStable(exp, func(i, j int) bool { return exp[i].(*Object).Len() > exp[j].(*Object).Len() })
	for _, e := range exp {
		eo := e.(*Object)
		found := -1
		for i, a := range pool {
			ao := a.(*Object)
			ok := true
			for _, k := range eo.Keys() {
				if !DeepEqual(eo.Value(k), ao.Value(k)) {
					ok = false
					break
				}
			}
			if ok {
				found = i
				break
			}
		}
		if found < 0 {
			return false
		}
		pool = append(pool[:found], pool[found+1:]...)
	}
	return true
}

func asSet(v Value) []string {
	set := map[string]bool{}
	switch x := v.(type) {
	case []Value:
		for _, e := range x {
			set[ToString(e)] = true
		}
	case []string:
		for _, e := range x {
			set[e] = true
		}
	}
	out := []string{}
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func strsToValues(xs []string) []Value {
	out := []Value{}
	for _, x := range xs {
		out = append(out, x)
	}
	return out
}

func checkCase(id string, expected *Object, p *Program, lib *Library, statements []string) []string {
	r := evaluateResult(p, lib)
	var diffs []string
	diff := func(k string, want, got Value) {
		diffs = append(diffs, k+": expected "+JSONString(want)+", got "+JSONString(got))
	}
	if want := expected.Value("root"); !DeepEqual(want, r.root) {
		diff("root", want, r.root)
	}
	wantErrs, _ := expected.Value("errors").([]Value)
	if len(wantErrs) != len(r.errors) || !claims(wantErrs, r.errors) {
		diff("errors", wantErrs, r.errors)
	}
	if want := expected.Value("unresolved"); strings.Join(asSet(want), ",") != strings.Join(asSet(r.unresolved), ",") {
		diff("unresolved", want, strsToValues(r.unresolved))
	}
	if want := expected.Value("orphans"); strings.Join(asSet(want), ",") != strings.Join(asSet(r.orphans), ",") {
		diff("orphans", want, strsToValues(r.orphans))
	}
	if want := expected.Value("incomplete"); !DeepEqual(want, r.incomplete) {
		diff("incomplete", want, r.incomplete)
	}
	if want, ok := expected.Get("state"); ok && !DeepEqual(want, r.state) {
		diff("state", want, r.state)
	}
	if want, ok := expected.Get("statements"); ok && !DeepEqual(want, strsToValues(statements)) {
		diff("statements", want, strsToValues(statements))
	}
	if want, ok := expected.Get("errorObjects"); ok && !claims(want.([]Value), r.errorObjects) {
		diff("errorObjects", want, r.errorObjects)
	}
	if strings.Contains(id, "-roundtrip-") && r.tree != nil {
		text := Serialize(r.tree, lib)
		again := evaluateResult(Parse(text, lib), lib).root
		if !DeepEqual(again, expected.Value("root")) {
			diffs = append(diffs, "roundtrip: "+JSONString(text)+" parses to "+JSONString(again))
		}
	}
	return diffs
}

var statementLine = regexp.MustCompile(`^(\$?\w+)\s*=`)

// mergedStatements reads statement names from merged text: /^(\$?\w+)\s*=(?!=)/.
func mergedStatements(text string) []string {
	out := []string{}
	for _, l := range strings.Split(text, "\n") {
		m := statementLine.FindStringSubmatchIndex(l)
		if m == nil || (m[1] < len(l) && l[m[1]] == '=') {
			continue
		}
		out = append(out, l[m[2]:m[3]])
	}
	return out
}

func runProgram(t *testing.T, id string, files map[string]string, lib *Library) []string {
	expected := mustJSON(t, files["expected.json"]).(*Object)
	if chunksJSON, ok := files["chunks.json"]; ok {
		var chunks []string
		if err := json.Unmarshal([]byte(chunksJSON), &chunks); err != nil {
			t.Fatal(err)
		}
		sp := NewStreamParser(lib)
		for _, c := range chunks {
			sp.Push(c)
		}
		var diffs []string
		for _, d := range checkCase(id, expected, sp.End(), lib, nil) {
			diffs = append(diffs, "streamed "+d)
		}
		for _, d := range checkCase(id, expected, Parse(strings.Join(chunks, ""), lib), lib, nil) {
			diffs = append(diffs, "batch "+d)
		}
		return diffs
	}
	patch, ok := files["patch.oui"]
	if !ok {
		return checkCase(id, expected, Parse(files["input.oui"], lib), lib, nil)
	}
	merged := MergeEdit(files["input.oui"], patch)
	return checkCase(id, expected, Parse(merged, lib), lib, mergedStatements(merged))
}

func runValidation(t *testing.T, files map[string]string) []string {
	doc := mustJSON(t, files["validation.json"]).(*Object)
	var diffs []string
	for i, c := range doc.Value("cases").([]Value) {
		co := c.(*Object)
		msg, ok := Validate(co.Value("value"), ParseStructuredRules(co.Value("rules")))
		if ok != co.Value("valid").(bool) {
			diffs = append(diffs, "case "+itoa(i)+" "+JSONString(co.Value("rules"))+" "+JSONString(co.Value("value"))+": got "+JSONString(msg))
		}
	}
	return diffs
}

func TestConformance(t *testing.T) {
	lib := loadFixtureLibrary(t)
	counts := map[string]int{}
	for _, area := range subdirs(t, fixturesDir) {
		for _, name := range subdirs(t, filepath.Join(fixturesDir, area)) {
			id := area + "/" + name
			dir := filepath.Join(fixturesDir, area, name)
			files := readCase(t, dir)
			t.Run(id, func(t *testing.T) {
				var diffs []string
				if _, ok := files["validation.json"]; ok {
					diffs = runValidation(t, files)
					counts["validation"]++
				} else {
					diffs = runProgram(t, id, files, lib)
					counts["program"]++
				}
				if _, ok := files["interactions.json"]; ok {
					diffs = append(diffs, runInteractions(t, files, lib)...)
					counts["interactions"]++
				}
				if len(diffs) > 0 {
					t.Errorf("%s\n  %s", id, strings.Join(diffs, "\n  "))
				}
			})
		}
	}
	t.Logf("cases: %d program, %d validation, %d with interactions", counts["program"], counts["validation"], counts["interactions"])
}
