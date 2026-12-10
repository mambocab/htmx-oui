// Package lang is a Go port of the OpenUI Lang 1.0 reference implementation
// (@openuidev/lang-core): the parser, the streaming parser, schema
// validation, the evaluator, and the runtime that runs state, bindings,
// forms, queries, mutations and actions. The language is specified in
// testdata/upstream-spec/language.md; the LibrarySpec and the message
// protocol in testdata/upstream-spec/prompt.md (sections 2 and 7). Where the
// spec prose and the reference code differ, the port follows the code and
// the conformance fixtures, and says so in a comment.
//
// # Libraries
//
// LoadLibrarySpec reads a LibrarySpec (or a bare library JSON Schema).
// Positional parameters follow the key order of each component's
// properties; bindable props are the ones whose signature prints
// `$binding<...>`. Library functions declared in the spec have no code:
// supply it with Library.RegisterFunction. Library actions need no code: a
// step that calls one reaches the host as an Event named after the action.
//
//	lib, err := lang.LoadLibrarySpec(specJSON)
//	lib.RegisterFunction("Upper", func(args *lang.Object) (lang.Value, error) {
//		return strings.ToUpper(lang.ToString(args.Value("text"))), nil
//	})
//
// # Parsing
//
// Parse parses a whole program. NewStreamParser parses text as it arrives:
// Push each chunk and call End when the stream finishes; the result of every
// call is a Program, and End gives the same result as Parse on the joined
// text (language.md section 4). MergeEdit merges an edit reply into a
// program (section 7). ParseMessage reads the `]]>openui:` marker lines of
// a stored message. (Upstream's serializer, which turns an evaluated tree
// back into text, is ported only for the conformance tests: serialize_test.go.)
//
// # Running a program
//
// A Runtime holds one program's state; a server keeps one per page view.
//
//	rt := lang.NewRuntime(lib, &lang.Tools{Call: callTool, Names: toolNames})
//	defer rt.Close()
//	rt.SetSource(responseText, false) // or SetProgram(lang.Parse(...), false)
//	r := rt.Evaluate()                // r.Root is the tree to render
//
// The evaluated tree holds *Element values whose Props are plain values
// (nil, bool, float64, string, []Value, *Object), nested elements,
// *ActionPlan (an action prop) and *Binding (a bindable prop given a
// $variable). A renderer:
//
//   - finds the enclosing form of each component (the library's "Form"
//     component by default, see Library.SetFormComponent and FormName);
//   - reads a bindable prop with Runtime.ResolveField and writes user input
//     with Runtime.SetField (a binding writes its $variable, anything else
//     writes a form field as {value, componentType});
//   - runs an action prop with Runtime.Dispatch, which returns the host
//     events of section 6.3 (continue_conversation, open_url, custom
//     actions). A nil action is the default: continue the conversation with
//     the label;
//   - registers field rules with Runtime.FormValidator and sets
//     DispatchOptions.Validate to check them before an action that sends;
//   - re-renders when Runtime.OnChange fires (query results arrive on other
//     goroutines) and reports Rendered.Errors, the error objects of section
//     8.3.
//
// Queries fetch in the background; Runtime.Wait blocks until none is in
// flight. Values are JSON-compatible and *Object keeps JavaScript property
// order, so JSONString and the MarshalJSON methods print what the reference
// implementation prints.
//
// # Deviations
//
// JavaScript's undefined is its own value (Undefined), distinct from null,
// with the reference's semantics. @Sort compares strings with
// Collate, an approximation of localeCompare (ICU root collation) that
// covers Latin text. The `url` validation rule approximates `new URL`, and
// `pattern` compiles the JavaScript pattern with RE2 after translating \s,
// \uXXXX and `.`; patterns RE2 cannot run (lookaround, backreferences) pass,
// as an invalid pattern does upstream. Cloud script bundles, MCP clients,
// telemetry and prompt generation are not ported.
package lang
