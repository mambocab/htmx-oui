package widgets

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/mambocab/htmx-oui/internal/lang"
)

var bindingSig = regexp.MustCompile(`(\w+)\??: \$binding<`)

// Extend returns a LibrarySpec (the JSON of library.toSpec()) with the widgets comps added, as
// library.extend({components: {add: [{component, slots}]}}) followed by toSpec() would write
// it: each widget gets its $defs entry, a top-level property, a components entry with its
// signature and description, and joins the content-slot unions its Slots name (none without
// Slots, as upstream: the component is only listed); parents whose union grew get their
// signature rebuilt. Groups with the same name as an existing componentGroup join it; new
// groups go last. With no widgets it returns base unchanged.
func Extend(base []byte, comps []*Widget) ([]byte, error) {
	if len(comps) == 0 {
		return base, nil
	}
	v, err := lang.ParseJSON(base)
	if err != nil {
		return nil, err
	}
	doc, ok := v.(*lang.Object)
	if !ok {
		return nil, errors.New("library spec must be a JSON object")
	}
	schema, _ := doc.Value("schema").(*lang.Object)
	defs, _ := schema.Value("$defs").(*lang.Object)
	properties, _ := schema.Value("properties").(*lang.Object)
	components, _ := doc.Value("components").(*lang.Object)
	if defs == nil || properties == nil || components == nil {
		return nil, errors.New("library spec has no schema.$defs, schema.properties or components")
	}
	isComponent := func(name string) bool { return properties.Has(name) }
	widgetNames := map[string]bool{}
	for _, c := range comps {
		widgetNames[c.Name] = true
	}

	// Refs must name a $defs entry of this library or another widget.
	for _, c := range comps {
		var rs []string
		refs(c.Props, &rs)
		for _, r := range rs {
			name, ok := strings.CutPrefix(r, "#/$defs/")
			if !ok || !(defs.Has(name) || widgetNames[name]) {
				return nil, fmt.Errorf("widget %s: $ref %q names no type of this library (want #/$defs/<Component> or #/$defs/ActionExpression)", c.Name, r)
			}
		}
	}

	// Content slots, as extend.ts findContentSlots: a prop whose type (maybe nullable or in
	// arrays) is a union with a component member. Collected before anything is added.
	type slot struct {
		path  string
		union *lang.Object
	}
	var slots []slot
	for _, name := range defs.Keys() {
		if !isComponent(name) {
			continue
		}
		def, _ := defs.Value(name).(*lang.Object)
		props, _ := def.Value("properties").(*lang.Object)
		for _, prop := range props.Keys() {
			if u := slotUnion(props.Value(prop), isComponent); u != nil {
				slots = append(slots, slot{name + "." + prop, u})
			}
		}
	}
	slotByPath := map[string]*lang.Object{}
	var slotPaths []string
	for _, s := range slots {
		slotByPath[s.path] = s.union
		slotPaths = append(slotPaths, s.path)
	}
	// Parents' signatures must be reproducible before we rebuild them.
	rebuilt := map[string]bool{}
	for _, c := range comps {
		for _, req := range c.Slots {
			p, err := resolveSlot(req, c.Name, slotPaths, isComponent)
			if err != nil {
				return nil, err
			}
			if p == "" {
				continue // the parent is not in this library
			}
			u := slotByPath[p]
			if !unionHas(u, c.Name) {
				key := "anyOf"
				if _, ok := u.Value("oneOf").([]lang.Value); ok {
					key = "oneOf"
				}
				opts, _ := u.Value(key).([]lang.Value)
				u.Set(key, append(append([]lang.Value(nil), opts...), lang.ObjectOf("$ref", "#/$defs/"+c.Name)))
			}
			rebuilt[strings.SplitN(p, ".", 2)[0]] = true
		}
	}

	required, _ := schema.Value("required").([]lang.Value)
	for _, c := range comps {
		defs.Set(c.Name, c.Props)
		properties.Set(c.Name, lang.ObjectOf("$ref", "#/$defs/"+c.Name))
		required = append(required, c.Name)
		components.Set(c.Name, lang.ObjectOf("signature", Signature(c.Name, c.Props, c.Bindable), "description", c.Description))
	}
	schema.Set("required", required)

	for _, name := range components.Keys() {
		if !rebuilt[name] {
			continue
		}
		entry, _ := components.Value(name).(*lang.Object)
		old, _ := entry.Value("signature").(string)
		bindable := map[string]bool{}
		for _, m := range bindingSig.FindAllStringSubmatch(old, -1) {
			bindable[m[1]] = true
		}
		def, _ := defs.Value(name).(*lang.Object)
		entry = entry.Clone()
		entry.Set("signature", Signature(name, def, bindable))
		components.Set(name, entry)
	}

	groups, _ := doc.Value("componentGroups").([]lang.Value)
	for _, c := range comps {
		if c.Group == "" {
			continue // upstream's prompt lists ungrouped components under "Other"
		}
		var g *lang.Object
		for i, x := range groups {
			if o, ok := x.(*lang.Object); ok && o.Value("name") == c.Group {
				g = o.Clone()
				groups[i] = g
				break
			}
		}
		if g == nil {
			g = lang.ObjectOf("name", c.Group, "components", []lang.Value{})
			groups = append(groups, g)
		}
		names, _ := g.Value("components").([]lang.Value)
		g.Set("components", append(append([]lang.Value(nil), names...), c.Name))
		if len(c.Notes) > 0 {
			notes, _ := g.Value("notes").([]lang.Value)
			notes = append([]lang.Value(nil), notes...)
			for _, n := range c.Notes {
				notes = append(notes, n)
			}
			g.Set("notes", notes)
		}
	}
	if groups != nil {
		doc.Set("componentGroups", groups)
	}
	return lang.AppendJSON(nil, doc), nil
}

