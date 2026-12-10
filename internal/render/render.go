// Package render turns an evaluated OpenUI tree into HTML that matches upstream's React DOM.
//
// Component renderers mirror the upstream React components one to one (ADR 0003). The Ctx a
// renderer receives mirrors react-lang's hooks: useFormName, useIsStreaming, useStateField,
// useTriggerAction, useFormValidation, useSetDefaultValue. Where a React component attaches an
// event handler, a Go renderer registers a handler closure with Ctx.On; the HTML carries only an
// opaque handler id, and the browser posts {id, event, value} back to the session, which runs the
// closure (ADR 0002). So component logic such as "a primary Button validates its form before a
// ToAssistant" stays in Go, next to the markup it belongs to, exactly as upstream has it.
package render

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// Host is what renderers need from the runtime session. It mirrors react-lang's context.
type Host interface {
	Streaming() bool
	QueryLoading() bool

	// Form fields (react-lang getFieldValue / setFieldValue). form is "" outside a Form.
	GetFieldValue(form, name string) lang.Value
	SetFieldValue(form, componentType, name string, value lang.Value, save bool)
	// StateField resolves useStateField(name, value): a *lang.Binding value reads and writes the
	// state store, anything else reads and writes the form field.
	StateFieldValue(form, name string, value lang.Value) lang.Value
	SetStateField(form, name string, prop, value lang.Value, componentType string)

	// Form validation (react-lang useFormValidation). Rules are upstream's parsed rules.
	RegisterValidation(form, name string, rules lang.Value)
	// RegisterValidationFunc is RegisterValidation with the component's own getValue (upstream
	// registerField(name, rules, getValue)): a $binding field reads its variable, Chips and
	// OptionCards normalize their selection.
	RegisterValidationFunc(form, name string, rules lang.Value, getValue func() lang.Value)
	ValidateField(form, name string, value lang.Value, rules lang.Value) bool
	ValidateForm(form string) bool
	ClearFieldError(form, name string)
	FieldError(form, name string) string

	// TriggerAction is react-lang's triggerAction(userMessage, formName, plan).
	TriggerAction(userMessage, form string, plan *lang.ActionPlan)
	// TriggerActionValue is triggerAction with any action value: an ActionPlan, or a legacy
	// action object ({type?, params?, url?, context?}) as card blocks build with item context.
	TriggerActionValue(userMessage, form string, action lang.Value)

	// Text runs the embedded upstream text pipeline (ADR 0005): leaf is an upstream component
	// name (MarkDownRenderer, InlineMarkdownRenderer, CodeBlock, ...), props its React props.
	// The result is trusted HTML. An error (a JS exception or timeout) renders nothing and is
	// reported with the render's errors (Result.Errors).
	Text(leaf string, props any, env *TextEnv) (string, error)

	// UIState is client-local state that upstream keeps in React useState (selected tab, open
	// accordion items...). The browser reports changes; renderers read the last known value so
	// a re-render keeps it. ok is false when the browser hasn't set it.
	UIState(key string) (v string, ok bool)
	SetUIState(key, v string)
}

// Mounter is implemented by hosts that track component instances (React mount identity). Mount
// is called for every element rendered, before its renderer runs, with the element's path and
// type, and returns the instance's mount sequence: the same number while a component of that
// type stays rendered at that path, a new one when it is (re)mounted. A host should drop the
// client state of a path (and its subtree) whose type changed before returning.
type Mounter interface {
	Mount(path, componentType string) uint64
}

// LastValider is implemented by hosts that keep, per mounted instance, the last element that
// rendered without a panic: upstream's ElementErrorBoundary renders its lastValidChildren when
// a render throws, so a component that breaks mid-stream keeps showing its last good props.
type LastValider interface {
	LastValid(path string, seq uint64) *lang.Element
	SetLastValid(path string, seq uint64, el *lang.Element)
}

// Event is what the browser posts for a handler.
type Event struct {
	Kind  string // click, change, input, blur, focus, submit, keydown, ui
	Value lang.Value
	Data  map[string]string
}

// Handler runs on the server when the browser posts an event for it.
type Handler func(ev Event)

// Registry holds the handlers of one render, by id.
type Registry struct {
	handlers map[string]map[string]Handler
	ident    map[string]string
}

// Identity describes the component that registered handler id: its type, form and field name.
// A field edit posted against an older render is applied only while the identity at the id is
// unchanged.
func (r *Registry) Identity(id string) string {
	if r == nil {
		return ""
	}
	return r.ident[id]
}

