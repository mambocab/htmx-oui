package render

// Ports of the layout containers whose behavior is Radix state: genui-lib/Tabs (TabsRenderer),
// genui-lib/Accordion (AccordionRenderer), genui-lib/SectionBlock (SectionBlockRenderer, chat)
// with components/Tabs, components/Accordion and components/SectionBlock. The chat library
// registers the same renderers under the same names (only the content unions differ).
//
// Upstream keeps the selected tab / open items in React state. Here the server renders that
// state from UI state the browser reports (assets/js/behaviors/layout.js sends
// OUI.send(root, "ui", null, {key: value})) and keeps upstream's auto-open / follow-the-stream
// bookkeeping (React refs) in UI state too. Radix markup is reproduced as it is after mount;
// measured styles (tab indicator, collapsible content size) are set by layout.js.

import (
	"encoding/json"
	"hash/fnv"
	"strconv"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/icons"
	"github.com/mambocab/htmx-oui/internal/lang"
)

func init() {
	register("", "Tabs", layTabs)
	register("", "TabItem", layNull)
	register("", "Accordion", layAccordion)
	register("", "AccordionItem", layNull)
	register("chat", "SectionBlock", laySectionBlock)
	register("chat", "SectionItem", layNull)
}

// layNull is `component: () => null` (sub-components rendered by their parent).
func layNull(*Ctx, *lang.Element) dom.Node { return nil }

// layUI reads a UI state value.
func layUI(c *Ctx, purpose string) (string, bool) { return c.UIState(purpose) }

// laySetUI stores a UI state value (the server-side half of upstream's useState/useRef).
func laySetUI(c *Ctx, purpose, v string) { c.host.SetUIState(c.UIKey(purpose), v) }

// layRadixID returns an id in React's useId format, so the fidelity harness canonicalizes
// "<id>-trigger-x" the same way as Radix's `${baseId}-trigger-${value}`.
func layRadixID(c *Ctx, purpose string) string {
	h := fnv.New64a()
	h.Write([]byte(c.path + "#" + purpose))
	return "radix-_r_" + strconv.FormatUint(h.Sum64(), 36) + "_"
}

// layMount returns the context for content that React mounts only while it is open (an open
// item, the active tab, an open modal). Callers render it only then; content left unrendered
// is ended by the host's instance sweep (render.Mounter) with its UI state, and a later mount
// starts over as a React remount does (new data-oui-inst values, so the browser replaces
// rather than morphs its stateful nodes).
func layMount(c *Ctx, key string) *Ctx {
	return c.Child(key + "m")
}

// layUIBind makes el the element that reports client UI state ("ui" events). A standalone
// page has no server to report to: layout.js mounts panes from templates instead (layPane).
func layUIBind(c *Ctx, el *dom.Element, purpose string) *dom.Element {
	if c.Standalone() {
		return el
	}
	return Bind(el, c.On(purpose, "ui", func(Event) {}), "oui-ui")
}

// layPane gives pane (mounted at layMount key, mounted or not) a template of its children,
// rendered by build as a new mount (Ctx.Pane); layout.js swaps it in on a switch.
func layPane(c *Ctx, pane *dom.Element, key string, mounted bool, build func(mc *Ctx) dom.Node) {
	pk := layMount(c, key).PaneKey()
	if c.Pane(pk, mounted, func(base *Ctx) dom.Node { return build(layMount(base, key)) }) {
		pane.Attr("data-oui-pane", pk)
	}
}

// layItems returns the sub-component elements of an items prop (`props.items ?? []`).
func layItems(el *lang.Element, name string) []*lang.Element {
	var out []*lang.Element
	for _, v := range List(el, name) {
		out = append(out, Elem(v))
	}
	return out
}

func layProp(it *lang.Element, name string) lang.Value {
	if it == nil {
		return nil
	}
	return it.Prop(name)
}

// layJSString mirrors JS String(v) for a prop value.
func layJSString(v lang.Value) string {
	if v == nil {
		return "null"
	}
	return lang.ToString(v)
}

