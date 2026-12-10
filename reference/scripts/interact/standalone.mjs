// Interaction check for `htmx-oui render --standalone` (docs/adr/0011): a page exported to a
// file has no server, so components whose content upstream mounts on demand (Tabs, Accordion,
// SectionBlock, Table pagination, in both libraries) mount it from templates in the page.
// Drives the same clicks and keys on the upstream React page and on the exported file, and
// compares after every step the normalized DOM of #root, portals and focus, as layout.mjs
// does. On the exported page it also requires no page errors, no console errors and no
// requests other than the file itself and data: URLs.
//
// "needs-server" scenarios click things that need the daemon (actions, form state): the
// export must show its notice, send nothing and throw nothing (no DOM comparison).
//
// Usage: node scripts/interact/standalone.mjs [--bin ../htmx-oui] [--only name]
import { createRequire } from "node:module";
import { execSync, execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { offline } from "../offline.mjs";
import { normalize, diff } from "./compare.mjs";
import { finish, parseArgs } from "./harness.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const { bin, only } = parseArgs({ only: null });

const T = ".openui-tabs-trigger";
const A = ".openui-accordion-trigger";
const S = ".openui-foldable-section-trigger";
const nums = (n, f) => Array.from({ length: n }, (_, i) => f(i + 1)).join(", ");
const scenarios = [
  {
    name: "tabs-mouse-keyboard",
    src: `root = Stack([Button("before"), tabs])
tabs = Tabs([TabItem("a", "Alpha", [CardHeader("A body")]), TabItem("b", "Beta", [CardHeader("B body"), Button("in b")]), TabItem("c", "Gamma", [CardHeader("C body")])])`,
    steps: [
      ["click", `${T} >> nth=1`],
      ["press", null, "ArrowRight"],
      ["press", null, "ArrowRight"],
      ["press", null, "End"],
      ["press", null, "Home"],
      ["press", null, "ArrowLeft"],
      ["press", null, "Shift+Tab"],
      ["press", null, "Tab"],
      ["press", null, "Tab"],
      ["click", `${T} >> nth=0`],
      ["press", null, "Enter"],
    ],
  },
  {
    name: "tabs-overflow",
    src: `root = Stack([tabs])
tabs = Tabs([TabItem("a", "Alpha quarterly report", [CardHeader("A")]), TabItem("b", "Beta numbers overview", [CardHeader("B")]), TabItem("c", "Gamma long label here", [CardHeader("C")]), TabItem("d", "Delta even longer label", [CardHeader("D")]), TabItem("e", "Epsilon", [CardHeader("E")]), TabItem("f", "Zeta extra wide trigger text", [CardHeader("F")]), TabItem("g", "Eta trailing label", [CardHeader("G")])])`,
    steps: [
      ["click", ".openui-tabs-scroll-right"],
      ["click", `${T} >> nth=5`],
      ["click", `${T} >> nth=6`],
      ["click", ".openui-tabs-scroll-left"],
    ],
  },
  {
    // Remount semantics: a nested component's state resets when its pane is unmounted and mounted again.
    name: "tabs-nested",
    src: `root = Stack([Card([tabs])])
tabs = Tabs([TabItem("one", "One", [inner, Separator()]), TabItem("two", "Two", [CardHeader("2")])])
inner = Tabs([TabItem("x", "Inner X", [acc]), TabItem("y", "Inner Y", [CardHeader("y")])])
acc = Accordion([AccordionItem("p", "Panel", [Steps([StepsItem("S", "d")])]), AccordionItem("q", "Q", [CardHeader("q body")])])`,
    steps: [
      ["click", `${A} >> nth=1`],
      ["click", `${T} >> nth=3`],
      ["click", `${T} >> nth=2`],
      ["click", `${T} >> nth=1`],
      ["click", `${T} >> nth=0`],
      ["click", `${A} >> nth=0`],
      ["click", `${A} >> nth=0`],
    ],
  },
  {
    name: "accordion",
    src: `root = Stack([acc])
acc = Accordion([AccordionItem("one", "Section one", [CardHeader("Inside one"), Button("Act")]), AccordionItem("two", "Section two", [CardHeader("Inside two", "sub")]), AccordionItem("three", "Section three", [CardHeader("Inside three")])])`,
    steps: [
      ["click", `${A} >> nth=1`],
      ["click", `${A} >> nth=1`],
      ["press", null, "ArrowDown"],
      ["press", null, "Enter"],
      ["press", null, "ArrowUp"],
      ["press", null, "End"],
      ["press", null, "Home"],
      ["press", null, " "],
      ["click", `${A} >> nth=2`],
    ],
  },
  {
    name: "accordion-edge",
    src: `root = Stack([a1, a3])
a1 = Accordion([AccordionItem("", "Empty value first", [CardHeader("never auto-opened")]), AccordionItem("x", "Second", [CardHeader("x")])])
a3 = Accordion([AccordionItem("one", "", [CardHeader("no trigger text")]), AccordionItem("two", "Two", []), AccordionItem("three", "Three", [Tabs([TabItem("t", "T", [CardHeader("t")]), TabItem("u", "U", [CardHeader("u")])])])])`,
    steps: [
      ["click", `${A} >> nth=0`],
      ["click", `${A} >> nth=1`],
      ["click", `${A} >> nth=4`],
      ["click", `${T} >> nth=1`],
      ["click", `${A} >> nth=3`],
      ["click", `${A} >> nth=4`],
    ],
  },
  {
    name: "chat-sections",
    lib: "chat",
    src: `root = Card([sb])
sb = SectionBlock([SectionItem("a", "Intro", [CardHeader("Intro body")]), SectionItem("b", "Next", [Tabs([TabItem("x", "X", [CardHeader("x")]), TabItem("y", "Y", [CardHeader("y")])])]), SectionItem("c", "Last", [CardHeader("Last body")])])`,
    steps: [
      ["click", `${S} >> nth=1`],
      ["click", `${T} >> nth=1`],
      ["click", `${S} >> nth=0`],
      ["press", null, "ArrowDown"],
      ["press", null, "Enter"],
      ["click", `${S} >> nth=1`],
      ["click", `${S} >> nth=2`],
    ],
  },
  {
    name: "chat-layout",
    lib: "chat",
    src: `root = Card([tabs, acc, car])
tabs = Tabs([TabItem("x", "X", [CardHeader("x body")]), TabItem("y", "Y", [CardHeader("y"), Accordion([AccordionItem("i", "I", [CardHeader("i body")]), AccordionItem("j", "J", [CardHeader("j body")])])])])
acc = Accordion([AccordionItem("p", "P", [CardHeader("p body")]), AccordionItem("q", "Q", [CardHeader("q body")])])
car = Carousel([[CardHeader("c1")], [CardHeader("c2")]], "card")`,
    steps: [
      ["click", `${T} >> nth=1`],
      ["click", `${A} >> nth=1`],
      ["click", `${A} >> nth=3`],
      ["click", `${A} >> nth=2`],
      ["click", `${T} >> nth=0`],
      ["click", `${T} >> nth=1`],
    ],
  },
  {
    name: "carousel",
    src: `root = Stack([car])
car = Carousel([[CardHeader("Slide 1", "a")], [CardHeader("Slide 2")], [CardHeader("Slide 3")], [CardHeader("Slide 4")], [CardHeader("Slide 5")], [CardHeader("Slide 6")]])`,
    steps: [
      ["click", ".openui-carousel-button-right button"],
      ["click", ".openui-carousel-button-right button"],
      ["click", ".openui-carousel-button-left button"],
      ["click", ".openui-carousel-button-right button"],
    ],
  },
  {
    name: "table-paging",
    src: `root = Table([Col("N", [${nums(23, (i) => i)}]), Col("Sq", [${nums(23, (i) => i * i)}], "number")])`,
    steps: [
      ["click", "[aria-label='Next page']"],
      ["click", "[aria-label='Next page']"],
      ["click", "[aria-label='Previous page']"],
      ["click", "[aria-label='Previous page']"],
    ],
  },
  {
    name: "table-in-tab",
    src: `root = Stack([Tabs([TabItem("a", "A", [CardHeader("a")]), TabItem("b", "Tables", [Table([Col("N", [${nums(12, (i) => i)}]), Col("Tag", [${nums(12, (i) => `Tag("t${i}")`)}])])])])])`,
    steps: [
      ["click", `${T} >> nth=1`],
      ["click", "[aria-label='Next page']"],
      ["click", `${T} >> nth=0`],
      ["click", `${T} >> nth=1`],
      ["click", "[aria-label='Next page']"],
    ],
  },
  {
    // A chart in a pane mounts when the pane does, at its real size (not hidden at 0x0).
    name: "chart-in-tab",
    src: `root = Stack([Tabs([TabItem("a", "A", [CardHeader("a")]), TabItem("b", "Chart", [BarChart(["Mon", "Tue", "Wed"], [Series("Builds", [3, 7, 5])])])])])`,
    steps: [
      ["click", `${T} >> nth=1`],
      ["click", `${T} >> nth=0`],
      ["click", `${T} >> nth=1`],
    ],
  },
  {
    name: "modal-open-close",
    src: `$show = true
root = Stack([CardHeader("Page"), Modal("Edit item", $show, [CardHeader("Body")], "sm")])`,
    steps: [["press", null, "Escape"]],
  },
  {
    name: "modal-overlay",
    src: `$show = true
root = Stack([CardHeader("Page"), Modal("Edit item", $show, [CardHeader("Body")], "sm")])`,
    steps: [["mouse", null, [5, 590]]],
  },
  {
    name: "modal-close-button",
    src: `$show = true
root = Stack([CardHeader("Page"), Modal("Edit item", $show, [CardHeader("Body")], "sm")])`,
    steps: [["click", ".openui-modal-close"]],
  },
];

// Interactions that need the daemon: the export shows its notice and sends nothing.
const needsServer = [
  { name: "button-action", src: `root = Stack([Button("Send", @ToAssistant("hi"))])`, steps: [["click", "text=Send"]] },
  { name: "checkbox", src: `root = Form("f", Buttons([]), [FormControl("Pick", CheckBoxGroup("c", [CheckBoxItem("One", "", "one")]))])`,
    steps: [["click", "[role=checkbox]"]] },
  // Typing works natively (the field shows what was typed, as upstream's does), so it shows
  // no notice; the value is not stored anywhere.
  { name: "input", compare: true, notice: false, src: `root = Form("f", Buttons([]), [FormControl("Name", Input("name", "Your name", "text", {required: true}))])`,
    steps: [["type", "input", "abc"], ["press", null, "Tab"]] },
  { name: "slider", compare: true, notice: false, src: `root = Stack([Slider("s", "continuous", 0, 10, 1, [4])])`,
    steps: [["focus", "[role=slider]"], ["press", null, "ArrowRight"]] },
  { name: "modal-open", src: `$show = false
root = Stack([Button("Open", Action([@Set($show, true)])), Modal("Edit item", $show, [CardHeader("Body")])])`, steps: [["click", "text=Open"]] },
];

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-standalone-"));
function exportPage(s) {
  const f = path.join(tmp, s.name + ".oui");
  fs.writeFileSync(f, (s.lib ? `// lib: ${s.lib}\n` : "") + s.src + "\n");
  const html = execFileSync(bin, ["render", "--standalone", f], { encoding: "utf8" });
  const out = path.join(tmp, s.name + ".html");
  fs.writeFileSync(out, html);
  return "file://" + out;
}

const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1 };
let failed = 0, checked = 0;
// No styles; htmx classes kept; the export's notice is checked on its own.
const cmpOpts = { styles: false, dropClass: null, skipPortals: "[data-oui-standalone-notice]" };