// slotUnion mirrors extend.ts slotUnion: the union object of a content slot, or nil.
func slotUnion(schema lang.Value, isComponent func(string) bool) *lang.Object {
	o, ok := unwrapNullable(schema).(*lang.Object)
	if !ok {
		return nil
	}
	if o.Value("type") == "array" {
		return slotUnion(o.Value("items"), isComponent)
	}
	opts, ok := o.Value("anyOf").([]lang.Value)
	if !ok {
		opts, ok = o.Value("oneOf").([]lang.Value)
	}
	if !ok {
		return nil
	}
	for _, opt := range opts {
		if n, ok := refName(opt); ok && isComponent(n) {
			return o
		}
	}
	return nil
}

func unionHas(u *lang.Object, name string) bool {
	opts, ok := u.Value("anyOf").([]lang.Value)
	if !ok {
		opts, _ = u.Value("oneOf").([]lang.Value)
	}
	for _, opt := range opts {
		if n, ok := refName(opt); ok && n == name {
			return true
		}
	}
	return false
}

// resolveSlot mirrors extend.ts resolveSlot: "Card.children" stays, "Card" means Card's one
// content slot. It returns "" when the parent is not a component of this library (the other
// library may have it; Load checks that some library does).
func resolveSlot(req, name string, slots []string, isComponent func(string) bool) (string, error) {
	for _, s := range slots {
		if s == req {
			return s, nil
		}
	}
	parent := strings.SplitN(req, ".", 2)[0]
	var candidates []string
	for _, s := range slots {
		if strings.HasPrefix(s, parent+".") {
			candidates = append(candidates, s)
		}
	}
	if !strings.Contains(req, ".") && len(candidates) == 1 {
		return candidates[0], nil
	}
	what := fmt.Sprintf("slot %q for %q", req, name)
	if !isComponent(parent) {
		return "", nil
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("%s: %q has no content slot (a prop whose type is a union of components)", what, parent)
	}
	return "", fmt.Errorf("%s must be one content slot. Candidates: %s", what, strings.Join(candidates, ", "))
}