// Lookup returns the handler for id and event kind.
func (r *Registry) Lookup(id, kind string) Handler {
	if r == nil || r.handlers == nil {
		return nil
	}
	return r.handlers[id][kind]
}

// Ctx is the per-node render context.
type Ctx struct {
	host     Host
	lib      *Library
	reg      *Registry
	form     string
	inForm   bool
	path     string
	counters map[string]int
	frame    *frame
	ctxvals  map[string]any
	// the enclosing element: its path (instance), type, field name and statement id
	inst, elType, elName, stmt string
}

// With returns a context carrying a React-context-like value for the subtree (for example the
// FormControl context that Input reads for hasError).
func (c *Ctx) With(key string, v any) *Ctx {
	cc := *c
	cc.ctxvals = make(map[string]any, len(c.ctxvals)+1)
	for k, x := range c.ctxvals {
		cc.ctxvals[k] = x
	}
	cc.ctxvals[key] = v
	return &cc
}

// Value reads a context value set by an ancestor with With, or nil.
func (c *Ctx) Value(key string) any { return c.ctxvals[key] }

type frame struct {
	needCharts bool
	// standalone: a page exported with no server (Options.Standalone).
	standalone bool
	// Pane templates (Ctx.Pane): content upstream mounts on demand, rendered into inert
	// templates. The main frame holds the queue; a pane's content renders in its own frame
	// (paneDepth > 0, main pointing at the main frame).
	paneSeen  map[string]bool
	paneQueue []paneJob
	paneDepth int
	main      *frame
	errors    []RenderError
	uiKeys    map[string]string // UI keys issued, to the instance path that owns them
	stateful  map[string]bool   // instance paths with handlers, UI keys, islands or script hooks
	roots     map[*dom.Element]bool
}

// RenderError is a problem found while rendering: a renderer that panicked (rendered nothing,
// as upstream's ElementErrorBoundary) or a text leaf whose JS failed or timed out.
type RenderError struct {
	Kind        string `json:"kind"` // "render-error", "text-error" or "text-timeout"
	Component   string `json:"component"`
	StatementID string `json:"statementId,omitempty"`
	Path        string `json:"path"`
	Message     string `json:"message"`
}

func (f *frame) addError(c *Ctx, kind, msg string) {
	if len(f.errors) < 50 {
		f.errors = append(f.errors, RenderError{Kind: kind, Component: c.elType, StatementID: c.stmt, Path: c.inst, Message: msg})
	}
}

type paneJob struct {
	key   string
	base  *Ctx
	build func(base *Ctx) dom.Node
	depth int
}

// LivePaneLimit is the largest pane template the live daemon sends (bytes of HTML); a larger
// pane switches with a server round trip.
const LivePaneLimit = 64 << 10

// Options changes how a tree is rendered. The zero value is the live daemon's rendering.
type Options struct {
	// Standalone renders for `render --standalone`: a page with no server behind it. The
	// mounted tree is unchanged; content that upstream mounts on demand (inactive tabs, closed
	// accordion items and sections, other table pages) is rendered once more into templates
	// (Result.Panes) that the behaviors scripts mount client-side (docs/adr/0011).
	Standalone bool
	// Mode is the theme mode text leaves render in: "light" (or "") or "dark", as upstream's
	// ThemeProvider mode (docs/adr/0012).
	Mode string
}

// Library is a set of component renderers for one upstream library.
type Library struct {
	Name       string // "default" or "chat"
	Spec       *lang.Library
	components map[string]Component
}

// Component renders one element. It returns nil to render nothing.
type Component func(c *Ctx, el *lang.Element) dom.Node

// builtin holds the renderers registered by this package's component files, per library.
// Each file registers its components from init(), so component files never edit shared code.
// A renderer registered for "" applies to both libraries unless a library-specific one exists.
var builtin = map[string]map[string]Component{"": {}, "default": {}, "chat": {}}

// register adds a built-in renderer. lib is "", "default" or "chat".
func register(lib, name string, c Component) {
	if _, dup := builtin[lib][name]; dup {
		panic("render: duplicate component " + lib + "/" + name)
	}
	builtin[lib][name] = c
}

// NewLibrary returns the built-in renderers for the library name ("default" or "chat").
func NewLibrary(name string, spec *lang.Library) *Library {
	l := &Library{Name: name, Spec: spec, components: map[string]Component{}}
	for k, v := range builtin[""] {
		l.components[k] = v
	}
	for k, v := range builtin[name] {
		l.components[k] = v
	}
	return l
}

// Register adds a component renderer.
func (l *Library) Register(name string, c Component) { l.components[name] = c }

// Has reports whether a renderer exists for name.
func (l *Library) Has(name string) bool { _, ok := l.components[name]; return ok }

