// Differential test of the chart runtime (assets/js/charts-src/lib/runtime.js) against real
// React: the same chart sources (charts-src) are bundled twice, once on runtime.js and once
// with lib/{runtime,react,react-dom,jsx-runtime}.js swapped for react/react-dom 19 from
// reference/node_modules (every stand-in -- zustand, Radix tooltip, floating-ui -- is shared).
// Both run in Chromium with the same props and the same scripted interactions; the normalized
// DOM (chart + body-level portals), node identity across each step, the chart's onClick
// calls, page errors and the global listeners/observers still alive after unmount are compared
// after every step. A second suite (charts-diff/units.jsx) compares traces of hook, ref,
// reconciliation and event semantics.
//
// Usage: node scripts/charts-diff.mjs [--only substr] [--units-only|--charts-only] [--keep]
//                                      [--runtime other-runtime.js] [dir-or-files...]
//   (default dir ../testdata/fidelity/charts; --runtime tests another runtime.js, e.g. an old copy)
// Props come from upstream's genui components (captured on reference/dist/index.html, as
// charts-fidelity.mjs does). Diffs of failing steps go to $TMPDIR/oui-charts-diff/.
import { createRequire } from "node:module";
import { execSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as esbuild from "esbuild";
import { instrument } from "./charts-diff/instrument.mjs";
import { offline } from "./offline.mjs";
import { diffLines as diffWith } from "./interact/compare.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));
const diffLines = (a, b) => diffWith(a, b, { max: 120, window: 40 });
const repo = path.resolve(here, "../..");
const src = path.join(repo, "assets/js/charts-src");
const dir = path.join(here, "charts-diff");
const args = process.argv.slice(2);
let only = null, keep = false, unitsOnly = false, chartsOnly = false, runtimeFile = null;
const inputs = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--only") only = args[++i];
  else if (args[i] === "--keep") keep = true;
  else if (args[i] === "--units-only") unitsOnly = true;
  else if (args[i] === "--charts-only") chartsOnly = true;
  else if (args[i] === "--runtime") runtimeFile = path.resolve(args[++i]);
  else inputs.push(args[i]);
}
const out = path.join(os.tmpdir(), runtimeFile ? "oui-charts-diff-alt" : "oui-charts-diff");
fs.mkdirSync(out, { recursive: true });
if (!inputs.length) inputs.push(path.join(repo, "testdata/fidelity/charts"));
const files = inputs.flatMap((p) => fs.statSync(p).isDirectory()
  ? fs.readdirSync(p).filter((f) => f.endsWith(".oui")).sort().map((f) => path.join(p, f)) : [p])
  .filter((f) => !only || path.basename(f).includes(only));

