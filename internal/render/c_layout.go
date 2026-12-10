package render

// Ports of genui-lib/Stack, genui-lib/Card, genui-lib/CardHeader and components/Card,
// components/CardHeader (upstream @openuidev/react-ui).

import (
	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

var gapMap = map[string]string{
	"none": "0", "xs": "var(--openui-space-xs)", "s": "var(--openui-space-s)", "m": "var(--openui-space-m)",
	"l": "var(--openui-space-l)", "xl": "var(--openui-space-xl)", "2xl": "var(--openui-space-2xl)",
}

var alignMap = map[string]string{
	"start": "flex-start", "center": "center", "end": "flex-end", "stretch": "stretch", "baseline": "baseline",
}

var justifyMap = map[string]string{
	"start": "flex-start", "center": "center", "end": "flex-end",
	"between": "space-between", "around": "space-around", "evenly": "space-evenly",
}

// gap mirrors `gapMap[(props.gap as string) || "m"] || gapMap["m"]`.
func gap(el *lang.Element) string {
	if g, ok := gapMap[KeyOr(el, "gap", "m")]; ok {
		return g
	}
	return gapMap["m"]
}

func init() {
	register("default", "Stack", func(c *Ctx, el *lang.Element) dom.Node {
		justify := KeyOr(el, "justify", "")
		if Bool(el, "wrap") && Str(el, "justify") == "between" {
			justify = "start"
		}
		direction := "column"
		if d := el.Prop("direction"); d != nil && !lang.IsUndefined(d) { // `?? "column"`: only null/undefined default
			direction = ReactStyle(d)
		}
		wrap := ""
		if Bool(el, "wrap") {
			wrap = "wrap"
		}
		return dom.E("div").Css(
			"display", "flex",
			"flex-direction", direction,
			"gap", gap(el),
			"align-items", alignMap[KeyOr(el, "align", "")],
			"justify-content", justifyMap[justify],
			"flex-wrap", wrap,
		).Add(c.Render(el.Prop("children")))
	})

	register("default", "Card", func(c *Ctx, el *lang.Element) dom.Node {
		variant := "card"
		if v, ok := el.Prop("variant").(string); ok { // `?? "card"`
			variant = v
		}
		wrap := "nowrap"
		if Bool(el, "wrap") {
			wrap = "wrap"
		}
		align, ok := alignMap[KeyOr(el, "align", "stretch")]
		if !ok {
			align = "stretch"
		}
		justify, ok := justifyMap[KeyOr(el, "justify", "start")]
		if !ok {
			justify = "flex-start"
		}
		direction := "column"
		if d := el.Prop("direction"); lang.Truthy(d) { // `|| "column"`
			direction = ReactStyle(d)
		}
		return Card(variant, "full").Css(
			"flex", "1",
			"min-width", "0",
			"display", "flex",
			"flex-direction", direction,
			"flex-wrap", wrap,
			"gap", gap(el),
			"align-items", align,
			"justify-content", justify,
		).Add(c.Render(el.Prop("children")))
	})

	register("", "CardHeader", func(c *Ctx, el *lang.Element) dom.Node {
		return CardHeader(c.Render(el.Prop("title")), c.Render(el.Prop("subtitle")), lang.Truthy(el.Prop("subtitle")))
	})
}

// Card is components/Card: class "openui-card", the variant and the width class.
func Card(variant, width string) *dom.Element {
	variants := map[string]string{"clear": "openui-card-clear", "card": "openui-card-card", "sunk": "openui-card-sunk"}
	widths := map[string]string{"standard": "openui-card-standard", "full": "openui-card-full"}
	return dom.E("div").Class("openui-card", variants[variant], widths[width])
}

// CardHeader is components/CardHeader with no icon and no actions.
func CardHeader(title, subtitle dom.Node, hasSubtitle bool) *dom.Element {
	h := dom.E("div").Class("openui-header").Add(
		dom.E("div").Class("openui-header-top").Add(
			dom.E("div").Class("openui-header-top-left").Add(title),
			dom.E("div").Class("openui-header-top-right"),
		),
	)
	if hasSubtitle {
		h.Add(dom.E("div").Class("openui-header-bottom").Add(subtitle))
	}
	return h
}
