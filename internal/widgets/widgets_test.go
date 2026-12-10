package widgets

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/libs"
	"github.com/mambocab/htmx-oui/internal/textjs"
)

const exampleDir = "../../examples/widgets"

func TestLoadExample(t *testing.T) {
	s, err := Load(exampleDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range s.Widgets() {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "ChartJS,Sparkline,ZoomScatter" {
		t.Fatalf("widgets: %v", names)
	}
	want := []string{RuntimeScript, "/vendor/chart.umd.min.js", "/vendor/d3.min.js", "/widgets/ChartJS.js", "/widgets/Sparkline.js", "/widgets/ZoomScatter.js"}
	if got := s.Scripts(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("scripts: %v, want %v", got, want)
	}
	if _, ok := s.File("widgets/ChartJS.js"); !ok {
		t.Fatal("widget script not read at load")
	}
	for _, lib := range []string{"chart.umd.min.js", "d3.min.js"} {
		if _, ok := s.File("vendor/" + lib); ok {
			t.Fatalf("bundled %s should be served from the embedded assets, not copied", lib)
		}
	}
	c := s.Widgets()[0]
	if !c.Bindable["selected"] || !c.Actions["onSelect"] || c.Actions["selected"] {
		t.Fatalf("bindable %v actions %v", c.Bindable, c.Actions)
	}
	if c.Props.Has("bindable") || strings.Contains(lang.JSONString(c.Props), `"bindable"`) {
		t.Fatal("bindable markers must not reach the LibrarySpec")
	}

	// Both libraries know the widgets: the example page checks clean, and so does a chat
	// page with the widgets inside Card's children (a content-slot union in chat).
	src, _ := os.ReadFile("../../examples/dashboard/dashboard.oui")
	for lib, prog := range map[string]string{
		"default": string(src),
		"chat":    "root = Card([CardHeader(\"x\"), Sparkline([1, 2, 3]), Tabs([TabItem(\"a\", \"A\", [ChartJS(\"pie\", {datasets: [{data: [1, 2]}]})])])])",
	} {
		l, err := s.Library(lib)
		if err != nil {
			t.Fatal(err)
		}
		if !l.IsBindable("ChartJS", "selected") {
			t.Fatalf("%s: ChartJS.selected is not bindable", lib)
		}
		p := lang.Parse(prog, l)
		if errs := p.Errors(); len(errs) > 0 {
			t.Fatalf("%s: %v", lib, errs)
		}
	}

	// Without the set, the same page reports unknown components (and the base libraries are
	// untouched).
	base, _ := libs.Get("default")
	errs := lang.Parse(string(src), base).Errors()
	if len(errs) == 0 || errs[0].Code != "unknown-component" {
		t.Fatalf("base library: %v", errs)
	}
	// An unknown component lists the widgets among the available ones.
	l, _ := s.Library("default")
	errs = lang.Parse(`root = Stack([Nope(1)])`, l).Errors()
	if len(errs) == 0 || errs[0].Code != "unknown-component" || !strings.Contains(errs[0].Message, "ChartJS") {
		t.Fatalf("unknown component: %v", errs)
	}
}

func TestNilAndEmptySetAreUpstream(t *testing.T) {
	var s *Set
	if s.Scripts() != nil || !s.Empty() {
		t.Fatal("nil set")
	}
	if none, err := Load(); none != nil || err != nil {
		t.Fatalf("no dirs: %v %v", none, err)
	}
	empty, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, set := range []*Set{nil, empty} {
		for _, n := range libs.Names {
			want, _ := libs.Prompt(n)
			got, err := set.Prompt(n, nil)
			if err != nil || got != want {
				t.Fatalf("%s: prompt differs from upstream's (%v)", n, err)
			}
			base, _ := libs.Get(n)
			if l, _ := set.Library(n); l != base {
				t.Fatalf("%s: library is not upstream's", n)
			}
		}
	}
	b, _ := libs.Spec("default")
	if out, _ := Extend(b, nil); string(out) != string(b) {
		t.Fatal("Extend with no widgets changed the spec")
	}
}

// TestPrompt: the prompt is lang-core's own generator run on the extended spec. Removing the
// widgets' additions gives upstream's prompt byte for byte, which also shows the spec
// round-trips through Extend losslessly.
func TestPrompt(t *testing.T) {
	s, err := Load(exampleDir)
	if err != nil {
		t.Fatal(err)
	}
	eng := textjs.New(textjs.Options{NoPrime: true})
	for _, n := range libs.Names {
		got, err := s.Prompt(n, eng)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"\nChartJS(type: \"bar\" | \"line\" | \"pie\" | \"doughnut\" | \"radar\" | \"polarArea\" | \"scatter\" | \"bubble\", data: {labels?: (string | number)[], datasets: {label?: string, data: any[]}[]}, options?: Record<string, any>, height?: number, selected?: $binding<string>, onSelect?: ActionExpression) — A Chart.js chart.",
			"\nSparkline(values: number[], label?: string, color?: string, selected?: $binding<number>, onSelect?: ActionExpression) — Small inline",
			"\n### Widgets\n",
			"\n- ChartJS takes Chart.js config objects",
			"\nZoomScatter(points: {x: number, y: number, label?: string, group?: string}[], xLabel?: string, yLabel?: string, height?: number, selected?: $binding<string>, onSelect?: ActionExpression) — Scatter plot drawn with the bundled d3",
			"\n- ZoomScatter suits many points",
			" | ChartJS | Sparkline | ZoomScatter)[]",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%s prompt lacks %q", n, want)
			}
		}
		stripped := strings.ReplaceAll(got, " | ChartJS | Sparkline | ZoomScatter", "")
		stripped = regexp.MustCompile(`\n\n### Widgets\n(?:[^\n]+\n){6}`).ReplaceAllString(stripped, "\n")
		want, _ := libs.Prompt(n)
		if stripped != want {
			t.Errorf("%s: prompt minus the widgets differs from upstream's", n)
		}
	}
	// The example names one slot, Card. The other content unions (TabItem, AccordionItem,
	// Carousel, SectionItem) don't get the widget.
	spec, _ := s.Spec("chat")
	if c := strings.Count(string(spec), `{"$ref":"#/$defs/ChartJS"}`); c != 2 { // Card.children + schema.properties
		t.Errorf("chat spec: ChartJS referenced %d times, want 2", c)
	}
}

