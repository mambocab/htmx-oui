package lang

import (
	"fmt"
	"math"
)

// Port of runtime/evaluator.ts, runtime/evaluate-prop.ts and
// runtime/evaluate-tree.ts (language.md section 3).

// evalContext is upstream's EvaluationContext.
type evalContext struct {
	getState   func(name string) Value
	resolveRef func(name string) Value
	extraScope map[string]Value
	// lib supplies custom functions and actions, and bindable props.
	lib *Library
	// reportError reports a runtime error (a library function or action call that failed).
	reportError func(msg string)
}

func (c *evalContext) with(fn func(*evalContext)) *evalContext {
	cp := *c
	fn(&cp)
	return &cp
}

func (c *evalContext) report(msg string) {
	if c.reportError != nil {
		c.reportError(msg)
	}
}

// state is `extraScope?.[name] ?? getState(name)`: Undefined when the
// store has no such key.
func (c *evalContext) state(name string) Value {
	if v := orNil(c.extraScope[name]); v != nil {
		return v
	}
	if c.getState == nil {
		return Undefined
	}
	return c.getState(name)
}

func (c *evalContext) ref(name string) Value {
	if c.resolveRef == nil {
		return nil
	}
	return c.resolveRef(name)
}

// evaluate resolves an AST node to a runtime value.
func evaluate(n *Node, ctx *evalContext) Value {
	switch n.Kind {
	case KStr:
		return n.Str
	case KNum:
		return n.Num
	case KBool:
		return n.Bool
	case KNull, KPh:
		return nil
	case KLit:
		return n.Lit
	case KStateRef:
		return ctx.state(n.Name)
	case KRef, KRuntimeRef:
		return ctx.ref(n.Name)
	case KArr:
		// Note (follows the reference code): an unresolved reference (Ph) in
		// an array evaluated at runtime is kept as null, although section 8.4
		// says it is left out; materialization drops it from static arrays.
		out := make([]Value, len(n.Args))
		for i, e := range n.Args {
			out[i] = evaluate(e, ctx)
		}
		return out
	case KObj:
		o := NewObject()
		for _, e := range n.Entries {
			o.Set(e.Key, evaluate(e.Value, ctx))
		}
		return o
	case KComp:
		return evaluateComp(n, ctx)
	case KBinOp:
		return evaluateBinOp(n, ctx)
	case KUnaryOp:
		switch n.Op {
		case "!":
			return !Truthy(evaluate(n.Left, ctx))
		case "-":
			return -toNumber(evaluate(n.Left, ctx))
		}
		return nil
	case KTernary:
		if Truthy(evaluate(n.Cond, ctx)) {
			return evaluate(n.Then, ctx)
		}
		return evaluate(n.Else, ctx)
	case KMember:
		obj := evaluate(n.Left, ctx)
		if orNil(obj) == nil {
			return nil
		}
		// On an array, a field plucks from every element; length counts (section 3.3).
		if arr, ok := obj.([]Value); ok {
			if n.Name == "length" {
				return float64(len(arr))
			}
			out := make([]Value, len(arr))
			for i, item := range arr {
				// item?.[field] ?? null
				if orNil(item) != nil {
					out[i] = orNil(getField(item, n.Name))
				}
			}
			return out
		}
		return getField(obj, n.Name)
	case KIndex:
		obj := evaluate(n.Left, ctx)
		idx := evaluate(n.Right, ctx)
		if orNil(obj) == nil || orNil(idx) == nil {
			return nil
		}
		if _, ok := obj.([]Value); ok {
			return getField(obj, FormatNumber(toNumber(idx)))
		}
		return getField(obj, ToString(idx))
	case KAssign:
		return &Binding{Target: n.Name, Expr: n.Left}
	}
	return nil
}

