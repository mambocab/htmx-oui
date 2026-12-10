// Package dom builds HTML trees for component renderers.
//
// Renderers mirror upstream React components, so the builder mirrors React's DOM output rules:
// attributes keep insertion order, boolean attributes render as name="" when true and are
// omitted when false, and style is an ordered list of declarations rendered like React does
// (camelCase property names converted to kebab-case, numbers given "px" where React adds it).
package dom

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
)

// Node is anything that can be written as HTML.
type Node interface {
	WriteHTML(b *strings.Builder)
}

// Attr is one attribute.
type Attr struct {
	Name  string
	Value string
	Bool  bool // render as a boolean attribute (name only)
}

// Element is an HTML element.
type Element struct {
	Tag      string
	Attrs    []Attr
	Style    Style
	Children []Node
}

// Style is an ordered list of CSS declarations.
type Style []Decl

// Decl is one CSS declaration. Prop is kebab-case (or a custom property like --x). Open, when
// set, closes what the value leaves open (a string, a block): a custom property keeps its value
// as written, so the one such declaration is written last, unclosed, where the end of the
// attribute closes it as the end of setProperty's input does; others are closed with Open.
type Decl struct{ Prop, Value, Open string }

var voidTags = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}

// E creates an element.
func E(tag string, children ...Node) *Element { return &Element{Tag: tag, Children: children} }

// Class sets the class attribute from the non-empty parts (like clsx).
func (e *Element) Class(parts ...string) *Element {
	var keep []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			keep = append(keep, p)
		}
	}
	if len(keep) == 0 {
		return e
	}
	return e.Attr("class", strings.Join(keep, " "))
}

// Attr sets an attribute, replacing an existing one with the same name.
func (e *Element) Attr(name, value string) *Element {
	for i := range e.Attrs {
		if e.Attrs[i].Name == name {
			e.Attrs[i] = Attr{Name: name, Value: value}
			return e
		}
	}
	e.Attrs = append(e.Attrs, Attr{Name: name, Value: value})
	return e
}

// AttrIf sets an attribute when cond is true.
func (e *Element) AttrIf(cond bool, name, value string) *Element {
	if cond {
		e.Attr(name, value)
	}
	return e
}

// BoolAttr sets a boolean attribute (React renders disabled={true} as disabled="").
func (e *Element) BoolAttr(name string, on bool) *Element {
	if on {
		e.Attrs = append(e.Attrs, Attr{Name: name, Bool: true})
	}
	return e
}

// Css appends style declarations given as prop, value pairs. Empty values are skipped, as React
// skips undefined/null/"" style values, and so are values the browser would reject for every
// property, as it ignores them when React sets them (cssValue).
func (e *Element) Css(pairs ...string) *Element {
	for i := 0; i+1 < len(pairs); i += 2 {
		v, open, ok := cssValue(pairs[i], pairs[i+1])
		if !ok {
			continue
		}
		e.Style = append(e.Style, Decl{pairs[i], v, open})
	}
	return e
}

// Add appends children; nil nodes are skipped.
func (e *Element) Add(children ...Node) *Element {
	for _, c := range children {
		if c != nil && !isNilElement(c) {
			e.Children = append(e.Children, c)
		}
	}
	return e
}

func isNilElement(n Node) bool {
	el, ok := n.(*Element)
	return ok && el == nil
}

