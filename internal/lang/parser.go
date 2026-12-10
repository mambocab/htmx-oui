package lang

import (
	"sort"
	"strings"
)

// Port of parser/parser.ts: statement classification, entry selection,
// orphans and unresolved names, state defaults, queries and mutations.

// StatementKind classifies a statement (language.md section 2.1).
type StatementKind uint8

// Statement kinds, in classification order.
const (
	StmtValue StatementKind = iota
	StmtState
	StmtQuery
	StmtMutation
)

func (k StatementKind) String() string {
	return [...]string{"value", "state", "query", "mutation"}[k]
}

// Statement is one parsed statement.
type Statement struct {
	Kind StatementKind
	ID   string
	// Expr is the right side (the default for a state declaration).
	Expr *Node
}

// QueryStatement is a Query(tool, args, defaults, refreshSeconds?) statement
// with its materialized argument expressions (section 6.1).
type QueryStatement struct {
	StatementID string
	ToolAST     *Node
	ArgsAST     *Node
	DefaultsAST *Node
	RefreshAST  *Node
	// Deps are the $variables the args read; a change refetches.
	Deps []string
	// WaitFor are the queries whose results the tool name or args read.
	WaitFor  []string
	Complete bool
}

// MutationStatement is a Mutation(tool, args) statement (section 6.2).
type MutationStatement struct {
	StatementID string
	ToolAST     *Node
	ArgsAST     *Node
}

// Meta is the parse metadata.
type Meta struct {
	// Incomplete is true when the input ended inside an unclosed string or bracket.
	Incomplete bool
	// Unresolved lists references to missing statements (section 2.3).
	Unresolved []string
	// Orphaned lists value statements the entry cannot reach.
	Orphaned []string
	// StatementCount is the number of statements parsed.
	StatementCount int
	// Errors are the parser's errors (section 8.2).
	Errors []ValidationError
}

// Program is a parse result: the materialized entry tree, the statements,
// state defaults, queries and mutations. A Program is immutable once
// returned and may be shared between runtimes.
type Program struct {
	// Root is the materialized entry element, or nil. Its props may hold *Node
	// expressions; Runtime.Evaluate resolves them.
	Root *Element
	// RootExpr is set when the entry picks a component at runtime (`root = $t ? A : B`).
	RootExpr *Node
	Meta     Meta
	// StateDeclarations maps "$name" to its default, in declaration order.
	StateDeclarations *Object
	Queries           []QueryStatement
	Mutations         []MutationStatement
	// Statements are the program's statements by name, in first-definition
	// order (a later duplicate replaces the earlier one in place, section 2.4).
	Statements []Statement
	// Source is the text the program was parsed from (before fence extraction).
	Source string

	lib *Library
}

// Errors returns the parser errors as wire error objects with hints (section 8.3).
func (p *Program) Errors() []Error { return enrichErrors(p.Meta.Errors, p.lib) }

// Statement returns a statement by name.
func (p *Program) Statement(id string) (Statement, bool) {
	for _, s := range p.Statements {
		if s.ID == id {
			return s, true
		}
	}
	return Statement{}, false
}

func emptyProgram(incomplete bool, lib *Library) *Program {
	return &Program{
		Meta:              Meta{Incomplete: incomplete, Unresolved: []string{}, Orphaned: []string{}, Errors: []ValidationError{}},
		StateDeclarations: NewObject(),
		lib:               lib,
	}
}

// stmtMap is a Map<string, Statement> with JavaScript Map ordering: a
// redefinition keeps the first position and takes the later value.
type stmtMap struct {
	order []string
	m     map[string]*Statement
}

func newStmtMap() *stmtMap { return &stmtMap{m: map[string]*Statement{}} }

func (s *stmtMap) set(st *Statement) {
	if _, ok := s.m[st.ID]; !ok {
		s.order = append(s.order, st.ID)
	}
	s.m[st.ID] = st
}

func (s *stmtMap) has(id string) bool { _, ok := s.m[id]; return ok }

func (s *stmtMap) clone() *stmtMap {
	c := &stmtMap{order: append([]string(nil), s.order...), m: make(map[string]*Statement, len(s.m))}
	for k, v := range s.m {
		c.m[k] = v
	}
	return c
}