func evaluateBinOp(n *Node, ctx *evalContext) Value {
	switch n.Op {
	case "&&":
		l := evaluate(n.Left, ctx)
		if Truthy(l) {
			return evaluate(n.Right, ctx)
		}
		return l
	case "||":
		l := evaluate(n.Left, ctx)
		if Truthy(l) {
			return l
		}
		return evaluate(n.Right, ctx)
	}
	l := evaluate(n.Left, ctx)
	r := evaluate(n.Right, ctx)
	switch n.Op {
	case "+":
		_, ls := l.(string)
		_, rs := r.(string)
		if ls || rs {
			// null and undefined join as "" (section 3.2).
			return strOrEmpty(l) + strOrEmpty(r)
		}
		return toNumber(l) + toNumber(r)
	case "-":
		return toNumber(l) - toNumber(r)
	case "*":
		return toNumber(l) * toNumber(r)
	case "/":
		// A divisor of 0 gives 0 (section 3.2).
		if toNumber(r) == 0 {
			return 0.0
		}
		return toNumber(l) / toNumber(r)
	case "%":
		if toNumber(r) == 0 {
			return 0.0
		}
		return math.Mod(toNumber(l), toNumber(r))
	case "==":
		return LooselyEqual(l, r)
	case "!=":
		return !LooselyEqual(l, r)
	case ">":
		return toNumber(l) > toNumber(r)
	case "<":
		return toNumber(l) < toNumber(r)
	case ">=":
		return toNumber(l) >= toNumber(r)
	case "<=":
		return toNumber(l) <= toNumber(r)
	}
	return nil
}

// strOrEmpty is String(v ?? "").
func strOrEmpty(v Value) string {
	if orNil(v) == nil {
		return ""
	}
	return ToString(v)
}

func evaluateComp(n *Node, ctx *evalContext) Value {
	// Built-in functions first (section 3.6); lazy ones get their args unevaluated.
	if isBuiltinFunction(n.Name) {
		if n.Name == "Each" {
			return evaluateEach(n.Args, ctx)
		}
		return callBuiltin(n.Name, evaluateArgs(n, ctx, builtinCalls[n.Name].params))
	}
	if isBuiltinStep(n.Name) {
		return evaluateActionCall(n, ctx)
	}
	if ctx.lib != nil {
		if f, ok := ctx.lib.functions[n.Name]; ok {
			return callLibFunction(f, n, ctx)
		}
		if a, ok := ctx.lib.actions[n.Name]; ok {
			// Any invalid argument gives an empty plan, a no-op, even an optional
			// one with a default (section 6.3).
			args := callArgs(n, ctx, a.params)
			if missesRequired(args, a.params) {
				return &ActionPlan{}
			}
			params, ok := checkValue(args, a.params, a.name, "", ctx, true)
			if !ok {
				return &ActionPlan{}
			}
			po, _ := params.(*Object)
			return &ActionPlan{Steps: []ActionStep{{Type: StepCustomAction, Name: a.name, Params: po}}}
		}
	}
	if n.HasMapped {
		return evaluateCompElement(n, ctx)
	}
	// An unknown component in a computed expression renders nothing.
	return nil
}

// evaluateCompElement builds an element from a component call in an
// expression. A $variable on a bindable prop becomes a binding.
func evaluateCompElement(n *Node, ctx *evalContext) *Element {
	props := NewObject()
	for _, m := range n.Mapped {
		switch {
		case m.Node.Kind == KStateRef && ctx.lib.IsBindable(n.Name, m.Name):
			props.Set(m.Name, newBinding(m.Node.Name))
		case m.Node.Kind == KStateRef:
			props.Set(m.Name, ctx.getStateRaw(m.Node.Name))
		default:
			props.Set(m.Name, evaluate(m.Node, ctx))
		}
	}
	el := &Element{Type: n.Name, Props: props, ComponentID: n.ComponentID}
	return evaluateElementInline(el, ctx)
}

// getStateOrNil is `getState(name) ?? null`.
func (c *evalContext) getStateOrNil(name string) Value {
	if c.getState == nil {
		return nil
	}
	return orNil(c.getState(name))
}

