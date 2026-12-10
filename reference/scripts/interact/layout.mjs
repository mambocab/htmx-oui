// Interaction check for the layout group (Tabs, Accordion, SectionBlock, Carousel, Modal,
// ListBlock, FollowUpBlock, chat Card sources): drives the same steps on the upstream React
// page and on htmx-oui served live, and compares after every step the normalized DOM of #root,
// the portals under <body>, the focused element, host events, and window.open calls.
//
// Usage: node scripts/interact/layout.mjs [--bin ../htmx-oui] [--port 7401] [--only name]
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { normalize, diff } from "./compare.mjs";
import { finish, parseArgs, tokenApi } from "./harness.mjs";
import { networkIdle, offline } from "../offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const { bin, port, only } = parseArgs({ port: 7401, only: null });

// Steps: [action, selector?, arg?]. Selectors are Playwright selectors, resolved on both pages.
const T = ".openui-tabs-trigger";
const A = ".openui-accordion-trigger";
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
      ["click", "text=before"],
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
      ["click", ".openui-tabs-scroll-right"],
      ["click", ".openui-tabs-scroll-left"],
      ["click", `${T} >> nth=5`],
      ["click", `${T} >> nth=6`],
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
    name: "chat-sections",
    lib: "chat",
    src: `root = Card([sb])
sb = SectionBlock([SectionItem("a", "Intro", [CardHeader("Intro body")]), SectionItem("b", "Next", [Tabs([TabItem("x", "X", [CardHeader("x")]), TabItem("y", "Y", [CardHeader("y")])])]), SectionItem("c", "Last", [CardHeader("Last body")])])`,
    steps: [
      ["click", ".openui-foldable-section-trigger >> nth=1"],
      ["click", ".openui-tabs-trigger >> nth=1"],
      ["click", ".openui-foldable-section-trigger >> nth=0"],
      ["press", null, "ArrowDown"],
      ["press", null, "Enter"],
      ["click", ".openui-foldable-section-trigger >> nth=1"],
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
      ["click", ".openui-carousel-button-right button"],
      ["click", ".openui-carousel-button-right button"],
    ],
  },
  {
    name: "modal",
    src: `$show = false
root = Stack([Button("Open", Action([@Set($show, true)])), Modal("Edit item", $show, [CardHeader("Body"), Button("Inside")], "sm")])`,
    steps: [
      ["click", "text=Open"],
      ["press", null, "Escape"],
      ["click", "text=Open"],
      ["click", ".openui-modal-close"],
      ["click", "text=Open"],
      ["mouse", null, [5, 590]],
      ["click", "text=Open"],
      ["click", "text=Inside"],
    ],
  },
  {
    name: "lists",
    lib: "chat",
    src: `root = Card([list, fu])
list = ListBlock([ListItem("Plain", "no action"), ListItem("Ask", "sends", null, "Go", @ToAssistant("Tell me about Ask"))])
fu = FollowUpBlock([FollowUpItem("Tell me more"), FollowUpItem("What else?")])`,
    steps: [
      ["click", ".openui-list-item >> nth=0"],
      ["click", ".openui-list-item >> nth=1"],
      ["click", ".openui-follow-up-item >> nth=1"],
      ["press", null, "Enter"],
    ],
  },
  {
    name: "sources",
    lib: "chat",
    src: `root = Card([CardHeader("Sources"), TextContent("See [1] and [2].")], srcs)
srcs = [{title: "One title", sourceName: "Site one", url: "https://one.example.com/x"}, {title: "Two", sourceName: "Two", url: "javascript:alert(1)"}, {title: "Three", sourceName: "Three"}, {title: "Four", sourceName: "Four", url: "https://four.example.org"}, {title: "Five", sourceName: "Five", url: "https://five.example.org"}, {title: "Six", sourceName: "Six", url: "https://six.example.org"}, {title: "Seven", sourceName: "Seven", url: "https://seven.example.org"}]`,
    steps: [
      ["click", ".openui-listed-source-item >> nth=0"],
      ["click", ".openui-listed-source-item >> nth=1"],
      ["click", ".openui-listed-source-item >> nth=2"],
      ["click", ".openui-listed-sources-header__buttons button >> nth=1"],
      ["click", ".openui-listed-sources-header__buttons button >> nth=0"],
      ["focus", ".openui-listed-source-item >> nth=3"],
      ["press", null, "Enter"],
      ["press", null, " "],
    ],
  },
];

