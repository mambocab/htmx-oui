package render

// Ports of the "Content" and "Data Display" genui components (upstream @openuidev/react-ui
// genui-lib/{TextContent,MarkDownRenderer,Callout,TextCallout,Image,ImageBlock,ImageGallery,
// CodeBlock,InlineHeader,Tag,TagBlock,Icon,IconButton} and the components they render).
// Client behavior (copy feedback, gallery modal, image load state, callout auto-dismiss) lives in
// assets/js/behaviors/content.js.

import (
	"strconv"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/icons"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// leafProps builds the props object of a text leaf, leaving out undefined (nil) values the way
// a JS object literal with `undefined` members serializes.
func leafProps(kv ...any) map[string]any {
	m := make(map[string]any, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == nil {
			continue
		}
		if s, ok := kv[i+1].(*string); ok {
			if s == nil {
				continue
			}
			m[kv[i].(string)] = *s
			continue
		}
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// optStr is a string prop as *string: nil when the prop is not a string (undefined in JS).
func optStr(el *lang.Element, name string) *string {
	if s, ok := el.Prop(name).(string); ok {
		return &s
	}
	return nil
}

// strProp reads a string prop of an element value (`node?.props?.[key]` when a string).
func strProp(node lang.Value, key string) (string, bool) {
	e := Elem(node)
	if e == nil || e.Props == nil {
		return "", false
	}
	s, ok := e.Prop(key).(string)
	return s, ok
}

// iconNode is upstream's IconWrapper (lucide icon, default size 14) for name and category.
func iconNode(name, category string, size float64) dom.Node {
	key := icons.ResolveWithFallback(name, category)
	if key == "" {
		return nil
	}
	return dom.Raw(icons.SVG(key, size, ""))
}

// lucide renders a lucide-react icon imported directly (not through IconWrapper).
func lucide(key string, size float64) dom.Node { return dom.Raw(icons.SVG(key, size, "")) }

// reactChild renders a lang value the way React renders it as a child: strings and numbers as
// text, booleans and null as nothing, arrays item by item.
func reactChild(v lang.Value) dom.Node {
	switch x := v.(type) {
	case string:
		if x == "" {
			return nil
		}
		return dom.Text(x)
	case float64:
		return dom.Text(lang.FormatNumber(x))
	case []lang.Value:
		f := dom.Fragment{}
		for _, e := range x {
			f = append(f, reactChild(e))
		}
		return f
	case *lang.Object, *lang.ActionPlan, *lang.Binding:
		panic("Objects are not valid as a React child")
	}
	return nil
}

// asArray mirrors genui-lib helpers asArray.
func asArray(v lang.Value) []lang.Value {
	switch x := v.(type) {
	case []lang.Value:
		return x
	case nil:
		return nil
	}
	return []lang.Value{v}
}

// withProps returns a copy of an element with prop overrides (`{...node, props: {...node.props,
// ...overrides}}`); a nil override value removes the prop (undefined).
func withProps(e *lang.Element, kv ...any) *lang.Element {
	cp := *e
	if e.Props != nil {
		cp.Props = e.Props.Clone()
	} else {
		cp.Props = lang.NewObject()
	}
	for i := 0; i+1 < len(kv); i += 2 {
		k := kv[i].(string)
		if kv[i+1] == nil {
			cp.Props.Delete(k)
			continue
		}
		cp.Props.Set(k, kv[i+1].(lang.Value))
	}
	return &cp
}

func isElementOf(v lang.Value, names ...string) (*lang.Element, bool) {
	e := Elem(v)
	if e == nil {
		return nil, false
	}
	for _, n := range names {
		if e.Type == n {
			return e, true
		}
	}
	return nil, false
}

// IconButtonBase is components/IconButton's <button> (appearance normal).
func IconButtonBase(variant, size, shape string, icon dom.Node, extraClass ...string) *dom.Element {
	variants := map[string]string{"primary": "openui-icon-button-primary", "secondary": "openui-icon-button-secondary", "tertiary": "openui-icon-button-tertiary"}
	sizes := map[string]string{"3-extra-small": "openui-icon-button-3-extra-small", "2-extra-small": "openui-icon-button-2-extra-small",
		"extra-small": "openui-icon-button-extra-small", "small": "openui-icon-button-small", "medium": "openui-icon-button-medium", "large": "openui-icon-button-large"}
	shapes := map[string]string{"square": "openui-icon-button-square", "circle": "openui-icon-button-circle"}
	cls := append([]string{"openui-icon-button", variants[variant], sizes[size], shapes[shape]}, extraClass...)
	b := dom.E("button").Class(cls...)
	if icon != nil {
		b.Add(dom.E("span").Class("openui-icon-button-icon").Add(icon))
	}
	return b
}

// TagBase is components/Tag.
func TagBase(text dom.Node, icon dom.Node, hasIcon bool, size, variant lang.Value) *dom.Element {
	sizes := map[string]string{"sm": "openui-tag-sm", "md": "openui-tag-md", "lg": "openui-tag-lg"}
	variants := map[string]string{"neutral": "openui-tag-neutral", "info": "openui-tag-info", "success": "openui-tag-success", "warning": "openui-tag-warning", "danger": "openui-tag-danger"}
	t := dom.E("div").Class("openui-tag", mapKey(sizes, size), mapKey(variants, variant))
	if hasIcon {
		t.Add(dom.E("span").Class("openui-tag-icon").Add(icon))
	}
	return t.Add(dom.E("span").Class("openui-tag-text").Add(text))
}

// tagIcon mirrors `icon?.props?.name ? <IconWrapper .../> : undefined` for a Tag's icon prop.
func tagIcon(iconProp lang.Value) (dom.Node, bool) {
	name, _ := strProp(iconProp, "name")
	if name == "" {
		return nil, false
	}
	cat, _ := strProp(iconProp, "category")
	return iconNode(name, cat, 14), true
}

// defParam mirrors a destructuring default `{ x = def }`: def when the prop is absent, the value
// otherwise (nil for null, which a default does not replace).
func defParam(el *lang.Element, name string, def lang.Value) lang.Value {
	v, ok := el.Props.Get(name)
	if !ok {
		return def
	}
	return v
}

// mapKey is `map[v]` for a JS value: only strings hit.
func mapKey(m map[string]string, v lang.Value) string {
	if s, ok := v.(string); ok {
		return m[s]
	}
	return ""
}

// jsPx formats `${n}px` for a JS number.
func jsPx(f float64) string { return lang.FormatNumber(f) + "px" }

func init() {
	bodySizeVars := map[string]string{
		"small": "--openui-text-body-sm", "default": "--openui-text-body-default", "large": "--openui-text-body-lg",
		"small-heavy": "--openui-text-body-sm-heavy", "large-heavy": "--openui-text-body-lg-heavy",
	}
	register("", "TextContent", func(c *Ctx, el *lang.Element) dom.Node {
		size := "default"
		if v := el.Prop("size"); v != nil { // `(props.size as string) ?? "default"`
			size = lang.ToString(v)
		}
		div := dom.E("div")
		if size != "default" {
			varName, ok := bodySizeVars[size]
			if !ok {
				varName = bodySizeVars["default"]
			}
			div.Css("--openui-text-body-default", "var("+varName+")",
				"--openui-text-body-default-letter-spacing", "var("+varName+"-letter-spacing)")
		}
		text := ""
		if v := el.Prop("text"); v != nil {
			text = lang.ToString(v)
		}
		return div.Add(c.Text("TextContentWrapper", map[string]any{"textMarkdown": text}))
	})

	register("", "MarkDownRenderer", func(c *Ctx, el *lang.Element) dom.Node {
		return c.Text("MarkDownRenderer", leafProps("textMarkdown", el.Prop("textMarkdown"), "variant", el.Prop("variant")))
	})

	calloutVariants := map[string]string{"info": "info", "warning": "warning", "success": "success", "error": "warning", "neutral": "neutral"}
	register("", "Callout", func(c *Ctx, el *lang.Element) dom.Node {
		prop := el.Prop("visible")
		_, reactive := prop.(*lang.Binding)
		visible := true
		if reactive {
			v := c.StateField("visible", prop)
			visible = v == true || v == "true"
		}
		if !visible {
			return nil
		}
		variant := calloutVariants[Str(el, "variant")]
		if variant == "" {
			variant = "info"
		}
		cls := map[string]string{"info": "openui-callout-info", "danger": "openui-callout-danger", "warning": "openui-callout-warning",
			"success": "openui-callout-success", "neutral": "openui-callout-neutral"}
		d := dom.E("div")
		if !reactive {
			d.Class("openui-callout", cls[variant])
		} else {
			d.Class("openui-callout", cls[variant], "openui-callout-autodismiss").Css("--callout-duration", "3000ms")
			id := c.On("dismiss", "dismiss", func(Event) {
				c.SetStateField("visible", prop, false, "Callout")
			})
			Bind(d, id, "oui-dismiss")
			d.Attr("data-oui-callout", "")
		}
		if t := reactChild(el.Prop("title")); t != nil {
			d.Add(dom.E("span").Class("openui-callout-title").Add(t))
		}
		d.Add(dom.E("span").Class("openui-callout-description").Add(
			c.Text("MarkDownRenderer", leafProps("textMarkdown", el.Prop("description")))))
		return d
	})

	register("", "TextCallout", func(c *Ctx, el *lang.Element) dom.Node {
		variants := map[string]string{"neutral": "openui-text-callout-neutral", "info": "openui-text-callout-info",
			"warning": "openui-text-callout-warning", "success": "openui-text-callout-success", "danger": "openui-text-callout-danger"}
		variant := defParam(el, "variant", "neutral")
		content := dom.E("div").Class("openui-text-callout-content")
		if t := reactChild(el.Prop("title")); t != nil && lang.Truthy(el.Prop("title")) {
			content.Add(dom.E("span").Class("openui-text-callout-content-title").Add(t))
		}
		if t := reactChild(el.Prop("description")); t != nil && lang.Truthy(el.Prop("description")) {
			content.Add(dom.E("span").Class("openui-text-callout-content-description").Add(t))
		}
		return dom.E("div").Class("openui-text-callout", mapKey(variants, variant)).Add(content)
	})

	register("", "Image", func(c *Ctx, el *lang.Element) dom.Node {
		src := ""
		if lang.Truthy(el.Prop("src")) {
			src = lang.ToString(el.Prop("src"))
		}
		return ImageBase(src, optStr(el, "alt"))
	})

	register("", "ImageBlock", func(c *Ctx, el *lang.Element) dom.Node {
		src, _ := el.Prop("src").(string)
		if src == "" {
			return nil
		}
		img := dom.E("img").Attr("src", src).Class("openui-image-block-image")
		if alt := optStr(el, "alt"); alt != nil {
			img.Attr("alt", *alt)
		}
		return dom.E("div").Class("openui-image-block-wrapper").Attr("data-oui-image-block", "").
			Css("--bg-image", "url("+src+")").
			Add(img, dom.E("div").Class("openui-image-block-loader"))
	})

	register("", "ImageGallery", func(c *Ctx, el *lang.Element) dom.Node {
		images, _ := el.Prop("images").([]lang.Value)
		if len(images) == 0 {
			return nil
		}
		layout := map[int]string{1: "openui-gallery--single", 2: "openui-gallery--double", 3: "openui-gallery--triple", 4: "openui-gallery--quad"}[len(images)]
		if layout == "" {
			layout = "openui-gallery--default"
		}
		grid := dom.E("div").Class("openui-gallery__grid")
		for i, im := range images {
			if i >= 5 {
				break
			}
			o, _ := im.(*lang.Object)
			cell := dom.E("div").Class("openui-gallery__image")
			if i == 0 {
				cell.Class("openui-gallery__image", "openui-gallery__image--main")
			}
			cell.Add(galleryImg(o, i))
			grid.Add(cell)
		}
		if len(images) > 5 {
			grid.Add(dom.E("div").Class("openui-gallery__show-all-button").Add(
				ButtonBase("primary", "small", "").Add(dom.Text("Show All"))))
		}
		// The modal (a portal on document.body in upstream) is built by content.js from this data.
		data := make([]lang.Value, len(images))
		for i, im := range images {
			o, _ := im.(*lang.Object)
			src, alt := lang.Value(nil), lang.Value(nil)
			if o != nil {
				src, alt = o.Value("src"), o.Value("alt")
			}
			data[i] = lang.ObjectOf("src", src, "alt", alt)
		}
		return dom.E("div").Class("openui-gallery", layout).Attr("data-oui-gallery", lang.JSONString(data)).Add(grid)
	})

	register("", "CodeBlock", func(c *Ctx, el *lang.Element) dom.Node {
		return c.Text("CodeBlock", leafProps("language", el.Prop("language"), "codeString", el.Prop("codeString")))
	})

	register("", "InlineHeader", func(c *Ctx, el *lang.Element) dom.Node {
		if !lang.Truthy(el.Prop("heading")) && !lang.Truthy(el.Prop("description")) {
			return nil
		}
		return c.Text("InlineHeader", leafProps("heading", el.Prop("heading"), "description", el.Prop("description")))
	})

	register("", "Tag", func(c *Ctx, el *lang.Element) dom.Node {
		icon, has := tagIcon(el.Prop("icon"))
		return TagBase(reactChild(el.Prop("text")), icon, has, defParam(el, "size", "md"), defParam(el, "variant", "neutral"))
	})

	register("", "TagBlock", func(c *Ctx, el *lang.Element) dom.Node {
		b := dom.E("div").Class("openui-tag-block")
		size := defParam(el, "size", "md")
		for _, t := range asArray(el.Prop("tags")) {
			b.Add(TagBase(reactChild(t), nil, false, size, "neutral"))
		}
		return b
	})

	register("", "Icon", func(c *Ctx, el *lang.Element) dom.Node {
		if !lang.Truthy(el.Prop("name")) {
			return nil
		}
		return iconNode(lang.ToString(el.Prop("name")), Str(el, "category"), 14)
	})

	register("", "IconButton", func(c *Ctx, el *lang.Element) dom.Node {
		ic := Elem(el.Prop("icon"))
		if ic == nil {
			panic("Cannot read properties of undefined (reading 'props')")
		}
		name, _ := ic.Prop("name").(string)
		cat, _ := ic.Prop("category").(string)
		variant := KeyNullish(el, "variant", "secondary")
		size := KeyNullish(el, "size", "medium")
		shape := KeyNullish(el, "shape", "square")
		b := IconButtonBase(variant, size, shape, iconNode(name, cat, 14)).BoolAttr("disabled", c.Streaming())
		label := Str(el, "name")
		if label != "" || el.Prop("name") != nil {
			b.Attr("aria-label", lang.ToString(el.Prop("name")))
		}
		action := Plan(el, "action")
		id := c.On("click", "click", func(Event) { c.TriggerAction(label, action) })
		// The icon span must come after the (empty) Slottable children: same order as upstream.
		return Bind(b, id, "click")
	})
}

// ImageBase is components/Image inside Radix AspectRatio (ratio 3:2, scale fill). alt nil omits
// the attribute.
func ImageBase(src string, alt *string) *dom.Element {
	img := dom.E("img")
	if src != "" { // React 19 drops an empty src attribute.
		img.Attr("src", src)
	}
	if alt != nil {
		img.Attr("alt", *alt)
	}
	img.Class("openui-image", "openui-image-fill").Attr("data-oui-image", "")
	return dom.E("div").Css("position", "relative", "width", "100%", "padding-bottom", strconv.FormatFloat(100/1.5, 'g', -1, 64)+"%").
		Attr("data-radix-aspect-ratio-wrapper", "").
		Add(dom.E("div").Css("position", "absolute", "top", "0px", "right", "0px", "bottom", "0px", "left", "0px").Add(img))
}

func galleryImg(o *lang.Object, i int) *dom.Element {
	img := dom.E("img")
	var src, alt lang.Value
	if o != nil {
		src, alt = o.Value("src"), o.Value("alt")
	}
	if s, ok := src.(string); ok && s != "" {
		img.Attr("src", s)
	}
	a := "Gallery image " + strconv.Itoa(i+1)
	if lang.Truthy(alt) {
		a = lang.ToString(alt)
	}
	return img.Attr("alt", a)
}
