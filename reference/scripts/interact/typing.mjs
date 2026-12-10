// Interaction check of what a person does with the keyboard and mouse beyond plain clicks: a
// double and a triple click, typing with the caret moved into the middle of the text, fast
// typing, undo, select-all and type, paste, IME composition, and what survives a file edit
// (scroll position, a text selection, a table scrolled sideways), and resizing the window.
// The same steps run on upstream's React page and on the daemon's page; after each step it
// compares the normalized DOM (compare.mjs), the window's scroll, the selection, the focused
// field's caret, inner scroll positions, and the number of events.
//
// Usage: node scripts/interact/typing.mjs [--bin ../htmx-oui] [--port 7635] [--only name]
//          [--include-skipped]
// A case with a skip note is a known difference, reported and not fixed yet; it runs only with
// --include-skipped (or --only naming it).
import { createRequire } from "node:module";
import { execFileSync, execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { normalize, diff } from "./compare.mjs";
import { finish, parseArgs } from "./harness.mjs";
import { offline } from "../offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));
const fixtures = path.join(here, "../../../testdata/fidelity");

const { bin, port, only, includeSkipped } = parseArgs({ port: 7635, only: null, includeSkipped: false });

const fixture = (p) => fs.readFileSync(path.join(fixtures, p), "utf8");
const long = Array.from({ length: 60 }, (_, i) => `TextContent("Paragraph ${i} lorem ipsum dolor sit amet")`).join(", ");
const field = `$n = ""\nroot = Stack([Input("n", "name", "text", null, $n), TextContent("you typed: " + $n)])`;
const resize = [["narrow", (p) => p.setViewportSize({ width: 380, height: 600 })], ["wide", (p) => p.setViewportSize({ width: 1100, height: 600 })]];
// Each case: a program, steps [label, fn(page, cdp) | "EDIT"], and for EDIT the new program.
const cases = {
  "double-triple-click": { src: `root = Stack([Button("Go", Action([@ToAssistant("go")])), TextContent("x")])`, steps: [
    ["double click", (p) => p.dblclick("text=Go")],
    ["triple click", (p) => p.click("text=Go", { clickCount: 3, delay: 10 })]] },
  caret: { src: field, steps: [
    ["type", async (p) => { await p.click("input"); await p.keyboard.type("hello", { delay: 30 }); }],
    ["insert mid-text", async (p) => { await p.keyboard.press("ArrowLeft"); await p.keyboard.press("ArrowLeft"); await p.keyboard.type("XY", { delay: 30 }); }],
    ["fast insert at start", async (p) => { await p.keyboard.press("Home"); await p.keyboard.type("abcdefgh", { delay: 0 }); }],
    ["select all and type", async (p) => { await p.keyboard.press("Control+A"); await p.keyboard.type("z"); }],
    ["paste", (p) => p.evaluate(() => { const i = document.querySelector("input"); i.focus(); document.execCommand("insertText", false, "pasted text"); })]] },
  // Ctrl+Z after fast typing undoes the whole burst ("abcdefgh"), also when the daemon's
  // answer to the field lands mid-burst.
  "undo-after-fast-typing": { src: field, steps: [
    ["type", async (p) => { await p.click("input"); await p.keyboard.type("hello", { delay: 30 }); }],
    ["fast insert at start", async (p) => { await p.keyboard.press("Home"); await p.keyboard.type("abcdefgh", { delay: 0 }); }],
    ["undo", (p) => p.keyboard.press("Control+Z")]] },
  // The same with the daemon's answer surely landing between two parts of the burst.
  "undo-across-render": { src: field, steps: [
    ["type", async (p) => { await p.click("input"); await p.keyboard.type("hello", { delay: 30 }); }],
    ["type, pause, type", async (p) => {
      await p.keyboard.press("Home"); await p.keyboard.type("abcd", { delay: 0 });
      await p.waitForTimeout(400); await p.keyboard.type("efgh", { delay: 0 });
    }],
    ["undo", (p) => p.keyboard.press("Control+Z")]] },
  ime: { src: field, steps: [
    ["compose", async (p, cdp) => {
      await p.click("input");
      for (const text of ["に", "にほ", "にほん"]) {
        await cdp.send("Input.imeSetComposition", { text, selectionStart: text.length, selectionEnd: text.length });
        await p.waitForTimeout(250);
      }
    }],
    ["commit", (p, cdp) => cdp.send("Input.insertText", { text: "日本" })],
    ["compose and commit again", async (p, cdp) => {
      await cdp.send("Input.imeSetComposition", { text: "ご", selectionStart: 1, selectionEnd: 1 });
      await p.waitForTimeout(300);
      await cdp.send("Input.insertText", { text: "語" });
    }]] },
  "scroll-across-edit": { src: `root = Stack([${long}])`, edit: `root = Stack([TextContent("NEW FIRST"), ${long.replace("Paragraph 30", "Changed 30")}])`, steps: [
    ["scroll", (p) => p.evaluate(() => window.scrollTo(0, 900))], ["edit", "EDIT"]] },
  "selection-across-edit": { src: `root = Stack([TextContent("alpha beta gamma delta"), TextContent("second para")])`,
    edit: `root = Stack([TextContent("alpha beta gamma delta"), TextContent("second para changed"), TextContent("third")])`, steps: [
      ["select text", (p) => p.evaluate(() => {
        const t = document.querySelector("#root p") || document.querySelector("#root span");
        const r = document.createRange(); r.selectNodeContents(t); getSelection().removeAllRanges(); getSelection().addRange(r);
      })], ["edit", "EDIT"]] },
  "table-scroll-across-edit": { src: fixture("tables/table-wide.oui"), editFn: (s) => s.replace(/"([A-Za-z]+)"/, '"$1 changed"'), steps: [
    ["scroll the table", (p) => p.evaluate(() => { for (const e of document.querySelectorAll("#root *")) if (e.scrollWidth > e.clientWidth + 5) e.scrollLeft = 120; })],
    ["edit", "EDIT"]] },
  "resize-tabs": { src: fixture("layout/tabs-overflow.oui"), steps: resize },
  "resize-editable-table": { src: fixture("tables/editable-wide.oui"), steps: resize },
  "resize-carousel": { src: fixture("layout/carousel-basic.oui"), steps: resize },
};

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-typing-"));
const file = (name) => path.join(tmp, name + ".oui");
for (const [name, c] of Object.entries(cases)) fs.writeFileSync(file(name), c.src + "\n");
await assertPortFree(port);
const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, tmp], { stdio: ["ignore", "ignore", "ignore"] });
const guard = guardServer(server);
let info;
for (let i = 0; i < 100 && !info; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { info = JSON.parse(fs.readFileSync(path.join(tmp, ".htmx-oui/daemon.json"), "utf8")); } catch {}
}
if (!info) { console.error("daemon did not start"); guard.stop(); process.exit(2); }

