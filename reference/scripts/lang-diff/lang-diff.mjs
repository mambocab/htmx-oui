// Differential test of the language implementation (internal/lang) against upstream's
// @openuidev/lang-core from reference/node_modules. Generates programs from a seed, runs
// upstream in this process and ours through a small Go helper (helper/main.go), and compares:
//
//   parse   createParser().parse + enrichErrors   vs lang.Parse: errors, unresolved, orphans,
//           incomplete, statement count, root, state defaults
//   stream  createStreamingParser().push per chunk vs StreamParser.Push: the same fields after
//           every chunk (one character at a time for the repository's programs), then at the end
//   eval    evaluateRoot                           vs Runtime.Evaluate: root and runtime errors
//   merge   mergeStatements                        vs MergeEdit: a patch applied once, the same
//           patch applied again to the result, and each program merged with itself
//
// Inputs: the hand-written cases next to this file, the .oui programs under testdata/fidelity and
// examples, random edits of those, and random programs and expressions.
//
// Usage, from reference/:
//   node scripts/lang-diff/lang-diff.mjs [--seed N] [--count N] [--only parse,stream,eval,merge]
//                                        [--show N] [--helper PATH]
//   --seed    seed for the generated cases (default 1)
//   --count   generated cases per kind (default 1000; the default run is a few thousand cases)
//   --show    differences printed per mode (default 5)
//   --helper  a prebuilt helper binary (default: go build into a temporary directory)
// Exits 1 if anything differs, 2 on a bad argument.
import { createRequire } from "node:module";
import { spawn, execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import readline from "node:readline";
import * as cases from "./cases.mjs";

const modes = ["parse", "stream", "eval", "merge"];
let seed = 1, count = 1000, show = 5, helperPath = null, only = modes;
const args = process.argv.slice(2);
const usage = () => { console.error("usage: node scripts/lang-diff/lang-diff.mjs [--seed N] [--count N] [--only parse,stream,eval,merge] [--show N] [--helper PATH]"); process.exit(2); };
const intArg = (flag, v) => {
  if (v === undefined || !/^\d+$/.test(v)) { console.error(`${flag} needs a non-negative integer`); process.exit(2); }
  return Number(v);
};
for (let i = 0; i < args.length; i++) {
  const a = args[i];
  if (a === "--seed") seed = intArg(a, args[++i]);
  else if (a === "--count") count = intArg(a, args[++i]);
  else if (a === "--show") show = intArg(a, args[++i]);
  else if (a === "--helper") { helperPath = args[++i]; if (!helperPath) usage(); }
  else if (a === "--only") {
    only = (args[++i] ?? "").split(",").filter(Boolean);
    const bad = only.filter((m) => !modes.includes(m));
    if (!only.length || bad.length) { console.error(`--only takes ${modes.join(", ")}`); process.exit(2); }
  } else { console.error(`unknown argument ${a}`); usage(); }
}
const rerun = `node scripts/lang-diff/lang-diff.mjs --seed ${seed} --count ${count}`;
console.log(`seed ${seed}, count ${count}`);

// Upstream.
const require = createRequire(path.join(cases.repoRoot, "reference/"));
const core = require("@openuidev/lang-core");
const lib = require("@openuidev/react-ui/genui-lib").openuiLibrary;
const schema = lib.toJSONSchema();
const componentNames = Object.keys(lib.components);
// Upstream's evaluator warns on the console for an unknown component; the comparison covers it.
const warn = console.warn;
console.warn = (...a) => { if (!String(a[0]).startsWith("[openui] Unexpected unmapped Comp node")) warn(...a); };

function upParseResult(r) {
  return {
    errors: core.enrichErrors(r.meta.errors, schema, componentNames),
    unresolved: r.meta.unresolved, orphans: r.meta.orphaned, incomplete: r.meta.incomplete,
    statements: r.meta.statementCount, root: r.root, state: r.stateDeclarations,
  };
}
const guard = (fn) => { try { return fn(); } catch (e) { return { threw: String(e && e.stack || e) }; } };
const upstream = {
  parse: (src) => guard(() => upParseResult(core.createParser(schema, lib.root).parse(src))),
  stream: (chunks) => guard(() => {
    const sp = core.createStreamingParser(schema, lib.root);
    const steps = chunks.map((c) => upParseResult(sp.push(c)));
    steps.push(upParseResult(sp.getResult(true)));
    return steps;
  }),
  eval: (src) => guard(() => {
    const r = core.createParser(schema, lib.root).parse(src);
    const store = core.createStore();
    store.initialize(r.stateDeclarations ?? {}, {});
    const unwrap = (v) => (v && typeof v === "object" && !Array.isArray(v) && "value" in v ? v.value : v);
    const errors = [];
    // A query reads as its defaults, as upstream's query manager answers before a result arrives
    // (ours runs with no tools).
    const queries = new Map((r.queryStatements ?? []).map((q) => [q.statementId, q]));
    const ctx = {
      getState: (n) => unwrap(store.get(n)),
      resolveRef: (n) => {
        const q = queries.get(n);
        return q && q.defaultsAST ? core.evaluate(q.defaultsAST, ctx) : null;
      },
      functions: {},
      actions: schema.actions,
    };
    const root = core.evaluateRoot(r, { ctx, library: lib, store, errors });
    return { root, errors: errors.map((e) => ({ code: e.code, message: e.message, statementId: e.statementId, component: e.component, path: e.path })) };
  }),
  merge: (a, b) => guard(() => core.mergeStatements(a, b)),
};

// Ours: one helper process, one JSON request and answer per line, answered in order.
function buildHelper() {
  if (helperPath) return path.resolve(helperPath);
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "lang-diff-"));
  const bin = path.join(dir, "helper");
  execFileSync("go", ["build", "-o", bin, "./reference/scripts/lang-diff/helper"], { cwd: cases.repoRoot, stdio: "inherit" });
  process.on("exit", () => fs.rmSync(dir, { recursive: true, force: true }));
  return bin;
}
const child = spawn(buildHelper(), [], { stdio: ["pipe", "pipe", "inherit"] });
const waiting = [];
readline.createInterface({ input: child.stdout, crlfDelay: Infinity }).on("line", (line) => waiting.shift()(JSON.parse(line)));
child.on("exit", (code) => {
  if (waiting.length) { console.error(`the Go helper exited (code ${code}) with ${waiting.length} requests unanswered`); process.exit(1); }
});
const ours = (req) => new Promise((resolve) => { waiting.push(resolve); child.stdin.write(JSON.stringify(req) + "\n"); });
// Sends requests in batches so the answers don't all sit in memory at once.
async function oursAll(reqs, onAnswer) {
  for (let i = 0; i < reqs.length; i += 100) {
    const batch = reqs.slice(i, i + 100);
    const answers = await Promise.all(batch.map(ours));
    answers.forEach((a, j) => onAnswer(a, i + j));
  }
}

