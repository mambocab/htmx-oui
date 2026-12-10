package lang

import (
	"context"
	"fmt"
	"regexp"
	"sync"
)

// Port of runtime/renderer/{runtime,actions,state,errors}.ts: one Runtime
// per rendered message (or page view). It owns the store, the query
// manager, the parse of the response and the error report. A Runtime is
// safe for concurrent use.

// Runtime runs one program: state, bindings, form fields, queries,
// mutations and actions.
type Runtime struct {
	mu     sync.Mutex
	lib    *Library
	store  *Store
	qm     *queryManager
	parser *StreamParser
	ctx    *evalContext

	program    *Program
	source     string // the program text (message markers stripped)
	parseError *Error
	// inputStreaming is the caller's streaming flag; blocked also covers a
	// framed response that is not complete yet (what components see as
	// streaming); bundleBlocked makes actions no-ops.
	inputStreaming bool
	blocked        bool
	bundleBlocked  bool

	initialState  *Object
	initKey       string
	initializing  bool
	runtimeErrors []Error
	lastErrorKey  string
	validators    map[string]*FieldValidator

	listeners      []func()
	stateListeners []func(*Object)
	dirty          bool // something changed: notify listeners
	stateDirty     bool // a user-visible state change: notify state listeners
	closed         bool
}

// NewRuntime returns a runtime for a library. tools may be nil (no tool
// provider: queries show their defaults and mutations fail).
func NewRuntime(lib *Library, tools *Tools) *Runtime {
	rt := &Runtime{
		lib:        lib,
		store:      NewStore(),
		parser:     NewStreamParser(lib),
		validators: map[string]*FieldValidator{},
		initKey:    "\x00",
	}
	rt.qm = newQueryManager(&rt.mu, tools, func() { rt.dirty = true })
	rt.qm.flush = rt.flush
	rt.ctx = &evalContext{
		lib: lib,
		getState: func(name string) Value {
			// Undefined for a key the store doesn't have, as Map.get gives.
			v, ok := rt.store.Lookup(name)
			if !ok {
				return Undefined
			}
			return unwrapFieldValue(v)
		},
		resolveRef: func(name string) Value {
			if r, ok := rt.qm.getMutationResult(name); ok {
				return r
			}
			return rt.qm.getResult(name)
		},
	}
	return rt
}

// Library returns the runtime's library.
func (rt *Runtime) Library() *Library { return rt.lib }

// OnChange registers a listener called after state or query results change
// (fetches finish on other goroutines). Listeners run without the lock held.
func (rt *Runtime) OnChange(fn func()) {
	rt.mu.Lock()
	rt.listeners = append(rt.listeners, fn)
	rt.mu.Unlock()
}

// OnStateUpdate registers a listener for state changes made after the
// program is set up (user input, actions); declared defaults and restored
// state do not fire it. It receives a store snapshot, for persisting.
func (rt *Runtime) OnStateUpdate(fn func(state *Object)) {
	rt.mu.Lock()
	rt.stateListeners = append(rt.stateListeners, fn)
	rt.mu.Unlock()
}

// flush delivers pending notifications; call without the lock held.
func (rt *Runtime) flush() {
	rt.mu.Lock()
	dirty, stateDirty := rt.dirty, rt.stateDirty
	rt.dirty, rt.stateDirty = false, false
	ls := append([]func(){}, rt.listeners...)
	sls := append([]func(*Object){}, rt.stateListeners...)
	var snap *Object
	if stateDirty {
		snap = rt.store.Snapshot()
	}
	rt.mu.Unlock()
	if stateDirty {
		for _, fn := range sls {
			fn(snap)
		}
	}
	if dirty || stateDirty {
		for _, fn := range ls {
			fn()
		}
	}
}

// setStore writes the store as a user change (lock held).
func (rt *Runtime) setStore(name string, v Value, pristine bool) {
	if rt.store.Set(name, v, pristine) {
		rt.dirty = true
		if !rt.initializing {
			rt.stateDirty = true
		}
	}
}

