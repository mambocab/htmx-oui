package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mambocab/htmx-oui/assets"
)

// writeFile writes name in dir and returns its path.
func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

type checkOut struct {
	Library string
	Errors  []struct {
		Code     string
		Severity string
	}
	Unresolved   []string
	Orphans      []string
	Incomplete   bool
	LibraryError string
}

func parseCheck(t *testing.T, what string, r run) checkOut {
	t.Helper()
	var c checkOut
	if err := json.Unmarshal([]byte(r.out), &c); err != nil {
		t.Fatalf("%s: check printed no JSON (exit %d): %q %s", what, r.code, r.out, r.err)
	}
	return c
}

func TestCheckCommand(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	cases := []struct {
		name, src   string
		args        []string
		code        int
		library     string
		errCodes    string // codes of errors, comma-separated
		stderr      string // a line stderr must hold
		unresolved  string
		orphans     string
		incomplete  bool
		libraryErr  bool
		stdinSource bool
	}{
		{name: "good", src: "root = Stack([TextContent(\"x\")])\n", library: "default"},
		{name: "warning only", src: "main = Stack([TextContent(\"x\")])\n", library: "default", errCodes: "no-root"},
		{name: "error", src: "root = Stack([Nope(1)])\n", code: 1, library: "default", errCodes: "unknown-component"},
		{name: "not rendered", src: "root = Stack([a, missing])\na = TextContent(\"x\")\nlost = TextContent(\"y\")\n", library: "default",
			unresolved: "missing", orphans: "lost", stderr: "htmx-oui: not rendered, referenced but not defined: missing"},
		{name: "incomplete", src: "root = Stack([TextContent(\"x\"", library: "default", incomplete: true,
			stderr: "htmx-oui: not rendered, the program ends mid-statement"},
		{name: "lib line", src: "// lib: chat\nroot = Card([CardHeader(\"x\")])\n", library: "chat"},
		{name: "--library wins", src: "root = Card([CardHeader(\"x\")])\n", args: []string{"--library", "chat"}, library: "chat"},
		{name: "unknown lib line", src: "// lib: nope\nroot = Stack([TextContent(\"x\")])\n", library: "default", libraryErr: true, stderr: "nope"},
		{name: "stdin", src: "root = Stack([TextContent(\"x\")])\n", library: "default", stdinSource: true},
	}
	for i, c := range cases {
		args := []string{"check"}
		stdin := ""
		if c.stdinSource {
			args, stdin = append(args, "-"), c.src
		} else {
			args = append(args, writeFile(t, dir, "c"+strconv.Itoa(i)+".oui", c.src))
		}
		args = append(args, c.args...)
		r := cli(t, stdin, args...)
		got := parseCheck(t, c.name, r)
		var codes []string
		for _, e := range got.Errors {
			codes = append(codes, e.Code)
		}
		switch {
		case r.code != c.code:
			t.Errorf("%s: exit %d, want %d: %s", c.name, r.code, c.code, r.out)
		case got.Library != c.library:
			t.Errorf("%s: library %q, want %q", c.name, got.Library, c.library)
		case strings.Join(codes, ",") != c.errCodes:
			t.Errorf("%s: error codes %v, want %q", c.name, codes, c.errCodes)
		case strings.Join(got.Unresolved, ",") != c.unresolved || strings.Join(got.Orphans, ",") != c.orphans:
			t.Errorf("%s: unresolved %v orphans %v, want %q %q", c.name, got.Unresolved, got.Orphans, c.unresolved, c.orphans)
		case got.Incomplete != c.incomplete:
			t.Errorf("%s: incomplete %v", c.name, got.Incomplete)
		case (got.LibraryError != "") != c.libraryErr:
			t.Errorf("%s: libraryError %q", c.name, got.LibraryError)
		case c.stderr != "" && !strings.Contains(r.err, c.stderr):
			t.Errorf("%s: stderr %q lacks %q", c.name, r.err, c.stderr)
		case c.stderr == "" && r.err != "":
			t.Errorf("%s: unexpected stderr %q", c.name, r.err)
		}
	}
	for _, bad := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"check"}, 2, "htmx-oui: missing argument\nusage: htmx-oui check [flags] FILE"},
		{[]string{"check", "a.oui", "b.oui"}, 2, "too many arguments"},
		{[]string{"check", "--library", "bogus", "x.oui"}, 2, "--library bogus: want default or chat"},
		{[]string{"check", "--nope", "x.oui"}, 2, "flag provided but not defined: --nope"},
		{[]string{"check", filepath.Join(dir, "missing.oui")}, 1, "no such file"},
	} {
		r := cli(t, "", bad.args...)
		if r.code != bad.code || !strings.Contains(r.err, bad.err) {
			t.Errorf("%v: exit %d stderr %q, want exit %d and %q", bad.args, r.code, r.err, bad.code, bad.err)
		}
	}
}

