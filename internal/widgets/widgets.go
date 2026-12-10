// Package widgets loads widgets: components a page draws with a browser script, declared in
// widgets dirs named when the daemon starts (ADR 0010). A widget is the htmx-oui analogue of a
// component added to an upstream library (defineComponent + library.extend). Each dir:
//
//	<dir>/vendor.json            {"scripts": ["chart.umd.min.js", "mylib.js"], "always": false}
//	<dir>/vendor/<lib>.js        libraries copied into the dir (vendored), listed in vendor.json
//	<dir>/widgets/<Name>.json    {"description", "props", "group"?, "notes"?, "slots"?}
//	<dir>/widgets/<Name>.js      OUI.widget("<Name>", {mount, update?, unmount?})
//
// `props` is a JSON Schema object like the one upstream's toJSONSchema writes for a component:
// `properties` in positional order, `required`. A property may carry `"bindable": true`
// (upstream's reactive(): it prints as $binding<T> and accepts a $variable for two-way
// binding); a property `{"$ref": "#/$defs/ActionExpression"}` is an action prop. The widgets
// join both libraries' LibrarySpecs, so parsing, validation, `check` and the system prompt know
// them, and (like library.extend's `slots`) they join the content-slot unions `slots` names.
//
// With several dirs, the widgets of all of them join the libraries; two dirs declaring the same
// widget is an error. Libraries load in the order of the dirs, then of each dir's vendor.json;
// a library two dirs list loads once, from the first.
//
// Scripts a page may load are exactly: the bundled core, then the libraries the vendor.json
// files list (bundled ones, chart.umd.min.js and d3.min.js, or files in <dir>/vendor), then
// the widget scripts. Their bytes are read at Load; the daemon loads the dirs again when Stamp changes.
package widgets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/mambocab/htmx-oui/assets"
	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/libs"
	"github.com/mambocab/htmx-oui/internal/textjs"
)

// RuntimeScript is the client runtime for widgets (OUI.widget), served from the embedded
// assets. It is the first script of Set.Scripts.
const RuntimeScript = "/assets/js/oui-widgets.js"

// Widget is one widget.
type Widget struct {
	Name        string
	Description string
	// Props is the props JSON Schema as it goes into the LibrarySpec (bindable markers removed).
	Props *lang.Object
	// Bindable props print as $binding<T>; the browser can write them back (api.set).
	Bindable map[string]bool
	// Actions are the props typed ActionExpression; the browser can fire them (api.action).
	Actions map[string]bool
	Group   string
	Notes   []string
	// Slots are the content slots ("Parent.prop" or "Parent") the widget joins. Without any
	// it is listed in the library and joins no slot, as with upstream's library.extend.
	Slots []string
	// Script is the widget script's served path, /widgets/<Name>.js.
	Script string
	// File is the path of the widget's .json file.
	File string
}

// Set is the widgets loaded from one or more widgets dirs. A nil *Set is valid and means "no
// widgets".
type Set struct {
	Dirs    []string
	widgets []*Widget
	// Libraries are the served paths (/vendor/<name>) of the vendor.json scripts, in load order.
	Libraries []string
	// Always includes the scripts on every page, not only on pages that use a widget. Set when
	// any dir's vendor.json says so.
	Always bool

	files map[string][]byte // served path without the leading slash -> bytes read at Load

	mu      sync.Mutex
	specs   map[string][]byte
	libs    map[string]*lang.Library
	prompts map[string]string
}