// Our exported page, with the checks every step makes: page errors, console errors, requests.
async function openOurs(url) {
  const p = await (await browser.newContext(ctxOpts)).newPage();
  const bad = [];
  p.on("pageerror", (e) => bad.push("page error: " + e.message));
  p.on("console", (m) => { if (m.type() === "error") bad.push("console error: " + m.text()); });
  p.on("request", (r) => { if (r.url() !== url && !r.url().startsWith("data:")) bad.push("request: " + r.method() + " " + r.url()); });
  p.on("requestfailed", (r) => { if (r.url() !== url) bad.push("request failed: " + r.url()); });
  await p.goto(url);
  return { p, bad };
}

async function doStep(pages, action, sel, arg) {
  for (const p of pages) {
    if (action === "click") await p.locator(sel).click();
    else if (action === "press") await p.keyboard.press(arg);
    else if (action === "type") await p.locator(sel).pressSequentially(arg);
    else if (action === "focus") await p.locator(sel).focus();
    else if (action === "mouse") await p.mouse.click(arg[0], arg[1]);
  }
}

for (const s of scenarios) {
  if (only && !s.name.includes(only)) continue;
  const ref = await (await browser.newContext(ctxOpts)).newPage();
  const refErrs = [];
  ref.on("pageerror", (e) => refErrs.push(e.message));
  await ref.goto("file://" + path.join(here, "../../dist/index.html"));
  await ref.evaluate(([src, lib]) => window.renderRef(src, lib, false), [(s.lib ? `// lib: ${s.lib}\n` : "") + s.src, s.lib || "default"]);
  const { p: ours, bad } = await openOurs(exportPage(s));
  const settle = async () => { await ref.waitForTimeout(600); await ours.waitForTimeout(600); };
  await settle();
  const snap = async (label) => {
    checked++;
    const [a, b] = [await ref.evaluate(normalize, cmpOpts), await ours.evaluate(normalize, cmpOpts)];
    const problems = [];
    if (a !== b) problems.push("dom/focus:\n" + diff(a, b));
    if (await ours.evaluate(() => !!document.querySelector("body > [data-oui-standalone-notice]"))) problems.push("unexpected server notice");
    if (bad.length) problems.push(bad.splice(0).join("\n"));
    if (refErrs.length) problems.push("upstream page errors: " + refErrs.splice(0).join("; "));
    if (problems.length) { failed++; console.log(`FAIL ${s.name} ${label}\n${problems.join("\n")}\n`); }
    else console.log(`ok   ${s.name} ${label}`);
  };
  await snap("initial");
  for (const [i, [action, sel, arg]] of s.steps.entries()) {
    await doStep([ref, ours], action, sel, arg);
    await settle();
    await snap(`step ${i + 1} ${action} ${sel ?? arg}`);
  }
  await ref.context().close();
  await ours.context().close();
}

