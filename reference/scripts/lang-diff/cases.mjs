// Inputs for lang-diff.mjs: the hand-written cases, the repository's .oui programs, and seeded
// generators (mutated programs, random programs, random expressions, merge patches).
import fs from "node:fs";
import path from "node:path";

const here = path.dirname(new URL(import.meta.url).pathname);
export const repoRoot = path.resolve(here, "../../..");

// mulberry32: a small seeded PRNG, so a seed gives the same cases on every machine.
export function makeRandom(seed) {
  let a = seed >>> 0;
  const next = () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const int = (n) => Math.floor(next() * n);
  const pick = (xs) => xs[int(xs.length)];
  return { next, int, pick };
}

function readSeparated(file) {
  const text = fs.readFileSync(path.join(here, file), "utf8").replace(/^\n+|\n+$/g, "");
  return text.split("\n---\n");
}

// Hand-written parser cases. A literal \r\n in the file stands for CRLF.
export function handParseCases() {
  return readSeparated("parse-cases.txt").map((c) => c.replaceAll("\\r\\n", "\r\n"));
}

// Expressions for the evaluator, one per line.
export function expressions() {
  return fs.readFileSync(path.join(here, "expressions.txt"), "utf8").split("\n").filter((l) => l.trim() !== "");
}

// The state the expression programs declare.
export const expressionPrelude =
  '$s = 5\n$obj = {label: "L", n: 1}\n$arr = [1,2]\n$wrapped = {value: 7, label: "seven"}\n$str = "hello"\n';

export function expressionPrograms(exprs) {
  return [
    ...exprs.map((e) => expressionPrelude + `root = Stack([TextContent(${e})])`),
    ...exprs.map((e) => expressionPrelude + `root = Stack([Table([Col("c", ${e})])])`),
  ];
}

export function handMergeCases() {
  return JSON.parse(fs.readFileSync(path.join(here, "merge-cases.json"), "utf8"));
}

function walk(dir, out) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : 1))) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) walk(p, out);
    else if (e.name.endsWith(".oui")) out.push(p);
  }
  return out;
}

// The .oui programs under testdata/fidelity and examples, as [relative path, text].
export function repoPrograms() {
  const files = [...walk(path.join(repoRoot, "testdata/fidelity"), []), ...walk(path.join(repoRoot, "examples"), [])];
  return files.map((f) => [path.relative(repoRoot, f), fs.readFileSync(f, "utf8")]);
}

const mutationChars = [..."()[]{},\"'=\n $@.:?+-!<>|&\\/#`;"];

// One random edit of s, in code points: truncate, delete a character, insert one, or cut a range.
export function mutate(rand, s) {
  const t = Array.from(s);
  const k = rand.next();
  const i = rand.int(t.length + 1);
  if (k < 0.3) return t.slice(0, i).join("");
  if (k < 0.55) return [...t.slice(0, i), ...t.slice(i + 1)].join("");
  if (k < 0.8) return [...t.slice(0, i), rand.pick(mutationChars), ...t.slice(i)].join("");
  const j = rand.int(t.length + 1);
  const [a, b] = [Math.min(i, j), Math.max(i, j)];
  return [...t.slice(0, a), ...t.slice(b)].join("");
}

const components = ["Stack", "Card", "TextContent", "Button", "Buttons", "Callout", "Table", "Col", "Tabs", "TabItem",
  "Form", "FormControl", "Input", "Select", "SelectItem", "BarChart", "Series", "Nope"];
const strings = ['"a"', '"hello world"', "'single'", '"q\\"uote"', '"back\\\\slash"', '"é😀"', '"has // slashes"',
  '"has # hash"', '"a ? b : c"', '"paren ( [ {"', '"line\\nbreak"', '""', '"x = 1"'];

