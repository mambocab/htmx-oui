// Fidelity check for the goja text pipeline: renders every textjs corpus case
//   (a) with the SSR bundle (assets/js/ssr.js, in Node — byte-identical to goja per the Go tests), and
//   (b) client-side in Chromium with upstream's package entry (src/leaves-browser.jsx), effects settled,
// and compares the DOM both produce (style attributes normalized through CSSOM, since React's
// server and client serialize inline styles differently). It also renders genui programs through
// the real upstream Renderer (dist/index.html) to confirm which leaf each genui component uses.
//   npm run check:textjs
import * as esbuild from "esbuild";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { execSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import cases from "./textjs-corpus.mjs";
import { loadBundle } from "./gen-textjs-fixtures.mjs";
import { offline } from "./offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

await esbuild.build({
  entryPoints: [path.join(root, "src/leaves-browser.jsx")], bundle: true, minify: true, format: "iife",
  platform: "browser", outfile: path.join(root, "dist/leaves-browser.js"), logLevel: "warning",
  define: { "process.env.NODE_ENV": '"production"' }, loader: { ".css": "empty" },
});
fs.writeFileSync(path.join(root, "dist/leaves.html"), `<!doctype html><html><head><meta charset="utf-8"></head><body><div id="a"></div><div id="b"></div><script src="leaves-browser.js"></script></body></html>`);

const ssr = loadBundle();
const browser = offline(await pw.chromium.launch());
const page = await browser.newPage();
page.on("pageerror", (e) => console.error("pageerror:", e.message));
await page.goto("file://" + path.join(root, "dist/leaves.html"));

// In-page helpers: settle a client render, normalize a container's DOM.
await page.evaluate(() => {
  window.__normalize = (el, sortAttrs) => {
    for (const n of el.querySelectorAll("[style]")) n.setAttribute("style", n.style.cssText);
    // data-oui-* attributes are htmx-oui client hooks (e.g. data-oui-citation), not upstream DOM.
    for (const n of el.querySelectorAll("*")) for (const a of [...n.attributes]) if (a.name.startsWith("data-oui-")) n.removeAttribute(a.name);
    if (sortAttrs) {
      for (const n of el.querySelectorAll("*")) {
        const attrs = [...n.attributes].map((a) => [a.namespaceURI, a.name, a.value]).sort((x, y) => (x[1] < y[1] ? -1 : 1));
        for (const a of [...n.attributes]) n.removeAttributeNode(a);
        for (const [ns, name, v] of attrs) ns ? n.setAttributeNS(ns, name, v) : n.setAttribute(name, v);
      }
    }
    return el.innerHTML;
  };
  window.__settle = async (el) => {
    let last = null, stable = 0;
    for (let i = 0; i < 100 && stable < 3; i++) {
      await new Promise((r) => setTimeout(r, 50));
      const h = el.innerHTML;
      stable = h === last ? stable + 1 : 0;
      last = h;
    }
  };
});

let failed = 0, attrOrder = 0;
const report = [];
for (const c of cases) {
  const ours = ssr.render(c.leaf, JSON.stringify(c.props), c.env ? JSON.stringify(c.env) : undefined);
  const res = await page.evaluate(async ([c, ours]) => {
    const a = document.getElementById("a"), b = document.getElementById("b");
    a.innerHTML = ""; b.innerHTML = "";
    const host = document.createElement("div");
    a.appendChild(host);
    const root = window.__Leaves.render(host, c.leaf, c.props, c.env);
    await window.__settle(host);
    const upstream = window.__normalize(host);
    const upstreamSorted = window.__normalize(host, true);
    root.unmount();
    b.innerHTML = ours;
    const mine = window.__normalize(b);
    const mineSorted = window.__normalize(b, true);
    return { upstream, mine, upstreamSorted, mineSorted };
  }, [c, ours]);
  if (res.upstream !== res.mine && res.upstreamSorted === res.mineSorted) {
    // React's client sets some attributes in a different order than its server renderer prints
    // them (e.g. <img> src last, <input> type after disabled); the DOM is otherwise identical.
    attrOrder++;
    continue;
  }
  if (res.upstream !== res.mine) {
    failed++;
    let i = 0;
    while (i < res.mine.length && res.mine[i] === res.upstream[i]) i++;
    report.push(`DIFF ${c.id} at ${i}\n  ssr:      ${JSON.stringify(res.mine.slice(Math.max(0, i - 80), i + 160))}\n  upstream: ${JSON.stringify(res.upstream.slice(Math.max(0, i - 80), i + 160))}`);
  }
}
console.log(report.join("\n"));
console.log(`leaves: ${cases.length - failed - attrOrder}/${cases.length} identical to upstream's client DOM, ${attrOrder} identical up to attribute order, ${failed} different`);

// genui components through the real Renderer: the fragment each renders must equal the leaf.
const genui = [
  { lib: "chat", src: `root = Card([t])\nt = TextContent("Hello **md** [1] $$x^2$$\\nnext line")`, sel: ".openui-text-content", leaf: "TextContentWrapper", props: { textMarkdown: "Hello **md** [1] $$x^2$$\nnext line" } },
  { lib: "chat", src: `root = Card([t], [{title: "T", sourceName: "S", url: "https://s.example"}])\nt = TextContent("Cited [1].")`, sel: ".openui-text-content", leaf: "TextContentWrapper", props: { textMarkdown: "Cited [1]." }, env: { sources: [{ title: "T", sourceName: "S", url: "https://s.example" }] } },
  { lib: "chat", src: `root = Card([m])\nm = MarkDownRenderer("# H\\n\\n\`\`\`js\\nlet a = 1;\\n\`\`\`", "card")`, sel: ".openui-markdown-renderer", leaf: "MarkDownRenderer", props: { textMarkdown: "# H\n\n```js\nlet a = 1;\n```", variant: "card" } },
  { lib: "chat", src: `root = Card([c])\nc = CodeBlock("python", "def f():\\n    return 1")`, sel: ".openui-code-block-wrapper", leaf: "CodeBlock", props: { language: "python", codeString: "def f():\n    return 1" } },
  { lib: "chat", src: `root = Card([c])\nc = Callout("info", "Title", "Desc **b** and \`c\`")`, sel: ".openui-markdown-renderer", leaf: "MarkDownRenderer", props: { textMarkdown: "Desc **b** and `c`" } },
  { lib: "chat", src: `root = Card([s])\ns = Steps([i1])\ni1 = StepsItem("One", "Do *this*")`, sel: ".openui-markdown-renderer", leaf: "MarkDownRenderer", props: { textMarkdown: "Do *this*" } },
  { lib: "chat", src: `root = Card([h])\nh = InlineHeader("Head **b**", "Desc \`x\`")`, sel: ".openui-inline-header", leaf: "InlineHeader", props: { heading: "Head **b**", description: "Desc `x`" } },
];
await page.goto("file://" + path.join(root, "dist/index.html"));
let gfail = 0;
for (const g of genui) {
  const html = await page.evaluate(async ([g]) => {
    await window.renderRef(g.src, g.lib, false);
    await new Promise((r) => setTimeout(r, 300));
    const el = document.querySelector(g.sel);
    if (!el) return null;
    const box = document.createElement("div");
    box.appendChild(el.cloneNode(true));
    for (const n of box.querySelectorAll("[style]")) n.setAttribute("style", n.style.cssText);
    return box.innerHTML;
  }, [g]);
  const ours = ssr.render(g.leaf, JSON.stringify(g.props), g.env ? JSON.stringify(g.env) : undefined);
  const mine = await page.evaluate((h) => { const b = document.createElement("div"); b.innerHTML = h; for (const n of b.querySelectorAll("*")) for (const a of [...n.attributes]) if (a.name.startsWith("data-oui-")) n.removeAttribute(a.name); for (const n of b.querySelectorAll("[style]")) n.setAttribute("style", n.style.cssText); return b.innerHTML; }, ours);
  if (html !== mine) { gfail++; console.log(`GENUI DIFF ${g.src.split("\n")[1]}\n  ssr:      ${mine?.slice(0, 400)}\n  upstream: ${html?.slice(0, 400)}`); }
}
console.log(`genui: ${genui.length - gfail}/${genui.length} fragments equal their leaf`);
await browser.close();
process.exit(failed || gfail ? 1 : 0);