for (const s of needsServer) {
  if (only && !s.name.includes(only)) continue;
  const { p: ours, bad } = await openOurs(exportPage(s));
  let ref = null;
  if (s.compare) {
    ref = await (await browser.newContext(ctxOpts)).newPage();
    await ref.goto("file://" + path.join(here, "../../dist/index.html"));
    await ref.evaluate(([src, lib]) => window.renderRef(src, lib, false), [s.src, "default"]);
  }
  await ours.waitForTimeout(300);
  const before = ref ? null : await ours.evaluate(normalize, cmpOpts);
  for (const [i, [action, sel, arg]] of s.steps.entries()) {
    checked++;
    await doStep(ref ? [ref, ours] : [ours], action, sel, arg);
    await ours.waitForTimeout(300);
    const problems = [];
    const shown = await ours.evaluate(() => !!document.querySelector("body > [data-oui-standalone-notice]"));
    if (s.notice === false ? shown : !shown) problems.push(shown ? "notice shown for a control that works here" : "no notice shown");
    if (bad.length) problems.push(bad.splice(0).join("\n"));
    if (problems.length) { failed++; console.log(`FAIL needs-server ${s.name} step ${i + 1}\n${problems.join("\n")}\n`); }
    else console.log(`ok   needs-server ${s.name} step ${i + 1} ${action} ${sel ?? arg}`);
  }
  // Nothing the server would have rendered changed; or, with compare, the page shows what
  // upstream's does.
  const after = await ours.evaluate(normalize, cmpOpts);
  checked++;
  const strip = (x) => x.replace(/\n== focus .*/, "");
  const want = ref ? await ref.evaluate(normalize, cmpOpts) : before;
  const same = ref ? want === after : strip(want) === strip(after);
  if (!same) { failed++; console.log(`FAIL needs-server ${s.name} DOM ${ref ? "differs from upstream" : "changed"}:\n${diff(want, after)}\n`); }
  else console.log(`ok   needs-server ${s.name} DOM ${ref ? "matches upstream" : "unchanged"}`);
  await ours.context().close();
  if (ref) await ref.context().close();
}

await browser.close();
fs.rmSync(tmp, { recursive: true, force: true });
finish(checked, failed, "checkpoints match");
