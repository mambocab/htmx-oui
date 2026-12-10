package render

// Ports of genui-lib/Form, FormControl, Label, Input, TextArea, Buttons and the presentational
// components/FormControl (+Hint), Label, Input, TextArea, Buttons (upstream @openuidev/react-ui).

import (
	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/icons"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// fmRules mirrors `rules = parseStructuredRules(props.rules); hasRules = rules.length > 0`.
func fmRules(el *lang.Element) (lang.Value, bool) {
	r := el.Prop("rules")
	return r, len(lang.ParseStructuredRules(r)) > 0
}

// fmRegister mirrors the components' effect:
//
//	if (!isStreaming && hasRules && formValidation) formValidation.fmRegister(name, rules, getValue)
func fmRegister(c *Ctx, name string, rules lang.Value, hasRules bool, getValue func() lang.Value) {
	if !c.Streaming() && hasRules && c.Validation() {
		c.RegisterValidationFunc(name, rules, getValue)
	}
}

// fmString is String(v) for the values a field can hold (React renders value={v} this way).
func fmString(v lang.Value) string {
	if v == nil {
		return ""
	}
	return lang.ToString(v)
}

func fmIcon(name string, size float64, class string) dom.Node {
	return dom.Raw(icons.SVG(icons.Resolve(name), size, class))
}

func init() {
	register("", "Form", func(c *Ctx, el *lang.Element) dom.Node {
		fc := c.WithForm(Str(el, "name"))
		return dom.E("div").Attr("role", "form").Css("display", "flex", "flex-direction", "column", "gap", "16px").Add(
			fc.Child("fields").Render(el.Prop("fields")),
			fc.Child("buttons").Render(el.Prop("buttons")),
		)
	})

	register("", "FormControl", func(c *Ctx, el *lang.Element) dom.Node {
		input := Elem(el.Prop("input"))
		var fieldName string
		isRequired := false
		if input != nil {
			switch n := input.Prop("name").(type) {
			case string:
				fieldName = n
			case *lang.Object:
				fieldName, _ = n.Value("name").(string)
			}
			if r, ok := input.Prop("rules").(*lang.Object); ok && r.Value("required") == true {
				isRequired = true
			}
		}
		errMsg := ""
		if fieldName != "" && c.Validation() {
			errMsg = c.FieldError(fieldName)
		}
		label := dom.E("label").Class("openui-label", "text-sm font-medium").AttrIf(fieldName != "", "for", fieldName).
			Add(dom.Text(Str(el, "label")))
		if isRequired {
			label.Add(dom.E("span").Class("openui-label-required-asterisk").Add(dom.Text("*")))
		}
		fc := dom.E("div").Class("openui-form-control").Add(label, c.Render(el.Prop("input")))
		if errMsg != "" {
			fc.Add(dom.E("div").Class("openui-hint", "openui-hint-error").Add(fmIcon("alert-circle", 14, ""), dom.Text(errMsg)))
		} else if h := Str(el, "hint"); h != "" {
			fc.Add(dom.E("div").Class("openui-hint").Add(dom.Text(h)))
		}
		return fc
	})

	register("", "Label", func(c *Ctx, el *lang.Element) dom.Node {
		return dom.E("label").Class("openui-label").Add(dom.Text(Str(el, "text")))
	})

	register("", "Input", func(c *Ctx, el *lang.Element) dom.Node {
		name := Str(el, "name")
		prop := el.Prop("value")
		value := c.StateField(name, prop)
		rules, hasRules := fmRules(el)
		fmRegister(c, name, rules, hasRules, func() lang.Value { return value })
		in := dom.E("input").Attr("autocomplete", "off").Class("openui-input", "openui-input-medium").
			Attr("id", name).Attr("name", name).
			Attr("placeholder", StrOr(el, "placeholder", "")).
			Attr("type", StrOr(el, "type", "text")).
			Attr("value", fmString(value)).
			BoolAttr("disabled", c.Streaming())
		return fmBindText(c, in, name, prop, rules, hasRules)
	})

	register("", "TextArea", func(c *Ctx, el *lang.Element) dom.Node {
		name := Str(el, "name")
		prop := el.Prop("value")
		value := c.StateField(name, prop)
		rules, hasRules := fmRules(el)
		fmRegister(c, name, rules, hasRules, func() lang.Value { return value })
		rows := "3"
		if n, ok := Num(el, "rows"); ok && n != 0 && n == n {
			rows = lang.FormatNumber(n)
		}
		ta := dom.E("textarea").Class("openui-textarea").Attr("name", name).
			Attr("placeholder", StrOr(el, "placeholder", "")).
			BoolAttr("disabled", c.Streaming()).
			Attr("rows", rows).
			Add(dom.Text(fmString(value)))
		return fmBindText(c, ta, name, prop, rules, hasRules)
	})

	register("", "Buttons", func(c *Ctx, el *lang.Element) dom.Node {
		variant := "openui-buttons-horizontal"
		if Str(el, "direction") == "column" {
			variant = "openui-buttons-vertical"
		}
		return dom.E("div").Class("openui-buttons", variant).Add(c.Render(el.Prop("buttons")))
	})
}

// fmBindText wires Input/TextArea handlers:
//
//	onFocus  → formValidation?.clearFieldError(name)
//	onChange → field.setValue(v); if (hasRules) formValidation?.clearFieldError(name)
//	onBlur   → if (hasRules) formValidation?.validateField(name, e.target.value, rules)
//
// A focus only matters when the field shows an error, so it is only posted then.
func fmBindText(c *Ctx, el *dom.Element, name string, prop, rules lang.Value, hasRules bool) *dom.Element {
	validation := c.Validation()
	triggers := []string{"input"}
	id := c.On("field", "input", func(ev Event) {
		c.SetStateField(name, prop, fmString(ev.Value), "")
		if hasRules && validation {
			c.ClearFieldError(name)
		}
	})
	if validation && c.FieldError(name) != "" {
		c.On("field", "focus", func(Event) { c.ClearFieldError(name) })
		triggers = append(triggers, "focus")
	}
	if hasRules && validation {
		c.On("field", "blur", func(ev Event) { c.ValidateField(name, fmString(ev.Value), rules) })
		triggers = append(triggers, "blur")
	}
	return Bind(el, id, triggers...)
}
