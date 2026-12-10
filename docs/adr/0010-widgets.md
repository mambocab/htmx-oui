# 0010: Widgets from the widgets dirs named at startup

Status: Accepted

## Context

Agents showing a person a visualization sometimes need more than upstream's components: a
chart type upstream lacks, a map, a graph of nodes. That calls for bundled lightweight JS
libraries (Chart.js, for example) and a way to vendor more. One limit holds: a document can't
choose which libraries a page loads (ADR 0008), because documents must never be able to add
script.

Upstream has an answer to "my app needs a component the library doesn't have": custom
libraries. An app calls `defineComponent({name, props, description, component})` with a zod
schema and a React renderer. It then builds a library with `createLibrary` or
`library.extend({components: {add: [{component, slots}]}})`. The new component joins the
LibrarySpec, so the parser, validation and `generateSystemPrompt` know it, and `slots` adds it
to the content-slot unions of existing containers (`Card.children` and so on). This is an
addition to the language's library, not a change to the language.

htmx-oui can't take zod or React components. It renders on the server and keeps client JS
small (ADR 0002, 0004). The same need has to be met with data and plain JS.

## Decision

A **widget** is a component declared in a **widgets dir** and drawn in the browser by its own
script. Widgets dirs are named when the daemon starts (`serve --widgets DIR`, repeatable;
`check`, `prompt` and `render` take the same flag). A widget fills, as one-to-one as this
design allows, the role of a component added to an upstream library with `defineComponent` and
`library.extend`: it joins the library, the parser, validation and the generated prompt, and a
program uses it exactly like a built-in component. The differences: it is declared in JSON
instead of a zod schema, drawn by a browser script instead of a React component, and loaded
from a folder chosen at daemon start, never by a page.

Each widgets dir holds:

- `widgets/<Name>.json` plays the role of `defineComponent`: `description`, `props` as the
  JSON Schema object `toJSONSchema` writes (`properties` in positional order, `required`), and
  optional `group` + `notes` for the prompt and `slots` as in `library.extend`. Two
  annotations cover what JSON Schema can't express: `"bindable": true` on a property is
  `reactive()` (`$binding<T>`). `{"$ref": "#/$defs/ActionExpression"}` is an action prop, as
  upstream's action schema is.
- `widgets/<Name>.js` draws it in the browser: `OUI.widget(name, {mount, update?, unmount?})`.
  The `api` it receives fires action props (`api.action`, server-side TriggerAction, the same
  path as Button), writes `$binding` props (`api.set`, the useStateField path), reads the
  current props (`api.props`), reads library globals (`api.lib`) and reads the theme
  (`api.theme`, below).
- `vendor.json` lists the libraries the widgets need, in load order. A name is a bundled
  library (`chart.umd.min.js`, `d3.min.js`) or a file the dir vendors in `vendor/<lib>.js` ("vendor" keeps
  its ordinary meaning: a copy of a third-party library). A file in `vendor/` that
  `vendor.json` doesn't list is not loaded and not served: load order has to be stated
  somewhere, and the dir may hold files that aren't for the browser (sources, tests). Upstream
  has no counterpart; there the bundler loads what a component imports.

With several dirs, the widgets of all of them join the library. Libraries load in the order
of the flags, then in each dir's `vendor.json` order; a library two dirs list loads once, from
the first. Two dirs declaring the same widget name is an error that names both files: `serve`
refuses to start with it, and after a live edit `status` shows it as `widgetsError`.

The widgets are added to both libraries' LibrarySpecs (`internal/widgets.Extend`), so parsing,
validation, `check`, error hints and the prompt know them. The prompt is upstream's
`generateSystemPrompt`, run in goja (ADR 0005) on the extended spec. Signatures are built from
the JSON Schema by a Go port of lang-core's `schemaSignature`. The port reproduces every
upstream signature from upstream's JSON Schemas (a test checks this), so the signature of a
parent whose union grew is rebuilt exactly. A widget name may not be an upstream component's:
widgets add components, they don't replace upstream's.

`slots` behaves as in `library.extend`. A widget joins the content-slot unions `slots` names
(`"Card"`, `"TabItem.content"`). Without `slots` it is listed in the library and joins no
union, and an empty `slots` array is an error, both as upstream. A slot whose parent exists
only in the other library is skipped for this one, because the widgets extend both libraries.
Upstream's validator doesn't check membership of component unions, so `slots` changes the
prompt and the spec only: a widget without slots still parses, validates and renders inside
any container. With no widgets dir, or dirs without widgets, nothing changes: the prompt is the
embedded upstream prompt, byte for byte.

Rendering follows the chart islands (ADR 0004). Go emits `<div data-oui-island="widget"
data-oui-widget="Name" data-oui-props="...">` with a path-derived id and a handler binding.
`assets/js/oui-widgets.js` mounts the widget, and oui.js's island path turns morphs into
`update` calls. Action props reach the browser as `true`, and the plan stays on the server.
Bindable props carry their current value. While a program streams, the island is marked and
the server ignores actions and writes, as inputs are disabled upstream.