// getStateRaw is getState(name), which may be Undefined.
func (c *evalContext) getStateRaw(name string) Value {
	if c.getState == nil {
		return Undefined
	}
	return c.getState(name)
}

// evaluateArgs evaluates a call's args by name: the mapped args, or the
// positional args named by params.
func evaluateArgs(n *Node, ctx *evalContext, params []ParamDef) *Object {
	named := n.Mapped
	if !n.HasMapped {
		named = nameArgs(n.Args, params)
	}
	args := NewObject()
	for _, m := range named {
		args.Set(m.Name, evaluate(m.Node, ctx))
	}
	return args
}

// callArgs evaluates a library function's or action's args; an explicit null
// for an optional param is omitted, so its default applies.
func callArgs(n *Node, ctx *evalContext, params *Object) *Object {
	props, _ := params.Value("properties").(*Object)
	defs := make([]ParamDef, 0, props.Len())
	for _, k := range props.Keys() {
		defs = append(defs, ParamDef{Name: k})
	}
	args := evaluateArgs(n, ctx, defs)
	required := requiredSet(params)
	for _, k := range append([]string(nil), args.Keys()...) {
		if args.Value(k) == nil && !required[k] {
			args.Delete(k)
		}
	}
	return args
}

func requiredSet(schema *Object) map[string]bool {
	out := map[string]bool{}
	if req, ok := schema.Value("required").([]Value); ok {
		for _, r := range req {
			if s, ok := r.(string); ok {
				out[s] = true
			}
		}
	}
	return out
}

// missesRequired: a required arg that is null with no default makes the call
// null (or the action a no-op) with no error (section 3.6).
func missesRequired(args *Object, params *Object) bool {
	props, _ := params.Value("properties").(*Object)
	if req, ok := params.Value("required").([]Value); ok {
		for _, r := range req {
			key, _ := r.(string)
			if orNil(args.Value(key)) == nil {
				if _, hasDef := schemaDefault(props.Value(key)); !hasDef {
					return true
				}
			}
		}
	}
	return false
}

// checkValue validates a runtime value against a schema, reporting each
// problem as "@Name: message". strict makes any reported error invalid.
func checkValue(value Value, schema Value, name, path string, ctx *evalContext, strict bool) (Value, bool) {
	mc := &matCtx{partial: false}
	checked, st := mc.validateSchemaValue(value, schema, name, path)
	for _, e := range mc.errors {
		ctx.report("@" + name + ": " + e.Message)
	}
	if st == vInvalid || (strict && len(mc.errors) > 0) {
		return nil, false
	}
	return checked, true
}

// callLibFunction runs a library function (section 3.6).
func callLibFunction(f *funcDef, n *Node, ctx *evalContext) (result Value) {
	raw := callArgs(n, ctx, f.params)
	if missesRequired(raw, f.params) {
		return nil
	}
	checked, ok := checkValue(raw, f.params, f.name, "", ctx, false)
	if !ok {
		return nil
	}
	args, _ := checked.(*Object)
	if args == nil {
		args = NewObject()
	}
	if f.impl == nil {
		ctx.report("@" + f.name + " threw: no implementation is registered for @" + f.name)
		return nil
	}
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("%v", r)
			}
		}()
		var out any
		out, err = f.impl(args)
		result = FromGo(out)
	}()
	if err != nil {
		ctx.report("@" + f.name + " threw: " + err.Error())
		return nil
	}
	if !f.hasRet {
		return result
	}
	checkedRes, ok := checkValue(result, f.returns, f.name, "/returns", ctx, false)
	if !ok {
		return nil
	}
	return orNil(checkedRes)
}