func (s *stmtMap) values() []*Statement {
	out := make([]*Statement, len(s.order))
	for i, id := range s.order {
		out[i] = s.m[id]
	}
	return out
}

// classifyStatement: Query(...) or Mutation(...) as the whole right side
// first, then a $name on the left, then a value statement (section 2.1).
// It also stamps component ids on the statement's calls.
func classifyStatement(raw rawStmt, expr *Node) *Statement {
	st := &Statement{ID: raw.id, Expr: expr}
	switch {
	case expr.Kind == KComp && expr.Name == "Query":
		st.Kind = StmtQuery
	case expr.Kind == KComp && expr.Name == "Mutation":
		st.Kind = StmtMutation
	case raw.idTokenType == tStateVar:
		st.Kind = StmtState
	default:
		st.Kind = StmtValue
	}
	n := 0
	expr.walk(func(node *Node) {
		if isComponentCall(node) {
			if node == expr {
				node.ComponentID = raw.id
			} else {
				node.ComponentID = raw.id + "." + itoa(n)
				n++
			}
		}
	})
	return st
}

// isComponentCall: a call to a library component, not an @function, built-in, Query or Mutation.
func isComponentCall(n *Node) bool {
	return n != nil && n.Kind == KComp && !n.Fn && !isBuiltin(n.Name) && !isReservedCall(n.Name)
}

func collectStateRefs(n *Node) []string {
	if n == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	n.walk(func(c *Node) {
		if c.Kind == KStateRef && !seen[c.Name] {
			seen[c.Name] = true
			out = append(out, c.Name)
		}
	})
	return out
}

func collectQueryReads(nodes ...*Node) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range nodes {
		if n == nil {
			continue
		}
		n.walk(func(c *Node) {
			if c.Kind == KRuntimeRef && c.RefType == "query" && !seen[c.Name] {
				seen[c.Name] = true
				out = append(out, c.Name)
			}
		})
	}
	return out
}

// findQueryCycles returns each loop of queries that read each other's
// results (a query that reads itself is one), members in statement order.
func findQueryCycles(queries []QueryStatement) [][]string {
	order := map[string]int{}
	reads := map[string][]string{}
	for i, q := range queries {
		order[q.StatementID] = i
		reads[q.StatementID] = q.WaitFor
	}
	done := map[string]bool{}
	var path []string
	var cycles [][]string
	var visit func(id string)
	visit = func(id string) {
		path = append(path, id)
		for _, dep := range reads[id] {
			at := -1
			for i, p := range path {
				if p == dep {
					at = i
					break
				}
			}
			if at >= 0 {
				cyc := append([]string(nil), path[at:]...)
				sort.SliceStable(cyc, func(a, b int) bool { return order[cyc[a]] < order[cyc[b]] })
				cycles = append(cycles, cyc)
			} else if _, isQuery := reads[dep]; isQuery && !done[dep] {
				visit(dep)
			}
		}
		path = path[:len(path)-1]
		done[id] = true
	}
	for _, q := range queries {
		if !done[q.StatementID] {
			visit(q.StatementID)
		}
	}
	return cycles
}

// stateDefault evaluates a state default once, with the defaults declared
// above it; query results read as null. A default that calls a library
// function or an action is null (section 5.1).
func stateDefault(v Value, declared *Object) Value {
	switch x := v.(type) {
	case *Node:
		if !onlyBuiltinFunctions(x) {
			return nil
		}
		ctx := &evalContext{
			getState:   func(name string) Value { return orNil(declared.Value(name)) },
			resolveRef: func(string) Value { return nil },
		}
		return evaluate(x, ctx)
	case []Value:
		out := make([]Value, len(x))
		for i, e := range x {
			out[i] = stateDefault(e, declared)
		}
		return out
	case *Object:
		out := NewObject()
		for _, k := range x.Keys() {
			out.Set(k, stateDefault(x.Value(k), declared))
		}
		return out
	}
	return v
}

func onlyBuiltinFunctions(n *Node) bool {
	ok := true
	n.walk(func(c *Node) {
		if c.Kind == KComp && !isBuiltinFunction(c.Name) {
			ok = false
		}
	})
	return ok
}

// partialRef is a $name at the very end of streamed text that may still be growing.
type partialRef struct {
	name  string
	stmts map[*Statement]bool
}

