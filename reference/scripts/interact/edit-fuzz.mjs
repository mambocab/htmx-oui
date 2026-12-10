// Edit fuzzing: like edit.mjs, but with random pairs of programs. For each pair (A, B) of
// testdata/fidelity programs, it renders A on the upstream React page and in the daemon, runs
// a few random interactions that A offers (click a tab, open an accordion item, type into a
// field), then gives both sides B (root.render upstream, a file write to the daemon) and
// compares #root, the portals, the focused element and the input values after each step.
// A and B use the same library. The run is fixed by the seed (default 1); a longer or
// different run is --count and --seed.
//
// Usage: node scripts/interact/edit-fuzz.mjs [--bin ../htmx-oui] [--port 7410] [--seed N]
//          [--count 150] [--jobs 4] [--only substr] [--pair N]
// --only keeps programs whose path contains substr (for A and B). --pair N runs only pair N of
// the seed's sequence, which is how a failure is reproduced.
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { normalize, diff } from "./compare.mjs";
import { finish, parseArgs } from "./harness.mjs";
import { networkIdle, offline } from "../offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));
const fixtures = path.resolve(here, "../../../testdata/fidelity");

const opt = parseArgs({ port: 7410, seed: 1, count: 150, jobs: 4, only: null, pair: null }, { pair: "number" });
const { bin, port, seed, only } = opt, jobs = Math.max(1, opt.jobs), pairOnly = opt.pair;
let { count } = opt;
if (pairOnly !== null && pairOnly >= count) count = pairOnly + 1;

