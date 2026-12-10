package render

// Ports of the card blocks (upstream genui-lib/{SnippetCardBlock,OverviewCardBlock,
// ContextCardBlock,CompositeCardBlock,VisualCardBlock}, genui-lib/cardActionUtils,
// genui-lib/cardTagUtils and components/{SnippetCardBlock,OverviewCardBlock,ContextCardBlock,
// CompositeCardBlock,VisualCardBlock,_shared/cards/CardBlockLayout}).
// Client behavior (carousel edge masks, keyboard activation, truncation tooltips) lives in
// assets/js/behaviors/content.js.

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// rowConfiguration mirrors smallCardBlockUtils getRowConfiguration.
func rowConfiguration(n, maxPerRow int) []int {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return []int{1}
	}
	fill := func(k, v int) []int {
		r := make([]int, k)
		for i := range r {
			r[i] = v
		}
		return r
	}
	if maxPerRow == 2 {
		r := fill(n/2, 2)
		if n%2 == 1 {
			r = append(r, 1)
		}
		return r
	}
	if n%3 == 0 {
		return fill(n/3, 3)
	}
	if n%3 == 2 {
		r := fill(n/3, 3)
		at := (len(r) + 1) / 2 // Math.ceil(len/2)
		r = append(r[:at], append([]int{2}, r[at:]...)...)
		return r
	}
	return append(fill((n-4)/3, 3), 2, 2)
}

// cardBlockLayout mirrors CardBlockLayout. dataCardType is what the block passes as the
// data-card-type override (it wins over cardType).
func cardBlockLayout(size, cardType, dataCardType string, n int, layout string, responsive bool, maxPerRow int, gap lang.Value, renderItem func(i int) dom.Node) *dom.Element {
	base := "openui-" + size + "-card-block"
	root := dom.E("div").Class(base, base+"--"+cardType, base+"--"+layout).
		Attr("data-card-type", dataCardType).Attr("data-layout", layout).Attr("data-count", strconv.Itoa(n))
	if lang.Truthy(gap) {
		v := lang.ToString(gap)
		if f, ok := gap.(float64); ok {
			v = jsPx(f)
		}
		root.Css("--openui-"+size+"-card-gap", v)
	}
	cell := func(i int) dom.Node {
		cls := base + "__item"
		if layout == "carousel" {
			cls = base + "__carousel-item"
		}
		return dom.E("div").Class(cls).Add(renderItem(i))
	}
	if layout == "carousel" {
		car := dom.E("div").Class(base+"__carousel", map[bool]string{true: base + "__carousel--responsive"}[responsive]).
			Attr("data-oui-carousel-mask", base+"__carousel")
		track := dom.E("div").Class(base + "__carousel-track")
		for i := 0; i < n; i++ {
			track.Add(cell(i))
		}
		return root.Add(car.Add(track))
	}
	grid := dom.E("div").Class(base+"__grid",
		map[bool]string{true: base + "__grid--responsive"}[responsive],
		map[bool]string{true: base + "__grid--odd-count"}[responsive && n%2 == 1])
	start := 0
	for _, k := range rowConfiguration(n, maxPerRow) {
		row := dom.E("div").Class(base+"__row", base+"__row--"+strconv.Itoa(k))
		for i := start; i < start+k && i < n; i++ {
			row.Add(cell(i))
		}
		start += k
		grid.Add(row)
	}
	return root.Add(grid)
}

// clickableCard makes a card div a role=button that runs fn on click and on Enter/Space
// (cardKeyDownHandler; content.js sends "activate" for the keys).
func clickableCard(c *Ctx, d *dom.Element, i int, fn func()) {
	d.Attr("role", "button").Attr("tabindex", "0").Attr("data-oui-card", "")
	cc := c.Child("item" + strconv.Itoa(i))
	cc.On("card", "click", func(Event) { fn() })
	id := cc.On("card", "activate", func(Event) { fn() })
	Bind(d, id, "click", "oui-activate")
}

// itemCtx is an ordered item context (dropUndefined: nil values are left out).
type itemCtx []struct {
	k string
	v lang.Value
}

