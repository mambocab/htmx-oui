// Interaction check for live pane templates (docs/adr/0011): the daemon sends the content of
// inactive tabs / closed accordion items and sections as templates, and the page mounts it on
// the click, before the server answers. With every server answer held back (1.2 s), this
// script checks, for each switch, on upstream's page and on the daemon's:
//   - "instant": before the server answers, the DOM (#root, portals, focus) already equals
//     upstream's after the same switch (steps marked fallback are panes the daemon sends no
//     template for, nested or too big: those still wait for the server);
//   - "settled": after the server answers, it still does, and the morph kept the swapped-in
//     nodes (no remount: every element of the opened panes is the node mounted on the click;
//     a chart drew once).
//
// Usage: node scripts/interact/panes.mjs [--bin ../htmx-oui] [--port 7431] [--only name]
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

const { bin, port, only } = parseArgs({ port: 7431, only: null });

const T = ".openui-tabs-trigger";
const A = ".openui-accordion-trigger";
const S = ".openui-foldable-section-trigger";
const md = "## Notes\\n\\nSome **bold** text and a list:\\n\\n- one\\n- two\\n\\n```python\\ndef f(x):\\n    return x * 2\\n```\\n";
const big = Array.from({ length: 900 }, (_, i) => `Line ${i} of a long document that makes this pane bigger than the template limit.`).join("\\n\\n");
// Steps: [action, selector, mode]; mode "instant" (default) or "fallback".
const scenarios = [
  {
    name: "tabs-chart-md",
    src: `root = Stack([tabs])
tabs = Tabs([TabItem("a", "Plain", [CardHeader("plain")]), TabItem("b", "Chart", [BarChart(["Mon", "Tue", "Wed"], [Series("Builds", [3, 7, 5])])]), TabItem("c", "Notes", [MarkDownRenderer("${md}")])])`,
    steps: [["click", `${T} >> nth=1`], ["click", `${T} >> nth=2`], ["click", `${T} >> nth=0`], ["click", `${T} >> nth=1`], ["press", "ArrowRight"]],
  },
  {
    name: "accordion",
    src: `root = Stack([acc])
acc = Accordion([AccordionItem("one", "One", [CardHeader("Inside one"), Button("Act")]), AccordionItem("two", "Two", [CardHeader("Inside two", "sub")]), AccordionItem("three", "Three", [MarkDownRenderer("${md}")])])`,
    steps: [["click", `${A} >> nth=1`], ["click", `${A} >> nth=2`], ["click", `${A} >> nth=2`], ["click", `${A} >> nth=0`]],
  },
  {
    name: "chat-sections",
    lib: "chat",
    src: `root = Card([sb])
sb = SectionBlock([SectionItem("a", "Intro", [CardHeader("Intro body")]), SectionItem("b", "Next", [Tabs([TabItem("x", "X", [CardHeader("x")]), TabItem("y", "Y", [CardHeader("y")])])]), SectionItem("c", "Last", [CardHeader("Last body")])])`,
    steps: [["click", `${S} >> nth=1`], ["click", `${T} >> nth=1`], ["click", `${S} >> nth=0`], ["click", `${S} >> nth=2`], ["click", `${S} >> nth=1`]],
  },
  {
    name: "chat-tabs-accordion",
    lib: "chat",
    src: `root = Card([tabs])
tabs = Tabs([TabItem("x", "X", [CardHeader("x body")]), TabItem("y", "Y", [Accordion([AccordionItem("i", "I", [CardHeader("i body")]), AccordionItem("j", "J", [CardHeader("j body")])])])])`,
    steps: [["click", `${T} >> nth=1`], ["click", `${A} >> nth=1`], ["click", `${T} >> nth=0`]],
  },
  {
    name: "nested",
    // The inner Tabs come without templates of their own inside the outer pane's template
    // (one level only); once the server has rendered the mount, they have them.
    src: `root = Stack([outer])
outer = Tabs([TabItem("o1", "Outer 1", [CardHeader("o1")]), TabItem("o2", "Outer 2", [inner])])
inner = Tabs([TabItem("i1", "Inner 1", [CardHeader("i1")]), TabItem("i2", "Inner 2", [CardHeader("i2")])])`,
    steps: [["click", `${T} >> nth=1`], ["click", `${T} >> nth=3`], ["click", `${T} >> nth=0`]],
  },
  {
    name: "big-fallback",
    src: `root = Stack([Tabs([TabItem("a", "A", [CardHeader("a")]), TabItem("b", "Big", [MarkDownRenderer("${big}")])])])`,
    steps: [["click", `${T} >> nth=1`, "fallback"], ["click", `${T} >> nth=0`]],
  },
];

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-panes-"));
for (const s of scenarios) fs.writeFileSync(path.join(tmp, s.name + ".oui"), (s.lib ? `// lib: ${s.lib}\n` : "") + s.src + "\n");
await assertPortFree(port);
const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, tmp], { stdio: ["ignore", "ignore", "inherit"] });
const guard = guardServer(server);
let info;
for (let i = 0; i < 100 && !info; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { info = JSON.parse(fs.readFileSync(path.join(tmp, ".htmx-oui/daemon.json"), "utf8")); } catch {}
}
if (!info) { console.error("daemon did not start"); guard.stop(); process.exit(2); }

