// What a live page does over its lifetime, in Chromium against the daemon (no upstream
// counterpart):
//   chart-unmount      a chart removed by a file edit releases its observers and document
//                      listeners (adding and removing it again doesn't accumulate them)
//   restart            after a daemon restart, the open page reloads once by itself and gets a
//                      new session
//   missing-script     a file edit that adds a chart to a page without charts.js adds the
//                      script without a page load, so what the person typed stays; a script
//                      that doesn't load is reported
//   table-remount      an EditableTable mounted again and again adds no document listeners
//   select-close       a Select closed by the keyboard during the press that opened it leaves
//                      no document listeners
//   gallery-modal      an open ImageGallery modal goes when a file edit removes the gallery
//   typing             keys typed while requests queue are sent as a few requests carrying the
//                      latest value, and a click between keys sees only the keys before it
//   many-tabs          8 tabs of one browser on 8 pages (more than the browser's 6 connections
//                      per host) all load, a click in each reaches the daemon (8 events), and a
//                      file edit reaches the first and the last tab
//
// Usage: node scripts/page-lifecycle.mjs [--bin ../htmx-oui] [--port 7495] [--only name]
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./interact/serve-guard.mjs";
import { instrument } from "./charts-diff/instrument.mjs";
import { offline } from "./offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const args = process.argv.slice(2);
let bin = path.join(here, "../../htmx-oui"), port = 7495, only = null;
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--bin") bin = path.resolve(args[++i]);
  else if (args[i] === "--port") port = +args[++i];
  else if (args[i] === "--only") only = args[++i];
}

const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-lifecycle-"));
const write = (name, src) => fs.writeFileSync(path.join(dir, name + ".oui"), src);
const chart = `BarChart(["Mon", "Tue", "Wed"], [Series("Builds", [3, 7, 5])])`;
const tableSrc = `root = Stack([EditableTable("t", [{type: "text", key: "name", header: "Name"}], [{id: "1", values: ["Ann"]}])])`;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

let srv = null;
async function start() {
  fs.rmSync(path.join(dir, ".htmx-oui/daemon.json"), { force: true });
  await assertPortFree(port);
  const p = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, dir], { stdio: "ignore" });
  srv = guardServer(p);
  for (let i = 0; i < 100; i++) {
    await sleep(100);
    if (fs.existsSync(path.join(dir, ".htmx-oui/daemon.json"))) return;
  }
  throw new Error("daemon did not start");
}
async function stop() {
  srv.stop();
  for (let i = 0; i < 50; i++) {
    await sleep(100);
    try { await fetch(`http://127.0.0.1:${port}/`); } catch { return; }
  }
}
const url = (name) => `http://127.0.0.1:${port}/p/${name}`;
const session = (page) => page.evaluate(() => JSON.parse(document.body.getAttribute("hx-headers"))["X-Oui-Session"]);
async function until(fn, ms) {
  const t0 = Date.now();
  while (Date.now() - t0 < ms) {
    try { if (await fn()) return true; } catch {}
    await sleep(100);
  }
  return false;
}