// undefined marks a JS undefined in values that must keep null apart from undefined (item
// context JSON keeps null, drops undefined).
type undefined struct{}

// raw reads a prop as JS sees it: undefined{} when absent (or not an element), nil for null.
func raw(node lang.Value, key string) lang.Value {
	e := Elem(node)
	if e == nil || e.Props == nil {
		return undefined{}
	}
	v, ok := e.Props.Get(key)
	if !ok {
		return undefined{}
	}
	return v
}

func nullish(v lang.Value) bool { _, u := v.(undefined); return u || v == nil }

// orNullish is `a ?? b ?? ...`.
func orNullish(vs ...lang.Value) lang.Value {
	for _, v := range vs[:len(vs)-1] {
		if !nullish(v) {
			return v
		}
	}
	return vs[len(vs)-1]
}

// orTruthy is `a || b || ...`.
func orTruthy(vs ...lang.Value) lang.Value {
	for _, v := range vs[:len(vs)-1] {
		if _, u := v.(undefined); !u && lang.Truthy(v) {
			return v
		}
	}
	return vs[len(vs)-1]
}

func (ic itemCtx) add(k string, v lang.Value) itemCtx {
	if _, u := v.(undefined); u {
		return ic
	}
	return append(ic, struct {
		k string
		v lang.Value
	}{k, v})
}

// withItemContext mirrors cardActionUtils withItemContext: an ActionPlan gets "Selected item:
// {json}" appended to its ToAssistant steps' context; any other action value is a legacy action
// object and becomes {type, params} with the item context merged into params.
func withItemContext(action lang.Value, ic itemCtx) lang.Value {
	ctx := lang.NewObject()
	for _, kv := range ic {
		ctx.Set(kv.k, kv.v)
	}
	if action == nil {
		return lang.ObjectOf("type", lang.StepContinueConversation, "params", ctx)
	}
	if plan, ok := action.(*lang.ActionPlan); ok {
		if ctx.Len() == 0 {
			return plan
		}
		suffix := "Selected item: " + lang.JSONString(ctx)
		out := &lang.ActionPlan{Steps: make([]lang.ActionStep, len(plan.Steps))}
		for i, s := range plan.Steps {
			if s.Type == lang.StepContinueConversation {
				if !s.HasContext || s.Context == nil {
					s.Context, s.HasContext = suffix, true
				} else {
					existing, isStr := s.Context.(string)
					if !isStr {
						existing = lang.JSONString(s.Context)
					}
					s.Context = existing + "\n" + suffix
				}
			}
			out.Steps[i] = s
		}
		return out
	}
	legacy, _ := action.(*lang.Object)
	if legacy == nil {
		legacy = lang.NewObject()
	}
	typ := legacy.Value("type")
	if typ == nil {
		typ = lang.StepContinueConversation
	}
	params := lang.NewObject()
	switch p := legacy.Value("params").(type) { // {...(legacy.params ?? {})}
	case *lang.Object:
		for _, k := range p.Keys() {
			params.Set(k, p.Value(k))
		}
	case []lang.Value:
		for i, v := range p {
			params.Set(strconv.Itoa(i), v)
		}
	case string:
		for i, r := range []rune(p) {
			params.Set(strconv.Itoa(i), string(r))
		}
	}
	if u, ok := legacy.Get("url"); ok {
		params.Set("url", u)
	}
	if c := legacy.Value("context"); lang.Truthy(c) {
		params.Set("context", c)
	}
	for _, k := range ctx.Keys() {
		params.Set(k, ctx.Value(k))
	}
	return lang.ObjectOf("type", typ, "params", params)
}

// renderCardTag mirrors cardTagUtils renderCardTag (small Tag from a Tag element).
func renderCardTag(tag lang.Value) dom.Node {
	e := Elem(tag)
	if e == nil {
		return nil
	}
	icon, has := tagIcon(e.Prop("icon"))
	var variant lang.Value = "neutral" // `variant ?? "neutral"`
	if v := e.Prop("variant"); v != nil {
		variant = v
	}
	return TagBase(reactChild(e.Prop("text")), icon, has, "sm", variant)
}

