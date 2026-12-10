package lang

import (
	"context"
	"errors"
	"math"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFormatNumber(t *testing.T) {
	a, b := 0.1, 0.2 // variables: Go folds constant 0.1+0.2 exactly
	cases := []struct {
		in   float64
		want string
	}{
		{a + b, "0.30000000000000004"},
		{1e21, "1e+21"},
		{1e20, "100000000000000000000"},
		{123456789012345680000, "123456789012345680000"},
		{math.Copysign(0, -1), "0"},
		{0, "0"},
		{1e-7, "1e-7"},
		{1e-6, "0.000001"},
		{1.5e-10, "1.5e-10"},
		{-2.5, "-2.5"},
		{100, "100"},
		{1 / 3.0, "0.3333333333333333"},
		{5e-324, "5e-324"},
		{math.MaxFloat64, "1.7976931348623157e+308"},
		{math.Inf(1), "Infinity"},
		{math.Inf(-1), "-Infinity"},
		{math.NaN(), "NaN"},
		{123e-20, "1.23e-18"},
	}
	for _, c := range cases {
		if got := FormatNumber(c.in); got != c.want {
			t.Errorf("FormatNumber(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStringToNumber(t *testing.T) {
	nan := math.NaN()
	cases := []struct {
		in   string
		want float64
	}{
		{"", 0},
		{"   ", 0},
		{" \t\n42 ", 42},
		{"\ufeff7", 7},
		{"0x1F", 31},
		{"0X1f", 31},
		{"0o17", 15},
		{"0b101", 5},
		{"-0x10", nan},
		{"0x", nan},
		{"Infinity", math.Inf(1)},
		{"-Infinity", math.Inf(-1)},
		{"+Infinity", math.Inf(1)},
		{"infinity", nan},
		{"1e3", 1000},
		{".5", 0.5},
		{"5.", 5},
		{"+.5e1", 5},
		{"1_000", nan},
		{"12abc", nan},
		{"1e400", math.Inf(1)},
		{"-0", math.Copysign(0, -1)},
		{"NaN", nan},
		{"1.2.3", nan},
	}
	for _, c := range cases {
		got := StringToNumber(c.in)
		if math.IsNaN(c.want) {
			if !math.IsNaN(got) {
				t.Errorf("StringToNumber(%q) = %v, want NaN", c.in, got)
			}
			continue
		}
		if got != c.want || math.Signbit(got) != math.Signbit(c.want) {
			t.Errorf("StringToNumber(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestToNumberValues(t *testing.T) {
	cases := []struct {
		in   Value
		want float64
	}{
		{nil, 0},
		{true, 1},
		{false, 0},
		{"3", 3},
		{"12abc", 0}, // the language maps NaN to 0 (section 3.1)
		{"0x10", 16},
		{[]Value{"5"}, 0},
		{NewObject(), 0},
	}
	for _, c := range cases {
		got := toNumber(c.in)
		if math.IsNaN(c.want) != math.IsNaN(got) || (!math.IsNaN(got) && got != c.want) {
			t.Errorf("toNumber(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestLooselyEqualAndToString(t *testing.T) {
	eq := []struct {
		a, b Value
		want bool
	}{
		{nil, nil, true},
		{0.0, "", true},
		{"1", 1.0, true},
		{true, 1.0, true},
		{true, "1", true},
		{nil, 0.0, false},
		{nil, false, false},
		{math.NaN(), math.NaN(), false},
		{[]Value{1.0, 2.0}, "1,2", true},
		{"a", "a", true},
	}
	for _, c := range eq {
		if got := LooselyEqual(c.a, c.b); got != c.want {
			t.Errorf("LooselyEqual(%v, %v) = %v", c.a, c.b, got)
		}
	}
	str := []struct {
		in   Value
		want string
	}{
		{nil, "null"},
		{[]Value{1.0, nil, "x", []Value{2.0, 3.0}}, "1,,x,2,3"},
		{NewObject(), "[object Object]"},
		{0.5, "0.5"},
	}
	for _, c := range str {
		if got := ToString(c.in); got != c.want {
			t.Errorf("ToString(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCollate(t *testing.T) {
	in := []Value{"Z", "é", "b", "a", "B", "10a", "9a", " x", "_y", "Ébc", "ebc", "e"}
	got := builtinSort(in, nil, nil).([]Value)
	want := []string{" x", "_y", "10a", "9a", "a", "b", "B", "e", "é", "ebc", "Ébc", "Z"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sort = %v, want %v", got, want)
		}
	}
}

func TestObjectKeyOrder(t *testing.T) {
	v, err := ParseJSON([]byte(`{"b":1,"2":2,"a":3,"1":4}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := JSONString(v); got != `{"1":4,"2":2,"b":1,"a":3}` {
		t.Errorf("got %s", got)
	}
}

func loadAssetLibrary(t *testing.T, name string) *Library {
	t.Helper()
	data, err := os.ReadFile("../../assets/upstream/" + name)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := LoadLibrarySpec(data)
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func TestLoadDefaultLibrary(t *testing.T) {
	lib := loadAssetLibrary(t, "library-default.json")
	if lib.Root != "Stack" {
		t.Errorf("root = %q", lib.Root)
	}
	if !lib.IsBindable("Select", "value") || !lib.IsBindable("Modal", "open") || lib.IsBindable("Input", "name") {
		t.Error("bindable props not learned from signatures")
	}
	src := `root = Stack([title, form])
title = TextContent("Hello " + $name, "large")
form = Form("contact", btns, [FormControl("Name", Input("name", "Your name"))])
btns = Buttons([Button("Send", @ToAssistant("Send"))])
$name = "Ada"`
	p := Parse(src, lib)
	if len(p.Errors()) != 0 {
		t.Fatalf("errors: %v", p.Errors())
	}
	rt := NewRuntime(lib, nil)
	rt.SetProgram(p, false)
	r := rt.Evaluate()
	if r.Root == nil || r.Root.Type != "Stack" {
		t.Fatalf("root = %v", r.Root)
	}
	if len(r.Errors) != 0 {
		t.Fatalf("errors: %v", r.Errors)
	}
	children := r.Root.Prop("children").([]Value)
	if got := children[0].(*Element).Prop("text"); got != "Hello Ada" {
		t.Errorf("text = %v", got)
	}
	var formName string
	WalkElements(r.Root, lib, func(el *Element, form string) bool {
		if el.Type == "Input" {
			formName = form
		}
		return true
	})
	if formName != "contact" {
		t.Errorf("input form = %q", formName)
	}
}

func TestLoadChatLibrary(t *testing.T) {
	lib := loadAssetLibrary(t, "library-chat.json")
	if lib.Root != "Card" {
		t.Errorf("root = %q", lib.Root)
	}
	p := Parse(`root = Card([CardHeader("Order"), TextContent("Ready")])`, lib)
	if len(p.Errors()) != 0 || p.Root == nil || p.Root.Type != "Card" {
		t.Fatalf("root %v errors %v", p.Root, p.Errors())
	}
	p = Parse(`root = Card([Nope("x")])`, lib)
	errs := p.Errors()
	if len(errs) != 1 || errs[0].Code != CodeUnknownComponent || !strings.HasPrefix(errs[0].Hint, "Available components: ") {
		t.Fatalf("errors = %+v", errs)
	}
}

func TestStreamingMatchesBatch(t *testing.T) {
	lib := loadFixtureLibrary(t)
	src := "root = Stack([a, b])\na = Text(\"hi\")\nb = Card(\"T\", [Text(\"x\")])\n"
	sp := NewStreamParser(lib)
	for i := 0; i < len(src); i++ {
		sp.Push(src[i : i+1])
	}
	got, want := sp.End(), Parse(src, lib)
	if JSONString(got.Root) != JSONString(want.Root) {
		t.Errorf("streamed %s\nbatch %s", JSONString(got.Root), JSONString(want.Root))
	}
}

func TestMessage(t *testing.T) {
	raw := "]]>openui:content?library=support%401.2.0&x=a+b\nroot = Card([title])\ntitle = Text(\"x\")\n]]>openui:context\n{\"formState\":{\"note\":\"rush\"}}\n]]>openui:end"
	m := ParseMessage(raw, false)
	if m.Content != "root = Card([title])\ntitle = Text(\"x\")" {
		t.Errorf("content %q", m.Content)
	}
	if m.Attributes["library"] != "support@1.2.0" || m.Attributes["x"] != "a b" || !m.End {
		t.Errorf("attrs %v end %v", m.Attributes, m.End)
	}
	if JSONString(m.Context) != `{"formState":{"note":"rush"}}` {
		t.Errorf("context %s", JSONString(m.Context))
	}
	// A retry written right after cut-off text: the last content wins.
	m = ParseMessage("]]>openui:content\nroot = Te]]>openui:content\nroot = Text(\"ok\")", false)
	if m.Content != `root = Text("ok")` || m.End {
		t.Errorf("retry content %q", m.Content)
	}
	// While streaming, a partial marker line is held back.
	m = ParseMessage("root = Text(\"a\")\n]]>open", true)
	if m.Content != `root = Text("a")` {
		t.Errorf("held content %q", m.Content)
	}
}

func TestMergeEdit(t *testing.T) {
	cur := "root = Stack([a, b])\na = Text(\"a\")\nb = Text(\"b\")\n$x = 1"
	got := MergeEdit(cur, "```openui\nroot = Stack([a])\na = Text(\"A\")\n```")
	if got != "root = Stack([a])\na = Text(\"A\")\n$x = 1" {
		t.Errorf("merged %q", got)
	}
}

func TestValidateRules(t *testing.T) {
	cases := []struct {
		rules Value
		value Value
		msg   string
	}{
		{ObjectOf("required", true), ObjectOf("value", "", "componentType", "input"), "This field is required"},
		{ObjectOf("required", true), ObjectOf("a", false, "b", false), "At least one option is required"},
		{ObjectOf("required", true), NewObject(), "This field is required"},
		{ObjectOf("min", "3"), "2", "Must be at least 3"},
		{ObjectOf("max", 1.5), 2.0, "Must be no more than 1.5"},
		{ObjectOf("min", 3.0), "abc", ""},
		{ObjectOf("maxLength", 2.0), "日本語", "Must be no more than 2 characters"},
		{ObjectOf("pattern", `^\s+$`), " ", ""},
		{ObjectOf("pattern", `^A$`), "A", ""},
		{ObjectOf("pattern", `(?<=a)b`), "zz", ""}, // unsupported by RE2: passes
		{ObjectOf("url", true), "http://", "Please enter a valid URL"},
		{ObjectOf("url", true), "mailto:a@b.c", ""},
		{ObjectOf("url", true), "http://x:99999", "Please enter a valid URL"},
		{ObjectOf("email", true), "a@b.", "Please enter a valid email"},
		{ObjectOf("required", false, "email", nil, "bogus", true), "", ""},
	}
	for _, c := range cases {
		msg, ok := Validate(c.value, ParseStructuredRules(c.rules))
		if msg != c.msg || ok != (c.msg == "") {
			t.Errorf("Validate(%s, %s) = %q, want %q", JSONString(c.value), JSONString(c.rules), msg, c.msg)
		}
	}
}

func TestFormValidationBlocksSend(t *testing.T) {
	lib := loadFixtureLibrary(t)
	rt := NewRuntime(lib, nil)
	rt.SetSource(`root = Stack([Form("f", [email, send])])
email = Input("email", "Email")
send = Button("Send", @ToAssistant("Send"))`, false)
	v := rt.FormValidator("f")
	v.RegisterField("email", ParseStructuredRules(ObjectOf("required", true, "email", true)), func() Value {
		x, _ := rt.FieldValue("f", "email")
		return x
	})
	plan := rt.Evaluate().Root.Prop("children").([]Value)[0].(*Element).Prop("children").([]Value)[1].(*Element).Prop("action")
	evs, _ := rt.Dispatch(context.Background(), plan, DispatchOptions{Label: "Send", FormName: "f", Validate: true})
	if len(evs) != 0 || v.FieldError("email") != "This field is required" {
		t.Fatalf("events %v error %q", evs, v.FieldError("email"))
	}
	rt.SetFieldValue("f", "input", "email", "a@b.co")
	evs, _ = rt.Dispatch(context.Background(), plan, DispatchOptions{Label: "Send", FormName: "f", Validate: true})
	if len(evs) != 1 || JSONString(evs[0]) != `{"type":"continue_conversation","params":{},"humanFriendlyMessage":"Send","formState":{"f":{"email":{"value":"a@b.co","componentType":"input"}}},"formName":"f"}` {
		t.Fatalf("events %s", JSONString(FromGo(evs)))
	}
}

func TestQueryToolNotFoundAndStaleResults(t *testing.T) {
	lib := loadFixtureLibrary(t)
	ctx := context.Background()
	rt := NewRuntime(lib, &Tools{
		Names: []string{"list"},
		Call: func(_ context.Context, name string, args Value) (Value, error) {
			q := args.(*Object).Value("q")
			if q == "slow" {
				time.Sleep(50 * time.Millisecond)
			}
			return ObjectOf("rows", []Value{q}), nil
		},
	})
	defer rt.Close()
	rt.SetSource(`$q = "slow"
root = Stack([Text(@Count(data.rows)), Text(@First(data.rows)), Text(other)])
data = Query("list", {q: $q}, {rows: []})
other = Query("missing", {}, "none")`, false)
	if r := rt.Evaluate(); !r.Loading {
		t.Error("expected loading")
	}
	rt.SetState("$q", "fast") // the slow fetch for "slow" becomes stale
	if err := rt.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	r := rt.Evaluate()
	kids := r.Root.Prop("children").([]Value)
	if got := kids[1].(*Element).Prop("text"); got != "fast" {
		t.Errorf("first row = %v (a stale result won)", got)
	}
	if got := kids[2].(*Element).Prop("text"); got != "none" {
		t.Errorf("missing query shows %v, want its defaults", got)
	}
	var found bool
	for _, e := range r.Errors {
		if e.Code == CodeToolNotFound && e.StatementID == "other" && e.Hint == "Available tools: list" && e.Source == SourceQuery {
			found = true
		}
	}
	if !found {
		t.Errorf("errors = %+v", r.Errors)
	}
}

func TestQueryRefreshAndCycle(t *testing.T) {
	lib := loadFixtureLibrary(t)
	var calls atomic.Int32
	rt := NewRuntime(lib, &Tools{Call: func(context.Context, string, Value) (Value, error) {
		return float64(calls.Add(1)), nil
	}})
	rt.SetSource(`root = Stack([Text(n)])
n = Query("tick", {}, 0, 0.02)`, false)
	time.Sleep(120 * time.Millisecond)
	rt.Close()
	if c := calls.Load(); c < 3 {
		t.Errorf("refresh fetched %d times", c)
	}
	p := Parse(`root = Stack([Text(a), Text(b)])
a = Query("t", {x: b}, 0)
b = Query("t", {x: a}, 0)`, lib)
	var cycle bool
	for _, e := range p.Errors() {
		cycle = cycle || e.Code == CodeQueryCycle
	}
	if !cycle {
		t.Errorf("errors = %+v", p.Errors())
	}
}

func TestMutationErrorStopsPlan(t *testing.T) {
	lib := loadFixtureLibrary(t)
	rt := NewRuntime(lib, &Tools{Call: func(context.Context, string, Value) (Value, error) {
		return nil, errors.New("boom")
	}})
	rt.SetSource(`root = Stack([b, Text(m.status)])
m = Mutation("save", {})
b = Button("Go", Action([@Run(m), @ToAssistant("after")]))`, false)
	evs, _ := rt.Dispatch(context.Background(), rt.Evaluate().Root.Prop("children").([]Value)[0].(*Element).Prop("action"), DispatchOptions{Label: "Go"})
	if len(evs) != 0 {
		t.Errorf("events %v", evs)
	}
	r := rt.Evaluate()
	if got := r.Root.Prop("children").([]Value)[1].(*Element).Prop("text"); got != "error" {
		t.Errorf("status = %v", got)
	}
	if len(r.Errors) != 1 || r.Errors[0].Message != `Mutation "save" failed: boom` {
		t.Errorf("errors %+v", r.Errors)
	}
}

func TestStateDefaultsNeverOverwriteUserValues(t *testing.T) {
	lib := loadFixtureLibrary(t)
	rt := NewRuntime(lib, nil)
	var updates int
	rt.OnStateUpdate(func(*Object) { updates++ })
	rt.SetSource("$a = 1\nroot = Stack([Text($a)])", true)
	rt.SetState("$a", 5.0)
	rt.SetSource("$a = 2\nroot = Stack([Text($a)])", false)
	if got := rt.State("$a"); got != 5.0 {
		t.Errorf("$a = %v", got)
	}
	rt.SetInitialState(ObjectOf("$b", "saved"))
	rt.SetSource("$a = 2\n$b = \"default\"\nroot = Stack([Text($b)])", false)
	if got := rt.State("$b"); got != "saved" {
		t.Errorf("$b = %v", got)
	}
	if updates != 1 {
		t.Errorf("state updates = %d, want 1 (only the user change)", updates)
	}
}

func TestRuntimeErrorsReport(t *testing.T) {
	lib := loadFixtureLibrary(t)
	rt := NewRuntime(lib, nil)
	rt.SetSource("hello there", false)
	errs, changed := rt.ErrorsChanged()
	if !changed || len(errs) == 0 || errs[0].Code != CodeParseFailed || errs[0].Hint != "The entire response must be valid openui-lang code starting with root = Stack(...)" {
		t.Fatalf("errors %+v", errs)
	}
	if _, changed := rt.ErrorsChanged(); changed {
		t.Error("unchanged report reported again")
	}
	rt.SetSource("root = Stack([", true)
	if errs := rt.Errors(); len(errs) != 0 {
		t.Errorf("errors while streaming: %+v", errs)
	}
}

func TestSerializeRoundtrip(t *testing.T) {
	lib := loadFixtureLibrary(t)
	rt := NewRuntime(lib, nil)
	rt.SetSource(`root = Stack([header, Card("Details", [Text("a\"b", "body")])], "column")
header = Text("Title", "heading")`, false)
	text := Serialize(rt.Evaluate().Root, lib)
	want := "root = Stack([header, Card(\"Details\", [Text(\"a\\\"b\", \"body\")])], \"column\")\nheader = Text(\"Title\", \"heading\")"
	if text != want {
		t.Errorf("got %q\nwant %q", text, want)
	}
}

func TestUndefinedFieldValues(t *testing.T) {
	lib := loadAssetLibrary(t, "library-default.json")
	rt := NewRuntime(lib, nil)
	rt.SetSource(`root = Form("f", Buttons([Button("Go")]), [FormControl("N", Input("n"))])`, false)
	// useStateField writes with componentType undefined: the key is absent from JSON.
	rt.SetField("f", "", rt.ResolveField("f", "n", nil), "a")
	evs, _ := rt.Dispatch(context.Background(), nil, DispatchOptions{Label: "Go", FormName: "f"})
	if got := JSONString(evs[0].FormState); got != `{"f":{"n":{"value":"a"}}}` {
		t.Errorf("formState %s", got)
	}
	if !rt.FormValidator("f").ValidateField("n", rt.State("f").(*Object).Value("n").(*Object).Value("value"), nil) {
		t.Error("validate")
	}
	// A field cleared to undefined stores {} and reads as unset.
	rt.SetFieldValue("f", "", "d", Undefined)
	if got := JSONString(rt.State("f").(*Object).Value("d")); got != `{}` {
		t.Errorf("cleared %s", got)
	}
	if v, ok := rt.FieldValue("f", "d"); ok || v != nil {
		t.Errorf("FieldValue = %v, %v", v, ok)
	}
	if got := JSONString([]Value{Undefined, ObjectOf("a", Undefined, "b", 1.0)}); got != `[null,{"b":1}]` {
		t.Errorf("json %s", got)
	}
	if stableStringify(ObjectOf("a", Undefined)) != `{"a":"__undefined__"}` {
		t.Error("stableStringify")
	}
}

// MergeEditDropped lists the patch statements root does not reach after the merge.
func TestMergeEditDropped(t *testing.T) {
	merged, dropped := MergeEditDropped("root = Stack([a])\na = TextContent(\"a\")\n", "b = TextContent(\"b\")\na = TextContent(\"a2\")\nc = null\n")
	if len(dropped) != 1 || dropped[0] != "b" {
		t.Fatalf("dropped %v", dropped)
	}
	if merged != "root = Stack([a])\na = TextContent(\"a2\")" {
		t.Fatalf("merged %q", merged)
	}
}

// meta.unresolved keeps a name once per time materializing met it, as upstream does.
func TestUnresolvedKeepsRepeats(t *testing.T) {
	lib := loadAssetLibrary(t, "library-default.json")
	p := Parse("root = Stack([a, b\nb = TextContent(\"x\")\n", lib)
	if got := strings.Join(p.Meta.Unresolved, ","); got != "a,b,b" {
		t.Fatalf("unresolved = %q, want a,b,b", got)
	}
}
