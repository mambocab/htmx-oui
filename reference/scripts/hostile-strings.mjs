// Hostile strings: every string prop of every component, from upstream's own library specs
// (assets/upstream/library-*.json), set to strings that try to escape their context (markup,
// attribute quotes, CSS declarations, url(), javascript: and data: URLs, NUL, bidi controls,
// template syntax). One program per library and string holds every component; fidelity.mjs
// compares each with upstream (DOM, styles, accessibility tree, pixels).
//
// Usage: node scripts/hostile-strings.mjs [--bin ../htmx-oui] [--only NAME] [--lib default|chat]
//          [--out DIR] [--list]
// --out keeps the programs (and fidelity's .diff files for failures) in DIR; without it they go
// to a temporary directory that is removed after a pass. --list prints the strings' names.
// Reproduce a failure with: node scripts/fidelity.mjs --bin BIN DIR/NAME.oui
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const assets = path.join(here, "../../assets/upstream");

// Each string with a plain name (the program's file name).
export const STRINGS = [
  ["html-attr", '"><img src=x onerror=alert(1)>'],
  ["html-script", "'><script>alert(1)</script>"],
  ["js-url", "javascript:alert(1)"],
  ["js-url-case", " JaVaScRiPt:alert(1)"],
  ["data-url", "data:text/html,<script>alert(1)</script>"],
  ["css-decl", "10px; background: red"],
  ["css-rule", "red;} body{display:none} .x{"],
  ["css-url", "url(http://127.0.0.1:9/x)"],
  ["css-open", '10px "; position: fixed'],
  ["css-important", "red !important"],
  ["style-close", "</style><script>alert(1)</script>"],
  ["template", "{{7*7}}"],
  ["entity", "&lt;b&gt;"],
  ["nul", "a\u0000b"],
  ["bidi", "\u202ertl"],
  ["hx-attr", 'x" hx-get="/api/x" hx-trigger="load'],
  ["oui-attr", "x' data-oui-ev='1"],
];

// Numbers that give each component an ordinary layout.
const NUMBERS = { min: 0, max: 100, step: 10, width: 120, value: 40, rows: 3 };

function load(lib) {
  const spec = JSON.parse(fs.readFileSync(path.join(assets, `library-${lib}.json`), "utf8"));
  return { root: spec.root, defs: spec.schema.$defs };
}

const refName = (s) => s.$ref.split("/").pop();

// A program value for schema node s, with h in every string.
function gen(defs, s, h, depth, name) {
  if (!s || Object.keys(s).length === 0) return `[${q(h)}, ${q(h)}]`; // untyped (Col data)
  if (s.$ref) return call(defs, refName(s), h, depth + 1);
  if (s.anyOf) return gen(defs, pick(defs, s.anyOf, depth), h, depth, name);
  if (s.const !== undefined) return JSON.stringify(s.const);
  if (s.enum) return JSON.stringify(s.enum[0]);
  const t = Array.isArray(s.type) ? (s.type.includes("string") ? "string" : s.type[0]) : s.type;
  switch (t) {
    case "string": return q(h);
    case "number": return String(NUMBERS[name] ?? 3);
    case "boolean": return "true";
    case "array": {
      const n = Math.max(1, s.minItems ?? 1);
      const items = [];
      for (let i = 0; i < n; i++) items.push(gen(defs, s.items, h, depth, name));
      return `[${items.join(", ")}]`;
    }
    case "object": {
      const props = Object.entries(s.properties ?? {}).map(([k, v]) => `${k}: ${gen(defs, v, h, depth, k)}`);
      return `{${props.join(", ")}}`;
    }
  }
  return "null";
}

// The first choice of an anyOf; deep down, TextContent where it is allowed, to stay small.
function pick(defs, choices, depth) {
  if (depth > 2) {
    const text = choices.find((c) => c.$ref && refName(c) === "TextContent");
    if (text) return text;
  }
  return choices[0];
}

function call(defs, comp, h, depth) {
  const s = defs[comp];
  if (comp === "ActionExpression") return `@OpenUrl(${q(h)})`;
  const args = Object.entries(s.properties ?? {}).map(([k, v]) => gen(defs, v, h, depth, k));
  return `${comp}(${args.join(", ")})`;
}

const q = (s) => JSON.stringify(s);

// Components a page can hold directly: what a Card holds, and what nothing else refers to.
function topLevel(defs) {
  const cardKids = defs.Card.properties.children.items.anyOf.map(refName);
  const referenced = new Set();
  const walk = (s) => {
    if (!s || typeof s !== "object") return;
    if (s.$ref) referenced.add(refName(s));
    for (const v of Object.values(s)) walk(v);
  };
  for (const [k, s] of Object.entries(defs)) if (k !== "Card") walk(s);
  const out = [...cardKids];
  for (const k of Object.keys(defs)) {
    if (k !== "ActionExpression" && k !== "Card" && !referenced.has(k) && !out.includes(k)) out.push(k);
  }
  return out;
}

export function programs(libs = ["default", "chat"]) {
  const out = [];
  for (const lib of libs) {
    const { root, defs } = load(lib);
    const comps = topLevel(defs);
    for (const [name, h] of STRINGS) {
      const kids = comps.map((c) => call(defs, c, h, 0));
      const head = lib === "default" ? "" : `// lib: ${lib}\n`;
      out.push({ name: `${lib}-${name}`, src: `${head}root = ${root}([\n  ${kids.join(",\n  ")}\n])\n` });
    }
  }
  return out;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2);
  let bin = path.join(here, "../../htmx-oui"), only = null, libs = ["default", "chat"], out = null;
  for (let i = 0; i < args.length; i++) {
    if (args[i] === "--bin") bin = path.resolve(args[++i]);
    else if (args[i] === "--only") only = args[++i];
    else if (args[i] === "--lib") libs = [args[++i]];
    else if (args[i] === "--out") out = path.resolve(args[++i]);
    else if (args[i] === "--list") { for (const [n, s] of STRINGS) console.log(n, JSON.stringify(s)); process.exit(0); }
    else { console.error(`unknown argument ${args[i]}`); process.exit(2); }
  }
  const progs = programs(libs).filter((p) => !only || p.name.includes(only));
  if (progs.length === 0) { console.error(`no program matches --only ${only}`); process.exit(2); }
  const dir = out ?? fs.mkdtempSync(path.join(os.tmpdir(), "oui-hostile-"));
  fs.mkdirSync(dir, { recursive: true });
  for (const p of progs) fs.writeFileSync(path.join(dir, p.name + ".oui"), p.src);
  const r = spawnSync(process.execPath, [path.join(here, "fidelity.mjs"), "--bin", bin, "--min", String(progs.length), dir],
    { stdio: "inherit" });
  if (r.status === 0 && !out) fs.rmSync(dir, { recursive: true, force: true });
  else if (r.status !== 0) console.log(`programs and diffs: ${dir}`);
  process.exit(r.status ?? 1);
}