var dangerousURI = regexp.MustCompile(`(?i)^\s*(?:javascript|data|vbscript|file)\s*:`)
var schemeObfuscation = regexp.MustCompile("[\x00-\x1f\x7f]")

// jsTrim is String.prototype.trim (JS whitespace + line terminators).
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
			return true
		}
		return r >= 0x2000 && r <= 0x200a
	})
}

// toCssURL mirrors _shared/utils toCssUrl; "" when unsafe or absent.
func toCssURL(v lang.Value) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	t := jsTrim(s)
	if t == "" || dangerousURI.MatchString(schemeObfuscation.ReplaceAllString(t, "")) {
		return ""
	}
	var b strings.Builder
	for _, r := range t {
		switch r {
		case '\\', '"', '\n', '\r':
			b.WriteString("\\" + strconv.FormatInt(int64(r), 16) + " ")
		default:
			b.WriteRune(r)
		}
	}
	return `url("` + b.String() + `")`
}

// blockCommon reads layout/responsive/gap/clickable the way every card block does.
func blockCommon(c *Ctx, el *lang.Element) (layout string, responsive bool, clickable bool) {
	layout = "grid"
	if v := el.Prop("layout"); v != nil {
		layout = lang.ToString(v)
	}
	responsive = el.Prop("responsive") != false
	clickable = lang.Truthy(el.Prop("action")) && !c.Streaming()
	return
}

func blockItems(el *lang.Element) []*lang.Element {
	raw, _ := el.Prop("items").([]lang.Value)
	out := make([]*lang.Element, len(raw))
	for i, v := range raw {
		out[i] = Elem(v)
		if out[i] == nil {
			out[i] = &lang.Element{Props: lang.NewObject()}
		}
	}
	return out
}

// strVal is getStringProp's result: the string, else undefined.
func strVal(v lang.Value) lang.Value {
	if s, ok := v.(string); ok {
		return s
	}
	return undefined{}
}

// propOf reads node.props[key] for rendering decisions (nil when absent or null).
func propOf(v lang.Value, key string) lang.Value {
	if e := Elem(v); e != nil && e.Props != nil {
		return e.Prop(key)
	}
	return nil
}

// labelOf is the triggerAction label: String(v) as React-lang passes it on (null/undefined → "").
func labelOf(v lang.Value) string {
	if nullish(v) {
		return ""
	}
	return lang.ToString(v)
}

func chevron(class string, size float64) dom.Node {
	return dom.E("div").Class(class).Attr("aria-hidden", "true").Add(lucide("chevron-right", size))
}

