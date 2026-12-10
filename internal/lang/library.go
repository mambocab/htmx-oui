package lang

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Function is a library function's Go implementation. It receives one
// object keyed by the function's param names (prompt.md section 2.5) and
// returns its result. It must be pure. A returned error (or a panic) makes
// the call evaluate to null with a runtime-error (language.md section 3.6).
type Function func(args *Object) (Value, error)

// ComponentSpec is a component's entry in the LibrarySpec `components`.
type ComponentSpec struct {
	Signature   string
	Description string
}

// funcDef is a library function or action as the evaluator runs it.
type funcDef struct {
	name    string
	params  *Object // JSON Schema object of the params (key order = positional order)
	returns Value   // JSON Schema of the return value, or nil
	hasRet  bool
	impl    Function
}

// Library is a loaded LibrarySpec (prompt.md section 2): the component
// catalog with positional params, the bindable props learned from the
// signatures, and the custom functions and actions.
type Library struct {
	ID      string
	Version string
	// Root is the root component name used by the entry rule (section 2.2).
	Root string

	spec   *Object
	schema *Object

	componentOrder []string // LibrarySpec `components` order (or schema properties order)
	specs          map[string]ComponentSpec

	// The compiled catalog (upstream ParamMap): component → params, in $defs order.
	catalog      map[string][]ParamDef
	catalogOrder []string
	callDefs     map[string]*callDef

	functions   map[string]*funcDef
	actions     map[string]*funcDef
	actionOrder []string

	bindable map[string]map[string]bool
	// formComponents maps a component type that scopes form fields to the
	// prop holding the form name (section 5.3).
	formComponents map[string]string
}

var bindingSig = regexp.MustCompile(`(\w+)\??: \$binding<`)

// LoadLibrarySpec reads a LibrarySpec document (the output of
// `library.toSpec()`), or a bare library JSON Schema (`toJSONSchema()`).
func LoadLibrarySpec(data []byte) (*Library, error) {
	v, err := ParseJSON(data)
	if err != nil {
		return nil, fmt.Errorf("lang: library spec: %w", err)
	}
	doc, ok := v.(*Object)
	if !ok {
		return nil, errors.New("lang: library spec must be a JSON object")
	}
	lib := &Library{spec: doc, specs: map[string]ComponentSpec{}, bindable: map[string]map[string]bool{}}
	schema := doc
	if s, ok := doc.Value("schema").(*Object); ok {
		schema = s
		lib.ID, _ = doc.Value("id").(string)
		lib.Version, _ = doc.Value("version").(string)
		lib.Root, _ = doc.Value("root").(string)
		if comps, ok := doc.Value("components").(*Object); ok {
			for _, name := range comps.Keys() {
				c, _ := comps.Value(name).(*Object)
				sig, _ := c.Value("signature").(string)
				desc, _ := c.Value("description").(string)
				lib.specs[name] = ComponentSpec{Signature: sig, Description: desc}
				lib.componentOrder = append(lib.componentOrder, name)
				// Bindable props are only visible in the signature (prompt.md section 2.3).
				for _, m := range bindingSig.FindAllStringSubmatch(sig, -1) {
					if lib.bindable[name] == nil {
						lib.bindable[name] = map[string]bool{}
					}
					lib.bindable[name][m[1]] = true
				}
			}
		}
	}
	lib.schema = schema
	if err := lib.compile(); err != nil {
		return nil, err
	}
	if lib.componentOrder == nil {
		if props, ok := schema.Value("properties").(*Object); ok {
			lib.componentOrder = append(lib.componentOrder, props.Keys()...)
		}
	}
	if lib.Root != "" {
		if _, ok := lib.catalog[lib.Root]; !ok {
			return nil, fmt.Errorf("lang: library root %q is not a component", lib.Root)
		}
	}
	// Both upstream libraries and the fixture library scope fields with Form(name, ...).
	lib.formComponents = map[string]string{}
	if params, ok := lib.catalog["Form"]; ok {
		for _, p := range params {
			if p.Name == "name" {
				lib.formComponents["Form"] = "name"
			}
		}
	}
	return lib, nil
}

var schemaNameRe = regexp.MustCompile(`^__schema\d+$`)

