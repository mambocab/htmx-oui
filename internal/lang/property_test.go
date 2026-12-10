package lang

import (
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Property tests for the streaming parser and MergeEdit. Programs come from a seeded generator
// plus the repository's .oui files. Run more with:
//
//	go test ./internal/lang -run Property -args -seed=N -programs=2000
//
// The comparison with upstream (the same properties, with upstream's parser and
// mergeStatements as the oracle) is reference/scripts/lang-diff.

var (
	propSeed     = flag.Int64("seed", 1, "seed for the generated programs in the property tests (0: time-based)")
	propPrograms = flag.Int("programs", 300, "number of generated programs in each property test")
)

// flagGiven reports whether the test flag name was set on the command line.
func flagGiven(name string) bool {
	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == name })
	return given
}

func propertySeed(t *testing.T) int64 {
	seed := *propSeed
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	t.Logf("seed %d (rerun: go test ./internal/lang -run '%s' -args -seed=%d)", seed, t.Name(), seed)
	return seed
}

func loadDefaultLibrary(t testing.TB) *Library {
	t.Helper()
	data, err := os.ReadFile("../../assets/upstream/library-default.json")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := LoadLibrarySpec(data)
	if err != nil {
		t.Fatal(err)
	}
	lib.SetFormComponent("Form", "name")
	return lib
}

// repoPrograms returns the .oui programs in testdata/fidelity and examples, by path.
func repoPrograms(t testing.TB) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range []string{"../../testdata/fidelity", "../../examples"} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".oui") {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[path] = string(b)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(out) == 0 {
		t.Fatal("no .oui programs found under testdata/fidelity or examples")
	}
	return out
}

