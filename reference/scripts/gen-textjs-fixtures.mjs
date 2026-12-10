// Renders the textjs corpus with the built bundle (assets/js/ssr.js) in Node and writes
// internal/textjs/testdata/fixtures.json; the Go tests require goja to produce identical bytes.
//   npm run gen:textjs-fixtures
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { fileURLToPath } from "node:url";
import cases from "./textjs-corpus.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const bundle = path.join(root, "../assets/js/ssr.js");
const out = path.join(root, "../internal/textjs/testdata/fixtures.json");

/** Loads the bundle in a fresh context with only ECMAScript globals (as in goja). */
export function loadBundle(file = bundle) {
  const ctx = vm.createContext({ console: { log() {}, warn() {}, error() {}, info() {}, debug() {} } });
  vm.runInContext(fs.readFileSync(file, "utf8"), ctx, { filename: "ssr.js" });
  return ctx.__ssr;
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const ssr = loadBundle();
  const fixtures = cases.map((c) => {
    try {
      return { ...c, html: ssr.render(c.leaf, JSON.stringify(c.props), c.env ? JSON.stringify(c.env) : undefined) };
    } catch (e) {
      return { ...c, error: String(e && e.message) };
    }
  });
  fs.mkdirSync(path.dirname(out), { recursive: true });
  fs.writeFileSync(out, JSON.stringify(fixtures, null, 1) + "\n");
  console.log(`wrote ${path.relative(process.cwd(), out)}: ${fixtures.length} cases, ${fixtures.filter((f) => f.error).length} errors`);
}
