// Checks of the client core (assets/js/oui.js) on paths the other groups don't reach. Where
// upstream has the behavior, the same steps run on upstream's React page and the normalized
// DOM (#root, portals, focus) must match; the rest checks the daemon alone.
//   - stale-response: an /ev answer held back until an SSE push of a later version has been
//     shown is dropped when it lands (the DOM stays the push, which matches upstream after
//     the same click and edit).
//   - island-replace: a chart mounted from a pane template meets, in a push, a node that is no
//     island: the chart node is replaced, not morphed into the new node.
//   - open-url: @OpenUrl opens each safe URL of the action, in order, with noopener; javascript:,
//     data: and empty URLs never open (ADR 0008). Host events match upstream's onAction.
//   - client-errors (daemon only): script errors and rejections reach `htmx-oui status`, sent in
//     batches of 10.
//   - split-text: a push whose adjacent text nodes are kept apart by <!-- --> (as React keeps
//     "-", "7", "%" apart) keeps them apart in the page, also in a browser whose
//     Document.parseHTMLUnsafe drops comments (Chromium 153 did; here a stand-in that drops
//     them), the parser htmx prefers for swaps.
//   - hub-attach-order (no browser): assets/js/sse-worker.js run with a stand-in EventSource,
//     fetch and tab port. The daemon sends a view's current render on the hub stream as soon
//     as it attaches the view, which can be before the attach request's answer reaches the
//     worker; the tab must still get "open" and then that render (a change made between the
//     page's load and the attach would otherwise never be shown).
//   - hub-attach-reconnect (no browser): the stream reconnects (a new hub) while a tab's
//     attach request is out; when its answer comes, the tab attaches to the new hub (it used
//     to be left with no live updates).
//   - hub-attach-close (no browser): the tab closes while its attach request is out; when the
//     204 comes, the worker detaches the view (it used to stay connected, and status counted a
//     browser on a page nobody had open).
//
// Usage: node scripts/interact/client.mjs [--bin ../htmx-oui] [--port 7408] [--only name]
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import vm from "node:vm";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { canonJSON, normalize, diff } from "./compare.mjs";
import { finish, parseArgs, tokenApi } from "./harness.mjs";
import { networkIdle, offline } from "../offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const { bin, port, only } = parseArgs({ port: 7408, only: null });

const counter = (t) => `$n = 0
root = Stack([CardHeader("${t}"), Button("Add", Action([@Set($n, $n + 1)])), TextContent("n=" + $n)])`;
const tabs = (b) => `root = Stack([Tabs([TabItem("a", "A", [CardHeader("a body")]), TabItem("b", "B", [${b}])])])`;
const chart = `BarChart(["Mon", "Tue"], [Series("Builds", [3, 7])])`;
const openUrl = `root = Stack([b1, b2, b3, b4, b5, b6])
b1 = Button("One", @OpenUrl("https://example.com/one"))
b2 = Button("Script", @OpenUrl("javascript:alert(1)"))
b3 = Button("Hidden script", @OpenUrl(" java\\tScript:alert(2)"))
b4 = Button("Several", Action([@OpenUrl("https://example.com/a"), @ToAssistant("go"), @OpenUrl("data:text/html,x"), @OpenUrl("https://example.com/b")]))
b5 = Button("Empty", @OpenUrl(""))
b6 = Button("Relative", @OpenUrl("docs/page"))`;

const metric = (v) => `root = Stack([MetricIndicatorInline("12", null, {direction: "down", value: ${v}})])`;
const pages = { stale: counter("one"), island: tabs(chart), open: openUrl, errors: counter("errors"), split: metric(7) };

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-client-"));
const write = (name, src) => fs.writeFileSync(path.join(tmp, name + ".oui"), src + "\n");
for (const [n, s] of Object.entries(pages)) write(n, s);
await assertPortFree(port);
const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, tmp], { stdio: ["ignore", "ignore", "pipe"] });
let daemonLog = "";
server.stderr.on("data", (d) => { daemonLog = (daemonLog + d).slice(-4000); });
const guard = guardServer(server);
let info;
for (let i = 0; i < 100 && !info; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { info = JSON.parse(fs.readFileSync(path.join(tmp, ".htmx-oui/daemon.json"), "utf8")); } catch {}
}
if (!info) { console.error("daemon did not start"); guard.stop(); process.exit(2); }
const api = tokenApi(info.url, info.token);
const cli = (cmdArgs) => new Promise((resolve) => {
  const p = spawn(bin, cmdArgs, { stdio: ["ignore", "pipe", "pipe"] });
  let out = "", err = "";
  p.stdout.on("data", (d) => (out += d));
  p.stderr.on("data", (d) => (err += d));
  p.on("close", (code) => resolve({ code, out, err }));
});