// What the DOM does not show: scroll, selection, caret, inner scroll positions.
const extra = () => {
  const a = document.activeElement;
  const inner = [...document.querySelectorAll("#root *")].filter((e) => e.scrollLeft || e.scrollTop)
    .map((e) => String(e.className).split(" ")[0] + ":" + e.scrollLeft + "," + e.scrollTop);
  return JSON.stringify({ scrollY: Math.round(scrollY), height: document.documentElement.scrollHeight, selection: getSelection().toString(),
    caret: a && "selectionStart" in a ? [a.selectionStart, a.selectionEnd] : null, inner });
};
const browser = offline(await pw.chromium.launch());
let failed = 0, checked = 0;
for (const [name, c] of Object.entries(cases)) {
  if (only && !name.includes(only)) continue;
  if (c.skip && !includeSkipped && !only) { console.log(`skip ${name}: ${c.skip}`); continue; }
  const edit = c.edit ?? (c.editFn ? c.editFn(c.src) : null);
  const ctx = await browser.newContext({ viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce" });
  const ref = await ctx.newPage(), ours = await ctx.newPage();
  const errs = [];
  for (const p of [ref, ours]) p.on("pageerror", (e) => errs.push(e.message));
  await ref.goto("file://" + path.join(here, "../../dist/index.html"));
  await ref.evaluate((src) => {
    const { React, createRoot, Renderer, libraries } = window.__Ref;
    window.__events = [];
    const root = createRoot(document.getElementById("root"));
    window.__set = (s) => root.render(React.createElement(Renderer, { response: s, library: libraries.default, isStreaming: false, onAction: (e) => window.__events.push(e) }));
    window.__set(src);
  }, c.src);
  await ours.goto(`${info.url}/p/${name}`);
  await ours.waitForTimeout(600);
  const cdp = new Map([[ref, await ctx.newCDPSession(ref)], [ours, await ctx.newCDPSession(ours)]]);
  const problems = [];
  for (const [label, fn] of c.steps) {
    const res = [];
    for (const p of [ref, ours]) {
      await p.bringToFront();
      if (fn === "EDIT") {
        if (p === ref) await p.evaluate((s) => window.__set(s), edit);
        else fs.writeFileSync(file(name), edit + "\n");
      } else await fn(p, cdp.get(p));
      await p.waitForTimeout(900);
      res.push({ dom: await p.evaluate(normalize), extra: await p.evaluate(extra) });
    }
    const evRef = await ref.evaluate(() => window.__events.length);
    let evOurs;
    try { evOurs = JSON.parse(execFileSync(bin, ["events", name, "--dir", tmp], { encoding: "utf8" })).length; } catch (e) { evOurs = "error: " + e.message.split("\n")[0]; }
    checked++;
    const d = [];
    if (res[0].dom !== res[1].dom) d.push("dom:\n" + diff(res[0].dom, res[1].dom));
    if (res[0].extra !== res[1].extra) d.push(`scroll/selection/caret: upstream ${res[0].extra}, ours ${res[1].extra}`);
    if (evRef !== evOurs) d.push(`events: upstream ${evRef}, ours ${evOurs}`);
    if (d.length) problems.push(`after "${label}": ${d.join("\n")}`);
  }
  if (errs.length) problems.push("script errors: " + errs.join("; "));
  if (problems.length) {
    failed++;
    console.log(`FAIL ${name}\n  ${problems.join("\n  ").replace(/\n/g, "\n  ")}\n  reproduce: node scripts/interact/typing.mjs --only ${name}`);
  } else console.log(`ok   ${name} (${c.steps.length} steps)`);
  await ctx.close();
}
await browser.close();
guard.stop();
fs.rmSync(tmp, { recursive: true, force: true });
finish(checked, failed, "cases pass");
