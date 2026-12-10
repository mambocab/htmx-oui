# htmx-oui

A clone of [Thesys OpenUI](https://github.com/thesysdev/openui) that renders OpenUI Lang as plain
server-generated HTML + upstream's CSS + [htmx](https://htmx.org), from one Go binary. It is built
for coding agents: the agent writes a `.oui` file, the human sees a live page, and the agent
learns what the human clicked.

Upstream compatibility is the goal. Any difference in appearance, behavior or language from
upstream (`@openuidev/react-ui` 0.20.3, `@openuidev/react-lang` / `lang-core` 1.3.0, OpenUI Lang
1.1) is a bug. Both upstream component libraries are supported: `default` (`openuiLibrary`,
root `Stack`) and `chat` (`openuiChatLibrary`, root `Card`).

## Quick start

Download the archive for your system from the
[releases](https://github.com/mambocab/htmx-oui/releases) and put `htmx-oui` on your PATH, or
build it with Go:

```sh
go install github.com/mambocab/htmx-oui/cmd/htmx-oui@latest   # or `go install ./cmd/htmx-oui` from a clone
mkdir pages && cd pages
cat > hello.oui <<'EOF'
root = Stack([card])
card = Card([CardHeader("Hello", "from an agent"), chart, Button("Looks good", @ToAssistant("approved"))])
chart = BarChart(["Mon", "Tue", "Wed"], [Series("Builds", [3, 7, 5])])
EOF
htmx-oui serve . &          # or in a second terminal; --addr 127.0.0.1:PORT picks another port
                            # viewing through a forwarded port or another host: --allow-host NAME[:PORT]
htmx-oui wait hello         # waits up to 90 s for the person to click; prints the event
```

`serve` logs `serving DIR at URL` and, for each page already in DIR, its URL
(`http://127.0.0.1:7323/p/hello` here). Open that in a browser and click the button. The
index at `http://127.0.0.1:7323/` lists the pages; `htmx-oui open NAME` prints the URL of a
page added later. `htmx-oui prompt` prints the language reference to give an agent.

## How an agent uses it

Commands that name a page talk to the daemon serving `--dir` (default `.`); they wait up to
2 s for a daemon that is starting, and read a file written just before them. Exit codes: 0
done; 1 the program has errors, the page has problems (`status`) or the command failed; 2 bad
usage; 3 `wait` timed out.
`htmx-oui help COMMAND` lists a command's flags.

| Want | Do |
|---|---|
| Learn the language | `htmx-oui prompt [--library chat]`: upstream's system prompt, byte for byte. Upstream's prompt options are flags: `--bindings` adds `$variables`, `@Set`, `@Reset` and the built-in functions; `--tool-calls` adds `Query`, `Mutation`, `@Run` and everything `--bindings` adds; `--edit-mode` adds the rules for patches. `--dir DIR` lists the tools in `DIR/tools` and, when there are any, turns on `--tool-calls`; when a daemon serves DIR, its library, widgets dirs and `--allow-exec-tools` become the defaults |
| Show something | write `<dir>/<name>.oui`; the page at `/p/<name>` updates live |
| Validate before showing | `htmx-oui check file.oui` (or `check -` with the program on stdin): `{library, errors, unresolved, orphans, incomplete, statements}` (`statements`: how many the program has; `libraryError` too for a `// lib:` line naming no library) with errors in the spec's error shape; exit 1 on errors. When a daemon serves `--dir` (default `.`), its library and widgets dirs are the defaults. References to undefined statements and statements root doesn't reach don't render, but they aren't errors upstream, so `check` lists them, prints them on stderr and still exits 0 |
| Edit cheaply | `htmx-oui patch <name> < patch.oui`: send only changed statements (spec section 7); `name = null` deletes one. The page must exist. The merge is written even when it has errors (exit 1). A write to the file while a patch of it runs is lost. Prints the merged program's result as `check` does, plus `page`, `url` and `dropped` (statements from the patch that the merge removed because root doesn't reach them) |
| Stream as you generate | `htmx-oui stream <name> < text`; end of input ends the stream and writes the file, even if it ends mid-statement. If `stream` is killed before its input ends, the page goes back to the file on disk. Prints what `patch` prints, without `dropped` |
| See live errors | `htmx-oui status <name>`: `errors` (parser, runtime, query and tool errors), `unresolved`, `orphans` and `incomplete` as `check` reports them, `libraryError` (a `// lib:` line naming no library), `widgetsError` (a widgets dir changed and didn't load), `render` (component panics, text/highlighting failures and timeouts) and `client` (browser script errors, and the mount status and size of each chart and widget). `ok` is false and the exit code 1 when any of these but the sizes is present. Also `library`, `browsers` (tabs connected to the page) and `theme` (`mode` as `serve --mode` chose it, `shown`: the mode the reported tab renders in, null with `system` and no tab; `file`: the `--theme` file). It reports on a tab that has the page open, else the one used last; with no browser on the page, `session` is null and the file is evaluated once, running JSON tools but not executables |
| Read the person's input | `htmx-oui state <name>`: state store and form values |
| Wait for a click | `htmx-oui wait <name> [--timeout 90s]`: the next host event (`@ToAssistant`, `@OpenUrl`, custom actions); exit 3 after the timeout (default 90 s). The daemon keeps a cursor per page in `<dir>/.htmx-oui/<name>.cursor`, so repeated `wait` calls print every event, in order, including events that arrived between calls or before a daemon restart. Delivery is at least once: after a killed `wait` or a daemon restart, the next `wait` can print an event again, so skip a `seq` already handled. `--since SEQ` prints the first event after `SEQ` |
| Event history | `htmx-oui events <name> [--since SEQ]` (doesn't move the `wait` cursor), or `<dir>/.htmx-oui/<name>.events.jsonl`: `{seq, page, session, time, gen, sourceHash, event}`. `sourceHash` is the first 12 hex digits of the SHA-256 of the program the person clicked; compare it with `status`. `gen` counts program changes within one browser tab and can't be compared across tabs |
| Data for `Query`/`Mutation` | `<dir>/tools/<tool>.json` (a static result), or executables with `serve --allow-exec-tools`. Adding, changing or removing a tool refetches the queries that use it in every open page; no reload needed |
| Export a static page | `htmx-oui render --standalone file.oui > page.html`: one file, no server; tabs, accordions, sections, carousels and table pages work, anything that needs the runtime (actions, form state, Query) shows a notice ([ADR 0011](docs/adr/0011-pane-templates.md)). `render` prints program errors on stderr and exits 0; `check` is the command that fails on them |
| Pick light or dark | `htmx-oui serve --mode light\|dark\|system` (default `system`: each page follows its browser's setting, live). `--theme FILE` changes the design tokens ([below](#theme-and-mode)). `render --standalone` takes `--mode light\|dark` (default `light`) and `--theme` |
| Add your own components | `htmx-oui serve --widgets DIR` (repeatable): widgets declared in `DIR/widgets/<Name>.json` + `.js`; `prompt`, `check` and `render` take `--widgets` too ([below](#widgets)) |

A file picks its library with a first line of exactly `// lib: chat`. One daemon serves a
directory; a second `serve` of the same directory exits and names the running one. To stop a
daemon, send its `pid` (in `<dir>/.htmx-oui/daemon.json`) SIGTERM or SIGINT.

## Skill for agents

[`skills/htmx-oui`](skills/htmx-oui/SKILL.md) is an agent skill covering the loop above: start
or find the daemon, learn the language, change a page, check it, and read the person's answers.
Its [widgets.md](skills/htmx-oui/widgets.md) covers widgets. For Claude Code,
copy the folder to `~/.claude/skills/` (or a project's `.claude/skills/`).

## Design

- **Server-side runtime.** The Go server parses, evaluates and holds state per page view. Inputs
  and clicks are htmx requests; the server answers with HTML that idiomorph morphs into place.
  File changes and query results arrive over SSE. [ADR 0002](docs/adr/0002-server-side-runtime.md)
- **Upstream's DOM and CSS.** Every component emits the same DOM as upstream's React component,
  and upstream's compiled CSS is served unchanged. Fidelity tests render each program with the
  real upstream renderer in Chromium and diff DOM and pixels. [ADR 0003](docs/adr/0003-same-dom-upstream-css.md)
- **Text through upstream's own pipeline.** Markdown, syntax highlighting and math run upstream's
  JS inside an embedded engine on the server, so no client JS is needed for text.
  [ADR 0005](docs/adr/0005-text-pipeline-in-goja.md)
- **Client JS where it's unavoidable.** Charts (they measure the page) and the behavior
  scripts for Radix-style components. [ADR 0004](docs/adr/0004-charts-client-side.md), [ADR 0006](docs/adr/0006-behaviors-script.md)
- **Security.** Loopback only, Host/Origin checks, a per-run token for the agent API, a
  per-view credential for each page, and a CSP that only allows bundled scripts and those of
  the widgets dirs named at startup. On a non-loopback `--addr`, another machine (or a
  container's published port) gets pages only under a name given with `--allow-host`, and
  anyone who reaches the port under that name can open and answer them.
  [ADR 0008](docs/adr/0008-security.md)
- **Theme and mode chosen by the host.** The daemon plays the part of an upstream app around
  the components: it picks light, dark or the browser's setting and the token overrides, as
  an app does with `useThemeModePreference` and `ThemeProvider`; documents can't.
  [ADR 0012](docs/adr/0012-theme-and-mode.md)
- **Formal model.** The browser/server/file sync protocol is model-checked in TLA+
  ([formal/](formal/)). [ADR 0009](docs/adr/0009-formal-methods.md)

All decisions: [docs/adr](docs/adr/README.md).

## Bundled browser libraries

Served from `/vendor/`: htmx, idiomorph, the htmx SSE extension, and two libraries for
widgets: Chart.js (`chart.umd.min.js`) and d3, the full v7 bundle (`d3.min.js`: zoom, brush,
drag, force, hierarchy, geo, shapes, scales, axes). Versions: `assets/vendor/VERSIONS.json`;
licenses: [`assets/NOTICE.md`](assets/NOTICE.md). Widgets (below) use them by listing the
name in `vendor.json`, or use libraries a widgets dir vendors. A `render --standalone` page
inlines the ones it uses, so it needs no network.

## Widgets

A widget is a component a page draws with a browser script, declared in a widgets dir named
when the daemon starts. It fills, as one-to-one as this design allows, the role of a component
added to an upstream library with `defineComponent` and `library.extend`: it joins the library,
the parser, validation and the generated prompt, and programs use it exactly like a built-in
(`Sparkline([3, 5, 4])` next to `BarChart(...)`). The differences: a widget is declared in JSON
instead of a zod schema, drawn by a browser script instead of a React component, and loaded
from a folder chosen at daemon start, never by a page. Its script can use any bundled library
or one the dir vendors. [ADR 0010](docs/adr/0010-widgets.md); a working example is
[`examples/widgets`](examples/widgets) with the page
[`examples/dashboard/dashboard.oui`](examples/dashboard/dashboard.oui):

```sh
htmx-oui serve examples/dashboard --widgets examples/widgets
htmx-oui prompt --widgets examples/widgets     # upstream's prompt, now listing ChartJS, Sparkline and ZoomScatter
```

```
DIR/vendor.json             {"scripts": ["chart.umd.min.js", "d3.min.js", "mylib.js"], "always": false}
DIR/vendor/mylib.js         a library the dir vendors (a copy of a third-party library)
DIR/widgets/ChartJS.json    the declaration (below)
DIR/widgets/ChartJS.js      OUI.widget("ChartJS", {mount, update, unmount})
```

`--widgets` can be given any number of times (`serve`, `check`, `prompt`, `render`). The
widgets of every dir join the library; libraries load in the order of the flags, then in each
dir's `vendor.json` order, and a library two dirs list loads once. Two dirs declaring the same
widget is an error that names both files.

`widgets/<Name>.json` is what `defineComponent` takes, with the props as JSON Schema. Abridged
from [`examples/widgets/widgets/ChartJS.json`](examples/widgets/widgets/ChartJS.json), which
has the full description, enum, `data` schema and notes:

```json
{
  "description": "A Chart.js chart. ...",
  "props": {
    "type": "object",
    "properties": {
      "type": {"type": "string", "enum": ["bar", "line", "pie"]},
      "data": {"type": "object"},
      "options": {"type": "object", "additionalProperties": {}},
      "height": {"type": "number"},
      "selected": {"type": "string", "bindable": true},
      "onSelect": {"$ref": "#/$defs/ActionExpression"}
    },
    "required": ["type", "data"]
  },
  "group": "Widgets",
  "notes": ["- a line for the prompt, under the group"],
  "slots": ["Card"]
}
```

- `properties` order is the positional order: `ChartJS("bar", data, ...)`.
- `"bindable": true` is upstream's `reactive()`: the prop prints as `$binding<T>` and takes a
  `$variable` the widget can write.
- `{"$ref": "#/$defs/ActionExpression"}` is an action prop (`@ToAssistant(...)`, `Action([...])`),
  run on the server exactly like a Button's. Other `$ref`s name the library's components.
- `group` and `notes` place the widget in the prompt (ungrouped ones go under "Other", as
  upstream). `slots` are the content-slot unions the widget joins, as in `library.extend`:
  `"Card"` adds it to the types Card's signature lists in the prompt. Without `slots` the
  widget is listed in the prompt and joins no slot, as upstream. It still validates and
  renders anywhere: slots only change what the prompt says. In the default library Stack
  takes any child already.

`widgets/<Name>.js` draws it:

```js
OUI.widget("ChartJS", {
  mount(el, props, api) { /* render into el */ },
  update(el, props, api) { /* new props: file edits, $binding changes; omit to remount */ },
  unmount(el) {},
});
```

`api.lib("Chart")` returns a library's global, `api.action("onSelect", message)` fires an
action prop (`message` is the event's `humanFriendlyMessage` only when the prop is not set; an
`@ToAssistant` plan uses its own), `api.set("selected", value)` writes a `$binding` prop,
`api.props()` returns the current props, `api.theme()` returns `{mode, tokens}` as upstream's
`useTheme()` (the mode the page shows and its theme: upstream's defaults merged with the
`--theme` file's tokens, keyed as upstream's, e.g. `tokens.textInfoPrimary`), and
`api.streaming` is true while the program streams. Action props arrive as `true` (the plan
stays on the server); bindable props arrive as their current value. When the mode changes
(`--mode system` and the OS setting switches), every mounted widget's `update` runs again with
its current props, as a component calling `useTheme()` renders again; the Sparkline and
ZoomScatter examples take their colours from `api.theme()` this way.

A page loads, after the core scripts, `oui-widgets.js`, then the `vendor.json` libraries in
order (bundled names, `chart.umd.min.js` and `d3.min.js`, else files in the dir's `vendor/`), then every
widget script, only when it uses a widget (or a `vendor.json` says `"always": true`).
Libraries are served at `/vendor/<lib>.js` and widget scripts at `/widgets/<Name>.js`; no other
file in a widgets dir is served, and a file in `vendor/` that `vendor.json` doesn't list is not
loaded. When a file edit adds the first widget (or chart) to an open page, the page adds the
same scripts without loading again, so what the person typed stays. Documents can't add
scripts (ADR 0008). Without `--widgets`, the prompt and libraries are upstream's, byte for
byte.

The daemon follows edits in every widgets dir: a changed or new widget, script, library or
`vendor.json` is loaded within about a second, with no restart, and open pages load again
with the new scripts (as a new view: what the person typed is lost). If the dirs don't load
(bad JSON, a `.json` without its `.js`, a widget two dirs declare), the daemon keeps the
widgets it had and `htmx-oui status` shows the reason as `widgetsError` until an edit fixes
it. `daemon.json` records the dirs, and `check --dir` and `prompt --dir` follow them.

## Theme and mode

As upstream, a page's colors are chosen by the app around the components, here whoever starts
the daemon. `serve --mode` takes upstream's preference values: `light` and `dark` pin the
mode (`data-openui-theme` and `color-scheme` on `<html>`, as `useThemeModePreference` writes
them); `system`, the default, follows each browser's `prefers-color-scheme`, also when the
person changes it with the page open. Markdown, code blocks and charts render in the page's
mode, as upstream's do with `ThemeProvider`'s.

`--theme FILE` takes the JSON of `ThemeProvider`'s props:

```json
{
  "lightTheme": {"interactiveAccentDefault": "oklch(0.55 0.2 145 / 1)", "radiusM": "2px",
                 "defaultChartPalette": ["#7c3aed", "#db2777", "#f59e0b"]},
  "darkTheme": {"interactiveAccentDefault": "oklch(0.7 0.18 145 / 1)"}
}
```

Keys are upstream's theme tokens (`createTheme`'s, listed in `assets/upstream/theme.json`);
each overrides `--openui-<kebab-case key>`, and the chart palettes color the charts. As in
`ThemeProvider`, `darkTheme` falls back to `lightTheme`'s overrides, `theme` is the deprecated
name of `lightTheme`, and `mode` (`light`/`dark`) applies when `--mode` isn't given.
`cssSelector` can only be `body`. Unknown keys and values that aren't strings get a warning
on stderr, as upstream's development build warns, and are used as upstream uses them; a key
that isn't letters and digits, or a value with `<`, `{`, `}` or `;`, is refused. The file is
read when the daemon starts.

## Extras

[`extras/`](extras/README.md) holds prompts for agents that use htmx-oui as a visual scratch
pad for a person: `visualizer-pad` (the working loop, and when to use built-in components, a
widget or d3) and `zoomable-views` (d3-zoom widgets that show more as items grow on screen).
The binary embeds them:

```sh
htmx-oui extras                  # list them
htmx-oui extras zoomable-views   # print one
```

They are an htmx-oui addition with no upstream equivalent, outside OpenUI compatibility, like
the CLI and widgets. [ADR 0013](docs/adr/0013-extras.md)

## Development

Every check runs through [`just`](https://github.com/casey/just) (install: `cargo install just`,
your package manager, or a release binary from GitHub; CI uses 1.43.0). Five tiers; each
prints a line per suite and a table at the end, keeps the logs of failed suites in a folder it
names, and exits 1 if any suite failed. The first three check only what changed; `just ci`
runs everything, and is what CI runs on every push; `just nightly` adds the slow variants:

| Command | Runs | Time (4 cores) |
|---|---|---|
| `just fast` | `gofmt` on the changed `.go` files, `go vet` on their packages, `node --check` on the changed `.js`/`.mjs` files | under 1 s |
| `just pre-commit` | fast, `go test -short` on the packages holding the changed files (their importers wait for pre-push), and `charts-test` and a short `lang-diff` (`--count 20`, no streaming) when the path rules below pick them | a few seconds; up to about 15 s for a change to the language or the daemon, whose own tests are the slowest |
| `just pre-push` | fast, `go test ./...`, and what the path rules pick, with `lang-diff --count 200` | under a minute |
| `just ci` | every suite on every file: all of the below, the interaction groups, fidelity at 400 px and dark, chart fidelity (light, dark, `brand.json`), `diff:charts`, edit-fuzz, lang-diff `--count 3000`, `go test -race`, longer property/fault/agent-loop seeds, `formal/check.sh` and `formal/trace-check.sh` (Java), fidelity against a live daemon, the fidelity mutants, the coverage gate, the asset regeneration diff, the typing group, the browser security checks, the fuzz targets, hostile strings, streaming cut points, the render fuzz and the latency groups | about 65 min run one after another; about 20 min on GitHub, where the groups run as parallel jobs |
| `just nightly` | ci, then fidelity in right-to-left, at device pixel ratio 2, at 150% zoom, in print media and on a phone viewport, and a 3-minute soak | about 70 min |

What changed: for `fast` and `pre-commit`, the working tree and index against `HEAD` plus
untracked files that are not ignored; for `pre-push`, also the commits not yet on the upstream
branch (from where `HEAD` left `@{upstream}`, or `origin/main` without one). With no changes a
tier says so and exits 0 at once. `--since REF` takes the changes since `REF` instead, `--all`
ignores the changes and runs everything the tier can pick, and `--dry-run` prints the changed
files and what would run (`just pre-push --dry-run`).

Go selects its own tests: `go test` caches results and reruns only the packages whose code or
test inputs changed and the packages that import them, so `pre-push` and `ci` pass every
package and the unchanged ones cost nothing. `pre-commit` narrows that to the changed files'
own packages (a file outside a Go package directory counts for the nearest one above it;
`go.mod` counts for all). `-short` cuts the slow tests to a representative part: the
property tests take every tenth repository program and 20 generated ones, the fault and
agent-loop tests one round and one or two of their variants, the text engine's fixtures one per
leaf; the timing-log test is skipped, and the slow tests that share nothing run side by side.
Without `-short` every test runs in full. From scratch, `go test -short ./...` takes about
13 s and `go test ./...` about 30 s.

The browser and Node suites are picked by path, from the table in `scripts/check.sh` (`route`;
the first match wins):

| Changed | pre-push runs |
|---|---|
| `internal/render/c_forms*.go`, `assets/js/behaviors/forms.js` (likewise `layout`, `content`, `tables`) | fidelity of `testdata/fidelity/forms` (`layout`, `content`, `tables`) |
| `internal/render/c_charts.go` | fidelity of `testdata/fidelity/charts/*-basic.oui` |
| a program under `testdata/fidelity/` | fidelity of that program, and `coverage-gate` (also in `fast`) |
| `testdata/coverage-gaps.txt`, `reference/scripts/coverage-gate.mjs` | `coverage-gate` (also in `fast`) |
| `assets/upstream/**`, `assets/vendor/**`, `reference/package*.json`, `gen-assets.mjs`, `gen-icons.mjs` | `assets-regen`, `coverage-gate` and the smoke set |
| `internal/lang/**`, `reference/scripts/lang-diff/**` | `lang-diff` (pre-commit: the short one) and the smoke set |
| `assets/js/charts-src/**`, `assets/js/charts.js`, the chart test scripts | `charts-test` (pre-commit too); chart fidelity only in `ci` |
| `internal/widgets/**`, `internal/render/c_widget.go`, `assets/js/oui-widgets.js`, `examples/widgets/**` | `widgets-check` |
| `cmd/htmx-oui/**`, `skills/**`, `extras/**` | `agent-loop` |
| `assets/js/oui.js` | `interact-client`, `security-browser` and the smoke set |
| `internal/server/security*.go` | `security-browser` and the smoke set |
| `*_test.go`, `*.md`, `docs/`, `formal/`, other `testdata/` and `examples/`, CI and hook files | nothing more (`go test` covers the tests) |
| anything else: `render.go`, `page.go`, CSS, `internal/server`, `internal/textjs`, `go.mod`, `reference/src`, ... | the smoke set: fidelity of `core` and `forms`, and `interact-smoke` |

`fast` runs `coverage-gate` too when a rule picks it (it takes under a second).

A changed test script picks its own suite (`reference/scripts/widgets-check.mjs` picks
`widgets-check`, `reference/scripts/interact/typing.mjs` picks `interact-typing`, and so on). The interaction groups take one to two minutes each, more than
pre-push has, so they run in `ci`; after changing a component, run its group by hand
(`just interact-forms`).

The browser suites make no outside requests: every host other than localhost fails at once,
on the upstream side and ours alike (`reference/scripts/offline.mjs`; `OUI_SHOW_BLOCKED=1` lists
what was blocked).

`just` lists every suite; run one alone, on everything, with `just fidelity` or
`just interact-forms --only tabs` (extra arguments go to the suite's command). The
interaction scripts refuse an argument they don't know and fail when they checked nothing (an
`--only` that matches no case); they share their DOM comparison (`interact/compare.mjs`) and
argument handling (`interact/harness.mjs`). `just list` shows which suites each tier runs or
can pick.
The run builds one binary into a temporary directory (`OUI_BIN=path` tests a given binary
instead) and runs up to `JOBS` suites at once (default 4; the interaction suites mostly wait,
so they share cores well). Suites that compare pixels, use most cores or depend on timing run
alone; fidelity and chart fidelity split their programs across up to 4 processes
(`OUI_SHARDS`); a sharded run fails when it compared no programs, or fewer than it was given.
`OUI_LOGS=dir` picks the log folder. Daemon suites use ports 7520-7559, 7610-7629 and
7630-7649, one each (`stream-cuts` 7610, the latency groups 7611-7612, `mode` 7532-7534,
`fidelity-live` 7630-7633, `trace-check` 7640-7644). Before running,
it checks the prerequisites the chosen suites need (Go, Node 22, `npm ci` in `reference/`,
the built reference bundle, Playwright's Chromium, Java for `formal` and `trace-check`) and
lists what is missing. A reference bundle older than what it is built from
(`reference/src/entry.jsx`, `reference/src/page.html`, the installed packages, upstream's CSS)
counts as missing: rebuild it with `just ref-bundle`. `scripts/check.sh` holds the suites and tiers; `just` is the interface.

`just install-hooks` points git at `.githooks/`: commits run `just pre-commit` and pushes run
`just pre-push` (on the working tree, not only what is staged). In an emergency, skip once with
`git commit --no-verify` or `git push --no-verify`.

CI (`.github/workflows/check.yml`) runs `just pre-push --all` on pull requests (a few minutes,
every file), `just ci` on push and by hand, and `just nightly` every night. `ci` and `nightly`
are split into groups that run as parallel jobs, `just ci --group NAME` each (`just list`
names the groups and their suites; `scripts/check.sh --groups ci` gives the job matrix, so the
two cannot drift apart): `go` (the Go suites, lang-diff, the coverage gate and the asset
diff; no browser), `fidelity`, `fidelity-more` (dark, live, hostile strings), `fuzz`
(edit-fuzz, stream cuts, render fuzz), `charts`, `charts-diff`, `interact` (the interaction,
typing, latency, widget, lifecycle, agent-loop and security groups) and `formal`; nightly adds
`variants` and `variants-more` (the fidelity variants and the soak). `just ci` locally is
still their union. The jobs share their setup (`.github/actions/setup`: Go, Node, just,
`npm ci` and `just ref-bundle`, Playwright's Chromium, and Java with the TLA+ tools for
`formal`); the longest group takes about 20 minutes on GitHub's 2-core runners, the whole run
a little more. A failed job prints the end of each failed suite's log and its diff text in
the job log (`scripts/ci-failures.sh`) and uploads the logs as an artifact.

`reference/` holds the upstream oracle and the asset generators (Node). The browser suites
need Playwright with Chromium (`npm i -g playwright && npx playwright install chromium`). Set
up once, from `reference/`:

```sh
npm ci
just ref-bundle                           # reference/dist: upstream's page, bundle and CSS
go build -o ../htmx-oui ../cmd/htmx-oui   # the binary the scripts use when run by hand
```

The suites, by their `just` names. The Node scripts run from `reference/`; those that run
htmx-oui take `--bin PATH` (default `../htmx-oui`), and those that start a daemon take
`--port N` and exit 2 when the port is taken. The seeded ones print the seed, take `--seed N`
and print the command that reproduces a failure.

- `gofmt`, `node-check`: `gofmt -l` on the `.go` files and `node --check` on the
  `.js`/`.mjs`/`.cjs` files (alone or in `ci`: every tracked file).
- `go-test-short`: `go test -short ./...` alone; in `pre-commit`, only the changed packages (see the tiers above).
- `go-vet`, `go-test`: `go vet ./...` and `go test ./...`: unit tests, the upstream
  conformance fixtures (`testdata/upstream-spec`, from upstream commit
  `testdata/upstream-spec/UPSTREAM_COMMIT`), tables generated from upstream's own code for
  evaluation, runtime and the `pattern` rule (`go generate ./internal/lang` rebuilds them;
  Node 22 and `reference/node_modules`), streaming and merge property tests, daemon fault
  tests (child daemons killed during patches, streams and waits), the agent loop without a
  browser, and the security matrix (`internal/server/testdata/security-matrix.txt`; after an
  intended change, rerun with `-update-security-matrix` and review the diff).
- `go-test-race`: `go test -race ./...` (a few minutes; the text engine's time limits are
  20 times longer under `-race`).
- `go-test-long`: the property, fault and agent-loop tests with more programs and rounds. By
  hand: `go test ./internal/lang -run Property -args -seed N -programs N`,
  `go test ./internal/server -run Fault -args -fault-seed N -fault-rounds N`,
  `go test ./cmd/htmx-oui -run AgentLoop -args -loop-seed N -loop-rounds N`.
- `fidelity`, `fidelity-smoke`, `fidelity-400`, `fidelity-dark`:
  `node scripts/fidelity.mjs ../testdata/fidelity/*` renders every program with upstream's
  React renderer and with htmx-oui in Chromium and compares the DOM (portals, focus and input
  values included), the computed style of every element over a fixed list of about 90
  properties (boxes rounded to whole pixels), the accessibility tree (`ariaSnapshot`), the
  page size and the pixels. A case also fails when our page logs a console error, a script
  error or a failed request that upstream's does not, when upstream's own files fail to load,
  or when neither side rendered anything; a run that finds fewer programs than `--min N`
  (default 1) fails. The arguments are directories (or `.oui` files); failing cases leave
  `.diff.txt` and `.diff.png` next to the program and print the command that repeats them.
  `--width` sets the viewport width (default 800). `--theme dark` (or `light`) renders
  upstream as an app that pinned the mode (`useThemeModePreference` and `<ThemeProvider
  mode>`) and ours with `render --mode`. `--live [--port N]` compares a page served by a
  running daemon instead of a `render --standalone` file. `--variant rtl|dpr2|zoom150|print|mobile`
  renders both sides right-to-left, at device pixel ratio 2, at 150% zoom, in print media, or
  in a 390 px phone viewport with touch. The smoke run covers `core` and `forms`;
  `testdata/fidelity/sweep` holds one program per component and prop group.
- `fidelity-live`, `fidelity-rtl`, `fidelity-dpr2`, `fidelity-zoom`, `fidelity-print`,
  `fidelity-mobile`: fidelity of every program with `--live` (ci) or the variant (nightly).
- `fidelity-mutants`: `fidelity-mutants.mjs` runs fidelity of `core` and `forms` against a
  binary whose output is broken on purpose (no border radius, colors 3% darker, icons faded,
  the cursor outline gone, a CSS rule missing) and fails if any mutant passes: a check that
  the comparison can still fail (about 40 s).
- `coverage-gate`: `coverage-gate.mjs` parses `testdata/fidelity` with upstream's lang-core
  and fails unless every component, prop, enum value and object key in
  `assets/upstream/library-*.json` appears in some program, except the ones listed in
  `testdata/coverage-gaps.txt` (a listed gap that is covered fails too). `--list` prints what
  is covered; under a second.
- `assets-regen`: runs `gen-assets.mjs` and `gen-icons.mjs` into a temporary folder and fails
  if the result differs from `assets/upstream` and `assets/vendor` (a few seconds).
- `interact-typing`: `interact/typing.mjs`: what a person typing does, on upstream and the
  daemon: double and triple click, caret moves, IME composition, scroll and selection kept
  across a program edit, window resizes, Ctrl+Z after fast typing while the daemon's answers
  land (about a minute).
- `security-browser`: `security-browser.mjs`: on a live page the CSP is exactly
  `script-src 'self'`, an injected inline script, `onclick`, `javascript:` link and
  other-origin script are blocked and reported, our own handlers still work, and hostile
  program strings run nothing.
- `soak`: `soak.mjs [--seconds 180] [--seed N]` edits, reloads, clicks and runs commands
  against one daemon and page, and fails if open files or threads grow by more than 8, RSS
  by more than 120 MB, DOM nodes or listeners by more than 20%, or the JS heap by more than
  8 MB.
- `go-fuzz`: `go test -fuzz` on `FuzzParse` and `FuzzStreamParse` (20 s each,
  `internal/lang`) and `FuzzRender` (30 s, `internal/server`). The seeds also run as plain
  tests in `go test`. A failure leaves its input under the package's `testdata/fuzz/`;
  `go test -run FuzzParse/NAME ./internal/lang` repeats it.
- `interact-layout`, `-content`, `-forms`, `-tables`: `node scripts/interact/<group>.mjs`
  drives the same clicks, typing and keys on upstream and on the daemon, and compares DOM,
  events and state after every step.
- `interact-forms-latency`, `interact-tables-latency`: `forms.mjs` and `tables.mjs` with
  `--latency 150`: every POST from our page waits 150 ms, while keys are typed at full speed
  (a few minutes each).
- `hostile-strings`: `hostile-strings.mjs [--only NAME] [--out DIR]` sets every string prop of
  every component to strings that try to escape their context (markup, quotes, CSS
  declarations, `url()`, `javascript:`, NUL, bidi controls) and runs fidelity on the programs
  (about 3 minutes).
- `stream-cuts`: `stream-cuts.mjs [--seed N] [--cuts N] [--at N,N]` streams every fidelity
  program into the daemon and compares with upstream at seeded cut points, with the whole text
  and after the stream ends (about a minute; prints the seed and a command for each failure).
- `render-fuzz`: `render-fuzz.mjs [--seed N] [--count N]` replaces one to three literals of
  fidelity programs with edge values or literals from other programs and runs fidelity
  without pixels (100 programs by default, about 4 minutes; `--count 300` for a longer run).
  These five suites run in `ci` only: none fits pre-push's budget.
- `go test ./internal/render` checks the date parser against V8 on 3000 strings in
  `internal/render/testdata/jsdate.json`; `TZ=America/New_York node
  scripts/gen-jsdate-fixtures.mjs [--seed N] [--count N]` regenerates them.
- `interact-client`: `client.mjs`: stale answers dropped, an island replaced rather than
  morphed, `@OpenUrl` (noopener, unsafe URLs never opened), and script errors reaching
  `status`.
- `interact-edit`: `edit.mjs` renders a program, runs some steps, then changes the program on
  both sides (a file write on the daemon) and compares DOM, portals, focus and input values;
  also a field edit whose requests fail is kept and sent again.
- `interact-panes`: `panes.mjs` holds the daemon's answers back and checks that switches
  already match upstream before the answer.
- `interact-query`, `interact-smoke`: `query.mjs` checks `Query`/`Mutation` loading states
  against upstream with slow tools.
- `interact-standalone`: `standalone.mjs` does the interaction checks against a
  `render --standalone` file (plus: no requests, no console errors).
- `interact-mode`: `mode.mjs` (three ports from `--port`) runs daemons with `--mode system`,
  `--mode dark` and `--mode system --theme testdata/theme/brand.json` against an upstream app
  using `useThemeModePreference`, and changes the browser's color scheme while the pages are
  open.
- `edit-fuzz`: `interact/edit-fuzz.mjs [--seed N] [--count N] [--pair N]`: `edit.mjs` with
  random pairs of programs and random steps.
- `widgets-check`: `widgets-check.mjs`: widgets in Chromium, with two `--widgets` dirs
  (mount, in-place update after a file edit, action and `$binding` round trips, scripts added
  to an open page, widgets dir edits without a restart, a widget both dirs declare, mode
  changes reaching `api.theme()`; the d3 example ZoomScatter: wheel zoom, drag pan, zoom kept
  across an edit, labels and taps keyed to the same on-screen size, and a `render
  --standalone` export that draws and zooms from disk with every request refused).
- `page-lifecycle`: `page-lifecycle.mjs`: what a live page does over time (chart and table
  unmount leaks, reload after a daemon restart, charts.js added to an open page without a
  page load, typed input coalesced into a few requests, eight tabs on one daemon each
  sending a click and getting a file edit).
- `agent-loop`: `agent-loop.mjs [--seed N] [--rounds N]` follows
  [SKILL.md](skills/htmx-oui/SKILL.md) with the real CLI and Chromium as the person.
- `lang-diff`, `lang-diff-long`: `node scripts/lang-diff/lang-diff.mjs [--seed N] [--count N]
  [--only parse,stream,eval,merge]` compares parsing, streaming at every prefix, evaluation
  and merge with upstream's lang-core (`--count 3000` for the long run; needs Go).
- `charts-test`, `charts-fidelity`, `charts-fidelity-dark`, `charts-fidelity-themed`,
  `charts-diff`: `npm run test:charts`, `npm run fidelity:charts`, `npm run diff:charts`:
  chart unit tests, chart fidelity against upstream, and the chart runtime against real React
  (ADR 0004; `charts-diff` takes about 15 minutes). `fidelity:charts` takes
  `--theme light|dark` and `--theme-file FILE` (a `--theme` file, given to upstream's
  `ThemeProvider` and to ours).
- `formal`: `formal/check.sh` model-checks the TLA+ models with TLC (about 4 minutes; 8 on a 2-core runner). It
  downloads the TLA+ tools and needs Java. `formal/check.sh FileSync` checks one model.
- `trace-check`: `formal/trace-check.sh` runs the daemon's tests and the agent-loop, edit,
  forms and client suites with the trace log on and checks every logged run against the
  TLA+ models (about 4 minutes, 9 on a 2-core runner; Java, and for the browser part Node and `npm ci` in
  `reference/`; `--go-only` skips the browser part; five ports from `--port N`, default
  7500). It also counts which steps of each model the traces exercised and fails when a step
  the code logs was never seen in a full run (a few rare failure steps are allowed unseen;
  `--go-only` also allows the browser-only ones). `go test ./formal/tracecheck` checks that
  the step lists match the log calls in `internal/server` and `oui.js`.

Generated assets, also from `reference/` (commit the results):

- `node scripts/gen-assets.mjs`: upstream CSS, library specs, prompts, the default theme tokens
  (`theme.json`) and `VERSIONS.json` into
  `assets/upstream`, and the bundled browser libraries into `assets/vendor`.
- `node scripts/gen-icons.mjs`: `assets/upstream/lucide.json`.
- `npm run build:ssr`: the text pipeline bundle `assets/js/ssr.js` (`npm run textjs` also
  regenerates its fixtures and checks it against upstream in Chromium).
- `npm run build:charts`: `assets/js/charts.js` from `assets/js/charts-src`.

`.github/workflows/upgrade.yml` runs weekly (and by hand): it installs the latest upstream
packages, regenerates the bundle and assets, prints what changed, and runs `go-test`,
`fidelity`, `lang-diff` and `coverage-gate` against them, so an upstream release that breaks
us shows up before anyone upgrades.

## Releasing

[GoReleaser](https://goreleaser.com/) builds the release from `.goreleaser.yaml`: binaries for
Linux, macOS and Windows on amd64 and arm64, an archive of each with the LICENSE, NOTICE.md,
README, the skill and the extras, and `checksums.txt`.

1. Set `version` in `cmd/htmx-oui/main.go` to the new version and run the full suite
   (`just ci`).
2. `goreleaser release --snapshot --clean` builds everything into `dist/` without publishing;
   try an archive.
3. Tag the commit (`git tag v0.1.0 && git push origin v0.1.0`) and run
   `GITHUB_TOKEN=... goreleaser release --clean`. It creates a draft release on
   `mambocab/htmx-oui` with the archives and checksums; publish it on GitHub.

## Known deviations

These are bugs by the rule above; they are listed so they aren't mistaken for intent.

Not listed, because they aren't deviations: htmx-oui's additions that have no upstream
equivalent and sit outside OpenUI compatibility. They add to what upstream defines and change
none of it: the daemon and CLI ([ADR 0007](docs/adr/0007-daemon-and-cli.md)), widgets
([ADR 0010](docs/adr/0010-widgets.md)) and the extras prompts
([ADR 0013](docs/adr/0013-extras.md)).

- Tab, accordion and section switches show the pane at once from a template the server sent,
  then the server renders the mount ([ADR 0011](docs/adr/0011-pane-templates.md)). A pane with
  no template (inside another inactive pane, over 64 KiB, or with text while the text engine
  is still starting) waits for the server round trip.
- Standalone exports (`render --standalone`) have no runtime: actions, `@Set`, Query/Mutation,
  form state and validation, Select, DatePicker, Slider, EditableTable and widget
  events show a notice and do nothing. An open Modal closes and a Callout dismisses locally,
  which is wrong if something else reads their binding.
- The host page sets the body font to `"Inter", sans-serif`, as the page the fidelity oracle
  renders upstream into does; upstream's library leaves the body font to the app. Inter isn't
  bundled, so pages use it only where it is installed and otherwise fall back to the browser's
  sans-serif.
- A first-line `// lib: chat` (or `// lib: default`) comment picks the library. Upstream has no
  such comment: the app picks the library, and the comment is an ordinary comment to upstream's
  parser. An unknown name is reported as `libraryError` and the daemon's `--library` (default
  `default`) is used.
- With `serve --mode system`, text leaves (Markdown, code blocks) switch one round trip after
  the colors when the browser's color scheme changes with the page open; upstream switches
  them in the same frame. Chromium sends the scheme with page requests once it has visited
  the daemon; other browsers, and a first visit, get a light first render that is redone in
  dark.
- Under a theme (`serve --mode`/`--theme`, as under upstream's `ThemeProvider`) upstream adds
  its per-instance `openui-theme-portal-…` class to portals (Modal, Select, tooltips); ours
  don't have it. It styles nothing by itself here: the tokens are on `body`, which holds the
  portals.
- SnippetCard tooltip placement is simplified.
- When an edit reorders AccordionItems after one was clicked, upstream's focus follows the
  moved item (its items are keyed by value); ours stays at the old position, because
  instance paths come from position.
- A TabItem whose value is `""` is selected for upstream's first render, so its panel keeps
  `animation-duration: 0s` until it next re-renders; ours doesn't set that style.
- When an edit changes an EditableTable that overflows its width by a few pixels but fits at
  `max-content`, upstream ends scrollable or not depending on React's scheduling; ours measures
  when the change lands and again when the table's size settles. `stream-cuts` leaves the
  scroll controls and width of such tables out of its comparison.
- Live pages share one event stream per browser through a SharedWorker (ADR 0008). Where there
  is no SharedWorker (Chrome on Android), each tab opens its own stream, so past six tabs on
  one daemon over HTTP/1.1 the later tabs wait for a free connection.
- A `pattern` rule that uses lookaround, a backreference or a count over 1000 lets every value
  pass (Go's regular expressions can't run it); upstream checks the value. Modifier groups
  (`(?i:…)`) are treated as invalid, so the value passes, as in Node 22; newer browsers
  accept them.
- The `url` rule approximates `new URL` (no IDNA or IPv4 normalization).
- `@Sort` orders strings by an approximation of `localeCompare` that covers Latin text;
  other scripts sort by code point.
- `@Round(x, d)` with a `d` that isn't a whole number can differ from upstream in the last
  place.
- Date fields format in the server's time zone.
- `/api/state` shows form values the human hasn't submitted.
- A Callout's dismiss timer restarts on re-render.
- A text leaf that always times out costs 5 s on each render (timeouts aren't cached).

## License

MIT for htmx-oui's own code ([LICENSE](LICENSE)). Third-party material and licenses: [assets/NOTICE.md](assets/NOTICE.md).