// Result is a rendered tree.
type Result struct {
	HTML       string
	Registry   *Registry
	NeedCharts bool
	Errors     []RenderError
	// Panes are the standalone templates (Options.Standalone): one
	// <template data-oui-pane="key"> per pane, to be placed outside #root.
	Panes string
	// UIKeys are the UI state keys this render issued (Ctx.UIKey / UIState), each mapped to the
	// path of the component instance that owns it. The browser may only report these.
	UIKeys map[string]string
	// Crashed: an EffectCrash of the root element ended the render, which is empty; the host forgets every instance.
	Crashed bool
}

// RenderRoot renders root as upstream's Renderer does (DefaultRendererContent): a relative
// wrapper with aria-busy, a spinner while queries load, and a dimmed view.
func RenderRoot(lib *Library, host Host, root *lang.Element) Result {
	return RenderRootOpts(lib, host, root, Options{})
}

// RenderRootOpts is RenderRoot with options.
func RenderRootOpts(lib *Library, host Host, root *lang.Element, o Options) Result {
	reg := &Registry{handlers: map[string]map[string]Handler{}, ident: map[string]string{}}
	c := &Ctx{host: host, lib: lib, reg: reg, path: "r", counters: map[string]int{}, frame: &frame{uiKeys: map[string]string{}, stateful: map[string]bool{}, standalone: o.Standalone}, inst: "r"}
	if root == nil {
		return Result{Registry: reg, UIKeys: c.frame.uiKeys}
	}
	loading := host.QueryLoading()
	outer := dom.E("div").Attr("aria-busy", strconv.FormatBool(loading)).Css("position", "relative")
	if loading {
		outer.Add(dom.E("div").Attr("role", "status").Attr("aria-label", "Loading data").Css(
			"position", "absolute", "top", "8px", "right", "8px", "width", "16px", "height", "16px",
			"border", "2px solid #e5e7eb", "border-top-color", "#3b82f6", "border-radius", "50%",
			"animation", "openui-spin 0.6s linear infinite", "z-index", "10"))
	}
	opacity := "1"
	if loading {
		opacity = "0.7"
	}
	view := dom.E("div").Css("opacity", opacity, "transition", "opacity 0.2s ease")
	if o.Mode == "dark" {
		c = c.With(TextEnvKey, &TextEnv{Mode: o.Mode})
	}
	var crash *EffectCrash
	func() {
		defer func() {
			if r := recover(); r != nil {
				rc, ok := r.(EffectCrash)
				if !ok {
					panic(r)
				}
				crash = &rc
			}
		}()
		view.Add(c.Render(withoutUndefined(root)))
	}()
	if crash != nil {
		reg = &Registry{handlers: map[string]map[string]Handler{}, ident: map[string]string{}}
		res := Result{Registry: reg, UIKeys: map[string]string{}, Crashed: true}
		res.Errors = []RenderError{{Kind: "render-error", Message: crash.Msg}}
		return res
	}
	outer.Add(view)
	res := Result{HTML: dom.Render(outer), Registry: reg, UIKeys: c.frame.uiKeys}
	res.Panes = c.frame.renderPanes() // may need charts too
	res.Errors = c.frame.errors
	res.NeedCharts = c.frame.needCharts
	return res
}

// withoutUndefined prepares an evaluated tree for the components, which read undefined the way
// upstream's do: an element prop that is undefined is left out, as if absent (a destructuring
// default applies, `"x" in props` is false), and undefined inside a prop's arrays and objects is
// null (React renders neither, and `??` and `== null` treat them alike). Parts of the tree that
// hold no undefined value are kept as they are.
func withoutUndefined(el *lang.Element) *lang.Element {
	out, _ := cleanUndefined(el)
	return out.(*lang.Element)
}

