// Fidelity check: render each program with upstream's React renderer and with htmx-oui, both in
// Chromium, then compare the normalized DOM of #root and the portals under <body>, the computed
// style of every element over a fixed property list (interact/compare.mjs), the accessibility
// tree (Playwright's ariaSnapshot), the page size and the pixels.
//
// Usage: node scripts/fidelity.mjs [--bin ../htmx-oui] [--width 800] [--theme light|dark]
//          [--live [--port 7630]] [--variant NAME] [--max-pixel-ratio 0.001] [--min N]
//          [--only substr] <dir-or-files>...
// A file may start with "// lib: chat" to select the chat library.
// --theme pins the mode the way an upstream app does with useThemeModePreference: the upstream
// page gets data-openui-theme and color-scheme on <html>, and its Renderer is wrapped in
// <ThemeProvider mode>; ours is rendered with `render --mode`. Without it upstream follows the
// browser's color scheme (light) and ours is rendered in render's default mode (light).
// --live compares the daemon's pages (`serve`, /p/NAME) instead of `render --standalone` files
// (the daemon listens on --port, plus $OUI_SHARD when set).
// --variant changes the browser for both sides: rtl (dir=rtl on <html>), dpr2 (device pixel
// ratio 2), zoom150 (150% zoom: ratio 1.5 and a viewport of width/1.5), print (print media),
// mobile (390x700 phone viewport with touch, ratio 2).
// A case fails on any difference, on a script error or a console error or a failed request on
// our side that upstream's page does not have too, and on any of these on upstream's side for
// its own files (a broken reference bundle). The run fails when it compared fewer than --min
// programs (default 1): an empty directory is not a pass.
// Writes <name>.diff.txt and <name>.diff.png next to failing cases; exit code 1 if any fail.
import { createRequire } from "node:module";
import { execSync, execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { PNG } from "pngjs";
import pixelmatch from "pixelmatch";
import { offline } from "./offline.mjs";
import { normalize, diff as styleDiff, diffLines as diffWith } from "./interact/compare.mjs";
import { assertPortFree, guardServer } from "./interact/serve-guard.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const args = process.argv.slice(2);
let bin = path.join(here, "../../htmx-oui"), width = 800, only = null, maxPixelRatio = 0.001, theme = null;
let live = false, port = 7630, variant = null, min = 1;
const inputs = [];
const variants = {
  rtl: { rtl: true },
  dpr2: { ctx: { deviceScaleFactor: 2 } },
  zoom150: { ctx: { deviceScaleFactor: 1.5 }, zoom: 1.5 },
  print: { media: "print" },
  mobile: { ctx: { viewport: { width: 390, height: 700 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true } },
};
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--bin") bin = path.resolve(args[++i]);
  else if (args[i] === "--width") width = +args[++i];
  else if (args[i] === "--only") only = args[++i];
  else if (args[i] === "--max-pixel-ratio") maxPixelRatio = +args[++i];
  else if (args[i] === "--live") live = true;
  else if (args[i] === "--port") port = +args[++i];
  else if (args[i] === "--min") min = +args[++i];
  else if (args[i] === "--variant") {
    variant = args[++i];
    if (!variants[variant]) { console.error(`--variant must be one of ${Object.keys(variants).join(", ")}, not ${variant}`); process.exit(2); }
  }
  else if (args[i] === "--theme") {
    theme = args[++i];
    if (theme !== "light" && theme !== "dark") { console.error(`--theme must be light or dark, not ${theme}`); process.exit(2); }
  }
  else if (args[i].startsWith("--")) { console.error(`unknown flag ${args[i]}`); process.exit(2); }
  else inputs.push(args[i]);
}
const files = inputs.flatMap((p) => fs.statSync(p).isDirectory()
  ? fs.readdirSync(p).filter((f) => f.endsWith(".oui")).sort().map((f) => path.join(p, f)) : [p])
  .filter((f) => !only || f.includes(only));
if (files.length < min) {
  console.log(`${files.length} programs found in ${inputs.join(" ") || "no arguments"}, fewer than --min ${min}: nothing to compare is a failure`);
  console.log(`0/${files.length} passed`);
  process.exit(1);
}
const V = variant ? variants[variant] : {};
const diffLines = (a, b) => diffWith(a, b, { max: 200, window: 40 });
// scripts/check.sh runs shards side by side, each with its own daemon port.
if (live && process.env.OUI_SHARD) port += +process.env.OUI_SHARD;

// Errors a page shows: script errors, console errors, failed requests and HTTP errors, with
// the page's own address replaced so both sides can be compared. errs.idle() waits for the
// requests in flight (but the live event stream, which never ends) to finish, so closing the
// page does not abort them: a live page posts its island status to /client-error 400 ms after
// it draws a chart, and on a slow machine that request is still open when the case is done.
function watchErrors(page, base) {
  const errs = [];
  const open = new Set(), stream = (r) => /\/events|\/sse|text\/event-stream/.test(r.url());
  let wake = null, navs = 0;
  // The page loads once; a page that reloads itself (a live page told its view is gone) is
  // reported, and aborts what it had in flight.
  page.on("framenavigated", (f) => { if (f === page.mainFrame()) navs++; });
  errs.reloads = () => navs > 1 ? [`the page loaded ${navs} times`] : [];
  const done = (r) => { open.delete(r); if (!open.size && wake) wake(); };
  page.on("request", (r) => { if (!stream(r)) open.add(r); });
  page.on("requestfinished", done);
  errs.idle = async () => {
    if (!open.size) return;
    let t;
    await Promise.race([new Promise((r) => { wake = r; }), new Promise((r) => { t = setTimeout(r, 10000); })]);
    clearTimeout(t);
    for (const r of open) errs.push("request still open after 10 s: " + local(r.url()));
  };
  const local = (u) => u.split(base).join("<page>");
  page.on("pageerror", (e) => errs.push("script error: " + e.message));
  page.on("console", (m) => {
    // A failed load is also logged as a console error; requestfailed and response name the URL.
    if (m.type() === "error" && !/^Failed to load resource/.test(m.text())) errs.push("console error: " + local(m.text()));
  });
  errs.reports = [];
  page.on("requestfailed", (r) => {
    done(r);
    let why = r.failure()?.errorText || "";
    // A live page's report to the daemon (island status, script errors) is a keepalive fetch,
    // which Chromium hands to the browser process; DevTools can then show it as aborted while
    // it still arrives. Whether the daemon got it is checked after the case (reportsArrived).
    if (why === "net::ERR_ABORTED" && r.method() === "POST" && /\/client-error$/.test(r.url()) && navs <= 1) {
      errs.reports.push(r.postData() || "");
      return;
    }
    if (navs > 1) why += ` (the page navigated ${navs} times)`;
    if (why === "net::ERR_ABORTED" && /\/events|\/sse|text\/event-stream/.test(r.url())) return; // the live stream, closed with the page
    // A report the page posted names what it reported (the body is the page's own JSON).
    const body = r.method() === "POST" && r.postData() ? " " + r.postData().slice(0, 300) : "";
    errs.push("request failed: " + local(r.url()) + " " + why + body);
  });
  page.on("response", (r) => { if (r.status() >= 400) errs.push(`HTTP ${r.status()}: ${local(r.url())}`); });
  return errs;
}

// reportsArrived(name, bodies): the problems with reports a live page posted that DevTools
// showed as aborted: each must be what the daemon's status for the page holds (the last
// island report, and every error reported).
async function reportsArrived(name, bodies) {
  if (!bodies.length) return [];
  const st = await (await fetch(`${info.url.replace(/\/$/, "")}/api/status/${name}`, { headers: { "X-Oui-Token": info.token } })).json();
  const got = st.client || {}, out = [];
  const islands = bodies.map((b) => JSON.parse(b)).filter((b) => b.islands).map((b) => b.islands);
  const strip = (is) => JSON.stringify((is || []).map(({ path, kind, component, status, width, height, error }) => ({ path, kind, component, status, width, height, error: error || "" })));
  if (islands.length && strip(islands[islands.length - 1]) !== strip(got.islands))
    out.push(`the island report did not reach the daemon: sent ${strip(islands[islands.length - 1])}, the daemon has ${strip(got.islands)}`);
  for (const b of bodies.map((b) => JSON.parse(b)).filter((b) => b.errors))
    for (const e of b.errors) if (!(got.errors || []).some((g) => g.message === e.message)) out.push("a script error report did not reach the daemon: " + e.message);
  return out;
}

const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: V.zoom ? Math.round(width / V.zoom) : width, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce", ...(V.ctx || {}) };
const distDir = path.join(here, "../dist");
// Our pages go to a directory of this run's own, so runs over the same files can overlap.
const oursDir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-fidelity-"));
const pageName = (f) => (path.basename(path.dirname(f)) + "-" + path.basename(f, ".oui")).replace(/[^A-Za-z0-9_-]/g, "_");
let server = null, guard = null, info = null;
if (live) {
  for (const f of files) fs.copyFileSync(f, path.join(oursDir, pageName(f) + ".oui"));
  await assertPortFree(port);
  server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, ...(theme ? ["--mode", theme] : []), oursDir], { stdio: ["ignore", "ignore", "inherit"] });
  guard = guardServer(server);
  for (let i = 0; i < 100 && !info; i++) {
    await new Promise((r) => setTimeout(r, 100));
    try { info = JSON.parse(fs.readFileSync(path.join(oursDir, ".htmx-oui/daemon.json"), "utf8")); } catch {}
  }
  if (!info) { console.error("daemon did not start"); guard.stop(); process.exit(2); }
}