// check and prompt follow the daemon serving --dir: its library is the default (a file's
// // lib: line and --library still win), and prompt lists the tools in DIR/tools.
func TestCheckAndPromptFollowDaemon(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	card := writeFile(t, dir, "card.oui", "root = Card([CardHeader(\"x\")])\n")
	writeFile(t, dir, "tools/lookup.json", `{"x": 1}`)
	if c := parseCheck(t, "no daemon", cli(t, "", "check", card, "--dir", dir)); c.Library != "default" {
		t.Fatalf("check with no daemon: library %s", c.Library)
	}
	serveBG(t, dir, "--library", "chat")
	r := cli(t, "", "check", card, "--dir", dir)
	if c := parseCheck(t, "daemon with --library chat", r); c.Library != "chat" || r.code != 0 {
		t.Fatalf("check --dir of a daemon serving chat: library %s exit %d %s", c.Library, r.code, r.out)
	}
	stack := writeFile(t, dir, "stack.oui", "// lib: default\nroot = Stack([TextContent(\"x\")])\n")
	if c := parseCheck(t, "lib line", cli(t, "", "check", stack, "--dir", dir)); c.Library != "default" {
		t.Errorf("a // lib: default line under a chat daemon: library %s", c.Library)
	}
	if c := parseCheck(t, "--library", cli(t, "", "check", card, "--dir", dir, "--library", "default")); c.Library != "default" {
		t.Errorf("--library default under a chat daemon: library %s", c.Library)
	}

	chat, _ := assets.FS.ReadFile("upstream/prompt-chat.md")
	def, _ := assets.FS.ReadFile("upstream/prompt-default.md")
	r = cli(t, "", "prompt", "--dir", dir)
	if r.code != 0 || !strings.Contains(r.out, "lookup") || !strings.Contains(r.out, "root = Card(") {
		t.Errorf("prompt --dir of a chat daemon with tools/lookup.json: exit %d, lists lookup %v, chat examples %v",
			r.code, strings.Contains(r.out, "lookup"), strings.Contains(r.out, "root = Card("))
	}
	if r := cli(t, "", "prompt", "--library", "chat"); r.out != string(chat) {
		t.Errorf("prompt --library chat differs from upstream's prompt (%d bytes, want %d)", len(r.out), len(chat))
	}
	// Without --dir, prompt ignores the daemon serving the current directory.
	if r := cli(t, "", "prompt"); r.out != string(def) {
		t.Errorf("prompt with no flags differs from upstream's default prompt (%d bytes, want %d)", len(r.out), len(def))
	}
}

func TestPromptCommand(t *testing.T) {
	shortParallel(t)
	def, _ := assets.FS.ReadFile("upstream/prompt-default.md")
	plain := cli(t, "", "prompt")
	if plain.code != 0 || plain.out != string(def) {
		t.Fatalf("prompt: exit %d, %d bytes; want upstream's prompt (%d bytes)", plain.code, len(plain.out), len(def))
	}
	tools := cli(t, "", "prompt", "--tool-calls")
	if tools.code != 0 || tools.out == plain.out || !strings.Contains(tools.out, "Query(") {
		t.Errorf("prompt --tool-calls: exit %d, documents Query %v", tools.code, strings.Contains(tools.out, "Query("))
	}
	if r := cli(t, "", "prompt", "--tool-calls=false"); r.out != plain.out {
		t.Errorf("prompt --tool-calls=false differs from the default prompt")
	}
	if r := cli(t, "", "prompt", "extra"); r.code != 2 {
		t.Errorf("prompt with an argument: exit %d, want 2", r.code)
	}
	if r := cli(t, "", "prompt", "--library", "bogus"); r.code != 2 {
		t.Errorf("prompt --library bogus: exit %d, want 2", r.code)
	}
}

