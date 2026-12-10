// Interaction check for the color mode (ADR 0012): the daemon as an upstream app that uses
// useThemeModePreference and <ThemeProvider mode>, compared with that app on the upstream
// React page. Both pages load with the browser's color scheme emulated, then the scheme
// changes while they are open; after each step it compares #root and the portals, the mode
// on <html> (data-openui-theme, color-scheme) and the pixels.
//
// Three daemons: `--mode system` (the preference "system": follows the browser), `--mode dark`
// (the preference saved as "dark": the browser's scheme changes nothing) and `--mode system
// --theme ../testdata/theme/brand.json` (custom tokens and chart palettes for both modes,
// passed to upstream's ThemeProvider as lightTheme and darkTheme).
//
// Usage: node scripts/interact/mode.mjs [--bin ../htmx-oui] [--port 7485] [--only name]
// Uses ports PORT, PORT+1 and PORT+2.
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { PNG } from "pngjs";
import pixelmatch from "pixelmatch";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { normalize, diff } from "./compare.mjs";
import { finish, parseArgs } from "./harness.mjs";
import { networkIdle, offline } from "../offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../../..");
const fixtures = path.join(repo, "testdata/fidelity");
const themeFile = path.join(repo, "testdata/theme/brand.json");

const { bin, port, only } = parseArgs({ port: 7485, only: null });
const maxPixelRatio = 0.001;

const fixture = (p) => fs.readFileSync(path.join(fixtures, p), "utf8");
const tabs = `root = Stack([Tabs([TabItem("a", "Code", [MarkDownRenderer("\`\`\`js\\nconst a = 1;\\n\`\`\`")]), TabItem("b", "Text", [TextContent("**two** and \`code\`"), Card([CardHeader("Card", "under the tab")])])]), BarChart(["Mon", "Tue", "Wed"], [Series("Builds", [3, 7, 5])])])`;