// compile is upstream compileSchema: the catalog, data $defs inlined into
// prop schemas, and the call registry.
func (lib *Library) compile() error {
	schema := lib.schema
	defsObj, _ := schema.Value("$defs").(*Object)
	propsObj, hasComponents := schema.Value("properties").(*Object)
	functions, _ := schema.Value("functions").(*Object)
	actions, _ := schema.Value("actions").(*Object)

	isComponent := func(name string) bool { return hasComponents && propsObj.Has(name) }
	actionNames := map[string]bool{"ActionExpression": true, "OpenUrl": true, "ToAssistant": true}
	for _, k := range actions.Keys() {
		actionNames[k] = true
	}
	// Action $defs and named prop types are data shapes, never components (prompt.md 2.3).
	defs := map[string]Value{}
	for _, name := range defsObj.Keys() {
		if schemaNameRe.MatchString(name) {
			continue
		}
		isData := actionNames[name]
		if hasComponents {
			isData = !isComponent(name)
		}
		if isData {
			defs["#/$defs/"+name] = defsObj.Value(name)
		}
	}
	lib.catalog = map[string][]ParamDef{}
	for _, name := range defsObj.Keys() {
		if hasComponents {
			if !isComponent(name) {
				continue
			}
		} else if _, data := defs["#/$defs/"+name]; data || schemaNameRe.MatchString(name) {
			continue
		}
		def, _ := defsObj.Value(name).(*Object)
		lib.catalog[name] = compileParams(def, defs)
		lib.catalogOrder = append(lib.catalogOrder, name)
	}

	lib.callDefs = make(map[string]*callDef, len(builtinCalls))
	for k, v := range builtinCalls {
		lib.callDefs[k] = v
	}
	lib.functions = map[string]*funcDef{}
	for _, name := range functions.Keys() {
		if isReservedName(name) {
			return fmt.Errorf("lang: library function %q uses a reserved name", name)
		}
		f, _ := functions.Value(name).(*Object)
		params, _ := f.Value("params").(*Object)
		ret, hasRet := f.Get("returns")
		lib.functions[name] = &funcDef{name: name, params: params, returns: ret, hasRet: hasRet}
		lib.callDefs[name] = &callDef{kind: kindFunction, params: compileParams(params, defs)}
	}
	lib.actions = map[string]*funcDef{}
	for _, name := range actions.Keys() {
		if isReservedName(name) {
			return fmt.Errorf("lang: library action %q uses a reserved name", name)
		}
		if _, dup := lib.functions[name]; dup {
			return fmt.Errorf("lang: %q is both a function and an action", name)
		}
		a, _ := actions.Value(name).(*Object)
		params, _ := a.Value("params").(*Object)
		lib.actions[name] = &funcDef{name: name, params: params}
		lib.actionOrder = append(lib.actionOrder, name)
		lib.callDefs[name] = &callDef{kind: kindAction, params: compileParams(params, defs)}
	}
	for _, name := range lib.catalogOrder {
		if isReservedName(name) {
			return fmt.Errorf("lang: library component %q uses a reserved name", name)
		}
	}
	return nil
}

func compileParams(def *Object, defs map[string]Value) []ParamDef {
	props, _ := def.Value("properties").(*Object)
	required := map[string]bool{}
	if req, ok := def.Value("required").([]Value); ok {
		for _, r := range req {
			if s, ok := r.(string); ok {
				required[s] = true
			}
		}
	}
	out := make([]ParamDef, 0, props.Len())
	for _, key := range props.Keys() {
		schema := props.Value(key)
		if len(defs) > 0 {
			schema = inlineDataRefs(schema, defs, nil)
		}
		dv, hasDefault := schemaDefault(schema)
		out = append(out, ParamDef{Name: key, Required: required[key], Default: dv, HasDefault: hasDefault, Schema: schema})
	}
	return out
}

// inlineDataRefs replaces {"$ref": "#/$defs/Name"} of data shapes with the
// body plus the keys beside the $ref. A named type that refers to itself
// stays a $ref inside its own body, so inlining ends.
func inlineDataRefs(node Value, defs map[string]Value, inlining map[string]bool) Value {
	switch x := node.(type) {
	case *Object:
		if ref, ok := x.Value("$ref").(string); ok {
			body, known := defs[ref]
			if !known || inlining[ref] {
				return node
			}
			next := map[string]bool{ref: true}
			for k := range inlining {
				next[k] = true
			}
			inlined := inlineDataRefs(body, defs, next)
			out := NewObject()
			if bo, ok := inlined.(*Object); ok {
				for _, k := range bo.Keys() {
					out.Set(k, bo.Value(k))
				}
			}
			for _, k := range x.Keys() {
				if k != "$ref" {
					out.Set(k, x.Value(k))
				}
			}
			return out
		}
		out := NewObject()
		for _, k := range x.Keys() {
			out.Set(k, inlineDataRefs(x.Value(k), defs, inlining))
		}
		return out
	case []Value:
		out := make([]Value, len(x))
		for i, e := range x {
			out[i] = inlineDataRefs(e, defs, inlining)
		}
		return out
	}
	return node
}