const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce" };
let failed = 0, checked = 0;
const report = (name, problems) => {
  checked++;
  if (problems.length) { failed++; console.log(`FAIL ${name}\n  ${problems.join("\n").split("\n").join("\n  ")}\n`); }
  else console.log(`ok   ${name}`);
};

// Upstream's page with program src; onAction events are kept in window.__events and
// window.__set(src) gives it a new program (an edit).
async function upstream(src, lib = "default") {
  const p = await (await browser.newContext(ctxOpts)).newPage();
  await p.goto("file://" + path.join(here, "../../dist/index.html"));
  await p.evaluate(([s, l]) => {
    const { React, createRoot, Renderer, libraries } = window.__Ref;
    const root = createRoot(document.getElementById("root"));
    window.__events = [];
    window.__set = (x) => root.render(React.createElement(Renderer, { response: x, library: libraries[l], isStreaming: false,
      onAction: (e) => window.__events.push(JSON.parse(JSON.stringify(e))) }));
    window.__set(s);
  }, [src, lib]);
  await p.waitForTimeout(400);
  return p;
}
async function ours(name, init) {
  const p = await (await browser.newContext(ctxOpts)).newPage();
  const errs = [];
  p.on("pageerror", (e) => errs.push(e.message));
  if (init) await p.addInitScript(init);
  await p.goto(`${info.url}/p/${name}`);
  await networkIdle(p);
  await p.waitForTimeout(300);
  return { p, errs };
}
// Holds every /ev answer: the request reaches the daemon (which handles the event and
// answers), and the answer reaches the page only when release() is called. arrived() resolves
// true once the first answer is held, false if none is within 30 s (a click that sent nothing).
async function holdAnswers(p) {
  const held = [];
  let open, first;
  const gate = new Promise((r) => { open = r; });
  const got = new Promise((r) => { first = r; });
  await p.route("**/ev", async (route) => {
    try {
      const resp = await route.fetch();
      held.push({ version: Number(resp.headers()["x-oui-version"] || "0"), body: await resp.text() });
      first(true);
      await gate;
      await route.fulfill({ response: resp });
    } catch {
      // The page closed with the answer held (a check that failed earlier): nothing to answer.
    }
  });
  let t;
  const arrived = () => Promise.race([got, new Promise((r) => { t = setTimeout(() => r(false), 30000); })]).finally(() => clearTimeout(t));
  return { held, release: open, arrived };
}
const version = (p) => p.evaluate(() => Number(document.body.getAttribute("data-oui-version") || "0"));
async function waitFor(p, fn, arg, what, problems) {
  try { await p.waitForFunction(fn, arg, { timeout: 15000 }); return true; } catch { problems.push(`timed out waiting for ${what}`); return false; }
}

// An answer older than a push already shown is dropped (formal/SessionSync.tla).
async function staleResponse() {
  const problems = [];
  const ref = await upstream(pages.stale);
  await ref.click("text=Add");
  await ref.evaluate((s) => window.__set(s), counter("two"));
  await ref.waitForTimeout(400);
  const { p, errs } = await ours("stale");
  const { held, release, arrived } = await holdAnswers(p);
  await p.click("text=Add");
  if (!await arrived()) problems.push("the click's /ev request got no answer from the daemon in 30 s");
  else {
    write("stale", counter("two"));
    await waitFor(p, (v) => Number(document.body.getAttribute("data-oui-version") || "0") > v && document.body.textContent.includes("two"),
      held[0].version, "the push of the edit", problems);
    await p.waitForTimeout(300);
    const pushed = await p.evaluate(normalize), pushedVersion = await version(p);
    if (!(held[0].version > 0 && held[0].version < pushedVersion)) problems.push(`held answer version ${held[0].version}, push version ${pushedVersion}: the answer is not older`);
    if (!held[0].body.includes("one")) problems.push("the held answer does not show the old program, so dropping it is not observable");
    release();
    await p.waitForTimeout(600);
    const after = await p.evaluate(normalize);
    if (after !== pushed) problems.push("the held answer was swapped in after the newer push:\n" + diff(pushed, after));
    if (await version(p) !== pushedVersion) problems.push(`shown version moved from ${pushedVersion} to ${await version(p)}`);
    const want = await ref.evaluate(normalize);
    if (after !== want) problems.push("DOM differs from upstream after the click and the edit:\n" + diff(want, after));
  }
  if (errs.length) problems.push("page errors: " + errs.join("; "));
  report("stale-response", problems);
  await ref.context().close();
  await p.context().close();
  write("stale", pages.stale);
}

