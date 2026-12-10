// Interaction check for file edits, the agent's main loop: renders program A on the upstream
// React page and in the daemon, optionally runs steps on both, then gives both program B
// (root.render with the new response upstream, a write of the file to the daemon) and
// compares the normalized DOM of #root, the portals under <body> and the focused element,
// before and after the edit. Cases cover a server push while a Modal, a Select or the gallery
// is open, and edits that put another component where one with client behavior was.
//
// It also checks, daemon only, that text typed into a field while its request waits behind
// a slow one is not reset by the slow one's answer, and that a field edit whose request failed
// is kept and re-sent once requests go through (edit-retry).
//
// Usage: node scripts/interact/edit.mjs [--bin ../htmx-oui] [--port 7406] [--only name]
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
const fixtures = path.join(here, "../../../testdata/fidelity");

const { bin, port, only } = parseArgs({ port: 7406, only: null });

const fixture = (p) => fs.readFileSync(path.join(fixtures, p), "utf8");
const PNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";
const modal = (t) => `$a = false
root = Stack([CardHeader("${t}"), Button("Open", Action([@Set($a, true)])), Modal("M", $a, [CardHeader("Body ${t}"), Form("f", Buttons([Button("Go")]), [FormControl("N", Input("n"))])])])`;
const gallery = (t) => `root = Stack([CardHeader("${t}"), ImageGallery([${[1, 2, 3].map((i) => `{src: "${PNG}", alt: "img ${i}"}`).join(", ")}])])`;
const select = (t) => `root = Stack([CardHeader("${t}"), Select("s", [SelectItem("a", "Apple"), SelectItem("b", "Berry")], "pick")])`;