`api.theme()` is upstream's `useTheme()` without the portal class (ADR 0012): `{mode,
tokens}`, where `mode` is the mode the page shows (`data-openui-theme` when the host pinned
one, else the browser's `prefers-color-scheme`, as the charts read it) and `tokens` is the
theme a ThemeProvider would hold: upstream's default theme for that mode with the `--theme`
file's overrides merged on, chart palettes included. A page that can draw widgets (now or
later) carries upstream's defaults for the modes it can show in a `<script
type="application/json" id="oui-theme-defaults">`; the overrides are the `#oui-theme`
element the charts read. A component that calls `useTheme()` renders again when the mode
changes; a widget gets the same: when the mode changes, `oui-widgets.js` calls every mounted
widget's `update` with its current props (or remounts one without `update`). With `--mode
system` that happens when the OS setting switches, before the server's text re-render
arrives, as the tokens switch in CSS.

The widgets dirs alone decide the script list. A page that uses a widget (or every page, when
a `vendor.json` says `"always": true`) loads, after the core scripts: `oui-widgets.js`, then
the libraries, then every widget script. Libraries are served at `/vendor/<lib>.js` (bundled
ones first), widget scripts at `/widgets/<Name>.js`. A document decides only when the page
gets that list. The CSP stays `script-src 'self'`.

A page that loads without the list carries it in `<body data-oui-late>`, which the server
writes outside the rendered tree, next to the path of charts.js when the page has no chart.
When a render brings the first widget or chart (a file edit added it), oui.js appends those
scripts in order and mounts the islands after the last one. The page doesn't load again, so
the view, its state and what the person typed stay. A script that fails to load is a client
error in `htmx-oui status`. A widget with no registered script shows "<Name> is not available
on this page." in its place; one whose `mount` or `update` throws shows "<Name> could not be
drawn.". The cause is a client error in `status` too.

The daemon follows every widgets dir. Every 500 ms it compares the name, size and modification
time of each dir's `vendor.json`, the libraries it lists in `vendor/` and the files in
`widgets/`. When they have changed and stayed the same for one more poll, it loads the dirs
again. If the load succeeds, the new widgets replace the old ones for parsing, validation, the
prompt, `/vendor/` and `/widgets/`, every view is closed, and each open page gets a `reload`
event on its stream and loads again with the new scripts. If it fails (bad JSON, a `.json`
whose `.js` isn't written yet, a name two dirs declare), the daemon keeps what it had loaded,
logs the reason, and `status` reports it as `widgetsError` with `ok: false` until a later
change loads. At startup dirs that don't load are still an error and the daemon doesn't start.
`daemon.json` records the list of dirs, and `check --dir` and `prompt --dir` follow it.

## Alternatives

- **Bundle more charting into the built-in components.** That doesn't let anyone add a
  library, and it changes upstream components. Rejected.
- **A raw HTML/script escape hatch in documents.** This breaks ADR 0008: a document could run
  arbitrary script. Rejected.
- **Let documents name scripts (`@Use("chart.js")`).** A document would choose the scripts a
  page runs, which ADR 0008 rules out. It also needs a language change. Rejected.
- **Declare widgets in JS only (props schema inside the `.js` file).** The server and the
  prompt generator would then have to execute user JS to learn the schema. JSON keeps the
  server side declarative. Rejected.
- **Accept zod/TypeScript like upstream.** This needs a JS toolchain at startup. JSON Schema is
  what zod compiles to and what LibrarySpecs already contain. Rejected.
- **Load every library on every page.** It's simpler, but pages pay for libraries they don't
  use. It's available as `"always": true`.
- **Join every general content slot when `slots` is absent.** The first version did this, so
  the prompt showed the widget inside Card, TabItem and the rest without anyone asking.
  Upstream lists such a component and changes no signature. A widgets dir written from
  upstream's documentation would have produced a different prompt here. Rejected for
  compatibility; the examples name `"slots": ["Card"]`.
- **Read the widgets dir once; restart to pick up edits.** The first version did this. An
  agent writing a widget edits its script many times, and each edit cost a daemon restart.
  `check` and `prompt` read the dir from disk on every run, so they could disagree with a
  daemon still holding the old files. Rejected.
- **A separate theme hook (`onTheme(el, theme, api)`) instead of calling `update`.** Upstream
  has no separate path: a theme change renders the component again with the same props. One
  entry point for redraws keeps widget scripts short, and a widget that needs to know what
  changed can compare `api.theme().mode` with the mode it drew in. Rejected.
- **Read the tokens from the computed `--openui-*` properties instead of sending the
  defaults.** It costs no bytes, but CSS has no list of the keys, can't turn a property name
  back into every key, and leaves out the tokens that aren't strings (chart palettes).
  Rejected; the defaults cost about 10 KB per mode on pages that can draw widgets.
- **Load every `.js` file in the dir.** There would be no stated order, and a file that isn't
  meant for the browser would run in the page. Rejected.
- **Reload the page when a render brings an island whose script it lacks.** The first version
  did this. A reload makes a new view, so a form the person was filling in was emptied because
  the agent added a chart. Rejected.
- **One widgets dir only.** The first version took one (`--vendor`). Widgets shared between
  projects then had to be copied into each project's dir. Several dirs cost a rule for
  clashes: a duplicate widget name is an error rather than a silent override, because which
  one wins would depend on flag order. Rejected.

## Consequences

- This adds to upstream's model and doesn't deviate from it: the same language, upstream
  components untouched, and widgets mirror `library.extend`. A program that uses widgets needs
  the same widgets dirs to validate, as a custom library does upstream.
- Widgets render client-side. Fidelity tests (ADR 0003) don't cover them, because upstream has
  no counterpart to compare against.
- Widget scripts and the libraries they use run with the page's privileges (same origin, the
  session's handlers). They are trusted the way the binary is: whoever starts the daemon
  chooses the widgets dirs, and whoever can write to one of them can change what its pages
  run, without a restart. A document still can't: it can't write to the dirs, name a script or
  change the list in `data-oui-late`.
- An edit in a widgets dir closes every view, so state and typed values on open pages are
  lost, as after a restart. Adding the first widget or chart to a page by editing its `.oui`
  file loses nothing.
- A page that has no chart or widget carries the list of scripts it may add later, and oui.js
  has the code to add them.
- A view created while the daemon is loading changed widgets dirs can keep the old widgets
  until its page loads again.
