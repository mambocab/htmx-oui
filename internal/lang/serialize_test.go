package lang

import (
	"regexp"
	"strings"
)

// Port of parser/serialize.ts (jsonToOpenUI): an evaluated tree back to
// OpenUI Lang text (language.md section 9.2).

var binPrecedence = map[string]int{
	"||": 2, "&&": 3, "==": 4, "!=": 4, ">": 5, "<": 5, ">=": 5, "<=": 5,
	"+": 6, "-": 6, "*": 7, "/": 7, "%": 7,
}

var identKey = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)

// serializeAST prints an expression; calls in the call registry (built-ins,
// library functions and actions, but not Action) get the @ prefix.
func serializeAST(n *Node, calls map[string]*callDef) string {
	switch n.Kind {
	case KStr:
		return JSONString(n.Str)
	case KNum:
		return FormatNumber(n.Num)
	case KBool:
		if n.Bool {
			return "true"
		}
		return "false"
	case KNull:
		return "null"
	case KPh, KStateRef, KRuntimeRef, KRef:
		return n.Name
	case KArr:
		parts := make([]string, len(n.Args))
		for i, a := range n.Args {
			parts[i] = serializeAST(a, calls)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case KObj:
		parts := make([]string, len(n.Entries))
		for i, e := range n.Entries {
			k := e.Key
			if !identKey.MatchString(k) {
				k = JSONString(k)
			}
			parts[i] = k + ": " + serializeAST(e.Value, calls)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case KBinOp:
		prec := binPrecedence[n.Op]
		return serializeOperand(n.Left, prec, calls) + " " + n.Op + " " + serializeOperand(n.Right, prec+1, calls)
	case KUnaryOp:
		return n.Op + serializeOperand(n.Left, 8, calls)
	case KTernary:
		return serializeOperand(n.Cond, 2, calls) + " ? " + serializeOperand(n.Then, 2, calls) + " : " + serializeOperand(n.Else, 2, calls)
	case KMember:
		return serializeOperand(n.Left, 9, calls) + "." + n.Name
	case KIndex:
		return serializeOperand(n.Left, 9, calls) + "[" + serializeAST(n.Right, calls) + "]"
	case KAssign:
		return n.Name + " = " + serializeAST(n.Left, calls)
	case KComp:
		parts := make([]string, len(n.Args))
		for i, a := range n.Args {
			parts[i] = serializeAST(a, calls)
		}
		args := strings.Join(parts, ", ")
		if _, ok := calls[n.Name]; ok && n.Name != "Action" {
			return "@" + n.Name + "(" + args + ")"
		}
		return n.Name + "(" + args + ")"
	case KLit:
		return serializeValue(n.Lit, nil, &stmtCollector{seen: map[string]bool{}})
	}
	return "null"
}

func serializeOperand(n *Node, min int, calls map[string]*callDef) string {
	inner := serializeAST(n, calls)
	prec := 10
	switch n.Kind {
	case KTernary:
		prec = 1
	case KBinOp:
		prec = binPrecedence[n.Op]
	case KUnaryOp:
		prec = 8
	}
	if prec < min {
		return "(" + inner + ")"
	}
	return inner
}

type stmtCollector struct {
	lib   *Library
	seen  map[string]bool
	stmts []string
	ids   []string
}

func (c *stmtCollector) register(id, text string) {
	if c.seen[id] {
		return
	}
	c.seen[id] = true
	c.ids = append(c.ids, id)
	c.stmts = append(c.stmts, text)
}

// serializeValue prints a value. Plans and bindings have no literal syntax:
// as upstream, they print as the object literals of their data shape.
func serializeValue(v Value, lib *Library, c *stmtCollector) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return JSONString(x)
	case float64:
		return FormatNumber(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case *Element:
		return serializeElementValue(x, lib, c)
	case *Node:
		return serializeAST(x, lib.getCallDefs())
	case []Value:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = serializeValue(e, lib, c)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *Object:
		return serializeObject(x, lib, c)
	case *ActionPlan:
		return serializeObject(x.jsonObject(), lib, c)
	case *Binding:
		return serializeObject(x.jsonObject(), lib, c)
	}
	return "null"
}

// serializeObject prints keys as they are, unquoted (as upstream).
func serializeObject(o *Object, lib *Library, c *stmtCollector) string {
	parts := make([]string, 0, o.Len())
	for _, k := range o.Keys() {
		parts = append(parts, k+": "+serializeValue(o.Value(k), lib, c))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// serializeElementValue prints an element with a statement as a reference,
// registering its statement (children before parents), else inline.
func serializeElementValue(el *Element, lib *Library, c *stmtCollector) string {
	if el.StatementID == "" {
		return serializeElementExpr(el, lib, c)
	}
	if !c.seen[el.StatementID] {
		expr := serializeElementExpr(el, lib, c)
		c.register(el.StatementID, el.StatementID+" = "+expr)
	}
	return el.StatementID
}

// serializeElementExpr maps named props back to positional arguments and
// drops trailing null optional arguments.
func serializeElementExpr(el *Element, lib *Library, c *stmtCollector) string {
	params, ok := lib.catalogParams(el.Type)
	if !ok {
		var args []string
		for _, k := range el.Props.Keys() {
			args = append(args, serializeValue(el.Props.Value(k), lib, c))
		}
		return el.Type + "(" + strings.Join(args, ", ") + ")"
	}
	args := make([]string, len(params))
	for i, p := range params {
		args[i] = serializeValue(el.Props.Value(p.Name), lib, c)
	}
	for len(args) > 0 && args[len(args)-1] == "null" && !params[len(args)-1].Required {
		args = args[:len(args)-1]
	}
	return el.Type + "(" + strings.Join(args, ", ") + ")"
}

// Serialize converts an evaluated tree back to OpenUI Lang text: the root
// statement, then each statement-tagged element in depth-first post-order
// (section 9.2). Elements without a statement are written inline.
func Serialize(root *Element, lib *Library) string {
	return SerializeWithState(root, lib, nil)
}

// SerializeWithState is Serialize followed by `$name = default` lines for
// each non-null state declaration.
func SerializeWithState(root *Element, lib *Library, state *Object) string {
	c := &stmtCollector{lib: lib, seen: map[string]bool{}}
	rootExpr := serializeElementExpr(root, lib, c)
	rootID := root.StatementID
	if rootID == "" {
		rootID = "root"
	}
	lines := []string{rootID + " = " + rootExpr}
	for i, id := range c.ids {
		if id != rootID {
			lines = append(lines, c.stmts[i])
		}
	}
	if state != nil {
		for _, k := range state.Keys() {
			if v := state.Value(k); v != nil {
				lines = append(lines, k+" = "+serializeValue(v, lib, c))
			}
		}
	}
	return strings.Join(lines, "\n")
}