// Bundles.
const LIB = new Set(["runtime", "react", "react-dom", "jsx-runtime"].map((n) => path.join(src, "lib", n + ".js")));
const swapPlugin = (impl) => ({
  name: "oui-diff",
  setup(b) {
    b.onResolve({ filter: /^oui-diff-root$/ }, () => ({ path: path.join(dir, `root-${impl}.js`) }));
    if (impl !== "react") {
      if (runtimeFile) b.onResolve({ filter: /runtime(\.js)?$/ }, (a) => {
        if (!a.path.startsWith(".")) return undefined;
        let p = path.resolve(a.resolveDir, a.path);
        if (!p.endsWith(".js")) p += ".js";
        return p === path.join(src, "lib/runtime.js") ? { path: runtimeFile } : undefined;
      });
      return;
    }
    b.onResolve({ filter: /(runtime|react|react-dom|jsx-runtime)(\.js)?$/ }, (a) => {
      if (!a.path.startsWith(".") && !path.isAbsolute(a.path)) return undefined;
      let p = path.resolve(a.resolveDir, a.path);
      if (!p.endsWith(".js")) p += ".js";
      if (LIB.has(p) && a.importer !== path.join(dir, "root-runtime.js")) return { path: path.join(dir, "react-shim.js") };
      return undefined;
    });
  },
});
async function bundle(impl) {
  const outfile = path.join(out, `${impl}.js`);
  await esbuild.build({
    entryPoints: [path.join(dir, "entry.jsx")],
    outfile, bundle: true, format: "iife", target: ["es2020"], legalComments: "none",
    jsx: "automatic", jsxImportSource: path.join(src, "lib"), loader: { ".js": "jsx" },
    alias: { "d3-shape": path.join(src, "lib/d3-shape.js"), "d3-selection": path.join(src, "lib/d3-selection.js") },
    nodePaths: [path.join(repo, "reference/node_modules")],
    define: { "process.env.NODE_ENV": '"production"' },
    plugins: [swapPlugin(impl)], logLevel: "warning",
  });
  // The runtime bundle must not contain React, and the React bundle must not contain runtime.js.
  const code = fs.readFileSync(outfile, "utf8");
  if (impl === "runtime" && /react\.transitional\.element|__CLIENT_INTERNALS/.test(code)) throw new Error("runtime bundle contains React");
  if (impl === "react" && /charts runtime: hook called outside/.test(code)) throw new Error("react bundle contains runtime.js");
  const html = path.join(out, `${impl}.html`);
  fs.writeFileSync(html, `<!doctype html>
<html><head><meta charset="utf-8"><link rel="stylesheet" href="file://${repo}/assets/upstream/openui.css"><style>body{margin:0;padding:16px;background:var(--openui-background);font-family:"Inter",sans-serif}</style></head>
<body><div id="root"><div aria-busy="false" style="position: relative;"><div id="c" style="opacity: 1; transition: opacity 0.2s;"></div></div></div>
<script>${instrument}</script><script src="file://${outfile}"></script></body></html>`);
  return html;
}