// WriteHTML implements Node.
func (e *Element) WriteHTML(b *strings.Builder) {
	if e == nil {
		return
	}
	b.WriteByte('<')
	b.WriteString(e.Tag)
	for _, a := range e.Attrs {
		b.WriteByte(' ')
		b.WriteString(a.Name)
		if a.Bool {
			b.WriteString(`=""`)
			continue
		}
		b.WriteString(`="`)
		b.WriteString(html.EscapeString(a.Value))
		b.WriteByte('"')
	}
	if nul := e.nulData(); nul != "" {
		b.WriteString(` data-oui-nul="`)
		b.WriteString(html.EscapeString(nul))
		b.WriteByte('"')
	}
	if len(e.Style) > 0 {
		b.WriteString(` style="`)
		last := -1
		for i, d := range e.Style {
			if d.Open != "" {
				last = i
			}
		}
		n := 0
		write := func(d Decl, open string) {
			if n > 0 {
				b.WriteByte(';')
			}
			n++
			b.WriteString(html.EscapeString(d.Prop))
			b.WriteByte(':')
			b.WriteString(html.EscapeString(d.Value + open))
		}
		for i, d := range e.Style {
			if i != last {
				write(d, d.Open)
			}
		}
		if last >= 0 {
			write(e.Style[last], "")
		}
		b.WriteByte('"')
	}
	b.WriteByte('>')
	if voidTags[e.Tag] {
		return
	}
	if textOnly[e.Tag] {
		var t strings.Builder
		textOf(e.Children, &t)
		writeText(b, t.String(), true)
	} else {
		writeChildren(b, e.Children, new(bool))
	}
	b.WriteString("</")
	b.WriteString(e.Tag)
	b.WriteByte('>')
}

// Text is escaped text.
type Text string

// WriteHTML implements Node.
func (t Text) WriteHTML(b *strings.Builder) { writeText(b, string(t), false) }

// Raw is trusted HTML: only output of trusted generators (the embedded text pipeline, icon SVGs).
// Never wrap document strings in Raw.
type Raw string

// WriteHTML implements Node.
func (r Raw) WriteHTML(b *strings.Builder) {
	if strings.IndexByte(string(r), 0) < 0 {
		b.WriteString(string(r))
		return
	}
	rawNul(string(r), b)
}

// Fragment groups nodes without a wrapper element.
type Fragment []Node

// WriteHTML implements Node.
func (f Fragment) WriteHTML(b *strings.Builder) { writeChildren(b, f, new(bool)) }

// textSep separates adjacent text children. React creates one DOM text node per string child
// ({sign}{value}%: three nodes), where the HTML parser would join adjacent text into one; the
// comment keeps them apart, as React's own server rendering does. Chromium shapes each text
// node on its own, so one joined node can be a fraction of a pixel narrower or wider than
// React's nodes (kerning across the joins), enough to move a box across a pixel boundary with
// some fonts.
const textSep = "<!-- -->"

// writeChildren writes nodes, fragments flattened, with textSep between adjacent non-empty
// text nodes; text tells whether the last node written at this level was text.
func writeChildren(b *strings.Builder, nodes []Node, text *bool) {
	for _, n := range nodes {
		switch c := n.(type) {
		case nil:
		case Fragment:
			writeChildren(b, c, text)
		case Text:
			if c == "" {
				continue
			}
			if *text {
				b.WriteString(textSep)
			}
			c.WriteHTML(b)
			*text = true
		default:
			if isNilElement(n) {
				continue
			}
			n.WriteHTML(b)
			*text = false
		}
	}
}

// Render returns the HTML for a node.
func Render(n Node) string {
	var b strings.Builder
	if n != nil {
		n.WriteHTML(&b)
	}
	return b.String()
}

// HTML can't carry U+0000: the parser drops it from text and turns it into U+FFFD in attribute
// values, while React sets text and attributes through the DOM and keeps it. So text writes it
// as a <oui-nul></oui-nul> element, and an element whose attributes or style values hold it, or
// whose text does where no element can stand (textarea), gets them as JSON in data-oui-nul.
// oui.js puts U+0000 back after the page loads and after each swap.
const nulMark = "<oui-nul></oui-nul>"

// textOnly are the elements whose content the parser reads as text.
var textOnly = map[string]bool{"textarea": true, "title": true}

