package render

import (
	"errors"
	"testing"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
)

// errTextHost fails every text leaf, as a JS exception or timeout in internal/textjs would.
type errTextHost struct{ *tblHost }

func (h errTextHost) Text(leaf string, props any, env *TextEnv) (string, error) {
	return "", errors.New("Markdown timed out after 5s")
}

// Text failures and renderer panics are reported in Result.Errors with the component type,
// statement id and path; the rest of the page still renders.
func TestRenderErrorsReported(t *testing.T) {
	p := newTblPage(t, "root = Stack([t, h])\nt = TextContent(\"hello\")\nh = CardHeader(\"ok\")\n")
	h := errTextHost{p.h}
	res := RenderRoot(p.lib, h, p.h.rt.Evaluate().Root)
	if len(res.Errors) == 0 {
		t.Fatal("no errors reported")
	}
	e := res.Errors[0]
	if e.Kind != "text-timeout" || e.Component != "TextContent" || e.StatementID != "t" || e.Path == "" {
		t.Fatalf("error: %+v", e)
	}

	p.lib.Register("CardHeader", func(c *Ctx, el *lang.Element) dom.Node { panic("bad header") })
	res = RenderRoot(p.lib, p.h, p.h.rt.Evaluate().Root)
	var found bool
	for _, e := range res.Errors {
		if e.Kind == "render-error" && e.Component == "CardHeader" && e.StatementID == "h" && e.Message == "bad header" {
			found = true
		}
	}
	if !found {
		t.Fatalf("panic not reported: %+v", res.Errors)
	}
}

// UI keys a render uses are reported as issued, owned by the component instance.
func TestUIKeysIssued(t *testing.T) {
	p := newTblPage(t, "root = Stack([tabs])\ntabs = Tabs([TabItem(\"a\", \"A\", [CardHeader(\"A\")])])\n")
	var owners int
	for k, owner := range p.res.UIKeys {
		if owner == "" || len(k) <= len(owner) || k[:len(owner)] != owner {
			t.Fatalf("key %q owner %q", k, owner)
		}
		owners++
	}
	if owners == 0 {
		t.Fatal("no UI keys issued by Tabs")
	}
}