// In-page normalization (the rules of charts-fidelity.mjs) plus node identity.
const normalizeInPage = () => {
  const idMap = new Map();
  const canon = (v) => v.replace(/(radix-)?_r_[0-9a-z]+_|«r[0-9a-z]+»|:r[0-9a-z]+:|oui-[A-Za-z0-9_-]+/g, (m) => {
    if (!idMap.has(m)) idMap.set(m, "ID" + idMap.size);
    return idMap.get(m);
  });
  const lines = [];
  let seq = 0;
  const ident = (n) => {
    const tag = n.__diffSeq === undefined ? " #new" : " #" + n.__diffSeq;
    n.__diffNext = seq++;
    return tag;
  };
  const walk = (n, depth) => {
    const pad = "  ".repeat(depth);
    if (n.nodeType === 3) { lines.push(pad + JSON.stringify(n.textContent)); return; }
    if (n.nodeType !== 1) return;
    // runtime.js keeps an empty hidden placeholder when the chart renders nothing.
    if (n.hasAttribute("data-oui-island") && n.hasAttribute("hidden") && !n.firstChild) return;
    const attrs = [];
    for (const a of n.attributes) {
      if (a.name.startsWith("hx-") || a.name.startsWith("data-oui")) continue;
      let v = a.value;
      if (a.name === "style") v = n.style.cssText.split(";").map((s) => s.trim()).filter(Boolean).sort().join("; ");
      if (a.name === "class") v = v.split(/\s+/).filter(Boolean).sort().join(" ");
      if (/^(id|for|aria-controls|aria-labelledby|aria-describedby|clip-path|href|xlink:href|name|data-radix-.*)$/.test(a.name) || /url\(#/.test(v)) v = canon(v);
      attrs.push(a.name + "=" + JSON.stringify(v));
    }
    attrs.sort();
    lines.push(pad + "<" + n.tagName.toLowerCase() + (attrs.length ? " " + attrs.join(" ") : "") + ">" + (n.namespaceURI === "http://www.w3.org/2000/svg" && n.tagName !== "svg" ? "" : n.namespaceURI === "http://www.w3.org/1999/xhtml" ? "" : " ns=" + n.namespaceURI) + ident(n));
    let text = null;
    const flush = () => { if (text !== null) { walk({ nodeType: 3, textContent: text }, depth + 1); text = null; } };
    for (const c of n.childNodes) {
      if (c.nodeType === 3) { text = (text ?? "") + c.textContent; continue; }
      if (c.nodeType === 8) continue; // <!-- --> between text nodes of ours
      flush();
      walk(c, depth + 1);
    }
    flush();
  };
  walk(document.getElementById("c"), 0);
  for (const c of document.body.children) {
    if (c.id === "root" || c.tagName === "SCRIPT" || c.tagName === "STYLE") continue;
    lines.push("-- portal");
    walk(c, 0);
  }
  // Re-number for the next step (identity is relative to the previous snapshot).
  const all = [document.getElementById("c"), ...document.body.querySelectorAll("*")];
  for (const n of all) for (const x of [n, ...n.childNodes]) if (x.__diffNext !== undefined) { x.__diffSeq = x.__diffNext; delete x.__diffNext; }
  return lines.join("\n");
};

const settle = async (page, ms) => {
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(ms);
};

// Prop capture (upstream genui components)
const CHARTS = ["BarChart", "LineChart", "AreaChart", "HorizontalBarChart", "RadarChart", "PieChart",
  "RadialChart", "SingleStackedBarChart", "ScatterChart"];
async function captureProps(browser, srcText, lib) {
  const ctx = await browser.newContext();
  const page = await ctx.newPage();
  await page.goto("file://" + path.join(here, "../dist/index.html"));
  await page.evaluate((names) => {
    window.__cap = [];
    for (const L of Object.values(window.__Ref.libraries)) for (const [n, c] of Object.entries(L.components)) {
      if (!names.includes(c.name ?? n) && !names.includes(n)) continue;
      const orig = c.component;
      c.component = (a) => {
        const o = orig(a);
        window.__cap.push({ n: c.name ?? n, props: JSON.parse(JSON.stringify(a.props, (k, v) =>
          v && v.type === "element" ? { type: "element", typeName: v.typeName, props: v.props } : v)) });
        return o;
      };
    }
  }, CHARTS);
  await page.evaluate(([s, l]) => window.renderRef(s, l, false), [srcText, lib]);
  const cap = (await page.evaluate(() => window.__cap)).at(-1) ?? null;
  await ctx.close();
  return cap;
}

// Prop updates: same shape, new values; reordered and shrunk/grown data (keyed reconciliation).
const isEl = (v, t) => v && v.type === "element" && (!t || v.typeName === t);
const mapNums = (v, f) => Array.isArray(v) ? v.map((x) => mapNums(x, f)) : typeof v === "number" ? f(v)
  : v && typeof v === "object" ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, mapNums(x, f)])) : v;
