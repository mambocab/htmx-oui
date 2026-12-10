package lang

// Port of the built-in registry in parser/builtins.ts (language.md sections
// 1.3, 3.4 and 6.3).

// ParamDef is one positional parameter of a component, function or action.
type ParamDef struct {
	Name     string
	Required bool
	// Default is the schema default; HasDefault distinguishes `default: null`.
	Default    Value
	HasDefault bool
	// Schema is the param's JSON Schema fragment, with data $refs inlined.
	Schema Value
}

type callKind uint8

const (
	kindFunction callKind = iota
	kindAction
)

// callDef is a call registry entry: a built-in function or action, or a
// library function or action.
type callDef struct {
	kind    callKind
	params  []ParamDef
	builtin bool // built-ins coerce their args: the runtime maps them by name, unvalidated
	lazy    bool // @Each, Action, @Run, @Set and @Reset get their args unevaluated
}

func builtinParams(names ...string) []ParamDef {
	out := make([]ParamDef, len(names))
	for i, n := range names {
		out[i] = ParamDef{Name: n}
	}
	return out
}

// builtinCalls is BUILTIN_CALLS: the base of every library's call registry.
var builtinCalls = map[string]*callDef{
	"Count":  {kind: kindFunction, params: builtinParams("array"), builtin: true},
	"First":  {kind: kindFunction, params: builtinParams("array"), builtin: true},
	"Last":   {kind: kindFunction, params: builtinParams("array"), builtin: true},
	"Sum":    {kind: kindFunction, params: builtinParams("numbers"), builtin: true},
	"Avg":    {kind: kindFunction, params: builtinParams("numbers"), builtin: true},
	"Min":    {kind: kindFunction, params: builtinParams("numbers"), builtin: true},
	"Max":    {kind: kindFunction, params: builtinParams("numbers"), builtin: true},
	"Sort":   {kind: kindFunction, params: builtinParams("array", "field", "direction"), builtin: true},
	"Filter": {kind: kindFunction, params: builtinParams("array", "field", "operator", "value"), builtin: true},
	"Round":  {kind: kindFunction, params: builtinParams("number", "decimals"), builtin: true},
	"Abs":    {kind: kindFunction, params: builtinParams("number"), builtin: true},
	"Floor":  {kind: kindFunction, params: builtinParams("number"), builtin: true},
	"Ceil":   {kind: kindFunction, params: builtinParams("number"), builtin: true},
	"Each":   {kind: kindFunction, params: builtinParams("array", "varName", "template"), builtin: true, lazy: true},

	"Run":         {kind: kindAction, params: builtinParams("ref"), builtin: true, lazy: true},
	"ToAssistant": {kind: kindAction, params: builtinParams("message", "context"), builtin: true},
	"OpenUrl":     {kind: kindAction, params: builtinParams("url"), builtin: true},
	"Set":         {kind: kindAction, params: builtinParams("variable", "value"), builtin: true, lazy: true},
	"Reset":       {kind: kindAction, params: builtinParams("variable"), builtin: true, lazy: true},
	"Action":      {kind: kindAction, params: []ParamDef{{Name: "steps", Required: true}}, builtin: true, lazy: true},
}

// isBuiltin is true for a built-in function, action, or Action (not a component).
func isBuiltin(name string) bool {
	_, ok := builtinCalls[name]
	return ok
}

// isBuiltinFunction is true for the built-in functions (BUILTINS upstream).
func isBuiltinFunction(name string) bool {
	d, ok := builtinCalls[name]
	return ok && d.kind == kindFunction
}

// isBuiltinStep is true for a built-in action or Action.
func isBuiltinStep(name string) bool {
	d, ok := builtinCalls[name]
	return ok && d.kind == kindAction
}

// isReservedCall is true for the statement-level calls Query and Mutation.
func isReservedCall(name string) bool { return name == "Query" || name == "Mutation" }

// Action step types (ACTION_STEPS upstream).
const (
	StepRun                  = "run"
	StepContinueConversation = "continue_conversation"
	StepOpenURL              = "open_url"
	StepSet                  = "set"
	StepReset                = "reset"
	StepCustomAction         = "custom_action"
)

// reservedNames are names a library must not use (section 1.3, prompt.md 3.1).
func isReservedName(name string) bool {
	return isBuiltin(name) || isReservedCall(name)
}
