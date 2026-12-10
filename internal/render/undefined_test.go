package render

import (
	"testing"

	"github.com/mambocab/htmx-oui/internal/lang"
)

// TestUndefinedProps: a prop that evaluates to undefined renders as an absent prop (a
// destructuring default applies), not as null; undefined inside a prop's lists renders as null.
func TestUndefinedProps(t *testing.T) {
	render := func(src string) string {
		res, _ := renderPanesFor(t, src, Options{})
		return res.HTML
	}
	same := []struct{ undef, want string }{
		{`root = Stack([Tag("t", null, "md", {}.a)])`, `root = Stack([Tag("t", null, "md")])`},
		{`root = Stack([Tag("t", null, [1][5], "info")])`, `root = Stack([Tag("t", null, "md", "info")])`},
		{`root = Carousel([[TextContent("a")]], {}.a)`, `root = Carousel([[TextContent("a")]])`},
		{`root = Stack([Table([Col("c", [[1][5], "x"])])])`, `root = Stack([Table([Col("c", [null, "x"])])])`},
		{`root = Stack([TagBlock(["a", [1][5]])])`, `root = Stack([TagBlock(["a", null])])`},
	}
	for _, c := range same {
		if got, want := render(c.undef), render(c.want); got != want {
			t.Errorf("%s renders differently from %s\ngot:  %s\nwant: %s", c.undef, c.want, got, want)
		}
	}
	// null is not absent: the default does not apply.
	if render(`root = Stack([Tag("t", null, "md", null)])`) == render(`root = Stack([Tag("t", null, "md")])`) {
		t.Errorf("a null Tag variant renders like an absent one")
	}
}

// TestWithoutUndefinedKeepsTrees: a tree with no undefined value is passed on as it is, and
// cleaning one with undefined values leaves the original alone.
func TestWithoutUndefinedKeepsTrees(t *testing.T) {
	inner := &lang.Element{Type: "T", Props: lang.ObjectOf("a", 1.0, "l", []lang.Value{"x"})}
	root := &lang.Element{Type: "R", Props: lang.ObjectOf("c", []lang.Value{inner}, "o", lang.ObjectOf("k", "v"))}
	if withoutUndefined(root) != root {
		t.Errorf("a tree without undefined values was copied")
	}
	u := &lang.Element{Type: "T", Props: lang.ObjectOf("a", lang.Undefined, "l", []lang.Value{lang.Undefined}, "o", lang.ObjectOf("k", lang.Undefined))}
	root = &lang.Element{Type: "R", Props: lang.ObjectOf("c", []lang.Value{inner, u})}
	got := withoutUndefined(root)
	if got == root {
		t.Fatalf("a tree with undefined values was not cleaned")
	}
	if want := `{"type":"element","typeName":"R","props":{"c":[{"type":"element","typeName":"T","props":{"a":1,"l":["x"]},"partial":false},{"type":"element","typeName":"T","props":{"l":[null],"o":{"k":null}},"partial":false}]},"partial":false}`; lang.JSONString(got) != want {
		t.Errorf("cleaned tree %s\nwant %s", lang.JSONString(got), want)
	}
	c := got.Props.Value("c").([]lang.Value)
	if c[0] != inner || u.Props.Len() != 3 || !lang.IsUndefined(u.Props.Value("a")) {
		t.Errorf("cleaning copied a clean element or changed the original")
	}
}