func TestRenderCommand(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	good := writeFile(t, dir, "good.oui", "root = Stack([TextContent(\"hello render\")])\n")
	r := cli(t, "", "render", good)
	if r.code != 0 || !strings.HasPrefix(r.out, "<!DOCTYPE html>") || !strings.Contains(r.out, "hello render") || r.err != "" {
		t.Fatalf("render: exit %d stderr %q, page has the text %v", r.code, r.err, strings.Contains(r.out, "hello render"))
	}
	if !strings.Contains(r.out, `src="/assets/`) {
		t.Errorf("render without --standalone loads no assets from the daemon")
	}
	st := cli(t, "", "render", "--standalone", good)
	if st.code != 0 || strings.Contains(st.out, `src="/assets/`) || !strings.Contains(st.out, "hello render") {
		t.Errorf("render --standalone: exit %d, still loads /assets/ %v", st.code, strings.Contains(st.out, `src="/assets/`))
	}
	bad := writeFile(t, dir, "bad.oui", "root = Stack([TextContent(\"still shown\"), Nope(1)])\n")
	r = cli(t, "", "render", bad)
	var errs struct{ Errors []struct{ Code string } }
	if r.code != 0 || !strings.Contains(r.out, "still shown") || json.Unmarshal([]byte(r.err), &errs) != nil || len(errs.Errors) == 0 {
		t.Errorf("render of a program with an error: exit %d (want 0), stderr %q (want {\"errors\": [...]})", r.code, r.err)
	}
	chat := cli(t, "", "render", "--library", "chat", writeFile(t, dir, "card.oui", "root = Card([CardHeader(\"in a card\")])\n"))
	if chat.code != 0 || !strings.Contains(chat.out, "in a card") || chat.err != "" {
		t.Errorf("render --library chat: exit %d stderr %q", chat.code, chat.err)
	}
	if r := cli(t, "root = Stack([TextContent(\"from stdin\")])\n", "render", "-"); r.code != 0 || !strings.Contains(r.out, "from stdin") {
		t.Errorf("render -: exit %d", r.code)
	}
}

// events and state against a daemon: no events yet, then the state of a page with no browser
// (the file's defaults), and the usage errors.
func TestEventsAndStateCommands(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	writeFile(t, dir, "p.oui", "root = Stack([TextContent(name)])\n$name = \"Ann\"\n")
	serveBG(t, dir)
	r := cli(t, "", "events", "p", "--dir", dir)
	if r.code != 0 || strings.TrimSpace(r.out) != "[]" {
		t.Fatalf("events of a page with none: exit %d %q %s", r.code, r.out, r.err)
	}
	r = cli(t, "", "events", "p", "--dir", dir, "--since", "5")
	if r.code != 0 || strings.TrimSpace(r.out) != "[]" {
		t.Errorf("events --since 5: exit %d %q", r.code, r.out)
	}
	if r := cli(t, "", "events", "p", "--dir", dir, "--since", "x"); r.code != 2 || !strings.Contains(r.err, "--since must be an event seq") {
		t.Errorf("events --since x: exit %d %q", r.code, r.err)
	}
	r = cli(t, "", "state", "p", "--dir", dir)
	var st struct {
		Page    string
		Session any
		State   map[string]any
	}
	if r.code != 0 || json.Unmarshal([]byte(r.out), &st) != nil {
		t.Fatalf("state: exit %d %q %s", r.code, r.out, r.err)
	}
	if st.Page != "p" || st.Session != nil || st.State["$name"] != "Ann" {
		t.Errorf("state of a page with no browser: %s", r.out)
	}
	for _, cmd := range []string{"events", "state"} {
		if r := cli(t, "", cmd, "nosuch", "--dir", dir); r.code != 1 || strings.TrimSpace(r.err) != "htmx-oui: no page nosuch" {
			t.Errorf("%s of a missing page: exit %d %q", cmd, r.code, r.err)
		}
		if r := cli(t, "", cmd, "--dir", dir); r.code != 2 {
			t.Errorf("%s with no page: exit %d, want 2", cmd, r.code)
		}
	}
	empty := t.TempDir()
	if r := cli(t, "", "state", "p", "--dir", empty); r.code != 1 || !strings.Contains(r.err, "no daemon serves") {
		t.Errorf("state with no daemon: exit %d %q", r.code, r.err)
	}
}

