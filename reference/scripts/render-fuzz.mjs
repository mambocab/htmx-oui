// Render differential fuzz: seeded literal mutations of the fidelity programs, each compared with
// upstream by fidelity.mjs (DOM, computed styles, accessibility tree, page size, console errors;
// not pixels). A mutation replaces one to three literals of a program (strings, numbers,
// true/false/null) with another literal: an edge value (null, 0, -1, "", NaN-making strings,
// huge numbers, an empty array, [null, 20] ...) or a literal from another program.
//
// Usage: node scripts/render-fuzz.mjs [--bin ../htmx-oui] [--seed 1] [--count 100] [--only substr]
//          [--out DIR] [--list]
// --only keeps the corpus programs whose path contains substr. --out keeps the generated programs
// (and fidelity's .diff.txt next to each failure) in DIR; by default they go to a temporary
// directory that is removed when every case passes. --list prints the mutations and exits.
// A failure prints the program it came from, the literals changed and how to run it again.
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { makeRandom } from "./lang-diff/cases.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const corpus = path.join(here, "../../testdata/fidelity");
const args = process.argv.slice(2);
let bin = path.join(here, "../../htmx-oui"), seed = 1, count = 100, only = null, out = null, list = false;
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--bin") bin = path.resolve(args[++i]);
  else if (args[i] === "--seed") seed = +args[++i];
  else if (args[i] === "--count") count = +args[++i];
  else if (args[i] === "--only") only = args[++i];
  else if (args[i] === "--out") out = path.resolve(args[++i]);
  else if (args[i] === "--list") list = true;
  else { console.error(`unknown argument ${args[i]}`); process.exit(2); }
}

const programs = [];
for (const d of fs.readdirSync(corpus).sort()) {
  const dir = path.join(corpus, d);
  if (!fs.statSync(dir).isDirectory()) continue;
  for (const f of fs.readdirSync(dir).sort()) {
    if (f.endsWith(".oui") && (!only || path.join(d, f).includes(only))) programs.push(path.join(d, f));
  }
}
if (programs.length === 0) { console.error(`no corpus programs${only ? ` matching ${only}` : ""}`); process.exit(1); }

// The literals of a program, outside comments: [start, end, text].
function literals(src) {
  const out = [];
  let i = 0;
  while (i < src.length) {
    const c = src[i];
    if (c === "/" && src[i + 1] === "/") { while (i < src.length && src[i] !== "\n") i++; continue; }
    if (c === "#") { while (i < src.length && src[i] !== "\n") i++; continue; }
    if (c === '"' || c === "'") {
      let j = i + 1;
      while (j < src.length && src[j] !== c && src[j] !== "\n") j += src[j] === "\\" ? 2 : 1;
      out.push([i, j + 1, src.slice(i, j + 1)]);
      i = j + 1;
      continue;
    }
    if (/[0-9]/.test(c) && !/[\w$.]/.test(src[i - 1] || "")) {
      let j = i;
      while (j < src.length && /[0-9.eE]/.test(src[j])) j++;
      out.push([i, j, src.slice(i, j)]);
      i = j;
      continue;
    }
    if (/[a-z]/.test(c) && !/[\w$.@]/.test(src[i - 1] || "")) {
      let j = i;
      while (j < src.length && /\w/.test(src[j])) j++;
      const w = src.slice(i, j);
      if (w === "true" || w === "false" || w === "null") out.push([i, j, w]);
      i = j;
      continue;
    }
    i++;
  }
  return out;
}

const edge = ["null", "true", "false", "0", "-1", "1", "0.5", "-0", "100", "1e21", "999999", "-1e-7", '""', '" "', '"0"',
  '"abc"', '"-5"', '"1e3"', '"NaN"', '"Infinity"', '"null"', '"true"', '"#fff"', '"2024-02-30"', '"1/2/3"', '"é😀"',
  '"a\\nb"', '"<b>x</b>"', '"**bold**"', "[]", "[null]", "[null, 20]", '["1500", 2500]', "{}", '{a: 1}',
  '"https://example.com/x.png"', '"javascript:alert(1)"', '"row"', '"column"', '"large"', '"bogus"'];
const sources = programs.map((p) => fs.readFileSync(path.join(corpus, p), "utf8"));
const pool = [...new Set(sources.flatMap((s) => literals(s).map((l) => l[2])))].filter((l) => l.length <= 40);

const rand = makeRandom(seed);
const cases = [];
for (let n = 0; n < count; n++) {
  const k = rand.int(programs.length);
  const src = sources[k];
  const lits = literals(src);
  if (lits.length === 0) { n--; continue; }
  const m = 1 + rand.int(3), picks = new Map();
  for (let t = 0; t < m; t++) {
    const at = rand.int(lits.length);
    picks.set(at, rand.int(3) === 0 ? rand.pick(pool) : rand.pick(edge));
  }
  let text = src;
  const changes = [];
  for (const at of [...picks.keys()].sort((a, b) => b - a)) {
    const [s, e, old] = lits[at];
    text = text.slice(0, s) + picks.get(at) + text.slice(e);
    const short = (x) => (x.length > 30 ? x.slice(0, 27) + "..." : x);
    changes.unshift(`${short(old)} -> ${short(picks.get(at))}`);
  }
  cases.push({ name: `fuzz-${seed}-${String(n).padStart(4, "0")}`, from: programs[k], changes, text });
}
if (list) {
  for (const c of cases) console.log(`${c.name} ${c.from}: ${c.changes.join(", ")}`);
  process.exit(0);
}

const dir = out ?? fs.mkdtempSync(path.join(os.tmpdir(), "oui-render-fuzz-"));
fs.mkdirSync(dir, { recursive: true });
for (const c of cases) fs.writeFileSync(path.join(dir, c.name + ".oui"), c.text);
console.log(`render-fuzz: ${cases.length} programs (seed ${seed}) from ${programs.length} corpus programs in ${dir}`);
const r = spawnSync(process.execPath, [path.join(here, "fidelity.mjs"), "--bin", bin, "--max-pixel-ratio", "1", "--min", String(cases.length), dir],
  { encoding: "utf8", maxBuffer: 1 << 28, cwd: path.join(here, "..") });
const lines = (r.stdout || "").split("\n");
const failed = [];
for (const c of cases) {
  const line = lines.find((l) => l.startsWith("FAIL ") && l.includes(c.name + ".oui"));
  if (line) failed.push([c, line.slice(line.indexOf(".oui") + 5)]);
}
for (const [c, why] of failed) {
  console.log(`FAIL ${c.name} (${c.from}: ${c.changes.join(", ")}): ${why}`);
  console.log(`  program and diff: ${path.join(dir, c.name)}.oui, .diff.txt`);
  console.log(`  reproduce: node scripts/fidelity.mjs --bin BIN --max-pixel-ratio 1 ${path.join(dir, c.name)}.oui`);
}
if (r.status !== 0 && failed.length === 0) {
  console.log((r.stdout || "").split("\n").slice(-5).join("\n") + (r.stderr || ""));
  console.log("fidelity.mjs failed without a failing case");
  process.exit(2);
}
console.log(`${cases.length - failed.length}/${cases.length} fuzzed programs match upstream (seed ${seed}; again: --seed ${seed} --count ${count}${only ? " --only " + only : ""})`);
if (failed.length === 0 && !out) fs.rmSync(dir, { recursive: true, force: true });
process.exit(failed.length ? 1 : 0);
