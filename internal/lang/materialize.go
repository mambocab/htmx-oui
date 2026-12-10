package lang

// Port of parser/materialize.ts: one pass that resolves references, maps
// positional args to named props, validates them against the schema, and
// keeps runtime expressions as AST (language.md sections 2 and 8).

type orderedSet struct {
	order []string
	has   map[string]bool
}

func newOrderedSet() *orderedSet { return &orderedSet{has: map[string]bool{}} }

func (s *orderedSet) add(k string) {
	if !s.has[k] {
		s.has[k] = true
		s.order = append(s.order, k)
	}
}

func (s *orderedSet) delete(k string) { delete(s.has, k) }

func (s *orderedSet) list() []string {
	out := []string{}
	for _, k := range s.order {
		if s.has[k] {
			out = append(out, k)
		}
	}
	return out
}

type matCtx struct {
	syms map[string]*Node
	// cat is the library catalog; nil for checks with no catalog (runtime
	// argument checks), where no slot is component-only.
	cat       *Library
	errors    []ValidationError
	unres     []string
	visited   map[string]bool
	partial   bool
	current   string // currentStatementId ("" = none)
	unreached *orderedSet
	memo      map[string]Value
}

// push appends a validation error attributed to the current statement.
func (c *matCtx) push(component, path string, is issue) {
	ve := ValidationError{
		Code:        is.code,
		Component:   component,
		Path:        path,
		Message:     is.message(component, path),
		StatementID: c.current,
	}
	if is.code == CodeNoRoot && is.reason == "fallback" {
		ve.Severity = "warning"
	}
	c.errors = append(c.errors, ve)
}

// withStatement runs fn with the current statement set to id.
func (c *matCtx) withStatement(id string, fn func()) {
	prev := c.current
	c.current = id
	defer func() { c.current = prev }()
	fn()
}

func (c *matCtx) isRuntimeCall(name string) bool {
	_, ok := c.cat.getCallDefs()[name]
	return ok || isReservedCall(name)
}

func (c *matCtx) callDef(name string) (*callDef, bool) {
	d, ok := c.cat.getCallDefs()[name]
	return d, ok
}

// resolveRef inlines a statement. A reference that closes a cycle or names
// no statement is unresolved (section 2.3). A query or mutation statement
// becomes a RuntimeRef. Results are memoized per pass unless they met an
// unresolved reference (which depends on the path).
func (c *matCtx) resolveRef(name string, exprMode bool) Value {
	target, ok := c.syms[name]
	if c.visited[name] || !ok {
		c.unres = append(c.unres, name)
		if exprMode {
			return &Node{Kind: KPh, Name: name}
		}
		return nil
	}
	if c.unreached != nil {
		c.unreached.delete(name)
	}
	if target.Kind == KComp && isReservedCall(target.Name) {
		refType := "query"
		if target.Name == "Mutation" {
			refType = "mutation"
		}
		return &Node{Kind: KRuntimeRef, Name: name, RefType: refType}
	}
	key := "value:" + name
	if exprMode {
		key = "expr:" + name
	}
	if c.memo == nil {
		c.memo = map[string]Value{}
	}
	if v, ok := c.memo[key]; ok {
		return v
	}
	c.visited[name] = true
	defer delete(c.visited, name)
	var value Value
	c.withStatement(name, func() {
		before := len(c.unres)
		if exprMode {
			value = c.materializeExpr(target)
		} else {
			value = c.materializeValue(target)
			if el, ok := value.(*Element); ok {
				value = withStatementID(el, name)
			}
		}
		if len(c.unres) == before {
			c.memo[key] = value
		}
	})
	return value
}

// nameArgs maps positional args to params; extra args are dropped.
func nameArgs(args []*Node, params []ParamDef) []NamedNode {
	out := make([]NamedNode, 0, len(params))
	for i := 0; i < len(params) && i < len(args); i++ {
		out = append(out, NamedNode{params[i].Name, args[i]})
	}
	return out
}