// Streaming scenarios: chunks arrive one by one with isStreaming=true, then the stream ends;
// after it, ordinary steps run.
const streams = [
  {
    name: "stream-tabs",
    chunks: [
      `root = Stack([tabs])\ntabs = Tabs([t1, t2, t3])\nt1 = TabItem("a", "A", [CardHeader("first")])\n`,
      `t2 = TabItem("b", "B", [CardHeader("second")])\n`,
      `t3 = TabItem("c", "C", [CardHeader("third")])\n`,
    ],
    steps: [["click", `${T} >> nth=0`]],
  },
  {
    name: "stream-tabs-user",
    chunks: [
      `root = Stack([tabs])\ntabs = Tabs([t1, t2, t3])\nt1 = TabItem("a", "A", [CardHeader("first")])\nt2 = TabItem("b", "B", [CardHeader("second")])\n`,
      "CLICK:" + `${T} >> nth=0`,
      `t3 = TabItem("c", "C", [CardHeader("third")])\n`,
    ],
    steps: [],
  },
  {
    name: "stream-accordion",
    chunks: [
      `root = Stack([acc])\nacc = Accordion([a1, a2, a3])\na1 = AccordionItem("one", "One", [CardHeader("1")])\n`,
      `a2 = AccordionItem("two", "Two", [CardHeader("2")])\n`,
      `a3 = AccordionItem("three", "Three", [CardHeader("3")])\n`,
    ],
    steps: [["click", `${A} >> nth=0`]],
  },
  {
    name: "stream-sections",
    lib: "chat",
    chunks: [
      `root = Card([sb])\nsb = SectionBlock([s1, s2, s3])\ns1 = SectionItem("a", "Intro", [CardHeader("Intro body")])\n`,
      `s2 = SectionItem("b", "Next", [CardHeader("Next body")])\n`,
      `s3 = SectionItem("c", "Last", [CardHeader("Last body")])\n`,
    ],
    steps: [["click", ".openui-foldable-section-trigger >> nth=2"]],
  },
  {
    name: "stream-sections-user",
    lib: "chat",
    chunks: [
      `root = Card([sb])\nsb = SectionBlock([s1, s2, s3])\ns1 = SectionItem("a", "Intro", [CardHeader("Intro body")])\ns2 = SectionItem("b", "Next", [CardHeader("Next body")])\n`,
      "CLICK:.openui-foldable-section-trigger >> nth=1",
      `s3 = SectionItem("c", "Last", [CardHeader("Last body")])\n`,
    ],
    steps: [],
  },
];

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-layout-"));
for (const s of scenarios) fs.writeFileSync(path.join(tmp, s.name + ".oui"), (s.lib ? `// lib: ${s.lib}\n` : "") + s.src + "\n");
for (const s of streams) fs.writeFileSync(path.join(tmp, s.name + ".oui"), s.lib ? `// lib: ${s.lib}\n` : "");
await assertPortFree(port);
const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, tmp], { stdio: ["ignore", "ignore", "inherit"] });
const guard = guardServer(server);
let info;
for (let i = 0; i < 100 && !info; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { info = JSON.parse(fs.readFileSync(path.join(tmp, ".htmx-oui/daemon.json"), "utf8")); } catch {}
}
if (!info) { console.error("daemon did not start"); guard.stop(); process.exit(2); }
const api = tokenApi(info.url, info.token);

const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1 };
let failed = 0, checked = 0;
// No styles; a line per text node; htmx classes kept.
const cmpOpts = { styles: false, splitText: true, dropClass: null };
const stubOpen = () => { window.__opened = []; window.open = (...a) => { window.__opened.push(a); return null; }; };

async function doStep(pages, action, sel, arg) {
  for (const p of pages) {
    if (action === "click") await p.locator(sel).click();
    else if (action === "press") await p.keyboard.press(arg);
    else if (action === "focus") await p.locator(sel).focus();
    else if (action === "hover") await p.locator(sel).hover();
    else if (action === "mouse") await p.mouse.click(arg[0], arg[1]);
  }
}

