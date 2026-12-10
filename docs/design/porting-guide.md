# Porting upstream components to htmx-oui

Rule: any appearance, behavior or DSL deviation from upstream is a bug. Read
docs/adr/0002, 0003, 0005, 0006 first.

## Where things are

- Upstream source: clone github.com/thesysdev/openui and check out the commit in
  `testdata/upstream-spec/UPSTREAM_COMMIT`. The packages htmx-oui follows are pinned in
  `assets/upstream/VERSIONS.json`, and their published builds are in `reference/node_modules`
  after `npm ci`. Component source is under `packages/react-ui/src`:
  - `genui-lib/<Name>/index.tsx` + `schema.ts`: the library component (props → React tree).
  - `components/<Name>/`: the presentational React components and their SCSS.
  - `genui-lib/openuiLibrary.tsx`, `genui-lib/openuiChatLibrary.tsx`: what each library registers.
    The chat library redefines Card, Tabs/TabItem, Accordion/AccordionItem, Carousel,
    SectionBlock/SectionItem with different schemas but (mostly) the same renderers.
- react-lang hooks (what `Ctx` mirrors): `packages/react-lang/src/{context.ts,hooks/*}`.
- Library specs we validate against: `assets/upstream/library-{default,chat}.json`.
- Compiled upstream CSS, served unchanged: `assets/upstream/openui.css`.

## The Go side

- `internal/render/render.go`: the framework. Read it fully.
  - Register components from `init()` in the group's file `internal/render/c_<group>.go`:
    `register("", name, fn)` for both libraries, `register("default"|"chat", name, fn)` for one.
  - `Ctx` mirrors react-lang hooks: `FormName`, `Streaming`, `QueryLoading`, `StateField` +
    `SetStateField` (useStateField), `FieldValue`/`SetFieldValue`, `SetDefaultValue`,
    `Validation`/`RegisterValidation`/`ValidateField`/`ValidateForm`/`ClearFieldError`/
    `FieldError` (useFormValidation; `Validation()` is true inside a Form), `TriggerAction`,
    `Render` (renderNode), `With`/`Value` (React context), `Child` (scoped ids), `ID` (stable
    DOM ids instead of React useId), `UIState`/`UIKey` (client-local state that upstream keeps
    in useState), `Text` (upstream text pipeline, see below).
  - Event handlers: `id := c.On(purpose, kind, func(ev render.Event){...})` then
    `render.Bind(el, id, triggers...)`. The handler runs on the server with the session
    locked; after it, the page re-renders and morphs. `ev.Value` is the posted value: the
    element's value for inputs/textarea/select, "true"/"false" for checkbox/radio inputs, or
    whatever a behavior sent (`OUI.send(el, kind, value, data)`; prefix a JSON value with `j:`
    to get a parsed lang value). `ev.Data` is a string map a behavior can send.
  - Handlers close over `c`; that's fine (the host is the session).
- `internal/dom`: the HTML builder. `Css` takes kebab-case props. Empty values are skipped
  like React skips undefined. Order of attributes/styles doesn't matter for tests.
- Text: `c.Text(leaf, props)` runs upstream's own React leaf components inside goja on the
  server (internal/textjs; see its package doc for the leaf names: MarkDownRenderer,
  InlineMarkdownRenderer, CodeBlock, TextContent-related leaves...). Use it for anything
  upstream renders through react-markdown / react-syntax-highlighter, never reimplement
  markdown. Theme mode and citation sources (chat Card `sources`, CardSourceProvider) reach
  leaves through `c.With(render.TextEnvKey, &render.TextEnv{...})`.
- Icons: `internal/icons` (`icons.ResolveWithFallback(name, category)`, `icons.SVG(key, size,
  class)`) reproduces upstream's IconWrapper and lucide-react markup.
- JS semantics matter: `a || b` vs `a ?? b`, `props.x` being undefined vs null vs "",
  number formatting (`lang.FormatNumber`), truthiness (`lang.Truthy`).

## Client behavior (JS)

Upstream's interactive components get behavior from Radix and React state. We reproduce the
post-mount DOM on the server and add behavior in small plain JS files, the behavior scripts:
`assets/js/behaviors/<group>.js` (one per component group, all concatenated into
`/assets/js/oui-behaviors.js`). Register with `OUI.behavior(selector, el => {...})` (runs on
load and after each morph; make init idempotent, e.g. mark `el.__oui = true`). Talk to the server only via `OUI.send(el, kind, value, data)`
on an element that has `render.Bind(..., "oui-<kind>")`, or by native events that the element's
htmx trigger listens to. Keep JS small; no frameworks; no external code (CSP: same origin only).

Client-only state (selected tab, open accordion items, popover open, slider drag, pagination,
copy feedback): keep it in the DOM/JS like upstream keeps it in React state. If a server
re-render must not reset it, either report it with `OUI.send(el, "ui", null, {key: value})`
(it's then readable with `c.UIState(purpose)` using `c.UIKey(purpose)` as the key) or make
the morph leave it alone (oui.js has `window.OUI.preserve(oldNode, newNode)` hook you can set
carefully, and `data-oui-island` for fully client-owned subtrees). Radix ids: use `c.ID(...)`.

## Verifying

1. Write programs in `testdata/fidelity/<group>/*.oui` (first line `// lib: chat` for the chat
   library). Cover every prop, enum value, optional/missing args, streaming-irrelevant edge
   cases, long text, empty arrays, both libraries where the component differs.
2. Build: `go build -o htmx-oui ./cmd/htmx-oui` (repo root).
3. Run: `cd reference && node scripts/fidelity.mjs --bin ../htmx-oui ../testdata/fidelity/<group>`.
   It renders each program with the real upstream renderer and with ours in Chromium, diffs
   normalized DOM (sorted attrs, canonical style via cssText, React/our ids canonicalized,
   hx-*/data-oui* dropped) and pixels. Failing cases leave `.diff.txt`, `.ref.png`,
   `.ours.png`, `.diff.png` next to the program. Iterate to 0 failures.
   The oracle page in `reference/dist` is built once as the README's Development section
   shows.
4. Behavior: write Playwright scripts under `reference/scripts/interact/<group>.mjs` that drive
   the SAME interaction (click, type, keyboard, hover, focus/blur) on the upstream page
   (reference/dist/index.html, `window.renderRef(src, lib)`; host events are pushed to
   `window.__events`) and on ours served live by `./htmx-oui serve <dir> --addr 127.0.0.1:<port>`
   (events: `GET /api/events/<page>`, state: `GET /api/state/<page>`, both need header
   `X-Oui-Token` from `<dir>/.htmx-oui/daemon.json`), and compare DOM after each step, emitted
   events and state. Each script has its own default port (`--port` changes it).
5. `just pre-commit` must pass (README, Development), and `just pre-push` before a push. They
   pick checks by what changed and leave the interaction groups to CI, so also run the
   group the component belongs to (`just interact-forms`, `--only NAME` for one scenario).