// mapCallArgs checks a library function's or action's literal arguments when
// parsing (section 3.6). It returns ok=false when the call must evaluate to
// null (a function) or do nothing (an action).
func (c *matCtx) mapCallArgs(name string, args []*Node, def *callDef) ([]NamedNode, bool) {
	params := def.params
	if len(args) > len(params) {
		c.push(name, "", issue{code: CodeExcessArgs, declared: len(params), got: len(args)})
	}
	mapped := nameArgs(args, params)
	find := func(pn string) int {
		for i, m := range mapped {
			if m.Name == pn {
				return i
			}
		}
		return -1
	}
	invalid := false
	errorsBefore := len(c.errors)
	for _, p := range params {
		idx := find(p.Name)
		var lit Value
		if idx >= 0 {
			v, ok := literalValue(mapped[idx].Node)
			if !ok {
				continue // known only at runtime
			}
			lit = v
		}
		if lit == nil {
			if !p.Required || p.HasDefault {
				continue
			}
			code := CodeMissingRequired
			if idx >= 0 {
				code = CodeNullRequired
			}
			c.push(name, "/"+p.Name, issue{code: code, signature: buildParamsSignature(name, params)})
			invalid = true
			continue
		}
		next, st := c.validateSchemaValue(lit, p.Schema, name, "/"+p.Name)
		res := useDefault
		if st == vInvalid {
			next, res = resolveInvalid(p.Required, p.Default, p.HasDefault)
		}
		switch {
		case st == vInvalid && res == stillInvalid:
			invalid = true
		case st == vInvalid && res == omitValue:
			mapped = append(mapped[:idx:idx], mapped[idx+1:]...)
		case st != vSame:
			mapped[idx] = NamedNode{p.Name, toLiteralAST(next)}
		}
	}
	// An action never runs with a value the model did not write (section 6.3).
	if def.kind == kindAction && len(c.errors) > errorsBefore {
		invalid = true
	}
	if invalid {
		return nil, false
	}
	return mapped, true
}

// materializeCall keeps a registry call as AST with mapped args.
func (c *matCtx) materializeCall(node *Node, materializeArg func(*Node) *Node) *Node {
	args := make([]*Node, len(node.Args))
	for i, a := range node.Args {
		args[i] = materializeArg(a)
	}
	def, ok := c.callDef(node.Name)
	out := node.clone()
	out.Args = args
	if !ok || def.lazy {
		return out
	}
	// Built-ins coerce their args, so only library calls are checked.
	var mapped []NamedNode
	valid := true
	if def.builtin {
		mapped = nameArgs(args, def.params)
	} else {
		mapped, valid = c.mapCallArgs(node.Name, args, def)
	}
	if valid {
		out.Mapped = mapped
		out.HasMapped = true
		return out
	}
	// An invalid action is an empty plan, a no-op; an invalid function call is null.
	if def.kind == kindAction {
		return &Node{Kind: KComp, Name: "Action", Args: []*Node{{Kind: KArr}}}
	}
	return &Node{Kind: KNull}
}

// materializeLazyBuiltin scopes @Each's loop variable while materializing
// its template, so the template's references to it stay references.
func (c *matCtx) materializeLazyBuiltin(node *Node, scoped map[string]bool) *Node {
	def, ok := c.callDef(node.Name)
	if !ok || def.kind != kindFunction || !def.lazy || len(node.Args) < 3 {
		return nil
	}
	varArg := node.Args[1]
	varName := ""
	switch varArg.Kind {
	case KRef:
		varName = varArg.Name
	case KStr:
		varName = varArg.Str
	}
	if varName == "" {
		return nil
	}
	next := make(map[string]bool, len(scoped)+1)
	for k := range scoped {
		next[k] = true
	}
	next[varName] = true
	out := node.clone()
	out.Args = make([]*Node, len(node.Args))
	for i, a := range node.Args {
		if i == 1 {
			out.Args[i] = a
		} else {
			out.Args[i] = c.materializeExprScoped(a, next)
		}
	}
	return out
}

// materializeExpr normalizes a node for runtime evaluation: references are
// inlined, catalog components get mapped props. Computed expressions are not
// validated (section 2.1).
func (c *matCtx) materializeExpr(node *Node) *Node { return c.materializeExprScoped(node, nil) }

func (c *matCtx) materializeExprScoped(node *Node, scoped map[string]bool) *Node {
	rec := func(n *Node) *Node { return c.materializeExprScoped(n, scoped) }
	switch node.Kind {
	case KRef:
		if scoped[node.Name] {
			return node
		}
		v := c.resolveRef(node.Name, true)
		if n, ok := v.(*Node); ok {
			return n
		}
		// Not reachable: expr mode always yields a node.
		return toLiteralAST(v)
	case KPh:
		return node
	case KComp:
		if node.Fn && !c.isRuntimeCall(node.Name) {
			c.push(node.Name, "", issue{code: CodeUnknownFunction})
			return &Node{Kind: KNull}
		}
		if lazy := c.materializeLazyBuiltin(node, scoped); lazy != nil {
			return lazy
		}
		if c.isRuntimeCall(node.Name) {
			return c.materializeCall(node, rec)
		}
		args := make([]*Node, len(node.Args))
		for i, a := range node.Args {
			args[i] = rec(a)
		}
		out := node.clone()
		out.Args = args
		if params, ok := c.cat.catalogParams(node.Name); ok {
			out.Mapped = nameArgs(args, params)
			out.HasMapped = true
			return out
		}
		// An unknown component in a computed expression stays in the tree for
		// the error to point at, and renders nothing (section 8.4).
		c.push(node.Name, "", issue{code: CodeUnknownComponent, available: c.cat.componentList()})
		return out
	case KArr:
		out := node.clone()
		out.Args = make([]*Node, len(node.Args))
		for i, a := range node.Args {
			out.Args[i] = rec(a)
		}
		return out
	case KObj:
		out := node.clone()
		out.Entries = make([]ObjEntry, len(node.Entries))
		for i, e := range node.Entries {
			out.Entries[i] = ObjEntry{e.Key, rec(e.Value)}
		}
		return out
	case KBinOp, KIndex:
		out := node.clone()
		out.Left = rec(node.Left)
		out.Right = rec(node.Right)
		return out
	case KUnaryOp, KMember, KAssign:
		out := node.clone()
		out.Left = rec(node.Left)
		return out
	case KTernary:
		out := node.clone()
		out.Cond = rec(node.Cond)
		out.Then = rec(node.Then)
		out.Else = rec(node.Else)
		return out
	}
	return node
}

