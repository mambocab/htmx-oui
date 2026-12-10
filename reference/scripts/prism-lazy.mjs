// Lazy Prism language registration for the goja text pipeline.
//
// react-syntax-highlighter's Prism build imports `refractor/all`, which registers ~300 languages
// at load (most of htmx-oui's JS cold start). build-ssr.mjs swaps `refractor/all` for
// src/prism-lazy.js, which registers a language (plus everything that must accompany it) the
// first time it is used. This file computes, in Node, the table that module needs, and verifies
// that the lazy registry is indistinguishable from the eager one:
//   - for every language name/alias, registering it lazily in a fresh instance yields a grammar
//     graph (regex sources/flags, key order, structure, sharing, functions) identical to
//     refractor/all's, and the same alias groups;
//   - Prism hooks (global, so they affect every language) are identical: every language that adds
//     a hook is preloaded, in refractor/all's order;
//   - registering languages in random orders ends in the same grammars as eager;
//   - highlighting samples in every language (fresh and after random histories) gives the same
//     tree as eager.
// Any difference throws, failing the build.
import * as esbuild from "esbuild";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const refractorDir = path.join(root, "node_modules/refractor");
const hasOwn = (o, k) => Object.prototype.hasOwnProperty.call(o, k);

/** Languages in refractor/all's registration order: [{ name (file stem), displayName }]. */
export function allOrder() {
  const src = fs.readFileSync(path.join(refractorDir, "lib/all.js"), "utf8");
  const files = new Map([...src.matchAll(/^import ([\w$]+) from '\.\.\/lang\/([\w-]+)\.js'$/gm)].map((m) => [m[1], m[2]]));
  const n = src.split("refractor.register(").length - 1;
  const regs = [...src.matchAll(/^refractor\.register\(([\w$]+)\)$/gm)];
  if (regs.length !== n || n < 250) throw new Error(`prism-lazy: parsed ${regs.length} of ${n} registrations in refractor/all`);
  return regs.map((m) => {
    if (!files.has(m[1])) throw new Error("prism-lazy: cannot map " + m[1]);
    return files.get(m[1]);
  });
}

/** Source of a module exporting `syntaxes`: the language functions in refractor/all's order. */
export function syntaxesModule() {
  const order = allOrder();
  return order.map((f, i) => `import s${i} from "refractor/${f}";`).join("\n") +
    `\nexport const syntaxes = [${order.map((_, i) => "s" + i).join(",")}];\n`;
}

/**
 * Source of a module exporting `syntaxes` like syntaxesModule(), but each language's code is kept
 * as a (minified) string and only evaluated when the language is first registered. goja compiles
 * every regex literal of a script up front; for ~300 grammars that is most of the bundle's compile
 * time. Each syntax function has refractor's displayName/aliases; imports of other languages
 * resolve to the same lazy syntax objects.
 */