// `extras` lists the embedded prompts and prints one; an unknown name exits 1, two names 2.
func TestExtrasCommand(t *testing.T) {
	shortParallel(t)
	r := cli(t, "", "extras")
	if r.code != 0 || !strings.Contains(r.out, "zoomable-views  ") || !strings.Contains(r.out, "visualizer-pad  ") {
		t.Fatalf("extras: exit %d\n%s%s", r.code, r.out, r.err)
	}
	for _, line := range strings.Split(strings.TrimSpace(r.out), "\n") {
		name, summary, _ := strings.Cut(line, "  ")
		p := cli(t, "", "extras", name)
		if p.code != 0 || !strings.HasPrefix(p.out, "# ") || strings.Contains(p.out, "summary:") || strings.TrimSpace(summary) == "" {
			t.Errorf("extras %s: exit %d %.60q", name, p.code, p.out)
		}
	}
	if r := cli(t, "", "extras", "nope"); r.code != 1 || !strings.Contains(r.err, `no extra named "nope"`) {
		t.Errorf("extras nope: exit %d %q", r.code, r.err)
	}
	if r := cli(t, "", "extras", "a", "b"); r.code != 2 {
		t.Errorf("extras a b: exit %d", r.code)
	}
}

func TestHelpAndUsage(t *testing.T) {
	shortParallel(t)
	r := cli(t, "")
	if r.code != 2 || !strings.HasPrefix(r.err, "htmx-oui: show a person live pages") {
		t.Errorf("no command: exit %d, stderr %.60q", r.code, r.err)
	}
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		if r := cli(t, "", args...); r.code != 0 || r.out != usage {
			t.Errorf("%v: exit %d, prints the usage %v", args, r.code, r.out == usage)
		}
	}
	if r := cli(t, "", "bogus"); r.code != 2 || !strings.HasPrefix(r.err, `htmx-oui: unknown command "bogus"`) {
		t.Errorf("unknown command: exit %d %.60q", r.code, r.err)
	}
	if r := cli(t, "", "version"); r.code != 0 || strings.TrimSpace(r.out) != version {
		t.Errorf("version: exit %d %q", r.code, r.out)
	}
	// help CMD and CMD -h print the same help, with the flags written --name.
	for cmd := range commands {
		h := cli(t, "", "help", cmd)
		d := cli(t, "", cmd, "-h")
		if h.code != 0 || d.code != 0 || h.out != d.out {
			t.Errorf("help %s (exit %d) and %s -h (exit %d) differ", cmd, h.code, cmd, d.code)
		}
		if !strings.HasPrefix(h.out, commands[cmd]) {
			t.Errorf("help %s does not start with the command's help", cmd)
		}
		var b bytes.Buffer
		printHelp(commandFlags(cmd), &b)
		if b.String() != h.out {
			t.Errorf("help %s differs from printHelp", cmd)
		}
	}
	var b bytes.Buffer
	printHelp(commandFlags("wait"), &b)
	for _, want := range []string{"\nFlags:\n", "  --timeout DURATION\n", "(default 1m30s)", "  --since SEQ\n", "  --dir DIR\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("help wait lacks %q:\n%s", want, b.String())
		}
	}
	if strings.Contains(b.String(), " -dir") {
		t.Errorf("help wait writes a flag with one dash:\n%s", b.String())
	}
}

