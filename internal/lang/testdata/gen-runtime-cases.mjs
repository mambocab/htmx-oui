// Writes ../runtime_cases_test.go: what upstream does in the runtime scenarios that
// runtime_upstream_test.go replays on ours. Each scenario's result is JSON, keyed by name.
//
//   stale-query       lang-core's createQueryManager: a query's key changes while a fetch is in
//                     flight, changes back, the old fetch lands late, then each key is asked for
//                     again. Per step: the result, whether the query is loading, the tool calls.
//   loading-*         react-lang's Renderer (server-rendered, no tools) with a component that
//                     shows useIsQueryLoading() and useIsStreaming(), for a response and a
//                     streaming flag: plain and framed responses, a content line still streaming.
//   binding           resolveStateField's setValue for a binding with an expression and a plain one.
//   initial-state     useOpenUIState's store initialization: $-keys of initialState are passed to
//                     store.initialize, the other keys are set as form state (copied from
//                     useOpenUIState.ts, which doesn't export it), with the program's declarations.
//   field             resolveStateField for a prop that isn't bound: the stored field, else the prop.
//   set-undefined     useOpenUIState's triggerAction (copied: it isn't exported) running @Set,
//                     @Reset and @ToAssistant steps whose values are undefined: the store after
//                     each button (undefined values marked), and the event's formState as JSON.
//
// Usage, from the repository root (needs reference/node_modules):
//   node internal/lang/testdata/gen-runtime-cases.mjs
// or `go generate ./internal/lang`.
import { createRequire } from "node:module";
import fs from "node:fs";
import path from "node:path";

const here = path.dirname(new URL(import.meta.url).pathname);
const repoRoot = path.resolve(here, "../../..");
const require = createRequire(path.join(repoRoot, "reference/"));
const core = require("@openuidev/lang-core");
const React = require("react");
const { renderToString } = require("react-dom/server");
const rl = await import(require.resolve("@openuidev/react-lang"));
const { z } = require("zod");

const out = {};
const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); };

// stale-query. The tool answers "<q>#<call number>"; the second call (for "b") waits for release.
{
  const calls = [];
  let release;
  const callTool = (name, args) => {
    calls.push(args.q);
    const answer = `${args.q}#${calls.length}`;
    if (calls.length === 2) return new Promise((r) => { release = () => r(answer); });
    return Promise.resolve(answer);
  };
  const qm = core.createQueryManager({ callTool });
  const node = (q) => ({ statementId: "data", toolName: "list", args: { q }, defaults: "none", deps: null, refreshInterval: 0, complete: true });
  const steps = [];
  const record = (step) => steps.push({ step, result: qm.getResult("data"), loading: qm.getSnapshot().__openui_loading.includes("data"), calls: [...calls] });
  qm.evaluateQueries([node("a")]); await settle(); record("a");
  qm.evaluateQueries([node("b")]); await settle(); record("b, in flight");
  qm.evaluateQueries([node("a")]); await settle(); record("back to a");
  release(); await settle(); record("b lands late");
  qm.evaluateQueries([node("b")]); await settle(); record("b again");
  qm.evaluateQueries([node("a")]); await settle(); record("a again");
  out["stale-query"] = steps;
}

// loading-*: the Renderer's isQueryLoading and isStreaming.
{
  const Probe = rl.defineComponent({
    name: "Probe", description: "p", props: z.object({ t: z.any() }),
    component: () => React.createElement("span", null, JSON.stringify({ loading: rl.useIsQueryLoading(), streaming: rl.useIsStreaming() })),
  });
  const lib = rl.createLibrary({ components: [Probe], root: "Probe" });
  const q = 'root = Probe(q)\nq = Query("t", {}, 1)';
  const noQuery = 'root = Probe("x")';
  const cases = {
    "loading-plain-streaming": [q, true],
    "loading-plain-done": [q, false],
    "loading-framed-streaming": ["]]>openui:content\n" + q, true],
    "loading-framed-no-query": ["]]>openui:content\n" + noQuery, true],
    "loading-framed-done": ["]]>openui:content\n" + q, false],
    "loading-framed-end-streaming": ["]]>openui:content\n" + q + "\n]]>openui:end\n", true],
    "loading-content-line-streaming": [q + "\n]]>openui:content", true],
    "loading-content-line-attrs-streaming": [q + "\n]]>openui:content?library=x", true],
    "loading-content-line-newline-streaming": [q + "\n]]>openui:content\n", true],
  };
  for (const [name, [response, isStreaming]] of Object.entries(cases)) {
    const html = renderToString(React.createElement(rl.Renderer, { response, library: lib, isStreaming }));
    const m = /<span>(.*?)<\/span>/.exec(html);
    // Nothing renders when the program isn't ready (a bundle still streaming).
    out[name] = { response, isStreaming, ...(m ? JSON.parse(m[1].replace(/&quot;/g, '"')) : { rendered: false }) };
  }
}

// The default library's parse and evaluation, as lang-diff's eval mode.
const lib = require("@openuidev/react-ui/genui-lib").openuiLibrary;
const schema = lib.toJSONSchema();
function evaluated(src, store) {
  const r = core.createParser(schema, lib.root).parse(src);
  store.initialize(r.stateDeclarations ?? {}, {});
  const ctx = { getState: (n) => store.get(n), resolveRef: () => null, functions: {}, actions: schema.actions };
  return { root: core.evaluateRoot(r, { ctx, library: lib, store, errors: [] }), ctx };
}