function updates(name, p) {
  const u = [];
  const clone = (x) => JSON.parse(JSON.stringify(x));
  u.push(["update-same", clone(p)]);
  u.push(["update-values", mapNums(clone(p), (x) => Math.round((x * 1.5 + 1) * 100) / 100)]);
  if (Array.isArray(p.labels) && Array.isArray(p.series) && p.series.every((s) => isEl(s))) {
    const q = clone(p);
    q.labels = [...q.labels].reverse();
    for (const s of q.series) if (Array.isArray(s.props.values)) s.props.values = [...s.props.values].reverse();
    q.series = [...q.series].reverse();
    u.push(["update-reorder", q]);
    const r = clone(p);
    r.labels = [...r.labels, "Extra"];
    for (const s of r.series) if (Array.isArray(s.props.values)) s.props.values = [...s.props.values, 3];
    r.series = [...r.series, { type: "element", typeName: "Series", props: { category: "Added", values: r.labels.map((_, i) => i + 1) } }];
    u.push(["update-grow", r]);
    if (p.series.length > 1) u.push(["update-drop-series", { ...clone(p), series: clone(p.series).slice(1) }]);
    if (p.variant !== undefined || ["BarChart", "HorizontalBarChart"].includes(name))
      u.push(["update-variant", { ...clone(p), variant: name.includes("Bar") ? (p.variant === "stacked" ? "grouped" : "stacked") : p.variant === "linear" ? "step" : "linear" }]);
  } else if (Array.isArray(p.labels) && Array.isArray(p.values)) {
    u.push(["update-reorder", { ...clone(p), labels: [...p.labels].reverse(), values: [...p.values].reverse() }]);
    if (p.labels.length > 1) u.push(["update-shrink", { ...clone(p), labels: p.labels.slice(1), values: p.values.slice(1) }]);
    u.push(["update-grow", { ...clone(p), labels: [...p.labels, "Extra"], values: [...p.values, 5] }]);
    if (name === "PieChart") u.push(["update-variant", { ...clone(p), variant: p.variant === "donut" ? "pie" : "donut" }]);
  } else if (Array.isArray(p.datasets)) {
    u.push(["update-reorder", { ...clone(p), datasets: clone(p.datasets).reverse() }]);
    u.push(["update-grow", { ...clone(p), datasets: [...clone(p.datasets), { type: "element", typeName: "ScatterSeries", props: { name: "New", points: [{ type: "element", typeName: "Point", props: { x: 1, y: 2 } }] } }] }]);
  }
  return u;
}

// The scripted interaction.
// Every step is an async function (page) => void; after it both sides settle and snapshot.
function stepsFor(file, cap) {
  const S = [];
  const at = (page, sel, fx = 0.5, fy = 0.5, scope = "#c") => page.evaluate(([sel, fx, fy, scope]) => {
    const t = sel ? document.querySelector(scope + " " + sel) : document.querySelector("#c svg") || document.querySelector("#c *:not([data-oui-island][hidden])");
    if (!t) return null;
    const r = t.getBoundingClientRect();
    return { x: r.left + r.width * fx, y: r.top + r.height * fy };
  }, [sel, fx, fy, scope]);
  const hover = (sel, fx, fy) => async (page) => {
    const pt = await at(page, sel, fx, fy);
    if (!pt) return "skip";
    await page.mouse.move(pt.x - 40, pt.y - 10);
    await page.mouse.move(pt.x, pt.y, { steps: 4 });
  };
  const click = (sel, fx, fy) => async (page) => {
    const pt = await at(page, sel, fx, fy);
    if (!pt) return "skip";
    await page.mouse.click(pt.x, pt.y);
  };
  S.push(["hover", hover(file.hover.sel, file.hover.fx, file.hover.fy), 900]);
  S.push(["hover-move", hover(null, 0.25, 0.6), 700]);
  S.push(["click-chart", click(null, 0.25, 0.6), 600]);
  S.push(["leave", async (page) => { await page.mouse.move(1, 1); }, 500]);
  S.push(["legend-hover", hover(".openui-chart-legend-item", 0.3, 0.5), 600]);
  S.push(["legend-click", click(".openui-chart-legend-item", 0.3, 0.5), 600]);
  S.push(["legend-toggle", click(".openui-chart-legend-toggle-button"), 600]);
  S.push(["legend-toggle-back", click(".openui-chart-legend-toggle-button"), 600]);
  S.push(["leave-2", async (page) => { await page.mouse.move(1, 1); }, 400]);
  if (file.click) S.push(["header-click", click(file.click), 700]);
  S.push(["scroll-right", click(".openui-chart-scroll-buttons-container button:last-child"), 700]);
  S.push(["resize", async (page) => { await page.setViewportSize({ width: file.resize + 32, height: 600 }); }, 700]);
  S.push(["resize-back", async (page) => { await page.setViewportSize({ width: file.width + 32, height: 600 }); }, 700]);
  if (cap) {
    S.push(["hover-again", hover(file.hover.sel, file.hover.fx, file.hover.fy), 800]);
    for (const [name, props] of updates(cap.n, cap.props))
      S.push([name, async (page) => { await page.evaluate(([n, p]) => window.__diff.update(n, p), [cap.n, props]); }, 700]);
    S.push(["update-sync", async (page) => { await page.evaluate(([n, p]) => window.__diff.update(n, p, false, true), [cap.n, cap.props]); }, 0]);
    S.push(["after-sync", async () => {}, 600]);
    S.push(["leave-3", async (page) => { await page.mouse.move(1, 1); }, 500]);
  }
  S.push(["unmount", async (page) => { await page.evaluate(() => window.__diff.unmount()); }, 500]);
  return S;
}

