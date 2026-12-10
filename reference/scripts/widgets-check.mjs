// Widgets check (ADR 0010): serve examples/dashboard/dashboard.oui with two --widgets dirs (a
// copy of examples/widgets, and an empty one), --mode system and --theme
// testdata/theme/brand.json, and verify in Chromium that
//   1. ChartJS (bundled Chart.js) and Sparkline mount, with the scripts in the fixed order,
//   2. a file edit updates both in place (same DOM nodes, Chart.js instance kept; no remount),
//   3. clicking a Sparkline point writes its $binding (state) and fires its action prop
//      (an event at /api/events),
//   4. a page that uses no widget loads none of their scripts,
//   5. an edit that adds one to an open page adds the scripts without a page load (what the
//      person typed stays),
//   6. a widget with no script, or whose mount throws, says so in its place,
//   7. and an edit in either widgets dir reaches the open page without a daemon restart; one
//      that doesn't load (bad JSON, a widget both dirs declare) shows as widgetsError in status
//      and leaves the page as it was,
//   8. and with --mode system, a change of the browser's colour scheme reaches mounted widgets:
//      update runs with the same props and api.theme() returns the new mode and its tokens,
//      upstream's defaults merged with the --theme file's (the Sparkline takes its colours
//      from them),
//   9. ZoomScatter (bundled d3, d3-zoom) draws its points; the wheel zooms and a drag pans
//      (the d3 zoom transform and the points move); a file edit updates it in place and keeps
//      the zoom; a double-click does nothing and Reset zooms out; a label shows exactly when
//      its point has LABEL_PX of room on screen, and a tap follows the same rule (no room:
//      zoom towards it; room: write the $binding and fire the action); with the colour
//      scheme change above it redraws in the new mode's palette,
//  10. and `render --standalone` of a ZoomScatter page, opened from disk with every request
//      but the file refused, draws it from the inlined d3 and zooms on the wheel.
//
// Usage: node scripts/widgets-check.mjs [--bin ../htmx-oui] [--port 7405] [--verbose]
import { createRequire } from "node:module";
import { execFileSync, execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { offline } from "./offline.mjs";
import { tokenApi } from "./interact/harness.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../..");

const args = process.argv.slice(2);
let bin = path.join(repo, "htmx-oui"), port = 7405, verbose = false;
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--bin") bin = path.resolve(args[++i]);
  else if (args[i] === "--port") port = +args[++i];
  else if (args[i] === "--verbose") verbose = true;
}

let failures = 0;
const check = (ok, what) => {
  console.log(`${ok ? "ok  " : "FAIL"} ${what}`);
  if (!ok) failures++;
};

const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-widgets-"));
const pagePath = path.join(dir, "dashboard.oui");
const src = fs.readFileSync(path.join(repo, "examples/dashboard/dashboard.oui"), "utf8");
fs.writeFileSync(pagePath, src);
const plainForm = `Form("f", Buttons([Button("Send")]), [FormControl("Name", Input("name"))])`;
fs.writeFileSync(path.join(dir, "plain.oui"), `root = Stack([TextContent("no widgets here"), ${plainForm}])\n`);
const wdir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-widgets-dir-"));
fs.cpSync(path.join(repo, "examples/widgets"), wdir, { recursive: true });
const wdir2 = fs.mkdtempSync(path.join(os.tmpdir(), "oui-widgets-dir2-"));
fs.mkdirSync(path.join(wdir2, "widgets"));

const srv = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, "--mode", "system", "--theme", path.join(repo, "testdata/theme/brand.json"), "--widgets", wdir, "--widgets", wdir2, dir], { stdio: ["ignore", "pipe", "pipe"] });
srv.stderr.on("data", (d) => verbose && process.stderr.write(d));
srv.on("exit", (code) => { if (code) console.error("server exited with", code); });
let token = null;
for (let i = 0; i < 100 && !token; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { token = JSON.parse(fs.readFileSync(path.join(dir, ".htmx-oui/daemon.json"), "utf8")).token; } catch {}
}
if (!token) { console.error("daemon did not start"); srv.kill(); process.exit(1); }
const base = `http://127.0.0.1:${port}`;
const api = tokenApi(base, token);

