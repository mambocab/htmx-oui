package render

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/libs"
)

// tblHost is a minimal render.Host over a lang.Runtime for driving table handlers in tests.
// Host is embedded so methods added to the interface later don't break the test (they panic
// if a table ever calls them).
type tblHost struct {
	Host
	rt     *lang.Runtime
	ui     map[string]string
	events []lang.Event
}

func (h *tblHost) Streaming() bool    { return false }
func (h *tblHost) QueryLoading() bool { return false }
func (h *tblHost) GetFieldValue(form, name string) lang.Value {
	v, _ := h.rt.FieldValue(form, name)
	return v
}
func (h *tblHost) SetFieldValue(form, ct, name string, v lang.Value, save bool) {
	h.rt.SetFieldValue(form, ct, name, v)
}
func (h *tblHost) StateFieldValue(form, name string, v lang.Value) lang.Value {
	return h.rt.ResolveField(form, name, v).Value
}
func (h *tblHost) SetStateField(form, name string, prop, v lang.Value, ct string) {
	h.rt.SetField(form, ct, h.rt.ResolveField(form, name, prop), v)
}
func (h *tblHost) RegisterValidation(form, name string, rules lang.Value)               {}
func (h *tblHost) RegisterValidationFunc(string, string, lang.Value, func() lang.Value) {}
func (h *tblHost) ValidateField(form, name string, value lang.Value, rules lang.Value) bool {
	return true
}
func (h *tblHost) ValidateForm(form string) bool                             { return true }
func (h *tblHost) ClearFieldError(form, name string)                         {}
func (h *tblHost) FieldError(form, name string) string                       { return "" }
func (h *tblHost) Text(leaf string, props any, env *TextEnv) (string, error) { return "", nil }
func (h *tblHost) UIState(k string) (string, bool)                           { v, ok := h.ui[k]; return v, ok }
func (h *tblHost) SetUIState(k, v string)                                    { h.ui[k] = v }
func (h *tblHost) TriggerAction(msg, form string, plan *lang.ActionPlan) {
	var a lang.Value
	if plan != nil {
		a = plan
	}
	ev, _ := h.rt.Dispatch(context.Background(), a, lang.DispatchOptions{Label: msg, FormName: form})
	h.events = append(h.events, ev...)
}

type tblPage struct {
	t    *testing.T
	h    *tblHost
	lib  *Library
	res  Result
	html string
}

func newTblPage(t *testing.T, src string) *tblPage {
	spec, err := libs.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	lib := NewLibrary("default", spec)
	h := &tblHost{rt: lang.NewRuntime(spec, nil), ui: map[string]string{}}
	h.rt.SetSource(src, false)
	p := &tblPage{t: t, h: h, lib: lib}
	p.render()
	return p
}

func (p *tblPage) render() {
	p.res = RenderRoot(p.lib, p.h, p.h.rt.Evaluate().Root)
	p.html = p.res.HTML
}

var tblHandlerRe = regexp.MustCompile(`hx-vals="\{&#34;h&#34;:&#34;([^&]+)&#34;\}"`)

// fire runs the handler of the n-th element with handler id containing idPart.
func (p *tblPage) fire(idPart, kind string, data map[string]string) {
	for _, m := range tblHandlerRe.FindAllStringSubmatch(p.html, -1) {
		if strings.Contains(m[1], idPart) {
			if h := p.res.Registry.Lookup(m[1], kind); h != nil {
				h(Event{Kind: kind, Data: data})
				p.render()
				return
			}
		}
	}
	p.t.Fatalf("no handler %s/%s in %s", idPart, kind, p.html)
}

func (p *tblPage) cell(op, row, col string, kv ...string) {
	d := map[string]string{"op": op, "row": row, "col": col}
	for i := 0; i+1 < len(kv); i += 2 {
		d[kv[i]] = kv[i+1]
	}
	p.fire("#et", "cell", d)
}