// writeDir makes a widgets dir from name -> content.
func writeDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadErrors(t *testing.T) {
	const js = `OUI.widget("X", {mount() {}})`
	ok := `{"description": "d", "props": {"type": "object", "properties": {"v": {"type": "number"}}, "required": ["v"]}}`
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"missing js", map[string]string{"widgets/Gauge.json": ok}, "missing widget script widgets/Gauge.js"},
		{"orphan js", map[string]string{"widgets/Gauge.js": js}, "no Gauge.json declares this widget"},
		{"bad json", map[string]string{"widgets/Gauge.json": `{"description": `, "widgets/Gauge.js": js}, "Gauge.json"},
		{"not object schema", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "array"}}`, "widgets/Gauge.js": js}, `type must be "object"`},
		{"required not a prop", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object", "properties": {}, "required": ["v"]}}`, "widgets/Gauge.js": js}, `required names "v"`},
		{"prop schema not object", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object", "properties": {"v": "number"}}}`, "widgets/Gauge.js": js}, `property "v": schema must be an object`},
		{"no description", map[string]string{"widgets/Gauge.json": `{"props": {"type": "object", "properties": {}}}`, "widgets/Gauge.js": js}, "description is required"},
		{"no props", map[string]string{"widgets/Gauge.json": `{"description": "d"}`, "widgets/Gauge.js": js}, "props is required"},
		{"unknown key", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object"}, "component": 1}`, "widgets/Gauge.js": js}, `unknown key "component"`},
		{"unknown component ref", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object", "properties": {"c": {"$ref": "#/$defs/Nope"}}}}`, "widgets/Gauge.js": js}, `$ref "#/$defs/Nope" names no type`},
		{"clash with upstream", map[string]string{"widgets/Card.json": ok, "widgets/Card.js": js}, `"Card" is already a component`},
		{"lower-case name", map[string]string{"widgets/gauge.json": ok, "widgets/gauge.js": js}, "must start with an upper-case letter"},
		{"reserved name", map[string]string{"widgets/Action.json": ok, "widgets/Action.js": js}, "reserved"},
		{"bindable action", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object", "properties": {"a": {"$ref": "#/$defs/ActionExpression", "bindable": true}}}}`, "widgets/Gauge.js": js}, "can't be bindable"},
		{"slot without parent", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object"}, "slots": ["Nope"]}`, "widgets/Gauge.js": js}, `"Nope" is not a component`},
		{"slot without union", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object"}, "slots": ["Button"]}`, "widgets/Gauge.js": js}, `"Button" has no content slot`},
		{"empty slots", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object"}, "slots": []}`, "widgets/Gauge.js": js}, "slots is empty. Omit it to only list the widget"},
		{"notes without group", map[string]string{"widgets/Gauge.json": `{"description": "d", "props": {"type": "object"}, "notes": ["- n"]}`, "widgets/Gauge.js": js}, "notes need a group"},
		{"vendor.json missing script", map[string]string{"vendor.json": `{"scripts": ["nope.js"]}`}, `"nope.js": not bundled and not in`},
		{"vendor.json path escape", map[string]string{"vendor.json": `{"scripts": ["../x.js"]}`}, "may not start with a dot"},
		{"vendor.json core script", map[string]string{"vendor.json": `{"scripts": ["htmx.min.js"]}`}, "part of every page already"},
		{"vendor.json unknown key", map[string]string{"vendor.json": `{"script": []}`}, `unknown key "script"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeDir(t, tc.files))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

func TestSlotsAndGroups(t *testing.T) {
	js := `OUI.widget("G", {mount() {}})`
	dir := writeDir(t, map[string]string{
		"vendor.json":        `{"scripts": ["lib/tiny.js", "chart.umd.min.js"], "always": true}`,
		"vendor/lib/tiny.js": `window.Tiny = 1`,
		"widgets/Gauge.json": `{"description": "A gauge", "group": "Charts (1D)", "notes": ["- gauge note"], "slots": ["Modal"],
			"props": {"type": "object", "properties": {"value": {"type": "number"}, "max": {"type": "number", "default": 100}}, "required": ["value", "max"]}}`,
		"widgets/Gauge.js": js,
	})
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Always || strings.Join(s.Libraries, " ") != "/vendor/lib/tiny.js /vendor/chart.umd.min.js" {
		t.Fatalf("vendor.json: %v %v", s.Always, s.Libraries)
	}
	spec, _ := s.Spec("default")
	l, err := lang.LoadLibrarySpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := l.Component("Gauge")
	if sig.Signature != "Gauge(value: number, max?: number)" {
		t.Fatalf("signature %q", sig.Signature)
	}
	modal, _ := l.Component("Modal")
	card, _ := l.Component("Card")
	if !strings.Contains(modal.Signature, "| Gauge)[]") || strings.Contains(card.Signature, "Gauge") {
		t.Fatalf("slots: Modal %q, Card %q", modal.Signature, card.Signature)
	}
	// Modal is only in the default library; chat loads without the slot.
	if _, err := s.Spec("chat"); err != nil {
		t.Fatal(err)
	}
	p, err := s.Prompt("default", textjs.New(textjs.Options{NoPrime: true}))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?s)### Charts \(1D\)\n.*\nGauge\(value: number, max\?: number\) — A gauge\n(?:[^\n]*\n)*?- gauge note\n`).MatchString(p) {
		t.Fatal("Gauge is not listed in the Charts (1D) group with its note")
	}
}

func TestPromptWithTools(t *testing.T) {
	var s *Set
	p, err := s.PromptWithTools("default", nil, []string{"list_builds"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p, "## Query — Live Data Fetching") || !strings.Contains(p, "## Available Tools") || !strings.Contains(p, "\n- list_builds\n") {
		t.Fatalf("prompt lacks the tool sections")
	}
	plain, err := s.PromptWithTools("default", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "## Available Tools") {
		t.Fatalf("prompt without tools lists tools")
	}
}

// PromptWithOptions with no options is upstream's prompt; each option turns on its sections.
func TestPromptWithOptions(t *testing.T) {
	var s *Set
	want, _ := libs.Prompt("default")
	if got, err := s.PromptWithOptions("default", nil, nil); err != nil || got != want {
		t.Fatalf("no options: differs from upstream (%v)", err)
	}
	got, err := s.PromptWithOptions("default", nil, map[string]any{"bindings": true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Declare mutable state with `$varName = defaultValue`") || !strings.Contains(got, "@Set(") || strings.Contains(got, "## Query") {
		t.Fatal("bindings: wrong sections")
	}
	got, err = s.PromptWithOptions("default", nil, map[string]any{"toolCalls": true, "editMode": true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "## Query — Live Data Fetching") || !strings.Contains(got, "## Edit Mode") {
		t.Fatal("toolCalls, editMode: sections missing")
	}
}

// Without slots a widget is listed and joins no content slot, as an entry of
// library.extend's components.add without slots upstream: no existing signature changes.
func TestNoSlotsOnlyLists(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"widgets/Gauge.json": `{"description": "A gauge", "props": {"type": "object", "properties": {"value": {"type": "number"}}, "required": ["value"]}}`,
		"widgets/Gauge.js":   `OUI.widget("Gauge", {mount() {}})`,
	})
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range libs.Names {
		l, err := s.Library(n)
		if err != nil {
			t.Fatal(err)
		}
		base, _ := libs.Get(n)
		if g, ok := l.Component("Gauge"); !ok || g.Signature != "Gauge(value: number)" {
			t.Fatalf("%s: Gauge is not listed: %+v", n, g)
		}
		spec, _ := s.Spec(n)
		if c := strings.Count(string(spec), `{"$ref":"#/$defs/Gauge"}`); c != 1 { // schema.properties
			t.Errorf("%s spec: Gauge referenced %d times, want 1", n, c)
		}
		card, _ := l.Component("Card")
		baseCard, _ := base.Component("Card")
		if card.Signature != baseCard.Signature {
			t.Errorf("%s: Card's signature changed: %s", n, card.Signature)
		}
		// It still parses and validates anywhere: upstream's validator doesn't check which
		// components a content slot lists.
		if errs := lang.Parse("root = Card([Gauge(1)])", l).Errors(); len(errs) != 0 {
			t.Errorf("%s: %v", n, errs)
		}
	}
}

// Stamp changes when a file Load reads is edited, added or removed, and only then.
func TestStamp(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"vendor.json":        `{"scripts": ["lib/tiny.js"]}`,
		"vendor/lib/tiny.js": `window.Tiny = 1`,
		"notes.txt":          "not read",
		"widgets/Gauge.json": `{"description": "d", "props": {"type": "object"}}`,
		"widgets/Gauge.js":   `OUI.widget("Gauge", {mount() {}})`,
	})
	s0 := Stamp(dir)
	for _, f := range []string{"vendor.json", "vendor/lib/tiny.js", "widgets/Gauge.json", "widgets/Gauge.js"} {
		if !strings.Contains(s0, filepath.Join(dir, filepath.FromSlash(f))) {
			t.Errorf("stamp lacks %s", f)
		}
	}
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("still not read, but longer"), 0o644)
	if Stamp(dir) != s0 {
		t.Error("a file Load doesn't read changed the stamp")
	}
	os.WriteFile(filepath.Join(dir, "vendor", "lib", "tiny.js"), []byte(`window.Tiny = 22`), 0o644)
	s1 := Stamp(dir)
	if s1 == s0 {
		t.Error("editing a listed library kept the stamp")
	}
	os.WriteFile(filepath.Join(dir, "widgets", "Dial.json"), []byte(`{}`), 0o644)
	if Stamp(dir) == s1 {
		t.Error("adding a widget file kept the stamp")
	}
}

// Several dirs: the widgets of all of them join the libraries; libraries load in the order of
// the dirs, then of each vendor.json, and a library two dirs list loads once; two dirs
// declaring the same widget is an error that names both files.
func TestSeveralDirs(t *testing.T) {
	gauge := `{"description": "A gauge", "props": {"type": "object", "properties": {"value": {"type": "number"}}}}`
	a := writeDir(t, map[string]string{
		"vendor.json":        `{"scripts": ["shared.js", "a.js"]}`,
		"vendor/shared.js":   `window.Shared = "a"`,
		"vendor/a.js":        `window.A = 1`,
		"widgets/Gauge.json": gauge,
		"widgets/Gauge.js":   `OUI.widget("Gauge", {mount() {}})`,
	})
	b := writeDir(t, map[string]string{
		"vendor.json":       `{"scripts": ["b.js", "shared.js", "chart.umd.min.js"], "always": true}`,
		"vendor/b.js":       `window.B = 1`,
		"vendor/shared.js":  `window.Shared = "b"`,
		"widgets/Dial.json": gauge,
		"widgets/Dial.js":   `OUI.widget("Dial", {mount() {}})`,
	})
	s, err := Load(a, b)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{RuntimeScript, "/vendor/shared.js", "/vendor/a.js", "/vendor/b.js", "/vendor/chart.umd.min.js", "/widgets/Dial.js", "/widgets/Gauge.js"}
	if got := s.Scripts(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("scripts: %v, want %v", got, want)
	}
	if js, _ := s.File("vendor/shared.js"); string(js) != `window.Shared = "a"` {
		t.Fatalf("shared.js comes from the first dir that lists it, got %q", js)
	}
	if !s.Always {
		t.Fatal(`"always" in one dir's vendor.json applies to the set`)
	}
	l, err := s.Library("default")
	if err != nil {
		t.Fatal(err)
	}
	if errs := lang.Parse("root = Stack([Gauge(1), Dial(2)])", l).Errors(); len(errs) != 0 {
		t.Fatalf("widgets of both dirs: %v", errs)
	}
	if st := Stamp(a, b); !strings.Contains(st, filepath.Join(a, "widgets", "Gauge.js")) || !strings.Contains(st, filepath.Join(b, "vendor", "b.js")) {
		t.Fatalf("stamp lacks a dir's files:\n%s", st)
	}

	c := writeDir(t, map[string]string{"widgets/Gauge.json": gauge, "widgets/Gauge.js": `OUI.widget("Gauge", {mount() {}})`})
	_, err = Load(a, c)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(a, "widgets", "Gauge.json")) || !strings.Contains(err.Error(), filepath.Join(c, "widgets", "Gauge.json")) {
		t.Fatalf("two dirs declaring Gauge: got %v, want an error naming both files", err)
	}
}

// A library vendor.json names is looked for in the dir's vendor/ folder, not next to it.
func TestLibraryInVendorFolder(t *testing.T) {
	dir := writeDir(t, map[string]string{"vendor.json": `{"scripts": ["tiny.js"]}`, "tiny.js": `window.Tiny = 1`})
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "vendor")) {
		t.Fatalf("got %v, want an error saying tiny.js is not in %s", err, filepath.Join(dir, "vendor"))
	}
}
