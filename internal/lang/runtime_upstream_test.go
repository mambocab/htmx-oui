package lang

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

//go:generate node testdata/gen-runtime-cases.mjs

// The scenarios of testdata/gen-runtime-cases.mjs, replayed on our runtime
// and compared with what upstream did (runtime_cases_test.go).

// checkUpstream compares got (marshalled to JSON) with upstream's result for
// scenario, as parsed JSON values.
func checkUpstream(t *testing.T, scenario string, got any) {
	t.Helper()
	wantJSON, ok := upstreamRuntime[scenario]
	if !ok {
		t.Fatalf("no upstream result for %s: rerun go generate ./internal/lang", scenario)
	}
	var want, have any
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(gotJSON, &have); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, have) {
		t.Errorf("%s differs from upstream\nupstream: %s\nours:     %s", scenario, wantJSON, gotJSON)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestStaleQueryResultLandsLate: a query's key changes while its fetch is in
// flight and changes back; the old fetch then lands. Its result must not
// count for the key it was fetched for, so asking for that key again fetches
// again; and a key whose result has replaced the previous one drops the
// previous one's cache, so going back fetches too.
func TestStaleQueryResultLandsLate(t *testing.T) {
	lib := loadDefaultLibrary(t)
	var mu sync.Mutex
	var calls []string
	release := make(chan struct{})
	rt := NewRuntime(lib, &Tools{Call: func(_ context.Context, _ string, args Value) (Value, error) {
		q := ToString(args.(*Object).Value("q"))
		mu.Lock()
		calls = append(calls, q)
		n := len(calls)
		mu.Unlock()
		if n == 2 {
			<-release
		}
		return q + "#" + FormatNumber(float64(n)), nil
	}})
	defer rt.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ncalls := func() int { mu.Lock(); defer mu.Unlock(); return len(calls) }

	type step struct {
		Step    string   `json:"step"`
		Result  Value    `json:"result"`
		Loading bool     `json:"loading"`
		Calls   []string `json:"calls"`
	}
	var steps []step
	record := func(name string) {
		r := rt.Evaluate()
		text := r.Root.Prop("children").([]Value)[0].(*Element).Prop("text")
		mu.Lock()
		steps = append(steps, step{name, text, r.Loading, append([]string{}, calls...)})
		mu.Unlock()
	}
	settle := func() {
		if err := rt.Wait(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rt.SetSource("$q = \"a\"\nroot = Stack([TextContent(data)])\ndata = Query(\"list\", {q: $q}, \"none\")", false)
	settle()
	record("a")
	rt.SetState("$q", "b")
	waitFor(t, "the fetch for b", func() bool { return ncalls() == 2 })
	record("b, in flight")
	rt.SetState("$q", "a")
	record("back to a")
	close(release)
	settle()
	record("b lands late")
	rt.SetState("$q", "b")
	settle()
	record("b again")
	rt.SetState("$q", "a")
	settle()
	record("a again")
	checkUpstream(t, "stale-query", steps)
}

// TestLoadingWhileStreaming: Rendered.Loading and Streaming for plain and
// framed responses while they stream and once done, with no tools. A framed
// response that declares queries shows loading while it streams; a content
// line counts only once its newline is in.
func TestLoadingWhileStreaming(t *testing.T) {
	lib := loadDefaultLibrary(t)
	for name := range upstreamRuntime {
		if !strings.HasPrefix(name, "loading-") {
			continue
		}
		var c struct {
			Response    string `json:"response"`
			IsStreaming bool   `json:"isStreaming"`
		}
		if err := json.Unmarshal([]byte(upstreamRuntime[name]), &c); err != nil {
			t.Fatal(err)
		}
		// Upstream's case renders a probe component; ours renders the same program with TextContent.
		rt := NewRuntime(lib, nil)
		rt.SetSource(strings.ReplaceAll(c.Response, "Probe(", "TextContent("), c.IsStreaming)
		r := rt.Evaluate()
		rt.Close()
		got := map[string]any{"response": c.Response, "isStreaming": c.IsStreaming}
		if r.Root == nil {
			got["rendered"] = false
		} else {
			got["loading"], got["streaming"] = r.Loading, r.Streaming
		}
		checkUpstream(t, name, got)
	}
}

// TestBindingSetValue: writing through a binding with an expression stores
// the expression's value with $value set to the input; a plain binding
// stores the input as it is.
func TestBindingSetValue(t *testing.T) {
	lib := loadDefaultLibrary(t)
	var c struct {
		Src string `json:"src"`
	}
	if err := json.Unmarshal([]byte(upstreamRuntime["binding"]), &c); err != nil {
		t.Fatal(err)
	}
	rt := NewRuntime(lib, nil)
	defer rt.Close()
	rt.SetSource(c.Src, false)
	fields := func() (Field, Field) {
		kids := rt.Evaluate().Root.Prop("children").([]Value)
		a, b := kids[0].(*Element), kids[1].(*Element)
		return rt.ResolveField("", "a", a.Prop("value")), rt.ResolveField("", "b", b.Prop("value"))
	}
	var steps []map[string]any
	fa, fb := fields()
	steps = append(steps, map[string]any{"x": rt.State("$x"), "y": rt.State("$y"), "a": fa.Value, "b": fb.Value,
		"reactive": []bool{fa.Binding != nil, fb.Binding != nil}})
	rt.SetField("", "input", fa, "hi")
	rt.SetField("", "input", fb, "typed")
	fa2, fb2 := fields()
	steps = append(steps, map[string]any{"x": rt.State("$x"), "y": rt.State("$y"), "a": fa2.Value, "b": fb2.Value})
	rt.SetField("", "input", fa, 3.0)
	rt.SetField("", "input", fb, nil)
	steps = append(steps, map[string]any{"x": rt.State("$x"), "y": rt.State("$y")})
	checkUpstream(t, "binding", map[string]any{"src": c.Src, "steps": steps})
}

// TestInitialStateSplit: $-keys of the initial state win over declared
// defaults; the other keys (an empty one too) are stored as they are.
func TestInitialStateSplit(t *testing.T) {
	lib := loadDefaultLibrary(t)
	var c struct {
		Src          string          `json:"src"`
		InitialState json.RawMessage `json:"initialState"`
	}
	if err := json.Unmarshal([]byte(upstreamRuntime["initial-state"]), &c); err != nil {
		t.Fatal(err)
	}
	init, err := ParseJSON(c.InitialState)
	if err != nil {
		t.Fatal(err)
	}
	for _, order := range []string{"state first", "source first"} {
		rt := NewRuntime(lib, nil)
		var updates int
		rt.OnStateUpdate(func(*Object) { updates++ })
		if order == "state first" {
			rt.SetInitialState(init.(*Object))
			rt.SetSource(c.Src, false)
		} else {
			rt.SetSource(c.Src, false)
			rt.SetInitialState(init.(*Object))
		}
		var state any
		if err := json.Unmarshal(AppendJSON(nil, rt.Snapshot()), &state); err != nil {
			t.Fatal(err)
		}
		rt.Close()
		t.Run(order, func(t *testing.T) {
			checkUpstream(t, "initial-state", map[string]any{"src": c.Src, "initialState": c.InitialState, "state": state})
		})
		// lang-core's createStoreLifecycle stores every key under its initializing flag.
		if updates != 0 {
			t.Errorf("%s: %d state updates from restoring state, want 0", order, updates)
		}
	}
}

// TestResolveFieldReadsStoredValue: a prop that isn't bound reads the stored
// field, unless it is null or absent.
func TestResolveFieldReadsStoredValue(t *testing.T) {
	lib := loadDefaultLibrary(t)
	var got []map[string]any
	for _, stored := range []Value{"(none)", nil, "", "typed", 0.0} {
		rt := NewRuntime(lib, nil)
		if stored != "(none)" {
			rt.SetFieldValue("", "input", "n", stored)
		}
		f := rt.ResolveField("", "n", "prop")
		rt.Close()
		got = append(got, map[string]any{"stored": stored, "value": f.Value, "reactive": f.Binding != nil})
	}
	checkUpstream(t, "field", got)
}

// TestPlanSendsValidates: a form validates its fields before an action that
// sends something on: @ToAssistant, a custom action, @Run of a mutation, or
// no action at all. @Set, @Reset, @OpenUrl and @Run of a query don't
// validate. This is upstream's primary Button (react-ui genui-lib
// Button/index.tsx: needsValidation, and "v0.1 legacy or no action — always
// validate").
func TestPlanSendsValidates(t *testing.T) {
	lib := loadFixtureLibrary(t)
	rt := NewRuntime(lib, &Tools{Call: func(context.Context, string, Value) (Value, error) { return "ok", nil }})
	defer rt.Close()
	rt.SetSource(`$x = 0
root = Stack([Form("f", [email, set, reset, open, runq, runm, ask, none])])
email = Input("email")
q = Query("t", {}, 0)
m = Mutation("save", {})
set = Button("Set", @Set($x, 1))
reset = Button("Reset", @Reset($x))
open = Button("Open", @OpenUrl("https://example.com"))
runq = Button("Refetch", @Run(q))
runm = Button("Save", @Run(m))
ask = Button("Ask", @ToAssistant("hi"))
none = Button("None")`, false)
	if err := rt.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	v := rt.FormValidator("f")
	v.RegisterField("email", ParseStructuredRules(ObjectOf("required", true)), func() Value {
		x, _ := rt.FieldValue("f", "email")
		return x
	})
	want := map[string]bool{"Set": false, "Reset": false, "Open": false, "Refetch": false, "Save": true, "Ask": true, "None": true}
	kids := rt.Evaluate().Root.Prop("children").([]Value)[0].(*Element).Prop("children").([]Value)
	for _, k := range kids[1:] {
		el := k.(*Element)
		label := ToString(el.Prop("label"))
		action := el.Prop("action")
		if got := PlanSends(action); got != want[label] {
			t.Errorf("PlanSends(%s) = %v, want %v", label, got, want[label])
		}
		v.ClearFieldError("email")
		rt.Dispatch(context.Background(), action, DispatchOptions{Label: label, FormName: "f", Validate: true})
		if blocked := v.FieldError("email") != ""; blocked != want[label] {
			t.Errorf("%s: validated %v, want %v", label, blocked, want[label])
		}
	}
	custom := &ActionPlan{Steps: []ActionStep{{Type: StepCustomAction}}}
	if !PlanSends(custom) {
		t.Error("PlanSends(custom action) = false, want true")
	}
}

// TestFormPayloadIsTheForm: an event from inside a form carries only that
// form's state; from outside a form (or a form with no state), the whole
// store (upstream getFormPayload).
func TestFormPayloadIsTheForm(t *testing.T) {
	lib := loadFixtureLibrary(t)
	rt := NewRuntime(lib, nil)
	defer rt.Close()
	rt.SetSource(`$x = 1
root = Stack([Form("f", [email, b]), Form("g", [c])])
email = Input("email")
b = Button("Send", @ToAssistant("go"))
c = Button("Other", @ToAssistant("go"))`, false)
	rt.SetFieldValue("f", "input", "email", "a@b.co")
	action := rt.Evaluate().Root.Prop("children").([]Value)[0].(*Element).Prop("children").([]Value)[1].(*Element).Prop("action")
	for _, c := range []struct{ form, want string }{
		{"f", `{"f":{"email":{"value":"a@b.co","componentType":"input"}}}`},
		{"g", `{"$x":1,"f":{"email":{"value":"a@b.co","componentType":"input"}}}`},
		{"", `{"$x":1,"f":{"email":{"value":"a@b.co","componentType":"input"}}}`},
	} {
		evs, err := rt.Dispatch(context.Background(), action, DispatchOptions{Label: "Send", FormName: c.form})
		if err != nil || len(evs) != 1 {
			t.Fatalf("form %q: events %v, error %v", c.form, evs, err)
		}
		if got := JSONString(evs[0].FormState); got != c.want {
			t.Errorf("form %q: formState %s, want %s", c.form, got, c.want)
		}
	}
}

// TestEachButtonsCaptureTheItem: action buttons built by @Each capture the
// loop variable's value for their item (section 3.5), including through
// member access on the item.
func TestEachButtonsCaptureTheItem(t *testing.T) {
	lib := loadDefaultLibrary(t)
	rt := NewRuntime(lib, nil)
	defer rt.Close()
	rt.SetSource(`$sel = ""
rows = [{id: "r1", o: {k: "p"}}, {id: "r2", o: {k: "q"}}]
root = Stack(@Each(rows, "r", Button(r.id, Action([@Set($sel, r.o.k), @ToAssistant("picked " + r.id)]))))`, false)
	kids := rt.Evaluate().Root.Prop("children").([]Value)
	if len(kids) != 2 {
		t.Fatalf("children %s", JSONString(FromGo(kids)))
	}
	for i, want := range []struct{ sel, msg string }{{"p", "picked r1"}, {"q", "picked r2"}} {
		el := kids[i].(*Element)
		evs, err := rt.Dispatch(context.Background(), el.Prop("action"), DispatchOptions{Label: ToString(el.Prop("label"))})
		if err != nil || len(evs) != 1 {
			t.Fatalf("button %d: events %v, error %v", i, evs, err)
		}
		if got := rt.State("$sel"); got != want.sel {
			t.Errorf("button %d: $sel = %v, want %v", i, got, want.sel)
		}
		if got := evs[0].HumanFriendlyMessage; got != want.msg {
			t.Errorf("button %d: message %v, want %v", i, got, want.msg)
		}
	}
}

// TestRefreshIntervalTiming: Query's refreshInterval is in seconds
// (upstream: setInterval(interval * 1000)); dropping it stops the timer.
// The bounds are wide for a loaded machine.
func TestRefreshIntervalTiming(t *testing.T) {
	lib := loadFixtureLibrary(t)
	var mu sync.Mutex
	var times []time.Time
	rt := NewRuntime(lib, &Tools{Call: func(context.Context, string, Value) (Value, error) {
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		return 1.0, nil
	}})
	defer rt.Close()
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(times) }
	const interval = 100 * time.Millisecond
	start := time.Now()
	rt.SetSource("root = Stack([Text(n)])\nn = Query(\"tick\", {}, 0, 0.1)", false)
	time.Sleep(550 * time.Millisecond)
	n := count()
	elapsed := time.Since(start)
	// One fetch at mount, then one per interval.
	if max := 2 + int(elapsed/interval); n < 3 || n > max {
		t.Errorf("%d fetches in %v with a %v interval, want 3 to %d", n, elapsed.Round(time.Millisecond), interval, max)
	}
	mu.Lock()
	for i := 2; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < interval/2 {
			t.Errorf("refetches %v apart, interval %v", gap, interval)
		}
	}
	mu.Unlock()

	rt.SetSource("root = Stack([Text(n)])\nn = Query(\"tick\", {}, 0)", false)
	if err := rt.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	n = count()
	time.Sleep(3 * interval)
	if after := count(); after != n {
		t.Errorf("%d fetches after the interval was removed", after-n)
	}

	rt.SetSource("root = Stack([Text(n)])\nn = Query(\"tick\", {}, 0, 0)", false)
	n = count()
	time.Sleep(3 * interval)
	if after := count(); after != n {
		t.Errorf("an interval of 0 fetched %d times", after-n)
	}

	// An interval shorter than a nanosecond still repeats (setInterval waits at least 1 ms).
	rt.SetSource("root = Stack([Text(n)])\nn = Query(\"tick\", {}, 0, 0.000000000001)", false)
	n = count()
	time.Sleep(3 * interval)
	if after := count(); after-n < 2 {
		t.Errorf("a 1e-12 s interval fetched %d times in %v", after-n, 3*interval)
	}
}

// TestSetUndefined: @Set with a value that is undefined stores undefined (the
// key stays, JSON leaves it out), @Reset of a default that is undefined
// stores null, and an event's formState is the store as JSON.
func TestSetUndefined(t *testing.T) {
	lib := loadDefaultLibrary(t)
	var c struct {
		Src string `json:"src"`
	}
	if err := json.Unmarshal([]byte(upstreamRuntime["set-undefined"]), &c); err != nil {
		t.Fatal(err)
	}
	rt := NewRuntime(lib, nil)
	defer rt.Close()
	rt.SetSource(c.Src, false)
	marked := func(o *Object) Value {
		out := NewObject()
		for _, k := range o.Keys() {
			v := o.Value(k)
			if IsUndefined(v) {
				v = "(undefined)"
			}
			out.Set(k, v)
		}
		return out
	}
	steps := []Value{ObjectOf("declared", marked(rt.Program().StateDeclarations), "state", marked(rt.Snapshot()))}
	root := rt.Evaluate().Root
	for _, b := range root.Prop("children").([]Value) {
		el := b.(*Element)
		evs, err := rt.Dispatch(context.Background(), el.Prop("action"), DispatchOptions{Label: ToString(el.Prop("label"))})
		if err != nil {
			t.Fatal(err)
		}
		events := []Value{}
		for _, e := range evs {
			events = append(events, e.jsonObject())
		}
		steps = append(steps, ObjectOf("button", el.Prop("label"), "state", marked(rt.Snapshot()), "events", events))
	}
	var got any
	if err := json.Unmarshal(AppendJSON(nil, ObjectOf("src", c.Src, "steps", steps)), &got); err != nil {
		t.Fatal(err)
	}
	checkUpstream(t, "set-undefined", got)
}