// A chart mounted from a pane template (instance "t") meets a node that is no island in the
// push of an edit: the island is replaced (its code sees it leave), not morphed into the new node.
async function islandReplace() {
  const problems = [];
  const B = tabs(`CardHeader("b body")`);
  const ref = await upstream(pages.island);
  await ref.click(".openui-tabs-trigger >> nth=1");
  await ref.waitForTimeout(300);
  await ref.evaluate((s) => window.__set(s), B);
  await ref.waitForTimeout(400);
  const { p, errs } = await ours("island");
  const { release, arrived } = await holdAnswers(p);
  await p.click(".openui-tabs-trigger >> nth=1");
  await p.waitForTimeout(300);
  const tagged = await p.evaluate(() => {
    const el = document.querySelector("#root [role=tabpanel]:not([hidden]) [data-oui-island]");
    if (!el) return null;
    el.__ouiTag = true;
    return el.getAttribute("data-oui-inst");
  });
  if (tagged === null) problems.push("no chart island in the opened tab before the answer");
  else if (tagged !== "t") problems.push(`the opened tab's chart has instance ${JSON.stringify(tagged)}, not "t" (mounted from the pane template)`);
  if (!await arrived()) problems.push("the tab click's /ev request never reached the daemon");
  write("island", B);
  await waitFor(p, () => document.body.textContent.includes("b body"), null, "the push of the edit", problems);
  await p.waitForTimeout(300);
  const kept = await p.evaluate(() => [...document.querySelectorAll("#root *")].some((e) => e.__ouiTag));
  if (kept) problems.push("the chart island's node is still in #root: it was morphed into the new node, not replaced");
  release();
  await p.waitForTimeout(600);
  const [want, got] = [await ref.evaluate(normalize), await p.evaluate(normalize)];
  if (want !== got) problems.push("DOM differs from upstream after the tab click and the edit:\n" + diff(want, got));
  if (errs.length) problems.push("page errors: " + errs.join("; "));
  report("island-replace", problems);
  await ref.context().close();
  await p.context().close();
}

// upstream's safeUrl (react-ui _shared/utils/safeUrl.ts), which ADR 0008 applies to @OpenUrl.
const safeUrl = (u) => {
  if (typeof u !== "string") return undefined;
  const t = u.trim();
  if (!t) return undefined;
  if (/^\s*(?:javascript|data|vbscript|file)\s*:/i.test(t.replace(/[\u0000-\u001F\u007F]/g, ""))) return undefined;
  return t;
};

async function openUrls() {
  const ref = await upstream(pages.open);
  const { p, errs } = await ours("open", () => {
    window.__opened = [];
    window.open = (...a) => { window.__opened.push(a); return null; };
  });
  const newPages = [];
  p.context().on("page", (x) => newPages.push(x.url()));
  for (const label of ["One", "Script", "Hidden script", "Several", "Empty", "Relative"]) {
    const problems = [];
    const before = (await ref.evaluate(() => window.__events.length));
    const opened0 = await p.evaluate(() => window.__opened.length);
    await ref.click(`text="${label}"`);
    await p.click(`text="${label}"`);
    await ref.waitForTimeout(200);
    await networkIdle(p);
    await p.waitForTimeout(300);
    const evA = (await ref.evaluate(() => window.__events)).slice(before);
    const all = (await api("/api/events/open")).map((e) => e.event ?? e.Event ?? e);
    const evB = all.slice(all.length - evA.length);
    const strip = (e) => ({ type: e.type, params: e.params ?? {}, humanFriendlyMessage: e.humanFriendlyMessage ?? "" });
    if (canonJSON(evA.map(strip)) !== canonJSON(evB.map(strip))) problems.push(`events:\n  upstream ${canonJSON(evA.map(strip))}\n  ours     ${canonJSON(evB.map(strip))}`);
    const want = evA.filter((e) => e.type === "open_url").map((e) => safeUrl(e.params?.url)).filter(Boolean);
    const got = (await p.evaluate(() => window.__opened)).slice(opened0);
    const gotUrls = got.map((a) => a[0]);
    if (JSON.stringify(gotUrls) !== JSON.stringify(want)) problems.push(`opened ${JSON.stringify(gotUrls)}, want ${JSON.stringify(want)}`);
    for (const a of got) {
      if (a[1] !== "_blank" || !/(^|,)\s*noopener\s*(,|$)/.test(a[2] || "")) problems.push(`window.open(${a.map((x) => JSON.stringify(x)).join(", ")}): want target _blank and noopener`);
    }
    if (errs.length) problems.push("page errors: " + errs.splice(0).join("; "));
    report(`open-url ${label}`, problems);
  }
  report("open-url no page opened", newPages.length ? [`pages opened: ${newPages.join(" ")}`] : []);
  await ref.context().close();
  await p.context().close();
}