async function newSide(browser, html, width) {
  const ctx = await browser.newContext({ viewport: { width: width + 32, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce" });
  const page = await ctx.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => { if (m.type() === "error" || m.type() === "warning") errors.push("console." + m.type() + ": " + m.text()); });
  await page.goto("file://" + html);
  return { ctx, page, errors };
}

async function snapshot(side) {
  return {
    dom: await side.page.evaluate(normalizeInPage),
    log: await side.page.evaluate(() => JSON.stringify(window.__diff.log.splice(0))),
    live: await side.page.evaluate(() => window.__liveSummary()),
    errors: side.errors.splice(0).join("\n"),
  };
}

function compare(tag, a, b, problems) {
  const bad = [];
  for (const k of ["dom", "log", "live", "errors"]) if (a[k] !== b[k]) bad.push(k);
  if (!bad.length) return true;
  problems.push(`${tag}: ${bad.join(",")}`);
  let txt = `== ${tag} (- react, + runtime)\n`;
  for (const k of bad) txt += `-- ${k}\n` + (k === "dom" ? diffLines(a.dom, b.dom) : `- ${a[k]}\n+ ${b[k]}`) + "\n";
  fs.appendFileSync(path.join(out, "diff.txt"), txt + "\n");
  return false;
}

// Run.
fs.rmSync(path.join(out, "diff.txt"), { force: true });
const [reactHtml, runtimeHtml] = await Promise.all([bundle("react"), bundle("runtime")]);
const browser = offline(await pw.chromium.launch());
let totalSteps = 0, failedSteps = 0, failedCases = 0;

// Units first.
if (!chartsOnly) {
  const units = await (async () => {
    const s = await newSide(browser, reactHtml, 768);
    const names = await s.page.evaluate(() => Object.keys(window.__diff.units));
    await s.ctx.close();
    return names;
  })();
  for (const name of units) {
    if (only && !name.includes(only)) continue;
    const traces = [];
    for (const html of [reactHtml, runtimeHtml]) {
      const side = await newSide(browser, html, 768);
      await side.page.exposeFunction("__pw", async (op, x, y) => {
        if (op === "move") await side.page.mouse.move(x, y, { steps: 3 });
        else if (op === "click") await side.page.mouse.click(x, y);
        else if (op === "contextmenu") await side.page.mouse.click(x, y, { button: "right" });
      });
      const trace = await side.page.evaluate(async (name) => {
        const log = [];
        const container = document.getElementById("c");
        let root = window.__diff.makeRoot(container);
        const center = (sel) => { const r = document.querySelector(sel).getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; };
        const ctx = {
          container, seq: 0,
          L: (s) => { log.push(s); },
          render: (v, sync) => root.render(window.__diff.wrap(v), sync),
          unmount: () => root.unmount(),
          task: () => new Promise((r) => setTimeout(r, 0)),
          frames: () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(r, 20)))),
          move: (x, y) => window.__pw("move", x, y),
          click: (sel) => window.__pw("click", ...center(sel)),
          contextmenu: (sel) => window.__pw("contextmenu", ...center(sel)),
        };
        try { await window.__diff.units[name](ctx); } catch (e) { log.push("THROW " + e.message); }
        return log.join("\n");
      }, name);
      traces.push(trace + (side.errors.length ? "\nerrors: " + side.errors.join("; ") : ""));
      await side.ctx.close();
    }
    totalSteps++;
    const ok = traces[0] === traces[1];
    if (!ok) {
      failedSteps++; failedCases++;
      fs.appendFileSync(path.join(out, "diff.txt"), `== unit ${name} (- react, + runtime)\n${diffLines(traces[0], traces[1])}\n\n=== react ===\n${traces[0]}\n=== runtime ===\n${traces[1]}\n\n`);
    }
    console.log((ok ? "PASS" : "FAIL") + " unit " + name);
  }
}