const cases = {
  async "chart-unmount"(browser, fail) {
    const page = await browser.newPage();
    await page.addInitScript(instrument);
    await page.goto(url("lc-chart"));
    const mounted = () => page.evaluate(() => { const el = document.querySelector('[data-oui-island="chart"]'); return !!el && el.childElementCount > 0; });
    const gone = () => page.evaluate(() => !document.querySelector('[data-oui-island="chart"]'));
    if (!(await until(mounted, 5000))) return fail("chart did not mount");
    await sleep(300);
    const withChart = await page.evaluate(() => window.__liveSummary());
    let without = null;
    for (let i = 0; i < 3; i++) {
      write("lc-chart", `root = Stack([CardHeader("no chart ${i}")])`);
      if (!(await until(gone, 5000))) return fail("chart not removed");
      await sleep(300);
      const s = await page.evaluate(() => window.__liveSummary());
      if (s === withChart) return fail(`nothing released when the chart left: ${s}`);
      if (without !== null && s !== without) return fail(`cycle ${i}: without the chart ${s}, before ${without}`);
      without = s;
      write("lc-chart", `root = Stack([${chart}])`);
      if (!(await until(mounted, 5000))) return fail("chart did not mount again");
      await sleep(300);
      const again = await page.evaluate(() => window.__liveSummary());
      if (again !== withChart) return fail(`cycle ${i}: with the chart ${again}, first mount ${withChart}`);
    }
    await page.close();
  },

  async restart(browser, fail) {
    const page = await browser.newPage();
    let loads = 0;
    page.on("load", () => loads++);
    await page.goto(url("lc-restart"));
    const s1 = await session(page);
    await stop();
    await start();
    if (!(await until(async () => (await session(page)) !== s1, 15000))) return fail("the page kept its dead session");
    await sleep(2000);
    if (loads !== 2) fail(`${loads} page loads, want 2`);
    await page.close();
  },

  async "missing-script"(browser, fail) {
    const page = await browser.newPage();
    let loads = 0, reported = false;
    page.on("load", () => loads++);
    page.on("request", (r) => { if (r.url().endsWith("/client-error") && (r.postData() || "").includes("script /assets/js/charts.js did not load")) reported = true; });
    const form = `Form("f", Buttons([Button("Send")]), [FormControl("Name", Input("name"))])`;
    write("lc-missing", `root = Stack([${form}])`);
    await page.goto(url("lc-missing"));
    const s1 = await session(page);
    await page.fill('input[name="name"]', "Ann");
    await sleep(500);
    write("lc-missing", `root = Stack([${form}, ${chart}])`);
    if (!(await until(() => page.evaluate(() => !!document.querySelector("[data-oui-chart] svg")), 5000))) return fail("the added chart did not mount");
    if (loads !== 1) fail(`${loads} page loads after the chart was added, want 1`);
    if ((await session(page)) !== s1) fail("the page got a new session");
    const typed = await page.inputValue('input[name="name"]');
    if (typed !== "Ann") fail(`the typed value is ${JSON.stringify(typed)} after the chart was added`);
    await page.close();

    // charts.js can't be fetched: the page says so and doesn't load again.
    const page2 = await browser.newPage();
    loads = 0;
    page2.on("load", () => loads++);
    page2.on("request", (r) => { if (r.url().endsWith("/client-error") && (r.postData() || "").includes("script /assets/js/charts.js did not load")) reported = true; });
    await page2.route("**/assets/js/charts.js", (r) => r.abort());
    write("lc-missing2", `root = Stack([CardHeader("no chart yet")])`);
    await page2.goto(url("lc-missing2"));
    write("lc-missing2", `root = Stack([${chart}])`);
    if (!(await until(() => reported, 5000))) fail("the page did not report the script that failed to load");
    await sleep(1000);
    if (loads !== 1) fail(`${loads} page loads, want 1`);
    await page2.close();
  },

  async "table-remount"(browser, fail) {
    const page = await browser.newPage();
    await page.addInitScript(instrument);
    await page.goto(url("lc-table"));
    const table = () => page.evaluate(() => !!document.querySelector(".openui-editable-table-wrapper"));
    if (!(await until(table, 5000))) return fail("table did not render");
    await sleep(300);
    // Document listeners only: an observer of a removed node is collected with it.
    const docListeners = () => page.evaluate(() => window.__liveSummary().split(" ").filter((x) => x.startsWith("document:")).join(" "));
    const first = await docListeners();
    for (let i = 0; i < 3; i++) {
      write("lc-table", `root = Stack([])`);
      if (!(await until(async () => !(await table()), 5000))) return fail("table not removed");
      write("lc-table", tableSrc);
      if (!(await until(table, 5000))) return fail("table not added again");
      await sleep(300);
      const s = await docListeners();
      if (s !== first) return fail(`mount ${i + 2}: ${s}, first mount ${first}`);
    }
    await page.close();
  },

  async "select-close"(browser, fail) {
    const page = await browser.newPage();
    await page.addInitScript(instrument);
    await page.goto(url("lc-select"));
    await page.waitForSelector("button[data-oui-select]");
    await sleep(300);
    const before = await page.evaluate(() => window.__liveSummary());
    const r = await page.locator("button[data-oui-select]").boundingBox();
    await page.mouse.move(r.x + r.width / 2, r.y + r.height / 2);
    await page.mouse.down();
    if (!(await until(() => page.evaluate(() => !!document.querySelector("[role=listbox]")), 2000))) return fail("select did not open");
    await page.keyboard.press("Escape");
    await sleep(200);
    const after = await page.evaluate(() => window.__liveSummary());
    await page.mouse.up();
    if (after !== before) fail(`closed: ${after}, before opening: ${before}`);
    await page.close();
  },

  async "gallery-modal"(browser, fail) {
    const page = await browser.newPage();
    await page.goto(url("lc-gallery"));
    await page.click(".openui-gallery__image >> nth=0");
    if (!(await until(() => page.evaluate(() => !!document.querySelector(".openui-gallery__modal")), 2000))) return fail("modal did not open");
    write("lc-gallery", `root = Stack([CardHeader("no gallery")])`);
    const closed = await until(() => page.evaluate(() => !document.querySelector(".openui-gallery__modal") && !document.querySelector("[data-oui-gallery]")), 5000);
    if (!closed) fail("the modal outlived its gallery");
    else if ((await page.evaluate(() => document.body.style.overflow)) !== "auto") fail("body scroll still locked");
    await page.close();
  },

  async typing(browser, fail) {
    const text = "The quick brown fox jumps over the lazy dog and keeps going!";
    const events = path.join(dir, ".htmx-oui/lc-typing.events.jsonl");
    const lastValue = () => JSON.parse(fs.readFileSync(events, "utf8").trim().split("\n").pop()).event.formState.f.name.value;
    for (const clickAt of [text.length, 30]) {
      fs.rmSync(events, { force: true });
      const page = await browser.newPage();
      const kinds = {};
      let inflight = 0;
      page.on("request", (r) => { if (r.url().endsWith("/ev")) { inflight++; const k = new URLSearchParams(r.postData()).get("k"); kinds[k] = (kinds[k] || 0) + 1; } });
      page.on("requestfinished", (r) => { if (r.url().endsWith("/ev")) inflight--; });
      page.on("requestfailed", (r) => { if (r.url().endsWith("/ev")) inflight--; });
      await page.goto(url("lc-typing"));
      await page.click("input");
      await page.keyboard.type(text.slice(0, clickAt));
      await page.evaluate(() => [...document.querySelectorAll("button")].find((b) => b.textContent === "Send").click());
      await page.keyboard.type(text.slice(clickAt));
      await until(() => inflight === 0 && fs.existsSync(events), 10000);
      await sleep(300);
      const v = lastValue();
      if (v !== text.slice(0, clickAt)) fail(`click after ${clickAt} keys saw ${JSON.stringify(v)}`);
      if ((kinds.input || 0) > 20) fail(`${kinds.input} input requests for ${text.length} keys`);
      console.log(`  typing ${text.length} keys, click after ${clickAt}: ${kinds.input} input requests`);
      await page.close();
    }
  },

  async "many-tabs"(browser, fail) {
    const ctx = await browser.newContext();
    const n = 8, pages = [];
    for (let i = 0; i < n; i++) {
      const page = await ctx.newPage();
      try { await page.goto(url(`lc-tab${i}`), { timeout: 6000 }); } catch { fail(`tab ${i + 1} did not load in 6 s`); }
      pages.push(page);
    }
    // Every tab's stream is up: a page shows a file edit only through it.
    for (let i = 0; i < n; i++) {
      try { await within(pages[i].bringToFront(), 3000); await pages[i].click("text=Go", { timeout: 3000 }); } catch { fail(`tab ${i + 1}: the click did not happen`); }
    }
    const count = (i) => { try { return fs.readFileSync(path.join(dir, `.htmx-oui/lc-tab${i}.events.jsonl`), "utf8").trim().split("\n").length; } catch { return 0; } };
    const total = () => pages.reduce((t, _, i) => t + count(i), 0);
    await until(() => total() >= n, 5000);
    if (total() !== n) fail(`${total()} events from ${n} clicks (${pages.map((_, i) => count(i)).join(" ")})`);
    for (const i of [0, n - 1]) {
      write(`lc-tab${i}`, `root = Stack([TextContent("page ${i} v2")])`);
      const shows = () => within(pages[i].evaluate(() => document.getElementById("root").innerText.includes("v2")), 1000);
      if (!(await until(shows, 5000))) fail(`tab ${i + 1} did not show the file edit`);
    }
    await within(ctx.close(), 5000).catch(() => {});
  },
};
// p, or a rejection after ms (a tab stuck on a connection never answers an evaluate).
function within(p, ms) {
  let t;
  return Promise.race([p, new Promise((_, rej) => { t = setTimeout(() => rej(new Error(`no answer in ${ms} ms`)), ms); })]).finally(() => clearTimeout(t));
}

