package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mambocab/htmx-oui/internal/libs"
	"github.com/mambocab/htmx-oui/internal/server"
	"github.com/mambocab/htmx-oui/internal/widgets"
)

// checkLibrary validates a --library value (empty is allowed: no override).
func checkLibrary(cmd, name string) error {
	if name == "" {
		return nil
	}
	if _, err := libs.Get(name); err != nil {
		return usageError{cmd: cmd, msg: fmt.Sprintf("--library %s: want %s", name, strings.Join(libs.Names, " or "))}
	}
	return nil
}

func readInput(path string) (string, error) {
	if path == "-" {
		b, err := io.ReadAll(os.Stdin)
		return string(b), err
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

func cmdCheck(args []string) error {
	fs, err := parseCommand("check", args, 1, 1)
	if err != nil {
		return err
	}
	if err := checkLibrary("check", str(fs, "library")); err != nil {
		return err
	}
	src, err := readInput(fs.Arg(0))
	if err != nil {
		return err
	}
	def, dirs := "default", dirsFlag(fs, "widgets")
	if d := daemonFor(str(fs, "dir"), isSet(fs, "dir")); d != nil {
		def = d.info.Library
		if !isSet(fs, "widgets") {
			dirs = d.info.Widgets
		}
	}
	name := str(fs, "library")
	if name == "" {
		name = libs.FromSource(src, def)
	}
	set, err := widgets.Load(dirs...)
	if err != nil {
		return err
	}
	lib, err := set.Library(name)
	if err != nil {
		return err
	}
	libErr := ""
	if str(fs, "library") == "" {
		libErr = libs.DirectiveProblem(src, def)
	}
	out, prog := server.CheckResult(src, lib, name, libErr)
	if err := printJSON(out); err != nil {
		return err
	}
	if libErr != "" {
		fmt.Fprintln(os.Stderr, "htmx-oui:", libErr)
	}
	reportNotRendered(prog.Meta.Unresolved, prog.Meta.Orphaned, nil, prog.Meta.Incomplete, len(prog.Statements) == 0)
	if server.HasError(prog.Errors()) {
		return exitError(1)
	}
	return nil
}

// reportNotRendered says on stderr which parts of a program will not render. These are not
// errors (upstream drops them while streaming), so the exit code does not change.
func reportNotRendered(unresolved, orphans, dropped []string, incomplete, empty bool) {
	if len(unresolved) > 0 {
		fmt.Fprintf(os.Stderr, "htmx-oui: not rendered, referenced but not defined: %s\n", strings.Join(unique(unresolved), ", "))
	}
	if len(orphans) > 0 {
		fmt.Fprintf(os.Stderr, "htmx-oui: not rendered, root does not reach: %s\n", strings.Join(orphans, ", "))
	}
	if len(dropped) > 0 {
		fmt.Fprintf(os.Stderr, "htmx-oui: removed by the merge, root does not reach: %s\n", strings.Join(dropped, ", "))
	}
	switch {
	case empty:
		fmt.Fprintln(os.Stderr, "htmx-oui: not rendered, the program is empty")
	case incomplete:
		fmt.Fprintln(os.Stderr, "htmx-oui: not rendered, the program ends mid-statement")
	}
}

// unique drops repeated names (unresolved lists a name each time it was met).
func unique(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// promptOptions maps prompt's flags to upstream's PromptOptions names.
var promptOptions = map[string]string{
	"tool-calls":        "toolCalls",
	"bindings":          "bindings",
	"builtin-functions": "builtinFunctions",
	"edit-mode":         "editMode",
	"inline-mode":       "inlineMode",
}

func cmdPrompt(args []string) error {
	fs, err := parseCommand("prompt", args, 0, 0)
	if err != nil {
		return err
	}
	if err := checkLibrary("prompt", str(fs, "library")); err != nil {
		return err
	}
	library, dirs, allowExec := str(fs, "library"), dirsFlag(fs, "widgets"), boolFlag(fs, "allow-exec-tools")
	dir := str(fs, "dir")
	if d := daemonFor(dir, isSet(fs, "dir")); d != nil {
		if library == "" {
			library = d.info.Library
		}
		if !isSet(fs, "widgets") {
			dirs = d.info.Widgets
		}
		if !isSet(fs, "allow-exec-tools") {
			allowExec = d.info.AllowExecTools
		}
	}
	if library == "" {
		library = "default"
	}
	set, err := widgets.Load(dirs...)
	if err != nil {
		return err
	}
	opts := map[string]any{}
	for f, o := range promptOptions {
		if isSet(fs, f) {
			opts[o] = boolFlag(fs, f)
		}
	}
	if dir != "" {
		if tools := server.ToolNames(dir, allowExec); len(tools) > 0 {
			opts["tools"] = tools
		}
	}
	p, err := set.PromptWithOptions(library, nil, opts)
	if err != nil {
		return err
	}
	fmt.Print(p)
	return nil
}