// measure: the normalized DOM and styles, the accessibility tree, the page size, a screenshot.
async function measure(page) {
  await page.bringToFront();
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(live ? 300 : 150);
  // Let finite CSS transitions and animations end (a chevron turning as a section opens on
  // mount), so both sides are compared at rest; endless ones (spinners) are left running.
  await page.evaluate(() => Promise.race([new Promise((r) => setTimeout(r, 2000)), Promise.all(document.getAnimations()
    .filter((a) => Number.isFinite(a.effect?.getComputedTiming().endTime)).map((a) => a.finished.catch(() => {})))]));
  const [dom, styles] = (await page.evaluate(normalize)).split("\n== styles\n");
  const els = await page.evaluate(() => document.querySelectorAll("#root *").length);
  let aria;
  try { aria = await page.locator("body").ariaSnapshot({ timeout: 5000 }); } catch (e) { aria = "ariaSnapshot failed: " + e.message.split("\n")[0]; }
  const size = await page.evaluate(() => document.documentElement.scrollWidth + "x" + document.documentElement.scrollHeight);
  // A page too tall for one capture (a chart 999999 px high) is compared by its first screen;
  // the page sizes are compared anyway.
  const png = await page.screenshot({ fullPage: true }).catch(() => page.screenshot());
  return { dom, styles, els, aria, size, png };
}

