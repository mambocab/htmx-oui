// Streaming cut points: every fidelity program is streamed into the daemon (`htmx-oui stream`)
// and, at a few seeded cut points, with the whole text and once the stream ends, the page is
// compared with upstream's Renderer given the same prefix (isStreaming true; false once the
// stream ends). Compares DOM, portals and focus (interact/compare.mjs, without computed styles).
//
// Usage: node scripts/stream-cuts.mjs [--bin ../htmx-oui] [--port 7610] [--seed N] [--cuts 3]
//          [--jobs 4] [--timeout 2500] [--only substr] [--at N,N,...] [--out DIR] [dir-or-files...]
// Default inputs: every directory under ../testdata/fidelity. --cuts is the number of random cut
// points per program; --at gives the cut points instead. A failure prints the program, the cut
// and the command that reproduces it; --out keeps the two DOM texts of each failure.
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { offline } from "./offline.mjs";
import { normalize, diff } from "./interact/compare.mjs";
import { assertPortFree, guardServer } from "./interact/serve-guard.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const args = process.argv.slice(2);
let bin = path.join(here, "../../htmx-oui"), port = 7610, seed = 1, cuts = 3, jobs = 4, timeout = 2500, only = null, out = null, at = null;
const inputs = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--bin") bin = path.resolve(args[++i]);
  else if (args[i] === "--port") port = +args[++i];
  else if (args[i] === "--seed") seed = +args[++i];
  else if (args[i] === "--cuts") cuts = +args[++i];
  else if (args[i] === "--jobs") jobs = +args[++i];
  else if (args[i] === "--timeout") timeout = +args[++i];
  else if (args[i] === "--only") only = args[++i];
  else if (args[i] === "--out") out = path.resolve(args[++i]);
  else if (args[i] === "--at") at = args[++i].split(",").map(Number).filter((n) => n > 0);
  else if (args[i].startsWith("--")) { console.error(`unknown flag ${args[i]}`); process.exit(2); }
  else inputs.push(args[i]);
}
if (inputs.length === 0) {
  const fx = path.join(here, "../../testdata/fidelity");
  for (const d of fs.readdirSync(fx).sort()) if (fs.statSync(path.join(fx, d)).isDirectory()) inputs.push(path.join(fx, d));
}
const files = inputs.flatMap((p) => fs.statSync(p).isDirectory()
  ? fs.readdirSync(p).filter((f) => f.endsWith(".oui")).sort().map((f) => path.join(p, f)) : [p])
  .filter((f) => !only || f.includes(only));
if (files.length === 0) { console.error(`no programs in ${inputs.join(" ")}${only ? ` matching ${only}` : ""}`); process.exit(1); }

// mulberry32: the same cut points for the same seed and program.
function rng(s) {
  return () => {
    s |= 0; s = (s + 0x6d2b79f5) | 0;
    let t = Math.imul(s ^ (s >>> 15), 1 | s);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
const hash = (s) => { let h = seed | 0; for (const c of s) h = (Math.imul(h, 31) + c.charCodeAt(0)) | 0; return h; };

const progs = files.map((f) => {
  const src = fs.readFileSync(f, "utf8");
  const name = path.basename(path.dirname(f)) + "-" + path.basename(f, ".oui");
  const r = rng(hash(name));
  const seen = new Set();
  for (let i = 0; i < cuts && src.length > 1; i++) seen.add(1 + Math.floor(r() * (src.length - 1)));
  const list = at ? at.filter((n) => n < src.length) : [...seen].sort((a, b) => a - b);
  return { file: f, name, src, lib: src.match(/^\/\/\s*lib:\s*(\w+)/m)?.[1] ?? "default", cuts: list };
});
console.log(`stream-cuts: ${progs.length} programs, ${cuts} cuts each, seed ${seed}`);

await assertPortFree(port);
const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-stream-"));
const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, dir], { stdio: "ignore" });
const guard = guardServer(server);
for (let i = 0; i < 100; i++) {
  try { if ((await fetch(`http://127.0.0.1:${port}/`)).status) break; } catch {}
  await new Promise((r) => setTimeout(r, 50));
}

const browser = offline(await pw.chromium.launch());
const failures = [];
let compared = 0;