// The pages exist before the daemon starts; the cases edit them.
for (let i = 0; i < 8; i++) write(`lc-tab${i}`, `root = Stack([TextContent("page ${i} v1"), Button("Go", Action([@ToAssistant("go ${i}")]))])`);
write("lc-chart", `root = Stack([${chart}])`);
write("lc-restart", `root = Stack([CardHeader("restart")])`);
write("lc-missing", `root = Stack([CardHeader("no chart yet")])`);
write("lc-table", tableSrc);
write("lc-select", `root = Stack([Select("s", [SelectItem("a", "Alpha"), SelectItem("b", "Beta")])])`);
write("lc-gallery", `root = Stack([ImageGallery([{src: "data:image/gif;base64,R0lGODlhAQABAAAAACw=", alt: "one"}, {src: "data:image/gif;base64,R0lGODlhAQABAAAAACw=", alt: "two"}])])`);
write("lc-typing", `root = Stack([form])
form = Form("f", Buttons([Button("Send", @ToAssistant("sent"))]), [FormControl("Name", Input("name", "Type here"))])`);
await start();
const browser = offline(await pw.chromium.launch());
let failures = 0;
for (const [name, run] of Object.entries(cases)) {
  if (only && !name.includes(only)) continue;
  const problems = [];
  try { await run(browser, (m) => problems.push(m)); } catch (e) { problems.push(String(e && e.stack || e)); }
  if (problems.length) failures++;
  console.log((problems.length ? "FAIL " : "PASS ") + name + (problems.length ? "  " + problems.join(" | ") : ""));
}
await browser.close();
srv.stop();
fs.rmSync(dir, { recursive: true, force: true });
console.log(failures ? `${failures} failed` : "all passed");
process.exit(failures ? 1 : 0);
