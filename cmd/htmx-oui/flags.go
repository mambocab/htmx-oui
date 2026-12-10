package main

import (
	"errors"
	"flag"
	"regexp"
	"strings"
	"time"
)

const widgetsUsage = "widgets dir (widgets/NAME.json and .js, vendor.json, vendor/LIB.js); repeat for several"

const themeUsage = `JSON file of ThemeProvider props: {"lightTheme": {...}, "darkTheme": {...}} token overrides`

// dirList is a repeatable flag: each use adds a directory.
type dirList []string

func (d *dirList) String() string { return strings.Join(*d, ",") }

func (d *dirList) Set(v string) error {
	if v == "" {
		return errors.New("empty directory")
	}
	*d = append(*d, v)
	return nil
}

func (d *dirList) Get() any { return []string(*d) }

// hostList is a repeatable --allow-host.
type hostList []string

func (h *hostList) String() string { return strings.Join(*h, ",") }

func (h *hostList) Set(v string) error {
	if v == "" || strings.ContainsAny(v, "/ ") {
		return errors.New("want HOST or HOST:PORT")
	}
	*h = append(*h, v)
	return nil
}

func (h *hostList) Get() any { return []string(*h) }

// commandFlags defines a command's flags.
func commandFlags(cmd string) *flag.FlagSet {
	fs := newFlags(cmd)
	switch cmd {
	case "serve":
		fs.String("addr", "127.0.0.1:7323", "listen address")
		fs.Var(&hostList{}, "allow-host", "also serve requests addressed to HOST or HOST:PORT (a forwarded port, a container's or another machine's name); on a non-loopback --addr, the only names other machines are served under; repeat for several")
		fs.String("library", "default", "library for files without a // lib: comment: default or chat")
		fs.Var(&dirList{}, "widgets", widgetsUsage+"; edits are loaded without a restart")
		fs.Bool("allow-exec-tools", false, "run executables in DIR/tools as Query/Mutation tools")
		fs.String("mode", "system", "color mode of the pages: light, dark, or system to follow each browser's setting")
		fs.String("theme", "", themeUsage)
	case "check":
		fs.String("library", "", "library: default or chat (default: the file's // lib: line, else the daemon's for --dir, else default)")
		fs.Var(&dirList{}, "widgets", widgetsUsage+" (default: the daemon's for --dir)")
		fs.String("dir", ".", "follow the settings of the daemon serving DIR, if one does (given explicitly, waits up to 2s for one that is starting)")
	case "render":
		fs.String("library", "", "library: default or chat; overrides the file's // lib: line (default: the line, else default)")
		fs.Bool("standalone", false, "inline CSS and JS so the page works from disk without the daemon")
		fs.Duration("timeout", 5*time.Second, "how long to wait for queries")
		fs.Var(&dirList{}, "widgets", widgetsUsage)
		fs.String("mode", "", `color mode: light or dark (default: the --theme file's "mode", else light)`)
		fs.String("theme", "", themeUsage)
	case "prompt":
		fs.String("library", "", "library: default or chat (default: the daemon's for --dir, else default)")
		fs.Var(&dirList{}, "widgets", widgetsUsage+"; adds the widgets to the prompt (default: the daemon's for --dir)")
		fs.String("dir", "", "follow the daemon serving DIR (library, widgets dirs, exec tools) and list the tools in DIR/tools; if there are any, this turns on --tool-calls")
		fs.Bool("allow-exec-tools", false, "with --dir: also list the executables in DIR/tools (default: as the daemon for --dir)")
		fs.Bool("tool-calls", false, "toolCalls: document Query, Mutation, @Run and the data workflow")
		fs.Bool("bindings", false, "bindings: document $variables, @Set, @Reset and interactive filters (default: as --tool-calls)")
		fs.Bool("builtin-functions", false, "builtinFunctions: list @Count, @Sum and the other built-in functions (default: on with --tool-calls or --bindings)")
		fs.Bool("edit-mode", false, "editMode: document edits that send only changed statements")
		fs.Bool("inline-mode", false, "inlineMode: document replies that mix text and fenced code")
	case "open", "status", "state", "events", "patch", "stream":
		fs.String("dir", ".", "directory the daemon serves")
	case "wait":
		fs.String("dir", ".", "directory the daemon serves")
		fs.Duration("timeout", 90*time.Second, "give up after this long and exit 3")
		fs.String("since", "", "print the first event after this seq instead of the one after the last wait's")
	}
	if cmd == "events" {
		fs.String("since", "", "only events after this seq")
	}
	return fs
}

func str(fs *flag.FlagSet, name string) string { return fs.Lookup(name).Value.String() }

func boolFlag(fs *flag.FlagSet, name string) bool {
	return fs.Lookup(name).Value.(flag.Getter).Get().(bool)
}

func dirsFlag(fs *flag.FlagSet, name string) []string {
	return fs.Lookup(name).Value.(flag.Getter).Get().([]string)
}

func durFlag(fs *flag.FlagSet, name string) time.Duration {
	return fs.Lookup(name).Value.(flag.Getter).Get().(time.Duration)
}

// isSet reports whether a flag was given on the command line.
func isSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// parseFlags parses args allowing flags after positional arguments
// (`serve dir --addr X` works like `serve --addr X dir`). "--" ends flags. A bad flag is a
// usageError; -h returns flag.ErrHelp.
func parseFlags(fs *flag.FlagSet, args []string) error {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		if f := fs.Lookup(name); f != nil {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	err := fs.Parse(append(flags, append([]string{"--"}, pos...)...))
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	// The flag package names flags with one dash; the docs and help use two.
	return usageError{cmd: fs.Name(), msg: oneDash.ReplaceAllString(err.Error(), "$1--$2")}
}

var oneDash = regexp.MustCompile(`(^|[: ])-([A-Za-z][\w-]*)`)

// parseCommand defines and parses a command's flags and checks its positional argument count.
func parseCommand(cmd string, args []string, minArgs, maxArgs int) (*flag.FlagSet, error) {
	fs := commandFlags(cmd)
	if err := parseFlags(fs, args); err != nil {
		return nil, err
	}
	if n := fs.NArg(); n < minArgs || n > maxArgs {
		msg := "too many arguments"
		if n < minArgs {
			msg = "missing argument"
		}
		return nil, usageError{cmd: cmd, msg: msg}
	}
	return fs, nil
}