async function run(p) {
  const empty = p.lib === "chat" ? "// lib: chat\nroot = Card([])\n" : "root = Stack([])\n";
  fs.writeFileSync(path.join(dir, p.name + ".oui"), empty);
  const ctx = await browser.newContext({ viewport: { width: 800, height: 600 }, reducedMotion: "reduce" });
  try {
    const ref = await ctx.newPage(), ours = await ctx.newPage();
    await ref.goto("file://" + path.join(here, "../dist/index.html"));
    await ref.evaluate((lib) => {
      const { React, createRoot, Renderer, libraries } = window.__Ref;
      const root = createRoot(document.getElementById("root"));
      window.__stream = (s, streaming) => root.render(React.createElement(Renderer,
        { response: s, library: libraries[lib], isStreaming: streaming, onAction: () => {} }));
    }, p.lib);
    await ours.goto(`http://127.0.0.1:${port}/p/${p.name}`);
    await ours.waitForSelector("#root", { state: "attached" });
    const st = spawn(bin, ["stream", p.name, "--dir", dir], { stdio: ["pipe", "ignore", "pipe"] });
    let stderr = "";
    st.stderr.on("data", (d) => { stderr += d; });
    const done = new Promise((r) => st.once("exit", r));
    let sent = 0;
    // The whole text arrives while the stream is still open (as a model's last chunk does),
    // then the stream ends: the last two steps compare the full text streaming and ended.
    const steps = [...p.cuts.map((c) => [c, false]), [p.src.length, false], [p.src.length, true]];
    for (const [cut, last] of steps) {
      st.stdin.write(p.src.slice(sent, cut));
      sent = cut;
      if (last) { st.stdin.end(); await done; }
      await ref.evaluate(([s, streaming]) => window.__stream(s, streaming), [p.src.slice(0, cut), !last]);
      // Both sides settle in their own time; compare until they agree or the time is up.
      const t0 = Date.now();
      let a = "", o = "";
      for (;;) {
        await new Promise((r) => setTimeout(r, 60));
        a = await ref.evaluate(normalize, { styles: false });
        o = await ours.evaluate(normalize, { styles: false });
        if (a !== o && (await ref.evaluate(scrollRace) || await ours.evaluate(scrollRace))) {
          a = withoutScrollState(a); o = withoutScrollState(o);
          if (a === o) raced.add(p.name);
        }
        if (a === o || Date.now() - t0 > timeout) break;
      }
      compared++;
      if (a !== o) {
        const where = last ? "end of stream" : `cut ${cut} of ${p.src.length}`;
        failures.push({ p, where, cut, d: diff(a, o) });
        const upto = p.cuts.filter((c) => c < cut).concat(last || cut === p.src.length ? [] : [cut]);
        console.log(`FAIL ${p.file} at ${where}${stderr ? ` (stream: ${stderr.trim()})` : ""}\n  text: ${JSON.stringify(p.src.slice(Math.max(0, cut - 60), cut))}\n${diff(a, o).split("\n").map((l) => "  " + l).join("\n")}\n  reproduce: node scripts/stream-cuts.mjs --bin BIN --only ${path.relative(process.cwd(), p.file)}${upto.length ? " --at " + upto.join(",") : " --at 0"}`);
        if (out) {
          fs.mkdirSync(out, { recursive: true });
          const tag = `${p.name}@${cut}`;
          fs.writeFileSync(path.join(out, tag + ".oui"), p.src.slice(0, cut));
          fs.writeFileSync(path.join(out, tag + ".ref.txt"), a);
          fs.writeFileSync(path.join(out, tag + ".ours.txt"), o);
        }
        if (!last) { st.stdin.end(); await done; }
        break; // later cuts of this program would repeat the difference
      }
    }
  } finally {
    await ctx.close();
  }
}

// README "Known deviations": an EditableTable that overflows at width 100% but fits at
// max-content ends scrollable or not after a change depending on React's scheduling. When a
// page holds such a table, its scroll controls and table width are left out of the comparison.
function scrollRace() {
  for (const c of document.querySelectorAll(".openui-editable-table-scroll-container")) {
    const t = c.querySelector("table");
    if (!t) continue;
    const was = t.style.width;
    t.style.width = "100%";
    const over = c.scrollWidth > c.clientWidth;
    t.style.width = "max-content";
    const fits = c.scrollWidth <= c.clientWidth;
    t.style.width = was;
    if (over && fits) return true;
  }
  return false;
}
function withoutScrollState(text) {
  const out = [];
  let skip = -1;
  for (const line of text.split("\n")) {
    const indent = line.length - line.trimStart().length;
    if (skip >= 0 && indent > skip) continue;
    skip = -1;
    if (line.includes('class="openui-editable-table-scroll-control')) { skip = indent; continue; }
    out.push(line.replace('class="openui-editable-table-table" style="width: max-content"', 'class="openui-editable-table-table" style="width: 100%"'));
  }
  return out.join("\n");
}
const raced = new Set();

const queue = progs.slice();
await Promise.all(Array.from({ length: Math.max(1, jobs) }, async () => {
  while (queue.length) await run(queue.shift());
}));
await browser.close();
guard.stop();
fs.rmSync(dir, { recursive: true, force: true });
const bad = new Set(failures.map((f) => f.p.name)).size;
console.log(`${progs.length - bad}/${progs.length} programs same at every cut (${compared} comparisons, seed ${seed})` +
  (raced.size ? `; scroll controls left out for ${raced.size} (known deviation): ${[...raced].join(", ")}` : ""));
if (failures.length) {
  process.exit(1);
}
