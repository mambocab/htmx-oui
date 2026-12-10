package dom

import "testing"

// Each value either reaches the style attribute as one declaration the browser reads the way it
// reads style.setProperty(prop, value), or is dropped because no property takes it.
func TestCssValues(t *testing.T) {
	cases := []struct {
		prop, value string
		want        string // the element's HTML; "" style means the declaration was dropped
	}{
		{"gap", "10px", `<div style="gap:10px"></div>`},
		{"gap", "  10px\t", `<div style="gap:10px"></div>`},
		{"gap", "", `<div></div>`},
		{"gap", "   ", `<div></div>`},
		// Ends the declaration and adds others (SnippetCardBlock's gap reached this).
		{"--openui-small-card-gap", "10px; position: fixed; inset: 0; background: red; z-index: 99", `<div></div>`},
		{"gap", "red;} body{display:none} .x{", `<div></div>`},
		{"color", "red !important", `<div></div>`},
		{"color", "red)", `<div></div>`},
		{"color", "red]", `<div></div>`},
		{"color", "red}", `<div></div>`},
		{"color", "rgb(1 2 3]", `<div></div>`},
		// Inside a block, ";" and "!" are part of the value; the browser judges it.
		{"--x", "calc(1px;2px)", `<div style="--x:calc(1px;2px)"></div>`},
		{"--x", "[a!b]", `<div style="--x:[a!b]"></div>`},
		// Closed at the end of input, as the tokenizer does.
		{"width", "calc(100% - 2px", `<div style="width:calc(100% - 2px)"></div>`},
		{"font-family", `"Inter`, `<div style="font-family:&#34;Inter&#34;"></div>`},
		{"font-family", `"a;b", serif`, `<div style="font-family:&#34;a;b&#34;, serif"></div>`},
		{"font-family", "\"a\nb\"", `<div></div>`}, // bad string
		{"color", "red /* ; position: fixed", `<div style="color:red "></div>`},
		{"color", "red /* x */", `<div style="color:red /* x */"></div>`},
		// url(): unquoted, a quote or "(" makes it a bad url (ImageBlock's src reached this).
		{"--bg-image", "url(https://x.test/a.png)", `<div style="--bg-image:url(https://x.test/a.png)"></div>`},
		{"--bg-image", "url(javascript:alert(1))", `<div></div>`},
		{"--bg-image", "url(data:text/html,<script>alert(1)</script>)", `<div></div>`},
		{"--bg-image", "url(a b)", `<div></div>`},
		{"--bg-image", "url(a.png", `<div style="--bg-image:url(a.png"></div>`}, // custom: kept as written
		{"--bg-image", "url(a;b)", `<div style="--bg-image:url(a;b)"></div>`},
		{"--bg-image", `url("a;b)")`, `<div style="--bg-image:url(&#34;a;b)&#34;)"></div>`},
		{"--bg-image", `url("a`, `<div style="--bg-image:url(&#34;a"></div>`},
		{"--bg-image", "curl(a;b)", `<div style="--bg-image:curl(a;b)"></div>`},
		// Escapes: "\;" is an escaped character, not a delimiter.
		{"--x", `a\;b`, `<div style="--x:a\;b"></div>`},
		{"--x", `a\`, `<div style="--x:a\` + replacement + `"></div>`},
		{"--x", "a\\\nb", "<div style=\"--x:a\\\nb\"></div>"},
		// Custom properties keep their spaces; React trims other values.
		{"--x", " a ", `<div style="--x: a "></div>`},
		{"color", " red ", `<div style="color:red"></div>`},
	}
	for _, c := range cases {
		got := Render(E("div").Css(c.prop, c.value))
		if got != c.want {
			t.Errorf("Css(%q, %q) = %s, want %s", c.prop, c.value, got, c.want)
		}
	}
}

// A custom property value left open is written last, so the end of the attribute closes it;
// a second one is closed where it stands.
func TestCssOpenCustomLast(t *testing.T) {
	got := Render(E("div").Css("--a", `"x`, "--b", "f(y", "color", "red"))
	if want := `<div style="--a:&#34;x&#34;;color:red;--b:f(y"></div>`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// A dropped value leaves the other declarations.
func TestCssKeepsOthers(t *testing.T) {
	got := Render(E("div").Css("gap", "1px; color: red", "color", "blue"))
	if want := `<div style="color:blue"></div>`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