var (
	nameRe   = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]*$`)
	identRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	coreDeps = map[string]bool{"htmx.min.js": true, "idiomorph-ext.min.js": true, "htmx-ext-sse.min.js": true}
)

// Load reads widgets dirs, in order. Every problem (bad JSON, bad schema, a name that clashes
// with an upstream component or with a widget of another dir, a missing script) is an error:
// the daemon refuses to start rather than serve pages that half work. With no dirs it returns
// nil: no widgets.
func Load(dirs ...string) (*Set, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	s := &Set{files: map[string][]byte{}}
	byName := map[string]*Widget{}
	for _, dir := range dirs {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("widgets dir %s: not a directory", dir)
		}
		s.Dirs = append(s.Dirs, abs)
		if err := s.loadVendorJSON(abs); err != nil {
			return nil, err
		}
		ws, err := s.loadWidgets(abs)
		if err != nil {
			return nil, err
		}
		for _, w := range ws {
			if prev, ok := byName[w.Name]; ok {
				return nil, fmt.Errorf("%s and %s both declare the widget %s", prev.File, w.File, w.Name)
			}
			byName[w.Name] = w
		}
		s.widgets = append(s.widgets, ws...)
	}
	sort.Slice(s.widgets, func(i, j int) bool { return s.widgets[i].Name < s.widgets[j].Name })
	for _, w := range s.widgets {
		for _, slot := range w.Slots {
			parent := strings.SplitN(slot, ".", 2)[0]
			found := false
			for _, n := range libs.Names {
				l, _ := libs.Get(n)
				if _, ok := l.Params(parent); ok {
					found = true
				}
			}
			if !found {
				return nil, fmt.Errorf("%s: slot %q: %q is not a component of either library", w.File, slot, parent)
			}
		}
	}
	// Build both libraries now, so a schema the language can't load fails at startup.
	for _, n := range libs.Names {
		if _, err := s.Library(n); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Set) loadVendorJSON(dir string) error {
	p := filepath.Join(dir, "vendor.json")
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	v, err := lang.ParseJSON(b)
	if err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	doc, ok := v.(*lang.Object)
	if !ok {
		return fmt.Errorf("%s: must be a JSON object", p)
	}
	for _, k := range doc.Keys() {
		switch k {
		case "scripts":
			list, ok := doc.Value(k).([]lang.Value)
			if !ok {
				return fmt.Errorf("%s: scripts must be an array of file names", p)
			}
			seen := map[string]bool{}
			for _, x := range list {
				name, ok := x.(string)
				if !ok {
					return fmt.Errorf("%s: scripts must be an array of file names", p)
				}
				if seen[name] {
					return fmt.Errorf("%s: script %q is listed twice", p, name)
				}
				seen[name] = true
				if err := s.addLibrary(dir, name); err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}
			}
		case "always":
			b, ok := doc.Value(k).(bool)
			if !ok {
				return fmt.Errorf("%s: always must be true or false", p)
			}
			s.Always = s.Always || b
		default:
			return fmt.Errorf("%s: unknown key %q (want scripts, always)", p, k)
		}
	}
	return nil
}

// cleanRel validates a relative, slash-separated file name inside a dir's vendor/ folder.
func cleanRel(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) || path.Clean(name) != name {
		return fmt.Errorf("script %q: want a relative path such as lib.js", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return fmt.Errorf("script %q: path segments may not start with a dot", name)
		}
	}
	if !strings.HasSuffix(name, ".js") {
		return fmt.Errorf("script %q: not a .js file", name)
	}
	return nil
}

func (s *Set) addLibrary(dir, name string) error {
	if err := cleanRel(name); err != nil {
		return err
	}
	if coreDeps[name] {
		return fmt.Errorf("script %q is part of every page already", name)
	}
	served := "/vendor/" + name
	for _, l := range s.Libraries {
		if l == served {
			return nil // an earlier dir listed it: it loads once, from there
		}
	}
	// A bundled library (assets/vendor) wins, as at /vendor/.
	if _, err := assets.FS.ReadFile("vendor/" + name); err == nil {
		s.Libraries = append(s.Libraries, served)
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "vendor", filepath.FromSlash(name)))
	if err != nil {
		return fmt.Errorf("script %q: not bundled and not in %s", name, filepath.Join(dir, "vendor"))
	}
	s.files["vendor/"+name] = b
	s.Libraries = append(s.Libraries, served)
	return nil
}

func (s *Set) loadWidgets(dir string) ([]*Widget, error) {
	wdir := filepath.Join(dir, "widgets")
	entries, err := os.ReadDir(wdir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	jsonFiles, jsFiles := map[string]bool{}, map[string]bool{}
	for _, e := range entries {
		n := e.Name()
		switch {
		case e.IsDir() || strings.HasPrefix(n, "."):
		case strings.HasSuffix(n, ".json"):
			jsonFiles[strings.TrimSuffix(n, ".json")] = true
		case strings.HasSuffix(n, ".js"):
			jsFiles[strings.TrimSuffix(n, ".js")] = true
		}
	}
	for n := range jsFiles {
		if !jsonFiles[n] {
			return nil, fmt.Errorf("%s: no %s.json declares this widget", filepath.Join(wdir, n+".js"), n)
		}
	}
	names := make([]string, 0, len(jsonFiles))
	for n := range jsonFiles {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []*Widget
	for _, n := range names {
		w, js, err := loadWidget(wdir, n)
		if err != nil {
			return nil, err
		}
		s.files["widgets/"+n+".js"] = js
		out = append(out, w)
	}
	return out, nil
}

func loadWidget(wdir, name string) (*Widget, []byte, error) {
	p := filepath.Join(wdir, name+".json")
	fail := func(format string, a ...any) (*Widget, []byte, error) {
		return nil, nil, fmt.Errorf("%s: %s", p, fmt.Sprintf(format, a...))
	}
	if !nameRe.MatchString(name) {
		return fail("widget name %q must start with an upper-case letter and contain only letters, digits and _", name)
	}
	for _, ln := range libs.Names {
		base, err := libs.Get(ln)
		if err != nil {
			return nil, nil, err
		}
		if _, ok := base.Params(name); ok {
			return fail("%q is already a component of the %s library (widgets add components; they don't replace upstream's)", name, ln)
		}
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, nil, err
	}
	js, err := os.ReadFile(filepath.Join(wdir, name+".js"))
	if err != nil {
		return fail("missing widget script widgets/%s.js", name)
	}
	v, err := lang.ParseJSON(b)
	if err != nil {
		return fail("%v", err)
	}
	doc, ok := v.(*lang.Object)
	if !ok {
		return fail("must be a JSON object")
	}
	c := &Widget{Name: name, Bindable: map[string]bool{}, Actions: map[string]bool{}, Script: "/widgets/" + name + ".js", File: p}
	for _, k := range doc.Keys() {
		val := doc.Value(k)
		switch k {
		case "description":
			if c.Description, ok = val.(string); !ok {
				return fail("description must be a string")
			}
		case "props":
			if c.Props, ok = val.(*lang.Object); !ok {
				return fail("props must be a JSON Schema object")
			}
		case "group":
			if c.Group, ok = val.(string); !ok || c.Group == "" {
				return fail("group must be a non-empty string")
			}
		case "notes":
			if c.Notes, ok = stringList(val); !ok {
				return fail("notes must be an array of strings")
			}
		case "slots":
			if c.Slots, ok = stringList(val); !ok {
				return fail(`slots must be an array of "Parent" or "Parent.prop" strings`)
			}
			if len(c.Slots) == 0 {
				return fail(`slots is empty. Omit it to only list the widget`)
			}
		default:
			return fail("unknown key %q (want description, props, group, notes, slots)", k)
		}
	}
	if strings.TrimSpace(c.Description) == "" {
		return fail("description is required: it is the widget's line in the system prompt")
	}
	if c.Props == nil {
		return fail(`props is required: a JSON Schema {"type": "object", "properties": {...}, "required": [...]}`)
	}
	if err := c.checkProps(); err != nil {
		return fail("props: %v", err)
	}
	if len(c.Notes) > 0 && c.Group == "" {
		return fail("notes need a group: the prompt prints them under the group's heading")
	}
	return c, js, nil
}

func stringList(v lang.Value) ([]string, bool) {
	arr, ok := v.([]lang.Value)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// checkProps validates the props schema, records bindable and action props, and normalizes it
// to what toJSONSchema writes for a z.object (additionalProperties: false, description).
func (c *Widget) checkProps() error {
	p := c.Props.Clone()
	if t := p.Value("type"); t != "object" {
		return fmt.Errorf(`type must be "object", got %s`, lang.JSONString(t))
	}
	props, ok := p.Value("properties").(*lang.Object)
	if !ok {
		if p.Has("properties") {
			return errors.New("properties must be an object")
		}
		props = lang.NewObject()
		p.Set("properties", props)
	}
	if p.Has("required") {
		req, ok := stringList(p.Value("required"))
		if !ok {
			return errors.New("required must be an array of property names")
		}
		for _, r := range req {
			if !props.Has(r) {
				return fmt.Errorf("required names %q, which is not in properties", r)
			}
		}
	}
	clean := lang.NewObject()
	for _, k := range props.Keys() {
		if !identRe.MatchString(k) {
			return fmt.Errorf("property %q: names must be identifiers", k)
		}
		ps, ok := props.Value(k).(*lang.Object)
		if !ok {
			return fmt.Errorf("property %q: schema must be an object", k)
		}
		if b, has := ps.Get("bindable"); has {
			if b != true && b != false {
				return fmt.Errorf("property %q: bindable must be true or false", k)
			}
			c.Bindable[k] = b == true
			ps = ps.Clone()
			ps.Delete("bindable")
		}
		if name, ok := refName(unwrapNullable(ps)); ok && name == "ActionExpression" {
			c.Actions[k] = true
			if c.Bindable[k] {
				return fmt.Errorf("property %q: an action prop can't be bindable", k)
			}
		}
		clean.Set(k, ps)
	}
	p.Set("properties", clean)
	if !p.Has("additionalProperties") {
		p.Set("additionalProperties", false)
	}
	p.Set("description", c.Description)
	c.Props = p
	return nil
}

// refs lists every $ref in a schema.
func refs(v lang.Value, out *[]string) {
	switch x := v.(type) {
	case *lang.Object:
		for _, k := range x.Keys() {
			if k == "$ref" {
				if s, ok := x.Value(k).(string); ok {
					*out = append(*out, s)
				}
				continue
			}
			refs(x.Value(k), out)
		}
	case []lang.Value:
		for _, e := range x {
			refs(e, out)
		}
	}
}

// Stamp describes the files Load reads in dirs (vendor.json, the libraries it lists that are
// in vendor/, widgets/*) by name, size and modification time. It changes when one of them is
// edited, added or removed.
func Stamp(dirs ...string) string {
	var b strings.Builder
	add := func(p string) {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			fmt.Fprintf(&b, "%s %d %d\n", p, st.Size(), st.ModTime().UnixNano())
		}
	}
	for _, dir := range dirs {
		add(filepath.Join(dir, "vendor.json"))
		if raw, err := os.ReadFile(filepath.Join(dir, "vendor.json")); err == nil {
			var doc struct{ Scripts []string }
			if json.Unmarshal(raw, &doc) == nil {
				for _, name := range doc.Scripts {
					if cleanRel(name) == nil {
						add(filepath.Join(dir, "vendor", filepath.FromSlash(name)))
					}
				}
			}
		}
		entries, _ := os.ReadDir(filepath.Join(dir, "widgets"))
		for _, e := range entries {
			if n := e.Name(); !strings.HasPrefix(n, ".") && (strings.HasSuffix(n, ".json") || strings.HasSuffix(n, ".js")) {
				add(filepath.Join(dir, "widgets", n))
			}
		}
	}
	return b.String()
}

// Widgets lists the widgets of all dirs, by name.
func (s *Set) Widgets() []*Widget {
	if s == nil {
		return nil
	}
	return s.widgets
}

// Scripts returns the served paths a page using widgets loads after the core scripts: the
// widget runtime, the libraries, then the widget scripts.
func (s *Set) Scripts() []string {
	if s == nil {
		return nil
	}
	out := []string{RuntimeScript}
	out = append(out, s.Libraries...)
	for _, w := range s.widgets {
		out = append(out, w.Script)
	}
	return out
}

// File returns a script read at Load by its served path without the leading slash:
// vendor/<lib>.js for a library in a dir's vendor/, widgets/<Name>.js for a widget script.
func (s *Set) File(p string) ([]byte, bool) {
	if s == nil {
		return nil, false
	}
	b, ok := s.files[p]
	return b, ok
}

// Empty reports whether the set adds nothing to the libraries.
func (s *Set) Empty() bool { return s == nil || len(s.widgets) == 0 }

// Library returns the language library name extended with the set's widgets.
func (s *Set) Library(name string) (*lang.Library, error) {
	if s.Empty() {
		return libs.Get(name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.libs[name]; ok {
		return l, nil
	}
	spec, err := s.specLocked(name)
	if err != nil {
		return nil, err
	}
	l, err := lang.LoadLibrarySpec(spec)
	if err != nil {
		return nil, fmt.Errorf("widgets in %s, %s library: %w", strings.Join(s.Dirs, ", "), name, err)
	}
	l.SetFormComponent("Form", "name")
	if s.libs == nil {
		s.libs = map[string]*lang.Library{}
	}
	s.libs[name] = l
	return l, nil
}

// Spec returns the LibrarySpec JSON of library name with the set's widgets.
func (s *Set) Spec(name string) ([]byte, error) {
	if s.Empty() {
		return libs.Spec(name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.specLocked(name)
}

func (s *Set) specLocked(name string) ([]byte, error) {
	if b, ok := s.specs[name]; ok {
		return b, nil
	}
	base, err := libs.Spec(name)
	if err != nil {
		return nil, err
	}
	b, err := Extend(base, s.widgets)
	if err != nil {
		return nil, fmt.Errorf("widgets in %s, %s library: %w", strings.Join(s.Dirs, ", "), name, err)
	}
	if s.specs == nil {
		s.specs = map[string][]byte{}
	}
	s.specs[name] = b
	return b, nil
}

// PromptWithTools is Prompt with tool names passed to upstream's prompt generator, which then
// documents Query, Mutation and @Run and lists the tools (PromptOptions.tools upstream).
// With no tools it is Prompt.
func (s *Set) PromptWithTools(name string, eng *textjs.Engine, tools []string) (string, error) {
	opts := map[string]any{}
	if len(tools) > 0 {
		opts["tools"] = tools
	}
	return s.PromptWithOptions(name, eng, opts)
}

// PromptWithOptions is Prompt generated with upstream PromptOptions fields (tools, toolCalls,
// bindings, builtinFunctions, editMode, inlineMode) set over the library's own options. With
// none set it is Prompt.
func (s *Set) PromptWithOptions(name string, eng *textjs.Engine, set map[string]any) (string, error) {
	if len(set) == 0 {
		return s.Prompt(name, eng)
	}
	spec, err := s.Spec(name)
	if err != nil {
		return "", err
	}
	raw, err := libs.PromptOptions(name)
	if err != nil {
		return "", err
	}
	var opts map[string]any
	if err := json.Unmarshal(raw, &opts); err != nil {
		return "", err
	}
	for k, v := range set {
		opts[k] = v
	}
	b, err := json.Marshal(opts)
	if err != nil {
		return "", err
	}
	if eng == nil {
		eng = textjs.Default()
	}
	return eng.SystemPrompt(string(spec), string(b))
}

// Prompt returns upstream's system prompt for library name, generated by lang-core's own
// generateSystemPrompt (in goja) from the extended LibrarySpec. Without widgets it is the
// embedded upstream prompt, byte for byte.
func (s *Set) Prompt(name string, eng *textjs.Engine) (string, error) {
	if s.Empty() {
		return libs.Prompt(name)
	}
	s.mu.Lock()
	if p, ok := s.prompts[name]; ok {
		s.mu.Unlock()
		return p, nil
	}
	spec, err := s.specLocked(name)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	opts, err := libs.PromptOptions(name)
	if err != nil {
		return "", err
	}
	if eng == nil {
		eng = textjs.Default()
	}
	p, err := eng.SystemPrompt(string(spec), string(opts))
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.prompts == nil {
		s.prompts = map[string]string{}
	}
	s.prompts[name] = p
	s.mu.Unlock()
	return p, nil
}