var contentLine = regexp.MustCompile(`(?m)^\]\]>openui:content(?:\?.*)?\r?$(\n?)`)

// SetSource sets the response text, which may be a stored message with
// marker lines (prompt.md section 7), and parses it. Call it again with the
// longer text as a response streams, and with streaming false at the end.
// While streaming, errors are not reported and queries are not run.
func (rt *Runtime) SetSource(raw string, streaming bool) *Program {
	// A framed response (one with a content line) is complete at its end line.
	m := contentLine.FindStringSubmatch(raw)
	framed := m != nil && (!streaming || m[1] == "\n")
	msg := ParseMessage(raw, streaming)
	isBundle := framed || msg.End
	complete := !isBundle || msg.End || !streaming || !framed
	blocked := streaming || !complete
	rt.mu.Lock()
	rt.inputStreaming = streaming
	rt.blocked = blocked
	rt.bundleBlocked = isBundle && blocked
	rt.source = msg.Content
	rt.parseError = nil
	var p *Program
	if msg.Content != "" {
		p = rt.parseLocked(msg.Content, !streaming)
	}
	rt.program = p
	rt.commitLocked()
	rt.mu.Unlock()
	rt.flush()
	return p
}

func (rt *Runtime) parseLocked(text string, complete bool) (p *Program) {
	defer func() {
		if r := recover(); r != nil {
			rt.parseError = &Error{
				Source:  SourceParser,
				Code:    CodeParseException,
				Message: fmt.Sprintf("Parser crashed: %v", r),
				Hint:    "The response may contain syntax the parser cannot handle",
			}
			rt.parser = NewStreamParser(rt.lib)
			p = nil
		}
	}()
	return rt.parser.Set(text, complete)
}

// SetProgram sets an already parsed program (no message markers).
// streaming reports that more text is coming.
func (rt *Runtime) SetProgram(p *Program, streaming bool) {
	rt.mu.Lock()
	rt.inputStreaming, rt.blocked, rt.bundleBlocked = streaming, streaming, false
	rt.parseError = nil
	rt.program = p
	rt.source = ""
	if p != nil {
		rt.source = p.Source
	}
	rt.commitLocked()
	rt.mu.Unlock()
	rt.flush()
}

// Program returns the current parse result (nil before any program).
func (rt *Runtime) Program() *Program {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.program
}

// SetInitialState restores saved state: "$"-keys are $variables (they win
// over declared defaults), other keys are form state stored as they are.
// Nothing it stores fires OnStateUpdate: lang-core's runtime
// (createStoreLifecycle.initialize) raises its initializing flag before it
// stores any key. (react-lang's useOpenUIState stores the form-state keys
// before raising it, so there a later initialState change fires
// onStateUpdate; this port follows lang-core.)
func (rt *Runtime) SetInitialState(state *Object) {
	rt.mu.Lock()
	rt.initialState = state
	rt.commitLocked()
	rt.mu.Unlock()
	rt.flush()
}

// commitLocked adopts declarations and initial state, then (when not
// streaming) syncs queries and mutations.
func (rt *Runtime) commitLocked() {
	if rt.closed {
		return
	}
	var decls *Object
	if rt.program != nil {
		decls = rt.program.StateDeclarations
	}
	if decls != nil || rt.initialState != nil {
		key := JSONString(decls) + "::" + JSONString(rt.initialState)
		if key != rt.initKey {
			rt.initKey = key
			rt.initializing = true
			persisted := NewObject()
			if rt.initialState != nil {
				for _, k := range rt.initialState.Keys() {
					v := rt.initialState.Value(k)
					if len(k) > 0 && k[0] == '$' {
						persisted.Set(k, v)
					} else {
						rt.setStore(k, v, false)
					}
				}
			}
			if rt.store.Initialize(decls, persisted) {
				rt.dirty = true
			}
			rt.initializing = false
		}
	}
	if rt.blocked {
		return
	}
	rt.syncQueriesLocked()
	var nodes []mutationNode
	if rt.program != nil {
		for _, mn := range rt.program.Mutations {
			name := ""
			if mn.ToolAST != nil {
				if v := evaluate(mn.ToolAST, rt.ctx); v != nil {
					name = ToString(v)
				}
			}
			nodes = append(nodes, mutationNode{statementID: mn.StatementID, toolName: name})
		}
	}
	rt.qm.registerMutations(nodes)
}