// materializeValue lowers a node in a value position: literals become plain
// values, catalog components become validated *Element values (or nil when
// dropped), runtime expressions stay *Node.
func (c *matCtx) materializeValue(node *Node) Value {
	switch node.Kind {
	case KRef:
		return c.resolveRef(node.Name, false)
	case KStr:
		return node.Str
	case KNum:
		return node.Num
	case KBool:
		return node.Bool
	case KNull, KPh:
		return nil
	case KLit:
		return node.Lit
	case KArr:
		items := make([]Value, 0, len(node.Args))
		for _, e := range node.Args {
			// Unresolved references and dropped components are left out of
			// arrays; explicit null literals are kept (section 8.4).
			if e.Kind == KPh {
				continue
			}
			v := c.materializeValue(e)
			if v == nil && (e.Kind == KComp || e.Kind == KRef) {
				continue
			}
			items = append(items, v)
		}
		return items
	case KObj:
		o := NewObject()
		for _, e := range node.Entries {
			o.Set(e.Key, c.materializeValue(e.Value))
		}
		return o
	case KComp:
		return c.materializeComp(node)
	}
	if node.isRuntimeExpr() {
		return c.materializeExpr(node)
	}
	return node
}

func (c *matCtx) materializeComp(node *Node) Value {
	name, args := node.Name, node.Args
	if node.Fn && !c.isRuntimeCall(name) {
		c.push(name, "", issue{code: CodeUnknownFunction})
		return nil
	}
	// Query or Mutation inline in a value position (section 2.1).
	if isReservedCall(name) {
		c.push(name, "", issue{code: CodeInlineReserved})
		return nil
	}
	if c.isRuntimeCall(name) {
		if lazy := c.materializeLazyBuiltin(node, nil); lazy != nil {
			return lazy
		}
		return c.materializeCall(node, c.materializeExpr)
	}
	params, ok := c.cat.catalogParams(name)
	if !ok {
		c.push(name, "", issue{code: CodeUnknownComponent, available: c.cat.componentList()})
		return nil
	}
	props := NewObject()
	// Set when a required prop holds invalid data with no default.
	dropComponent := false
	for i := 0; i < len(params) && i < len(args); i++ {
		p := params[i]
		value := c.materializeValue(args[i])
		props.Set(p.Name, value)
		if p.Schema == nil {
			continue
		}
		next, st := c.validateSchemaValue(value, p.Schema, name, "/"+p.Name)
		if st == vInvalid {
			nv, res := resolveInvalid(p.Required, p.Default, p.HasDefault)
			switch res {
			case stillInvalid:
				dropComponent = true
			case omitValue:
				props.Delete(p.Name)
			default:
				props.Set(p.Name, nv)
			}
			continue
		}
		props.Set(p.Name, next)
	}
	if len(args) > len(params) {
		c.push(name, "", issue{code: CodeExcessArgs, declared: len(params), got: len(args)})
	}
	// Required props: fill from the default before dropping the component.
	var stillMissing []ParamDef
	for _, p := range params {
		v, present := props.Get(p.Name)
		if !p.Required || (present && v != nil) {
			continue
		}
		if p.HasDefault {
			props.Set(p.Name, p.Default)
			continue
		}
		stillMissing = append(stillMissing, p)
	}
	if len(stillMissing) > 0 {
		for _, p := range stillMissing {
			code := CodeMissingRequired
			if props.Has(p.Name) {
				code = CodeNullRequired
			}
			c.push(name, "/"+p.Name, issue{code: code, signature: buildParamsSignature(name, params)})
		}
		return nil
	}
	if dropComponent {
		return nil
	}
	return &Element{Type: name, Props: props, Partial: c.partial, ComponentID: node.ComponentID}
}