// binding
{
  const store = core.createStore();
  const src = '$x = ""\n$y = "start"\nroot = Stack([Input("a", "A", "text", {}, $x = $value + "!"), Input("b", "B", "text", {}, $y)])';
  const { root, ctx } = evaluated(src, store);
  const [a, b] = root.props.children;
  const field = (el) => core.resolveStateField(el.props.name, el.props.value, store, ctx, () => undefined, () => {});
  const steps = [];
  const fa = field(a), fb = field(b);
  steps.push({ x: store.get("$x"), y: store.get("$y"), a: fa.value, b: fb.value, reactive: [fa.isReactive, fb.isReactive] });
  fa.setValue("hi");
  fb.setValue("typed");
  steps.push({ x: store.get("$x"), y: store.get("$y"), a: field(a).value, b: field(b).value });
  fa.setValue(3);
  fb.setValue(null);
  steps.push({ x: store.get("$x"), y: store.get("$y") });
  out.binding = { src, steps };
}

// initial-state: the split from useOpenUIState.ts ("Initialize Store").
{
  const src = '$a = 1\n$c = "default"\nroot = Stack([TextContent($a)])';
  const initialState = { $a: 5, $b: "extra", f: { email: { value: "x@y.z", componentType: "input" } }, "": "empty key", plain: 7 };
  const store = core.createStore();
  const r = core.createParser(schema, lib.root).parse(src);
  const bindingDefaults = {};
  for (const [key, value] of Object.entries(initialState)) {
    if (key.startsWith("$")) bindingDefaults[key] = value;
    else store.set(key, value);
  }
  store.initialize(r.stateDeclarations ?? {}, bindingDefaults);
  out["initial-state"] = { src, initialState, state: store.getSnapshot() };
}

// field: a prop that isn't a binding reads the stored field (?? the prop).
{
  const cases = [];
  for (const stored of [undefined, null, "", "typed", 0]) {
    const f = core.resolveStateField("n", "prop", null, null, () => stored, () => {});
    cases.push({ stored: stored === undefined ? "(none)" : stored, value: f.value, reactive: f.isReactive });
  }
  out.field = cases;
}

// set-undefined: the Set, Reset and ToAssistant cases of triggerAction in useOpenUIState.ts.
{
  const src = [
    '$x = 1', '$y = 2', '$d = {}.a', '$o = {a: 1}',
    'root = Stack([Button("x", Action([@Set($x, $missing)])), Button("y", Action([@Set($y, {}.a)])), ' +
      'Button("d", Action([@Set($d, 5), @Reset($d)])), Button("o", Action([@Set($o, {a: [1][5], b: [[1][5]]}), @ToAssistant("go", {}.a)]))])',
  ].join("\n");
  const store = core.createStore();
  const r = core.createParser(schema, lib.root).parse(src);
  store.initialize(r.stateDeclarations ?? {}, {});
  const unwrap = (v) => (v && typeof v === "object" && !Array.isArray(v) && "value" in v ? v.value : v);
  const ctx = { getState: (n) => unwrap(store.get(n)), resolveRef: () => null, functions: {}, actions: schema.actions };
  const root = core.evaluateRoot(r, { ctx, library: lib, store, errors: [] });
  const marked = (o) => Object.fromEntries(Object.entries(o).map(([k, v]) => [k, v === undefined ? "(undefined)" : v]));
  const steps = [{ declared: marked(r.stateDeclarations), state: marked(store.getSnapshot()) }];
  for (const button of root.props.children) {
    const events = [];
    for (const step of button.props.action.steps) {
      switch (step.type) {
        case "set":
          store.set(step.target, core.evaluate(step.valueAST, ctx));
          break;
        case "reset": {
          const decls = r.stateDeclarations ?? {};
          for (const target of step.targets) store.set(target, decls[target] ?? null, { pristine: true });
          break;
        }
        case "continue_conversation":
          events.push(JSON.parse(JSON.stringify({
            type: "continue_conversation",
            params: step.context !== undefined ? { context: step.context } : {},
            humanFriendlyMessage: step.message,
            formState: store.getSnapshot(),
          })));
          break;
      }
    }
    steps.push({ button: button.props.label, state: marked(store.getSnapshot()), events });
  }
  out["set-undefined"] = { src, steps };
}

function goString(s) {
  let o = '"';
  for (const ch of s) {
    const c = ch.codePointAt(0);
    if (ch === '"' || ch === "\\") o += "\\" + ch;
    else if (ch === "\n") o += "\\n";
    else if (c >= 0x20 && c < 0x7f) o += ch;
    else o += "\\u" + c.toString(16).padStart(4, "0");
  }
  return o + '"';
}
// Raw strings where possible; a blank line between entries, so that gofmt has nothing to align.
const goLit = (s) => (/^[\x20-\x7e]*$/.test(s) && !s.includes("`") ? "`" + s + "`" : goString(s));
const lines = Object.entries(out).map(([k, v]) => `\t${goString(k)}: ${goLit(JSON.stringify(v))},`);
fs.writeFileSync(path.join(here, "../runtime_cases_test.go"), `// Code generated by testdata/gen-runtime-cases.mjs; DO NOT EDIT.
// What upstream does in the scenarios of runtime_upstream_test.go. Rerun: go generate ./internal/lang

package lang

// upstreamRuntime maps a scenario to upstream's result, as JSON.
var upstreamRuntime = map[string]string{
${lines.join("\n\n")}
}
`);
console.log(`wrote ${lines.length} scenarios`);
