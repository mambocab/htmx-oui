package lang

import (
	"context"
	"sync"
	"testing"
	"time"
)

// The interactions.json runner (react-lang conformance.interactions.test.tsx):
// mount the program with test renderers for Form, Input and Button, replay
// the interactions, then compare the host events, the state and the tool calls.

type toolRecorder struct {
	mu      sync.Mutex
	results map[string]Value
	calls   []Value
}

func (tr *toolRecorder) set(name string, result Value) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.results[name] = result
}

func (tr *toolRecorder) call(_ context.Context, name string, args Value) (Value, error) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	result, ok := tr.results[name]
	if !ok {
		var names []string
		for n := range tr.results {
			names = append(names, n)
		}
		return nil, &ToolNotFoundError{Tool: name, Available: names}
	}
	tr.calls = append(tr.calls, ObjectOf("tool", name, "args", jsonCopy(args)))
	return jsonCopy(result), nil
}

func jsonCopy(v Value) Value {
	out, err := ParseJSON([]byte(JSONString(v)))
	if err != nil {
		panic(err)
	}
	return out
}

func runInteractions(t *testing.T, files map[string]string, lib *Library) []string {
	doc := mustJSON(t, files["interactions.json"]).(*Object)
	steps, _ := doc.Value("interactions").([]Value)
	expected := doc.Value("expected").(*Object)
	tools := &toolRecorder{results: map[string]Value{}}

	// Tool steps before the first user step apply before the program mounts.
	i := 0
	for ; i < len(steps) && steps[i].(*Object).Has("tool"); i++ {
		s := steps[i].(*Object)
		tools.set(s.Value("tool").(string), s.Value("result"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := NewRuntime(lib, &Tools{Call: tools.call})
	defer rt.Close()
	rt.SetSource(files["input.oui"], false)
	if err := rt.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	var diffs []string
	var events []Value
	for ; i < len(steps); i++ {
		s := steps[i].(*Object)
		if s.Has("tool") {
			tools.set(s.Value("tool").(string), s.Value("result"))
			continue
		}
		var id, text string
		typing := s.Has("type")
		if typing {
			pair := s.Value("type").([]Value)
			id, text = pair[0].(string), pair[1].(string)
		} else {
			id = s.Value("click").(string)
		}
		// Render, then find the component by its statement id.
		var target *Element
		var formName string
		WalkElements(rt.Evaluate().Root, lib, func(el *Element, form string) bool {
			if el.StatementID == id && target == nil && ((typing && el.Type == "Input") || (!typing && el.Type == "Button")) {
				target, formName = el, form
			}
			return true
		})
		if target == nil {
			diffs = append(diffs, "step "+itoa(i)+": nothing rendered for "+id)
			break
		}
		if typing {
			// A bound $variable takes the plain value; a form field records its componentType.
			name, _ := target.Prop("name").(string)
			f := rt.ResolveField(formName, name, target.Prop("value"))
			rt.SetField(formName, "input", f, text)
		} else {
			label, _ := target.Prop("label").(string)
			evs, err := rt.Dispatch(ctx, target.Prop("action"), DispatchOptions{Label: label, FormName: formName})
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range evs {
				events = append(events, mustJSON(t, JSONString(e.jsonObject())))
			}
		}
		if err := rt.Wait(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Each expected event is compared on the keys it lists; null means absent or null.
	want, _ := expected.Value("events").([]Value)
	ok := len(want) == len(events)
	for k := 0; ok && k < len(want); k++ {
		w := want[k].(*Object)
		for _, key := range w.Keys() {
			if !DeepEqual(w.Value(key), events[k].(*Object).Value(key)) {
				ok = false
			}
		}
	}
	if !ok {
		diffs = append(diffs, "events: expected "+JSONString(want)+", got "+JSONString(events))
	}
	if st, ok := expected.Value("state").(*Object); ok {
		for _, key := range st.Keys() {
			if got := rt.State(key); !DeepEqual(st.Value(key), got) {
				diffs = append(diffs, "state "+key+": expected "+JSONString(st.Value(key))+", got "+JSONString(got))
			}
		}
	}
	if wantCalls, ok := expected.Get("toolCalls"); ok {
		tools.mu.Lock()
		var calls []Value
		for k, c := range tools.calls {
			if k == 0 || !DeepEqual(c, tools.calls[k-1]) {
				calls = append(calls, c)
			}
		}
		tools.mu.Unlock()
		if calls == nil {
			calls = []Value{}
		}
		if !DeepEqual(wantCalls, calls) {
			diffs = append(diffs, "toolCalls: expected "+JSONString(wantCalls)+", got "+JSONString(calls))
		}
	}
	return diffs
}