// cleanUndefined returns v without undefined values (see withoutUndefined) and whether it
// changed anything; v itself when it didn't.
func cleanUndefined(v lang.Value) (lang.Value, bool) {
	switch x := v.(type) {
	case *lang.Element:
		if x == nil || x.Props == nil {
			return x, false
		}
		var props *lang.Object
		for i, k := range x.Props.Keys() {
			pv := x.Props.Value(k)
			drop := lang.IsUndefined(pv)
			nv, changed := pv, false
			if !drop {
				nv, changed = cleanUndefined(pv)
			}
			if props == nil && (drop || changed) {
				props = lang.NewObject()
				for _, pk := range x.Props.Keys()[:i] {
					props.Set(pk, x.Props.Value(pk))
				}
			}
			if props != nil && !drop {
				props.Set(k, nv)
			}
		}
		if props == nil {
			return x, false
		}
		cp := *x
		cp.Props = props
		return &cp, true
	case []lang.Value:
		var out []lang.Value
		for i, e := range x {
			ne, changed := cleanNested(e)
			if out == nil && changed {
				out = append(make([]lang.Value, 0, len(x)), x[:i]...)
			}
			if out != nil {
				out = append(out, ne)
			}
		}
		if out == nil {
			return x, false
		}
		return out, true
	case *lang.Object:
		var out *lang.Object
		for _, k := range x.Keys() {
			ne, changed := cleanNested(x.Value(k))
			if out == nil && changed {
				out = x.Clone()
			}
			if out != nil {
				out.Set(k, ne)
			}
		}
		if out == nil {
			return x, false
		}
		return out, true
	}
	return v, false
}

// cleanNested is cleanUndefined for a value inside an array or object: undefined becomes null.
func cleanNested(v lang.Value) (lang.Value, bool) {
	if lang.IsUndefined(v) {
		return nil, true
	}
	return cleanUndefined(v)
}

// Standalone reports whether this render is for a page with no server (Options.Standalone).
// Only presentation for client-side mounting may depend on it: the mounted tree must stay the
// live daemon's.
func (c *Ctx) Standalone() bool { return c.frame.standalone }

// Pane registers the template of content a widget mounts on demand (an inactive tab, a closed
// accordion item or section, another table page): the children the pane element has while
// mounted, at key (PaneKey of its mount context). build renders them from base, a copy of c
// isolated as a new mount (paneHost: no UI state, no mount identity, no writes to the session,
// handlers in a scratch registry), after the main tree, so a pane can't change what the main
// tree shows. Behaviors scripts swap the template in on a switch (docs/adr/0011).
//
// Standalone renders template every pane, mounted or not, at any depth. The live daemon
// templates only panes that are not mounted, one level deep (not panes inside a pane), and
// drops templates over LivePaneLimit; those switch with a round trip. Pane reports whether the
// pane may have a template (the caller then marks the element with data-oui-pane=key).
func (c *Ctx) Pane(key string, mounted bool, build func(base *Ctx) dom.Node) bool {
	f := c.frame
	m := f
	if f.main != nil {
		m = f.main
	}
	if !m.standalone && (mounted || f.paneDepth > 0) {
		return false
	}
	if m.paneSeen[key] {
		return true
	}
	if m.paneSeen == nil {
		m.paneSeen = map[string]bool{}
	}
	m.paneSeen[key] = true
	m.paneQueue = append(m.paneQueue, paneJob{key: key, base: c, build: build, depth: f.paneDepth + 1})
	return true
}

// PaneKey is the template key for the pane mounted by context c (a layMount context).
func (c *Ctx) PaneKey() string { return "p-" + sanitize(c.path) }

// renderPanes renders the queued panes (and, standalone, the panes nested in them) as templates.
func (f *frame) renderPanes() string {
	if len(f.paneQueue) == 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(f.paneQueue) && i < 5000; i++ {
		job := f.paneQueue[i]
		pf := &frame{main: f, standalone: f.standalone, paneDepth: job.depth, uiKeys: map[string]string{}, stateful: map[string]bool{}}
		base := *job.base
		base.frame = pf
		ph := &paneHost{Host: job.base.host, ui: map[string]string{}, fields: map[string]lang.Value{}, live: !f.standalone}
		base.host = ph
		base.reg = &Registry{handlers: map[string]map[string]Handler{}, ident: map[string]string{}}
		var n dom.Node
		func() {
			defer func() {
				if r := recover(); r != nil {
					pf.addError(&base, "render-error", fmt.Sprint(r))
					n = nil
				}
			}()
			n = job.build(&base)
		}()
		f.needCharts = f.needCharts || pf.needCharts
		h := dom.Render(dom.Fragment{n})
		if !f.standalone && (ph.failed || len(h) > LivePaneLimit) {
			// No template: the switch renders the pane on the server, which reports its errors.
			continue
		}
		f.mergeErrors(pf.errors)
		b.WriteString(`<template data-oui-pane="` + job.key + `">` + h + "</template>\n")
	}
	f.paneQueue = nil
	return b.String()
}

// mergeErrors adds a pane's render errors to f, skipping ones f already has (a standalone
// render templates mounted panes too, so their errors were found in the main tree).
func (f *frame) mergeErrors(errs []RenderError) {
	for _, e := range errs {
		if len(f.errors) >= 50 {
			return
		}
		if !slices.Contains(f.errors, e) {
			f.errors = append(f.errors, e)
		}
	}
}

