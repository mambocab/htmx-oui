// Coverage gate: which parts of upstream's component libraries the fidelity corpus exercises.
// Parses every program under the given directories (default ../testdata/fidelity) with
// upstream's parser and the library specs in assets/upstream/library-*.json, and lists every
// component, prop (and key of an object prop, such as a column's "type") and enum value that no
// program sets. A gap fails the run unless testdata/coverage-gaps.txt lists it; an entry there
// that the corpus now covers fails it too, so the list stays exact. A new upstream version with
// a new component, prop or enum value fails here until a program uses it (or the list says
// why none does).
//
// Usage: node scripts/coverage-gate.mjs [--gaps FILE] [--library-dir DIR] [--list] [DIR...]
//   --gaps         the allowed gaps (default ../testdata/coverage-gaps.txt): one per line,
//                  Component, Component.prop, Component.prop.key or Component.prop=value
//                  (the library is "default" unless the line starts with "chat: "); # comments
//   --library-dir  where library-default.json and library-chat.json are
//                  (default ../assets/upstream)
//   --list         print every gap in the gaps file's format and exit 0
// A program uses the chat library when its first line is "// lib: chat".
import { createRequire } from "node:module";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const core = require("@openuidev/lang-core");
const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../..");

const args = process.argv.slice(2);
let gapsFile = path.join(repo, "testdata/coverage-gaps.txt"), libDir = path.join(repo, "assets/upstream"), list = false;
const dirs = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--gaps") gapsFile = path.resolve(args[++i]);
  else if (args[i] === "--library-dir") libDir = path.resolve(args[++i]);
  else if (args[i] === "--list") list = true;
  else if (args[i].startsWith("--")) { console.error(`unknown flag ${args[i]}`); process.exit(2); }
  else dirs.push(path.resolve(args[i]));
}
if (!dirs.length) dirs.push(path.join(repo, "testdata/fidelity"));

const walkDir = (d) => fs.readdirSync(d, { withFileTypes: true }).flatMap((e) =>
  e.isDirectory() ? walkDir(path.join(d, e.name)) : e.name.endsWith(".oui") ? [path.join(d, e.name)] : []);
const files = dirs.flatMap((d) => fs.statSync(d).isDirectory() ? walkDir(d) : [d]).sort();
if (files.length === 0) { console.log(`no programs in ${dirs.join(" ")}: nothing covered is a failure`); process.exit(1); }