func layTabs(c *Ctx, el *lang.Element) dom.Node {
	var items []*lang.Element
	for _, it := range layItems(el, "items") {
		if it != nil && it.Prop("value") != nil { // filter(item => item?.props?.value != null)
			items = append(items, it)
		}
	}
	value := func(it *lang.Element) string { return layJSString(it.Prop("value")) }

	active, _ := layUI(c, "tab")
	interacted, _ := layUI(c, "interacted")
	// Effect 1: select the first tab once there are items.
	if len(items) > 0 && active == "" {
		active = value(items[0])
	}
	// Effect 2: while streaming (and until the user picks a tab), follow the tab whose content grew.
	if interacted != "1" {
		var baseline map[string]int
		if s, ok := layUI(c, "sizes"); ok {
			json.Unmarshal([]byte(s), &baseline)
		}
		next := map[string]int{}
		candidate, hasCandidate := "", false
		for _, it := range items {
			size := len([]rune(string(lang.AppendJSON(nil, it.Prop("content")))))
			v := value(it)
			next[v] = size
			if size > baseline[v] {
				candidate, hasCandidate = v, true
			}
		}
		b, _ := json.Marshal(next)
		laySetUI(c, "sizes", string(b))
		if baseline != nil && c.Streaming() && hasCandidate && candidate != active {
			active = candidate
		}
	}
	laySetUI(c, "tab", active)
	if len(items) == 0 {
		return nil
	}

	base := layRadixID(c, "tabs")
	list := dom.E("div").Class("openui-tabs-list", "openui-tabs-list--title").
		Attr("role", "tablist").Attr("aria-orientation", "horizontal").
		Attr("tabindex", "0").Attr("data-orientation", "horizontal").Css("outline", "none").
		Attr("data-oui-keep", "tabindex")
	for _, it := range items {
		v := value(it)
		sel := v == active
		trig := dom.E("button").Attr("type", "button").Attr("role", "tab").
			Attr("aria-selected", strconv.FormatBool(sel)).
			Attr("aria-controls", base+"-content-"+v).
			Attr("data-state", layState(sel, "active", "inactive")).
			Attr("id", base+"-trigger-"+v).
			Class("openui-tabs-trigger").
			Attr("tabindex", "-1").Attr("data-orientation", "horizontal").
			Attr("data-radix-collection-item", "").
			Attr("data-oui-value", v).Attr("data-oui-keep", "tabindex")
		content := dom.E("span").Class("openui-tabs-trigger-content")
		if t := it.Prop("trigger"); lang.Truthy(t) {
			content.Add(dom.E("span").Class("openui-tabs-trigger-text").Add(c.Render(t)))
		}
		list.Add(trig.Add(content))
	}
	listContainer := dom.E("div").Class("openui-tabs-list-container").Attr("data-oui-keep", "js").Add(
		list,
		dom.E("div").Class("openui-tabs-indicator").Attr("data-oui-keep", "style"),
	)
	root := dom.E("div").Attr("dir", "ltr").Attr("data-orientation", "horizontal").
		Class("openui-tabs", "openui-tabs-clear").
		Attr("data-oui-tabs", "").
		Attr("data-oui-key", c.UIKey("tab")).Attr("data-oui-key-interacted", c.UIKey("interacted")).
		Attr("data-oui-scroll-left", layIconButton("secondary", "small", "square", "openui-tabs-scroll-button openui-tabs-scroll-left", layIcon("chevron-left", 24, ""), "Scroll tabs left")).
		Attr("data-oui-scroll-right", layIconButton("secondary", "small", "square", "openui-tabs-scroll-button openui-tabs-scroll-right", layIcon("chevron-right", 24, ""), "Scroll tabs right")).
		Add(listContainer)
	for i, it := range items {
		v := value(it)
		sel := v == active
		panel := dom.E("div").Attr("data-state", layState(sel, "active", "inactive")).
			Attr("data-orientation", "horizontal").Attr("role", "tabpanel").
			Attr("aria-labelledby", base+"-trigger-"+v).BoolAttr("hidden", !sel).
			Attr("id", base+"-content-"+v).Attr("tabindex", "0").Class("openui-tabs-content")
		cc := layMount(c, strconv.Itoa(i))
		inner := func(mc *Ctx) dom.Node {
			return dom.E("div").Class("openui-tabs-content-inner").Add(mc.Render(it.Prop("content")))
		}
		if sel {
			panel.Add(inner(cc))
		}
		layPane(c, panel, strconv.Itoa(i), sel, inner)
		root.Add(panel)
	}
	return layUIBind(c, root, "tabs")
}

