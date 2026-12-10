package render

// Ports of genui-lib/Button, genui-lib/Buttons and components/Button.

import (
	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

var buttonVariantMap = map[string]string{"primary": "primary", "secondary": "secondary", "ghost": "tertiary", "tertiary": "tertiary"}

func init() {
	register("", "Button", func(c *Ctx, el *lang.Element) dom.Node {
		label := Str(el, "label")
		variant := buttonVariantMap[KeyOr(el, "variant", "")]
		if variant == "" {
			variant = "primary"
		}
		b := ButtonBase(variant, KeyOr(el, "size", "medium"), Str(el, "type")).
			BoolAttr("disabled", c.Streaming()).
			Add(dom.Text(label))
		action := Plan(el, "action")
		rawVariant := StrOr(el, "variant", "primary")
		id := c.On("btn", "click", func(Event) {
			// Validate the form for primary buttons before firing the action.
			if c.Validation() && rawVariant == "primary" {
				if action != nil {
					needs := false
					for _, s := range action.Steps {
						if s.Type == lang.StepContinueConversation || s.Type == lang.StepCustomAction ||
							(s.Type == lang.StepRun && s.RefType == "mutation") {
							needs = true
						}
					}
					if needs && !c.ValidateForm() {
						return
					}
				} else if !c.ValidateForm() {
					return
				}
			}
			c.TriggerAction(label, action)
		})
		return Bind(b, id, "click")
	})
}

// ButtonBase is components/Button's <button> with its classes. buttonType "destructive" selects
// the destructive variants; anything else is "normal".
func ButtonBase(variant, size, buttonType string) *dom.Element {
	normal := map[string]string{"primary": "openui-button-base-primary", "secondary": "openui-button-base-secondary", "tertiary": "openui-button-base-tertiary"}
	destructive := map[string]string{"primary": "openui-button-base-destructive-primary", "secondary": "openui-button-base-destructive-secondary", "tertiary": "openui-button-base-destructive-tertiary"}
	sizes := map[string]string{"extra-small": "openui-button-base-extra-small", "small": "openui-button-base-small", "medium": "openui-button-base-medium", "large": "openui-button-base-large"}
	vm := normal
	if buttonType == "destructive" {
		vm = destructive
	}
	return dom.E("button").Class("openui-button-base", vm[variant], sizes[size])
}