// Comparison. Both sides go through JSON (undefined object keys dropped, undefined array
// elements and non-finite numbers as null), then fields that are internal to each
// implementation are removed: hasDynamicProps, and the componentId on AST nodes. Unresolved
// names are compared as a set.
function norm(x) {
  if (Array.isArray(x)) return x.map(norm);
  if (x && typeof x === "object") {
    const out = {};
    for (const k of Object.keys(x).sort()) {
      if (k === "hasDynamicProps" || (k === "componentId" && "k" in x)) continue;
      out[k] = norm(x[k]);
    }
    return out;
  }
  return x;
}
function canon(v) {
  if (v === undefined) return null;
  const n = norm(JSON.parse(JSON.stringify(v) ?? "null"));
  if (n && typeof n === "object" && Array.isArray(n.unresolved)) n.unresolved = [...new Set(n.unresolved)].sort();
  return n;
}
const clip = (s, max = 1500) => (s.length > max ? s.slice(0, max) + `... (${s.length} characters)` : s);
// The first place two canonical values differ, as a path like .root.props.children[0].
function firstDifference(a, b, at = "") {
  if (JSON.stringify(a) === JSON.stringify(b)) return null;
  if (Array.isArray(a) && Array.isArray(b)) {
    for (let i = 0; i < Math.max(a.length, b.length); i++) {
      if (i >= a.length || i >= b.length) return { at: `${at}[${i}]`, a: a[i], b: b[i] };
      const d = firstDifference(a[i], b[i], `${at}[${i}]`);
      if (d) return d;
    }
  }
  if (a && b && typeof a === "object" && typeof b === "object" && !Array.isArray(a) && !Array.isArray(b)) {
    for (const k of [...new Set([...Object.keys(a), ...Object.keys(b)])].sort()) {
      if (!(k in a) || !(k in b)) return { at: `${at}.${k}`, a: a[k], b: b[k] };
      const d = firstDifference(a[k], b[k], `${at}.${k}`);
      if (d) return d;
    }
  }
  return { at: at || "(whole value)", a, b };
}
const show1 = (v) => (v === undefined ? "(absent)" : clip(JSON.stringify(v), 700));
function fieldDiffs(u, g) {
  const d = firstDifference(u, g);
  return `  first difference at ${d.at}
    upstream: ${show1(d.a)}
    ours:     ${show1(d.b)}`;
}

const differences = {};
function report(mode, label, input, detail) {
  differences[mode] = (differences[mode] ?? 0) + 1;
  if (differences[mode] > show) return;
  console.log(`\n${mode}: ${label}\n  input: ${clip(JSON.stringify(input), 4000)}\n${detail}`);
}
function compare(mode, label, input, up, go) {
  const u = canon(up), g = canon(go);
  if (JSON.stringify(u) !== JSON.stringify(g)) report(mode, label, input, fieldDiffs(u, g));
}

// Inputs.
const repo = cases.repoPrograms();
const rand = cases.makeRandom(seed);
const mutations = Array.from({ length: count }, (_, i) => {
  const [file, src] = repo[i % repo.length];
  return { label: `edit ${i} of ${file}`, src: cases.mutate(rand, src) };
});
const generated = Array.from({ length: count }, (_, i) => ({ label: `generated program ${i}`, src: cases.generateProgram(rand) }));
const repoCases = repo.map(([file, src]) => ({ label: file, src }));
// Each mode draws from its own sequence, so --only gives the same cases as a full run.
const modeRandom = (m) => cases.makeRandom(seed + 0x9e3779b9 * (modes.indexOf(m) + 1));
let total = 0;

