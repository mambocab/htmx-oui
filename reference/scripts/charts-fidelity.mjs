// Chart fidelity harness: renders each chart program with upstream's React renderer and
// mounts the same chart with assets/js/charts.js (ADR 0004) from the exact props
// upstream's genui component received, then compares normalized DOM (the chart and the
// body-level portals: tooltips) and pixels in three states: after load, while hovering,
// and after a viewport resize.
//
// Usage: node scripts/charts-fidelity.mjs [--only substr] [--keep] [--theme light|dark]
//          [--theme-file FILE] [dir-or-files...]
//   (default dir: ../testdata/fidelity/charts; run `npm run build:charts` first)
// --theme pins the mode as an upstream app does (useThemeModePreference + <ThemeProvider mode>)
// on the upstream page, and as `serve --mode` does on ours (ADR 0012). --theme-file passes a
// theme file's ThemeProvider props (`serve --theme`) to both: upstream's ThemeProvider, and
// ours the token style and the charts' theme data the daemon writes into the page.
// Program headers (all optional):
//   // lib: chat            library (default "default")
//   // width: 360           chart container width; the viewport is width + 32 (body padding)
//   // hover: 0.5 0.4       hover point as fractions of the chart's first <svg> (default 0.5 0.5)
//   // hover-sel: <css>     hover the centre of this element instead (inside the chart)
//   // click: <css>         click this element (inside #root) and compare the result
//   // resize: 520          container width after the resize step (default: 60% of width)
// The pointer leaves the chart (to 1,1) after the hover and before the resize.
// Writes <name>.<state>.diff.txt / .ref.png / .ours.png / .diff.png next to failing cases.
import { createRequire } from "node:module";
import { execSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { PNG } from "pngjs";
import pixelmatch from "pixelmatch";
import { offline } from "./offline.mjs";
import { normalize, diffLines as diffWith } from "./interact/compare.mjs";

// The chart and the portals as interact/compare.mjs normalizes them, without styles (the
// pixels compare those) and with every class.
const normalizeInPage = [normalize, { styles: false, dropClass: null }];
const diffLines = (a, b) => diffWith(a, b, { max: 200, window: 40 });

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../..");

const args = process.argv.slice(2);
let only = null, keep = false, maxPixelRatio = 0.0005, theme = null, themeFile = null;
const inputs = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--only") only = args[++i];
  else if (args[i] === "--keep") keep = true;
  else if (args[i] === "--max-pixel-ratio") maxPixelRatio = +args[++i];
  else if (args[i] === "--theme") {
    theme = args[++i];
    if (theme !== "light" && theme !== "dark") { console.error(`--theme must be light or dark, not ${theme}`); process.exit(2); }
  }
  else if (args[i] === "--theme-file") themeFile = path.resolve(args[++i]);
  else if (args[i].startsWith("--")) { console.error(`unknown flag ${args[i]}`); process.exit(2); }
  else inputs.push(args[i]);
}
// ThemeProvider props from --theme-file, and what our page gets from them: the overrides of
// each mode (darkTheme, else lightTheme; the deprecated theme stands for lightTheme).
const themeProps = themeFile ? JSON.parse(fs.readFileSync(themeFile, "utf8")) : null;
const ourTheme = (() => {
  if (!themeProps) return null;
  const light = themeProps.lightTheme ?? themeProps.theme ?? {};
  const dark = themeProps.darkTheme ?? light;
  const kebab = (k) => "--openui-" + k.replace(/([a-z])([A-Z])/g, "$1-$2").replace(/([A-Z])([A-Z])/g, "$1-$2").replace(/([a-z])(\d)/g, "$1-$2").toLowerCase();
  const decls = (m) => Object.entries(m).filter(([, v]) => typeof v === "string").map(([k, v]) => `${kebab(k)}: ${v}; `).join("");
  const mode = theme ?? "light";
  return { json: JSON.stringify({ light, dark }), css: `body { ${decls(mode === "dark" ? dark : light)}}` };
})();
if (!inputs.length) inputs.push(path.join(repo, "testdata/fidelity/charts"));
const files = inputs.flatMap((p) => fs.statSync(p).isDirectory()
  ? fs.readdirSync(p).filter((f) => f.endsWith(".oui")).sort().map((f) => path.join(p, f)) : [p])
  .filter((f) => !only || path.basename(f).includes(only));

const CHARTS = new Set(["BarChart", "LineChart", "AreaChart", "HorizontalBarChart", "RadarChart", "PieChart",
  "RadialChart", "SingleStackedBarChart", "ScatterChart"]);