// syncQueriesLocked evaluates the queries again with the current state; a
// changed key fetches (section 6.1). Always called, so removed queries go.
func (rt *Runtime) syncQueriesLocked() {
	if rt.blocked || rt.closed {
		return
	}
	var stmts []QueryStatement
	if rt.program != nil {
		stmts = rt.program.Queries
	}
	rt.qm.evaluateStatements(stmts, rt.ctx)
}

// afterStateChangeLocked re-runs what reads state: the queries.
func (rt *Runtime) afterStateChangeLocked() {
	if rt.dirty {
		rt.syncQueriesLocked()
	}
}

// Rendered is an evaluated program, ready to render.
type Rendered struct {
	// Root is the evaluated tree: props hold plain values, nested elements,
	// *ActionPlan and *Binding values. Nil when there is nothing to show.
	Root *Element
	// Errors is the current error report (section 8.3); empty while streaming.
	Errors []Error
	// Loading reports a query waiting for its result.
	Loading bool
	// QueryErrors are the failed queries: their fallback values are not current data.
	QueryErrors []Error
	// Streaming is set while more text is coming: components should not
	// accept input yet.
	Streaming bool
}

// Evaluate evaluates the program with the current state and query results.
func (rt *Runtime) Evaluate() *Rendered {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := &Rendered{Streaming: rt.blocked}
	p := rt.program
	if p != nil && (p.Root != nil || p.RootExpr != nil) {
		te := &treeEval{ctx: rt.ctx}
		func() {
			defer func() {
				if r := recover(); r != nil {
					te.errors = append(te.errors, Error{Source: SourceRuntime, Code: CodeRuntimeError, Message: fmt.Sprintf("Prop evaluation failed: %v", r)})
				}
			}()
			out.Root = te.evaluateRoot(p)
		}()
		rt.runtimeErrors = te.errors
	}
	out.Loading = len(rt.qm.loadingIDs()) > 0 || (rt.inputStreaming && rt.bundleBlocked && p != nil && len(p.Queries) > 0)
	for _, e := range rt.qm.errors() {
		if e.Source == SourceQuery {
			out.QueryErrors = append(out.QueryErrors, e)
		}
	}
	out.Errors = rt.errorsLocked()
	return out
}

// Errors returns the current error report (language.md section 8.3): the
// parse failure, parser errors with hints, runtime errors from the last
// Evaluate, then query and mutation errors. It is empty while streaming.
func (rt *Runtime) Errors() []Error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.errorsLocked()
}

// ErrorsChanged returns the error report and whether it differs from the
// one the last call returned (upstream delivers onError only on change).
func (rt *Runtime) ErrorsChanged() ([]Error, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	errs := rt.errorsLocked()
	key := JSONString(FromGo(errs))
	if key == rt.lastErrorKey {
		return errs, false
	}
	rt.lastErrorKey = key
	return errs, true
}

func (rt *Runtime) errorsLocked() []Error {
	errs := []Error{}
	if rt.inputStreaming {
		return errs
	}
	if rt.parseError != nil {
		errs = append(errs, *rt.parseError)
	}
	p := rt.program
	if rt.source != "" && (p == nil || p.Meta.StatementCount == 0) && rt.parseError == nil {
		root := rt.lib.rootName()
		if root == "" {
			root = "Root"
		}
		errs = append(errs, Error{
			Source:  SourceParser,
			Code:    CodeParseFailed,
			Message: "Response could not be parsed as valid openui-lang",
			Hint:    "The entire response must be valid openui-lang code starting with root = " + root + "(...)",
		})
	}
	if p != nil {
		errs = append(errs, p.Errors()...)
	}
	errs = append(errs, rt.runtimeErrors...)
	errs = append(errs, rt.qm.errors()...)
	return errs
}