// Steps: [action, selector?, arg?]. Selectors are Playwright selectors, resolved on both pages.
const cases = [
  // A server push while something is open in a portal keeps it open with the new content.
  { name: "push-modal-open", a: modal("one"), steps: [["click", "text=Open"]], b: modal("two") },
  { name: "push-modal-typed", a: modal("one"), steps: [["click", "text=Open"], ["type", ".openui-modal-body input", "hi"]], b: modal("two") },
  { name: "edit-opens-modal", a: modal("one"), b: modal("two").replace("$a = false", "$a = true") },
  { name: "push-select-open", a: select("one"), steps: [["click", "button[role=combobox]"]], b: select("two") },
  { name: "push-gallery-open", a: gallery("one"), steps: [["click", ".openui-gallery__image >> nth=1"]], b: gallery("two") },
  // Another component where one with client behavior was: nothing of the old one carries over.
  { name: "tabs-to-nested-tabs", a: fixture("layout/tabs-basic.oui"), b: fixture("layout/tabs-nested.oui") },
  { name: "accordion-to-carousel", a: fixture("layout/accordion-edge.oui"), b: fixture("layout/carousel-basic.oui") },
  { name: "image-block-to-image-text", a: fixture("content/image-block.oui"), b: fixture("content/image-text.oui") },
  { name: "context-cards-to-edges", a: fixture("content/context-cards.oui"), b: fixture("content/edges.oui") },
  // Behaviors inside an open Modal measure after the Modal moves under <body>, not while hidden.
  { name: "modal-accordion-tabs", a: `$a = true
root = Stack([Modal("M", $a, [Accordion([AccordionItem("q", "Question", [CardHeader("Answer")])]), Tabs([TabItem("x", "X", [CardHeader("x")]), TabItem("y", "Y", [CardHeader("y")])])])])`,
    steps: [["click", ".openui-modal-body .openui-tabs-trigger >> nth=1"]], b: fixture("layout/listblock.oui") },
  // The removed sources carousel's observers fire once more for the detached node.
  { name: "sources-carousel-to-steps", a: fixture("layout/chat-sources.oui"), b: fixture("layout/chat-steps-list.oui"), lib: "chat" },
  { name: "chart-to-text", a: `root = Stack([BarChart(["a", "b"], [Series("s", [1, 2])])])`, b: `root = Stack([TextContent("gone"), PieChart(["a", "b"], [1, 2])])` },
  { name: "gallery-to-text", a: gallery("one"), b: `root = Stack([Card([TextContent("x")]), TextContent("y")])` },
  { name: "stack-to-card", a: `root = Stack([TextContent("hello"), Button("x")])`, b: `root = Stack([Card([TextContent("hello"), Button("x")])])` },
  // The same component edited in place keeps what the person did.
  { name: "typed-input-label-edit", a: `root = Stack([Form("f", Buttons([Button("Go", @ToAssistant("s"))]), [FormControl("Name", Input("n", "ph"))])])`,
    steps: [["type", "input", "hello"]],
    b: `root = Stack([Form("f", Buttons([Button("Send", @ToAssistant("s"))]), [FormControl("Your name", Input("n", "ph2")), FormControl("Mail", Input("m"))])])` },
  { name: "selected-tab-kept", a: `root = Stack([Tabs([TabItem("a", "A", [CardHeader("a")]), TabItem("b", "B", [CardHeader("b")])])])`,
    steps: [["click", ".openui-tabs-trigger >> nth=1"]],
    b: `root = Stack([Tabs([TabItem("a", "A", [CardHeader("a2")]), TabItem("b", "B", [CardHeader("b2")]), TabItem("c", "C", [CardHeader("c")])])])` },
  { name: "selected-tab-removed", a: `root = Stack([Tabs([TabItem("a", "A", [CardHeader("a")]), TabItem("b", "B", [CardHeader("b")])])])`,
    steps: [["click", ".openui-tabs-trigger >> nth=1"]],
    b: `root = Stack([Tabs([TabItem("a", "A", [CardHeader("a2")]), TabItem("c", "C", [CardHeader("c")])])])` },
  { name: "checkbox-items-change", a: `root = Stack([CheckBoxGroup("c", [CheckBoxItem("One", "", "one"), CheckBoxItem("Two", "", "two")])])`,
    steps: [["click", "[role=checkbox] >> nth=1"]],
    b: `root = Stack([CheckBoxGroup("c", [CheckBoxItem("Zero", "", "zero"), CheckBoxItem("One", "", "one"), CheckBoxItem("Two", "", "two")])])` },
  { name: "select-chosen-edit", a: select("one"), steps: [["click", "button[role=combobox]"], ["click", "[role=option] >> nth=1"]],
    b: `root = Stack([TextContent("new"), Select("s", [SelectItem("a", "Apple"), SelectItem("b", "Blueberry")], "pick")])` },
  { name: "table-page-data-edit", a: `root = Stack([Table([Col("N", [${Array.from({ length: 23 }, (_, i) => i + 1).join(", ")}])])])`,
    steps: [["click", "button:has(svg.lucide-chevron-right) >> nth=-1"]], b: `root = Stack([Table([Col("N", [1, 2, 3, 4, 5])])])` },
  { name: "slider-moved-edit", a: `root = Stack([Slider("s", "continuous", 0, 100, 1, [20])])`,
    steps: [["click", "[role=slider]"], ["press", null, "ArrowRight"], ["press", null, "ArrowRight"]],
    b: `root = Stack([CardHeader("t"), Slider("s", "continuous", 0, 200, 1, [20])])` },
  // React clears the style of an element it updates and leaves style=""; an element of another
  // component in the same place is mounted fresh, with no style attribute.
  { name: "style-cleared-same-component", a: `root = Stack([TextContent("a", "large")])`, b: `root = Stack([TextContent("a")])` },
  { name: "style-gone-other-component", a: `root = Stack([Stack([TextContent("a")], "row", "xl")])`, b: `root = Stack([TextContent("a")])` },
];

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-edit-"));
const file = (name) => path.join(tmp, name + ".oui");
for (const c of cases) fs.writeFileSync(file(c.name), c.a + "\n");
fs.writeFileSync(file("typed-queued"), `$n = 0
root = Stack([Button("Bump", Action([@Set($n, $n + 1)])), TextContent("n=" + $n), Input("a", "first"), Input("b", "second")])
`);
fs.writeFileSync(file("edit-retry"), `root = Stack([CardHeader("one"), Input("a", "first")])\n`);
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
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce" };
let failed = 0, checked = 0;

async function doStep(pages, action, sel, arg) {
  for (const p of pages) {
    if (action === "click") await p.locator(sel).first().click();
    else if (action === "type") { await p.locator(sel).first().click(); await p.keyboard.type(arg); }
    else if (action === "press") await p.keyboard.press(arg);
  }
}