// A relative URL in a program (url(x) in a style) resolves against each side's own page
// directory; computed styles name that directory "<page>" so both sides compare.
const atPage = (m, dir) => ({ ...m, styles: m.styles.split(dir + "/").join("<page>/") });

let failed = 0;
for (const f of files) {
  const src = fs.readFileSync(f, "utf8");
  const lib = src.match(/^\/\/\s*lib:\s*(\w+)/m)?.[1] ?? "default";
  const base = f.replace(/\.oui$/, "");
  const ctx = await browser.newContext(ctxOpts);
  if (theme) {
    // Init scripts can run before <html> exists; set the mode as soon as it does.
    await ctx.addInitScript((mode) => {
      if (location.protocol !== "file:" || location.href.endsWith(".ours.html")) return; // ours sets its own mode
      const set = () => {
        document.documentElement.setAttribute("data-openui-theme", mode);
        document.documentElement.style.colorScheme = mode;
      };
      if (document.documentElement) set();
      else new MutationObserver((_, o) => { if (document.documentElement) { o.disconnect(); set(); } }).observe(document, { childList: true });
    }, theme);
  }
  if (V.rtl) {
    await ctx.addInitScript(() => {
      const set = () => document.documentElement.setAttribute("dir", "rtl");
      if (document.documentElement) set();
      else new MutationObserver((_, o) => { if (document.documentElement) { o.disconnect(); set(); } }).observe(document, { childList: true });
    });
  }
  const refPage = await ctx.newPage(), ourPage = await ctx.newPage();
  if (V.media) { await refPage.emulateMedia({ media: V.media }); await ourPage.emulateMedia({ media: V.media }); }
  const ourUrl = live ? `${info.url}/p/${pageName(f)}` : "file://" + path.join(oursDir, path.basename(base) + ".ours.html");
  const refErrs = watchErrors(refPage, "file://" + distDir), ourErrs = watchErrors(ourPage, live ? info.url.replace(/\/$/, "") + "/p" : "file://" + oursDir);
  const problems = [];
  let ref = null, ours = null;
  try {
    // Upstream.
    await refPage.goto("file://" + path.join(distDir, "index.html"));
    if (theme) {
      await refPage.evaluate(([s, l, mode]) => new Promise((resolve) => {
        const { React, createRoot, Renderer, ThemeProvider, libraries } = window.__Ref;
        const el = React.createElement(Renderer, { response: s, library: libraries[l], isStreaming: false, onAction: () => {} });
        createRoot(document.getElementById("root")).render(React.createElement(ThemeProvider, { mode }, el));
        setTimeout(resolve, 300);
      }), [src, lib, theme]);
    } else await refPage.evaluate(([s, l]) => window.renderRef(s, l, false), [src, lib]);
    ref = atPage(await measure(refPage), "file://" + distDir);
    // Ours: a standalone page from the CLI loaded from a file, or the daemon's page.
    if (!live) fs.writeFileSync(new URL(ourUrl).pathname, execFileSync(bin, ["render", "--library", lib, "--standalone", ...(theme ? ["--mode", theme] : []), f], { encoding: "utf8" }));
    await ourPage.goto(ourUrl);
    ours = atPage(await measure(ourPage), live ? info.url.replace(/\/$/, "") + "/p" : "file://" + oursDir);
    if (!live) fs.unlinkSync(new URL(ourUrl).pathname);
  } catch (e) {
    problems.push("could not render: " + e.message.split("\n")[0]);
  }
  await Promise.all([refErrs.idle(), ourErrs.idle()]);
  // Upstream's own logs (React reports a component's error on the console) are allowed; a file
  // of its page that fails to load is not.
  // A relative URL from the program (an image src) fails on both sides alike: not upstream's file.
  const ownErrs = refErrs.filter((e) => /^(request failed|HTTP \d+): <page>/.test(e) && !ourErrs.includes(e));
  ourErrs.push(...ourErrs.reloads());
  if (live) ourErrs.push(...await reportsArrived(pageName(f), ourErrs.reports).catch((e) => ["could not read the daemon's status: " + e.message]));
  const newErrs = ourErrs.filter((e) => !refErrs.includes(e));
  await ctx.close();

  const report = [];
  let pixelRatio = 1, diffPng = null, a = null, b = null;
  if (ref && ours) {
    a = PNG.sync.read(ref.png); b = PNG.sync.read(ours.png);
    if (a.width === b.width && a.height === b.height) {
      diffPng = new PNG({ width: a.width, height: a.height });
      const n = pixelmatch(a.data, b.data, diffPng.data, a.width, a.height, { threshold: 0.1 });
      pixelRatio = n / (a.width * a.height);
    }
    if (ref.els === 0 && ours.els === 0) problems.push("nothing rendered on either side");
    if (ref.dom !== ours.dom) { problems.push("dom"); report.push(diffLines(ref.dom, ours.dom) + "\n\n=== upstream ===\n" + ref.dom + "\n\n=== ours ===\n" + ours.dom); }
    else if (ref.styles !== ours.styles) { problems.push("styles"); report.push("computed styles (upstream -> ours):\n" + styleDiff(ref.styles, ours.styles)); }
    if (ref.aria !== ours.aria) { problems.push("aria"); report.push("accessibility tree:\n" + diffLines(ref.aria, ours.aria) + "\n\n=== upstream ===\n" + ref.aria + "\n\n=== ours ===\n" + ours.aria); }
    if (ref.size !== ours.size) problems.push(`size ${ref.size} vs ${ours.size}`);
    if (pixelRatio > maxPixelRatio) problems.push(`pixels=${(pixelRatio * 100).toFixed(3)}% (${a.width}x${a.height} vs ${b.width}x${b.height})`);
  }
  if (ownErrs.length) { problems.push("upstream errors"); report.push("upstream's page:\n" + ownErrs.join("\n")); }
  if (newErrs.length) { problems.push("errors"); report.push("ours, not upstream:\n" + newErrs.join("\n")); }
  if (problems.length === 0) {
    console.log("PASS", f);
    for (const ext of [".diff.txt", ".diff.png", ".ref.png", ".ours.png"]) fs.rmSync(base + ext, { force: true });
  } else {
    failed++;
    const msgs = [...ownErrs, ...newErrs].slice(0, 3).join("; ");
    console.log("FAIL", f, problems.join(" "), msgs);
    fs.writeFileSync(base + ".diff.txt", report.join("\n\n") + "\n");
    if (ref) fs.writeFileSync(base + ".ref.png", ref.png);
    if (ours) fs.writeFileSync(base + ".ours.png", ours.png);
    if (diffPng) fs.writeFileSync(base + ".diff.png", PNG.sync.write(diffPng));
  }
}
await browser.close();
if (guard) guard.stop();
fs.rmSync(oursDir, { recursive: true, force: true });
const how = [live ? "live" : "standalone", variant, theme, width !== 800 ? width + "px" : null].filter(Boolean).join(", ");
if (failed) console.log(`reproduce one: node scripts/fidelity.mjs --bin ${bin}${live ? " --live" : ""}${variant ? " --variant " + variant : ""}${theme ? " --theme " + theme : ""}${width !== 800 ? " --width " + width : ""} FILE`);
console.log(`${files.length - failed}/${files.length} passed (${how})`);
process.exit(failed ? 1 : 0);
