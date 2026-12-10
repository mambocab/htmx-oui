// Builds the text pipeline bundle (markdown, code, math, prompt) that htmx-oui runs in goja
// (internal/textjs embeds it from assets/js/ssr.js).
//
//   node scripts/build-ssr.mjs [outfile]      (npm run build:ssr)
//
// Steps:
//   1. Computes the lazy Prism registration table (scripts/prism-lazy.mjs) and verifies that the
//      lazy registry equals refractor/all (grammars, aliases, hooks, highlight output); any
//      difference fails the build. SKIP_PRISM_VERIFY=1 skips the (slow) verification.
//   2. Bundles src/ssr-entry.jsx with `refractor/all` replaced by src/prism-lazy.js, and
//      asserted source patches that make React's static render equal the browser's settled DOM
//      (plus data-oui-* hooks for client behavior, which the checks ignore)
//      (see src/ssr-entry.jsx).
import * as esbuild from "esbuild";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { analyze, lazySyntaxesModule, verify, virtualPlugin } from "./prism-lazy.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outfile = path.resolve(process.argv[2] ?? path.join(root, "../assets/js/ssr.js"));

const common = {
  bundle: true, write: false, format: "iife", target: "es2017", platform: "neutral",
  mainFields: process.env.CJS ? ["main", "module"] : ["module", "main"], conditions: process.env.CJS ? ["require", "default"] : ["import", "module", "default"], logLevel: "warning",
  define: { "process.env.NODE_ENV": '"production"' },
};

let t = Date.now();
const a = await analyze();
const table = { preload: a.preload, closures: a.closures, hide: a.hide };
const lazySyntaxes = await lazySyntaxesModule();
console.log(`prism-lazy: ${a.order.length} languages, ${a.preload.length} preloaded (hook languages and what they need), analysis ${Date.now() - t} ms`);

// With ESM conditions (for tree shaking), CommonJS files that require() @babel/runtime helpers
// would get the ESM helper; give require() calls the CommonJS helper.
const cjsBabelHelpers = { name: "cjs-babel-helpers", setup(b) {
  b.onResolve({ filter: /^@babel\/runtime\/helpers\/[\w$]+$/ }, (a) => a.kind === "require-call"
    ? { path: path.join(root, "node_modules", a.path + ".js") } : undefined);
} };

const lazyPrism = { name: "lazy-prism", setup(b) {
  b.onResolve({ filter: /^refractor\/all$/ }, () => ({ path: path.join(root, "src/prism-lazy.js") }));
} };

// Host shims, defined only where missing (goja; Node's vm contexts) so the bundle behaves the same
// in Node (fixtures) and goja. React's server renderer references TextEncoder and MessageChannel
// at load; renderToStaticMarkup itself is synchronous, so timers are never needed.
const shims = `(function (g) {
  if (typeof g.window === "undefined") g.window = g;
  if (typeof g.self === "undefined") g.self = g;
  if (typeof g.setTimeout === "undefined") { g.setTimeout = function () { return 0; }; g.clearTimeout = function () {}; }
  if (typeof g.queueMicrotask === "undefined") g.queueMicrotask = function (f) { Promise.resolve().then(f); };
  if (typeof g.TextEncoder === "undefined") {
    g.TextEncoder = function () {};
    g.TextEncoder.prototype.encode = function (s) {
      s = unescape(encodeURIComponent(s));
      var a = new Uint8Array(s.length);
      for (var i = 0; i < s.length; i++) a[i] = s.charCodeAt(i);
      return a;
    };
  }
  // Citation's tooltip hook keys itself with crypto.randomUUID() (never rendered); deterministic here.
  if (typeof g.crypto === "undefined") {
    var n = 0;
    g.crypto = { randomUUID: function () { n++; return "00000000-0000-4000-8000-" + ("000000000000" + n.toString(16)).slice(-12); } };
  }
  // RegExp construction cache. Some Prism hooks build the same case-insensitive RegExp on every
  // highlight (e.g. ftl's before-tokenize hook); goja's regexp2 compiles those slowly (~0.3 s).
  // new RegExp(template) shares the compiled pattern of an equal regex and is otherwise a fresh
  // object (lastIndex 0, same source and flags), so results are unchanged. RegExp.prototype,
  // statics and the intrinsic constructor (regex literals, .constructor) stay the originals.
  if (!g.RegExp.__cached) {
    var R = g.RegExp, cache = new Map(), max = 1024;
    var C = function RegExp(pattern, flags) {
      if (typeof pattern === "string" && (typeof flags === "string" || flags === undefined)) {
        var key = (flags || "") + "/" + pattern, t = cache.get(key);
        if (t === undefined) {
          t = new R(pattern, flags);
          if (cache.size >= max) cache.clear();
          cache.set(key, t);
        }
        return new R(t);
      }
      return new.target ? new R(pattern, flags) : R(pattern, flags);
    };
    Object.setPrototypeOf(C, R);
    C.prototype = R.prototype;
    C.__cached = true;
    g.RegExp = C;
  }
  if (typeof g.MessageChannel === "undefined") g.MessageChannel = function () { this.port1 = {}; this.port2 = { postMessage: function () {} }; };
})(globalThis);`;

