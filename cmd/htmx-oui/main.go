// Command htmx-oui renders OpenUI Lang programs as live web pages for coding agents.
//
// See README.md and docs/adr for the design. Run `htmx-oui help` for commands.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const usage = `htmx-oui: show a person live pages written in OpenUI Lang, and read back what they
click and type.

Usage:
  htmx-oui serve [DIR]      watch DIR (default .) and serve each NAME.oui at /p/NAME
  htmx-oui check FILE       parse and validate FILE; print the result as JSON
  htmx-oui render FILE      print FILE as a full HTML page
  htmx-oui prompt           print upstream's system prompt
  htmx-oui open NAME        print the URL of page NAME on the running daemon
  htmx-oui status NAME      print what is wrong with page NAME
  htmx-oui state NAME       print the state store and form values of page NAME
  htmx-oui wait NAME        wait for the next host event on page NAME; print it
  htmx-oui events NAME      print the host events logged for page NAME
  htmx-oui patch NAME       merge statements from stdin into NAME.oui
  htmx-oui stream NAME      stream a program from stdin into NAME.oui
  htmx-oui extras [NAME]    list the extra prompts for agents, or print one
  htmx-oui version          print the version

Run htmx-oui help COMMAND (or COMMAND -h) for its flags.

FILE may be - for stdin. A file picks its library with a first line of exactly // lib: chat
(libraries: default, root Stack; chat, root Card).

The commands from open to stream talk to the daemon serving --dir (default .), found
through DIR/.htmx-oui/daemon.json. They wait up to 2s for a daemon that is starting.

Exit codes: 0 done; 1 the program has errors, the page has problems (status), or the command
failed; 2 bad usage; 3 wait timed out.
`

// commands holds each command's help: the synopsis and what it does. The flags are appended
// from the command's flag set.
var commands = map[string]string{
	"serve": `htmx-oui serve [flags] [DIR]

Watch DIR (default .) and serve each NAME.oui at /p/NAME. Refuses to start when another
daemon already serves DIR, when DIR does not exist, or when the port is in use.`,
	"check": `htmx-oui check [flags] FILE

Parse and validate FILE and print {library, errors, unresolved, orphans, incomplete} as JSON.
errors use the language spec's error shape. unresolved names references to statements that
are not defined, orphans names statements root does not reach, incomplete is true when the
program ends mid-statement; none of these render, and they are listed on stderr too.
When a daemon serves --dir, its library and widgets dirs are the defaults.
Exit 1 when errors holds an error. A warning (severity "warning": no statement named root, so
the first statement is shown) is not one.`,
	"render": `htmx-oui render [flags] FILE

Print FILE as a full HTML page after its queries settle (or --timeout passes). Errors in the
program are printed on stderr as {"errors": [...]}; they don't change the exit code, as the
page renders what it can (use check to fail on errors).`,
	"prompt": `htmx-oui prompt [flags]

Print upstream's system prompt for a library. With no flags it is upstream's prompt byte for
byte. --tool-calls, --bindings, --builtin-functions, --edit-mode and --inline-mode set
upstream's prompt options of the same names (toolCalls, bindings, builtinFunctions, editMode,
inlineMode). --dir lists the tools in DIR/tools, which also turns toolCalls on; when a daemon
serves DIR, its library, widgets dirs and --allow-exec-tools are the defaults.`,
	"open": `htmx-oui open [flags] NAME

Print the URL of page NAME, after checking that the daemon answers and has the page.`,
	"status": `htmx-oui status [flags] NAME