// The page our side runs in: upstream's reference page minus React, plus charts.js, with the
// same two wrapper divs the upstream Renderer puts around the root element.
const harness = path.join(os.tmpdir(), "oui-charts-harness.html");
const htmlAttrs = theme ? ` data-openui-theme="${theme}" style="color-scheme: ${theme}"` : "";
const themeHead = ourTheme ? `<style>${ourTheme.css}</style><script type="application/json" id="oui-theme">${ourTheme.json.replace(/</g, "\\u003c")}</script>` : "";
fs.writeFileSync(harness, `<!doctype html>
<html${htmlAttrs}><head><meta charset="utf-8"><link rel="stylesheet" href="file://${repo}/assets/upstream/openui.css"><style>body{margin:0;padding:16px;background:var(--openui-background);font-family:"Inter",sans-serif}</style>${themeHead}</head>
<body><div id="root"></div><script src="file://${repo}/assets/js/charts.js"></script>
<script>
window.mountChart = (name, props) => {
  const root = document.getElementById("root");
  root.innerHTML = '<div aria-busy="false" style="position: relative;"><div style="opacity: 1; transition: opacity 0.2s;"></div></div>';
  if (!name) return; // upstream rendered nothing: Go emits no placeholder
  const el = document.createElement("div");
  el.setAttribute("data-oui-island", "chart");
  el.setAttribute("data-oui-chart", name);
  el.setAttribute("data-oui-props", JSON.stringify(props));
  root.firstChild.firstChild.appendChild(el);
  window.OUICharts.mount(el);
};
</script></body></html>`);

// Normalize the chart subtree and every body-level portal into stable text (the same rules as
// fidelity.mjs: sorted attributes/classes/style declarations, canonical ids, merged text runs).
const settle = async (page, ms = 500) => {
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(ms);
};

async function hoverChart(page, spec) {
  const pt = await page.evaluate((spec) => {
    const chart = document.querySelector("#root > div > div > *");
    if (!chart) return null;
    const target = spec.sel ? chart.querySelector(spec.sel) : chart.querySelector("svg") || chart;
    if (!target) return null;
    const r = target.getBoundingClientRect();
    return { x: r.left + r.width * spec.fx, y: r.top + r.height * spec.fy };
  }, spec);
  if (!pt) return false;
  await page.mouse.move(pt.x - 40, pt.y - 10);
  await page.mouse.move(pt.x, pt.y, { steps: 4 });
  return true;
}

// Each state yields { dom, png } for one side; `drive` runs the steps for that state.
async function runSide(page, load, file) {
  const states = {};
  await load();
  await settle(page);
  states.load = { dom: await page.evaluate(...normalizeInPage), png: await page.screenshot({ fullPage: true }) };
  if (await hoverChart(page, file.hover)) {
    await settle(page, 900);
    states.hover = { dom: await page.evaluate(...normalizeInPage), png: await page.screenshot({ fullPage: true }) };
    await page.mouse.move(1, 1);
    await settle(page, 400);
    states.leave = { dom: await page.evaluate(...normalizeInPage), png: await page.screenshot({ fullPage: true }) };
  }
  if (file.click) {
    const box = await page.evaluate((sel) => {
      const t = document.querySelector("#root " + sel);
      if (!t) return null;
      const r = t.getBoundingClientRect();
      return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
    }, file.click);
    if (box) {
      await page.mouse.click(box.x, box.y);
      // The click can move other content under the still pointer (a legend's show-more button
      // grows the list). Move onto the same point again so hover follows the new layout through
      // a real mouse event; Chrome's own hover update for a still pointer comes at a varying time.
      await page.waitForTimeout(100);
      await page.mouse.move(box.x, box.y);
      await settle(page, 600);
      states.click = { dom: await page.evaluate(...normalizeInPage), png: await page.screenshot({ fullPage: true }) };
    } else states.click = { dom: "<no click target>", png: states.load.png };
  }
  // Resize with the pointer off the chart: a pointer left on it (by the click) ends up over
  // whatever the new layout puts there, and whether Chrome then sends mouseover/mouseleave
  // without a mouse move depends on timing (radial-legend kept or dropped a legend highlight).
  await page.mouse.move(1, 1);
  await settle(page, 400);
  await page.setViewportSize({ width: file.resize + 32, height: 600 });
  await settle(page, 600);
  states.resize = { dom: await page.evaluate(...normalizeInPage), png: await page.screenshot({ fullPage: true }) };
  return states;
}