export async function lazySyntaxesModule() {
  const order = allOrder();
  const index = Object.fromEntries(order.map((f, i) => [f, i]));
  const entries = [];
  for (const f of order) {
    const file = path.join(refractorDir, "lang", f + ".js");
    const mod = await import(file);
    const fn = mod.default;
    let src = fs.readFileSync(file, "utf8");
    let imports = 0;
    src = src.replace(/^import ([\w$]+) from '\.\/([\w-]+)\.js'$/gm, (_, v, dep) => {
      if (!(dep in index)) throw new Error(`prism-lazy: ${f} imports unknown language ${dep}`);
      imports++;
      return `var ${v} = __syntax(${index[dep]});`;
    });
    const exp = /^export default function ([\w$]+)\(Prism\) \{$/m;
    const m = src.match(exp);
    if (!m || /^(import|export) /m.test(src.replace(exp, ""))) throw new Error(`prism-lazy: unexpected module shape in ${f}`);
    src = src.replace(exp, `function ${m[1]}(Prism) {`);
    const wrapped = `var __lang = function (__syntax) {\n${src}\nreturn ${m[1]};\n};`;
    let min = (await esbuild.transform(wrapped, { minify: true, target: "es2017", loader: "js" })).code.trim();
    const pre = /^var __lang=/;
    if (!pre.test(min) || !min.endsWith(";")) throw new Error(`prism-lazy: unexpected minified shape for ${f}: ${min.slice(0, 40)}`);
    min = "(" + min.replace(pre, "").slice(0, -1) + ")";
    entries.push([fn.displayName, fn.aliases ?? [], min]);
  }
  return `const meta = ${JSON.stringify(entries.map(([n, a]) => [n, a]))};
const sources = ${JSON.stringify(entries.map((e) => e[2]))};
const indirectEval = eval;
export const syntaxes = meta.map(([name, aliases], i) => {
  let real;
  function syntax(Prism) {
    if (!real) {
      real = indirectEval(sources[i])((j) => syntaxes[j]);
      sources[i] = null;
    }
    return real(Prism);
  }
  syntax.displayName = name;
  syntax.aliases = aliases;
  return syntax;
});
`;
}

const bundleOpts = {
  bundle: true, write: false, format: "iife", target: "es2017", platform: "neutral",
  mainFields: ["main", "module"], conditions: ["require", "default"], logLevel: "warning",
};

async function bundle(contents, plugins = []) {
  const r = await esbuild.build({ ...bundleOpts, stdin: { contents, resolveDir: root, loader: "js" }, plugins });
  return r.outputFiles[0].text;
}

/**
 * esbuild plugin providing `prism-lazy:syntaxes` (syntaxesSrc, default: eager imports) and
 * `prism-lazy:table` (table given as object).
 */
export function virtualPlugin(table, syntaxesSrc) {
  return {
    name: "prism-lazy-virtual",
    setup(b) {
      b.onResolve({ filter: /^prism-lazy:/ }, (a) => ({ path: a.path, namespace: "prism-lazy" }));
      b.onLoad({ filter: /.*/, namespace: "prism-lazy" }, (a) => a.path === "prism-lazy:syntaxes"
        ? { contents: syntaxesSrc ?? syntaxesModule(), resolveDir: root, loader: "js" }
        : { contents: JSON.stringify(table), loader: "json" });
    },
  };
}

function instance(src) {
  const ctx = vm.createContext({});
  vm.runInContext(src, ctx);
  return ctx.__P;
}

// Grammar serialization.

// Functions (hooks, grammar helpers) are compared by normalized source: the lazy build evaluates
// separately minified language sources, so formatting, local names and the bundler's collision
// suffixes on free variables differ from refractor/all's bundle while the code is the same.
const fnMemo = new Map();
export function normalizeFn(src) {
  if (fnMemo.has(src)) return fnMemo.get(src);
  let out;
  for (const wrap of [(s) => `(${s});`, (s) => `({${s}});`]) {
    try {
      out = esbuild.transformSync(wrap(src), { minify: true, loader: "js" }).code.replace(/([A-Za-z_$][A-Za-z_$]*)[0-9]+\b/g, "$1");
      break;
    } catch {}
  }
  if (out === undefined) throw new Error("prism-lazy: cannot normalize function " + src.slice(0, 80));
  fnMemo.set(src, out);
  return out;
}

/** Exact graph serialization of `value` (ids in DFS order, so sharing and cycles are captured). */
export function serializeGraph(value) {
  const ids = new Map();
  const walk = (v) => {
    if (v === null || (typeof v !== "object" && typeof v !== "function")) return typeof v === "undefined" ? { u: 1 } : v;
    if (ids.has(v)) return { ref: ids.get(v) };
    const id = ids.size;
    ids.set(v, id);
    if (typeof v === "function") return { id, fn: normalizeFn(Function.prototype.toString.call(v)), props: props(v, true) };
    if (Object.prototype.toString.call(v) === "[object RegExp]") return { id, re: v.source, flags: v.flags, lastIndex: v.lastIndex, props: props(v) };
    return { id, arr: Array.isArray(v), props: props(v) };
  };
  const props = (o, isFn) => {
    const out = [];
    for (const k of Reflect.ownKeys(o)) {
      if (isFn && (k === "length" || k === "name" || k === "prototype")) continue;
      if (Object.prototype.toString.call(o) === "[object RegExp]" && k === "lastIndex") continue;
      if (Array.isArray(o) && k === "length") continue;
      // Prism.util.objId tags objects with a non-enumerable, globally counted `__id` when
      // DFS/clone first visit them. Only identity matters (visited maps), not the number.
      if (k === "__id") continue;
      const d = Object.getOwnPropertyDescriptor(o, k);
      const e = [String(k), d.enumerable ? 1 : 0];
      if ("value" in d) e.push(walk(d.value)); else e.push({ get: d.get && walk(d.get), set: d.set && walk(d.set) });
      out.push(e);
    }
    return out;
  };
  return JSON.stringify(walk(value));
}

const hooksOf = (P) => JSON.stringify(Object.entries(P.hooks.all).map(([k, fns]) => [k, fns.map((f) => normalizeFn(String(f)))]));

/** Names (own data properties) of Prism.languages that hold grammars, and alias groups. */
function languageState(langs, names) {
  const byObj = new Map();
  for (const n of names) {
    const v = langs[n];
    if (!byObj.has(v)) byObj.set(v, []);
    byObj.get(v).push(n);
  }
  const groups = {};
  for (const g of byObj.values()) for (const n of g) groups[n] = g.slice().sort().join(",");
  return groups;
}

// Analysis.

/**
 * Registers every language eagerly in refractor/all's order with instrumentation, returning
 * per-syntax: names it created, names it read (present or absent at the time), grammars it
 * modified, and whether it added hooks.
 */
function instrumentedEager(syntaxesSrc, order) {
  const P = instance(syntaxesSrc);
  const R = P.refractor;
  const target = R.languages;
  const base = new Set(Object.keys(target));
  const stack = [];
  const info = order.map(() => ({ created: [], posReads: new Set(), negReads: new Set(), modifies: new Set(), hooks: 0, nested: [] }));
  const idxOf = new Map(P.syntaxes.map((s, i) => [s, i]));
  let inDFS = 0;
  const DFS = target.DFS;
  target.DFS = function (...a) { inDFS++; try { return DFS.apply(this, a); } finally { inDFS--; } };
  const record = (k) => {
    if (typeof k !== "string" || !stack.length || inDFS) return;
    const cur = info[stack[stack.length - 1]];
    (hasOwn(target, k) ? cur.posReads : cur.negReads).add(k);
  };
  const proxy = new Proxy(target, {
    get(t, k, r) { record(k); return Reflect.get(t, k, r); },
    has(t, k) { record(k); return Reflect.has(t, k); },
    getOwnPropertyDescriptor(t, k) { record(k); return Reflect.getOwnPropertyDescriptor(t, k); },
  });
  // refractor.languages is inherited from Prism (`_`); prism-core uses `_.languages` too.
  Object.getPrototypeOf(R).languages = proxy;
  const addHook = R.hooks.add;
  R.hooks.add = function (n, cb) { if (stack.length) info[stack[stack.length - 1]].hooks++; return addHook.call(this, n, cb); };
  const origRegister = R.register;
  R.register = function (s) {
    const i = idxOf.get(s);
    if (i === undefined) throw new Error("prism-lazy: unknown syntax " + s.displayName);
    if (hasOwn(target, s.displayName)) return;
    if (stack.length) info[stack[stack.length - 1]].nested.push(i);
    stack.push(i);
    try { s(R); } finally { stack.pop(); }
  };
  const creator = new Map();
  const memoSer = () => {
    // Approximate per-name fingerprints (hashes) for change detection; exactness is checked by verify().
    const memo = new Map();
    const h = (acc, str) => {
      for (let i = 0; i < str.length; i++) acc = Math.imul(acc ^ str.charCodeAt(i), 16777619) >>> 0;
      return acc;
    };
    const ser = (v) => {
      if (v === null || (typeof v !== "object" && typeof v !== "function")) return h(2166136261, typeof v + ":" + String(v));
      if (typeof v === "function") return h(7, Function.prototype.toString.call(v));
      if (memo.has(v)) return memo.get(v) ?? 99;
      memo.set(v, null);
      let acc;
      if (Object.prototype.toString.call(v) === "[object RegExp]") acc = h(11, v.source + "/" + v.flags);
      else {
        acc = 13;
        for (const k of Reflect.ownKeys(v)) {
          if (k === "__id") continue;
          const d = Object.getOwnPropertyDescriptor(v, k);
          acc = h(acc, String(k));
          acc = Math.imul(acc ^ ("value" in d ? ser(d.value) : 5), 16777619) >>> 0;
        }
      }
      memo.set(v, acc);
      return acc;
    };
    const out = new Map();
    for (const n of Object.keys(target)) if (!base.has(n)) { memo.clear(); out.set(n, ser(target[n])); }
    return out;
  };
  for (let i = 0; i < order.length; i++) {
    const before = memoSer();
    const keysBefore = new Set(Object.keys(target));
    R.register(P.syntaxes[i]);
    if (info[i].nested.length) throw new Error(`prism-lazy: ${order[i]} registered dependencies ${info[i].nested} that refractor/all had not registered before it`);
    for (const k of Object.keys(target)) if (!keysBefore.has(k)) { info[i].created.push(k); creator.set(k, i); }
    const after = memoSer();
    for (const [n, s] of before) if (after.get(n) !== s) info[i].modifies.add(n);
  }
  Object.getPrototypeOf(R).languages = target;
  target.DFS = DFS;
  for (const inf of info) for (const n of inf.posReads) if (base.has(n)) inf.posReads.delete(n);
  return { info, creator, base };
}

/** Computes the lazy registration table. */
export async function analyze() {
  const order = allOrder();
  const syntaxesSrc = await bundle(
    `import {refractor} from "refractor/core"; import {syntaxes} from "prism-lazy:syntaxes"; globalThis.__P = {refractor, syntaxes};`,
    [virtualPlugin({})],
  );
  const { info, creator } = instrumentedEager(syntaxesSrc, order);
  // modifiers[name] = syntaxes that changed grammar `name` after it existed.
  const modifiers = new Map();
  info.forEach((inf, i) => { for (const n of inf.modifies) { if (!modifiers.has(n)) modifiers.set(n, new Set()); modifiers.get(n).add(i); } });
  // before[m] = syntaxes earlier than m that read a grammar m modifies: in refractor/all they saw
  // it unmodified, so they must be registered before m is.
  const readers = new Map();
  info.forEach((inf, i) => { for (const n of inf.posReads) { if (!readers.has(n)) readers.set(n, []); readers.get(n).push(i); } });
  const before = info.map((inf, m) => {
    const out = new Set();
    for (const n of inf.modifies) for (const z of readers.get(n) ?? []) if (z < m) out.add(z);
    return out;
  });
  const closure = (start) => {
    const C = new Set(start);
    const work = [...start];
    while (work.length) {
      const c = work.pop();
      const add = (j) => { if (j !== undefined && j >= 0 && !C.has(j)) { C.add(j); work.push(j); } };
      for (const n of info[c].posReads) add(creator.get(n));
      for (const n of info[c].created) for (const j of modifiers.get(n) ?? []) add(j);
      for (const z of before[c]) add(z);
    }
    return [...C].sort((a, b) => a - b);
  };
  const hookSyntaxes = info.map((inf, i) => (inf.hooks ? i : -1)).filter((i) => i >= 0);
  const preload = closure(hookSyntaxes);
  const pre = new Set(preload);
  const closures = {};
  for (const [name, c] of creator) {
    closures[name] = closure([c]).filter((i) => !pre.has(i));
  }
  // Names a syntax read while absent: hidden while it registers, if a later language already exists.
  const hide = {};
  info.forEach((inf, i) => { const neg = [...inf.negReads].filter((n) => creator.has(n) && creator.get(n) !== i); if (neg.length && !pre.has(i)) hide[i] = neg; });
  return { order, preload, closures, hide, syntaxesSrc, stats: { languages: order.length, hookSyntaxes: hookSyntaxes.map((i) => order[i]) } };
}

// Verification.

/** Code samples used for highlight comparison: generic snippets exercising common token kinds. */
export function samples(name) {
  const generic = [
    `// comment\n/* block */ # hash\nconst x = "str\\"ing" + 'c' + 42 + 3.14e-2 + 0xff;\nfunction f(a, b) { return a < b ? a : b; }\nif (x == null) { print(x) } else while (true) break;\n`,
    `class Foo extends Bar {\n  @decorator\n  public static async method<T>(arg: T): Promise<void> { await this.x?.y ?? z; }\n}\nlet s = \`tmpl \${a + 1} css\`; let t = css\`a { color: red; }\`; let h = html\`<div class="x">\${y}</div>\`;\n`,
    `<!DOCTYPE html>\n<html lang="en"><head><style>a { color: #fff; }</style><script>var a = 1 < 2;</script></head>\n<body class="x" onclick="go()">&amp; &lt; text <?php echo $x; ?> {{ var }} {% if a %}b{% endif %} <%= ruby %></body></html>\n`,
    "# Heading\n\nSome *em* and **strong** `code` [link](http://x.com)\n\n```js\nconst a = `t${1}`;\n```\n\n```python\ndef f(x): return x  # c\n```\n\n```html\n<b>x</b>\n```\n\n- item\n> quote\n",
    `SELECT a, COUNT(*) FROM t WHERE b = 'x' AND c > 10 GROUP BY a; -- c\nkey: value\nlist:\n  - 1\n  - "two"\n[section]\nname = value ; comment\n$ echo "hi" | grep -v x && ls -la ~/dir > out.txt\n`,
    `def main(args):\n    """doc"""\n    for i in range(10):\n        yield i ** 2  # sq\nfn main() -> Result<(), Error> { let mut v: Vec<i32> = vec![1, 2]; println!("{}", v[0]); }\npackage main; import "fmt"; func f() { fmt.Println(1) }\n`,
    `{ "a": [1, 2.5, true, null], "b": { "c": "d" } }\n(define (f x) (* x x)) ; lisp\n@media screen { .a > #b:hover::before { content: "x"; margin: 0 auto !important; } }\n\\begin{document} $x^2$ \\end{document}\n`,
  ];
  return generic;
}

const strip = (tree) => JSON.stringify(tree, (k, v) => (k === "position" ? undefined : v));

/**
 * Verifies a built lazy refractor bundle (`globalThis.__P = {refractor}` with lazy registration)
 * against eager refractor/all. Throws on any difference.
 */
export async function verify(lazySrc, { permutations = 6, log = console.log } = {}) {
  const order = allOrder();
  const eagerSrc = await bundle(`import {refractor} from "refractor/all"; globalThis.__P = {refractor};`);
  const eager = instance(eagerSrc).refractor;
  const names = Object.keys(eager.languages).filter((n) => typeof eager.languages[n] === "object" && eager.languages[n] !== null && !["extend", "insertBefore", "DFS"].includes(n));
  const eagerGraph = new Map(names.map((n) => [n, serializeGraph(eager.languages[n])]));
  const eagerGroups = languageState(eager.languages, names);
  const eagerHooks = hooksOf(eager);
  const failures = [];
  const fail = (m) => { failures.push(m); if (failures.length < 20) log("prism-lazy: MISMATCH " + m); };

  const lazy0 = instance(lazySrc).refractor;
  lazy0.highlight("x", "txt"); // first use runs the preload
  if (hooksOf(lazy0) !== eagerHooks) fail("hooks differ after preload");
  for (const n of names) if (!(n in lazy0.languages) || !lazy0.registered(n)) fail(`${n} not known to the lazy registry`);

  // 1. Each name, fresh: grammar graph, alias group, hooks.
  for (const n of names) {
    const L = instance(lazySrc).refractor;
    const g = L.languages[n];
    if (serializeGraph(g) !== eagerGraph.get(n)) { fail(`grammar of ${n} (fresh)`); continue; }
    const reg = Object.keys(L.languages).filter((k) => names.includes(k));
    const groups = languageState(L.languages, reg);
    for (const k of reg) {
      const e = eagerGroups[k].split(",").filter((x) => reg.includes(x)).join(",");
      if (groups[k] !== e) fail(`alias group of ${k} after registering ${n}: ${groups[k]} vs ${e}`);
      if (serializeGraph(L.languages[k]) !== eagerGraph.get(k)) fail(`grammar of ${k} after registering only ${n}`);
    }
    // Hooks only run inside highlight(), which completes the (deferred) preload first.
    try { L.highlight("x", n); } catch {}
    if (hooksOf(L) !== eagerHooks) fail(`hooks when highlighting ${n}`);
  }

  // 2. Random registration orders end in eager's grammars.
  let seed = 12345;
  const rnd = () => ((seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648);
  const shuffle = (a) => { a = a.slice(); for (let i = a.length - 1; i > 0; i--) { const j = Math.floor(rnd() * (i + 1)); [a[i], a[j]] = [a[j], a[i]]; } return a; };
  for (let p = 0; p < permutations; p++) {
    const L = instance(lazySrc).refractor;
    for (const n of shuffle(names)) {
      void L.languages[n];
    }
    for (const n of names) if (serializeGraph(L.languages[n]) !== eagerGraph.get(n)) fail(`grammar of ${n} after random order #${p}`);
    try { L.highlight("x", "txt"); } catch {}
    if (hooksOf(L) !== eagerHooks) fail(`hooks after random order #${p}`);
  }

  // 3. Highlight output: fresh per language, and in random histories.
  const eagerHl = new Map();
  const hl = (R, n, code) => { try { return strip(R.highlight(code, n)); } catch (e) { return "throws:" + e.message; } };
  for (const n of names) eagerHl.set(n, samples(n).map((s) => hl(eager, n, s)));
  let compared = 0;
  for (const n of names) {
    const L = instance(lazySrc).refractor;
    samples(n).forEach((s, i) => { compared++; if (hl(L, n, s) !== eagerHl.get(n)[i]) fail(`highlight ${n} sample ${i} (fresh)`); });
  }
  for (let p = 0; p < 2; p++) {
    const L = instance(lazySrc).refractor;
    for (const n of shuffle(names)) samples(n).forEach((s, i) => { compared++; if (hl(L, n, s) !== eagerHl.get(n)[i]) fail(`highlight ${n} sample ${i} (history #${p})`); });
  }
  // Unknown languages behave the same.
  for (const n of ["nope", "toString", "constructor", "__proto__", "hasOwnProperty"]) {
    const L = instance(lazySrc).refractor;
    if (hl(L, n, "x") !== hl(eager, n, "x")) fail(`unknown language ${n}`);
  }
  if (failures.length) throw new Error(`prism-lazy: lazy registry differs from refractor/all in ${failures.length} checks (first: ${failures[0]})`);
  log(`prism-lazy: verified ${names.length} names / ${order.length} languages, ${permutations} random orders, ${compared} highlight comparisons`);
}
