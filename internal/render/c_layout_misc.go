package render

// Ports of genui-lib/Steps, Carousel, Separator, Modal, ListBlock/ListItem,
// FollowUpBlock/FollowUpItem and the chat library's Card (with CardSourceProvider + Sources),
// with their components/* counterparts. Client behavior (carousel scrolling, modal portal,
// focus and Escape, source links) lives in assets/js/behaviors/layout.js.

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

func init() {
	register("", "Steps", laySteps)
	register("", "StepsItem", layNull)
	register("", "Carousel", layCarousel)
	register("", "Separator", func(c *Ctx, el *lang.Element) dom.Node {
		o, _ := el.Prop("orientation").(string)
		return laySeparator(o, lang.Truthy(el.Prop("decorative")), "")
	})
	register("default", "Modal", layModal)
	register("", "ListBlock", layListBlock)
	register("", "ListItem", layNull)
	register("chat", "FollowUpBlock", layFollowUpBlock)
	register("chat", "FollowUpItem", layNull)
	register("chat", "Card", layChatCard)
}

func laySteps(c *Ctx, el *lang.Element) dom.Node {
	steps := dom.E("div").Class("openui-steps")
	for i, it := range layItems(el, "items") {
		details := layProp(it, "details")
		var detailsNode dom.Node
		if s, ok := details.(string); ok {
			detailsNode = c.Child(strconv.Itoa(i)).Text("MarkDownRenderer", map[string]any{"textMarkdown": s})
		} else {
			detailsNode = c.Child(strconv.Itoa(i)).Render(details)
		}
		steps.Add(dom.E("div").Class("openui-step-item").Add(
			dom.E("div").Class("openui-step-connector").Add(
				dom.E("div").Class("openui-step-number").Add(
					dom.E("div").Class("openui-step-number-inner").Add(dom.Text(strconv.Itoa(i+1)))),
				dom.E("div").Class("openui-connector-line"),
			),
			dom.E("div").Class("openui-step-content").Add(
				dom.E("span").Class("openui-step-title").Add(c.Render(layProp(it, "title"))),
				dom.E("div").Class("openui-step-details").Add(detailsNode),
			),
		))
	}
	return dom.E("div").Class("openui-steps-container").Add(steps)
}

// layCarouselRoot is components/Carousel + CarouselContent around items. The previous/next
// buttons and the content masks depend on measured overflow; layout.js adds them.
func layCarouselRoot(variant string, showButtons bool, items ...dom.Node) (*dom.Element, *dom.Element) {
	content := dom.E("div").Class("openui-carousel-content").Attr("data-oui-keep", "class").Add(items...)
	root := dom.E("div").Class("openui-carousel", "openui-carousel--"+variant).
		Attr("data-oui-carousel", "").Attr("data-oui-keep", "js").Add(content)
	if showButtons {
		root.Attr("data-oui-prev", layIconButton("secondary", "small", "square", "", layIcon("chevron-left", 24, ""), "")).
			Attr("data-oui-next", layIconButton("secondary", "small", "square", "", layIcon("chevron-right", 24, ""), ""))
	}
	return root, content
}

func layCarousel(c *Ctx, el *lang.Element) dom.Node {
	variant := "card"
	if v, ok := el.Props.Get("variant"); ok {
		variant = layJSString(v) // `variant = "card"` default applies to undefined only
		if v == nil {
			variant = "null"
		}
	}
	var items []dom.Node
	for i, it := range List(el, "children") {
		items = append(items, dom.E("div").Class("openui-carousel-item").Add(c.Child(strconv.Itoa(i)).Render(it)))
	}
	root, _ := layCarouselRoot(variant, true, items...)
	return root
}

var layModalSizes = map[string]string{"sm": "openui-modal-sm", "md": "openui-modal-md", "lg": "openui-modal-lg"}

func layModal(c *Ctx, el *lang.Element) dom.Node {
	prop := el.Prop("open")
	v := c.StateField("open", prop)
	open := v == true || v == "true"
	mc := layMount(c, "body")
	if !open {
		return nil
	}
	size := "md"
	if s, ok := el.Prop("size").(string); ok {
		size = s
	}
	closeID := c.On("modal", "close", func(Event) { c.SetStateField("open", prop, false, "") })
	clickID := c.On("modal-click", "click", func(Event) { c.SetStateField("open", prop, false, "") })
	title := ""
	if t := el.Prop("title"); t != nil {
		title = lang.ToString(t)
	}
	modal := dom.E("div").Class("openui-modal-root").Add(
		Bind(dom.E("div").Class("openui-modal-overlay"), clickID, "click"),
		Bind(dom.E("div").Class("openui-modal-content", layModalSizes[size]).Attr("role", "dialog").
			Attr("aria-modal", "true").Attr("aria-labelledby", "openui-modal-title").Attr("tabindex", "-1").
			Attr("data-oui-modal", ""), closeID, "oui-close").Add(
			dom.E("div").Class("openui-modal-header").Add(
				dom.E("h2").Attr("id", "openui-modal-title").Class("openui-modal-title").Add(dom.Text(title)),
				Bind(dom.E("button").Class("openui-modal-close").Attr("aria-label", "Close"), clickID, "click").
					Add(dom.Raw(layIcon("x", 18, ""))),
			),
			dom.E("div").Class("openui-modal-body").Add(mc.Render(el.Prop("children"))),
		),
	)
	// createPortal(…, document.body): layout.js moves the modal out of #root.
	return dom.E("div").Attr("data-oui-portal", c.ID("modal")).BoolAttr("hidden", true).Add(modal)
}

