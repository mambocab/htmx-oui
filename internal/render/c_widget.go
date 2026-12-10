package render

// Widgets (ADR 0010, internal/widgets): components declared in the widgets dirs named at
// startup and drawn in the browser by their own script. Go emits one island element:
//
//	<div id="..." data-oui-island="widget" data-oui-widget="<Name>" data-oui-props="<JSON props>">
//
// assets/js/oui-widgets.js mounts the widget's script into it, and calls its update on later
// renders (oui.js hands changed data-oui-* attributes to the island instead of morphing it).
// Props are the evaluated props, except that a bindable prop carries its current value
// (useStateField) and an action prop is `true` (the plan stays on the server). The browser
// fires an action prop with OUI.send(el, "action", undefined, {prop, message}) and writes a
// bindable prop with OUI.send(el, "set", "j:<JSON>", {prop}).

import (
	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// Widget returns the renderer of a widget. actions are its props typed ActionExpression,
// bindable its $binding props.
func Widget(actions, bindable map[string]bool) Component {
	return func(c *Ctx, el *lang.Element) dom.Node {
		props := lang.NewObject()
		for _, k := range el.Props.Keys() {
			v := el.Props.Value(k)
			switch {
			case bindable[k]:
				v = c.StateField(k, v)
			case actions[k]:
				if v != nil {
					v = true
				}
			}
			props.Set(k, v)
		}
		n := dom.E("div").
			Attr("id", c.ID("widget")).
			Attr("data-oui-island", "widget").
			Attr("data-oui-widget", el.Type).
			Attr("data-oui-props", lang.JSONString(props))
		n.BoolAttr("data-oui-streaming", c.Streaming())
		c.Island(n)
		id := c.On("widget", "action", func(ev Event) {
			prop := ev.Data["prop"]
			// Upstream disables interaction while streaming; a widget without the prop
			// declared as an action can't fire it.
			if c.Streaming() || !actions[prop] {
				return
			}
			c.TriggerActionValue(ev.Data["message"], el.Prop(prop))
		})
		c.On("widget", "set", func(ev Event) {
			prop := ev.Data["prop"]
			if c.Streaming() || !bindable[prop] {
				return
			}
			c.SetStateField(prop, el.Prop(prop), ev.Value, el.Type)
		})
		return Bind(n, id, "oui-action", "oui-set")
	}
}