// Steps: ["scheme", "dark"|"light"] changes the emulated color scheme; ["click", selector].
const cases = [
  { name: "markdown", src: fixture("content/markdown.oui") },
  { name: "text-content", src: fixture("content/text-content.oui") },
  { name: "icon-text", src: fixture("content/icon-text.oui") },
  { name: "chat-sources", src: fixture("layout/chat-sources.oui"), lib: "chat" },
  { name: "tabs-chart", src: tabs, steps: [["click", ".openui-tabs-trigger >> nth=1"]] },
];
// Runs: the daemon, the scheme the browser starts in, the steps after load.
const runs = [
  { daemon: "system", start: "light", steps: [["scheme", "dark"], ["steps"], ["scheme", "light"]] },
  { daemon: "system", start: "dark", steps: [["steps"], ["scheme", "light"]] },
  { daemon: "dark", start: "light", steps: [["scheme", "dark"], ["steps"]] },
  { daemon: "theme", start: "light", steps: [["scheme", "dark"], ["steps"], ["scheme", "light"]] },
];

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-mode-"));
const daemons = {
  system: { port, args: ["--mode", "system"] },
  dark: { port: port + 1, args: ["--mode", "dark"] },
  theme: { port: port + 2, args: ["--mode", "system", "--theme", themeFile] },
};
const guards = [];
for (const [name, d] of Object.entries(daemons)) {
  d.dir = path.join(tmp, name);
  fs.mkdirSync(d.dir);
  for (const c of cases) fs.writeFileSync(path.join(d.dir, c.name + ".oui"), (c.lib ? `// lib: ${c.lib}\n` : "") + c.src + "\n");
  await assertPortFree(d.port);
  const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${d.port}`, ...d.args, d.dir], { stdio: ["ignore", "ignore", "inherit"] });
  guards.push(guardServer(server));
  for (let i = 0; i < 100 && !d.info; i++) {
    await new Promise((r) => setTimeout(r, 100));
    try { d.info = JSON.parse(fs.readFileSync(path.join(d.dir, ".htmx-oui/daemon.json"), "utf8")); } catch {}
  }
  if (!d.info) { console.error(`daemon ${name} did not start`); for (const g of guards) g.stop(); process.exit(2); }
}
const themeProps = JSON.parse(fs.readFileSync(themeFile, "utf8"));

const browser = offline(await pw.chromium.launch());
let failed = 0, checked = 0;

// The upstream app: useThemeModePreference (the preference "system" unless saved) feeding
// <ThemeProvider mode>, around the Renderer.
async function loadRef(page, c, daemon) {
  await page.goto("file://" + path.join(here, "../../dist/index.html"));
  await page.evaluate(([src, lib, saved, props]) => new Promise((resolve) => {
    if (saved) localStorage.setItem("openui-theme-mode", JSON.stringify(saved));
    else localStorage.removeItem("openui-theme-mode");
    const { React, createRoot, Renderer, ThemeProvider, useThemeModePreference, libraries } = window.__Ref;
    const App = () => {
      const { mode } = useThemeModePreference();
      return React.createElement(ThemeProvider, { ...props, mode },
        React.createElement(Renderer, { response: src, library: libraries[lib], isStreaming: false, onAction: () => {} }));
    };
    createRoot(document.getElementById("root")).render(React.createElement(App));
    setTimeout(resolve, 300);
  }), [c.src, c.lib || "default", daemon === "dark" ? "dark" : null, daemon === "theme" ? themeProps : {}]);
}

const htmlState = () => {
  const h = document.documentElement;
  return `data-openui-theme=${h.getAttribute("data-openui-theme")} color-scheme=${getComputedStyle(h).colorScheme}`;
};

for (const run of runs) {
  for (const c of cases) {
    if (only && !c.name.includes(only)) continue;
    const d = daemons[run.daemon];
    const label = `${run.daemon} daemon, ${c.name}, browser ${run.start}`;
    const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce", colorScheme: run.start };
    const ref = await (await browser.newContext(ctxOpts)).newPage();
    const ours = await (await browser.newContext(ctxOpts)).newPage();
    const errs = [];
    for (const p of [ref, ours]) p.on("pageerror", (e) => errs.push(e.message));
    await loadRef(ref, c, run.daemon);
    // Chromium sends the color scheme with a page request (Sec-CH-Prefers-Color-Scheme) to an
    // origin that asked for it before (the index or a page). The first load of a fresh profile
    // goes without it and gets a light render first; open the index first, as a person might.
    if (run.daemon !== "dark") await ours.goto(`${d.info.url}/`);
    const resp = await ours.goto(`${d.info.url}/p/${c.name}`);
    const firstRender = (await resp.text()).match(/data-oui-mode="(\w+)"/)?.[1] ?? "pinned";
    const version = () => ours.evaluate(() => Number(document.body.getAttribute("data-oui-version") || "0"));
    const settle = async (before) => {
      await ref.waitForTimeout(500);
      if (before !== undefined) {
        try { await ours.waitForFunction((v) => Number(document.body.getAttribute("data-oui-version") || "0") > v, before, { timeout: 3000 }); } catch {}
      }
      await networkIdle(ours);
      await ours.waitForTimeout(600);
      await ref.evaluate(() => document.fonts.ready);
      await ours.evaluate(() => document.fonts.ready);
    };
    await settle();
    const snap = async (step) => {
      checked++;
      const strip = (s) => s.replace(/ openui-theme-portal-[^ "]+|openui-theme-portal-[^ "]+ ?/g, ""); // README: known deviation
      const [a, b] = [strip(await ref.evaluate(normalize)), strip(await ours.evaluate(normalize))];
      const [ha, hb] = [await ref.evaluate(htmlState), await ours.evaluate(htmlState)];
      const problems = [];
      if (a !== b) problems.push("dom:\n" + diff(a, b));
      if (ha !== hb) problems.push(`<html>: upstream ${ha}, ours ${hb}`);
      const A = PNG.sync.read(await ref.screenshot({ fullPage: true })), B = PNG.sync.read(await ours.screenshot({ fullPage: true }));
      let ratio = 1;
      if (A.width === B.width && A.height === B.height) ratio = pixelmatch(A.data, B.data, null, A.width, A.height, { threshold: 0.1 }) / (A.width * A.height);
      if (ratio > maxPixelRatio) problems.push(`pixels differ: ${(ratio * 100).toFixed(3)}% (${A.width}x${A.height} vs ${B.width}x${B.height})`);
      if (errs.length) problems.push("page errors: " + errs.splice(0).join("; "));
      if (problems.length) {
        failed++;
        console.log(`FAIL ${label}: ${step}\n${problems.join("\n")}\n  repro: node scripts/interact/mode.mjs --only ${c.name}\n`);
      } else console.log(`ok   ${label}: ${step}`);
    };
    await snap("load");
    // With the client hint, the first render of a --mode system page is already in the
    // browser's mode.
    if (run.daemon !== "dark") {
      checked++;
      if (firstRender !== run.start) { failed++; console.log(`FAIL ${label}: the first render was ${firstRender}, the browser ${run.start}`); }
    }
    for (const [kind, arg] of run.steps) {
      if (kind === "scheme") {
        const before = await version();
        for (const p of [ref, ours]) await p.emulateMedia({ colorScheme: arg });
        await settle(run.daemon === "dark" ? undefined : before);
        await snap(`scheme -> ${arg}`);
      } else {
        for (const [action, sel] of c.steps || []) {
          for (const p of [ref, ours]) if (action === "click") await p.locator(sel).first().click();
          await settle();
          await snap(`${action} ${sel}`);
        }
      }
    }
    await ref.context().close();
    await ours.context().close();
  }
}

await browser.close();
for (const g of guards) g.stop();
fs.rmSync(tmp, { recursive: true, force: true });
finish(checked, failed, "checks passed");