// paneHost renders a pane template as a new mount would render: it reads the session (state
// store, form values, query results, text) but starts with no UI state, and keeps what the
// render writes to itself. It is not a Mounter: template roots carry data-oui-inst="t", and the
// browser never replaces a node on that mark, so when the server later mounts the pane the
// morph keeps the swapped-in nodes and gives them their instance.
type paneHost struct {
	Host
	ui     map[string]string
	fields map[string]lang.Value
	failed bool // a text leaf failed, or would have waited for the engine's cold start
	live   bool // a live render (standalone renders wait for text like the main tree)
}

// TextReadier is implemented by hosts whose text engine can be cold: TextReady is false while
// a text render would wait for it. A live pane that needs text then gets no template (the
// switch waits for the server), so templates never delay a render.
type TextReadier interface{ TextReady() bool }

func (h *paneHost) Text(leaf string, props any, env *TextEnv) (string, error) {
	if r, ok := h.Host.(TextReadier); ok && h.live && !r.TextReady() {
		h.failed = true
		return "", errTextNotReady
	}
	s, err := h.Host.Text(leaf, props, env)
	if err != nil {
		h.failed = true
	}
	return s, err
}

var errTextNotReady = errors.New("text engine not ready")

func (h *paneHost) GetFieldValue(form, name string) lang.Value {
	if v, ok := h.fields[form+"\x00"+name]; ok {
		return v
	}
	return h.Host.GetFieldValue(form, name)
}
func (h *paneHost) SetFieldValue(form, _, name string, value lang.Value, _ bool) {
	h.fields[form+"\x00"+name] = value
}
func (h *paneHost) SetStateField(string, string, lang.Value, lang.Value, string) {}
func (h *paneHost) RegisterValidation(string, string, lang.Value)                {}
func (h *paneHost) RegisterValidationFunc(string, string, lang.Value, func() lang.Value) {
}
func (h *paneHost) ValidateField(string, string, lang.Value, lang.Value) bool { return true }
func (h *paneHost) ValidateForm(string) bool                                  { return true }
func (h *paneHost) ClearFieldError(string, string)                            {}
func (h *paneHost) TriggerAction(string, string, *lang.ActionPlan)            {}
func (h *paneHost) TriggerActionValue(string, string, lang.Value)             {}
func (h *paneHost) UIState(key string) (string, bool)                         { v, ok := h.ui[key]; return v, ok }
func (h *paneHost) SetUIState(key, v string)                                  { h.ui[key] = v }

// FormName mirrors useFormName: the nearest enclosing Form, or "".
func (c *Ctx) FormName() string { return c.form }

// InForm reports whether there is an enclosing Form.
func (c *Ctx) InForm() bool { return c.inForm }

// Streaming mirrors useIsStreaming.
func (c *Ctx) Streaming() bool { return c.host.Streaming() }

// QueryLoading mirrors useIsQueryLoading.
func (c *Ctx) QueryLoading() bool { return c.host.QueryLoading() }

// LibraryName is "default" or "chat".
func (c *Ctx) LibraryName() string { return c.lib.Name }

// WithForm returns a context for a Form's subtree (FormNameContext.Provider).
func (c *Ctx) WithForm(name string) *Ctx {
	cc := *c
	cc.form = name
	cc.inForm = true
	return &cc
}

// Child returns a context whose ids are scoped under key (use for list items, slots).
func (c *Ctx) Child(key string) *Ctx {
	cc := *c
	cc.path = c.path + "." + key
	cc.counters = map[string]int{}
	return &cc
}

// ID returns a stable id for this node and a purpose, like React's useId but derived from the
// tree path, so the same program renders the same ids every time.
func (c *Ctx) ID(purpose string) string {
	return "oui-" + sanitize(c.path) + "-" + purpose
}

// Path is the node's stable path.
func (c *Ctx) Path() string { return c.path }

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
}

// On registers a server-side handler for an event on this node and returns the handler id to
// put on the element with OnAttrs.
func (c *Ctx) On(purpose, kind string, h Handler) string {
	id := c.path + "#" + purpose
	c.frame.stateful[c.inst] = true
	c.reg.ident[id] = c.elType + "\x00" + c.form + "\x00" + c.elName
	m := c.reg.handlers[id]
	if m == nil {
		m = map[string]Handler{}
		c.reg.handlers[id] = m
	}
	m[kind] = h
	return id
}