func init() {
	register("", "SnippetCardBlock", func(c *Ctx, el *lang.Element) dom.Node {
		items := blockItems(el)
		_, responsive, clickable := blockCommon(c, el)
		action := el.Prop("action")
		return cardBlockLayout("small", "value-card", "SnippetCard", len(items), "grid", responsive, 2, el.Prop("gap"), func(i int) dom.Node {
			it := items[i]
			lhs, rhs, id := it.Prop("lhs"), it.Prop("rhs"), raw(it, "id")
			cc := c.Child("item" + strconv.Itoa(i))
			card := dom.E("div").Class("openui-value-card", map[bool]string{true: "openui-value-card--clickable", false: "openui-value-card--static"}[clickable])
			if clickable {
				title := strVal(propOf(lhs, "title"))
				ic := itemCtx{}.add("itemIndex", float64(i)).add("itemId", id).add("itemTitle", title).
					add("itemSubtitle", strVal(propOf(lhs, "subtitle"))).add("itemValue", strVal(propOf(rhs, "value")))
				label := labelOf(orNullish(title, id, "Snippet card "+strconv.Itoa(i+1)))
				clickableCard(c, card, i, func() { c.TriggerActionValue(label, withItemContext(action, ic)) })
			}
			if lhs != nil {
				card.Add(tipTarget(dom.E("div").Class("openui-value-card__lhs").Add(cc.Child("lhs").Render(lhs)),
					strVal(propOf(lhs, "title")), strVal(propOf(lhs, "subtitle"))))
			}
			r := dom.E("div").Class("openui-value-card__rhs")
			if re := Elem(rhs); re != nil {
				r.Add(tipTarget(dom.E("div").Class("openui-value-card__rhs-content").Add(cc.Child("rhs").Render(withProps(re, "size", "xs"))),
					strVal(propOf(rhs, "value")), strVal(propOf(rhs, "subtext"))))
			} else if clickable {
				r.Add(chevron("openui-value-card__chevron", 14))
			}
			return card.Add(r)
		})
	})

	register("", "OverviewCardBlock", func(c *Ctx, el *lang.Element) dom.Node {
		items := blockItems(el)
		layout, responsive, clickable := blockCommon(c, el)
		action := el.Prop("action")
		return cardBlockLayout("small", "overview-card", "OverviewCard", len(items), layout, responsive, 3, el.Prop("gap"), func(i int) dom.Node {
			it := items[i]
			top, bottom, id := it.Prop("top"), it.Prop("bottom"), raw(it, "id")
			cc := c.Child("item" + strconv.Itoa(i))
			card := dom.E("div").Class("openui-overview-card", map[bool]string{true: "openui-overview-card--clickable"}[clickable])
			if clickable {
				title := orNullish(strVal(propOf(top, "title")), strVal(propOf(top, "value")))
				ic := itemCtx{}.add("itemIndex", float64(i)).add("itemId", id).add("itemTitle", title).
					add("itemSubtitle", orNullish(strVal(propOf(top, "subtitle")), strVal(propOf(top, "subtext")))).
					add("itemMetricValue", raw(bottom, "value"))
				label := labelOf(orNullish(title, id, "Overview card "+strconv.Itoa(i+1)))
				clickableCard(c, card, i, func() { c.TriggerActionValue(label, withItemContext(action, ic)) })
			}
			topRow := dom.E("div").Class("openui-overview-card__top-row")
			if lang.Truthy(top) {
				topRow.Add(dom.E("div").Class("openui-overview-card__slot", "openui-overview-card__slot--top").Add(cc.Child("top").Render(top)))
			}
			if clickable {
				topRow.Add(chevron("openui-overview-card__chevron", 14))
			}
			v := dom.E("div").Class("openui-overview-card__vertical").Add(topRow)
			if be := Elem(bottom); be != nil {
				v.Add(dom.E("div").Class("openui-overview-card__slot", "openui-overview-card__slot--bottom").Add(
					metricIndicator("inline", be.Prop("value"), be.Prop("subtext"), nil, be.Prop("trend"))))
			} else if lang.Truthy(bottom) {
				panic("Cannot read properties of undefined (reading 'value')")
			}
			return card.Add(v)
		})
	})

	register("", "ContextCardBlock", func(c *Ctx, el *lang.Element) dom.Node {
		items := blockItems(el)
		layout, responsive, clickable := blockCommon(c, el)
		action := el.Prop("action")
		return cardBlockLayout("small", "context-card", "ContextCard", len(items), layout, responsive, 3, el.Prop("gap"), func(i int) dom.Node {
			it := items[i]
			title, body, id := it.Prop("title"), it.Prop("body"), raw(it, "id")
			bg := toCssURL(it.Prop("bgImageSrc"))
			variant := ""
			if bg != "" {
				variant = "image"
			} else if v := it.Prop("bgColor"); v != nil {
				variant = lang.ToString(v)
			}
			card := dom.E("div").Class("openui-context-card",
				map[bool]string{true: "openui-context-card--clickable", false: "openui-context-card--static"}[clickable],
				map[bool]string{true: "openui-context-card--variant-" + variant}[variant != ""])
			if bg != "" {
				card.Css("background-image", bg)
				if alt := it.Prop("bgImageAlt"); alt != nil {
					card.Attr("aria-label", lang.ToString(alt))
				}
			}
			if clickable {
				var titleText lang.Value = ""
				if s, ok := title.(string); ok {
					titleText = s
				} else if lang.Truthy(title) {
					titleText = orNullish(raw(title, "text"), "")
				}
				ic := itemCtx{}.add("itemIndex", float64(i)).add("itemId", id).add("itemTitle", titleText).
					add("itemBody", raw(it, "body")).add("itemBgColor", raw(it, "bgColor")).add("itemBgImageSrc", raw(it, "bgImageSrc")).
					add("itemBgImageAlt", raw(it, "bgImageAlt"))
				label := labelOf(orTruthy(titleText, id, "Context card "+strconv.Itoa(i+1)))
				clickableCard(c, card, i, func() { c.TriggerActionValue(label, withItemContext(action, ic)) })
			}
			top := dom.E("div").Class("openui-context-card__slot", "openui-context-card__slot--top")
			if s, ok := title.(string); ok {
				if s != "" {
					top.Add(dom.E("span").Class("openui-context-card__title-text").Add(dom.Text(s)))
				}
			} else if title != nil {
				top.Add(dom.E("div").Class("openui-context-card__tag-wrapper").Add(
					dom.E("div").Class("openui-context-card__tag").Add(renderCardTag(title))))
			}
			if clickable {
				top.Add(chevron("openui-context-card__chevron", 16))
			}
			v := dom.E("div").Class("openui-context-card__vertical").Add(top)
			if lang.Truthy(body) {
				v.Add(dom.E("div").Class("openui-context-card__slot", "openui-context-card__slot--bottom").Add(
					dom.E("div").Class("openui-context-card__body-text").Add(c.Text("InlineMarkdownRenderer", leafProps("content", body)))))
			}
			return card.Add(v)
		})
	})

	register("", "CompositeCardBlock", func(c *Ctx, el *lang.Element) dom.Node {
		items := blockItems(el)
		layout, responsive, clickable := blockCommon(c, el)
		action := el.Prop("action")
		return cardBlockLayout("medium", "composite-card", "CompositeCard", len(items), layout, responsive, 2, el.Prop("gap"), func(i int) dom.Node {
			it := items[i]
			header, id := it.Prop("header"), raw(it, "id")
			body, _ := it.Prop("body").([]lang.Value)
			footer, _ := it.Prop("footer").(*lang.Object)
			cc := c.Child("item" + strconv.Itoa(i))
			card := dom.E("div").Class("openui-composite-card",
				map[bool]string{true: "openui-composite-card--clickable", false: "openui-composite-card--static"}[clickable])
			if clickable {
				pick := func(keys ...string) lang.Value {
					for _, k := range keys {
						if s, ok := propOf(header, k).(string); ok {
							return s
						}
					}
					return undefined{}
				}
				title, subtitle, alt := pick("title", "value"), pick("subtitle", "subtext"), pick("alt")
				var price, btnLabel lang.Value = undefined{}, undefined{}
				if footer != nil {
					price = raw(footer.Value("price"), "value")
					btnLabel = raw(footer.Value("button"), "label")
				}
				ic := itemCtx{}.add("itemIndex", float64(i)).add("itemId", id).add("itemHeaderTitle", title).
					add("itemHeaderSubtitle", subtitle).add("itemHeaderAlt", alt).add("itemBodyCount", float64(len(body))).
					add("itemFooterPrice", price).add("itemFooterButtonLabel", btnLabel)
				label := labelOf(orTruthy(title, alt, id, "Composite card "+strconv.Itoa(i+1)))
				clickableCard(c, card, i, func() { c.TriggerActionValue(label, withItemContext(action, ic)) })
			}
			if lang.Truthy(header) { // renderNode(header) is always a truthy React node
				card.Add(dom.E("div").Class("openui-composite-card__header").Add(cc.Child("header").Render(header)))
			}
			if len(body) > 0 {
				b := dom.E("div").Class("openui-composite-card__body")
				for j, n := range body {
					b.Add(compositeNode(cc.Child("body"+strconv.Itoa(j)), n, "body"))
				}
				card.Add(b)
			}
			if footer != nil && (lang.Truthy(footer.Value("price")) || lang.Truthy(footer.Value("button"))) {
				fc := dom.E("div").Class("openui-composite-card__footer-content")
				if p := footer.Value("price"); lang.Truthy(p) {
					fc.Add(compositeNode(cc.Child("price"), p, "footer"))
				}
				if p := footer.Value("button"); lang.Truthy(p) {
					fc.Add(compositeNode(cc.Child("button"), p, "footer"))
				}
				card.Add(dom.E("div").Class("openui-composite-card__footer").Add(fc))
			}
			return dom.E("div").Class("openui-composite-card__wrapper").Add(card)
		})
	})

	register("", "VisualCardBlock", func(c *Ctx, el *lang.Element) dom.Node {
		items := blockItems(el)
		layout, responsive, clickable := blockCommon(c, el)
		action := el.Prop("action")
		return cardBlockLayout("medium", "visual-first-card", "VisualCard", len(items), layout, responsive, 3, el.Prop("gap"), func(i int) dom.Node {
			it := items[i]
			body, tag, id := it.Prop("body"), it.Prop("tag"), raw(it, "id")
			cc := c.Child("item" + strconv.Itoa(i))
			bg := toCssURL(it.Prop("bgImageSrc"))
			card := dom.E("div").Class("openui-visual-first-card",
				map[bool]string{true: "openui-visual-first-card--clickable", false: "openui-visual-first-card--static"}[clickable])
			if bg != "" {
				card.Css("--openui-visual-card-image", bg)
				if alt := it.Prop("bgImageAlt"); alt != nil {
					card.Attr("aria-label", lang.ToString(alt))
				}
			}
			if clickable {
				bodyValue, tagText := raw(body, "value"), raw(tag, "text")
				ic := itemCtx{}.add("itemIndex", float64(i)).add("itemId", id).add("itemTag", tagText).
					add("itemBody", bodyValue).add("itemBodySubtext", raw(body, "subtext")).
					add("itemBgImageSrc", raw(it, "bgImageSrc")).add("itemBgImageAlt", raw(it, "bgImageAlt"))
				label := labelOf(orTruthy(bodyValue, tagText, id, "Visual card "+strconv.Itoa(i+1)))
				clickableCard(c, card, i, func() { c.TriggerActionValue(label, withItemContext(action, ic)) })
			}
			top := dom.E("div").Class("openui-visual-first-card__top").Add(dom.E("div").Class("openui-visual-first-card__tag").Add(renderCardTag(tag)))
			if clickable {
				top.Add(chevron("openui-visual-first-card__action", 16))
			}
			card.Add(top)
			if lang.Truthy(body) {
				card.Add(dom.E("div").Class("openui-visual-first-card__bottom").Add(cc.Child("body").Render(body)))
			}
			return card
		})
	})
}