// Retry refetches the failed queries.
func (rt *Runtime) Retry() {
	rt.mu.Lock()
	if !rt.bundleBlocked {
		var ids []string
		for _, e := range rt.qm.errors() {
			if e.Source == SourceQuery {
				ids = append(ids, e.StatementID)
			}
		}
		if len(ids) > 0 {
			rt.qm.invalidate(ids)
		}
	}
	rt.mu.Unlock()
	rt.flush()
}

// RefetchTools refetches the queries that call one of the named tools (all
// queries when names is empty), as @Run does: the tools behind them changed.
func (rt *Runtime) RefetchTools(names []string) {
	rt.mu.Lock()
	if !rt.bundleBlocked && !rt.closed {
		want := map[string]bool{}
		for _, n := range names {
			want[n] = true
		}
		var ids []string
		for _, sid := range rt.qm.qOrder {
			if q := rt.qm.queries[sid]; q != nil && (len(names) == 0 || want[q.toolName]) {
				ids = append(ids, sid)
			}
		}
		if len(ids) > 0 {
			rt.qm.invalidate(ids)
		}
	}
	rt.mu.Unlock()
	rt.flush()
}

// Wait blocks until no fetch or mutation is in flight, or ctx ends.
func (rt *Runtime) Wait(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() {
		rt.mu.Lock()
		rt.qm.cond.Broadcast()
		rt.mu.Unlock()
	})
	defer stop()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for rt.qm.inflight > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		rt.qm.cond.Wait()
	}
	return nil
}

// Close stops refresh timers and ignores fetches still in flight.
func (rt *Runtime) Close() {
	rt.mu.Lock()
	rt.closed = true
	rt.qm.dispose()
	rt.mu.Unlock()
}

// State returns a store value as stored (a form field keeps its
// {value, componentType} wrapper; a value may be Undefined).
func (rt *Runtime) State(name string) Value {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.store.Get(name)
}

// Snapshot returns a copy of the whole store.
func (rt *Runtime) Snapshot() *Object {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.store.Snapshot()
}

// SetState sets a $variable (or any store key) as a user change.
func (rt *Runtime) SetState(name string, v Value) {
	rt.mu.Lock()
	rt.setStore(name, v, false)
	rt.afterStateChangeLocked()
	rt.mu.Unlock()
	rt.flush()
}

// SetBinding writes user input through a binding (section 5.2): the
// binding's expression is evaluated with `$value` set to the input, and the
// result is stored in the bound $variable.
func (rt *Runtime) SetBinding(b *Binding, value Value) {
	if b == nil {
		return
	}
	rt.mu.Lock()
	next := value // the plain `$value` expression stores the input as is, even Undefined
	if b.Expr != nil && !(b.Expr.Kind == KStateRef && b.Expr.Name == "$value") {
		ctx := rt.ctx.with(func(c *evalContext) { c.extraScope = map[string]Value{"$value": orNil(value)} })
		next = evaluate(b.Expr, ctx)
	}
	rt.setStore(b.Target, next, false)
	rt.afterStateChangeLocked()
	rt.mu.Unlock()
	rt.flush()
}

// FieldValue reads a form field (section 5.3): from the named form's state
// object, or a page-level key when formName is "". The wrapper is unwrapped.
// ok is false when the value is undefined (upstream getFieldValue returns
// undefined): no key, or a field cleared to Undefined; v is then nil.
func (rt *Runtime) FieldValue(formName, name string) (v Value, ok bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.fieldValueLocked(formName, name)
}