// Bind makes el post events for handler id to the session. triggers are htmx trigger specs:
// native events ("click", "input", "blur", "focus", "change") or the events ("oui-change",
// "oui-select"...) that oui-behaviors.js and widgets dispatch. The browser sends the event type
// (minus the "oui-" prefix) as the kind, so register handlers under those kinds.
func Bind(el *dom.Element, id string, triggers ...string) *dom.Element {
	vals, _ := json.Marshal(map[string]string{"h": id})
	return el.Attr("hx-post", "/ev").Attr("hx-trigger", strings.Join(triggers, ", ")).Attr("hx-vals", string(vals))
}

// NeedCharts marks the page as needing the chart script.
func (c *Ctx) NeedCharts() { c.frame.needCharts = true }

// Render mirrors renderNode: null renders nothing, strings/numbers/booleans render as text,
// arrays render each item, elements render through their component.
func (c *Ctx) Render(v lang.Value) dom.Node {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return dom.Text(x)
	case float64:
		return dom.Text(lang.FormatNumber(x))
	case bool:
		return dom.Text(strconv.FormatBool(x))
	case []lang.Value:
		f := make(dom.Fragment, 0, len(x))
		for i, item := range x {
			f = append(f, c.Child(strconv.Itoa(i)).Render(item))
		}
		return f
	case *lang.Element:
		return c.renderElement(x)
	}
	return nil
}

func (c *Ctx) renderElement(el *lang.Element) (out dom.Node) {
	comp := c.lib.components[el.Type]
	if comp == nil {
		return nil
	}
	key := el.ComponentID
	if key == "" {
		key = el.StatementID
	}
	if key == "" {
		c.counters[el.Type]++
		key = el.Type + strconv.Itoa(c.counters[el.Type])
	}
	cc := c.Child(key)
	cc.inst, cc.elType, cc.elName = cc.path, el.Type, Str(el, "name")
	if el.StatementID != "" {
		cc.stmt = el.StatementID
	}
	var seq uint64
	if m, ok := c.host.(Mounter); ok {
		seq = m.Mount(cc.path, el.Type)
	}
	// ElementErrorBoundary: a renderer that panics is reported and renders its last valid
	// element (the instance's last render that did not throw), or nothing.
	lv, _ := c.host.(LastValider)
	out, ok, crashed := cc.tryRender(comp, el)
	if crashed {
		if rm, is := c.host.(Remounter); is {
			seq = rm.Remount(cc.path, el.Type)
		}
		cc.counters = map[string]int{}
		out, ok, _ = cc.tryRender(comp, el)
	}
	if ok && lv != nil && seq != 0 {
		lv.SetLastValid(cc.path, seq, el)
	} else if !ok && lv != nil && seq != 0 {
		if prev := lv.LastValid(cc.path, seq); prev != nil && prev != el {
			out, _, _ = cc.tryRender(comp, prev)
		}
	}
	e, ok := out.(*dom.Element)
	if !ok || e == nil {
		return out
	}
	f := c.frame
	if f.roots == nil {
		f.roots = map[*dom.Element]bool{}
	}
	if !f.stateful[cc.path] && hasHooks(e, f.roots, true) {
		f.stateful[cc.path] = true
	}
	// Stateful roots carry their mount sequence so the browser replaces (rather than morphs)
	// the node when another instance takes its place, dropping client state (listeners,
	// observers, measured styles) as a React remount does. The innermost component wins when
	// a wrapper returns its child's element. A pane template has no mount: its roots carry
	// "t", and the browser morphs (never replaces) between a "t" node and any other.
	if f.stateful[cc.path] && !hasAttr(e, "data-oui-inst") {
		if seq != 0 {
			e.Attr("data-oui-inst", strconv.FormatUint(seq, 10))
		} else if f.paneDepth > 0 {
			e.Attr("data-oui-inst", "t")
		}
	}
	// Every root carries its mount sequence (the innermost component's), so the browser can
	// tell an element React updates (same instance) from one it mounts fresh: React clears a
	// style it no longer sets on an updated element and leaves style="", while a fresh
	// element has no style attribute (oui.js, beforeAttributeUpdated).
	if seq != 0 && !hasAttr(e, "data-oui-mount") {
		e.Attr("data-oui-mount", strconv.FormatUint(seq, 10))
	}
	f.roots[e] = true
	return out
}

// EffectCrash is a panic for an error React throws outside render, in an effect, after the
// element's boundary took its children as valid. Rendering them again throws too, so the
// error passes to the parent element's boundary, which remounts its subtree (every instance in
// it starts fresh). With no parent element the root unmounts: the render is empty and every
// instance ends (Result.Crashed). Path is the element whose renderer panicked.
type EffectCrash struct{ Msg, Path string }

