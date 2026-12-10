package lang

// Port of parser/ast.ts.

// NodeKind discriminates AST nodes.
type NodeKind uint8

// AST node kinds. They mirror upstream's `k` discriminant.
const (
	KComp       NodeKind = iota // a call: component, @function, action, Query, Mutation, Action
	KStr                        // string literal
	KNum                        // number literal
	KBool                       // boolean literal
	KNull                       // null literal
	KArr                        // array literal
	KObj                        // object literal
	KRef                        // reference to a statement
	KPh                         // placeholder for an unresolved reference
	KStateRef                   // $name
	KRuntimeRef                 // reference to a query or mutation statement
	KBinOp                      // binary operator
	KUnaryOp                    // unary operator
	KTernary                    // cond ? a : b
	KMember                     // a.field
	KIndex                      // a[i]
	KAssign                     // $name = expr (binding assignment)
	KLit                        // a pre-evaluated value (used by @Each substitution for non-data values)
)

var nodeKindNames = [...]string{"Comp", "Str", "Num", "Bool", "Null", "Arr", "Obj", "Ref", "Ph", "StateRef", "RuntimeRef", "BinOp", "UnaryOp", "Ternary", "Member", "Index", "Assign", "Lit"}

func (k NodeKind) String() string { return nodeKindNames[k] }

// Node is an AST node. Which fields are used depends on Kind:
//
//	Comp:       Name, Args, Mapped/HasMapped, Fn, ComponentID
//	Str/Num/Bool: Str/Num/Bool
//	Arr:        Args (elements)
//	Obj:        Entries
//	Ref/Ph/StateRef: Name
//	RuntimeRef: Name, RefType ("query" | "mutation")
//	BinOp:      Op, Left, Right
//	UnaryOp:    Op, Left (operand)
//	Ternary:    Cond, Then, Else
//	Member:     Left (object), Name (field)
//	Index:      Left (object), Right (index)
//	Assign:     Name (target), Left (value)
//	Lit:        Lit
//
// Nodes are immutable once built; transformations copy.
type Node struct {
	Kind NodeKind
	Name string
	Op   string
	Str  string
	Num  float64
	Bool bool
	Args []*Node
	// Entries holds object literal entries in source order (keys may repeat).
	Entries []ObjEntry
	// Mapped holds a call's arguments by param name (upstream mappedProps).
	Mapped    []NamedNode
	HasMapped bool
	// Fn is set on an @Name(...) call whose name is not a built-in or action.
	Fn bool
	// ComponentID is a component call's id: its statement's name, or "name.n"
	// for the nth call inside statement name.
	ComponentID string
	RefType     string
	Left, Right *Node
	Cond        *Node
	Then        *Node
	Else        *Node
	Lit         Value
}

// ObjEntry is one key: value pair of an object literal.
type ObjEntry struct {
	Key   string
	Value *Node
}

// NamedNode is a call argument mapped to its param name.
type NamedNode struct {
	Name string
	Node *Node
}

var nullNode = &Node{Kind: KNull}

// isRuntimeExpr reports nodes that survive materialization as AST.
func (n *Node) isRuntimeExpr() bool {
	switch n.Kind {
	case KStateRef, KRuntimeRef, KBinOp, KUnaryOp, KTernary, KMember, KIndex, KAssign:
		return true
	}
	return false
}

// walk visits n and every node below it (args, mapped args, elements, entries, operands).
func (n *Node) walk(visit func(*Node)) {
	visit(n)
	switch n.Kind {
	case KComp:
		for _, a := range n.Args {
			a.walk(visit)
		}
		for _, m := range n.Mapped {
			m.Node.walk(visit)
		}
	case KArr:
		for _, a := range n.Args {
			a.walk(visit)
		}
	case KObj:
		for _, e := range n.Entries {
			e.Value.walk(visit)
		}
	case KBinOp:
		n.Left.walk(visit)
		n.Right.walk(visit)
	case KUnaryOp, KMember, KAssign:
		n.Left.walk(visit)
	case KTernary:
		n.Cond.walk(visit)
		n.Then.walk(visit)
		n.Else.walk(visit)
	case KIndex:
		n.Left.walk(visit)
		n.Right.walk(visit)
	}
}