func TestParseCommand(t *testing.T) {
	cases := []struct {
		cmd      string
		args     []string
		min, max int
		pos      string // positional arguments, joined with |
		dir      string
		err      string // "" none, "help" flag.ErrHelp, else the usage message
	}{
		{"check", []string{"f.oui"}, 1, 1, "f.oui", ".", ""},
		{"check", []string{"f.oui", "--dir", "d"}, 1, 1, "f.oui", "d", ""},
		{"check", []string{"--dir=d", "f.oui"}, 1, 1, "f.oui", "d", ""},
		{"check", []string{"-dir", "d", "f.oui"}, 1, 1, "f.oui", "d", ""},
		{"check", []string{"--", "--dir"}, 1, 1, "--dir", ".", ""},
		{"check", []string{"-"}, 1, 1, "-", ".", ""},
		{"render", []string{"--standalone", "f.oui"}, 1, 1, "f.oui", "", ""},
		{"check", nil, 1, 1, "", "", "missing argument"},
		{"check", []string{"a", "b"}, 1, 1, "", "", "too many arguments"},
		{"check", []string{"--bogus", "a"}, 1, 1, "", "", "flag provided but not defined: --bogus"},
		{"wait", []string{"p", "--timeout", "soon"}, 1, 1, "", "", `invalid value "soon" for flag --timeout`},
		{"check", []string{"-h"}, 1, 1, "", "", "help"},
		{"check", []string{"f.oui", "--help"}, 1, 1, "", "", "help"},
	}
	for _, c := range cases {
		fs, err := parseCommand(c.cmd, c.args, c.min, c.max)
		var ue usageError
		switch {
		case c.err == "help":
			if !errors.Is(err, flag.ErrHelp) {
				t.Errorf("%s %v: %v, want the help", c.cmd, c.args, err)
			}
		case c.err != "":
			if !errors.As(err, &ue) || !strings.Contains(ue.msg, c.err) || ue.cmd != c.cmd {
				t.Errorf("%s %v: %#v, want a usage error %q", c.cmd, c.args, err, c.err)
			}
		case err != nil:
			t.Errorf("%s %v: %v", c.cmd, c.args, err)
		default:
			if got := strings.Join(fs.Args(), "|"); got != c.pos {
				t.Errorf("%s %v: arguments %q, want %q", c.cmd, c.args, got, c.pos)
			}
			if c.dir != "" && str(fs, "dir") != c.dir {
				t.Errorf("%s %v: --dir %q, want %q", c.cmd, c.args, str(fs, "dir"), c.dir)
			}
			if c.cmd == "render" && !boolFlag(fs, "standalone") {
				t.Errorf("%s %v: --standalone not set", c.cmd, c.args)
			}
		}
	}
}