async function runParse() {
  const list = [...cases.handParseCases().map((src, i) => ({ label: `hand case ${i} (parse-cases.txt)`, src })), ...repoCases, ...mutations, ...generated];
  total += list.length;
  await oursAll(list.map((c) => ({ mode: "parse", src: c.src })), (go, i) => {
    compare("parse", list[i].label, list[i].src, upstream.parse(list[i].src), go);
  });
}

// Splits src into chunks of 1 to max code points.
function chunk(rand, src, max) {
  const cps = Array.from(src);
  const out = [];
  for (let i = 0; i < cps.length;) {
    const n = max === 1 ? 1 : 1 + rand.int(max);
    out.push(cps.slice(i, i + n).join(""));
    i += n;
  }
  return out;
}
async function runStream() {
  const rand = modeRandom("stream");
  const list = [
    ...repoCases.map((c) => ({ ...c, chunks: chunk(rand, c.src, 1) })),
    ...mutations.slice(0, Math.ceil(count / 4)).map((c) => ({ ...c, chunks: chunk(rand, c.src, 8) })),
    ...generated.slice(0, Math.ceil(count / 4)).map((c) => ({ ...c, chunks: chunk(rand, c.src, 1) })),
  ];
  total += list.length;
  await oursAll(list.map((c) => ({ mode: "stream", chunks: c.chunks })), (go, i) => {
    const c = list[i];
    const up = upstream.stream(c.chunks);
    if (!Array.isArray(go) || !Array.isArray(up)) { compare("stream", c.label, c.src, up, go); return; }
    for (let s = 0; s < up.length; s++) {
      const u = canon(up[s]), g = canon(go[s]);
      if (JSON.stringify(u) === JSON.stringify(g)) continue;
      const at = s < c.chunks.length ? `after ${s + 1} of ${c.chunks.length} chunks, text so far ${clip(JSON.stringify(c.chunks.slice(0, s + 1).join("")), 4000)}` : "at the end of the stream";
      report("stream", `${c.label}, ${at}`, c.src, fieldDiffs(u, g));
      break;
    }
  });
}

async function runEval() {
  const rand = modeRandom("eval");
  const exprs = cases.expressions();
  const list = [
    ...cases.expressionPrograms(exprs).map((src, i) => ({ label: `expression ${i % exprs.length} (expressions.txt)${i >= exprs.length ? " in a Col" : ""}`, src })),
    ...Array.from({ length: count }, (_, i) => ({ label: `generated expression ${i}`, src: cases.expressionPrelude + `root = Stack([TextContent(${cases.generateExpression(rand)})])` })),
    ...repoCases,
    ...generated.slice(0, Math.ceil(count / 4)),
  ];
  total += list.length;
  await oursAll(list.map((c) => ({ mode: "eval", src: c.src })), (go, i) => {
    compare("eval", list[i].label, list[i].src, upstream.eval(list[i].src), go);
  });
}

async function runMerge() {
  const rand = modeRandom("merge");
  const pairs = cases.handMergeCases().map(([a, b], i) => ({ label: `hand case ${i} (merge-cases.json)`, a, b }));
  const pool = [...repoCases, ...generated.slice(0, Math.ceil(count / 4))];
  for (let i = 0; i < count; i++) {
    const cur = rand.pick(pool), other = rand.pick(pool);
    pairs.push({ label: `patch ${i}: ${other.label} into ${cur.label}`, a: cur.src, b: cases.generatePatch(rand, cur.src, other.src) });
  }
  for (const c of pool) pairs.push({ label: `${c.label} merged with itself`, a: c.src, b: c.src });
  total += pairs.length;
  const once = [];
  await oursAll(pairs.map((p) => ({ mode: "merge", a: p.a, b: p.b })), (go, i) => {
    const p = pairs[i];
    const up = upstream.merge(p.a, p.b);
    once[i] = go;
    compare("merge", p.label, { current: p.a, patch: p.b }, up, go);
  });
  // The same patch again, on our first result (equal to upstream's unless reported above).
  await oursAll(pairs.map((p, i) => ({ mode: "merge", a: once[i], b: p.b })), (go, i) => {
    const p = pairs[i];
    compare("merge", `${p.label}, patch applied twice`, { current: once[i], patch: p.b }, upstream.merge(once[i], p.b), go);
  });
}

const run = { parse: runParse, stream: runStream, eval: runEval, merge: runMerge };
for (const m of modes) if (only.includes(m)) await run[m]();
child.stdin.end();

const failed = Object.entries(differences);
if (!failed.length) {
  console.log(`${total} cases, no differences`);
  process.exit(0);
}
console.log("");
for (const [mode, n] of failed) {
  console.log(`${mode}: ${n} differences${n > show ? ` (first ${show} shown; --show N for more)` : ""}; rerun: ${rerun} --only ${mode}`);
}
process.exit(1);