func layListBlock(c *Ctx, el *lang.Element) dom.Node {
	items := layItems(el, "items")
	variant := "number"
	if v, ok := el.Prop("variant").(string); ok {
		variant = v
	}
	size := "default"
	if s, ok := el.Prop("size").(string); ok {
		size = s
	}
	listHasSubtitle := false
	for _, it := range items {
		if lang.Truthy(layProp(it, "subtitle")) {
			listHasSubtitle = true
		}
	}
	small := size == "small"
	block := dom.E("div").Class("openui-list-block", layIf(small, "openui-list-block--small"))
	for i, it := range items {
		title := ""
		if t := layProp(it, "title"); t != nil {
			title = lang.ToString(t)
		}
		subtitle := ""
		if s := layProp(it, "subtitle"); lang.Truthy(s) {
			subtitle = lang.ToString(s)
		}
		action := layProp(it, "action")
		hasAction := lang.Truthy(action)
		actionLabel := ""
		if a := layProp(it, "actionLabel"); hasAction && lang.Truthy(a) {
			actionLabel = lang.ToString(a)
		}

		indicator := dom.E("div").Class("openui-list-item-indicator",
			layIf(!listHasSubtitle, "openui-list-item-indicator-no-subtitle"),
			layIf(hasAction, "openui-list-item-indicator-clickable"))
		switch variant {
		case "number":
			indicator.Add(dom.E("div").Class("openui-list-item-indicator-number").Add(dom.Text(strconv.Itoa(i + 1))))
		case "image":
			if img, ok := layProp(it, "image").(*lang.Object); ok {
				src, hasSrc := img.Get("src")
				alt, hasAlt := img.Get("alt")
				if lang.Truthy(src) || lang.Truthy(alt) {
					im := dom.E("img")
					if hasSrc && src != nil && src != "" { // React drops src=""
						im.Attr("src", lang.ToString(src))
					}
					if hasAlt && alt != nil {
						im.Attr("alt", lang.ToString(alt))
					}
					indicator.Add(dom.E("div").Class("openui-list-item-indicator-image").Add(im.Attr("width", "40").Attr("height", "40")))
				}
			}
		}
		content := dom.E("div").Class("openui-list-item-content")
		if title != "" {
			content.Add(dom.E("div").Class("openui-list-item-title").Add(dom.Text(title)))
		}
		if subtitle != "" {
			content.Add(dom.E("div").Class("openui-list-item-subtitle").Add(dom.Text(subtitle)))
		}
		wrapper := dom.E("div").Class("openui-list-item-content-wrapper").Add(content)
		if hasAction {
			act := dom.E("div").Class("openui-list-item-action")
			if actionLabel != "" {
				act.Add(dom.E("div").Class("openui-list-item-action-label").Add(dom.Text(actionLabel)))
			}
			act.Add(dom.E("div").Class("openui-list-item-action-icon").Add(dom.Raw(layIcon("chevron-right", 16, ""))))
			wrapper.Add(act)
		}
		inner := dom.E("div").Class("openui-list-item", layIf(hasAction, "openui-list-item-clickable"))
		if hasAction {
			inner.Attr("role", "button").Attr("tabindex", "0")
			plan, _ := action.(*lang.ActionPlan)
			t := title
			Bind(inner, c.Child(strconv.Itoa(i)).On("list-item", "click", func(Event) {
				c.host.TriggerAction(t, "", plan)
			}), "click")
		}
		inner.Add(indicator, wrapper)
		block.Add(dom.E("div").Class("openui-list-item-wrapper", layIf(small, "openui-list-item-wrapper--small"),
			layIf(hasAction, "openui-list-item-wrapper-with-action")).Add(inner))
	}
	return block
}

func layIf(b bool, s string) string {
	if b {
		return s
	}
	return ""
}