for (const s of [...scenarios, ...streams]) {
  if (only && !s.name.includes(only)) continue;
  const ref = await (await browser.newContext(ctxOpts)).newPage();
  const ours = await (await browser.newContext(ctxOpts)).newPage();
  const errs = [];
  for (const p of [ref, ours]) p.on("pageerror", (e) => errs.push(e.message));
  await ref.addInitScript(stubOpen);
  await ours.addInitScript(stubOpen);
  await ref.goto("file://" + path.join(here, "../../dist/index.html"));
  const prefix = s.lib ? `// lib: ${s.lib}\n` : "";
  if (s.chunks) {
    await ref.evaluate((lib) => {
      const { React, createRoot, Renderer, libraries } = window.__Ref;
      window.__events = [];
      const root = createRoot(document.getElementById("root"));
      window.__stream = (src, streaming) => root.render(React.createElement(Renderer, { response: src, library: libraries[lib],
        isStreaming: streaming, onAction: (e) => window.__events.push(e) }));
      window.__stream("", true);
    }, s.lib || "default");
  } else {
    await ref.evaluate(([src, lib]) => window.renderRef(src, lib, false), [prefix + s.src, s.lib || "default"]);
  }
  const since = (await api(`/api/events/${s.name}`)).reduce((m, e) => Math.max(m, e.seq), 0);
  await ours.goto(`${info.url}/p/${s.name}`);
  await networkIdle(ours);
  const settle = async () => { await ref.waitForTimeout(600); await networkIdle(ours); await ours.waitForTimeout(600); };
  await settle();
  const snap = async (label) => {
    checked++;
    const [a, b] = [await ref.evaluate(normalize, cmpOpts), await ours.evaluate(normalize, cmpOpts)];
    const refEv = await ref.evaluate(() => window.__events.map((e) => JSON.stringify(e)));
    const ourEv = (await api(`/api/events/${s.name}?since=${since}`)).map((e) => JSON.stringify(e.event));
    const refOpen = JSON.stringify(await ref.evaluate(() => window.__opened));
    const ourOpen = JSON.stringify(await ours.evaluate(() => window.__opened));
    const problems = [];
    if (a !== b) problems.push("dom/focus:\n" + diff(a, b));
    if (JSON.stringify(refEv) !== JSON.stringify(ourEv)) problems.push("events:\n- " + refEv.join("\n- ") + "\n+ " + ourEv.join("\n+ "));
    if (refOpen !== ourOpen) problems.push(`window.open: ${refOpen} vs ${ourOpen}`);
    if (errs.length) problems.push("page errors: " + errs.splice(0).join("; "));
    if (problems.length) { failed++; console.log(`FAIL ${s.name} ${label}\n${problems.join("\n")}\n`); }
    else console.log(`ok   ${s.name} ${label}`);
  };
  await snap("initial");
  if (s.chunks) {
    // Feed our daemon through its streaming endpoint; the request body stays open between chunks.
    let push;
    const body = new ReadableStream({ start(c) { push = c; } });
    const done = fetch(`${info.url}/api/stream/${s.name}`, { method: "POST", body, duplex: "half",
      headers: { "X-Oui-Token": info.token } });
    let sent = prefix;
    push.enqueue(new TextEncoder().encode(prefix));
    for (const [i, chunk] of s.chunks.entries()) {
      if (chunk.startsWith("CLICK:")) {
        await doStep([ref, ours], "click", chunk.slice(6));
      } else {
        sent += chunk;
        await ref.evaluate((src) => window.__stream(src, true), sent);
        push.enqueue(new TextEncoder().encode(chunk));
      }
      await settle();
      await snap(`chunk ${i + 1}`);
    }
    await ref.evaluate((src) => window.__stream(src, false), sent);
    push.close();
    await done;
    await settle();
    await snap("stream end");
  }
  for (const [i, [action, sel, arg]] of s.steps.entries()) {
    await doStep([ref, ours], action, sel, arg);
    await settle();
    await snap(`step ${i + 1} ${action} ${sel ?? arg}`);
  }
  await ref.context().close();
  await ours.context().close();
}
await browser.close();
guard.stop();
fs.rmSync(tmp, { recursive: true, force: true });
finish(checked, failed, "checkpoints match");
