package lang

// Element is a component instance. In a Program's materialized tree its
// props may hold *Node expressions; in an evaluated tree (Rendered) they
// hold plain values, nested elements, *ActionPlan and *Binding values.
type Element struct {
	// Type is the component name (upstream typeName).
	Type string
	// Props are the named props in positional (schema) order.
	Props *Object
	// StatementID is the statement the element came from; empty for inline calls.
	StatementID string
	// ComponentID is the call's id: its statement name, or "name.n" for the
	// nth call inside statement name.
	ComponentID string
	// Partial is set while the parser has not received all of the program.
	Partial bool
}

// Prop returns a prop, or nil when it is absent, null or undefined.
func (e *Element) Prop(name string) Value { return orNil(e.Props.Value(name)) }

func (e *Element) jsonObject() *Object {
	o := ObjectOf("type", "element", "typeName", e.Type)
	if e.StatementID != "" {
		o.Set("statementId", e.StatementID)
	}
	if e.ComponentID != "" {
		o.Set("componentId", e.ComponentID)
	}
	props := e.Props
	if props == nil {
		props = NewObject()
	}
	o.Set("props", props)
	o.Set("partial", e.Partial)
	return o
}

// MarshalJSON renders the element in upstream's ElementNode shape.
func (e *Element) MarshalJSON() ([]byte, error) { return AppendJSON(nil, e), nil }

// withStatementID tags an element with its statement. An element already
// tagged with another statement is a shared node reached through an alias
// (`b = a`): it is copied.
func withStatementID(el *Element, id string) *Element {
	if el.StatementID == "" || el.StatementID == id {
		el.StatementID = id
		return el
	}
	c := *el
	c.StatementID = id
	return &c
}

// ActionPlan is an evaluated action: the steps a component runs when it is
// triggered (language.md section 6.3). Every action call evaluates to a plan
// of one step; Action([...]) flattens its list.
type ActionPlan struct {
	Steps []ActionStep
}

// ActionStep is one step of a plan. Which fields are used depends on Type.
type ActionStep struct {
	// Type is one of the Step* constants.
	Type string
	// Run: the query or mutation statement and its kind ("query" | "mutation").
	StatementID string
	RefType     string
	// continue_conversation: the message and the optional context.
	Message    string
	Context    Value
	HasContext bool
	// open_url
	URL string
	// set: the target $variable and the expression evaluated when the step runs.
	Target   string
	ValueAST *Node
	// reset: the $variables to restore.
	Targets []string
	// custom_action: the library action's name and its params keyed by param name.
	Name   string
	Params *Object
}

func (s ActionStep) jsonObject() *Object {
	o := ObjectOf("type", s.Type)
	switch s.Type {
	case StepRun:
		o.Set("statementId", s.StatementID)
		o.Set("refType", s.RefType)
	case StepContinueConversation:
		o.Set("message", s.Message)
		if s.HasContext {
			o.Set("context", s.Context)
		}
	case StepOpenURL:
		o.Set("url", s.URL)
	case StepSet:
		o.Set("target", s.Target)
		if s.ValueAST != nil {
			o.Set("valueAST", s.ValueAST)
		}
	case StepReset:
		ts := make([]Value, len(s.Targets))
		for i, t := range s.Targets {
			ts[i] = t
		}
		o.Set("targets", ts)
	case StepCustomAction:
		o.Set("name", s.Name)
		p := s.Params
		if p == nil {
			p = NewObject()
		}
		o.Set("params", p)
	}
	return o
}

func (p *ActionPlan) jsonObject() *Object {
	steps := make([]Value, len(p.Steps))
	for i, s := range p.Steps {
		steps[i] = s.jsonObject()
	}
	return ObjectOf("steps", steps)
}

// MarshalJSON renders the plan in upstream's ActionPlan shape.
func (p *ActionPlan) MarshalJSON() ([]byte, error) { return AppendJSON(nil, p), nil }

// Binding marks a bindable prop given a $variable (language.md section
// 5.2): the component shows the variable's value and writes user input back
// with Runtime.SetBinding. Expr computes the stored value from `$value`.
type Binding struct {
	Target string
	Expr   *Node
}

func (b *Binding) jsonObject() *Object {
	return ObjectOf("__reactive", "assign", "target", b.Target, "expr", b.Expr)
}

// MarshalJSON renders the binding in upstream's ReactiveAssign shape.
func (b *Binding) MarshalJSON() ([]byte, error) { return AppendJSON(nil, b), nil }

func newBinding(target string) *Binding {
	return &Binding{Target: target, Expr: &Node{Kind: KStateRef, Name: "$value"}}
}
