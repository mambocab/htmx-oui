package lang

import "context"

// Port of runtime/renderer/actions.ts: running actions (language.md
// section 6.3).

// Event is an action event the host receives (section 6.3).
type Event struct {
	// Type is "continue_conversation", "open_url", or a custom action's name.
	Type string
	// Params: {context} for @ToAssistant with a context, {url} for @OpenUrl,
	// the arguments by param name for a custom action.
	Params *Object
	// HumanFriendlyMessage is the message (the label for a default action, "" for open_url and custom actions).
	HumanFriendlyMessage string
	// FormState is the named form's state as {formName: state}, or the whole store.
	FormState *Object
	// FormName is the enclosing form, "" for none (absent in JSON).
	FormName string
}

func (e Event) jsonObject() *Object {
	params := e.Params
	if params == nil {
		params = NewObject()
	}
	o := ObjectOf("type", e.Type, "params", params, "humanFriendlyMessage", e.HumanFriendlyMessage)
	if e.FormState != nil {
		o.Set("formState", e.FormState)
	}
	if e.FormName != "" {
		o.Set("formName", e.FormName)
	}
	return o
}

// MarshalJSON renders the event in the wire shape of section 6.3.
func (e Event) MarshalJSON() ([]byte, error) { return AppendJSON(nil, e.jsonObject()), nil }

// DispatchOptions describe where an action was triggered.
type DispatchOptions struct {
	// Label is the triggering component's label: the message of the default action.
	Label string
	// FormName is the enclosing form ("" for none).
	FormName string
	// Validate validates the form's registered fields first when the action
	// sends something on (see PlanSends); a failure runs nothing.
	Validate bool
}

// PlanSends reports whether an action sends something on (to the
// assistant, a custom action, or a mutation), which is when a form
// validates its fields first. A missing action sends the label.
func PlanSends(action Value) bool {
	p, ok := action.(*ActionPlan)
	if !ok {
		return true
	}
	for _, s := range p.Steps {
		if s.Type == StepContinueConversation || s.Type == StepCustomAction || (s.Type == StepRun && s.RefType == "mutation") {
			return true
		}
	}
	return false
}

// Dispatch runs an action and returns the host events it produced, in
// order. action is a component's evaluated action prop:
//
//   - an *ActionPlan runs its steps in order: @Set and @Reset write the
//     store, @Run refetches a query or runs a mutation (a failed mutation
//     stops the plan), @ToAssistant, @OpenUrl and custom actions emit
//     events. Each event's formState is read when its step runs, so it sees
//     earlier @Set steps.
//   - nil (or another falsy value) is the default action: continue the
//     conversation with the label.
//   - a legacy {type, params} object emits that event (v0.1 compatibility);
//     one naming a library action emits nothing, since only a real call
//     delivers a custom action.
//   - any other truthy primitive does nothing (upstream throws on `in`).
//
// Mutations run synchronously; queries a step refetches load in the
// background (see Wait).
func (rt *Runtime) Dispatch(ctx context.Context, action Value, opts DispatchOptions) ([]Event, error) {
	if opts.Validate && PlanSends(action) {
		if v := rt.formValidatorIfAny(opts.FormName); v != nil && !v.ValidateForm() {
			return nil, nil
		}
	}
	rt.mu.Lock()
	events := rt.dispatchLocked(ctx, action, opts)
	rt.afterStateChangeLocked()
	rt.mu.Unlock()
	rt.flush()
	return events, ctx.Err()
}

func (rt *Runtime) formValidatorIfAny(formName string) *FieldValidator {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.validators[formName]
}

func (rt *Runtime) dispatchLocked(ctx context.Context, action Value, opts DispatchOptions) []Event {
	if rt.bundleBlocked {
		return nil
	}
	formName := opts.FormName
	event := func(typ string, params *Object, msg string) Event {
		return Event{Type: typ, Params: params, HumanFriendlyMessage: msg, FormState: rt.formPayloadLocked(formName), FormName: formName}
	}
	var events []Event

	plan, isPlan := action.(*ActionPlan)
	if !isPlan {
		if !Truthy(action) {
			return []Event{event(StepContinueConversation, NewObject(), opts.Label)}
		}
		switch a := action.(type) {
		case *Object:
			return rt.legacyAction(a, opts.Label, event)
		case *Element:
			return rt.legacyAction(a.jsonObject(), opts.Label, event)
		case *Binding:
			return rt.legacyAction(a.jsonObject(), opts.Label, event)
		case []Value:
			return rt.legacyAction(NewObject(), opts.Label, event)
		}
		// A truthy string, number or boolean: upstream's `"steps" in action` throws.
		return nil
	}

	for _, step := range plan.Steps {
		if ctx.Err() != nil {
			return events
		}
		switch step.Type {
		case StepRun:
			if step.RefType == "mutation" {
				var args Value = NewObject()
				if rt.program != nil {
					for _, mn := range rt.program.Mutations {
						if mn.StatementID == step.StatementID {
							if mn.ArgsAST != nil {
								args = evaluate(mn.ArgsAST, rt.ctx)
							}
							break
						}
					}
				}
				if !rt.qm.fireMutation(step.StatementID, args) {
					return events // a failed mutation stops the plan
				}
			} else {
				rt.qm.invalidate([]string{step.StatementID})
			}
		case StepContinueConversation:
			params := NewObject()
			if step.HasContext {
				params.Set("context", step.Context)
			}
			events = append(events, event(StepContinueConversation, params, step.Message))
		case StepOpenURL:
			events = append(events, event(StepOpenURL, ObjectOf("url", step.URL), ""))
		case StepCustomAction:
			params := step.Params
			if params == nil {
				params = NewObject()
			}
			events = append(events, event(step.Name, params, ""))
		case StepSet:
			if step.ValueAST == nil {
				continue
			}
			rt.setStore(step.Target, evaluate(step.ValueAST, rt.ctx), false)
		case StepReset:
			var decls *Object
			if rt.program != nil {
				decls = rt.program.StateDeclarations
			}
			for _, t := range step.Targets {
				rt.setStore(t, orNil(decls.Value(t)), true) // decls[target] ?? null
			}
		}
	}
	return events
}

// legacyAction is the v0.1 action config path: {type?, params?, url?, context?}.
func (rt *Runtime) legacyAction(a *Object, label string, event func(string, *Object, string) Event) []Event {
	typ := StepContinueConversation
	if t := a.Value("type"); Truthy(t) {
		typ = ToString(t)
	}
	if rt.lib != nil {
		if _, isAction := rt.lib.actions[typ]; isAction {
			return nil
		}
	}
	params := NewObject()
	switch p := a.Value("params").(type) {
	case *Object:
		params = p.Clone()
	case []Value:
		for i, v := range p {
			params.Set(itoa(i), v)
		}
	}
	if u := a.Value("url"); Truthy(u) {
		params.Set("url", u)
	}
	if c := a.Value("context"); Truthy(c) {
		params.Set("context", c)
	}
	return []Event{event(typ, params, label)}
}