// compositeNode mirrors renderCompositeCardNode: consistent sizes inside composite cards.
func compositeNode(c *Ctx, n lang.Value, location string) dom.Node {
	v := n
	if e, ok := isElementOf(n, "Text", "BoldText"); ok && location == "body" {
		v = withProps(e, "size", "xs")
	} else if e, ok := isElementOf(n, "AreaChart", "BarChart", "LineChart"); ok {
		v = withProps(e, "height", 180.0)
	} else if e, ok := isElementOf(n, "ListBlock"); ok {
		v = withProps(e, "size", "small")
	} else if e, ok := isElementOf(n, "EntityList"); ok {
		v = withProps(e, "size", "small", "header", nil, "footer", nil)
	} else if e, ok := isElementOf(n, "TagBlock"); ok {
		v = withProps(e, "size", "sm")
	} else if e, ok := isElementOf(n, "Button"); ok {
		v = withProps(e, "size", "small")
	}
	return c.Render(v)
}

// tipTarget marks a TooltipWrapper(showOnlyWhenTruncated) trigger for content.js: it measures the
// text block's primary/secondary lines and turns the element into a Radix tooltip trigger when
// either is truncated.
func tipTarget(d *dom.Element, heading, content lang.Value) *dom.Element {
	d.Attr("data-oui-tip", "")
	if s, ok := heading.(string); ok && s != "" {
		d.Attr("data-oui-tip-heading", s)
	}
	if s, ok := content.(string); ok && s != "" {
		d.Attr("data-oui-tip-content", s)
	}
	return d
}