if (!process.env.SKIP_PRISM_VERIFY) {
  t = Date.now();
  const r = await esbuild.build({ ...common, banner: { js: shims }, stdin: { contents: `import {refractor} from "refractor/all"; globalThis.__P = {refractor};`, resolveDir: root, loader: "js" },
    plugins: [lazyPrism, virtualPlugin(table, lazySyntaxes)] });
  await verify(r.outputFiles[0].text);
  console.log(`prism-lazy: verification ${Date.now() - t} ms`);
}

/** Replaces `from` with `to` exactly once in `src`, failing the build otherwise. */
function patchOnce(src, from, to, what) {
  const n = src.split(from).length - 1;
  if (n !== 1) throw new Error(`build-ssr: patch "${what}" expected 1 match, found ${n}`);
  return src.replace(from, () => to);
}

const components = path.join(root, "node_modules/@openuidev/react-ui/dist/components");
const patches = {
  // TextContentWrapper: rehype-katex as loaded by its mount effect.
  [path.join(components, "TextContentWrapper/TextContentWrapper.js")]: (src) =>
    `import __ssrRehypeKatex from "rehype-katex";\n` + patchOnce(src, "const [rehypeKatex, setRehypeKatex] = useState(null);",
      "const [rehypeKatex, setRehypeKatex] = useState(() => __ssrRehypeKatex);", "TextContentWrapper rehype-katex"),
  // IconWrapper: lucide "globe" (Citation's icon) as loaded by its mount effect.
  [path.join(components, "_shared/icons/IconWrapper.js")]: (src) =>
    `import { Globe as __ssrGlobe } from "lucide-react";\n` + patchOnce(src, "const cachedIcons = new Map();",
      `const cachedIcons = new Map([["globe", __ssrGlobe]]);`, "IconWrapper globe"),
  // Citation popovers are client-side (assets/js/behaviors/content.js): the [n] citation button
  // carries data-oui-citation, the cited sources as JSON ([{index, title, sourceName, url?}],
  // index 1-based into the Card's sources). Harnesses ignore data-oui-* attributes.
  [path.join(components, "Citation/TextContentCitation.js")]: (src) =>
    patchOnce(src, "return _jsx(Citation, { sources: relevantSources });",
      "return _jsx(Citation, { sources: relevantSources, __ouiIndices: indices.filter((idx) => relevantSources.includes(sources[idx - 1])) });",
      "TextContentCitation indices"),
  [path.join(components, "Citation/Citation.js")]: (src) =>
    patchOnce(src, `"aria-label": "Citations", `,
      `"aria-label": "Citations", "data-oui-citation": JSON.stringify(sources.map((s, k) => ({ index: props.__ouiIndices ? props.__ouiIndices[k] : undefined, title: s.title, sourceName: s.sourceName, url: s.url }))), `,
      "Citation data-oui-citation"),
};
const upstreamPatches = { name: "upstream-settled-state", setup(b) {
  const seen = new Set();
  b.onLoad({ filter: /react-ui\/dist\/components\/.*\.js$/ }, (args) => {
    const patch = patches[path.resolve(args.path)];
    if (!patch) return undefined;
    seen.add(path.resolve(args.path));
    return { contents: patch(fs.readFileSync(args.path, "utf8")), loader: "js", resolveDir: path.dirname(args.path) };
  });
  b.onEnd(() => {
    for (const f of Object.keys(patches)) if (!seen.has(f)) throw new Error("build-ssr: patched module not bundled: " + f);
  });
} };

// Icons load through dynamic import() maps; only "globe" is reachable from the leaves and it is
// seeded above, so keep the ~1500 lazily imported icon modules out of the bundle.
const stubIcons = { name: "stub-dynamic-icons", setup(b) {
  b.onResolve({ filter: /(lucideDynamicImports|dynamicIconImports)\.mjs$/ }, () => ({ path: "icons", namespace: "stub" }));
  b.onLoad({ filter: /.*/, namespace: "stub" }, () => ({ contents: "export default {};", loader: "js" }));
} };

t = Date.now();
const r = await esbuild.build({
  banner: { js: shims },
  ...common,
  entryPoints: [path.join(root, "src/ssr-entry.jsx")],
  minify: !process.env.DEBUG,
  loader: { ".css": "empty" },
  plugins: [cjsBabelHelpers, lazyPrism, virtualPlugin(table, lazySyntaxes), upstreamPatches, stubIcons],
  metafile: !!process.env.META,
});
fs.mkdirSync(path.dirname(outfile), { recursive: true });
fs.writeFileSync(outfile, r.outputFiles[0].contents);
if (process.env.META) fs.writeFileSync(outfile + ".meta.json", JSON.stringify(r.metafile));
console.log(`wrote ${path.relative(process.cwd(), outfile)} (${(r.outputFiles[0].contents.length / 1024).toFixed(0)} KiB) in ${Date.now() - t} ms`);