// evaluateActionCall: a step call is a one-step plan, an invalid step an
// empty plan; Action([...]) flattens its list (section 6.3).
func evaluateActionCall(n *Node, ctx *evalContext) *ActionPlan {
	switch n.Name {
	case "Action":
		var list Value = []Value{}
		if len(n.Args) > 0 {
			list = evaluate(n.Args[0], ctx)
		}
		arr, _ := list.([]Value)
		return flattenPlans(arr)
	case "ToAssistant":
		args := evaluateArgs(n, ctx, builtinCalls[n.Name].params)
		step := ActionStep{Type: StepContinueConversation, Message: strOrEmpty(args.Value("message"))}
		// The context may be any value and passes through unchanged; null means none.
		if c := orNil(args.Value("context")); c != nil {
			step.Context, step.HasContext = c, true
		}
		return &ActionPlan{Steps: []ActionStep{step}}
	case "OpenUrl":
		args := evaluateArgs(n, ctx, builtinCalls[n.Name].params)
		return &ActionPlan{Steps: []ActionStep{{Type: StepOpenURL, URL: strOrEmpty(args.Value("url"))}}}
	}
	if step, ok := evaluateLazyStep(n.Name, n.Args); ok {
		return &ActionPlan{Steps: []ActionStep{step}}
	}
	return &ActionPlan{}
}

// evaluateLazyStep builds @Run, @Set and @Reset, which name their targets
// instead of evaluating them.
func evaluateLazyStep(name string, args []*Node) (ActionStep, bool) {
	switch name {
	case "Run":
		if len(args) == 0 || args[0].Kind != KRuntimeRef {
			return ActionStep{}, false
		}
		return ActionStep{Type: StepRun, StatementID: args[0].Name, RefType: args[0].RefType}, true
	case "Set":
		if len(args) < 2 || args[0].Kind != KStateRef {
			return ActionStep{}, false
		}
		return ActionStep{Type: StepSet, Target: args[0].Name, ValueAST: args[1]}, true
	case "Reset":
		var targets []string
		for _, a := range args {
			if a.Kind == KStateRef {
				targets = append(targets, a.Name)
			}
		}
		if len(targets) == 0 {
			return ActionStep{}, false
		}
		return ActionStep{Type: StepReset, Targets: targets}, true
	}
	return ActionStep{}, false
}

// flattenPlans joins plans (and stray step objects from data) into one plan.
// Other values are dropped, and custom action steps read from data are
// dropped too, so data cannot pose as a custom action.
func flattenPlans(values []Value) *ActionPlan {
	plan := &ActionPlan{}
	for _, v := range values {
		switch x := v.(type) {
		case *ActionPlan:
			plan.Steps = append(plan.Steps, x.Steps...)
		case *Object:
			if p, ok := planFromData(x); ok {
				plan.Steps = append(plan.Steps, p.Steps...)
			} else if x.Has("type") {
				if s, ok := stepFromData(x); ok {
					plan.Steps = append(plan.Steps, s)
				}
			}
		}
	}
	return plan
}

// planFromData reads a legacy `{steps: [...]}` object as a plan (upstream
// duck-types any object with a steps array as an ActionPlan).
func planFromData(o *Object) (*ActionPlan, bool) {
	steps, ok := o.Value("steps").([]Value)
	if !ok {
		return nil, false
	}
	plan := &ActionPlan{}
	for _, s := range steps {
		if so, ok := s.(*Object); ok {
			if step, ok := stepFromData(so); ok {
				plan.Steps = append(plan.Steps, step)
			}
		}
	}
	return plan, true
}

