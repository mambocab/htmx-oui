// Runs the chart unit tests (upstream's, ported with the pure modules) under node:test.
// Usage: node scripts/test-charts.mjs   (or npm run test:charts)
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const src = path.join(here, "../../assets/js/charts-src");
const tests = [];
(function walk(d) {
  for (const e of fs.readdirSync(d, { withFileTypes: true })) {
    const p = path.join(d, e.name);
    if (e.isDirectory()) walk(p);
    else if (e.name.endsWith(".test.js")) tests.push(p);
  }
})(src);
const r = spawnSync(process.execPath, ["--import", path.join(here, "charts-test-hooks.mjs"), "--test", ...tests.sort()], { stdio: "inherit" });
process.exit(r.status ?? 1);