func (rt *Runtime) fieldValueLocked(formName, name string) (Value, bool) {
	var raw Value
	var ok bool
	if formName == "" {
		raw, ok = rt.store.Lookup(name)
	} else if form, isObj := rt.store.Get(formName).(*Object); isObj {
		raw, ok = form.Get(name)
	}
	v := unwrapFieldValue(raw)
	if !ok || IsUndefined(v) {
		return nil, false
	}
	return v, true
}

// SetFieldValue writes a form field as {value, componentType}: under the
// form's name when formName is set, else as a page-level key. An empty
// componentType is stored as Undefined (upstream passes undefined, so the
// key is absent from JSON), and value may be Undefined (a cleared field).
func (rt *Runtime) SetFieldValue(formName, componentType, name string, value Value) {
	rt.mu.Lock()
	rt.setFieldLocked(formName, componentType, name, value)
	rt.afterStateChangeLocked()
	rt.mu.Unlock()
	rt.flush()
}

func (rt *Runtime) setFieldLocked(formName, componentType, name string, value Value) {
	ct := Undefined
	if componentType != "" {
		ct = componentType
	}
	wrapped := ObjectOf("value", value, "componentType", ct)
	if formName == "" {
		rt.setStore(name, wrapped, false)
		return
	}
	form := NewObject()
	if cur, ok := rt.store.Get(formName).(*Object); ok {
		form = cur.Clone()
	}
	form.Set(name, wrapped)
	rt.setStore(formName, form, false)
}

// ApplyDefault stores a component's default value once the response is
// complete, unless the field already has a value. It does not fire
// OnStateUpdate listeners.
func (rt *Runtime) ApplyDefault(formName, componentType, name string, defaultValue Value) {
	rt.mu.Lock()
	if _, has := rt.fieldValueLocked(formName, name); !rt.blocked && !has && defaultValue != nil {
		rt.initializing = true
		rt.setFieldLocked(formName, componentType, name, defaultValue)
		rt.initializing = false
		rt.afterStateChangeLocked()
	}
	rt.mu.Unlock()
	rt.flush()
}

// Field is a resolved bindable prop (upstream StateField).
type Field struct {
	Name string
	// Value is the bound variable's value, or the form field's value, or the prop value.
	Value Value
	// Binding is set when the prop is bound to a $variable; write with SetBinding.
	Binding *Binding
}

// ResolveField resolves a bindable prop for a component named name inside
// form formName ("" outside forms): a *Binding reads its $variable; any
// other value is the field's stored value when it has one, else the prop.
func (rt *Runtime) ResolveField(formName, name string, prop Value) Field {
	if b, ok := prop.(*Binding); ok {
		return Field{Name: name, Value: orNil(rt.State(b.Target)), Binding: b}
	}
	if v, ok := rt.FieldValue(formName, name); ok && v != nil {
		return Field{Name: name, Value: v}
	}
	return Field{Name: name, Value: prop}
}

// SetField writes user input for a field ResolveField returned: through the
// binding, or as a form field.
func (rt *Runtime) SetField(formName, componentType string, f Field, value Value) {
	if f.Binding != nil {
		rt.SetBinding(f.Binding, value)
		return
	}
	rt.SetFieldValue(formName, componentType, f.Name, value)
}

// FormValidator returns the validator of a form ("" for page-level fields),
// creating it on first use.
func (rt *Runtime) FormValidator(formName string) *FieldValidator {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	v := rt.validators[formName]
	if v == nil {
		v = NewFieldValidator()
		rt.validators[formName] = v
	}
	return v
}

// formPayloadLocked is the formState an event carries: {formName: state}
// for a form with state, else the whole store.
func (rt *Runtime) formPayloadLocked(formName string) *Object {
	if formName != "" {
		if raw, ok := rt.store.Get(formName).(*Object); ok {
			return ObjectOf(formName, raw.Clone())
		}
	}
	return rt.store.Snapshot()
}
