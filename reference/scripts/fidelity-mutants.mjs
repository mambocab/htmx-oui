// Fidelity must fail: runs fidelity.mjs against htmx-oui binaries whose pages were changed on
// purpose, in ways a person can see or nearly see, and fails unless fidelity reports every one
// of them. It shows the fidelity check is not passing vacuously: a check that missed "no
// border radius" or "3% darker" would let those regressions through.
//
// Usage: node scripts/fidelity-mutants.mjs [--bin ../htmx-oui] [--only NAME] [DIR-or-FILE...]
// (default programs: ../testdata/fidelity/core and ../testdata/fidelity/forms). Each mutant is
// a wrapper around --bin that edits the page `render` prints; the mutants run side by side.
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
let bin = path.join(here, "../../htmx-oui"), only = null;
const inputs = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--bin") bin = path.resolve(args[++i]);
  else if (args[i] === "--only") only = args[++i];
  else if (args[i].startsWith("--")) { console.error(`unknown flag ${args[i]}`); process.exit(2); }
  else inputs.push(path.resolve(args[i]));
}
if (!inputs.length) inputs.push(path.join(here, "../../testdata/fidelity/core"), path.join(here, "../../testdata/fidelity/forms"));

// Each mutant: a sed script applied to the page. A style added before </head> or a CSS rule
// renamed so it matches nothing.
const style = (css) => `s|</head>|<style>${css}</style></head>|`;
const mutants = {
  "no-border-radius": style("#root *{border-radius:0 !important}"),
  "darker-3pct": style("#root{filter:brightness(0.97)}"),
  "icons-faded": style("#root svg{opacity:.8}"),
  "cursor-outline": style("#root button{cursor:wait !important} #root *{outline-color:red !important}"),
  "missing-css-rule": "s|\\.openui-button-base-primary{|.openui-button-base-primary-gone{|g",
};
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-mutants-"));
// The programs, copied: fidelity writes its diff files next to them, and these failures are
// wanted.
const programs = path.join(tmp, "programs");
fs.mkdirSync(programs);
for (const d of inputs) {
  const files = fs.statSync(d).isDirectory() ? fs.readdirSync(d).filter((f) => f.endsWith(".oui")).map((f) => path.join(d, f)) : [d];
  for (const f of files) fs.copyFileSync(f, path.join(programs, path.basename(path.dirname(f)) + "-" + path.basename(f)));
}
const runs = Object.entries(mutants).filter(([name]) => !only || name.includes(only)).map(([name, sed]) => {
  const wrapper = path.join(tmp, name);
  fs.writeFileSync(path.join(tmp, name + ".sed"), sed + "\n");
  fs.writeFileSync(wrapper, `#!/bin/sh\nset -e\n"${bin}" "$@" | sed -f "${path.join(tmp, name + ".sed")}"\n`, { mode: 0o755 });
  const dir = fs.mkdtempSync(path.join(tmp, name + "-tmp-"));
  return new Promise((resolve) => {
    const p = spawn(process.execPath, [path.join(here, "fidelity.mjs"), "--bin", wrapper, programs], { env: { ...process.env, TMPDIR: dir }, stdio: ["ignore", "pipe", "ignore"] });
    let out = "";
    p.stdout.on("data", (d) => { out += d; });
    p.on("close", (code) => resolve({ name, code, out }));
  });
});
const results = await Promise.all(runs);
fs.rmSync(tmp, { recursive: true, force: true });
let missed = 0;
for (const r of results) {
  const total = r.out.match(/^(\d+)\/(\d+) passed/m);
  const fails = r.out.split("\n").filter((l) => l.startsWith("FAIL "));
  const kinds = {};
  for (const l of fails) for (const k of ["dom", "styles", "aria", "size", "pixels"]) if (new RegExp(`\\b${k}\\b`).test(l)) kinds[k] = (kinds[k] || 0) + 1;
  const how = Object.entries(kinds).map(([k, n]) => `${k} ${n}`).join(", ");
  if (!total || +total[2] === 0) { missed++; console.log(`FAIL ${r.name}: fidelity compared nothing (exit ${r.code})`); }
  else if (r.code !== 1 || fails.length === 0) { missed++; console.log(`FAIL ${r.name}: fidelity passed (${total[0]}); this change is not detected`); }
  else console.log(`ok   ${r.name}: caught in ${fails.length} of ${total[2]} programs (${how})`);
}
console.log(`${results.length - missed}/${results.length} mutants caught`);
process.exit(missed ? 1 : 0);