// Remounter is implemented by hosts that track instances: Remount ends the instance at path
// and its subtree and mounts a new one, returning its mount sequence.
type Remounter interface {
	Remount(path, componentType string) uint64
}

// tryRender runs a component's renderer; a panic is reported and renders nothing. A child's
// EffectCrash is returned as crashed; the element's own passes on to its parent.
func (cc *Ctx) tryRender(comp Component, el *lang.Element) (out dom.Node, ok, crashed bool) {
	defer func() {
		if r := recover(); r != nil {
			if ec, is := r.(EffectCrash); is {
				if ec.Path == cc.path {
					panic(r)
				}
				cc.frame.addError(cc, "render-error", ec.Msg)
				out, ok, crashed = nil, false, true
				return
			}
			cc.frame.addError(cc, "render-error", fmt.Sprint(r))
			out, ok = nil, false
		}
	}()
	return comp(cc, el), true, false
}

// hasHooks reports whether n carries a data-oui-* attribute the browser scripts attach
// behavior to, outside the subtrees of other components' roots.
func hasHooks(n dom.Node, roots map[*dom.Element]bool, top bool) bool {
	switch x := n.(type) {
	case *dom.Element:
		if x == nil || (!top && roots[x]) {
			return false
		}
		for _, a := range x.Attrs {
			if strings.HasPrefix(a.Name, "data-oui-") && a.Name != "data-oui-inst" && a.Name != "data-oui-mount" {
				return true
			}
		}
		for _, ch := range x.Children {
			if hasHooks(ch, roots, false) {
				return true
			}
		}
	case dom.Fragment:
		for _, ch := range x {
			if hasHooks(ch, roots, false) {
				return true
			}
		}
	case dom.Raw:
		return strings.Contains(string(x), "data-oui-")
	}
	return false
}