func extractStatements(stmts []*Statement, ctx *matCtx, pr *partialRef) (*Object, []QueryStatement, []MutationStatement) {
	decls := NewObject()
	var queries []QueryStatement
	var mutations []MutationStatement
	for _, st := range stmts {
		switch st.Kind {
		case StmtState:
			decls.Set(st.ID, stateDefault(ctx.materializeValue(st.Expr), decls))
		case StmtQuery, StmtMutation:
			args := make([]*Node, len(st.Expr.Args))
			ctx.withStatement(st.ID, func() {
				for i, a := range st.Expr.Args {
					args[i] = ctx.materializeExpr(a)
				}
			})
			arg := func(i int) *Node {
				if i < len(args) {
					return args[i]
				}
				return nil
			}
			if st.Kind == StmtQuery {
				// Aliases can hide state reads the raw statement did not expose.
				queries = append(queries, QueryStatement{
					StatementID: st.ID,
					ToolAST:     arg(0),
					ArgsAST:     arg(1),
					DefaultsAST: arg(2),
					RefreshAST:  arg(3),
					Deps:        collectStateRefs(arg(1)),
					WaitFor:     collectQueryReads(arg(0), arg(1)),
					Complete:    true,
				})
			} else {
				mutations = append(mutations, MutationStatement{StatementID: st.ID, ToolAST: arg(0), ArgsAST: arg(1)})
			}
		}
	}
	for _, cycle := range findQueryCycles(queries) {
		ctx.withStatement(cycle[0], func() {
			ctx.push("Query", "", issue{code: CodeQueryCycle, cycle: cycle})
		})
	}
	// Auto-declare: an undeclared $name read anywhere defaults to null (section 5.1).
	for _, st := range stmts {
		var nodes []*Node
		switch st.Kind {
		case StmtState, StmtValue:
			nodes = []*Node{st.Expr}
		default:
			nodes = st.Expr.Args
		}
		for _, n := range nodes {
			for _, dep := range collectStateRefs(n) {
				if pr != nil && dep == pr.name && pr.stmts[st] {
					continue
				}
				if !decls.Has(dep) {
					decls.Set(dep, nil)
				}
			}
		}
	}
	return decls, queries, mutations
}

const defaultRootID = "root"

// pickEntry: the `root` statement, else the first value statement that calls
// the library's root component (section 2.2).
func pickEntry(sm *stmtMap, rootName string) (id string, fallback, ok bool) {
	if sm.has(defaultRootID) {
		return defaultRootID, false, true
	}
	for _, st := range sm.values() {
		if st.Kind == StmtValue && isComponentCall(st.Expr) && st.Expr.Name == rootName && rootName != "" {
			return st.ID, true, true
		}
	}
	return "", false, false
}

func resolvesToComponentCall(n *Node, syms map[string]*Node) bool {
	seen := map[string]bool{}
	for n != nil && n.Kind == KRef && !seen[n.Name] {
		seen[n.Name] = true
		n = syms[n.Name]
	}
	return isComponentCall(n)
}

func containsComponent(n *Node) bool {
	found := false
	n.walk(func(c *Node) {
		if isComponentCall(c) {
			found = true
		}
	})
	return found
}