// --widgets is repeatable: check, prompt and render take the widgets of every dir, serve
// records the list in daemon.json and check --dir follows it, and two dirs declaring the
// same widget is an error naming both files.
func TestWidgetsFlag(t *testing.T) {
	shortParallel(t)
	const gauge = `{"description": "A gauge", "props": {"type": "object", "properties": {"value": {"type": "number"}}, "required": ["value"]}}`
	a, b, dup, dir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	writeFile(t, a, "widgets/Gauge.json", gauge)
	writeFile(t, a, "widgets/Gauge.js", `OUI.widget("Gauge", {mount() {}})`)
	writeFile(t, b, "widgets/Dial.json", strings.Replace(gauge, "A gauge", "A dial", 1))
	writeFile(t, b, "widgets/Dial.js", `OUI.widget("Dial", {mount() {}})`)
	writeFile(t, dup, "widgets/Gauge.json", gauge)
	writeFile(t, dup, "widgets/Gauge.js", `OUI.widget("Gauge", {mount() {}})`)
	page := writeFile(t, dir, "p.oui", "root = Stack([Gauge(1), Dial(2)])\n")

	if r := cli(t, "", "check", page, "--widgets", a, "--widgets", b); r.code != 0 {
		t.Errorf("check with both dirs: exit %d %s", r.code, r.out)
	}
	if r := cli(t, "", "check", page, "--widgets", a); r.code != 1 || !strings.Contains(r.out, "unknown-component") {
		t.Errorf("check with one dir: exit %d, want 1 with unknown-component: %s", r.code, r.out)
	}
	if r := cli(t, "", "prompt", "--widgets", a, "--widgets", b); r.code != 0 || !strings.Contains(r.out, "Gauge(value: number) — A gauge") || !strings.Contains(r.out, "Dial(value: number) — A dial") {
		t.Errorf("prompt with both dirs: exit %d, lists both widgets: %v", r.code, strings.Contains(r.out, "Dial("))
	}
	if r := cli(t, "", "render", page, "--widgets", a, "--widgets", b); r.code != 0 || !strings.Contains(r.out, `src="/widgets/Dial.js"`) || !strings.Contains(r.out, `data-oui-widget="Gauge"`) {
		t.Errorf("render with both dirs: exit %d %s", r.code, r.err)
	}
	r := cli(t, "", "check", page, "--widgets", a, "--widgets", dup)
	if r.code != 1 || !strings.Contains(r.err, filepath.Join(a, "widgets", "Gauge.json")) || !strings.Contains(r.err, filepath.Join(dup, "widgets", "Gauge.json")) {
		t.Errorf("check with two dirs declaring Gauge: exit %d, stderr %q; want both Gauge.json files named", r.code, r.err)
	}
	if r := cli(t, "", "serve", "--addr", "127.0.0.1:0", "--widgets", a, "--widgets", dup, dir); r.code != 1 || !strings.Contains(r.err, "both declare the widget Gauge") {
		t.Errorf("serve with two dirs declaring Gauge: exit %d, stderr %q", r.code, r.err)
	}

	serveBG(t, dir, "--widgets", a, "--widgets", b)
	var info struct{ Widgets []string }
	var raw []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if raw, _ = os.ReadFile(filepath.Join(dir, ".htmx-oui", "daemon.json")); len(raw) > 0 {
			break
		}
	}
	if json.Unmarshal(raw, &info) != nil || len(info.Widgets) != 2 || info.Widgets[0] != a || info.Widgets[1] != b {
		t.Errorf("daemon.json widgets: %s", raw)
	}
	if r := cli(t, "", "check", page, "--dir", dir); r.code != 0 {
		t.Errorf("check --dir of a daemon with both dirs: exit %d %s", r.code, r.out)
	}
	if r := cli(t, "", "check", page, "--dir", dir, "--widgets", b); r.code != 1 {
		t.Errorf("check --dir with its own --widgets: exit %d, want 1 (Gauge unknown)", r.code)
	}
}

// render --mode and --theme (docs/adr/0012): light by default, the theme file's mode when
// --mode isn't given, system refused, a bad theme file refused with its reason.
func TestRenderModeAndTheme(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	page := writeFile(t, dir, "p.oui", "root = Stack([TextContent(\"x\")])\n")
	brand := writeFile(t, dir, "brand.json", `{"mode": "dark", "lightTheme": {"background": "white", "backgroundd": "x"}}`)
	for _, c := range []struct {
		args     []string
		code     int
		out, err string
	}{
		{[]string{"render", page}, 0, `<html lang="en" data-openui-theme="light" style="color-scheme: light">`, ""},
		{[]string{"render", "--mode", "dark", page}, 0, `data-openui-theme="dark"`, ""},
		{[]string{"render", "--theme", brand, page}, 0, `body { --openui-background: white; --openui-backgroundd: x; }`, `unknown key "backgroundd" (did you mean "background"?)`},
		{[]string{"render", "--theme", brand, "--mode", "light", page}, 0, `data-openui-theme="light"`, ""},
		{[]string{"render", "--mode", "system", page}, 2, "", "--mode system needs the daemon"},
		{[]string{"render", "--mode", "sepia", page}, 2, "", "--mode must be light, dark or system"},
		{[]string{"render", "--theme", page, page}, 1, "", "not a JSON object of ThemeProvider props"},
	} {
		r := cli(t, "", c.args...)
		if r.code != c.code || !strings.Contains(r.out, c.out) || !strings.Contains(r.err, c.err) {
			t.Errorf("%v: exit %d (want %d), stderr %q (want %q), stdout has %q: %v", c.args, r.code, c.code, r.err, c.err, c.out, strings.Contains(r.out, c.out))
		}
	}
}