// stepFromData reads a step object written as data. Custom action steps are
// refused: only a real call makes one.
func stepFromData(o *Object) (ActionStep, bool) {
	t := o.Value("type")
	ts, ok := t.(string)
	if !ok {
		ts = ToString(t)
	}
	if ts == StepCustomAction {
		return ActionStep{}, false
	}
	str := func(k string) string {
		v := o.Value(k)
		if s, ok := v.(string); ok {
			return s
		}
		return strOrEmpty(v)
	}
	step := ActionStep{Type: ts}
	switch ts {
	case StepRun:
		step.StatementID, step.RefType = str("statementId"), str("refType")
	case StepContinueConversation:
		step.Message = str("message")
		if c, ok := o.Get("context"); ok && !IsUndefined(c) {
			step.Context, step.HasContext = c, true
		}
	case StepOpenURL:
		step.URL = str("url")
	case StepSet:
		step.Target = str("target")
		if o.Has("valueAST") {
			// Data is not an expression: evaluating it gives nothing.
			step.ValueAST = nullNode
		}
	case StepReset:
		if ts, ok := o.Value("targets").([]Value); ok {
			for _, t := range ts {
				step.Targets = append(step.Targets, ToString(t))
			}
		}
	}
	return step, true
}

// substituteRef replaces references to an @Each loop variable with the
// element's value, so deferred expressions (action steps) capture it (section 3.5).
func substituteRef(n *Node, varName string, value Value) *Node {
	sub := func(x *Node) *Node { return substituteRef(x, varName, value) }
	switch n.Kind {
	case KRef:
		if n.Name == varName {
			return toLiteralAST(value)
		}
		return n
	case KMember:
		obj := sub(n.Left)
		if obj.Kind == KObj {
			for _, e := range obj.Entries {
				if e.Key == n.Name {
					return e.Value
				}
			}
		}
		out := n.clone()
		out.Left = obj
		return out
	case KIndex, KBinOp:
		out := n.clone()
		out.Left, out.Right = sub(n.Left), sub(n.Right)
		return out
	case KUnaryOp, KAssign:
		out := n.clone()
		out.Left = sub(n.Left)
		return out
	case KTernary:
		out := n.clone()
		out.Cond, out.Then, out.Else = sub(n.Cond), sub(n.Then), sub(n.Else)
		return out
	case KArr, KComp:
		out := n.clone()
		out.Args = make([]*Node, len(n.Args))
		for i, a := range n.Args {
			out.Args[i] = sub(a)
		}
		if n.HasMapped {
			out.Mapped = make([]NamedNode, len(n.Mapped))
			for i, m := range n.Mapped {
				out.Mapped[i] = NamedNode{m.Name, sub(m.Node)}
			}
		}
		return out
	case KObj:
		out := n.clone()
		out.Entries = make([]ObjEntry, len(n.Entries))
		for i, e := range n.Entries {
			out.Entries[i] = ObjEntry{e.Key, sub(e.Value)}
		}
		return out
	}
	return n
}

// evaluateEach is @Each(array, varName, template).
func evaluateEach(args []*Node, ctx *evalContext) Value {
	if len(args) < 3 {
		return []Value{}
	}
	arr, ok := evaluate(args[0], ctx).([]Value)
	if !ok {
		return []Value{}
	}
	varName := ""
	switch args[1].Kind {
	case KRef:
		varName = args[1].Name
	case KStr:
		varName = args[1].Str
	}
	if varName == "" {
		return []Value{}
	}
	template := args[2]
	out := make([]Value, len(arr))
	for i, item := range arr {
		item := item
		substituted := substituteRef(template, varName, item)
		child := ctx.with(func(c *evalContext) {
			parent := ctx.resolveRef
			c.resolveRef = func(name string) Value {
				if name == varName {
					return item
				}
				if parent == nil {
					return nil
				}
				return parent(name)
			}
		})
		res := evaluate(substituted, child)
		if el, ok := res.(*Element); ok {
			res = evaluateElementInline(el, child)
		}
		out[i] = res
	}
	return out
}

// Prop evaluation follows (port of evaluate-prop.ts).

// evaluateElementInline evaluates an element's props in an expression context.
func evaluateElementInline(el *Element, ctx *evalContext) *Element {
	out := &Element{Type: el.Type, StatementID: el.StatementID, ComponentID: el.ComponentID, Partial: el.Partial, Props: NewObject()}
	for _, k := range el.Props.Keys() {
		out.Props.Set(k, evalPropCore(el.Props.Value(k), ctx, ctx.lib.IsBindable(el.Type, k), func(e *Element) *Element {
			return evaluateElementInline(e, ctx)
		}))
	}
	return out
}