const browser = offline(await pw.chromium.launch());
let failed = 0, total = 0;
const summary = [];
for (const f of files) {
  const src = fs.readFileSync(f, "utf8");
  const header = (k) => src.match(new RegExp("^//\\s*" + k + ":\\s*(.+)$", "m"))?.[1]?.trim();
  const lib = header("lib") ?? "default";
  const width = +(header("width") ?? 768);
  const [fx, fy] = (header("hover") ?? "0.5 0.5").split(/\s+/).map(Number);
  const file = { hover: { fx, fy, sel: header("hover-sel") }, click: header("click"), resize: +(header("resize") ?? Math.round(width * 0.6)) };
  const base = f.replace(/\.oui$/, "");
  const newPage = async () => {
    const ctx = await browser.newContext({ viewport: { width: width + 32, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce" });
    const page = await ctx.newPage();
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    return { ctx, page, errors };
  };

  // Upstream, capturing the props its genui chart component receives.
  const R = await newPage();
  let captured = null;
  const ref = await runSide(R.page, async () => {
    await R.page.goto("file://" + path.join(here, "../dist/index.html"));
    await R.page.evaluate((names) => {
      window.__cap = [];
      for (const L of Object.values(window.__Ref.libraries)) for (const [n, c] of Object.entries(L.components)) {
        if (!names.includes(c.name ?? n) && !names.includes(n)) continue;
        const orig = c.component;
        c.component = (a) => {
          const out = orig(a);
          // A genui component that returns null renders nothing; Go emits no placeholder then.
          window.__cap.push(out == null ? null : { n: c.name ?? n, props: JSON.parse(JSON.stringify(a.props, (k, v) =>
            v && v.type === "element" ? { type: "element", typeName: v.typeName, props: v.props } : v)) });
          return out;
        };
      }
    }, [...CHARTS]);
    if (theme || themeProps) {
      await R.page.evaluate(([s, l, mode, props]) => new Promise((resolve) => {
        if (mode) {
          document.documentElement.setAttribute("data-openui-theme", mode);
          document.documentElement.style.colorScheme = mode;
        }
        const { React, createRoot, Renderer, ThemeProvider, libraries } = window.__Ref;
        const el = React.createElement(Renderer, { response: s, library: libraries[l], isStreaming: false, onAction: () => {} });
        createRoot(document.getElementById("root")).render(React.createElement(ThemeProvider, { ...(props ?? {}), mode: mode ?? "light" }, el));
        setTimeout(resolve, 300);
      }), [src, lib, theme, themeProps]);
    } else await R.page.evaluate(([s, l]) => window.renderRef(s, l, false), [src, lib]);
    captured = (await R.page.evaluate(() => window.__cap)).at(-1) ?? null;
  }, file);
  await R.ctx.close();

  // Ours.
  const O = await newPage();
  const ours = await runSide(O.page, async () => {
    await O.page.goto("file://" + harness);
    await O.page.evaluate((c) => window.mountChart(c && c.n, c && c.props), captured);
  }, file);
  await O.ctx.close();

  const problems = [];
  for (const state of Object.keys(ref)) {
    total++;
    const a = ref[state], b = ours[state];
    const tag = `${base}.${state}`;
    if (!b) { problems.push(`${state}: missing`); failed++; continue; }
    const A = PNG.sync.read(a.png), B = PNG.sync.read(b.png);
    let pixelRatio = 1, diffPng = null;
    if (A.width === B.width && A.height === B.height) {
      diffPng = new PNG({ width: A.width, height: A.height });
      pixelRatio = pixelmatch(A.data, B.data, diffPng.data, A.width, A.height, { threshold: 0.1 }) / (A.width * A.height);
    }
    const domOk = a.dom === b.dom;
    const pixOk = pixelRatio <= maxPixelRatio;
    for (const ext of [".diff.txt", ".diff.png", ".ref.png", ".ours.png"]) fs.rmSync(tag + ext, { force: true });
    if (domOk && pixOk) continue;
    failed++;
    problems.push(`${state}:${domOk ? "" : " dom"}${pixOk ? "" : ` pixels=${(pixelRatio * 100).toFixed(3)}% (${A.width}x${A.height} vs ${B.width}x${B.height})`}`);
    fs.writeFileSync(tag + ".diff.txt", domOk ? "" : diffLines(a.dom, b.dom) + "\n\n=== upstream ===\n" + a.dom + "\n\n=== ours ===\n" + b.dom);
    fs.writeFileSync(tag + ".ref.png", a.png);
    fs.writeFileSync(tag + ".ours.png", b.png);
    if (diffPng) fs.writeFileSync(tag + ".diff.png", PNG.sync.write(diffPng));
  }
  const errs = [...R.errors.map((e) => "ref: " + e), ...O.errors.map((e) => "ours: " + e)];
  if (errs.length) { problems.push(errs.join("; ")); failed++; }
  const line = (problems.length ? "FAIL " : "PASS ") + path.basename(f) + (problems.length ? "  " + problems.join(" | ") : "");
  console.log(line);
  summary.push(line);
  if (keep) fs.writeFileSync(base + ".props.json", JSON.stringify(captured, null, 1));
}
await browser.close();
console.log(`${total - failed}/${total} states passed`);
process.exit(failed ? 1 : 0);
