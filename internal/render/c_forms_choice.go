package render

// Ports of genui-lib/CheckBoxGroup, RadioGroup, SwitchGroup, Chips, OptionCards and the
// presentational components (Radix Checkbox, RadioGroup, Switch). Clicks post to the server, which
// computes the new value exactly as the upstream handlers do; forms.js adds Radix's keyboard model.

import (
	"strconv"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

const fmCheckSVG = `<svg width="10" height="8" viewBox="0 0 10 8" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M9 1L3.5 6.5L1 4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"></path></svg>`

const fmRadioSVG = `<svg width="16" height="16" fill="none" viewBox="0 0 16 16" class="openui-radio-item-svg"><path fill="currentColor" d="M1 8a7 7 0 1 1 14 0A7 7 0 0 1 1 8Z" class="openui-radio-item-svg-path"></path><path stroke="currentColor" d="M1.5 8a6.5 6.5 0 1 1 13 0 6.5 6.5 0 0 1-13 0Z" class="openui-radio-item-svg-border"></path><path fill="currentColor" d="M4 8a4 4 0 1 1 8 0 4 4 0 0 1-8 0Z" class="openui-radio-item-svg-inner"></path></svg>`

func fmState(on bool) string {
	if on {
		return "checked"
	}
	return "unchecked"
}

// fmBoolItem is one CheckBoxItem/SwitchItem.
type fmBoolItem struct {
	name, label, description string
	defaultChecked           lang.Value
}

func fmBoolItems(el *lang.Element) []fmBoolItem {
	var out []fmBoolItem
	for _, it := range List(el, "items") {
		ie := Elem(it)
		if ie == nil {
			continue
		}
		out = append(out, fmBoolItem{
			name: Str(ie, "name"), label: Str(ie, "label"), description: Str(ie, "description"),
			defaultChecked: ie.Prop("defaultChecked"),
		})
	}
	return out
}

// fmAggregate mirrors getAggregate: stored?.[name] ?? defaultChecked ?? false per item.
func fmAggregate(stored lang.Value, items []fmBoolItem) *lang.Object {
	res := lang.NewObject()
	so, _ := stored.(*lang.Object)
	for _, it := range items {
		var v lang.Value
		if so != nil {
			v = so.Value(it.name)
		}
		if v == nil {
			v = it.defaultChecked
		}
		if v == nil {
			v = false
		}
		res.Set(it.name, v)
	}
	return res
}

// fmChecked mirrors `aggregate[name] ?? defaultChecked ?? false` used as Radix `checked`
// (a truthy non-boolean is still "checked" for Radix's isChecked... upstream passes booleans).
func fmChecked(agg *lang.Object, it fmBoolItem) bool {
	v := agg.Value(it.name)
	if v == nil {
		v = it.defaultChecked
	}
	return lang.Truthy(v)
}

func init() {
	register("", "CheckBoxItem", func(c *Ctx, el *lang.Element) dom.Node { return nil })
	register("", "RadioItem", func(c *Ctx, el *lang.Element) dom.Node { return nil })
	register("", "SwitchItem", func(c *Ctx, el *lang.Element) dom.Node { return nil })
	register("", "ChipItem", func(c *Ctx, el *lang.Element) dom.Node { return nil })
	register("", "OptionCard", func(c *Ctx, el *lang.Element) dom.Node { return nil })

	register("", "CheckBoxGroup", func(c *Ctx, el *lang.Element) dom.Node {
		name := Str(el, "name")
		prop := el.Prop("value")
		stored := c.StateField(name, prop)
		rules, hasRules := fmRules(el)
		items := fmBoolItems(el)
		fmRegister(c, name, rules, hasRules, func() lang.Value { return stored })
		if len(items) == 0 {
			return nil
		}
		streaming := c.Streaming()
		validation := c.Validation()
		agg := fmAggregate(stored, items)
		group := dom.E("div").Class("openui-checkbox-group", "openui-checkbox-group-clear")
		for i, it := range items {
			it := it
			ic := c.Child(strconv.Itoa(i))
			checked := fmChecked(agg, it)
			id := ic.ID("cb")
			hid := ic.On("cb", "click", func(Event) {
				next := fmAggregate(stored, items).Clone()
				next.Set(it.name, !checked)
				c.SetStateField(name, prop, next, "")
				if hasRules && validation {
					c.ValidateField(name, next, rules)
				}
			})
			root := dom.E("button").Attr("type", "button").Attr("role", "checkbox").
				Attr("aria-checked", strconv.FormatBool(checked)).Attr("data-state", fmState(checked)).
				BoolAttr("disabled", streaming).BoolAttr("data-disabled", streaming).
				Attr("value", "on").Attr("id", id).Class("openui-checkbox-item-root")
			if checked {
				root.Add(dom.E("span").Attr("data-state", "checked").BoolAttr("data-disabled", streaming).
					Class("openui-checkbox-item-indicator").Css("pointer-events", "none").Add(dom.Raw(fmCheckSVG)))
			}
			Bind(root, hid, "click")
			content := dom.E("div").Class("openui-checkbox-item-content")
			if it.label != "" {
				content.Add(dom.E("label").Attr("for", id).Class("openui-checkbox-item-label").Add(dom.Text(it.label)))
			}
			if it.description != "" {
				content.Add(dom.E("p").Class("openui-checkbox-item-description").Add(dom.Text(it.description)))
			}
			group.Add(dom.E("label").Attr("for", id).Class("openui-checkbox-item-container").Add(root, content))
		}
		return group
	})

	register("", "SwitchGroup", func(c *Ctx, el *lang.Element) dom.Node {
		name := Str(el, "name")
		prop := el.Prop("value")
		stored := c.StateField(name, prop)
		items := fmBoolItems(el)
		if len(items) == 0 {
			return nil
		}
		streaming := c.Streaming()
		agg := fmAggregate(stored, items)
		variant := StrOr(el, "variant", "clear")
		vclass := map[string]string{"clear": "openui-switch-group-clear", "card": "openui-switch-group-card", "sunk": "openui-switch-group-sunk"}[variant]
		group := dom.E("div").Class("openui-switch-group", vclass)
		for i, it := range items {
			it := it
			ic := c.Child(strconv.Itoa(i))
			checked := fmChecked(agg, it)
			id := ic.ID("sw")
			hid := ic.On("sw", "click", func(Event) {
				next := fmAggregate(stored, items).Clone()
				next.Set(it.name, !checked)
				c.SetStateField(name, prop, next, "")
			})
			root := dom.E("button").Attr("type", "button").Attr("role", "switch").
				Attr("aria-checked", strconv.FormatBool(checked)).Attr("data-state", fmState(checked)).
				BoolAttr("disabled", streaming).BoolAttr("data-disabled", streaming).
				Attr("value", "on").Attr("id", id).Class("openui-switch-item-root").
				Add(dom.E("span").Attr("data-state", fmState(checked)).BoolAttr("data-disabled", streaming).Class("openui-switch-item-thumb"))
			Bind(root, hid, "click")
			content := dom.E("div").Class("openui-switch-item-content")
			if it.label != "" {
				content.Add(dom.E("label").Attr("for", id).Class("openui-switch-item-label").Add(dom.Text(it.label)))
			}
			if it.description != "" {
				content.Add(dom.E("p").Class("openui-switch-item-description").Add(dom.Text(it.description)))
			}
			group.Add(dom.E("div").Class("openui-switch-item-container").Add(root, content))
		}
		return group
	})

	register("", "RadioGroup", func(c *Ctx, el *lang.Element) dom.Node {
		name := Str(el, "name")
		prop := el.Prop("value")
		fieldValue := c.StateField(name, prop)
		rules, hasRules := fmRules(el)
		items := List(el, "items")
		value := fieldValue
		if value == nil {
			value = el.Prop("defaultValue")
		}
		fmRegister(c, name, rules, hasRules, func() lang.Value { return fieldValue })
		if len(items) == 0 {
			return nil
		}
		streaming := c.Streaming()
		validation := c.Validation()
		cur := fmString(value)
		// Radix RadioGroup: disabled sets aria-disabled; RovingFocusGroup's tab stop is -1 when no
		// item is focusable.
		tab := "0"
		if streaming {
			tab = "-1"
		}
		group := dom.E("div").Attr("role", "radiogroup").Attr("aria-required", "false").
			AttrIf(streaming, "aria-disabled", "true").
			BoolAttr("data-disabled", streaming).Attr("dir", "ltr").
			Class("openui-radio-group", "openui-radio-group-clear").Attr("tabindex", tab).Css("outline", "none")
		for i, it := range items {
			ie := Elem(it)
			var iv, label, desc string
			if ie != nil {
				iv, label, desc = fmString(ie.Prop("value")), Str(ie, "label"), Str(ie, "description")
			}
			ic := c.Child(strconv.Itoa(i))
			checked := iv == cur
			id := ic.ID("radio")
			hid := ic.On("radio", "click", func(Event) {
				if checked { // Radix only calls onValueChange for an unchecked item
					return
				}
				c.SetStateField(name, prop, iv, "")
				if hasRules && validation {
					c.ValidateField(name, iv, rules)
				}
			})
			root := dom.E("button").Attr("type", "button").Attr("role", "radio").
				Attr("aria-checked", strconv.FormatBool(checked)).Attr("data-state", fmState(checked)).
				BoolAttr("data-disabled", streaming).BoolAttr("disabled", streaming).
				Attr("value", iv).Attr("id", id).Class("openui-radio-item-root").
				Attr("tabindex", "-1").Attr("data-radix-collection-item", "").Add(dom.Raw(fmRadioSVG))
			Bind(root, hid, "click")
			content := dom.E("div").Class("openui-radio-item-content")
			if label != "" {
				content.Add(dom.E("label").Attr("for", id).Class("openui-radio-item-label").Add(dom.Text(label)))
			}
			if desc != "" {
				content.Add(dom.E("p").Class("openui-radio-item-description").Add(dom.Text(desc)))
			}
			group.Add(dom.E("label").Attr("for", id).Class("openui-radio-item-container").Add(root, content))
		}
		return group
	})

	register("", "Chips", func(c *Ctx, el *lang.Element) dom.Node {
		sel := fmSelection(c, el, "Chips", "multiple")
		list := dom.E("div").Class("openui-chips").Attr("role", "listbox").
			Attr("aria-multiselectable", strconv.FormatBool(sel.typ == "multiple"))
		for i, ie := range sel.items {
			v := Str(ie, "value")
			selected := sel.has(v)
			disabled := sel.streaming || ie.Prop("disabled") == true
			ic := c.Child(strconv.Itoa(i))
			b := dom.E("button").Attr("type", "button").Attr("role", "option").
				Attr("aria-selected", strconv.FormatBool(selected)).BoolAttr("disabled", disabled).
				Class("openui-chip-item", fmIf(selected, "openui-chip-item--selected"), fmIf(disabled, "openui-chip-item--disabled"))
			if lang.Truthy(ie.Prop("icon")) {
				b.Add(dom.E("span").Class("openui-chip-item__icon").Add(ic.Child("icon").Render(ie.Prop("icon"))))
			}
			b.Add(dom.E("span").Class("openui-chip-item__text").Add(dom.Text(Str(ie, "label"))))
			list.Add(Bind(b, ic.On("chip", "click", func(Event) { sel.toggle(v) }), "click"))
		}
		return list
	})

	register("", "OptionCards", func(c *Ctx, el *lang.Element) dom.Node {
		sel := fmSelection(c, el, "OptionCards", "single")
		n := len(sel.items)
		role := "group"
		itemRole := "checkbox"
		if sel.typ == "single" {
			role, itemRole = "radiogroup", "radio"
		}
		grid := dom.E("div").Class("openui-option-cards__grid", "openui-option-cards__grid--responsive",
			fmIf(n%2 == 1, "openui-option-cards__grid--odd-count"))
		idx := 0
		for _, inRow := range fmRowConfiguration(n, 3) {
			row := dom.E("div").Class("openui-option-cards__row", "openui-option-cards__row--"+strconv.Itoa(inRow))
			for k := 0; k < inRow && idx < n; k++ {
				i := idx
				idx++
				ie := sel.items[i]
				ic := c.Child(strconv.Itoa(i))
				v := Str(ie, "value")
				selected := sel.has(v)
				disabled := sel.streaming || ie.Prop("disabled") == true
				top := ie.Prop("topContent")
				content := dom.E("div").Class("openui-option-card__content")
				if top != nil {
					variant := "icon"
					if te := Elem(top); te != nil {
						if _, ok := te.Prop("src").(string); ok {
							variant = "image"
						}
					}
					content.Add(dom.E("div").Class("openui-option-card__top", "openui-option-card__top--"+variant).
						Add(ic.Child("top").Render(top)))
				}
				text := dom.E("div").Class("openui-option-card__text").Add(
					dom.E("div").Class("openui-option-card__title").Add(c.Text("InlineMarkdownRenderer", map[string]any{"content": Str(ie, "title")})))
				if sub := Str(ie, "subtitle"); sub != "" {
					text.Add(dom.E("div").Class("openui-option-card__subtitle").Add(c.Text("InlineMarkdownRenderer", map[string]any{"content": sub})))
				}
				b := dom.E("button").Attr("type", "button").Attr("role", itemRole).
					Attr("aria-checked", strconv.FormatBool(selected)).BoolAttr("disabled", disabled).
					Class("openui-option-card", fmIf(selected, "openui-option-card--selected"), fmIf(disabled, "openui-option-card--disabled")).
					Add(content.Add(text))
				Bind(b, ic.On("card", "click", func(Event) { sel.toggle(v) }), "click")
				row.Add(dom.E("div").Class("openui-option-cards__item").Add(b))
			}
			grid.Add(row)
		}
		return dom.E("div").Class("openui-option-cards").Attr("role", role).Add(grid)
	})
}

func fmIf(cond bool, s string) string {
	if cond {
		return s
	}
	return ""
}

// fmSel is the shared state of Chips and OptionCards (genui-lib selectionFieldUtils).
type fmSel struct {
	typ       string
	items     []*lang.Element
	selection []string
	streaming bool
	toggle    func(v string)
}

func (s *fmSel) has(v string) bool {
	for _, x := range s.selection {
		if x == v {
			return true
		}
	}
	return false
}

func fmStrings(a []lang.Value) []string {
	out := []string{}
	for _, v := range a {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// fmNormalizeSelection mirrors normalizeSelection(type, storedValue, defaultValue).
func fmNormalizeSelection(typ string, stored, def lang.Value) []string {
	first := func(v lang.Value) (string, bool) {
		switch x := v.(type) {
		case string:
			return x, true
		case []lang.Value:
			if len(x) > 0 {
				if s, ok := x[0].(string); ok {
					return s, true
				}
			}
		}
		return "", false
	}
	one := func(s string) []string {
		if s == "" {
			return []string{}
		}
		return []string{s}
	}
	if typ == "single" {
		if s, ok := first(stored); ok {
			return one(s)
		}
		if s, ok := first(def); ok {
			return one(s)
		}
		return []string{}
	}
	if a, ok := stored.([]lang.Value); ok {
		return fmStrings(a)
	}
	if s, ok := stored.(string); ok {
		return one(s)
	}
	if a, ok := def.([]lang.Value); ok {
		return fmStrings(a)
	}
	if s, ok := def.(string); ok {
		return one(s)
	}
	return []string{}
}

// fmStoredDefault mirrors getStoredDefaultValue.
func fmStoredDefault(typ string, def lang.Value) lang.Value {
	if typ == "single" {
		switch x := def.(type) {
		case string:
			if x == "" {
				return nil
			}
			return x
		case []lang.Value:
			if len(x) > 0 {
				if s, ok := x[0].(string); ok && s != "" {
					return s
				}
			}
		}
		return nil
	}
	switch x := def.(type) {
	case []lang.Value:
		return fmStringValues(fmStrings(x))
	case string:
		if x == "" {
			return []lang.Value{}
		}
		return []lang.Value{x}
	}
	return nil
}

func fmStringValues(a []string) []lang.Value {
	out := make([]lang.Value, len(a))
	for i, s := range a {
		out[i] = s
	}
	return out
}

// fmSelection runs the shared ChipsRenderer/OptionCardsRenderer logic: selection, default
// hydration, validation registration and the toggle handler.
func fmSelection(c *Ctx, el *lang.Element, componentType, defType string) *fmSel {
	name := Str(el, "name")
	typ := defType
	if t, ok := el.Prop("type").(string); ok {
		typ = t
	}
	rules, hasRules := fmRules(el)
	var items []*lang.Element
	for _, it := range List(el, "items") {
		if ie := Elem(it); ie != nil && lang.Truthy(ie.Prop("value")) {
			items = append(items, ie)
		}
	}
	existing := c.FieldValue(name)
	def := el.Prop("defaultValue")
	selection := fmNormalizeSelection(typ, existing, def)
	storedDefault := fmStoredDefault(typ, def)
	c.SetDefaultValue(componentType, name, existing, storedDefault)
	streaming := c.Streaming()
	validation := c.Validation()
	fmRegister(c, name, rules, hasRules, func() lang.Value {
		v := c.FieldValue(name)
		if v == nil {
			v = storedDefault
		}
		if typ == "single" {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
			return nil
		}
		if a, ok := v.([]lang.Value); ok && len(a) > 0 {
			return a
		}
		return nil
	})
	s := &fmSel{typ: typ, items: items, selection: selection, streaming: streaming}
	s.toggle = func(itemValue string) {
		if streaming {
			return
		}
		var next []string
		if typ == "single" {
			if len(selection) > 0 && selection[0] == itemValue {
				next = []string{}
			} else {
				next = []string{itemValue}
			}
		} else if s.has(itemValue) {
			for _, x := range selection {
				if x != itemValue {
					next = append(next, x)
				}
			}
		} else {
			next = append(append([]string{}, selection...), itemValue)
		}
		var stored, validationValue lang.Value
		if typ == "single" {
			if len(next) > 0 {
				stored = next[0]
			}
			validationValue = stored
		} else {
			stored = fmStringValues(next)
			if len(next) > 0 {
				validationValue = stored
			}
		}
		c.SetFieldValue(componentType, name, stored, true)
		if hasRules && validation {
			c.ValidateField(name, validationValue, rules)
		}
	}
	return s
}

// fmRowConfiguration mirrors components/_shared/cards getRowConfiguration.
func fmRowConfiguration(n, maxPerRow int) []int {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return []int{1}
	}
	rep := func(k, v int) []int {
		out := make([]int, k)
		for i := range out {
			out[i] = v
		}
		return out
	}
	if maxPerRow == 2 {
		r := rep(n/2, 2)
		if n%2 == 1 {
			r = append(r, 1)
		}
		return r
	}
	if n%3 == 0 {
		return rep(n/3, 3)
	}
	if n%3 == 2 {
		r := rep(n/3, 3)
		at := (len(r) + 1) / 2
		return append(r[:at], append([]int{2}, r[at:]...)...)
	}
	return append(rep((n-4)/3, 3), 2, 2)
}