// evalPropCore evaluates one prop value: AST nodes, bindings, nested
// elements, arrays, plans and plain data.
func evalPropCore(v Value, ctx *evalContext, bindable bool, recurseEl func(*Element) *Element) Value {
	switch x := v.(type) {
	case nil, bool, float64, string:
		return v
	case *Binding:
		if bindable {
			return x
		}
		return ctx.getStateOrNil(x.Target)
	case *Node:
		if x.Kind == KStateRef && bindable {
			return newBinding(x.Name)
		}
		res := evaluate(x, ctx)
		switch r := res.(type) {
		case *Element:
			return recurseEl(r)
		case []Value:
			out := make([]Value, len(r))
			for i, item := range r {
				if el, ok := item.(*Element); ok {
					out[i] = recurseEl(el)
				} else {
					out[i] = item
				}
			}
			return out
		case *Binding:
			if !bindable {
				return ctx.getStateOrNil(r.Target)
			}
		case *Object:
			if p, ok := planFromData(r); ok {
				return p
			}
		}
		return res
	case []Value:
		out := make([]Value, len(x))
		for i, e := range x {
			out[i] = evalPropCore(e, ctx, bindable, recurseEl)
		}
		return out
	case *Element:
		return recurseEl(x)
	case *ActionPlan:
		return x
	case *Object:
		if p, ok := planFromData(x); ok {
			return p
		}
		out := NewObject()
		for _, k := range x.Keys() {
			out.Set(k, evalPropCore(x.Value(k), ctx, bindable, recurseEl))
		}
		return out
	}
	return v
}

// treeEval evaluates a materialized tree, collecting runtime errors.
type treeEval struct {
	ctx    *evalContext
	errors []Error
}

// evaluateElementProps evaluates all props of an element; failures are
// reported as runtime-error on the element (section 8.2).
func (t *treeEval) evaluateElementProps(el *Element) *Element {
	out := &Element{Type: el.Type, StatementID: el.StatementID, ComponentID: el.ComponentID, Partial: el.Partial, Props: NewObject()}
	key := ""
	report := func(msg string) {
		t.errors = append(t.errors, Error{
			Source:      SourceRuntime,
			Code:        CodeRuntimeError,
			Component:   el.Type,
			StatementID: el.StatementID,
			Message:     fmt.Sprintf(`Evaluating prop "%s" on %s failed: %s`, key, el.Type, msg),
			Hint:        fmt.Sprintf(`Check the expression used for prop "%s"`, key),
		})
	}
	ctx := t.ctx.with(func(c *evalContext) { c.reportError = report })
	for _, k := range el.Props.Keys() {
		key = k
		v := el.Props.Value(k)
		func() {
			defer func() {
				if r := recover(); r != nil {
					out.Props.Set(k, nil)
					report(fmt.Sprint(r))
				}
			}()
			out.Props.Set(k, evalPropCore(v, ctx, ctx.lib.IsBindable(el.Type, k), t.evaluateElementProps))
		}()
	}
	return out
}

// evaluateRoot evaluates the entry, or the component a runtime entry picks.
func (t *treeEval) evaluateRoot(p *Program) *Element {
	if p.Root != nil {
		return t.evaluateElementProps(p.Root)
	}
	if p.RootExpr == nil {
		return nil
	}
	if el, ok := evaluate(p.RootExpr, t.ctx).(*Element); ok {
		return t.evaluateElementProps(el)
	}
	t.errors = append(t.errors, Error{
		Source:      SourceRuntime,
		Code:        CodeNoRoot,
		StatementID: "root",
		Message:     "root does not evaluate to a component",
	})
	return nil
}
