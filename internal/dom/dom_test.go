package dom

import "testing"

// Adjacent text children stay separate text nodes, as React makes them: the parser would join
// "-", "7" and "%" into one node, which Chromium shapes a fraction of a pixel differently.
func TestAdjacentTextSeparated(t *testing.T) {
	for _, c := range []struct {
		n    Node
		want string
	}{
		{E("div", Text("-"), Text("7"), Text("%")), "<div>-<!-- -->7<!-- -->%</div>"},
		{E("div", Text("a"), Text(""), Text("b")), "<div>a<!-- -->b</div>"},
		{E("div", Text("a"), Fragment{Text("b"), E("i")}, Text("c")), "<div>a<!-- -->b<i></i>c</div>"},
		{E("div", Text("a"), E("b", Text("x")), Text("c")), "<div>a<b>x</b>c</div>"},
		{Fragment{Text("a"), Text("b")}, "a<!-- -->b"},
		{E("textarea", Text("a"), Text("b")), "<textarea>ab</textarea>"},
	} {
		if got := Render(c.n); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}
}