// Script errors and unhandled rejections reach `htmx-oui status`: 16 distinct errors take two
// reports (10 each), and status says ok: false.
async function clientErrors() {
  const problems = [];
  const { p } = await ours("errors");
  const st0 = await cli(["status", "errors", "--dir", tmp]);
  if (st0.code !== 0) problems.push(`status before any error: exit ${st0.code}, want 0\n${st0.out}${st0.err}`);
  await p.evaluate(() => {
    for (let i = 0; i < 15; i++) setTimeout(() => { throw new Error("client check " + i); });
    Promise.reject(new Error("client check rejection"));
  });
  await p.waitForTimeout(1600);
  const st = await cli(["status", "errors", "--dir", tmp]);
  let out = null;
  try { out = JSON.parse(st.out); } catch { problems.push(`status printed no JSON: ${st.out}${st.err}`); }
  if (st.code !== 1) problems.push(`status exit ${st.code}, want 1`);
  if (out) {
    if (out.ok !== false) problems.push(`status ok ${out.ok}, want false`);
    const errsSeen = out.client?.errors ?? [];
    for (let i = 0; i < 15; i++) {
      const e = errsSeen.find((x) => x.message.includes("client check " + i) && !x.message.includes("rejection"));
      if (!e) problems.push(`error "client check ${i}" missing from status`);
      else if (e.kind !== "error" || !/:\d+:\d+$/.test(e.source || "")) problems.push(`error "client check ${i}": kind ${e.kind}, source ${JSON.stringify(e.source)}`);
    }
    const r = errsSeen.find((x) => x.message.includes("client check rejection"));
    if (!r || r.kind !== "unhandledrejection") problems.push(`rejection: ${JSON.stringify(r)}, want kind unhandledrejection`);
  }
  report("client-errors reach status", problems);
  await p.context().close();
}

// worker runs assets/js/sse-worker.js with a stand-in EventSource (w.es: the latest one; its
// handlers in w.es.on), fetch (each request in w.fetches: {url, hub, view, resolve}) and one
// tab (key "tab", view "view"; w.got: what the tab was sent), and opens the tab.
function worker() {
  const src = fs.readFileSync(path.join(here, "../../../assets/js/sse-worker.js"), "utf8");
  const w = { es: null, fetches: [], got: [] };
  class FakeEventSource {
    constructor(url) { this.url = url; this.on = {}; this.readyState = 1; w.es = this; }
    addEventListener(name, fn) { this.on[name] = fn; }
    set onerror(fn) { this.on.error = fn; }
  }
  FakeEventSource.CLOSED = 2;
  const sandbox = { self: {}, EventSource: FakeEventSource, setTimeout: () => 0,
    fetch: (url, o) => new Promise((resolve) => {
      w.fetches.push({ url, hub: o.headers["X-Oui-Hub"], view: o.headers["X-Oui-Session"], resolve });
    }) };
  vm.runInNewContext(src, sandbox);
  w.port = { postMessage: (m) => w.got.push(m), addEventListener() {}, start() {} };
  sandbox.self.onconnect({ ports: [w.port] });
  w.port.onmessage({ data: { op: "open", key: "tab", s: "view", t: "cred" } });
  w.hub = (id) => w.es.on.hub({ data: JSON.stringify({ id, secret: "secret-" + id }) });
  w.seen = () => w.got.map((m) => m.type + (m.event ? ":" + m.event + ":" + m.id : "")).join(", ");
  w.requests = () => w.fetches.map((f) => `${f.url} ${f.hub}`).join(", ");
  return w;
}
const settle = () => new Promise((r) => setImmediate(r));

async function hubAttachOrder() {
  const problems = [];
  const w = worker();
  if (!w.es) problems.push("the worker opened no stream");
  else {
    w.hub("hub");
    const answer = w.fetches[0];
    if (!answer || answer.url !== "/hub/attach") problems.push(`after the hub event the worker fetched ${answer && answer.url}, want /hub/attach`);
    else {
      w.es.on.v({ data: JSON.stringify({ s: "view", e: "render", d: "<p>v2</p>", id: "2:1" }) });
      answer.resolve({ status: 204 });
      await settle();
      if (w.seen() !== "open, event:render:2:1") problems.push(`the tab got [${w.seen()}], want [open, event:render:2:1]`);
    }
  }
  report("hub-attach-order: a render sent before the attach answer reaches the tab", problems);
}

