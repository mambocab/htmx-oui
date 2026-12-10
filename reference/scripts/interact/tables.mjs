// Behavior check for the tables group (Table pagination/scroll, EditableTable selection, editing,
// keyboard, reset/save): drive the same interactions on upstream's React renderer and on htmx-oui
// (served live), and compare after every step: the normalized DOM of #root and body-level portals
// (with focus and input values), host events and state.
//
// Usage: node scripts/interact/tables.mjs --bin ../htmx-oui [--port 7404] [--only substr] [--latency MS] [--verbose]
// --latency MS delays each of our page's requests to the daemon by MS (interact/latency.mjs).
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { canonJSON, diffLines, normalize, pageOpts } from "./compare.mjs";
import { finish, parseArgs, settleOurs, tokenApi } from "./harness.mjs";
import { offline } from "../offline.mjs";
import { addLatency } from "./latency.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const { bin, port, only, verbose, latency } = parseArgs({ port: 7404, only: null, verbose: false, latency: 0 });

// Scenarios.
const click = (sel) => async (p) => p.click(sel);
const key = (k) => async (p) => p.keyboard.press(k);
const typeKeys = (t) => async (p) => p.keyboard.type(t, { delay: 30 });
const cell = (r, c) => `tbody tr:nth-child(${r}) td:nth-child(${c}) .openui-editable-table-cell-base`;
const outside = async (p) => { await p.mouse.click(790, 590); };
const nums = (n, f) => Array.from({ length: n }, (_, i) => f(i + 1)).join(", ");
const people = `root = Stack([t, TextContent("below")])
t = EditableTable("people", [{type: "text", key: "name", header: "Name", width: 300}, {type: "number", key: "age", header: "Age", width: 200}, {type: "url", key: "site", header: "Site", width: 300}], [{id: "1", values: ["Ann", 31, "https://ann.dev"]}, {id: "2", values: ["Bob", 4, "bad url"]}, {id: "3", values: ["Cy", 7.5, ""]}])`;
// Narrow editable tables are racy upstream (see the report): the scroll measurement depends on
// whether React re-renders before the next frame, so scenarios use tables that truly overflow.
const scenarios = [
  {
    name: "table-paging",
    src: `root = Table([Col("N", [${nums(23, (i) => i)}]), Col("Sq", [${nums(23, (i) => i * i)}], "number")])`,
    steps: [
      ["next", click("[aria-label='Next page']")],
      ["next again", click("[aria-label='Next page']")],
      ["prev", click("[aria-label='Previous page']")],
      ["prev to first", click("[aria-label='Previous page']")],
    ],
  },
  {
    name: "table-cell-buttons",
    src: `rows = [{name: "Fix bug", status: "open"}, {name: "Ship it", status: "closed"}]
root = Stack([Table([Col("Task", rows.name), Col("Act", @Each(rows, "t", Button("Edit", Action([@Set($x, t.name)]))))]), TextContent("Picked: " + $x)])
$x = "none"`,
    steps: [
      ["edit row 2", click(":nth-match(button:has-text('Edit'), 2)")],
      ["edit row 1", click(":nth-match(button:has-text('Edit'), 1)")],
    ],
  },
  {
    name: "table-scroll",
    src: `root = Table([Col("Identifier column with a long header", ["row-1-with-some-long-identifier", "row-2"]), Col("Description", ["A very long description that keeps going and going so the column gets really wide and the table overflows", "short"]), Col("Owner", ["Someone Important", "Another Person"]), Col("Created at", ["2024-01-01T00:00:00Z", "2024-02-02T00:00:00Z"]), Col("Notes", ["n/a", "Something else that is fairly long too, long enough"])])`,
    steps: [
      ["scroll right", async (p) => { await p.click("[aria-label='Scroll right']"); await p.waitForTimeout(600); }],
      ["scroll right 2", async (p) => { await p.click("[aria-label='Scroll right']"); await p.waitForTimeout(600); }],
      ["scroll left", async (p) => { await p.click("[aria-label='Scroll left']"); await p.waitForTimeout(600); }],
    ],
  },
  {
    name: "editable-text",
    src: people,
    steps: [
      ["select", click(cell(1, 1))],
      ["edit", click(cell(1, 1))],
      ["type", typeKeys("Zed")],
      ["enter saves, moves down", key("Enter")],
      ["char starts edit", typeKeys("q")],
      ["more chars", typeKeys("rs")],
      ["tab saves, moves right", key("Tab")],
      ["arrow up", key("ArrowUp")],
      ["arrow left", key("ArrowLeft")],
      ["arrow left at edge", key("ArrowLeft")],
      ["F2 edits", key("F2")],
      ["escape cancels", key("Escape")],
      ["shift+tab at edge", key("Shift+Tab")],
      ["arrow down x3", async (p) => { await p.keyboard.press("ArrowDown"); await p.keyboard.press("ArrowDown"); await p.keyboard.press("ArrowDown"); }],
      ["enter edits", key("Enter")],
      ["type and blur outside", async (p) => { await p.keyboard.type("!", { delay: 30 }); await outside(p); }],
      ["reset", click("text=Reset")],
      ["edit again", async (p) => { await p.click(cell(2, 1)); await p.click(cell(2, 1)); await p.keyboard.press("End"); await p.keyboard.type("by", { delay: 30 }); }],
      ["click other cell blurs", click(cell(3, 1))],
      ["save", click("text=Save Changes")],
    ],
  },
  {
    name: "editable-number-url",
    src: people,
    steps: [
      ["select age", click(cell(1, 2))],
      ["letter starts edit", typeKeys("x")],
      ["enter saves 0", key("Enter")],
      ["digit edit", typeKeys("42")],
      ["tab", key("Tab")],
      ["url cell selected", key("ArrowDown")],
      ["f2", key("F2")],
      ["type url", async (p) => { await p.keyboard.press("Control+A"); await p.keyboard.type("example.org", { delay: 20 }); }],
      ["enter", key("Enter")],
      ["save", click("text=Save Changes")],
      ["edit after save", async (p) => { await p.click(cell(1, 1)); await p.keyboard.type("W", { delay: 20 }); await p.keyboard.press("Enter"); }],
      ["save 2", click("text=Save Changes")],
    ],
  },
  {
    name: "editable-url-span",
    src: `root = EditableTable("u", [{type: "url", key: "u", header: "U", width: 400}, {type: "text", key: "t", header: "T", width: 400}], [{id: "1", values: ["javascript:alert(1)", "a"]}, {id: "2", values: ["ok.com", "b"]}])`,
    steps: [
      ["click unsafe url text", click("span.openui-editable-table-display-url")],
      ["click cell edge selects", async (p) => p.click(cell(1, 1), { position: { x: 3, y: 3 } })],
      ["click again edits", async (p) => p.click(cell(1, 1), { position: { x: 3, y: 3 } })],
      ["escape", key("Escape")],
      ["down to valid url", key("ArrowDown")],
    ],
  },
  {
    name: "editable-select",
    src: `root = EditableTable("s", [{type: "select", key: "r", header: "Role", width: 300, options: [{value: "a", label: "Admin"}, {value: "u", label: "User"}, {value: "g", label: "Guest"}]}, {type: "text", key: "t", header: "T", width: 500}], [{id: "1", values: ["a", "x"]}, {id: "2", values: ["", "y"]}, {id: "3", values: ["u", "z"]}])`,
    steps: [
      ["select cell", click(cell(1, 1))],
      ["open", click(cell(1, 1))],
      ["pick User", click("[role=option]:has-text('User')")],
      ["reopen", click(cell(1, 1))],
      ["escape", key("Escape")],
      ["enter opens", key("Enter")],
      ["arrow down in list", key("ArrowDown")],
      ["enter on item", key("Enter")],
      ["f2 opens row 2", key("F2")],
      ["space picks", async (p) => { await p.keyboard.press("ArrowDown"); await p.keyboard.press(" "); }],
      ["tab from closed", key("Tab")],
      ["back and open", async (p) => { await p.keyboard.press("Shift+Tab"); await p.keyboard.press("Enter"); }],
      ["tab in list", key("Tab")],
      ["back, open, shift+tab in list", async (p) => { await p.keyboard.press("Shift+Tab"); await p.keyboard.press("Enter"); await p.keyboard.press("Shift+Tab"); }],
      ["open row 3", async (p) => { await p.click(cell(3, 1)); await p.click(cell(3, 1)); }],
      ["click outside closes", outside],
      ["save", click("text=Save Changes")],
    ],
  },
  {
    name: "editable-date",
    src: `root = EditableTable("d", [{type: "date-single", key: "d", header: "Date", width: 300}, {type: "text", key: "t", header: "T", width: 500}], [{id: "1", values: ["2024-01-15", "x"]}, {id: "2", values: ["", "y"]}])`,
    steps: [
      ["select cell", click(cell(1, 1))],
      ["open", click(cell(1, 1))],
      ["pick 20th", click(".openui-date-picker-renderer-floating-content button:text-is('20')")],
      ["reopen", click(cell(1, 1))],
      ["click input closes", click(cell(1, 1) + " .openui-date-picker-renderer-floating-input-container")],
      ["enter opens", key("Enter")],
      ["escape", key("Escape")],
      ["down, open, outside", async (p) => { await p.keyboard.press("ArrowDown"); await p.keyboard.press("Enter"); await p.waitForTimeout(300); await outside(p); }],
      ["save", click("text=Save Changes")],
    ],
  },
  {
    // Keys faster than the server answers (run with --latency): each lands where it does upstream.
    name: "editable-fast-keys",
    src: people,
    steps: [
      ["focus wrapper", async (p) => p.focus(".openui-editable-table-wrapper")],
      ["tab, enter, type, tab, type, enter", async (p) => {
        for (const k of ["Tab", "Enter"]) { await p.keyboard.press(k); await p.waitForTimeout(70); }
        await p.keyboard.type("hello", { delay: 70 });
        await p.keyboard.press("Tab"); await p.waitForTimeout(70);
        await p.keyboard.type("57", { delay: 70 });
        await p.keyboard.press("Enter");
      }],
      ["arrows then type", async (p) => {
        for (const k of ["ArrowUp", "ArrowLeft", "ArrowDown"]) { await p.keyboard.press(k); await p.waitForTimeout(50); }
        await p.keyboard.type("zz", { delay: 50 }); await p.keyboard.press("Shift+Tab");
      }],
      ["double click and type", async (p) => { await p.dblclick(cell(3, 1)); await p.keyboard.type("hello", { delay: 70 }); await p.keyboard.press("Enter"); }],
      ["save", click("text=Save Changes")],
    ],
  },
  {
    name: "editable-wrapper-tab",
    src: people,
    steps: [
      ["focus wrapper", async (p) => p.focus(".openui-editable-table-wrapper")],
      ["tab selects first", key("Tab")],
      ["tab", key("Tab")],
      ["outside deselects", outside],
      ["focus wrapper again", async (p) => p.focus(".openui-editable-table-wrapper")],
      ["tab again", key("Tab")],
    ],
  },
];