func (n *Node) clone() *Node {
	c := *n
	return &c
}

// toLiteralAST turns a plain value into literal nodes ({n: [1]} → Obj{n: Arr[Num 1]}).
// Elements, actions and bindings become KLit nodes holding the value.
func toLiteralAST(v Value) *Node {
	switch x := v.(type) {
	case nil:
		return nullNode
	case string:
		return &Node{Kind: KStr, Str: x}
	case float64:
		return &Node{Kind: KNum, Num: x}
	case bool:
		return &Node{Kind: KBool, Bool: x}
	case []Value:
		els := make([]*Node, len(x))
		for i, e := range x {
			els[i] = toLiteralAST(e)
		}
		return &Node{Kind: KArr, Args: els}
	case *Object:
		entries := make([]ObjEntry, 0, x.Len())
		for _, k := range x.Keys() {
			entries = append(entries, ObjEntry{k, toLiteralAST(x.m[k])})
		}
		return &Node{Kind: KObj, Entries: entries}
	case *Element, *ActionPlan, *Binding:
		return &Node{Kind: KLit, Lit: x}
	}
	return nullNode
}

// literalValue returns the plain value of a literal-only node, or ok=false
// when the node holds a reference, call or operator.
func literalValue(n *Node) (Value, bool) {
	switch n.Kind {
	case KStr:
		return n.Str, true
	case KNum:
		return n.Num, true
	case KBool:
		return n.Bool, true
	case KNull:
		return nil, true
	case KArr:
		out := make([]Value, 0, len(n.Args))
		for _, e := range n.Args {
			v, ok := literalValue(e)
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	case KObj:
		o := NewObject()
		for _, e := range n.Entries {
			v, ok := literalValue(e.Value)
			if !ok {
				return nil, false
			}
			o.Set(e.Key, v)
		}
		return o, true
	}
	return nil, false
}

// jsonObject renders the node in upstream's AST JSON shape ({"k": ...}).
func (n *Node) jsonObject() *Object {
	o := ObjectOf("k", n.Kind.String())
	nodes := func(ns []*Node) []Value {
		out := make([]Value, len(ns))
		for i, x := range ns {
			out[i] = x
		}
		return out
	}
	switch n.Kind {
	case KComp:
		o.Set("name", n.Name)
		o.Set("args", nodes(n.Args))
		if n.HasMapped {
			m := NewObject()
			for _, a := range n.Mapped {
				m.Set(a.Name, a.Node)
			}
			o.Set("mappedProps", m)
		}
		if n.Fn {
			o.Set("fn", true)
		}
	case KStr:
		o.Set("v", n.Str)
	case KNum:
		o.Set("v", n.Num)
	case KBool:
		o.Set("v", n.Bool)
	case KArr:
		o.Set("els", nodes(n.Args))
	case KObj:
		es := make([]Value, len(n.Entries))
		for i, e := range n.Entries {
			es[i] = []Value{e.Key, e.Value}
		}
		o.Set("entries", es)
	case KRef, KPh, KStateRef:
		o.Set("n", n.Name)
	case KRuntimeRef:
		o.Set("n", n.Name)
		o.Set("refType", n.RefType)
	case KBinOp:
		o.Set("op", n.Op)
		o.Set("left", n.Left)
		o.Set("right", n.Right)
	case KUnaryOp:
		o.Set("op", n.Op)
		o.Set("operand", n.Left)
	case KTernary:
		o.Set("cond", n.Cond)
		o.Set("then", n.Then)
		o.Set("else", n.Else)
	case KMember:
		o.Set("obj", n.Left)
		o.Set("field", n.Name)
	case KIndex:
		o.Set("obj", n.Left)
		o.Set("index", n.Right)
	case KAssign:
		o.Set("target", n.Name)
		o.Set("value", n.Left)
	case KLit:
		o.Set("v", n.Lit)
	}
	return o
}

// MarshalJSON renders the node in upstream's AST JSON shape.
func (n *Node) MarshalJSON() ([]byte, error) { return AppendJSON(nil, n), nil }