// A random program: one to seven statements with distinct names, references forward and back,
// $state, queries, comments, multi-line arrays and ternaries.
export function generateProgram(rand) {
  const n = 1 + rand.int(7);
  const names = [];
  for (let i = 0; i < n; i++) {
    if (i === 0 && rand.int(5) !== 0) names.push("root");
    else if (rand.int(4) === 0) names.push(`$s${i}`);
    else names.push(`v${i}`);
  }
  const values = names.filter((x) => !x.startsWith("$"));
  const state = names.filter((x) => x.startsWith("$"));
  const expr = (depth) => {
    if (depth <= 0) {
      switch (rand.int(6)) {
        case 0: return String(rand.int(200) - 50);
        case 1: return rand.pick(["1.5", "0.25", "1e3", "-0", "3"]);
        case 2: return rand.pick(["true", "false", "null"]);
        case 3:
          if (values.length && rand.int(2) === 0) return rand.pick(values);
          return state.length ? rand.pick(state) : "missing";
        default: return rand.pick(strings);
      }
    }
    const list = (k) => Array.from({ length: k }, () => expr(depth - 1));
    switch (rand.int(12)) {
      case 0: case 1: case 2:
        return `${rand.pick(components)}(${list(rand.int(4)).join(", ")})`;
      case 3: {
        const items = list(rand.int(4));
        if (items.length && rand.int(3) === 0) return "[\n  " + items.join(",\n  ") + "\n]";
        return "[" + items.join(", ") + (items.length && rand.int(5) === 0 ? "," : "") + "]";
      }
      case 4:
        return "{" + Array.from({ length: rand.int(3) }, () =>
          `${rand.pick(["a", "b", '"c d"', "rows", "value"])}: ${expr(depth - 1)}`).join(", ") + "}";
      case 5:
        return `${expr(depth - 1)} ${rand.pick(["+", "-", "*", "/", "%", "==", "!=", "<", ">=", "&&", "||"])} ${expr(depth - 1)}`;
      case 6:
        if (rand.int(3) === 0) return `${expr(depth - 1)}\n  ? ${expr(depth - 1)}\n  : ${expr(depth - 1)}`;
        return `${expr(depth - 1)} ? ${expr(depth - 1)} : ${expr(depth - 1)}`;
      case 7: return rand.pick(["!", "-"]) + expr(depth - 1);
      case 8: return expr(depth - 1) + rand.pick([".a", ".length", "[0]", "[1]"]);
      case 9: return `${rand.pick(["@Count", "@Sum", "@First", "@Round", "@ToAssistant", "@OpenUrl"])}(${expr(depth - 1)})`;
      case 10: return `@Each(${expr(depth - 1)}, "it", ${expr(depth - 1)})`;
      default: return `(${expr(depth - 1)})`;
    }
  };
  let out = "";
  names.forEach((nm, i) => {
    if (rand.int(8) === 0) out += rand.pick(['// a comment with "quote\n', "# hash comment\n", "\n"]);
    let rhs;
    if (nm.startsWith("$")) rhs = expr(0);
    else if (rand.int(6) === 0) rhs = `Query("tool", {a: ${expr(1)}}, {rows: []})`;
    else rhs = expr(1 + rand.int(3));
    out += nm + rand.pick([" = ", "=", " =  "]) + rhs;
    if (rand.int(8) === 0) out += " // trailing";
    if (i < names.length - 1 || rand.int(2) === 0) out += "\n";
  });
  return out;
}

// A random expression over the expression prelude's state, for the evaluator: arithmetic and
// comparison across types, member access, and the data builtins with plausible arguments.
export function generateExpression(rand, depth = 3) {
  const scalar = () => rand.pick(["0", "1", "-1", "2.5", "10", "1e21", "0.1", "-0", '"10"', '"9"', '"abc"', '""', '"a b"',
    "true", "false", "null", "$s", "$str", "$obj.n", "$obj.label", "$arr[1]", "$wrapped"]);
  const rows = () => rand.pick(['[{a: 1, b: "x"}, {a: 3, b: "y"}, {a: 2, b: "x"}]', '[{a: "10"}, {a: "9"}, {a: null}]',
    '[{a: "b"}, {a: "A"}, {a: "é"}]', "[]", "null", '[{a: 1}, {b: 2}]']);
  const nums = () => rand.pick(["[1, 2, 3]", '[1, "2", null]', "[]", "$arr", "[0.1, 0.2]", '["a", "b"]', "null", "[-1, 5, 2]"]);
  const go = (d) => {
    if (d <= 0) return scalar();
    switch (rand.int(10)) {
      case 0: case 1:
        return `${go(d - 1)} ${rand.pick(["+", "-", "*", "/", "%", "==", "!=", "<", ">", "<=", ">=", "&&", "||"])} ${go(d - 1)}`;
      case 2: return `${go(d - 1)} ? ${go(d - 1)} : ${go(d - 1)}`;
      case 3: return rand.pick(["!", "-"]) + go(d - 1);
      case 4: return `${rand.pick(["@Count", "@Sum", "@Avg", "@Min", "@Max", "@First", "@Last"])}(${nums()})`;
      case 5: return `${rand.pick(["@Round", "@Abs", "@Floor", "@Ceil"])}(${go(d - 1)}${rand.int(3) === 0 ? ", " + rand.pick(["0", "1", "2", "-1"]) : ""})`;
      case 6: return `@Filter(${rows()}, "a", ${rand.pick(['"=="', '"!="', '">"', '"<"', '">="', '"<="', '"contains"'])}, ${scalar()})`;
      case 7: return `@Sort(${rows()}, "a"${rand.int(2) ? ', "desc"' : ""})`;
      case 8: return `@Each(${nums()}, "i", i ${rand.pick(["+", "*", "=="])} ${scalar()})`;
      default: return `(${go(d - 1)})${rand.pick(["", ".length", "[0]", ".a"])}`;
    }
  };
  return go(depth);
}

// A merge patch like an edit reply: one to four statement lines of another program, sometimes a
// deletion of one of the current program's statements, sometimes a cut-off line.
export function generatePatch(rand, cur, other) {
  const lines = (s) => s.split("\n").filter((l) => l.trim() !== "");
  const a = lines(cur);
  const b = lines(other);
  const patch = [];
  if (b.length) {
    const k = 1 + rand.int(Math.min(4, b.length));
    const idx = b.map((_, i) => i);
    for (let i = 0; i < k; i++) {
      const j = i + rand.int(idx.length - i);
      [idx[i], idx[j]] = [idx[j], idx[i]];
      patch.push(b[idx[i]]);
    }
  }
  if (rand.next() < 0.4 && a.length) patch.push(rand.pick(a).split("=")[0].trim() + " = null");
  if (rand.next() < 0.5 && a.length) {
    const l = Array.from(rand.pick(a));
    patch.push(l.slice(0, rand.int(l.length + 1)).join(""));
  }
  return patch.join("\n");
}