async function hubAttachReconnect() {
  const problems = [];
  const w = worker();
  w.hub("hub1");
  // The stream breaks and its EventSource reconnects at once (a dropped forwarded port, the
  // daemon still up): a new hub, while the first attach is out.
  w.es.on.error();
  w.hub("hub2");
  w.fetches[0].resolve({ status: 204 });
  await settle();
  const again = w.fetches[1];
  if (!again || again.url !== "/hub/attach" || again.hub !== "hub2") {
    problems.push(`after the first attach's answer the worker sent [${w.requests()}], want [/hub/attach hub1, /hub/attach hub2]`);
  } else {
    again.resolve({ status: 204 });
    await settle();
    w.es.on.v({ data: JSON.stringify({ s: "view", e: "render", d: "<p>v3</p>", id: "3:1" }) });
    if (w.seen() !== "open, event:render:3:1") problems.push(`the tab got [${w.seen()}], want [open, event:render:3:1]`);
  }
  report("hub-attach-reconnect: a tab whose attach was out when the hub changed attaches to the new hub", problems);
}

async function hubAttachClose() {
  const problems = [];
  const w = worker();
  w.hub("hub");
  w.port.onmessage({ data: { op: "close", key: "tab" } });
  w.fetches[0].resolve({ status: 204 });
  await settle();
  if (w.requests() !== "/hub/attach hub, /hub/detach hub" || w.fetches[1].view !== "view") {
    problems.push(`the worker sent [${w.requests()}], want [/hub/attach hub, /hub/detach hub] for the view`);
  }
  if (w.got.length) problems.push(`the closed tab was sent [${w.seen()}], want nothing`);
  report("hub-attach-close: a tab closed while its attach was out has its view detached", problems);
}

// The text nodes of each metric trend, upstream's and ours after a push, are the same: the
// push's <!-- --> separators survive the swap even where parseHTMLUnsafe drops comments.
async function splitText() {
  const problems = [];
  const texts = () => [...document.querySelectorAll(".openui-metric-indicator__trend")]
    .map((e) => [...e.childNodes].filter((n) => n.nodeType === 3).map((n) => n.nodeValue));
  const ref = await upstream(metric(7));
  await ref.evaluate((s) => window.__set(s), metric(20));
  await ref.waitForTimeout(400);
  const want = JSON.stringify(await ref.evaluate(texts));
  // A parseHTMLUnsafe that drops comments, as Chromium 153's did.
  const { p, errs } = await ours("split", () => {
    if (!Document.parseHTMLUnsafe) return;
    Object.defineProperty(Document, "parseHTMLUnsafe", { configurable: true, writable: true,
      value: (html) => new DOMParser().parseFromString(String(html).replace(/<!--[^]*?-->/g, ""), "text/html") });
  });
  const v = await version(p);
  write("split", metric(20));
  if (await waitFor(p, (x) => Number(document.body.getAttribute("data-oui-version") || "0") > x && document.body.textContent.includes("20%"), v, "the push of the edit", problems)) {
    await networkIdle(p);
    const got = JSON.stringify(await p.evaluate(texts));
    if (got !== want) problems.push(`trend text nodes after the push: ${got}, upstream ${want}`);
  }
  if (errs.length) problems.push("page errors: " + errs.join("; "));
  report("split-text: adjacent text stays apart after a push", problems);
  await ref.context().close();
  await p.context().close();
  write("split", pages.split);
}

const runs = { "stale-response": staleResponse, "split-text": splitText, "island-replace": islandReplace, "open-url": openUrls,
  "client-errors": clientErrors, "hub-attach-order": hubAttachOrder, "hub-attach-reconnect": hubAttachReconnect,
  "hub-attach-close": hubAttachClose };
for (const [name, fn] of Object.entries(runs)) {
  if (only && !name.includes(only)) continue;
  try { await fn(); } catch (e) { report(name, [`error: ${e.message.split("\n")[0]}`]); }
}
await browser.close();
guard.stop();
fs.rmSync(tmp, { recursive: true, force: true });
if (failed) console.log("daemon log (last lines):\n" + daemonLog.split("\n").slice(-15).join("\n"));
finish(checked, failed, "checks pass");
