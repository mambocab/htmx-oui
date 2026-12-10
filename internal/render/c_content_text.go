package render

// Ports of the card building blocks (upstream genui-lib/{Text,BoldText,IconText,ImageText,
// ImageTextLarge,MetricIndicator,EntityList} and components/{TextBlock,IconTag,IconText,
// ImageText,ImageTextLarge,MetricIndicator,EntityList}). ListBlock/FollowUpBlock are in
// c_layout_misc.go.

import (
	"strconv"
	"strings"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// metricSubtextTone mirrors genui-lib/Text getMetricSubtextTone.
func metricSubtextTone(subtextVariant lang.Value, subtext lang.Value) any {
	s, _ := subtext.(string)
	if subtextVariant != "metric" || !lang.Truthy(subtext) {
		return nil
	}
	if strings.HasPrefix(s, "+") {
		return "positive"
	}
	if strings.HasPrefix(s, "-") {
		return "negative"
	}
	return nil
}

// textBlock renders components/TextBlock TextBlockView through the text pipeline.
func textBlock(c *Ctx, kv ...any) dom.Node { return c.Text("TextBlockView", leafProps(kv...)) }

// iconTag is components/IconTag at size "l" (as IconText uses it).
func iconTag(icon lang.Value, variant string) dom.Node {
	name, _ := strProp(icon, "name")
	if name == "" {
		return nil
	}
	cat, _ := strProp(icon, "category")
	return dom.E("div").Class("openui-icon-tag", "openui-icon-tag--l", "openui-icon-tag--"+variant).Add(iconNode(name, cat, 14))
}

// strOrDefault mirrors a destructuring default: undefined (nil) → def, else String(v).
func strOrDefault(v lang.Value, def string) string {
	if v == nil {
		return def
	}
	return lang.ToString(v)
}

// metricIndicator is components/MetricIndicator MetricIndicatorBase.
func metricIndicator(variant string, value, subtext, previousValue, trend lang.Value) *dom.Element {
	isInline := variant == "inline"
	root := dom.E("div")
	cls := []string{"openui-metric-indicator", "openui-metric-indicator--variant-" + variant}
	if lang.Truthy(subtext) {
		cls = append(cls, "openui-metric-indicator--has-subtext")
	}
	root.Class(cls...)
	row := dom.E("div").Class("openui-metric-indicator__row")
	row.Add(dom.E("div").Class("openui-metric-indicator__main-value").Add(reactChild(value)))
	if !isInline && lang.Truthy(previousValue) {
		row.Add(dom.E("div").Class("openui-metric-indicator__previous-value").Add(reactChild(previousValue)))
	}
	if t, ok := trend.(*lang.Object); ok && t != nil {
		up := t.Value("direction") == "up"
		cl, sign := "openui-metric-indicator__trend--danger", "-"
		if up {
			cl, sign = "openui-metric-indicator__trend--success", "+"
		}
		row.Add(dom.E("div").Class("openui-metric-indicator__trend", cl).Add(dom.Text(sign), reactChild(t.Value("value")), dom.Text("%")))
	} else if lang.Truthy(trend) {
		// A truthy non-object trend: `trend.direction` is undefined → "-", value undefined.
		row.Add(dom.E("div").Class("openui-metric-indicator__trend", "openui-metric-indicator__trend--danger").Add(dom.Text("-"), dom.Text("%")))
	}
	if isInline && lang.Truthy(subtext) {
		row.Add(dom.E("div").Class("openui-metric-indicator__subtext").Add(reactChild(subtext)))
	}
	root.Add(row)
	if !isInline && lang.Truthy(subtext) {
		root.Add(dom.E("div").Class("openui-metric-indicator__subtext").Add(reactChild(subtext)))
	}
	return root
}

// entityListRow is components/EntityList EntityListRowView.
func entityListRow(c *Ctx, row lang.Value, rowType string) dom.Node {
	o, _ := row.(*lang.Object)
	var left, right, rv lang.Value
	if o != nil {
		left, right, rv = o.Value("left"), o.Value("right"), o.Value("rightVariant")
	}
	rightVariant := strOrDefault(rv, "text")
	return dom.E("div").Class("openui-entity-list__row", "openui-entity-list__row--"+rowType).Add(
		dom.E("span").Class("openui-entity-list__cell-left", "openui-entity-list__cell-left--"+rowType).
			Add(c.Text("InlineMarkdownRenderer", leafProps("content", left))),
		dom.E("span").Class("openui-entity-list__cell-right", "openui-entity-list__cell-right--"+rightVariant, "openui-entity-list__cell-right--"+rowType).
			Add(c.Text("InlineMarkdownRenderer", leafProps("content", right))),
	)
}

func init() {
	register("", "Text", func(c *Ctx, el *lang.Element) dom.Node {
		variant := "text"
		if lang.Truthy(el.Prop("subtext")) {
			variant = "text-subtext"
		}
		return textBlock(c, "variant", variant, "primary", el.Prop("value"), "secondary", el.Prop("subtext"),
			"type", el.Prop("variant"), "size", el.Prop("size"), "align", "left",
			"secondaryTone", metricSubtextTone(el.Prop("subtextVariant"), el.Prop("subtext")))
	})

	register("", "BoldText", func(c *Ctx, el *lang.Element) dom.Node {
		variant := "highlight-text"
		if lang.Truthy(el.Prop("subtext")) {
			variant = "highlight-text-number-subtext"
		} else if el.Prop("variant") == "number" {
			variant = "highlight-number"
		}
		return textBlock(c, "variant", variant, "primary", el.Prop("value"), "secondary", el.Prop("subtext"),
			"type", el.Prop("variant"), "size", el.Prop("size"), "align", "left",
			"secondaryTone", metricSubtextTone(el.Prop("subtextVariant"), el.Prop("subtext")))
	})

	register("", "IconText", func(c *Ctx, el *lang.Element) dom.Node {
		ic := Elem(el.Prop("icon"))
		if ic == nil {
			panic("Cannot read properties of undefined (reading 'props')")
		}
		iv := strOrDefault(el.Prop("iconVariant"), "neutral")
		if iv == "filled" || iv == "soft" {
			iv = "neutral"
		}
		layout := strOrDefault(el.Prop("layout"), "horizontal")
		bold := lang.Truthy(el.Prop("bold"))
		return dom.E("div").Class("openui-icon-text", "openui-icon-text--"+layout).Add(
			iconTag(ic, iv),
			dom.E("div").Class("openui-icon-text__content").Add(cardTextBlock(c, bold, layout, el.Prop("title"), el.Prop("subtitle"))),
		)
	})

	register("", "ImageText", func(c *Ctx, el *lang.Element) dom.Node {
		layout := strOrDefault(el.Prop("layout"), "horizontal")
		bold := lang.Truthy(el.Prop("bold"))
		alt := el.Prop("alt")
		if alt == nil {
			alt = el.Prop("title")
		}
		var size lang.Value = el.Prop("imageSize")
		if size == nil && layout == "horizontal" {
			size = 40.0
		}
		box := dom.E("div").Class("openui-image-text__image-container")
		if lang.Truthy(size) {
			if f, ok := size.(float64); ok {
				box.Css("width", jsPx(f), "height", jsPx(f))
			} else {
				box.Css("width", lang.ToString(size), "height", lang.ToString(size))
			}
		}
		box.Add(imgEl("openui-image-text__image", el.Prop("src"), alt))
		return dom.E("div").Class("openui-image-text", "openui-image-text--"+layout).Add(
			box,
			dom.E("div").Class("openui-image-text__content").Add(cardTextBlock(c, bold, layout, el.Prop("title"), el.Prop("subtitle"))),
		)
	})

	register("", "ImageTextLarge", func(c *Ctx, el *lang.Element) dom.Node {
		alt := el.Prop("alt")
		if alt == nil {
			alt = el.Prop("title")
		}
		return dom.E("div").Class("openui-image-text-large").Add(
			dom.E("div").Class("openui-image-text-large__image-wrap").Add(imgEl("openui-image-text-large__image", el.Prop("src"), alt)),
			dom.E("div").Class("openui-image-text-large__content").Add(
				textBlock(c, "variant", "highlight-text", "primary", el.Prop("title"), "secondary", el.Prop("subtitle"),
					"type", "text", "size", "sm", "align", "left")),
		)
	})

	register("", "MetricIndicatorInline", func(c *Ctx, el *lang.Element) dom.Node {
		return metricIndicator("inline", el.Prop("value"), el.Prop("subtext"), nil, el.Prop("trend"))
	})
	register("", "MetricIndicatorWithStrikethrough", func(c *Ctx, el *lang.Element) dom.Node {
		return metricIndicator("with-strikethrough", el.Prop("value"), el.Prop("subtext"), el.Prop("previousValue"), el.Prop("trend"))
	})

	register("", "EntityList", func(c *Ctx, el *lang.Element) dom.Node {
		size := strOrDefault(el.Prop("size"), "default")
		showHF := size == "default"
		root := dom.E("div").Class("openui-entity-list", "openui-entity-list--"+size)
		if showHF && lang.Truthy(el.Prop("header")) {
			root.Add(entityListRow(c, el.Prop("header"), "header"))
		}
		for i, r := range asArray(el.Prop("rows")) {
			root.Add(c.Child(strconv.Itoa(i)).renderRow(r))
		}
		if showHF && lang.Truthy(el.Prop("footer")) {
			root.Add(entityListRow(c, el.Prop("footer"), "footer"))
		}
		return root
	})

	// Item components render nothing on their own (upstream `component: () => null`).
	for _, n := range []string{"SnippetCardItem", "OverviewCardItem", "ContextCardItem", "CompositeCardItem", "VisualCardItem"} {
		register("", n, func(*Ctx, *lang.Element) dom.Node { return nil })
	}
}

func (c *Ctx) renderRow(r lang.Value) dom.Node { return entityListRow(c, r, "body") }

// cardTextBlock is the TextBlockView IconText and ImageText render.
func cardTextBlock(c *Ctx, bold bool, layout string, title, subtitle lang.Value) dom.Node {
	variant := "text-subtext"
	if bold {
		variant = "highlight-text-number-subtext"
	}
	size := "sm"
	if layout == "horizontal" {
		size = "xs"
	}
	return textBlock(c, "variant", variant, "primary", title, "secondary", subtitle, "type", "text", "size", size, "align", "left")
}

// imgEl renders <img className src alt> where src/alt are JS values (undefined omitted).
func imgEl(class string, src, alt lang.Value) *dom.Element {
	img := dom.E("img").Class(class)
	if src != nil && src != "" {
		img.Attr("src", lang.ToString(src))
	}
	if alt != nil {
		img.Attr("alt", lang.ToString(alt))
	}
	return img
}