func sortedProgramPaths(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// progGen writes random programs whose statements are complete and have distinct names.
type progGen struct {
	r     *rand.Rand
	names []string // value statement names, in order
	state []string // $names
}

var genComponents = []string{"Stack", "Card", "TextContent", "Button", "Buttons", "Callout", "Table", "Col",
	"Tabs", "TabItem", "Form", "FormControl", "Input", "Select", "SelectItem", "BarChart", "Series", "Nope"}

var genStrings = []string{`"a"`, `"hello world"`, `'single'`, `"q\"uote"`, `"back\\slash"`, `"é😀"`,
	`"has // slashes"`, `"has # hash"`, `"a ? b : c"`, `"paren ( [ {"`, `"line\nbreak"`, `""`, `"x = 1"`}

func (g *progGen) pick(xs []string) string { return xs[g.r.Intn(len(xs))] }

func (g *progGen) expr(depth int) string {
	r := g.r
	if depth <= 0 {
		switch r.Intn(6) {
		case 0:
			return fmt.Sprint(r.Intn(200) - 50)
		case 1:
			return g.pick([]string{"1.5", "0.25", "1e3", "-0", "3"})
		case 2:
			return g.pick([]string{"true", "false", "null"})
		case 3:
			if len(g.names) > 0 && r.Intn(2) == 0 {
				return g.pick(g.names)
			}
			if len(g.state) > 0 {
				return g.pick(g.state)
			}
			return "missing"
		default:
			return g.pick(genStrings)
		}
	}
	switch r.Intn(12) {
	case 0, 1, 2:
		n := r.Intn(4)
		args := make([]string, n)
		for i := range args {
			args[i] = g.expr(depth - 1)
		}
		return g.pick(genComponents) + "(" + strings.Join(args, ", ") + ")"
	case 3:
		n := r.Intn(4)
		items := make([]string, n)
		for i := range items {
			items[i] = g.expr(depth - 1)
		}
		if n > 0 && r.Intn(3) == 0 {
			return "[\n  " + strings.Join(items, ",\n  ") + "\n]"
		}
		trail := ""
		if n > 0 && r.Intn(5) == 0 {
			trail = ","
		}
		return "[" + strings.Join(items, ", ") + trail + "]"
	case 4:
		n := r.Intn(3)
		items := make([]string, n)
		for i := range items {
			key := g.pick([]string{"a", "b", `"c d"`, "rows", "value"})
			items[i] = key + ": " + g.expr(depth-1)
		}
		return "{" + strings.Join(items, ", ") + "}"
	case 5:
		op := g.pick([]string{"+", "-", "*", "/", "%", "==", "!=", "<", ">=", "&&", "||"})
		return g.expr(depth-1) + " " + op + " " + g.expr(depth-1)
	case 6:
		if r.Intn(3) == 0 {
			return g.expr(depth-1) + "\n  ? " + g.expr(depth-1) + "\n  : " + g.expr(depth-1)
		}
		return g.expr(depth-1) + " ? " + g.expr(depth-1) + " : " + g.expr(depth-1)
	case 7:
		return g.pick([]string{"!", "-"}) + g.expr(depth-1)
	case 8:
		return g.expr(depth-1) + g.pick([]string{".a", ".length", "[0]", "[1]"})
	case 9:
		fn := g.pick([]string{"@Count", "@Sum", "@First", "@Round", "@ToAssistant", "@OpenUrl"})
		return fn + "(" + g.expr(depth-1) + ")"
	case 10:
		return `@Each(` + g.expr(depth-1) + `, "it", ` + g.expr(depth-1) + `)`
	default:
		return "(" + g.expr(depth-1) + ")"
	}
}

func (g *progGen) program() string {
	r := g.r
	g.names, g.state = nil, nil
	n := 1 + r.Intn(7)
	// Pick names first so references can point forward as well as back.
	var names []string
	for i := 0; i < n; i++ {
		switch {
		case i == 0 && r.Intn(5) != 0:
			names = append(names, "root")
		case r.Intn(4) == 0:
			names = append(names, fmt.Sprintf("$s%d", i))
		default:
			names = append(names, fmt.Sprintf("v%d", i))
		}
	}
	for _, nm := range names {
		if strings.HasPrefix(nm, "$") {
			g.state = append(g.state, nm)
		} else {
			g.names = append(g.names, nm)
		}
	}
	var b strings.Builder
	for i, nm := range names {
		if r.Intn(8) == 0 {
			b.WriteString(g.pick([]string{"// a comment with \"quote\n", "# hash comment\n", "\n"}))
		}
		var rhs string
		switch {
		case strings.HasPrefix(nm, "$"):
			rhs = g.expr(0)
		case r.Intn(6) == 0:
			rhs = `Query("tool", {a: ` + g.expr(1) + `}, {rows: []})`
		default:
			rhs = g.expr(1 + r.Intn(3))
		}
		b.WriteString(nm)
		b.WriteString(g.pick([]string{" = ", "=", " =  "}))
		b.WriteString(rhs)
		if r.Intn(8) == 0 {
			b.WriteString(" // trailing")
		}
		if i < len(names)-1 || r.Intn(2) == 0 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// propPrograms returns the repository programs followed by count generated ones, with a name
// for each that says how to find it again. With -short and no -programs, every tenth
// repository program and 20 generated ones.
func propertyPrograms(t *testing.T, seed int64, count int) (names, srcs []string) {
	step := 1
	if testing.Short() && !flagGiven("programs") {
		step, count = 10, min(count, 20)
		t.Logf("-short: every %dth repository program and %d generated ones", step, count)
	}
	repo := repoPrograms(t)
	for i, k := range sortedProgramPaths(repo) {
		if i%step != 0 {
			continue
		}
		names = append(names, k)
		srcs = append(srcs, repo[k])
	}
	g := &progGen{r: rand.New(rand.NewSource(seed))}
	for i := 0; i < count; i++ {
		names = append(names, fmt.Sprintf("generated program %d (seed %d)", i, seed))
		srcs = append(srcs, g.program())
	}
	return names, srcs
}

// programJSON is everything a parse result exposes, as JSON, for comparing two results.
func programJSON(p *Program) string {
	o := ObjectOf()
	if p.Root != nil {
		o.Set("root", p.Root)
	} else {
		o.Set("root", nil)
	}
	if p.RootExpr != nil {
		o.Set("rootExpr", p.RootExpr)
	}
	strs := func(s []string) []Value {
		out := []Value{}
		for _, x := range s {
			out = append(out, x)
		}
		return out
	}
	o.Set("incomplete", p.Meta.Incomplete)
	o.Set("unresolved", strs(p.Meta.Unresolved))
	o.Set("orphaned", strs(p.Meta.Orphaned))
	o.Set("statementCount", float64(p.Meta.StatementCount))
	o.Set("errors", JSONValue(p.Errors()))
	o.Set("state", p.StateDeclarations)
	st := []Value{}
	for _, s := range p.Statements {
		st = append(st, ObjectOf("id", s.ID, "kind", s.Kind.String(), "expr", s.Expr))
	}
	o.Set("statements", st)
	return JSONString(o)
}

func rootJSON(p *Program) string {
	if p.Root == nil {
		return "null"
	}
	return JSONString(p.Root)
}

// JSONValue converts a Go value to a Value through encoding/json-compatible JSON.
func JSONValue(v any) Value {
	b := AppendJSON(nil, v)
	out, err := ParseJSON(b)
	if err != nil {
		panic(err)
	}
	return out
}

// statementNameCounts counts the statements of each name in a complete program.
func statementNameCounts(src string) map[string]int {
	text, _ := autoClose(preprocess(src))
	counts := map[string]int{}
	for _, r := range splitStatements(tokenize(text)) {
		counts[r.id]++
	}
	return counts
}

func quoteForReport(s string) string {
	const max = 2000
	if len(s) > max {
		return fmt.Sprintf("%q... (%d bytes)", s[:max], len(s))
	}
	return fmt.Sprintf("%q", s)
}

// TestPropertyStreamingPrefixes checks, for every prefix of each program (at character
// boundaries): statements the streaming parser has completed parse the same as in the full
// program; a parser fed the program in chunks gives the same result at each step as a fresh
// parser given the whole prefix; and the end of the stream gives the batch parse.
func TestPropertyStreamingPrefixes(t *testing.T) {
	lib := loadDefaultLibrary(t)
	seed := propertySeed(t)
	names, srcs := propertyPrograms(t, seed, *propPrograms)
	chunkRand := rand.New(rand.NewSource(seed))
	failures := 0
	for pi, src := range srcs {
		if failures >= 5 {
			t.Fatalf("stopping after %d failing programs", failures)
		}
		full := Parse(src, lib)
		counts := statementNameCounts(src)
		fullExpr := map[string]string{}
		for _, s := range full.Statements {
			fullExpr[s.ID] = s.Kind.String() + " " + JSONString(s.Expr)
		}
		inc := NewStreamParser(lib)
		fed := 0
		failed := false
		for k := 1; k <= len(src) && !failed; k++ {
			if k < len(src) && !utf8.RuneStart(src[k]) {
				continue
			}
			prefix := src[:k]
			fresh := NewStreamParser(lib)
			got := fresh.Set(prefix, false)
			for _, id := range fresh.completed.order {
				if counts[id] != 1 {
					continue // redefined later: the full program keeps the last definition
				}
				st := fresh.completed.m[id]
				have := st.Kind.String() + " " + JSONString(st.Expr)
				if have != fullExpr[id] {
					t.Errorf("%s: statement %s is complete in the prefix of %d bytes but parses differently there\nprefix: %s\nin prefix: %s\nin full:   %s\nprogram: %s",
						names[pi], id, k, quoteForReport(prefix), have, fullExpr[id], quoteForReport(src))
					failed = true
					break
				}
			}
			// The chunked parser catches up in random steps of 1 to 16 bytes.
			if fed < k && (k == len(src) || chunkRand.Intn(4) == 0) {
				step := inc.Push(src[fed:k])
				fed = k
				if a, b := programJSON(step), programJSON(got); a != b {
					t.Errorf("%s: chunked parse differs from a fresh parse at the prefix of %d bytes\nprefix: %s\nchunked: %s\nfresh:   %s",
						names[pi], k, quoteForReport(prefix), a, b)
					failed = true
				}
			}
		}
		if !failed {
			if a, b := programJSON(inc.End()), programJSON(full); a != b {
				t.Errorf("%s: end of stream differs from the batch parse\nstream: %s\nbatch:  %s\nprogram: %s",
					names[pi], a, b, quoteForReport(src))
				failed = true
			}
		}
		if failed {
			failures++
		}
	}
}

// mergePatch builds a patch from another program like an edit reply: some of its statements,
// sometimes a deletion of one of cur's statements.
func mergePatch(r *rand.Rand, cur, other string) string {
	lines := func(s string) []string {
		var out []string
		for _, l := range strings.Split(s, "\n") {
			if strings.TrimSpace(l) != "" && isStatementStart(l) {
				out = append(out, l)
			}
		}
		return out
	}
	from := lines(other)
	var patch []string
	if len(from) > 0 {
		for _, i := range r.Perm(len(from))[:1+r.Intn(min(4, len(from)))] {
			patch = append(patch, from[i])
		}
	}
	if cl := lines(cur); len(cl) > 0 && r.Intn(5) < 2 {
		name := strings.TrimSpace(strings.SplitN(cl[r.Intn(len(cl))], "=", 2)[0])
		patch = append(patch, name+" = null")
	}
	return strings.Join(patch, "\n")
}

// singleLineStatements reports whether every statement of src is on one line, so that a
// statement line taken out of it is a whole statement.
func singleLineStatements(src string) bool {
	for _, l := range strings.Split(src, "\n") {
		t := strings.TrimSpace(l)
		if t != "" && !isStatementStart(l) && !strings.HasPrefix(t, "//") && !strings.HasPrefix(t, "#") {
			return false
		}
	}
	return true
}

func hasNullStatement(stmts []mergeStmt) bool {
	for _, s := range stmts {
		if s.ast.Kind == KNull {
			return true
		}
	}
	return false
}

// TestPropertyMerge checks MergeEdit: merging a program that has no `name = null` statement
// with itself gives the program with its unreachable statements removed, and is then a fixed
// point; it doesn't change the root, nor the state when nothing was removed; and applying a
// patch twice gives the same text as applying it once, unless the first application left
// no statements.
func TestPropertyMerge(t *testing.T) {
	lib := loadDefaultLibrary(t)
	seed := propertySeed(t)
	names, srcs := propertyPrograms(t, seed, *propPrograms)
	r := rand.New(rand.NewSource(seed))
	failures := 0
	fail := func(format string, args ...any) {
		t.Errorf(format, args...)
		failures++
		if failures >= 10 {
			t.Fatalf("stopping after %d failures", failures)
		}
	}
	for i, src := range srcs {
		stmts := parseMergeStatements(src)
		if hasNullStatement(stmts) {
			continue // in a patch, `name = null` deletes the statement
		}
		self := MergeEdit(src, src)
		normal := MergeEdit(src, "no_such_statement = null")
		if self != normal {
			fail("%s: merging the program with itself changed more than removing unreachable statements\nprogram: %s\nmerged with itself: %s\nwithout unreachable statements: %s",
				names[i], quoteForReport(src), quoteForReport(self), quoteForReport(normal))
			continue
		}
		if again := MergeEdit(self, self); again != self {
			fail("%s: merging the merged program with itself changed it\nprogram: %s\nonce:  %s\ntwice: %s",
				names[i], quoteForReport(src), quoteForReport(self), quoteForReport(again))
			continue
		}
		before, after := Parse(src, lib), Parse(self, lib)
		if a, b := rootJSON(before), rootJSON(after); a != b {
			fail("%s: merging the program with itself changed its root\nprogram: %s\nmerged: %s\nroot before: %s\nroot after:  %s",
				names[i], quoteForReport(src), quoteForReport(self), a, b)
			continue
		}
		if len(parseMergeStatements(self)) < len(stmts) {
			continue // a state default may read a removed statement
		}
		if a, b := JSONString(before.StateDeclarations), JSONString(after.StateDeclarations); a != b {
			fail("%s: merging the program with itself changed its state\nprogram: %s\nmerged: %s\nstate before: %s\nstate after:  %s",
				names[i], quoteForReport(src), quoteForReport(self), a, b)
		}
	}
	// Patches: statement lines of another program, applied to a program with statements.
	pairs := 0
	for attempt := 0; pairs < len(srcs) && attempt < 20*len(srcs); attempt++ {
		ci, oi := r.Intn(len(srcs)), r.Intn(len(srcs))
		cur, other := srcs[ci], srcs[oi]
		if len(parseMergeStatements(cur)) == 0 || !singleLineStatements(other) {
			continue
		}
		patch := mergePatch(r, cur, other)
		if patch == "" {
			continue
		}
		once := MergeEdit(cur, patch)
		if len(parseMergeStatements(once)) == 0 {
			continue // merging into an empty program takes the patch as it is
		}
		pairs++
		twice := MergeEdit(once, patch)
		if once != twice {
			fail("applying a patch twice differs from applying it once (program: %s, patch from: %s)\nprogram: %s\npatch: %s\nonce:  %s\ntwice: %s",
				names[ci], names[oi], quoteForReport(cur), quoteForReport(patch), quoteForReport(once), quoteForReport(twice))
		}
	}
	if pairs == 0 {
		t.Fatal("no patches were generated")
	}
}