func layState(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

func layAccordion(c *Ctx, el *lang.Element) dom.Node {
	items := layItems(el, "items")
	open, _ := layUI(c, "open")
	interacted, _ := layUI(c, "interacted")
	autoIdx := -1
	if s, ok := layUI(c, "autoIdx"); ok {
		autoIdx, _ = strconv.Atoi(s)
	}
	if interacted != "1" {
		if s, ok := layUI(c, "prevCount"); !ok {
			if len(items) > 0 {
				autoIdx = 0
			}
		} else if n, _ := strconv.Atoi(s); len(items) > n {
			autoIdx = len(items) - 1
		}
		if autoIdx >= 0 && autoIdx < len(items) {
			if v := layProp(items[autoIdx], "value"); lang.Truthy(v) && layJSString(v) != open {
				open = layJSString(v)
			}
		}
	}
	laySetUI(c, "prevCount", strconv.Itoa(len(items)))
	laySetUI(c, "autoIdx", strconv.Itoa(autoIdx))
	laySetUI(c, "open", open)
	if len(items) == 0 {
		return nil
	}
	root := dom.E("div").Class("openui-accordion", "openui-accordion-clear").Attr("data-orientation", "vertical").
		Attr("data-oui-accordion", "single").
		Attr("data-oui-key", c.UIKey("open")).Attr("data-oui-key-interacted", c.UIKey("interacted"))
	for i, it := range items {
		v := layJSString(layProp(it, "value"))
		isOpen := open != "" && v == open // Radix: `value ? [value] : []`
		cc := c.Child(strconv.Itoa(i))
		trigID, contentID := cc.ID("trigger"), cc.ID("content")
		st := layState(isOpen, "open", "closed")
		trig := dom.E("button").Attr("type", "button").AttrIf(isOpen, "aria-controls", contentID).
			Attr("aria-expanded", strconv.FormatBool(isOpen)).Attr("data-state", st).
			Attr("data-orientation", "vertical").Attr("id", trigID).Class("openui-accordion-trigger").
			Attr("data-radix-collection-item", "").Add(
			dom.E("div").Class("openui-accordion-trigger-content").Add(cc.Render(layProp(it, "trigger"))),
			dom.Raw(layIcon("chevron-down", 24, "openui-accordion-trigger-icon")),
		)
		content := layCollapsibleContent(contentID, trigID, isOpen, "openui-accordion-content", true)
		inner := func(mc *Ctx) dom.Node {
			return dom.E("div").Class("openui-accordion-content-wrapper").Add(mc.Render(layProp(it, "content")))
		}
		if mc := layMount(c, strconv.Itoa(i)); isOpen {
			content.Add(inner(mc))
		}
		layPane(c, content, strconv.Itoa(i), isOpen, inner)
		root.Add(dom.E("div").Attr("data-state", st).Attr("data-orientation", "vertical").
			Class("openui-accordion-item").Attr("data-oui-value", v).Add(
			dom.E("h3").Attr("data-orientation", "vertical").Attr("data-state", st).Class("openui-accordion-header").Add(trig),
			content,
		))
	}
	return layUIBind(c, root, "accordion")
}

// layCollapsibleContent is Radix AccordionContent (CollapsibleContentImpl) without children.
// mountPrevent marks content whose mount animation Radix prevents when it is open at mount.
func layCollapsibleContent(id, labelledBy string, open bool, class string, mountPrevent bool) *dom.Element {
	el := dom.E("div").Attr("role", "region").Attr("aria-labelledby", labelledBy).
		Attr("data-orientation", "vertical").Attr("data-state", layState(open, "open", "closed")).
		Attr("id", id).BoolAttr("hidden", !open).Class(class).
		Css("--radix-accordion-content-height", "var(--radix-collapsible-content-height)",
			"--radix-accordion-content-width", "var(--radix-collapsible-content-width)").
		Attr("data-oui-collapsible", "")
	if mountPrevent {
		el.Attr("data-oui-mount-prevent", "")
	}
	return el
}

func laySectionBlock(c *Ctx, el *lang.Element) dom.Node {
	items := layItems(el, "sections")
	isFoldable := el.Prop("isFoldable") != false
	streaming := c.Streaming()

	if !isFoldable {
		var f dom.Fragment
		for i, it := range items {
			trigger := ""
			if v := layProp(it, "trigger"); v != nil {
				trigger = layJSString(v)
			}
			f = append(f, dom.E("div").Class("openui-section-v2").Add(
				dom.E("div").Class("openui-section-v2-wrapper").Add(
					laySeparator("horizontal", false, ""),
					dom.E("div").Class("openui-section-v2-header").Add(
						dom.E("div").Class("openui-section-v2-header-trigger").Add(dom.Text(trigger))),
					dom.E("div").Class("openui-section-v2-content").Add(c.Child(strconv.Itoa(i)).Render(layProp(it, "content"))),
				)))
		}
		return f
	}

	firstValue, hasFirst := "", false
	if len(items) > 0 {
		if v, ok := layProp(items[0], "value").(string); ok {
			firstValue, hasFirst = v, true
		}
	}
	var openItems []string
	if s, ok := layUI(c, "open"); ok {
		json.Unmarshal([]byte(s), &openItems)
	}
	userSelected := false
	if s, _ := layUI(c, "userSelected"); s == "1" {
		userSelected = true
	}
	prevLen := 0
	if s, ok := layUI(c, "prevLen"); ok {
		prevLen, _ = strconv.Atoi(s)
	}
	prevStreaming := streaming
	if s, ok := layUI(c, "prevStreaming"); ok {
		prevStreaming = s == "1"
	}
	// Effect 1, deps [items.length, isStreaming, firstItemValue].
	deps := strconv.Itoa(len(items)) + "|" + strconv.FormatBool(streaming) + "|" + strconv.FormatBool(hasFirst) + firstValue
	if d, ok := layUI(c, "deps"); !ok || d != deps {
		if len(items) > 0 {
			if streaming && len(items) > prevLen && !userSelected {
				if last, ok := layProp(items[len(items)-1], "value").(string); ok && last != "" {
					if !layContains(openItems, last) {
						openItems = append(openItems, last)
					}
				}
			} else if len(openItems) == 0 && hasFirst && firstValue != "" {
				openItems = []string{firstValue}
			}
			prevLen = len(items)
		}
	}
	// Effect 2: when streaming ends, collapse back to the first item.
	if prevStreaming && !streaming && !userSelected && len(items) > 0 {
		if hasFirst && firstValue != "" {
			openItems = []string{firstValue}
		} else {
			openItems = []string{}
		}
	}
	laySetUI(c, "deps", deps)
	laySetUI(c, "prevLen", strconv.Itoa(prevLen))
	laySetUI(c, "prevStreaming", layState(streaming, "1", "0"))
	if openItems == nil {
		openItems = []string{}
	}
	b, _ := json.Marshal(openItems)
	laySetUI(c, "open", string(b))

	root := dom.E("div").Class("openui-foldable-section-root").Attr("data-orientation", "vertical").
		Attr("data-oui-accordion", "multiple").
		Attr("data-oui-key", c.UIKey("open")).Attr("data-oui-key-interacted", c.UIKey("userSelected"))
	for i, it := range items {
		var v string
		if pv := layProp(it, "value"); pv != nil {
			v = layJSString(pv)
		} else {
			v = strconv.Itoa(i)
		}
		trigger := ""
		if t := layProp(it, "trigger"); t != nil {
			trigger = layJSString(t)
		}
		isOpen := layContains(openItems, v)
		cc := c.Child(strconv.Itoa(i))
		trigID, contentID := cc.ID("trigger"), cc.ID("content")
		st := layState(isOpen, "open", "closed")
		// Sections open after mount (an effect), so React appends aria-controls last.
		trig := dom.E("button").Attr("type", "button").
			Attr("aria-expanded", strconv.FormatBool(isOpen)).Attr("data-state", st).
			Attr("data-orientation", "vertical").Attr("id", trigID).Class("openui-foldable-section-trigger").
			Attr("data-radix-collection-item", "").AttrIf(isOpen, "aria-controls", contentID).Add(
			dom.E("div").Class("openui-foldable-section-trigger-content-wrapper").Add(
				laySeparator("horizontal", false, "openui-foldable-section-trigger-content-separator"),
				dom.E("div").Class("openui-foldable-section-trigger-content-icon-button-wrapper").Add(
					// IconButton asChild over <span aria-hidden="true" />.
					dom.E("span").Attr("aria-hidden", "true").Class("openui-icon-button", "openui-icon-button-secondary",
						"openui-icon-button-3-extra-small", "openui-icon-button-square",
						"openui-foldable-section-trigger-content-icon-button").Add(
						dom.E("span").Class("openui-icon-button-icon").Add(
							dom.Raw(layIcon("chevron-right", 24, "openui-foldable-section-trigger-content-icon-button-icon")))),
					dom.E("div").Class("openui-foldable-section-trigger-content-text").Add(dom.Text(trigger)),
				),
			),
		)
		content := layCollapsibleContent(contentID, trigID, isOpen, "openui-foldable-section-content", false)
		inner := func(mc *Ctx) dom.Node { return mc.Render(layProp(it, "content")) }
		if mc := layMount(c, strconv.Itoa(i)); isOpen {
			content.Add(inner(mc))
		}
		layPane(c, content, strconv.Itoa(i), isOpen, inner)
		root.Add(dom.E("div").Attr("data-state", st).Attr("data-orientation", "vertical").
			Class("openui-foldable-section-item").Attr("data-oui-value", v).Add(
			dom.E("h3").Attr("data-orientation", "vertical").Attr("data-state", st).Class("openui-foldable-section-header").Add(trig),
			content,
		))
	}
	return layUIBind(c, root, "sections")
}

func layContains(a []string, s string) bool {
	for _, x := range a {
		if x == s {
			return true
		}
	}
	return false
}

// layIcon renders a lucide icon (lucide-react markup) by name.
func layIcon(name string, size float64, class string) string {
	return icons.SVG(icons.Resolve(name), size, class)
}

// layIconButton is components/IconButton as HTML (appearance normal).
func layIconButton(variant, size, shape, class, icon, ariaLabel string) string {
	b := dom.E("button").Class("openui-icon-button", "openui-icon-button-"+variant, "openui-icon-button-"+size,
		"openui-icon-button-"+shape, class).AttrIf(ariaLabel != "", "aria-label", ariaLabel)
	b.Add(dom.E("span").Class("openui-icon-button-icon").Add(dom.Raw(icon)))
	return dom.Render(b)
}

// laySeparator is components/Separator (Radix Separator).
func laySeparator(orientation string, decorative bool, class string) *dom.Element {
	if orientation != "horizontal" && orientation != "vertical" {
		orientation = "horizontal"
	}
	el := dom.E("div").Attr("data-orientation", orientation).Class("openui-separator", class)
	if decorative {
		el.Attr("role", "none")
	} else {
		el.AttrIf(orientation == "vertical", "aria-orientation", "vertical").Attr("role", "separator")
	}
	return el
}
