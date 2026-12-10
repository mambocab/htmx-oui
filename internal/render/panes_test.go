package render

import (
	"strings"
	"testing"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/libs"
)

func renderPanesFor(t *testing.T, src string, o Options) (Result, *tblHost) {
	t.Helper()
	spec, err := libs.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	h := &tblHost{rt: lang.NewRuntime(spec, nil), ui: map[string]string{}}
	h.rt.SetSource(src, false)
	return RenderRootOpts(NewLibrary("default", spec), h, h.rt.Evaluate().Root, o), h
}

const panesSrc = `root = Stack([tabs])
tabs = Tabs([TabItem("a", "A", [CardHeader("in a")]), TabItem("b", "B", [CardHeader("in b"), inner])])
inner = Tabs([TabItem("x", "X", [CardHeader("in x")]), TabItem("y", "Y", [CardHeader("in y")])])`

func TestPanesLive(t *testing.T) {
	res, h := renderPanesFor(t, panesSrc, Options{})
	main, _ := renderPanesFor(t, panesSrc, Options{})
	if res.HTML != main.HTML {
		t.Fatal("render not deterministic")
	}
	// Only the inactive top-level pane, without the inner Tabs' own panes (one level).
	if n := strings.Count(res.Panes, "<template "); n != 1 || !strings.Contains(res.Panes, "in b") || !strings.Contains(res.Panes, "in x") {
		t.Fatalf("live panes: %d templates\n%s", n, res.Panes)
	}
	// The inner Tabs' root is marked as a template's, not given a mount sequence.
	if strings.Count(res.Panes, "data-oui-inst") != strings.Count(res.Panes, `data-oui-inst="t"`) ||
		!strings.Contains(res.Panes, `data-oui-inst="t"`) || strings.Contains(res.HTML, "in b") {
		t.Fatalf("template carries mount identity or main tree changed:\n%s", res.Panes)
	}
	// Pane renders don't touch the session's UI state (a fresh mount each time).
	for k := range h.ui {
		if strings.Contains(k, ".1m") {
			t.Fatalf("pane wrote UI state %q", k)
		}
	}
}

func TestPanesStandalone(t *testing.T) {
	live, _ := renderPanesFor(t, panesSrc, Options{})
	res, _ := renderPanesFor(t, panesSrc, Options{Standalone: true})
	// Every pane, nested ones included: a, b, and the inner x, y.
	if n := strings.Count(res.Panes, "<template "); n != 4 {
		t.Fatalf("standalone panes: %d templates\n%s", n, res.Panes)
	}
	strip := func(s string) string {
		for _, a := range []string{"hx-", "data-oui"} {
			for {
				i := strings.Index(s, " "+a)
				if i < 0 {
					break
				}
				j := strings.Index(s[i+1:], `"`)
				k := strings.Index(s[i+1+j+1:], `"`)
				s = s[:i] + s[i+1+j+1+k+1:]
			}
		}
		return s
	}
	if strip(res.HTML) != strip(live.HTML) {
		t.Fatalf("standalone main tree differs from live beyond behavior attributes:\n%s\n%s", strip(res.HTML), strip(live.HTML))
	}
}

func TestPanesLiveLimit(t *testing.T) {
	big := strings.Repeat("x", LivePaneLimit+10)
	res, _ := renderPanesFor(t, `root = Tabs([TabItem("a", "A", [CardHeader("a")]), TabItem("b", "B", [CardHeader("`+big+`")])])`, Options{})
	if res.Panes != "" {
		t.Fatal("pane over the limit was sent")
	}
	if !strings.Contains(res.HTML, "data-oui-pane") {
		t.Fatal("pane element not marked")
	}
}

// A component that fails inside an unmounted pane is reported like one in the main tree, once.
func TestPanesReportErrors(t *testing.T) {
	inactive := `root = Tabs([TabItem("a", "A", [CardHeader("a")]), TabItem("b", "B", [TextContent("b")])])`
	active := `root = Tabs([TabItem("a", "A", [TextContent("a")]), TabItem("b", "B", [CardHeader("b")])])`
	for i, standalone := range []bool{false, true, true} {
		src := inactive
		if i == 2 {
			src = active // its template repeats the main tree's error
		}
		spec, err := libs.Get("default")
		if err != nil {
			t.Fatal(err)
		}
		lib := NewLibrary("default", spec)
		lib.Register("TextContent", func(*Ctx, *lang.Element) dom.Node { panic("boom") })
		h := &tblHost{rt: lang.NewRuntime(spec, nil), ui: map[string]string{}}
		h.rt.SetSource(src, false)
		res := RenderRootOpts(lib, h, h.rt.Evaluate().Root, Options{Standalone: standalone})
		if len(res.Errors) != 1 || res.Errors[0].Kind != "render-error" || res.Errors[0].Component != "TextContent" || res.Errors[0].Message != "boom" {
			t.Errorf("standalone=%v: errors %+v", standalone, res.Errors)
		}
	}
}

// mountHost numbers component instances like the session does (Mounter).
type mountHost struct {
	*tblHost
	seq  uint64
	inst map[string]uint64
}

func (h *mountHost) Mount(path, typ string) uint64 {
	k := path + "\x00" + typ
	if h.inst[k] == 0 {
		h.seq++
		h.inst[k] = h.seq
	}
	return h.inst[k]
}

// Components whose DOM the browser scripts attach to carry their instance even without
// handlers (Carousel, ImageBlock), so a file edit that puts another component in their place
// replaces their node; components around them, and plain ones, carry none.
func TestInstanceOnScriptHooks(t *testing.T) {
	spec, err := libs.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	h := &mountHost{tblHost: &tblHost{rt: lang.NewRuntime(spec, nil), ui: map[string]string{}}, inst: map[string]uint64{}}
	h.rt.SetSource(`root = Stack([car, img, TextContent("plain")])
car = Carousel([[CardHeader("one")], [CardHeader("two")]])
img = ImageBlock("https://example.com/a.png", "a")`, false)
	res := RenderRootOpts(NewLibrary("default", spec), h, h.rt.Evaluate().Root, Options{})
	insts := 0
	for _, part := range strings.Split(res.HTML, "<")[1:] {
		tag := part[:strings.IndexAny(part, " >")]
		has := strings.Contains(strings.SplitN(part, ">", 2)[0], "data-oui-inst=")
		if has {
			insts++
		}
		switch {
		case strings.Contains(part, `data-oui-carousel=""`), strings.Contains(part, `data-oui-image-block=""`):
			if !has {
				t.Errorf("%s root without an instance: <%.80s", tag, part)
			}
		case strings.Contains(part, "openui-stack"), strings.Contains(part, "openui-markdown"):
			if has {
				t.Errorf("plain component with an instance: <%.80s", part)
			}
		}
	}
	if insts != 2 {
		t.Errorf("%d instances, want 2:\n%s", insts, res.HTML)
	}
}