// schemaDefault reads a schema fragment's `default`.
func schemaDefault(schema Value) (Value, bool) {
	o, ok := schema.(*Object)
	if !ok {
		return nil, false
	}
	return o.Get("default")
}

// RegisterFunction supplies the Go implementation of a function the
// LibrarySpec declares in `schema.functions` (implementations never
// serialize, so each client brings its own).
func (lib *Library) RegisterFunction(name string, fn Function) error {
	f, ok := lib.functions[name]
	if !ok {
		return fmt.Errorf("lang: library declares no function %q", name)
	}
	f.impl = fn
	return nil
}

// SetFormComponent declares that components of type componentType scope
// the fields below them to the form named by their prop nameProp (language.md
// section 5.3). A component named "Form" with a "name" prop is registered
// by default.
func (lib *Library) SetFormComponent(componentType, nameProp string) {
	lib.formComponents[componentType] = nameProp
}

// FormName returns the form name an element gives its subtree, if its type
// is a form component.
func (lib *Library) FormName(el *Element) (string, bool) {
	if el == nil {
		return "", false
	}
	prop, ok := lib.formComponents[el.Type]
	if !ok {
		return "", false
	}
	name, ok := el.Props.Value(prop).(string)
	return name, ok
}

// Components lists component names in LibrarySpec order.
func (lib *Library) Components() []string { return append([]string(nil), lib.componentOrder...) }

// Component returns a component's signature and description.
func (lib *Library) Component(name string) (ComponentSpec, bool) {
	s, ok := lib.specs[name]
	return s, ok
}

// Params returns a component's positional params (schema key order).
func (lib *Library) Params(component string) ([]ParamDef, bool) {
	p, ok := lib.catalog[component]
	return p, ok
}

// IsBindable reports whether a component's prop prints as $binding<...> in
// its signature, so a $variable passed to it is a two-way binding.
func (lib *Library) IsBindable(component, prop string) bool {
	if lib == nil {
		return false
	}
	return lib.bindable[component][prop]
}

// Functions lists the library's custom function names, sorted.
func (lib *Library) Functions() []string { return sortedNames(lib.functions) }

// Actions lists the library's custom action names in schema order.
func (lib *Library) Actions() []string { return append([]string(nil), lib.actionOrder...) }

// Schema returns the library's JSON Schema document.
func (lib *Library) Schema() *Object { return lib.schema }

func sortedNames(m map[string]*funcDef) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (lib *Library) catalogParams(name string) ([]ParamDef, bool) {
	if lib == nil {
		return nil, false
	}
	p, ok := lib.catalog[name]
	return p, ok
}

func (lib *Library) getCallDefs() map[string]*callDef {
	if lib == nil {
		return builtinCalls
	}
	return lib.callDefs
}

// rootName is the library root, or "".
func (lib *Library) rootName() string {
	if lib == nil {
		return ""
	}
	return lib.Root
}

// componentList is the catalog in $defs order, for unknown-component messages.
func (lib *Library) componentList() []string {
	if lib == nil {
		return nil
	}
	return lib.catalogOrder
}

// signatureHint is enrichErrors' "Signature: Name(a*, b) — * marks required".
func (lib *Library) signatureHint(component string) string {
	if lib == nil {
		return ""
	}
	defs, _ := lib.schema.Value("$defs").(*Object)
	def, ok := defs.Value(component).(*Object)
	if !ok {
		return ""
	}
	props, ok := def.Value("properties").(*Object)
	if !ok {
		return ""
	}
	required := map[string]bool{}
	if req, ok := def.Value("required").([]Value); ok {
		for _, r := range req {
			if s, ok := r.(string); ok {
				required[s] = true
			}
		}
	}
	parts := make([]string, 0, props.Len())
	for _, k := range props.Keys() {
		if required[k] {
			parts = append(parts, k+"*")
		} else {
			parts = append(parts, k)
		}
	}
	return "Signature: " + component + "(" + strings.Join(parts, ", ") + ") — * marks required"
}