func (e *Element) nulData() string {
	if !e.holdsNul() {
		return ""
	}
	var a, s map[string]string
	for _, at := range e.Attrs {
		if strings.IndexByte(at.Value, 0) >= 0 {
			if a == nil {
				a = map[string]string{}
			}
			a[at.Name] = at.Value
		}
	}
	for _, d := range e.Style {
		if strings.IndexByte(d.Value, 0) >= 0 {
			if s == nil {
				s = map[string]string{}
			}
			s[d.Prop] = d.Value
		}
	}
	var t *string
	if textOnly[e.Tag] && textHoldsNul(e.Children) {
		var b strings.Builder
		textOf(e.Children, &b)
		str := b.String()
		t = &str
	}
	out, _ := json.Marshal(struct {
		A map[string]string `json:"a,omitempty"`
		S map[string]string `json:"s,omitempty"`
		T *string           `json:"t,omitempty"`
	}{a, s, t})
	return string(out)
}

func (e *Element) holdsNul() bool {
	for _, at := range e.Attrs {
		if strings.IndexByte(at.Value, 0) >= 0 {
			return true
		}
	}
	for _, d := range e.Style {
		if strings.IndexByte(d.Value, 0) >= 0 {
			return true
		}
	}
	return textOnly[e.Tag] && textHoldsNul(e.Children)
}

func textHoldsNul(nodes []Node) bool {
	for _, n := range nodes {
		switch x := n.(type) {
		case Text:
			if strings.IndexByte(string(x), 0) >= 0 {
				return true
			}
		case Fragment:
			if textHoldsNul(x) {
				return true
			}
		}
	}
	return false
}

func textOf(nodes []Node, b *strings.Builder) {
	for _, n := range nodes {
		switch x := n.(type) {
		case Text:
			b.WriteString(string(x))
		case Fragment:
			textOf(x, b)
		}
	}
}

func writeText(b *strings.Builder, s string, inText bool) {
	for {
		i := strings.IndexByte(s, 0)
		if i < 0 {
			b.WriteString(html.EscapeString(s))
			return
		}
		b.WriteString(html.EscapeString(s[:i]))
		if !inText {
			b.WriteString(nulMark)
		}
		s = s[i+1:]
	}
}

// rawNul rewrites trusted markup holding U+0000 the same way: in text as <oui-nul></oui-nul>,
// and in a tag's attribute values as data-oui-nul on that tag. The markup is a generator's
// (React's renderToString): attributes are name="value" with entities in the value.
func rawNul(r string, b *strings.Builder) {
	for len(r) > 0 {
		lt := strings.IndexByte(r, '<')
		if lt < 0 {
			writeRawText(b, r)
			return
		}
		writeRawText(b, r[:lt])
		r = r[lt:]
		// The tag runs to the first ">" outside a quoted value.
		end, q := -1, byte(0)
		for i := 1; i < len(r); i++ {
			c := r[i]
			if q != 0 {
				if c == q {
					q = 0
				}
				continue
			}
			if c == '"' || c == '\'' {
				q = c
			} else if c == '>' {
				end = i
				break
			}
		}
		if end < 0 {
			b.WriteString(strings.ReplaceAll(r, "\x00", ""))
			return
		}
		tag := r[:end+1]
		r = r[end+1:]
		if strings.IndexByte(tag, 0) < 0 {
			b.WriteString(tag)
			continue
		}
		attrs := map[string]string{}
		for _, m := range rawAttr.FindAllStringSubmatch(tag, -1) {
			if strings.IndexByte(m[2], 0) >= 0 {
				attrs[m[1]] = html.UnescapeString(m[2])
			}
		}
		tag = strings.ReplaceAll(tag, "\x00", "")
		close := len(tag) - 1
		if strings.HasSuffix(tag, "/>") {
			close--
		}
		j, _ := json.Marshal(struct {
			A map[string]string `json:"a"`
		}{attrs})
		b.WriteString(tag[:close])
		b.WriteString(` data-oui-nul="` + html.EscapeString(string(j)) + `"`)
		b.WriteString(tag[close:])
	}
}

var rawAttr = regexp.MustCompile(`\s([^\s="'<>/]+)="([^"]*)"`)

func writeRawText(b *strings.Builder, s string) {
	b.WriteString(strings.ReplaceAll(s, "\x00", nulMark))
}