func hasAttr(e *dom.Element, name string) bool {
	for _, a := range e.Attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

// Island marks this node as an opaque island (charts, widgets) and returns the
// attributes the browser uses to report its mount status: the node's path.
func (c *Ctx) Island(n *dom.Element) *dom.Element {
	c.frame.stateful[c.inst] = true
	return n.Attr("data-oui-path", c.inst)
}

// The helpers below give renderers the react-lang hook API with the context's form applied.

// StateField mirrors useStateField(name, value): its current value and a setter key.
func (c *Ctx) StateField(name string, value lang.Value) lang.Value {
	return c.host.StateFieldValue(c.form, name, value)
}

// SetStateField writes user input for a field resolved by StateField(name, prop): through the
// $binding when prop is one, else as a form field (from a handler).
func (c *Ctx) SetStateField(name string, prop, value lang.Value, componentType string) {
	c.host.SetStateField(c.form, name, prop, value, componentType)
}

// FieldValue mirrors getFieldValue(formName, name).
func (c *Ctx) FieldValue(name string) lang.Value { return c.host.GetFieldValue(c.form, name) }

// SetFieldValue mirrors setFieldValue(formName, componentType, name, value, save).
func (c *Ctx) SetFieldValue(componentType, name string, value lang.Value, save bool) {
	c.host.SetFieldValue(c.form, componentType, name, value, save)
}

// SetDefaultValue mirrors useSetDefaultValue: after streaming, persist a default into form state
// if the user has not set a value.
func (c *Ctx) SetDefaultValue(componentType, name string, existing, def lang.Value) {
	if !c.host.Streaming() && existing == nil && def != nil {
		c.host.SetFieldValue(c.form, componentType, name, def, false)
	}
}

// TriggerAction mirrors triggerAction(userMessage, formName, plan) (from a handler).
func (c *Ctx) TriggerAction(userMessage string, plan *lang.ActionPlan) {
	c.host.TriggerAction(userMessage, c.form, plan)
}

// TriggerActionValue mirrors triggerAction(userMessage, formName, action) for any action value
// (ActionPlan or a legacy action object); from a handler.
func (c *Ctx) TriggerActionValue(userMessage string, action lang.Value) {
	c.host.TriggerActionValue(userMessage, c.form, action)
}

// Validation returns true when the enclosing form provides validation (useFormValidation() != null).
func (c *Ctx) Validation() bool { return c.inForm }

// RegisterValidation mirrors formValidation.registerField.
func (c *Ctx) RegisterValidation(name string, rules lang.Value) {
	c.host.RegisterValidation(c.form, name, rules)
}

// RegisterValidationFunc mirrors formValidation.registerField(name, rules, getValue).
func (c *Ctx) RegisterValidationFunc(name string, rules lang.Value, getValue func() lang.Value) {
	c.host.RegisterValidationFunc(c.form, name, rules, getValue)
}

// ValidateField mirrors formValidation.validateField.
func (c *Ctx) ValidateField(name string, value, rules lang.Value) bool {
	return c.host.ValidateField(c.form, name, value, rules)
}

// ValidateForm mirrors formValidation.validateForm.
func (c *Ctx) ValidateForm() bool { return c.host.ValidateForm(c.form) }

// ClearFieldError mirrors formValidation.clearFieldError.
func (c *Ctx) ClearFieldError(name string) { c.host.ClearFieldError(c.form, name) }

// FieldError mirrors formValidation.errors[name].
func (c *Ctx) FieldError(name string) string { return c.host.FieldError(c.form, name) }

// Text renders a leaf through the embedded upstream text pipeline.
func (c *Ctx) Text(leaf string, props any) dom.Node {
	env, _ := c.Value(TextEnvKey).(*TextEnv)
	s, err := c.host.Text(leaf, props, env)
	if err != nil {
		kind := "text-error"
		if strings.Contains(err.Error(), "timed out") {
			kind = "text-timeout"
		}
		c.frame.addError(c, kind, err.Error())
	}
	return dom.Raw(s)
}

// TextEnvKey is the context key (Ctx.With) for the React context text leaves read:
// theme mode and citation sources (the chat Card's CardSourceProvider).
const TextEnvKey = "oui.textEnv"

// TextEnv mirrors textjs.Env.
type TextEnv struct {
	Mode    string
	Sources []TextSource
}

// TextSource is a citation source (chat Card `sources`).
type TextSource struct{ Title, SourceName, URL string }

// UIState reads client-local state for this node (keyed by node path and purpose).
func (c *Ctx) UIState(purpose string) (string, bool) { return c.host.UIState(c.UIKey(purpose)) }

// UIKey is the key the browser uses to report client-local state for purpose. The key is
// recorded as issued by this render (Result.UIKeys), owned by the enclosing component.
func (c *Ctx) UIKey(purpose string) string {
	k := c.path + "#" + purpose
	c.frame.uiKeys[k] = c.inst
	c.frame.stateful[c.inst] = true
	return k
}

// Str returns a string prop, or "" when it is not a string.
func Str(el *lang.Element, name string) string {
	s, _ := el.Prop(name).(string)
	return s
}

// StrOr returns a string prop or def when absent/empty (JS `props.x || def`).
func StrOr(el *lang.Element, name, def string) string {
	if s := Str(el, name); s != "" {
		return s
	}
	return def
}

// ReactStyle is the text React writes for a JS value given to a style property that takes a
// length (not a unitless one like flex or opacity): "" (no declaration) for null, undefined,
// booleans and "", other numbers than 0 with "px", anything else as String(v), trimmed.
func ReactStyle(v lang.Value) string {
	switch x := v.(type) {
	case nil, bool:
		return ""
	case float64:
		if x == 0 {
			return "0"
		}
		return lang.FormatNumber(x) + "px"
	}
	if lang.IsUndefined(v) {
		return ""
	}
	return strings.TrimSpace(lang.ToString(v))
}

// KeyOr is `prop || def` used as an object key, as in `sizeMap[props.size || "medium"]`: a
// truthy prop as String(prop) (an array ["row"] is "row", 5 is "5"), otherwise def.
func KeyOr(el *lang.Element, name, def string) string {
	if v := el.Prop(name); lang.Truthy(v) {
		return lang.ToString(v)
	}
	return def
}

// KeyNullish is `prop ?? def` used as an object key: def for null or undefined, otherwise
// String(prop).
func KeyNullish(el *lang.Element, name, def string) string {
	if v := el.Prop(name); v != nil && !lang.IsUndefined(v) {
		return lang.ToString(v)
	}
	return def
}

// Bool returns a boolean prop's truthiness.
func Bool(el *lang.Element, name string) bool { return lang.Truthy(el.Prop(name)) }

// Num returns a numeric prop and whether it was a number.
func Num(el *lang.Element, name string) (float64, bool) {
	f, ok := el.Prop(name).(float64)
	return f, ok
}

// List returns an array prop, or nil.
func List(el *lang.Element, name string) []lang.Value {
	a, _ := el.Prop(name).([]lang.Value)
	return a
}

// Elem returns an element prop, or nil.
func Elem(v lang.Value) *lang.Element {
	e, _ := v.(*lang.Element)
	return e
}

// Plan returns an action plan prop, or nil.
func Plan(el *lang.Element, name string) *lang.ActionPlan {
	p, _ := el.Prop(name).(*lang.ActionPlan)
	return p
}