Print page NAME's problems as JSON: errors (parser, runtime, query and tool errors, in the
spec's shape), unresolved, orphans and incomplete (as check), libraryError, widgetsError (a
--widgets dir changed and didn't load; the page runs the widgets loaded before), render
(components that failed on the server) and client (script errors the browser reported, and the size each
chart and widget drew at). ok is false, and the exit code 1, when any of these is
present. Also: page, url, library, browsers (browser tabs connected to the page), session, gen
and sourceHash of the view reported on. That view is one with a browser connected, the most
recently used first. With no browser on the page, session is null and the file is evaluated
once: JSON tools run, executable tools don't.`,
	"state": `htmx-oui state [flags] NAME

Print the state store and form values of page NAME as JSON, from the view status reports on
(with no browser on the page, session is null and the state is the file's defaults).`,
	"wait": `htmx-oui wait [flags] NAME

Wait for a host event on page NAME (@ToAssistant, @OpenUrl, custom actions) and print it as
{seq, page, session, time, gen, sourceHash, event}. Each wait prints the first event the
waits before it have not printed, so repeated waits see every event, in order, across daemon
restarts. Delivery is at least once: an event a killed wait or a stopped daemon may not have
printed is printed again by the next wait (compare seq to skip it). --since N prints the
first event after seq N instead. Exit 3 when --timeout passes first.`,
	"events": `htmx-oui events [flags] NAME

Print the host events logged for page NAME as a JSON array (the shape wait prints). Does not
change what the next wait prints.`,
	"patch": `htmx-oui patch [flags] NAME < STATEMENTS

Merge statements from stdin into NAME.oui, which must exist: a statement replaces the one with
the same name, a new name is added, name = null deletes, and then statements root no longer
reaches are removed. The merge is written even when it has errors. Prints {page, url, library,
statements, errors, unresolved, orphans, incomplete, dropped}: the fields check prints, the
page and its URL, statements (how many the file now has) and dropped (statements from stdin
that were removed because root does not reach them). Exit 1 when the merged program has
errors.`,
	"stream": `htmx-oui stream [flags] NAME < PROGRAM

Stream a program from stdin into page NAME, creating it if needed; the page shows it as it
arrives, and end of input ends the stream and writes NAME.oui. If stream is killed before its
input ends, the page goes back to the file on disk. Prints what patch prints, without dropped;
exit 1 when the program has errors.`,
	"extras": `htmx-oui extras [NAME]

With no NAME, list the extra prompts, one per line: the name and what it helps with. With
NAME, print that prompt (markdown) on stdout. Extras are guidance for agents that use
htmx-oui as a visual scratch pad for a person; they are an htmx-oui addition with no upstream
OpenUI equivalent (docs/adr/0013-extras.md). Exit 1 when no extra has that name.`,
}

// newFlags returns a command's flag set. It prints nothing itself: parseFlags reports a bad
// flag, and -h prints the command's help.
func newFlags(cmd string) *flag.FlagSet {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

// flagArgs names the value each non-boolean flag takes, for the help.
var flagArgs = map[string]string{
	"addr": "HOST:PORT", "dir": "DIR", "library": "NAME", "widgets": "DIR", "since": "SEQ",
	"timeout": "DURATION", "mode": "MODE", "theme": "FILE",
}

// printHelp prints a command's help and its flags, written --name as the docs write them.
func printHelp(fs *flag.FlagSet, w io.Writer) {
	fmt.Fprintln(w, commands[fs.Name()])
	first := true
	fs.VisitAll(func(f *flag.Flag) {
		if first {
			fmt.Fprintln(w, "\nFlags:")
			first = false
		}
		_, use := flag.UnquoteUsage(f)
		line := "  --" + f.Name
		if arg := flagArgs[f.Name]; arg != "" {
			line += " " + arg
		}
		fmt.Fprintln(w, line)
		if def := f.DefValue; def != "" && def != "false" {
			use += fmt.Sprintf(" (default %s)", def)
		}
		fmt.Fprintln(w, "      "+use)
	})
}

// usageError is bad usage: printed with the command's synopsis, exit 2.
type usageError struct{ cmd, msg string }

func (e usageError) Error() string { return e.msg }

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "check":
		err = cmdCheck(args)
	case "render":
		err = cmdRender(args)
	case "prompt":
		err = cmdPrompt(args)
	case "open", "status", "state", "wait", "events", "patch", "stream":
		err = cmdClient(cmd, args)
	case "extras":
		err = cmdExtras(args)
	case "help", "-h", "--help":
		if len(args) == 1 && commands[args[0]] != "" {
			printHelp(commandFlags(args[0]), os.Stdout)
			return
		}
		fmt.Print(usage)
		return
	case "version", "--version":
		fmt.Println(version)
		return
	default:
		fmt.Fprintf(os.Stderr, "htmx-oui: unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err == nil {
		return
	}
	var ue usageError
	var ee exitError
	switch {
	case errors.Is(err, flag.ErrHelp):
		printHelp(commandFlags(cmd), os.Stdout)
		return
	case errors.As(err, &ee):
		os.Exit(int(ee))
	case errors.As(err, &ue):
		if ue.msg != "" {
			fmt.Fprintln(os.Stderr, "htmx-oui:", ue.msg)
		}
		fmt.Fprintf(os.Stderr, "usage: %s\n", strings.SplitN(commands[ue.cmd], "\n", 2)[0])
		os.Exit(2)
	}
	fmt.Fprintln(os.Stderr, "htmx-oui:", err)
	os.Exit(1)
}

const version = "0.1.0"

// exitError exits with a code without printing (the command already printed its output).
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit %d", int(e)) }