const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1 };
let failed = 0, checked = 0;
// No styles; a line per text node; htmx's request bookkeeping classes left out.
const cmpOpts = { styles: false, splitText: true, dropClass: "^htmx-(request|settling|swapping|added)$" };
const HOLD = 1200;

// Mark every element of #root, so the settled check can tell kept nodes from remounted ones.
const tag = () => { for (const el of document.querySelectorAll("#root *")) el.__ouiTag = 1; };
// Elements of the open panes the last morph created (0: everything swapped in was kept), and
// whether every chart island in them has drawn.
const fresh = () => {
  const sel = "#root [role=tabpanel]:not([hidden]) *, #root [data-oui-collapsible][data-state=open] *";
  const els = [...document.querySelectorAll(sel)];
  return els.filter((e) => !e.__ouiTag && !e.closest("[data-oui-island]")).length +
    els.filter((e) => e.matches("[data-oui-island] svg") && !e.__ouiTag).length;
};

for (const s of scenarios) {
  if (only && !s.name.includes(only)) continue;
  const ref = await (await browser.newContext(ctxOpts)).newPage();
  const ours = await (await browser.newContext(ctxOpts)).newPage();
  const errs = [];
  for (const p of [ref, ours]) p.on("pageerror", (e) => errs.push(e.message));
  await ref.goto("file://" + path.join(here, "../../dist/index.html"));
  await ref.evaluate(([src, lib]) => window.renderRef(src, lib, false), [(s.lib ? `// lib: ${s.lib}\n` : "") + s.src, s.lib || "default"]);
  await ours.goto(`${info.url}/p/${s.name}`);
  await networkIdle(ours);
  await ref.waitForTimeout(600);
  // Hold every event answer back, so what the page shows meanwhile is its own doing.
  await ours.route("**/ev", async (route) => { await new Promise((r) => setTimeout(r, HOLD)); await route.continue(); });
  const check = async (label, extra) => {
    checked++;
    const [a, b] = [await ref.evaluate(normalize, cmpOpts), await ours.evaluate(normalize, cmpOpts)];
    const problems = [];
    if (a !== b) problems.push("dom/focus:\n" + diff(a, b));
    if (extra) problems.push(...extra);
    if (errs.length) problems.push("page errors: " + errs.splice(0).join("; "));
    if (problems.length) { failed++; console.log(`FAIL ${s.name} ${label}\n${problems.join("\n")}\n`); }
    else console.log(`ok   ${s.name} ${label}`);
  };
  await check("initial");
  for (const [i, [action, sel, mode]] of s.steps.entries()) {
    for (const p of [ref, ours]) {
      if (action === "click") await p.locator(sel).click();
      else await p.keyboard.press(sel);
    }
    const label = `step ${i + 1} ${action} ${sel}`;
    await ref.waitForTimeout(400);
    await ours.waitForTimeout(400);
    if (mode !== "fallback") await check(label + " instant");
    await ours.evaluate(tag);
    await ours.waitForTimeout(HOLD + 400);
    await networkIdle(ours);
    await ours.waitForTimeout(400);
    const n = mode === "fallback" ? 0 : await ours.evaluate(fresh);
    await check(label + " settled", n ? [`${n} nodes of the opened pane remounted by the server's render`] : null);
  }
  await ref.context().close();
  await ours.context().close();
}
await browser.close();
guard.stop();
fs.rmSync(tmp, { recursive: true, force: true });
finish(checked, failed, "checkpoints match");
