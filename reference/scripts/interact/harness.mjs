// What the interaction suites share around the comparison (compare.mjs): their arguments, the
// agent API, waiting for our page to settle, and the closing count.
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));

// parseArgs reads the suite's flags: --bin PATH (default: the repo's htmx-oui) and one flag per
// key of defaults, which holds each value when the flag is absent (key includeSkipped is flag
// --include-skipped). A number default takes a whole number, false is a switch with no value,
// anything else (null) takes text; kinds overrides that by key ("number", "text", "switch").
// An unknown argument, a missing value or a number that is not one exits 2, so a mistyped flag
// never runs a different check.
export function parseArgs(defaults = {}, kinds = {}) {
  const out = { bin: path.join(here, "../../../htmx-oui"), ...defaults };
  const flags = {};
  for (const key of Object.keys(out)) {
    const d = out[key];
    flags["--" + key.replace(/[A-Z]/g, (c) => "-" + c.toLowerCase())] = [key, kinds[key] ||
      (key === "bin" ? "path" : typeof d === "number" ? "number" : typeof d === "boolean" ? "switch" : "text")];
  }
  const argv = process.argv.slice(2);
  const fail = (msg) => { console.error(`${msg} (flags: ${Object.keys(flags).join(" ")})`); process.exit(2); };
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    if (!flags[flag]) fail(`unknown argument ${flag}`);
    const [key, kind] = flags[flag];
    if (kind === "switch") { out[key] = true; continue; }
    const v = argv[++i];
    if (v === undefined) fail(`${flag} needs a value`);
    if (kind === "number" && !/^\d+$/.test(v)) fail(`${flag} needs a whole number, not ${v}`);
    out[key] = kind === "number" ? +v : kind === "path" ? path.resolve(v) : v;
  }
  return out;
}

// finish prints "PASSED/CHECKED WORD" and exits: 1 when a check failed or none ran (an --only
// that matches nothing, or nothing to check), else 0.
export function finish(checked, failed, word, note = "") {
  console.log(`${checked - failed}/${checked} ${word}${note}`);
  if (checked === 0) { console.log("nothing was checked: a failure (does --only match a case?)"); process.exit(1); }
  process.exit(failed ? 1 : 0);
}

// tokenApi returns a GET of the daemon's agent API at base with the run token, as JSON.
export const tokenApi = (base, token) => async (p) => (await fetch(base + p, { headers: { "X-Oui-Token": token } })).json();

// settleOurs waits until our page has no request on its way (htmx's, a form's, or one busy()
// reports: latency.mjs) for two polls in a row, then after ms more.
export async function settleOurs(page, { busy = () => false, latency = 0, after = 150 } = {}) {
  for (let i = 0, idle = 0; i < 50 + latency / 10 && idle < 2; i++) {
    await page.waitForTimeout(60);
    const b = busy() || await page.evaluate(() => document.querySelector(".htmx-request") !== null || (window.__fmBusy || 0) > 0);
    idle = b ? 0 : idle + 1;
  }
  await page.waitForTimeout(after);
}