// Shared.
// Our server.
const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-tables-"));
for (const s of scenarios) fs.writeFileSync(path.join(dir, s.name + ".oui"), (s.lib === "chat" ? "// lib: chat\n" : "") + s.src);
await assertPortFree(port);
const srv = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, dir], { stdio: ["ignore", "pipe", "pipe"] });
const guard = guardServer(srv);
srv.stderr.on("data", (d) => verbose && process.stderr.write(d));
let token = null;
for (let i = 0; i < 100 && !token; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { token = JSON.parse(fs.readFileSync(path.join(dir, ".htmx-oui/daemon.json"), "utf8")).token; } catch {}
}
if (!token) { console.error("FAIL: daemon did not start"); guard.stop(); process.exit(2); }
const api = tokenApi(`http://127.0.0.1:${port}`, token);

const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce", timezoneId: "UTC" };
let failures = 0, checks = 0;
let lat = { busy: () => false };
const settle = (page) => settleOurs(page, { busy: () => lat.busy(), latency });
for (const sc of scenarios) {
  if (only && !sc.name.includes(only)) continue;
  const ctxA = await browser.newContext(ctxOpts), ctxB = await browser.newContext(ctxOpts);
  const A = await ctxA.newPage(), B = await ctxB.newPage();
  lat = await addLatency(B, latency);
  const errs = [];
  A.on("pageerror", (e) => errs.push("upstream: " + e.message));
  B.on("pageerror", (e) => errs.push("ours: " + e.message));
  await A.goto("file://" + path.join(here, "../../dist/index.html"));
  await A.evaluate(([src, lib]) => new Promise((resolve) => {
    const { React, createRoot, Renderer, libraries } = window.__Ref;
    window.__events = []; window.__state = null;
    const root = createRoot(document.getElementById("root"));
    root.render(React.createElement(Renderer, { response: src, library: libraries[lib], isStreaming: false,
      onAction: (e) => window.__events.push(JSON.parse(JSON.stringify(e))),
      onStateUpdate: (s) => { window.__state = JSON.parse(JSON.stringify(s)); } }));
    setTimeout(resolve, 300);
  }), [sc.src, sc.lib || "default"]);
  await B.goto(`http://127.0.0.1:${port}/p/${sc.name}`);
  await settle(B);
  const steps = [["initial", async () => {}], ...sc.steps];
  for (const [label, fn] of steps) {
    checks++;
    const problems = [];
    try { await fn(A); } catch (e) { problems.push("upstream step error: " + e.message.split("\n")[0]); }
    await A.waitForTimeout(350);
    try { await fn(B); } catch (e) { problems.push("ours step error: " + e.message.split("\n")[0]); }
    await settle(B);
    const [da, db] = [await A.evaluate(normalize, pageOpts), await B.evaluate(normalize, pageOpts)];
    if (da !== db) problems.push("DOM:\n" + diffLines(da, db));
    const evA = await A.evaluate(() => window.__events);
    const evB = (await api(`/api/events/${sc.name}`)).map((e) => e.event ?? e.Event ?? e);
    const nA = canonJSON(evA), nB = canonJSON(evB);
    if (nA !== nB) problems.push("events:\n  upstream " + nA + "\n  ours     " + nB);
    const stA = await A.evaluate(() => window.__state);
    const stB = (await api(`/api/state/${sc.name}`)).state;
    // Upstream reports state only on changes (onStateUpdate); before that there is nothing to compare.
    if (stA !== null) {
      const sA = canonJSON(stA || {}), sB = canonJSON(stB || {});
      if (sA !== sB) problems.push("state:\n  upstream " + sA + "\n  ours     " + sB);
    }
    if (errs.length) { problems.push("page errors: " + errs.join("; ")); errs.length = 0; }
    if (problems.length) {
      failures++;
      console.log(`FAIL ${sc.name} / ${label}\n  ` + problems.join("\n").split("\n").join("\n  "));
    } else console.log(`ok   ${sc.name} / ${label}`);
  }
  await ctxA.close(); await ctxB.close();
}
await browser.close();
guard.stop();
finish(checks, failures, "steps match", latency ? ` (latency ${latency} ms)` : "");