func TestEditableTableFlow(t *testing.T) {
	p := newTblPage(t, `root = EditableTable("people", [{type: "text", key: "name", header: "Name"}, {type: "number", key: "age", header: "Age"}], [{id: "1", values: ["Ann", 31]}, {id: "2", values: ["Bob", 4]}])`)
	p.cell("click", "0", "name")
	if !strings.Contains(p.html, "outline-top-selected") {
		t.Fatal("not selected")
	}
	p.cell("click", "0", "name")
	if !strings.Contains(p.html, `<input type="text" value="Ann"`) {
		t.Fatal("not editing: " + p.html)
	}
	p.cell("key", "0", "name", "key", "Enter", "value", "Zed", "edit", "1")
	if !strings.Contains(p.html, ">Zed</span>") || !strings.Contains(p.html, "1<!-- --> changes made") {
		t.Fatal("enter did not save: " + p.html)
	}
	p.cell("key", "1", "name", "key", "x", "value", "")
	if !strings.Contains(p.html, `value="x"`) {
		t.Fatal("char did not start edit")
	}
	p.cell("key", "1", "name", "key", "Tab", "value", "xy", "edit", "1")
	if !strings.Contains(p.html, "2<!-- --> changes made") {
		t.Fatal("tab did not save")
	}
	p.cell("key", "1", "age", "key", "q", "value", "")
	p.cell("key", "1", "age", "key", "Enter", "value", "", "edit", "1")
	if !strings.Contains(p.html, `display-number">0</span>`) {
		t.Fatal("number parse: " + p.html)
	}
	p.fire("#et-save", "click", nil)
	if len(p.h.events) != 1 || strings.Contains(p.html, "changes made") {
		t.Fatalf("save: %v", p.h.events)
	}
	got := lang.JSONString(p.h.events[0].FormState)
	want := `{"people":{"people":{"value":[{"id":"1","values":["Zed",31]},{"id":"2","values":["xy",0]}],"componentType":"EditableTable"}}}`
	if got != want {
		t.Fatalf("formState\n got %s\nwant %s", got, want)
	}
}

func TestEditableTableReset(t *testing.T) {
	p := newTblPage(t, `root = EditableTable("t", [{type: "text", key: "a", header: "A"}], [{id: "1", values: ["x"]}])`)
	p.cell("click", "0", "a")
	p.cell("key", "0", "a", "key", "F2", "value", "")
	p.cell("blur", "0", "a", "value", "changed")
	if !strings.Contains(p.html, ">changed</span>") {
		t.Fatal("blur did not save")
	}
	p.fire("#et-reset", "click", nil)
	if !strings.Contains(p.html, ">x</span>") || strings.Contains(p.html, "changes made") {
		t.Fatal("reset failed: " + p.html)
	}
}

// Keys typed before the input is on screen go to the selected cell like upstream's focus does.
func TestEditableTableFastTyping(t *testing.T) {
	p := newTblPage(t, `root = EditableTable("t", [{type: "text", key: "a", header: "A"}], [{id: "1", values: ["x"]}, {id: "2", values: ["y"]}])`)
	p.cell("click", "0", "a")
	p.cell("key", "0", "a", "key", "ArrowDown", "sel", "1", "stale", "1")
	p.cell("key", "0", "a", "key", "q", "sel", "1", "stale", "1") // stale: row 1 is selected now
	p.cell("key", "0", "a", "key", "r", "sel", "1", "stale", "1")
	p.cell("key", "0", "a", "key", "s", "sel", "1", "stale", "1")
	if !strings.Contains(p.html, `<tr><td style="width:120px"><div class="openui-editable-table-cell-base" tabindex="0" data-oui-row="1"`) && !strings.Contains(p.html, `value="rs"`) {
		t.Fatal("fast typing: " + p.html)
	}
	p.cell("key", "0", "a", "key", "Enter", "sel", "1", "stale", "1")
	if !strings.Contains(p.html, ">rs</span>") {
		t.Fatal("fast enter: " + p.html)
	}
}

func TestEtParseFloat(t *testing.T) {
	for in, want := range map[string]float64{"12abc": 12, " -1.5e2x": -150, ".5": 0.5, "Infinity": 0} {
		got := etParseFloat(in)
		if in == "Infinity" {
			if got <= 1e308 {
				t.Errorf("Infinity: %v", got)
			}
			continue
		}
		if got != want {
			t.Errorf("%q: %v want %v", in, got, want)
		}
	}
}