let failed = false;
const gaps = [];
// A chat component whose definition is the default library's is covered by the default
// programs: the same renderer draws it.
const seenBy = {};
for (const libName of ["default", "chat"]) {
  const spec = JSON.parse(fs.readFileSync(path.join(libDir, `library-${libName}.json`), "utf8"));
  const defs = spec.schema.$defs;
  const components = Object.keys(spec.components);
  const resolve = (s) => (s && s.$ref ? defs[s.$ref.replace("#/$defs/", "")] : s);
  const enumOf = (s) => {
    s = resolve(s);
    if (!s) return null;
    if (s.enum) return s.enum;
    for (const k of ["anyOf", "oneOf"]) if (s[k]) { const e = s[k].flatMap((x) => enumOf(x) || []); if (e.length) return e; }
    return null;
  };
  // The object a prop holds (or an array's items): its keys are covered one level deep.
  const objectOf = (s) => {
    s = resolve(s);
    if (!s) return null;
    if (s.type === "array") s = resolve(s.items);
    return s && s.type === "object" && s.properties && !components.some((c) => defs[c] === s) ? s : null;
  };
  // What must be covered: every component, prop, enum value, and key of an object prop.
  const want = [];
  for (const c of components) {
    want.push(c);
    for (const [p, ps] of Object.entries(defs[c]?.properties ?? {})) {
      want.push(`${c}.${p}`);
      for (const v of enumOf(ps) ?? []) want.push(`${c}.${p}=${v}`);
      const o = objectOf(ps);
      if (o) for (const [k, ks] of Object.entries(o.properties)) {
        want.push(`${c}.${p}.${k}`);
        for (const v of enumOf(ks) ?? []) want.push(`${c}.${p}.${k}=${v}`);
      }
    }
  }
  // What the corpus sets.
  const seen = new Set();
  const literal = (v) => (v && typeof v === "object" && v.k === "Str" ? v.v : v && typeof v === "object" && v.k === "Bool" ? v.v : v);
  const noteValue = (key, v) => {
    if (v === null || v === undefined || (typeof v === "object" && v.k === "Null")) return;
    seen.add(key);
    const l = literal(v);
    if (typeof l === "string" || typeof l === "boolean" || typeof l === "number") seen.add(`${key}=${l}`);
  };
  const element = (name, props) => {
    seen.add(name);
    const def = defs[name];
    for (const [p, v] of Object.entries(props ?? {})) {
      noteValue(`${name}.${p}`, v);
      if (def && objectOf(def.properties?.[p])) {
        for (const o of Array.isArray(v) ? v : [v]) {
          if (o && typeof o === "object" && !o.k && o.type !== "element") for (const [k, kv] of Object.entries(o)) noteValue(`${name}.${p}.${k}`, kv);
        }
      }
    }
  };
  const walk = (n) => {
    if (Array.isArray(n)) { n.forEach(walk); return; }
    if (!n || typeof n !== "object") return;
    if (n.type === "element" && n.typeName) element(n.typeName, n.props);
    else if (n.k === "Comp" && defs[n.name]) {
      // A component inside an expression (a ternary, a list): its args are positional.
      const names = Object.keys(defs[n.name].properties ?? {});
      element(n.name, Object.fromEntries((n.args ?? []).map((a, i) => [names[i], a]).filter(([k]) => k)));
    }
    for (const v of Object.values(n)) walk(v);
  };
  let programs = 0;
  for (const f of files) {
    const src = fs.readFileSync(f, "utf8");
    const lib = /^\/\/\s*lib:\s*chat\s*$/m.test(src.split("\n")[0]) ? "chat" : "default";
    if (lib !== libName) continue;
    programs++;
    const r = core.createParser(spec.schema, spec.root).parse(src);
    walk(r.root);
    for (const s of Object.values(r.stateDeclarations ?? {})) walk(s);
    walk(r.queryStatements ?? []);
  }
  seenBy[libName] = { seen, defs };
  if (libName === "chat") {
    const d = seenBy.default;
    for (const c of components) {
      if (d.defs[c] && JSON.stringify(d.defs[c]) === JSON.stringify(defs[c])) {
        for (const w of want) if ((w === c || w.startsWith(c + ".")) && d.seen.has(w)) seen.add(w);
      }
    }
  }
  const prefix = libName === "default" ? "" : "chat: ";
  const missing = want.filter((w) => !seen.has(w));
  console.log(`${libName}: ${programs} programs; ${want.length - missing.length} of ${want.length} components, props and values used`);
  gaps.push(...missing.map((m) => prefix + m));
}

if (list) { for (const g of gaps) console.log(g); process.exit(0); }

const allowed = new Map();
if (fs.existsSync(gapsFile)) {
  fs.readFileSync(gapsFile, "utf8").split("\n").forEach((l, i) => {
    const t = l.replace(/#.*/, "").trim();
    if (t) allowed.set(t, i + 1);
  });
}
const rel = path.relative(process.cwd(), gapsFile);
const newGaps = gaps.filter((g) => !allowed.has(g));
const covered = [...allowed.keys()].filter((g) => !gaps.includes(g));
if (newGaps.length) {
  failed = true;
  console.log(`\n${newGaps.length} not used by any program and not listed in ${rel}:`);
  for (const g of newGaps) console.log("  " + g);
  console.log("add a program under testdata/fidelity that uses each (it must pass fidelity), or list it with the reason none can");
}
if (covered.length) {
  failed = true;
  console.log(`\n${covered.length} listed in ${rel} that programs now use (remove the lines):`);
  for (const g of covered) console.log(`  ${g} (line ${allowed.get(g)})`);
}
console.log(failed ? "coverage gate failed" : `coverage gate passed: ${gaps.length} listed gaps, no others`);
process.exit(failed ? 1 : 0);