// mulberry32: small, fast and the same in every Node version.
function rng(s) {
  return () => {
    s = (s + 0x6d2b79f5) | 0;
    let t = Math.imul(s ^ (s >>> 15), 1 | s);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const walk = (d) => fs.readdirSync(d, { withFileTypes: true }).flatMap((e) =>
  e.isDirectory() ? walk(path.join(d, e.name)) : e.name.endsWith(".oui") ? [path.join(d, e.name)] : []);
const programs = walk(fixtures).sort().map((f) => {
  const src = fs.readFileSync(f, "utf8");
  return { name: path.relative(fixtures, f), src, lib: src.match(/^\/\/\s*lib:\s*(\w+)/m)?.[1] ?? "default" };
}).filter((p) => !only || p.name.includes(only));
if (programs.length < 2) { console.error(`need at least two programs, found ${programs.length}`); process.exit(2); }

// Interactions A may offer. Each is tried only if the element is there on the upstream page;
// the index is drawn from what upstream shows, so a missing element on ours is a difference.
const kinds = [
  { kind: "tab", sel: ".openui-tabs-trigger" },
  { kind: "accordion", sel: ".openui-accordion-trigger" },
  { kind: "type", sel: "input:not([type]), input[type=text], input[type=email], input[type=number], input[type=search], input[type=url], textarea" },
];
const words = ["hi", "42", "Ada Lovelace", "x y", "zz"];

// The pairs and the interactions are drawn here, before any page loads, so a pair's draw
// doesn't depend on what the pages showed. Interactions are picked from what's on the page by
// a per-pair generator.
const draw = rng(seed);
const pairs = [];
for (let i = 0; i < count; i++) {
  const a = programs[Math.floor(draw() * programs.length)];
  const same = programs.filter((p) => p.lib === a.lib && p.src !== a.src);
  if (!same.length) { i--; continue; }
  const b = same[Math.floor(draw() * same.length)];
  pairs.push({ i, a, b, steps: Math.floor(draw() * 4), stepSeed: Math.floor(draw() * 2 ** 31) });
}

// Known deviations (README): an AccordionItem reorder moves focus with the item upstream and
// not ours; an empty-value TabItem keeps animation-duration: 0s upstream after the first render.
// Pairs that differ only by one of these are counted, not failed.
function knownDeviation(pair, steps, ref, ours) {
  const strip = (s) => s.replace(/; animation-duration: 0s|animation-duration: 0s(; )?/g, "");
  if (/TabItem\(\s*""/.test(pair.a.src + pair.b.src) && strip(ref) === strip(ours)) return "empty-value TabItem";
  const A = ref.split("\n"), B = ours.split("\n");
  const differing = A.map((l, k) => l !== B[k] ? l : null).filter((l) => l !== null);
  if (A.length === B.length && differing.length === 1 && differing[0].startsWith("== focus button.openui-accordion-trigger")
      && B[B.length - 1].startsWith("== focus button.openui-accordion-trigger") && steps.some((s) => s.kind === "accordion"))
    return "AccordionItem reorder focus";
  return null;
}
const tableScrollWhy = "EditableTable scroll state after an edit, upstream timing (see stripTableScroll)";

// Not matched, on purpose: when a table at width 100% overflows by a few pixels but fits at
// max-content, upstream's EditableTable flips between the two. Its effect measures at 100%
// (scrollable), re-runs after that re-render and measures at max-content (not scrollable), and
// the new ResizeObserver's first callback measures once more. Which width that callback sees
// depends on whether the next animation frame comes before or after React commits the "not
// scrollable" render. That is scheduler timing, not the program: with B = editable-chat.oui,
// upstream ends at 100% without controls after A = chat-card.oui or chat-layout.oui, and at
// max-content with controls after A = table-chat.oui or chat-line.oui, on a page load and
// after a tab click. Ours always ends as on a page load. The pages are measured again without
// the computed styles inside EditableTables (the column widths follow the table's width), and
// must then match but for the scroll controls and the table's width.
function stripTableScroll(text) {
  const out = [];
  let skip = -1;
  for (const l of text.split("\n")) {
    const indent = l.length - l.trimStart().length;
    if (skip >= 0 && indent > skip) continue;
    skip = -1;
    if (l.includes("openui-editable-table-scroll-control")) { skip = indent; continue; }
    out.push(l.replace('class="openui-editable-table-table" style="width: max-content"', 'class="openui-editable-table-table" style="width: 100%"'));
  }
  return out.join("\n");
}

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-edit-fuzz-"));
const file = (p) => path.join(tmp, `pair-${p.i}.oui`);
for (const p of pairs) fs.writeFileSync(file(p), p.a.src.endsWith("\n") ? p.a.src : p.a.src + "\n");
await assertPortFree(port);
// The daemon's log (one line per file write) is kept and shown only when a pair fails.
const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, tmp], { stdio: ["ignore", "ignore", "pipe"] });
let daemonLog = [];
server.stderr.on("data", (d) => { daemonLog.push(...d.toString().split("\n").filter(Boolean)); daemonLog = daemonLog.slice(-40); });
let stopping = false;
server.once("exit", () => { if (!stopping) process.stderr.write(daemonLog.join("\n") + "\n"); });
const guard = guardServer(server);
let info;
for (let i = 0; i < 100 && !info; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { info = JSON.parse(fs.readFileSync(path.join(tmp, ".htmx-oui/daemon.json"), "utf8")); } catch {}
}
if (!info) { console.error("daemon did not start\n" + daemonLog.join("\n")); guard.stop(); process.exit(2); }

console.log(`seed ${seed}, ${pairs.length} pairs of ${programs.length} programs`);
const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce" };
// A pair depends only on the seed, --only and its index, not on --count.
const repro = (p) => `node scripts/interact/edit-fuzz.mjs --seed ${seed}${only ? ` --only ${only}` : ""} --pair ${p.i}`;
let failed = 0, known = 0, ran = 0;

async function runPair(p) {
  const ref = await (await browser.newContext(ctxOpts)).newPage();
  const ours = await (await browser.newContext(ctxOpts)).newPage();
  const errs = [];
  ref.on("pageerror", (e) => errs.push(`upstream: ${e.message}`));
  ours.on("pageerror", (e) => errs.push(`ours: ${e.message}${e.stack ? " (" + e.stack.split("\n").slice(1, 3).map((l) => l.trim()).join(" ") + ")" : ""}`));
  const problems = [];
  const done = [];
  try {
    await ref.goto("file://" + path.join(here, "../../dist/index.html"));
    await ref.evaluate(([src, lib]) => {
      const { React, createRoot, Renderer, libraries } = window.__Ref;
      const root = createRoot(document.getElementById("root"));
      window.__set = (s) => root.render(React.createElement(Renderer, { response: s, library: libraries[lib], isStreaming: false, onAction: () => {} }));
      window.__set(src);
    }, [p.a.src, p.a.lib]);
    await ours.goto(`${info.url}/p/pair-${p.i}`);
    const settle = async () => { await ref.waitForTimeout(600); await networkIdle(ours); await ours.waitForTimeout(600); };
    await settle();
    const snap = async (label) => {
      const [a, b] = [await ref.evaluate(normalize), await ours.evaluate(normalize)];
      if (a !== b) {
        const why = knownDeviation(p, done, a, b);
        if (why) return why;
        if (a.includes("openui-editable-table-wrapper")) {
          const o = { stylesSkip: ".openui-editable-table-wrapper" };
          if (stripTableScroll(await ref.evaluate(normalize, o)) === stripTableScroll(await ours.evaluate(normalize, o))) return tableScrollWhy;
        }
        problems.push(`${label}: dom/focus differ:\n${diff(a, b)}`);
      }
      if (errs.length) problems.push(`${label}: page errors: ${errs.splice(0).join("; ")}`);
      return null;
    };
    let knownWhy = await snap("A");
    const pick = rng(p.stepSeed);
    for (let s = 0; s < p.steps && !problems.length; s++) {
      const offered = [];
      for (const k of kinds) {
        const n = await ref.locator(k.sel).count();
        for (let j = 0; j < n; j++) if (await ref.locator(k.sel).nth(j).isVisible()) offered.push({ ...k, nth: j });
      }
      if (!offered.length) break;
      const step = offered[Math.floor(pick() * offered.length)];
      if (step.kind === "type") step.text = words[Math.floor(pick() * words.length)];
      done.push(step);
      const label = `step ${s + 1} ${step.kind} #${step.nth}${step.text ? ` ${JSON.stringify(step.text)}` : ""}`;
      // Something may cover the element upstream (an open Modal): then the step is skipped.
      // If upstream takes the click and ours doesn't, that is a difference.
      try { await ref.locator(step.sel).nth(step.nth).click({ timeout: 1500 }); } catch { done.pop(); continue; }
      if (step.text) await ref.keyboard.type(step.text);
      try { await ours.locator(step.sel).nth(step.nth).click({ timeout: 3000 }); }
      catch { problems.push(`${label}: upstream took the click, ours didn't: ${step.sel} #${step.nth}`); break; }
      if (step.text) await ours.keyboard.type(step.text);
      await settle();
      knownWhy = (await snap(label)) || knownWhy;
    }
    if (!problems.length) {
      const gen = await ours.evaluate(() => Number(document.body.getAttribute("data-oui-gen") || "0"));
      await ref.evaluate((s) => window.__set(s), p.b.src);
      fs.writeFileSync(file(p), p.b.src.endsWith("\n") ? p.b.src : p.b.src + "\n");
      try {
        await ours.waitForFunction((g) => Number(document.body.getAttribute("data-oui-gen") || "0") > g, gen, { timeout: 5000 });
      } catch { problems.push("B: the daemon's page did not show the edit within 5 s"); }
      await settle();
      knownWhy = (await snap("B")) || knownWhy;
    }
    if (!problems.length && knownWhy) return { known: knownWhy, problems };
  } catch (e) {
    problems.push(`error: ${e.message.split("\n")[0]}`);
  } finally {
    await ref.context().close();
    await ours.context().close();
  }
  if (problems.length && done.length) problems.unshift("steps: " + done.map((d) => `${d.kind} #${d.nth}${d.text ? " " + JSON.stringify(d.text) : ""}`).join(", "));
  return { problems };
}

const todo = pairs.filter((p) => pairOnly === null || p.i === pairOnly);
let next = 0;
await Promise.all(Array.from({ length: Math.min(jobs, todo.length) }, async () => {
  while (next < todo.length) {
    const p = todo[next++];
    const r = await runPair(p);
    ran++;
    const what = `pair ${p.i}: ${p.a.name} -> ${p.b.name}, ${p.steps} steps`;
    if (r.known) { known++; console.log(`known ${what} (${r.known})`); }
    else if (r.problems.length) {
      failed++;
      console.log(`FAIL ${what}\n${r.problems.join("\n")}\nrepro: ${repro(p)}\n`);
    }
  }
}));

await browser.close();
stopping = true;
guard.stop();
if (failed) console.log(`daemon log (last lines):\n${daemonLog.join("\n")}`);
fs.rmSync(tmp, { recursive: true, force: true });
finish(ran, failed, "pairs match", `${known ? ` (${known} only by a known deviation)` : ""}; seed ${seed}`);