func buildResult(sm *stmtMap, incomplete bool, stmtCount int, lib *Library, pr *partialRef) *Program {
	rootName := lib.rootName()
	entryID, fallback, hasEntry := pickEntry(sm, rootName)
	stmts := sm.values()
	syms := make(map[string]*Node, len(stmts))
	for _, st := range stmts {
		syms[st.ID] = st.Expr
	}
	unreached := newOrderedSet()
	for _, st := range stmts {
		if hasEntry && st.ID == entryID {
			continue
		}
		if st.Kind != StmtValue {
			continue
		}
		unreached.add(st.ID)
	}
	ctx := &matCtx{
		syms:      syms,
		cat:       lib,
		visited:   map[string]bool{},
		partial:   incomplete,
		unreached: unreached,
	}
	if hasEntry {
		ctx.current = entryID
	}
	prog := &Program{lib: lib}
	if hasEntry {
		m := ctx.materializeValue(syms[entryID])
		if el, ok := m.(*Element); ok {
			prog.Root = withStatementID(el, entryID)
		} else if n, ok := m.(*Node); ok && containsComponent(n) {
			prog.RootExpr = n
		}
	}
	prog.StateDeclarations, prog.Queries, prog.Mutations = extractStatements(stmts, ctx, pr)

	// Streaming consumers drop parser errors until the stream ends, so this reads as a stream-end check.
	ctx.current = entryID
	switch {
	case !hasEntry:
		ctx.push(rootName, "", issue{code: CodeNoRoot, reason: "missing"})
	case prog.Root == nil && prog.RootExpr == nil && !resolvesToComponentCall(syms[entryID], syms):
		ctx.push(rootName, "", issue{code: CodeNoRoot, reason: "not-component"})
	case fallback:
		reason := "missing"
		if prog.Root != nil {
			reason = "fallback"
		}
		ctx.push(rootName, "", issue{code: CodeNoRoot, reason: reason})
	}
	// With no entry nothing is reachable; no-root alone describes the problem.
	orphaned := []string{}
	if hasEntry {
		orphaned = unreached.list()
	}
	errs := ctx.errors
	if errs == nil {
		errs = []ValidationError{}
	}
	prog.Meta = Meta{
		Incomplete:     incomplete,
		Unresolved:     nonNilStrings(ctx.unres),
		Orphaned:       orphaned,
		StatementCount: stmtCount,
		Errors:         errs,
	}
	prog.Statements = make([]Statement, len(stmts))
	for i, st := range stmts {
		prog.Statements[i] = *st
	}
	return prog
}