if (!unitsOnly) {
  const cacheDir = path.join(out, "props");
  fs.mkdirSync(cacheDir, { recursive: true });
  for (const f of files) {
    const text = fs.readFileSync(f, "utf8");
    const header = (k) => text.match(new RegExp("^//\\s*" + k + ":\\s*(.+)$", "m"))?.[1]?.trim();
    const lib = header("lib") ?? "default";
    const width = +(header("width") ?? 768);
    const [fx, fy] = (header("hover") ?? "0.5 0.5").split(/\s+/).map(Number);
    const file = { width, hover: { fx, fy, sel: header("hover-sel") }, click: header("click"), resize: +(header("resize") ?? Math.round(width * 0.6)) };
    const cacheFile = path.join(cacheDir, path.basename(f) + ".json");
    let cap;
    if (fs.existsSync(cacheFile) && fs.statSync(cacheFile).mtimeMs > fs.statSync(f).mtimeMs) cap = JSON.parse(fs.readFileSync(cacheFile, "utf8"));
    else { cap = await captureProps(browser, text, lib); fs.writeFileSync(cacheFile, JSON.stringify(cap)); }

    const sides = [await newSide(browser, reactHtml, width), await newSide(browser, runtimeHtml, width)];
    const problems = [];
    const base = path.basename(f, ".oui");
    // Mount (async, as index.js/upstream do).
    await Promise.all(sides.map((s) => s.page.evaluate((c) => window.__diff.mount(document.getElementById("c"), c && c.n, c ? c.props : {}), cap)));
    await Promise.all(sides.map((s) => settle(s.page, 600)));
    let snaps = [await snapshot(sides[0]), await snapshot(sides[1])];
    totalSteps++;
    if (!compare(`${base} mount`, snaps[0], snaps[1], problems)) failedSteps++;
    for (const [name, run, ms] of stepsFor(file, cap)) {
      const r = [];
      for (const s of sides) r.push(await run(s.page));
      if (r[0] === "skip" && r[1] === "skip") continue;
      await Promise.all(sides.map((s) => settle(s.page, ms)));
      snaps = [await snapshot(sides[0]), await snapshot(sides[1])];
      totalSteps++;
      if (r[0] !== r[1]) { problems.push(`${name}: target only on one side`); failedSteps++; continue; }
      if (!compare(`${base} ${name}`, snaps[0], snaps[1], problems)) failedSteps++;
    }
    if (keep) fs.writeFileSync(path.join(out, base + ".final.txt"), snaps[0].dom + "\n\n" + snaps[1].dom);
    for (const s of sides) await s.ctx.close();
    if (problems.length) failedCases++;
    console.log((problems.length ? "FAIL " : "PASS ") + base + (problems.length ? "  " + problems.join(" | ") : ""));
  }
}

await browser.close();
console.log(`${totalSteps - failedSteps}/${totalSteps} steps identical; ${failedCases} case(s) diverged` + (failedSteps ? `; see ${path.join(out, "diff.txt")}` : ""));
process.exit(failedSteps ? 1 : 0);
