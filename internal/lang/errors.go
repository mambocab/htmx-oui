package lang

import (
	"fmt"
	"strings"
)

// Error codes (language.md section 8.2).
const (
	CodeUnknownComponent = "unknown-component"
	CodeMissingRequired  = "missing-required"
	CodeNullRequired     = "null-required"
	CodeTypeMismatch     = "type-mismatch"
	CodeExcessArgs       = "excess-args"
	CodeInlineReserved   = "inline-reserved"
	CodeUnknownFunction  = "unknown-function"
	CodeQueryCycle       = "query-cycle"
	CodeNoRoot           = "no-root"
	CodeParseFailed      = "parse-failed"
	CodeParseException   = "parse-exception"
	CodeRuntimeError     = "runtime-error"
	CodeRenderError      = "render-error"
	CodeToolNotFound     = "tool-not-found"
	CodeToolError        = "tool-error"
	CodeMCPError         = "mcp-error"
)

// Error sources.
const (
	SourceParser   = "parser"
	SourceRuntime  = "runtime"
	SourceQuery    = "query"
	SourceMutation = "mutation"
)

// Error is the wire error object of language.md section 8.3. Its JSON uses
// the spec's field names; empty fields are omitted.
type Error struct {
	Source      string `json:"source"`
	Code        string `json:"code"`
	Message     string `json:"message"`
	StatementID string `json:"statementId,omitempty"`
	Component   string `json:"component,omitempty"`
	Path        string `json:"path,omitempty"`
	ToolName    string `json:"toolName,omitempty"`
	Hint        string `json:"hint,omitempty"`
	// Severity is "warning" for an error the page renders through (the
	// non-fatal no-root), empty otherwise.
	Severity string `json:"severity,omitempty"`
}

func (e Error) Error() string { return e.Source + "/" + e.Code + ": " + e.Message }

// ValidationError is a parser error as the parse result records it
// (upstream ValidationError). Path is a JSON pointer, "" for the component.
type ValidationError struct {
	Code        string `json:"code"`
	Component   string `json:"component"`
	Path        string `json:"path"`
	Message     string `json:"message"`
	StatementID string `json:"statementId,omitempty"`
	Severity    string `json:"severity,omitempty"`
}

// issue is a structured validation issue; its message template lives in message().
type issue struct {
	code      string
	expected  string // type-mismatch
	actual    string // type-mismatch
	signature string // missing-required, null-required
	available []string
	declared  int // excess-args
	got       int
	cycle     []string // query-cycle
	reason    string   // no-root: missing | not-component | fallback
}

func (is issue) message(component, path string) string {
	sig := ""
	if is.signature != "" {
		sig = " — signature: " + is.signature
	}
	switch is.code {
	case CodeTypeMismatch:
		return fmt.Sprintf("field \"%s\" expects %s but got %s", path, is.expected, is.actual)
	case CodeMissingRequired:
		return fmt.Sprintf("missing required field \"%s\"%s", path, sig)
	case CodeNullRequired:
		return fmt.Sprintf("required field \"%s\" cannot be null%s", path, sig)
	case CodeUnknownComponent:
		avail := ""
		if len(is.available) > 0 {
			avail = ". Available components: " + strings.Join(is.available, ", ")
		}
		return fmt.Sprintf("Unknown component \"%s\" — not found in catalog or builtins%s", component, avail)
	case CodeInlineReserved:
		return component + "() must be declared as a top-level statement, not used inline as a value"
	case CodeExcessArgs:
		return fmt.Sprintf("%s takes %d arg(s), got %d (%d excess dropped)", component, is.declared, is.got, is.got-is.declared)
	case CodeUnknownFunction:
		return fmt.Sprintf("Unknown function \"@%s\": not a built-in or action step. The call evaluates to null", component)
	case CodeQueryCycle:
		return fmt.Sprintf("Queries %s read each other's results, so none of them can run first. They do not run", strings.Join(is.cycle, ", "))
	case CodeNoRoot:
		switch is.reason {
		case "not-component":
			return "root does not evaluate to a component"
		case "fallback":
			return "No root statement. Rendering the first statement that calls the root component " + component
		}
		if component != "" {
			return "No root statement, and no statement calls the root component " + component
		}
		return "No root statement"
	}
	return is.code
}

// enrich turns parser errors into wire errors with hints (upstream enrichErrors).
func enrichErrors(errs []ValidationError, lib *Library) []Error {
	out := make([]Error, 0, len(errs))
	for _, ve := range errs {
		e := Error{
			Source:      SourceParser,
			Code:        ve.Code,
			Message:     ve.Message,
			Component:   ve.Component,
			Path:        ve.Path,
			StatementID: ve.StatementID,
			Severity:    ve.Severity,
		}
		switch ve.Code {
		case CodeUnknownComponent:
			if lib != nil && len(lib.componentOrder) > 0 {
				e.Hint = "Available components: " + strings.Join(lib.componentOrder, ", ")
			}
		case CodeMissingRequired, CodeNullRequired:
			e.Hint = lib.signatureHint(ve.Component)
		case CodeInlineReserved:
			e.Hint = "Declare as a top-level statement: myVar = " + ve.Component + "(...)"
		}
		out = append(out, e)
	}
	return out
}