func nonNilStrings(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// Parse parses a complete program in one pass (language.md sections 1 and 2).
// lib may be nil, in which case every component is unknown.
func Parse(src string, lib *Library) *Program {
	trimmed := preprocess(src)
	if trimmed == "" {
		p := emptyProgram(true, lib)
		p.Source = src
		return p
	}
	text, incomplete := autoClose(trimmed)
	raws := splitStatements(tokenize(text))
	if len(raws) == 0 {
		p := emptyProgram(incomplete, lib)
		p.Source = src
		return p
	}
	sm := newStmtMap()
	for _, r := range raws {
		sm.set(classifyStatement(r, parseExpression(r.tokens)))
	}
	p := buildResult(sm, incomplete, len(sm.order), lib, nil)
	p.Source = src
	return p
}

// StreamParser parses a program a chunk at a time (language.md section 4).
// Completed statements are parsed once and cached; the pending tail is
// parsed on every update after implicit closing.
type StreamParser struct {
	lib            *Library
	buf            string // raw accumulated input
	cleaned        string // preprocess(buf)
	completedEnd   int    // how far into cleaned is completed
	completed      *stmtMap
	completedCount int
}

// NewStreamParser returns a streaming parser for lib.
func NewStreamParser(lib *Library) *StreamParser {
	return &StreamParser{lib: lib, completed: newStmtMap()}
}

// Push appends a chunk and returns the program so far.
func (sp *StreamParser) Push(chunk string) *Program {
	sp.buf += chunk
	return sp.result(false)
}

// End signals the end of the stream: the pending tail is finalized and the
// result equals a batch parse of the whole text.
func (sp *StreamParser) End() *Program { return sp.result(true) }

// Set replaces the text with fullText: when it extends the buffer only the
// delta is pushed; otherwise the parser starts over. complete ends the stream.
func (sp *StreamParser) Set(fullText string, complete bool) *Program {
	if len(fullText) < len(sp.buf) || !strings.HasPrefix(fullText, sp.buf) {
		sp.Reset()
	}
	sp.buf += fullText[len(sp.buf):]
	return sp.result(complete)
}

// Result returns the current program without consuming input.
func (sp *StreamParser) Result(complete bool) *Program { return sp.result(complete) }

// Reset discards everything, starting a new stream.
func (sp *StreamParser) Reset() {
	sp.buf, sp.cleaned, sp.completedEnd, sp.completedCount = "", "", 0, 0
	sp.completed = newStmtMap()
}

func (sp *StreamParser) addStmt(text string) {
	t := jsTrim(text)
	if t == "" {
		return
	}
	for _, r := range splitStatements(tokenize(t)) {
		sp.completed.set(classifyStatement(r, parseExpression(r.tokens)))
		sp.completedCount++
	}
}

// refresh recomputes the prepared text. If the completed prefix is no longer
// a prefix of it (a fence opener arrived), the cache is discarded (rule 4).
func (sp *StreamParser) refresh() {
	next := preprocess(sp.buf)
	if !strings.HasPrefix(next, sp.cleaned[:sp.completedEnd]) {
		sp.completedEnd = 0
		sp.completed = newStmtMap()
		sp.completedCount = 0
	}
	sp.cleaned = next
}

// scanCompleted finds newly completed statements and returns where the
// pending statement starts. Statement boundaries follow section 1.4.
func (sp *StreamParser) scanCompleted() int {
	depth, ternary := 0, 0
	var inStr byte
	esc := false
	stmtStart := sp.completedEnd
	cl := sp.cleaned
	for i := sp.completedEnd; i < len(cl); i++ {
		c := cl[i]
		if esc {
			esc = false
			continue
		}
		if c == '\\' && inStr != 0 {
			esc = true
			continue
		}
		if inStr != 0 {
			if c == inStr {
				inStr = 0
			}
			continue
		}
		switch {
		case c == '"' || c == '\'':
			inStr = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth > 0 {
				depth--
			}
		case c == '?' && depth == 0:
			ternary++
		case c == ':' && depth == 0 && ternary > 0:
			ternary--
		case c == '\n' && depth <= 0 && ternary <= 0:
			// The prepared text is trimmed, so a newline here always has a next
			// line: a `?` there continues a ternary (section 4, rule 1).
			peek := i + 1
			for peek < len(cl) && (cl[peek] == ' ' || cl[peek] == '\t' || cl[peek] == '\r' || cl[peek] == '\n') {
				peek++
			}
			if peek < len(cl) && (cl[peek] == '?' || (cl[peek] == ':' && ternary > 0)) {
				continue
			}
			if t := jsTrim(cl[stmtStart:i]); t != "" {
				sp.addStmt(t)
			}
			stmtStart = i + 1
			sp.completedEnd = i + 1
		}
	}
	return stmtStart
}

func (sp *StreamParser) result(complete bool) *Program {
	sp.refresh()
	pendingStart := sp.scanCompleted()
	pending := jsTrim(sp.cleaned[pendingStart:])
	finish := func(p *Program) *Program {
		p.Source = sp.buf
		return p
	}
	if pending == "" {
		if sp.completedCount == 0 {
			return finish(emptyProgram(true, sp.lib))
		}
		return finish(buildResult(sp.completed.clone(), false, sp.completedCount, sp.lib, nil))
	}
	closed, incomplete := autoClose(pending)
	raws := splitStatements(tokenize(closed))
	if len(raws) == 0 {
		if sp.completedCount == 0 {
			return finish(emptyProgram(incomplete, sp.lib))
		}
		return finish(buildResult(sp.completed.clone(), incomplete, sp.completedCount, sp.lib, nil))
	}
	// New names render progressively; a pending statement that needed implicit
	// closing never replaces a completed one (section 4, rule 3).
	all := sp.completed.clone()
	pendingStmts := map[*Statement]bool{}
	for _, r := range raws {
		if sp.completed.has(r.id) && incomplete {
			continue
		}
		st := classifyStatement(r, parseExpression(r.tokens))
		all.set(st)
		pendingStmts[st] = true
	}
	// A $name ending the raw text may still be growing ($d of $dishes): skip
	// auto-declaring it unless the stream is complete or the same name already
	// appears in full in the pending text.
	var pr *partialRef
	if !complete {
		if tail := trailingStateName(sp.buf); tail != "" && strings.HasSuffix(pending, tail) &&
			!containsWholeStateName(pending[:len(pending)-len(tail)], tail) {
			pr = &partialRef{name: tail, stmts: pendingStmts}
		}
	}
	return finish(buildResult(all, incomplete, sp.completedCount+len(raws), sp.lib, pr))
}

// trailingStateName matches /\$\w+$/.
func trailingStateName(s string) string {
	i := len(s)
	for i > 0 && isIdentChar(s[i-1]) {
		i--
	}
	if i == len(s) || i == 0 || s[i-1] != '$' {
		return ""
	}
	return s[i-1:]
}

// containsWholeStateName tests /\$name(?!\w)/.
func containsWholeStateName(s, name string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], name)
		if j < 0 {
			return false
		}
		end := i + j + len(name)
		if end >= len(s) || !isIdentChar(s[end]) {
			return true
		}
		i = i + j + 1
	}
}
