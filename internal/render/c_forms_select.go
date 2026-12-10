package render

// Ports of genui-lib/Select (+SelectItem) and components/Select (Radix Select). The server renders
// the closed trigger; forms.js builds Radix's popover (portal, listbox, keyboard) on open and posts
// the chosen value.

import (
	"encoding/json"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

var fmSelectSizes = map[string]string{"small": "sm", "medium": "md", "large": "lg"}

// fmOption is one Radix Select item: value, text, and options for the item rendering.
type fmOption struct {
	Value string `json:"v"`
	Label string `json:"l"`
}

// fmSelectConfig is what forms.js needs to build the popover.
type fmSelectConfig struct {
	Items []fmOption `json:"items"`
	Value string     `json:"value"`
	Size  string     `json:"size"`
	// Kind selects item/content variants: "" (components/Select), "slider" (SliderBlock).
	Kind string `json:"kind,omitempty"`
}

// fmSelectTrigger renders components/Select's closed fmSelectTrigger with SelectValue: the selected
// item's text, or the placeholder (data-placeholder) when value is "".
func fmSelectTrigger(size, value, placeholder string, items []fmOption, disabled bool) *dom.Element {
	t := dom.E("button").Attr("type", "button").Attr("role", "combobox").Attr("aria-expanded", "false").
		Attr("aria-autocomplete", "none").Attr("dir", "ltr").Attr("data-state", "closed").
		BoolAttr("disabled", disabled).BoolAttr("data-disabled", disabled).
		BoolAttr("data-placeholder", value == "").
		Class("openui-select-trigger", "openui-select-trigger-"+size)
	span := dom.E("span").Css("pointer-events", "none")
	if value == "" {
		span.Add(dom.Text(placeholder))
	} else {
		for _, it := range items {
			if it.Value == value {
				span.Add(dom.Text(it.Label))
				break
			}
		}
	}
	return t.Add(span, fmIcon("chevron-down", 24, "openui-select-trigger-icon"))
}

// fmSelectData encodes the popover config for forms.js.
func fmSelectData(t *dom.Element, cfg fmSelectConfig) *dom.Element {
	if cfg.Items == nil {
		cfg.Items = []fmOption{}
	}
	b, _ := json.Marshal(cfg)
	return t.Attr("data-oui-select", string(b))
}

func init() {
	register("", "SelectItem", func(c *Ctx, el *lang.Element) dom.Node { return nil })

	register("", "Select", func(c *Ctx, el *lang.Element) dom.Node {
		name := Str(el, "name")
		prop := el.Prop("value")
		fieldValue := c.StateField(name, prop)
		rules, hasRules := fmRules(el)
		var items []fmOption
		for _, it := range List(el, "items") {
			ie := Elem(it)
			if ie == nil {
				continue
			}
			v := ie.Prop("value")
			if !lang.Truthy(v) {
				continue
			}
			label := ie.Prop("label")
			if !lang.Truthy(label) {
				label = v
			}
			items = append(items, fmOption{Value: fmString(v), Label: fmString(label)})
		}
		value := fmString(fieldValue)
		fmRegister(c, name, rules, hasRules, func() lang.Value { return fieldValue })
		size := fmSelectSizes[Str(el, "size")]
		if size == "" {
			size = "md"
		}
		validation := c.Validation()
		id := c.On("select", "change", func(ev Event) {
			v := fmString(ev.Value)
			c.SetStateField(name, prop, v, "")
			if hasRules && validation {
				c.ValidateField(name, v, rules)
			}
		})
		t := fmSelectTrigger(size, value, StrOr(el, "placeholder", "Select..."), items, c.Streaming())
		return Bind(fmSelectData(t, fmSelectConfig{Items: items, Value: value, Size: size}), id, "oui-change")
	})
}