const browser = offline(await pw.chromium.launch());
const page = await browser.newPage({ viewport: { width: 900, height: 900 } });
const errs = [];
page.on("pageerror", (e) => errs.push(e.message));
page.on("console", (m) => { if (m.type() === "error") errs.push(m.text()); });
const waitFor = async (fn, arg, what) => {
  try { await page.waitForFunction(fn, arg, { timeout: 5000 }); return true; } catch { check(false, what + " (timed out)"); return false; }
};

try {
  await page.goto(`${base}/p/dashboard`);
  const scripts = await page.evaluate(() => [...document.scripts].map((s) => s.getAttribute("src")).filter(Boolean));
  const tail = scripts.slice(scripts.indexOf("/assets/js/oui-widgets.js"));
  check(JSON.stringify(tail) === JSON.stringify(["/assets/js/oui-widgets.js", "/vendor/chart.umd.min.js", "/vendor/d3.min.js", "/widgets/ChartJS.js", "/widgets/Sparkline.js", "/widgets/ZoomScatter.js"]),
    "script order: core, oui-widgets.js, vendor.json libraries, widget scripts: " + tail.join(" "));

  // 1. mount
  await waitFor(() => {
    const c = document.querySelector('[data-oui-widget="ChartJS"] canvas');
    return c && window.Chart && window.Chart.getChart(c);
  }, null, "ChartJS mounted a Chart.js chart");
  const chart0 = await page.evaluate(() => {
    const c = document.querySelector('[data-oui-widget="ChartJS"] canvas');
    c.__probe = "kept";
    const ch = window.Chart.getChart(c);
    ch.__probe = "kept";
    return { data: ch.data.datasets[0].data, h: c.parentElement.style.height };
  });
  check(JSON.stringify(chart0.data) === "[12,19,7,15]" && chart0.h === "240px", "ChartJS mounted with its props: " + JSON.stringify(chart0));
  const spark0 = await page.evaluate(() => {
    const el = document.querySelector('[data-oui-widget="Sparkline"]');
    const svg = el.querySelector("svg");
    if (svg) svg.__probe = "kept";
    return { circles: el.querySelectorAll("circle").length, label: el.textContent };
  });
  check(spark0.circles === 7 && spark0.label.includes("Last 7 days"), "Sparkline mounted: " + JSON.stringify(spark0));

  // 2. file edit -> update in place
  fs.writeFileSync(pagePath, src.replace("[12, 19, 7, 15]", "[1, 2, 3, 4]").replace("[3, 5, 4, 8, 6, 9, 12]", "[3, 5, 4, 8, 6]"));
  await waitFor(() => {
    const c = document.querySelector('[data-oui-widget="ChartJS"] canvas');
    const ch = c && window.Chart.getChart(c);
    return ch && ch.data.datasets[0].data.join() === "1,2,3,4";
  }, null, "ChartJS got the edited data");
  const kept = await page.evaluate(() => {
    const c = document.querySelector('[data-oui-widget="ChartJS"] canvas');
    const svg = document.querySelector('[data-oui-widget="Sparkline"] svg');
    return {
      canvas: c.__probe, chart: window.Chart.getChart(c).__probe, svg: svg && svg.__probe,
      circles: document.querySelectorAll('[data-oui-widget="Sparkline"] circle').length,
    };
  });
  check(kept.canvas === "kept" && kept.chart === "kept", "ChartJS updated in place (same canvas and Chart instance)");
  check(kept.svg === "kept" && kept.circles === 5, "Sparkline updated in place: " + JSON.stringify(kept));

  // 3. action + binding
  const before = await api("/api/events/dashboard?since=0");
  await page.click('[data-oui-widget="Sparkline"] circle[data-index="3"]');
  // The daemon answers a wait as soon as the next event is logged (or with none after 30 s).
  const after = before.length ? before[before.length - 1].seq : 0;
  await api(`/api/events/dashboard?since=${after}&wait=30s`);
  const events = await api("/api/events/dashboard?since=0");
  const ev = events[events.length - 1];
  check(events.length === before.length + 1 && ev && ev.event && ev.event.type === "continue_conversation" && JSON.stringify(ev.event).includes("Picked a day"),
    "action prop fired a host event: " + JSON.stringify(ev && ev.event));
  await waitFor(() => document.querySelector("#root").textContent.includes("day index: 3"), null, "the $binding reached the page");
  const state = await api("/api/state/dashboard");
  check(state.state && state.state["$day"] === 3,
    "the $binding is in the state store: " + JSON.stringify(state.state).slice(0, 200));
  const selected = await page.evaluate(() => document.querySelector('[data-oui-widget="Sparkline"] circle[data-index="3"]').getAttribute("r"));
  check(selected === "5", "Sparkline re-rendered with selected = 3 (update)");

  // 9. ZoomScatter: the bundled d3 and d3-zoom.
  const zs = '[data-oui-widget="ZoomScatter"]';
  await waitFor((sel) => document.querySelectorAll(sel + " circle.dot").length === 24, zs, "ZoomScatter drew its 24 points");
  const zsState = () => page.evaluate((sel) => {
    const el = document.querySelector(sel);
    const t = window.d3.zoomTransform(el.querySelector("svg > g"));
    const c = el.querySelector("g.pt").transform.baseVal.consolidate().matrix;
    return { k: t.k, x: t.x, y: t.y, cx: c.e, cy: c.f, n: el.querySelectorAll("circle.dot").length,
      svg: el.querySelector("svg").__probe, version: window.d3.version, ticks: el.querySelectorAll(".tick").length };
  }, zs);
  await page.evaluate((sel) => { document.querySelector(sel + " svg").__probe = "kept"; }, zs);
  const z0 = await zsState();
  check(z0.k === 1 && z0.n === 24 && z0.ticks > 4 && /^7\./.test(z0.version), "ZoomScatter mounted with d3 " + z0.version + ": " + JSON.stringify(z0));
  await page.locator(zs + " svg").scrollIntoViewIfNeeded();
  const box = await page.locator(zs + " svg > g > rect").boundingBox();
  const mid = [box.x + box.width / 2, box.y + box.height / 2];
  await page.mouse.move(...mid);
  await page.mouse.wheel(0, -400);
  await waitFor((sel) => window.d3.zoomTransform(document.querySelector(sel + " svg > g")).k > 1.5, zs, "the wheel zoomed ZoomScatter in");
  const z1 = await zsState();
  check(z1.k > 1.5 && (z1.cx !== z0.cx || z1.cy !== z0.cy), "the wheel zoomed in and moved the points: " + JSON.stringify(z1));
  // The svg scales with its box (viewBox), so 60 screen px pan by 60 / scale user units.
  const scale = box.width / (await page.evaluate((sel) => +document.querySelector(sel + " svg > g > rect").getAttribute("width"), zs));
  await page.mouse.move(...mid);
  await page.mouse.down();
  await page.mouse.move(mid[0] + 60, mid[1] + 20, { steps: 5 });
  await page.mouse.up();
  const z2 = await zsState();
  const dx = 60 / scale;
  check(z2.k === z1.k && Math.abs(z2.x - z1.x - dx) < 2 && Math.abs(z2.cx - z1.cx - dx) < 2, `a drag panned ZoomScatter by ${dx.toFixed(1)} units: ` + JSON.stringify(z2));
  const cur = fs.readFileSync(pagePath, "utf8");
  fs.writeFileSync(pagePath, cur.replace('{x: 10.2, y: 89.1, label: "/sync", group: "Mobile"}', '{x: 10.2, y: 89.1, label: "/sync", group: "Mobile"}, {x: 10.6, y: 90, group: "Web"}'));
  await waitFor((sel) => document.querySelectorAll(sel + " circle.dot").length === 25, zs, "ZoomScatter got the edited points");
  const z3 = await zsState();
  check(z3.n === 25 && z3.svg === "kept" && z3.k === z2.k && z3.x === z2.x, "ZoomScatter updated in place and kept its zoom: " + JSON.stringify(z3));
  await page.mouse.dblclick(box.x + 10, box.y + 10);
  await page.waitForTimeout(400);
  const zd = await zsState();
  check(zd.k === z3.k && zd.x === z3.x, "a double-click does not zoom (one meaning per tap): " + JSON.stringify(zd));
  await page.click(zs + " text.reset");
  await waitFor((sel) => window.d3.zoomTransform(document.querySelector(sel + " svg > g")).k === 1, zs, "Reset zoomed back out");
  const z4 = await zsState();
  check(z4.k === 1 && z4.x === 0 && z4.y === 0, "Reset zoomed back out: " + JSON.stringify(z4));

  // Progressive disclosure: a label shows exactly when its point has LABEL_PX of room, and a
  // tap follows the same rule: a point without room zooms towards it, one with room is picked.
  const levels = () => page.evaluate((sel) => {
    const el = document.querySelector(sel), z = el.__ouiZoom || el.__zoomScatter;
    const k = window.d3.zoomTransform(el.querySelector("svg > g")).k;
    const pts = [...el.querySelectorAll("g.pt")].map((g, i) => ({ room: z.room(i, k), o: +g.querySelector("text").getAttribute("opacity") }));
    return { k, label: z.LABEL_PX, pts };
  }, zs);
  const agree = (lv) => lv.pts.every((p) => (p.o > 0) === (p.room > lv.label));
  let lv = await levels();
  check(agree(lv) && lv.pts.some((p) => p.room < lv.label), "at zoom 1 labels show only on points with room, and some have none: " +
    JSON.stringify(lv.pts.map((p) => [Math.round(p.room), p.o])));
  const target = lv.pts.reduce((best, p, i) => (p.room < lv.pts[best].room ? i : best), 0);
  const evList = await api("/api/events/dashboard?since=0");
  const evBefore = evList.length, evSeq = evList.length ? evList[evList.length - 1].seq : 0;
  const pick = zs + ` g.pt:nth-child(${target + 1})`;
  let taps = 0;
  while (lv.pts[target].room <= lv.label && taps < 6) {
    const k0 = lv.k;
    await page.locator(pick + " circle.dot").click({ force: true });
    taps++;
    await waitFor(([sel, k0]) => window.d3.zoomTransform(document.querySelector(sel + " svg > g")).k > k0 * 2.9, [zs, k0], "a tap on a point without room zoomed towards it");
    await page.waitForTimeout(100);
    lv = await levels();
    check(agree(lv), `after tap ${taps} (zoom ${lv.k.toFixed(2)}) labels still show exactly on points with room`);
  }
  const evMid = (await api("/api/events/dashboard?since=0")).length;
  check(taps > 0 && evMid === evBefore && lv.pts[target].o > 0, `${taps} tap(s) zoomed in until the point showed its label, firing nothing`);
  await page.locator(pick + " circle.dot").click({ force: true });
  await waitFor(() => document.querySelector("#root").textContent.includes("endpoint: /"), null, "a tap on a labelled point wrote its $binding");
  await api(`/api/events/dashboard?since=${evSeq}&wait=30s`);
  const zsel = await api("/api/state/dashboard");
  const evs = await api("/api/events/dashboard?since=0");
  check(/^\//.test(zsel.state["$endpoint"] || "") && evs.length === evBefore + 1 && JSON.stringify(evs[evs.length - 1].event).includes("Picked an endpoint"),
    "a tap on a labelled point picked it: " + JSON.stringify({ endpoint: zsel.state["$endpoint"], event: evs[evs.length - 1].event.humanFriendlyMessage }));
  await page.click(zs + " text.reset");
  await waitFor((sel) => window.d3.zoomTransform(document.querySelector(sel + " svg > g")).k === 1, zs, "Reset zoomed back out");

  // 8. mode: the browser switches to dark, then back. The props don't change, so only the
  // theme hook can redraw the widget.
  const upstreamTheme = JSON.parse(fs.readFileSync(path.join(repo, "assets/upstream/theme.json"), "utf8"));
  const brand = JSON.parse(fs.readFileSync(path.join(repo, "testdata/theme/brand.json"), "utf8"));
  const defaults = {
    light: { ...upstreamTheme.light, ...brand.lightTheme },
    dark: { ...upstreamTheme.dark, ...brand.darkTheme },
  };
  const sparkTheme = () => page.evaluate(() => {
    const el = document.querySelector('[data-oui-widget="Sparkline"]');
    const th = el.__ouiWidget.api.theme();
    return {
      mode: th.mode, token: th.tokens.textInfoPrimary, palette: th.tokens.defaultChartPalette,
      stroke: el.querySelector("polyline").getAttribute("stroke"),
      dot: el.querySelector('circle[data-index="0"]').getAttribute("fill"),
      svg: el.querySelector("svg").__probe, props: el.getAttribute("data-oui-props"),
    };
  });
  const light0 = await sparkTheme();
  check(light0.mode === "light" && JSON.stringify(light0.palette) === JSON.stringify(defaults.light.defaultChartPalette) && light0.stroke === defaults.light.textInfoPrimary && light0.dot === defaults.light.foreground,
    "Sparkline drew with the light theme: " + JSON.stringify(light0));
  for (const scheme of ["dark", "light"]) {
    await page.emulateMedia({ colorScheme: scheme });
    const want = defaults[scheme];
    if (await waitFor((w) => document.querySelector('[data-oui-widget="Sparkline"] polyline').getAttribute("stroke") === w, want.textInfoPrimary,
      `Sparkline redrew with the ${scheme} theme after the colour scheme change (emulateMedia colorScheme ${scheme})`)) {
      const got = await sparkTheme();
      const zc = await page.evaluate((sel) => {
        const el = document.querySelector(sel);
        return { fill: el.querySelector("circle.dot").getAttribute("fill"), text: el.querySelector(".tick text").getAttribute("fill"),
          svg: el.querySelector("svg").__probe };
      }, zs);
      check(zc.fill === want.defaultChartPalette[0] && zc.text === want.textNeutralSecondary && zc.svg === "kept",
        `colour scheme ${scheme}: ZoomScatter redrew in place with the ${scheme} palette and text colour: ` + JSON.stringify(zc));
      check(got.mode === scheme && got.token === want.textInfoPrimary && JSON.stringify(got.palette) === JSON.stringify(want.defaultChartPalette) && got.dot === want.foreground && got.svg === "kept" && got.props === light0.props,
        `colour scheme ${scheme}: update ran in place with the same props and api.theme() gave mode ${scheme} and its tokens: ` + JSON.stringify(got));
    }
  }

  // 4. no widget -> no widget scripts
  await page.goto(`${base}/p/plain`);
  const plain = await page.evaluate(() => [...document.scripts].map((s) => s.getAttribute("src")).filter(Boolean));
  check(!plain.some((s) => s.includes("oui-widgets") || s.startsWith("/widgets/") || s.includes("chart.umd")), "a page without widgets loads none of their scripts");

  // 5. an edit that adds a widget to an open page: oui.js adds the scripts the
  // server named at page load. No page load, so the view and what was typed stay.
  let loads = 0;
  page.on("load", () => loads++);
  const sessionOf = () => page.evaluate(() => JSON.parse(document.body.getAttribute("hx-headers"))["X-Oui-Session"]);
  const s1 = await sessionOf();
  await page.fill('input[name="name"]', "Ann");
  await page.waitForTimeout(500);
  fs.writeFileSync(path.join(dir, "plain.oui"), `root = Stack([TextContent("now with one"), ${plainForm}, Sparkline([1, 3, 2])])\n`);
  if (await waitFor(() => document.querySelectorAll('[data-oui-widget="Sparkline"] circle').length === 3, null, "added widget mounted")) {
    const after = { loads, same: (await sessionOf()) === s1, typed: await page.inputValue('input[name="name"]') };
    check(after.loads === 0 && after.same && after.typed === "Ann",
      "an edit that adds a widget mounts it without a page load: " + JSON.stringify(after));
    const added = await page.evaluate(() => [...document.scripts].map((x) => x.getAttribute("src")).filter(Boolean));
    check(JSON.stringify(added.slice(added.indexOf("/assets/js/oui-widgets.js"))) === JSON.stringify(["/assets/js/oui-widgets.js", "/vendor/chart.umd.min.js", "/vendor/d3.min.js", "/widgets/ChartJS.js", "/widgets/Sparkline.js", "/widgets/ZoomScatter.js"]),
      "the added scripts are the server's list, in order");
  }

  check(errs.length === 0, "no page errors" + (errs.length ? ": " + errs.join(" | ") : ""));

  // 6. what the person sees when a widget has no script, and when its mount throws
  const failText = await page.evaluate(() => {
    const island = (name) => {
      const el = document.createElement("div");
      el.setAttribute("data-oui-island", "widget");
      el.setAttribute("data-oui-widget", name);
      el.setAttribute("data-oui-props", "{}");
      document.getElementById("root").appendChild(el);
      window.OUIWidgets.mount(el);
      return el.textContent;
    };
    window.OUI.widget("Boom", { mount() { throw new Error("boom"); } });
    return [island("Nope"), island("Boom")];
  });
  check(failText[0] === "Nope is not available on this page." && failText[1] === "Boom could not be drawn.",
    "failure text: " + JSON.stringify(failText));

  // 7. widgets dir edits, no restart. A new widget in the second dir and an edited script
  // reach the open page.
  const status = () => api("/api/status/plain");
  const badgeJSON = JSON.stringify({ description: "A text badge.", slots: ["Card"],
    props: { type: "object", properties: { text: { type: "string" } }, required: ["text"] } });
  fs.writeFileSync(path.join(wdir2, "widgets/Badge.json"), badgeJSON);
  fs.writeFileSync(path.join(wdir2, "widgets/Badge.js"), `OUI.widget("Badge", {mount(el, props) { el.textContent = "badge:" + props.text; }});\n`);
  fs.writeFileSync(path.join(dir, "plain.oui"), `root = Stack([Badge("one"), Sparkline([1, 3, 2])])\n`);
  await waitFor(() => { const b = document.querySelector('[data-oui-widget="Badge"]'); return b && b.textContent === "badge:one"; }, null,
    "a widget added to the second widgets dir draws on the open page");
  fs.writeFileSync(path.join(wdir2, "widgets/Badge.js"), `OUI.widget("Badge", {mount(el, props) { el.textContent = "BADGE:" + props.text; }});\n`);
  await waitFor(() => { const b = document.querySelector('[data-oui-widget="Badge"]'); return b && b.textContent === "BADGE:one"; }, null,
    "an edited widget script reaches the open page");
  const st0 = await status();
  check(st0.ok === true && st0.widgetsError === undefined, "status is ok after the widgets dir edits: " + JSON.stringify({ ok: st0.ok, widgetsError: st0.widgetsError, client: st0.client && st0.client.errors }));
  // A broken declaration: status says why, the page keeps what it had.
  const waitErr = async (want) => {
    let st = {};
    for (let i = 0; i < 50; i++) {
      await page.waitForTimeout(100);
      st = await status();
      if (!!st.widgetsError === want) break;
    }
    return st;
  };
  fs.writeFileSync(path.join(wdir2, "widgets/Badge.json"), `{"description": `);
  let st = await waitErr(true);
  let still = await page.evaluate(() => document.querySelector('[data-oui-widget="Badge"]').textContent);
  check(st.ok === false && /Badge\.json/.test(st.widgetsError || "") && still === "BADGE:one",
    "a widgets dir edit that doesn't load is reported and changes nothing: " + JSON.stringify({ widgetsError: st.widgetsError, still }));
  fs.writeFileSync(path.join(wdir2, "widgets/Badge.json"), badgeJSON);
  st = await waitErr(false);
  check(!st.widgetsError, "widgetsError clears when the dir loads again");
  // The first dir declares Badge too: an error naming both files.
  fs.writeFileSync(path.join(wdir, "widgets/Badge.json"), badgeJSON);
  fs.writeFileSync(path.join(wdir, "widgets/Badge.js"), `OUI.widget("Badge", {mount(el) { el.textContent = "other"; }});\n`);
  st = await waitErr(true);
  still = await page.evaluate(() => document.querySelector('[data-oui-widget="Badge"]').textContent);
  const both = (st.widgetsError || "").includes(path.join(wdir, "widgets/Badge.json")) && (st.widgetsError || "").includes(path.join(wdir2, "widgets/Badge.json"));
  check(st.ok === false && both && still === "BADGE:one",
    "a widget both dirs declare is reported with both files and changes nothing: " + JSON.stringify({ widgetsError: st.widgetsError, still }));
  fs.rmSync(path.join(wdir, "widgets/Badge.json"));
  fs.rmSync(path.join(wdir, "widgets/Badge.js"));
  st = await waitErr(false);
  check(!st.widgetsError, "widgetsError clears when the duplicate is removed");

  // 10. render --standalone: d3 and the widget scripts are inlined, so the file draws and
  // zooms from disk with every other request refused.
  const zsrc = path.join(dir, "zoom.oui");
  fs.writeFileSync(zsrc, `root = Card([CardHeader("Offline"), ZoomScatter([{x: 1, y: 2}, {x: 2, y: 3, group: "b"}, {x: 3, y: 1}], "x", "y")])\n`);
  const html = execFileSync(bin, ["render", "--standalone", "--mode", "dark", "--widgets", wdir, zsrc], { encoding: "utf8", maxBuffer: 64 << 20 });
  const zfile = path.join(dir, "zoom.html");
  fs.writeFileSync(zfile, html);
  const zurl = "file://" + zfile;
  const sp = await (await browser.newContext({ viewport: { width: 800, height: 600 } })).newPage();
  const bad = [];
  sp.on("pageerror", (e) => bad.push("page error: " + e.message));
  sp.on("console", (m) => { if (m.type() === "error") bad.push("console error: " + m.text()); });
  sp.on("request", (r) => { if (r.url() !== zurl && !r.url().startsWith("data:")) bad.push("request: " + r.url()); });
  await sp.goto(zurl);
  if (await sp.waitForFunction(() => document.querySelectorAll('[data-oui-widget="ZoomScatter"] circle.dot').length === 3, null, { timeout: 5000 }).then(() => true, () => false)) {
    const fill = await sp.evaluate(() => document.querySelector('[data-oui-widget="ZoomScatter"] circle.dot').getAttribute("fill"));
    check(fill === upstreamTheme.dark.textInfoPrimary, "standalone (dark): ZoomScatter drew its points in the dark palette: " + fill);
    const b = await sp.locator('[data-oui-widget="ZoomScatter"] svg > g > rect').boundingBox();
    await sp.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
    await sp.mouse.wheel(0, -400);
    const k = await sp.waitForFunction(() => window.d3.zoomTransform(document.querySelector('[data-oui-widget="ZoomScatter"] svg > g')).k > 1.5, null, { timeout: 5000 }).then(() => true, () => false);
    check(k, "standalone: the wheel zoomed ZoomScatter in");
  } else check(false, "standalone: ZoomScatter drew its 3 points (timed out): " + bad.join(" | "));
  check(!/<script[^>]* src=/.test(html) && bad.length === 0, "standalone: no script src, no requests, no errors" + (bad.length ? ": " + bad.join(" | ") : ""));
  await sp.context().close();
} finally {
  await browser.close();
  srv.kill();
}
console.log(failures ? `${failures} failed` : "all passed");
process.exit(failures ? 1 : 0);