for (const c of cases) {
  if (only && !c.name.includes(only)) continue;
  const ref = await (await browser.newContext(ctxOpts)).newPage();
  const ours = await (await browser.newContext(ctxOpts)).newPage();
  const errs = [];
  for (const p of [ref, ours]) p.on("pageerror", (e) => errs.push(e.message));
  await ref.goto("file://" + path.join(here, "../../dist/index.html"));
  await ref.evaluate(([src, lib]) => {
    const { React, createRoot, Renderer, libraries } = window.__Ref;
    const root = createRoot(document.getElementById("root"));
    window.__set = (s) => root.render(React.createElement(Renderer, { response: s, library: libraries[lib], isStreaming: false, onAction: () => {} }));
    window.__set(src);
  }, [c.a, c.lib || "default"]);
  await ours.goto(`${info.url}/p/${c.name}`);
  await networkIdle(ours);
  const settle = async () => { await ref.waitForTimeout(600); await networkIdle(ours); await ours.waitForTimeout(600); };
  await settle();
  const snap = async (label) => {
    checked++;
    const [a, b] = [await ref.evaluate(normalize), await ours.evaluate(normalize)];
    const problems = [];
    if (a !== b) problems.push("dom/focus:\n" + diff(a, b));
    if (errs.length) problems.push("page errors: " + errs.splice(0).join("; "));
    if (problems.length) { failed++; console.log(`FAIL ${c.name} ${label}\n${problems.join("\n")}\n`); }
    else console.log(`ok   ${c.name} ${label}`);
  };
  await snap("A");
  for (const [i, [action, sel, arg]] of (c.steps || []).entries()) {
    await doStep([ref, ours], action, sel, arg);
    await settle();
    await snap(`step ${i + 1} ${action} ${sel ?? arg}`);
  }
  const gen = await ours.evaluate(() => Number(document.body.getAttribute("data-oui-gen") || "0"));
  await ref.evaluate((s) => window.__set(s), c.b);
  fs.writeFileSync(file(c.name), c.b + "\n");
  try {
    await ours.waitForFunction((g) => Number(document.body.getAttribute("data-oui-gen") || "0") > g, gen, { timeout: 5000 });
  } catch { errs.push("the daemon's page did not show the edit within 5 s"); }
  await settle();
  await snap("B");
  await ref.context().close();
  await ours.context().close();
}

// Daemon only: a field edit waiting in the request queue behind a slow request keeps its text
// when the slow request's answer lands.
if (!only || "typed-queued".includes(only)) {
  const p = await (await browser.newContext(ctxOpts)).newPage();
  await p.goto(`${info.url}/p/typed-queued`);
  await networkIdle(p);
  await p.route("**/ev", async (r) => { await new Promise((x) => setTimeout(x, 1500)); await r.continue(); });
  await p.click("text=Bump");
  await p.locator("input").nth(0).click();
  await p.keyboard.type("abc");
  await p.keyboard.press("Tab");
  const seen = new Set();
  for (let i = 0; i < 12; i++) {
    seen.add(await p.evaluate(() => document.querySelector("input").value));
    await p.waitForTimeout(400);
  }
  const n = await p.evaluate(() => (document.getElementById("root").innerText.match(/n=\d+/) || [""])[0]);
  checked++;
  if (seen.size !== 1 || !seen.has("abc") || n !== "n=1") {
    failed++;
    console.log(`FAIL typed-queued: the field showed ${JSON.stringify([...seen])}, page ${n}`);
  } else console.log("ok   typed-queued text kept while its request waited");
  await p.context().close();
}

// Daemon only: a field edit whose request fails (no connection) stays pending: a push meanwhile
// doesn't reset the field, and the edit reaches the daemon once requests go through again.
if (!only || "edit-retry".includes(only)) {
  const p = await (await browser.newContext(ctxOpts)).newPage();
  const problems = [];
  await p.goto(`${info.url}/p/edit-retry`);
  await networkIdle(p);
  let block = true, aborted = 0;
  await p.route("**/ev", (r) => { if (block) { aborted++; return r.abort("connectionrefused"); } return r.continue(); });
  await p.locator("input").click();
  await p.keyboard.type("abc");
  await p.keyboard.press("Tab");
  await p.waitForTimeout(800);
  const push = async (t) => {
    fs.writeFileSync(file("edit-retry"), `root = Stack([CardHeader("${t}"), Input("a", "first")])\n`);
    try { await p.waitForFunction((x) => document.body.innerText.includes(x), t, { timeout: 5000 }); } catch { problems.push(`the push of "${t}" did not show within 5 s`); }
    await p.waitForTimeout(500);
    return p.evaluate(() => document.querySelector("input").value);
  };
  const v1 = await push("two");
  if (!aborted) problems.push("no /ev request was made (and failed) for the typed text");
  if (v1 !== "abc") problems.push(`a push while the edit was unsent reset the field to ${JSON.stringify(v1)}`);
  block = false;
  let stored = "";
  for (let i = 0; i < 60 && !stored.includes("abc"); i++) {
    await p.waitForTimeout(100);
    stored = JSON.stringify((await (await fetch(`${info.url}/api/state/edit-retry`, { headers: { "X-Oui-Token": info.token } })).json()).state);
  }
  if (!stored.includes("abc")) problems.push(`6 s after requests went through again, the daemon's state is ${stored}, without "abc"`);
  const v3 = await push("three");
  if (v3 !== "abc") problems.push(`after the retry, a push shows the field as ${JSON.stringify(v3)}`);
  checked++;
  if (problems.length) { failed++; console.log(`FAIL edit-retry (${aborted} requests failed)\n${problems.join("\n")}\n`); }
  else console.log("ok   edit-retry failed field edit re-sent once requests go through");
  await p.context().close();
}

await browser.close();
guard.stop();
fs.rmSync(tmp, { recursive: true, force: true });
finish(checked, failed, "checkpoints match");