func layFollowUpBlock(c *Ctx, el *lang.Element) dom.Node {
	block := dom.E("div").Class("openui-follow-up-block").Add(
		dom.E("div").Class("openui-follow-up-block__header").Add(dom.Text("Related Queries")))
	for i, it := range layItems(el, "items") {
		text := ""
		if t := layProp(it, "text"); t != nil {
			text = lang.ToString(t)
		}
		b := dom.E("button").Class("openui-follow-up-item")
		if text != "" {
			b.Add(dom.E("span").Class("openui-follow-up-item-text").Add(dom.Text(text)))
		}
		block.Add(Bind(b, c.Child(strconv.Itoa(i)).On("follow-up", "click", func(Event) {
			c.host.TriggerAction(text, "", nil)
		}), "click"))
	}
	return block
}

// Chat Card (CardSourceProvider + OpenUICard + Sources)

type laySource struct {
	title, sourceName, url string
	hasURL                 bool
	favicon                string
}

func layChatCard(c *Ctx, el *lang.Element) dom.Node {
	var sources []laySource
	for _, v := range List(el, "sources") {
		o, ok := v.(*lang.Object)
		if !ok {
			continue
		}
		s := laySource{}
		if t := o.Value("title"); t != nil {
			s.title = lang.ToString(t)
		}
		if t := o.Value("sourceName"); t != nil {
			s.sourceName = lang.ToString(t)
		}
		if u, ok := o.Value("url").(string); ok {
			s.url, s.hasURL = u, true
		}
		s.favicon = layFaviconURL(s.url)
		sources = append(sources, s)
	}
	env := &TextEnv{}
	if outer, ok := c.Value(TextEnvKey).(*TextEnv); ok && outer != nil {
		env.Mode = outer.Mode
	}
	for _, s := range sources {
		env.Sources = append(env.Sources, TextSource{Title: s.title, SourceName: s.sourceName, URL: s.url})
	}
	cc := c.With(TextEnvKey, env)
	card := Card("card", "full").Css("display", "flex", "flex-direction", "column", "gap", "var(--openui-space-m)").
		Add(cc.Render(el.Prop("children")))
	if len(sources) > 0 {
		card.Add(layListedSources(sources))
	}
	return card
}

// layFaviconURL mirrors getFaviconUrl (new URL(url).hostname, "" when it doesn't parse).
func layFaviconURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		return ""
	}
	special := map[string]bool{"http": true, "https": true, "ws": true, "wss": true, "ftp": true}
	host := strings.ToLower(u.Hostname())
	if special[strings.ToLower(u.Scheme)] && host == "" {
		return ""
	}
	if u.Opaque != "" {
		host = ""
	}
	return "https://www.google.com/s2/favicons?sz=128&domain=" + host
}

func layListedSources(sources []laySource) dom.Node {
	var items []dom.Node
	globe := layIcon("globe", 20, "")
	for i, s := range sources {
		hasURL := strings.TrimSpace(s.url) != ""
		var logo dom.Node
		if s.favicon == "" {
			logo = dom.Raw(globe)
		} else {
			// SourceFaviconImage: layout.js swaps in the globe on error or a 16x16 placeholder.
			logo = dom.E("img").Attr("src", s.favicon).Attr("alt", s.sourceName).Attr("height", "20").
				Attr("width", "20").Class("openui-source-favicon-image").Attr("data-oui-fallback", globe)
		}
		item := dom.E("div").Class("openui-listed-source-item", layIf(hasURL, "openui-listed-source-item--has-url")).
			Attr("role", "button").Attr("tabindex", "0").Attr("data-source-id", strconv.Itoa(i)).
			Attr("data-oui-source-url", s.url).Add(
			dom.E("div").Class("openui-listed-source-item__header").Add(
				dom.E("div").Class("openui-listed-source-item__logo").Attr("data-oui-keep", "favicon").Add(logo),
				dom.E("span").Class("openui-listed-source-item__source-name").Add(dom.Text(s.sourceName)),
			),
			dom.E("div").Class("openui-listed-source-item__title").Add(dom.Text(s.title)),
		)
		items = append(items, dom.E("div").Class("openui-carousel-item", "openui-listed-sources-item-container",
			layIf(s.url != "", "openui-listed-sources-item-container--has-url")).Add(item))
	}
	carousel, _ := layCarouselRoot("sunk", false, items...)
	header := dom.E("div").Class("openui-listed-sources-header").Attr("data-oui-keep", "js").
		Attr("data-oui-left", layIconButton("secondary", "small", "square", "", layIcon("chevron-left", 24, ""), "")).
		Attr("data-oui-right", layIconButton("secondary", "small", "square", "", layIcon("chevron-right", 24, ""), "")).
		Add(dom.E("span").Class("openui-listed-sources-header__title").Add(dom.Text("Sources")))
	return dom.E("div").Class("openui-listed-sources").Attr("data-oui-sources", "").Add(header, carousel)
}
