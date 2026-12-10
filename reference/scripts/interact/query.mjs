// Interaction check for Query and Mutation: the same program on the upstream React page (its
// toolProvider) and in the daemon (exec tools in <dir>/tools), with the same tools: a list
// that a mutation appends to. Each call is held until the check lets it answer, so the loading
// states are compared while a call is open on both sides however slow the machine is.
// Compares the normalized DOM of #root while the first fetch is loading, once it has loaded,
// while @Run refetches (the spinner and the dimmed view), and after.
//
// Usage: node scripts/interact/query.mjs [--bin ../htmx-oui] [--port 7407]
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { normalize, diff } from "./compare.mjs";
import { finish, parseArgs } from "./harness.mjs";
import { networkIdle, offline, quiet } from "../offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const { bin, port } = parseArgs({ port: 7407 });

const src = `$name = "new"
items = Query("list_items", {}, {rows: []})
add = Mutation("add_item", {name: $name})
root = Stack([Table([Col("Item", items.rows)]), Button("Add", Action([@Run(add), @Run(items)])), Button("Refresh", Action([@Run(items)]))])
`;

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "oui-query-"));
fs.mkdirSync(path.join(tmp, "tools"));
const state = path.join(tmp, "rows.json");
fs.writeFileSync(state, JSON.stringify(["first"]));
// A call takes the next number (calls/N) and answers once release/N exists.
const calls = path.join(tmp, "calls"), release = path.join(tmp, "release");
fs.mkdirSync(calls); fs.mkdirSync(release);
const tool = (body) => `#!/usr/bin/env node
const fs = require("fs"), path = require("path");
let input = "";
process.stdin.on("data", (d) => (input += d));
process.stdin.on("end", () => {
  let n = 0;
  for (;; n++) { try { fs.writeFileSync(path.join(${JSON.stringify(calls)}, String(n)), "", { flag: "wx" }); break; } catch {} }
  const go = () => {
    if (!fs.existsSync(path.join(${JSON.stringify(release)}, String(n)))) return setTimeout(go, 10);
    const args = JSON.parse(input || "{}"), file = ${JSON.stringify(state)};
    const rows = JSON.parse(fs.readFileSync(file, "utf8"));
    ${body}
  };
  go();
});
`;
fs.writeFileSync(path.join(tmp, "tools/list_items"), tool(`process.stdout.write(JSON.stringify({ rows }));`), { mode: 0o755 });
fs.writeFileSync(path.join(tmp, "tools/add_item"), tool(`rows.push(args.name + " " + rows.length);
  fs.writeFileSync(file, JSON.stringify(rows));
  process.stdout.write(JSON.stringify({ ok: true }));`), { mode: 0o755 });
fs.writeFileSync(path.join(tmp, "q.oui"), src);

await assertPortFree(port);
const server = spawn(bin, ["serve", "--allow-exec-tools", "--addr", `127.0.0.1:${port}`, tmp], { stdio: ["ignore", "ignore", "inherit"] });
const guard = guardServer(server);
let info;
for (let i = 0; i < 100 && !info; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { info = JSON.parse(fs.readFileSync(path.join(tmp, ".htmx-oui/daemon.json"), "utf8")); } catch {}
}
if (!info) { console.error("daemon did not start"); guard.stop(); process.exit(2); }

const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce" };
const ref = await (await browser.newContext(ctxOpts)).newPage();
const ours = await (await browser.newContext(ctxOpts)).newPage();
const errs = [];
for (const p of [ref, ours]) p.on("pageerror", (e) => errs.push(e.message));
await ref.goto("file://" + path.join(here, "../../dist/index.html"));

let failed = 0, checked = 0;
const cmpOpts = { styles: false };
const snap = async (label) => {
  checked++;
  const [a, b] = [await ref.evaluate(normalize, cmpOpts), await ours.evaluate(normalize, cmpOpts)];
  const problems = [];
  if (a !== b) problems.push("dom:\n" + diff(a, b));
  if (errs.length) problems.push("page errors: " + errs.splice(0).join("; "));
  if (problems.length) { failed++; console.log(`FAIL ${label}\n${problems.join("\n")}\n`); }
  else console.log(`ok   ${label}`);
};

// The calls each side has made, and letting them answer: upstream's toolProvider keeps its
// calls in window.__calls; the daemon's tools number theirs in calls/ and wait for release/.
const refCalls = () => ref.evaluate(() => window.__calls.length);
const ourCalls = () => fs.readdirSync(calls).length;
const releaseAll = async () => {
  await ref.evaluate(() => window.__calls.forEach((c) => c.answer()));
  for (const n of fs.readdirSync(calls)) fs.writeFileSync(path.join(release, n), "");
};
// Waits for upstream to be still, then for the daemon's page to show the same thing (it hears
// of a call's start and end over its event stream, a little later): 10 s at most, after which
// snap reports what still differs.
const settled = async () => {
  await quiet(ref);
  const want = await ref.evaluate(normalize, cmpOpts), end = Date.now() + 10000;
  while ((await ours.evaluate(normalize, cmpOpts)) !== want && Date.now() < end) await ours.waitForTimeout(50);
  await quiet(ours);
};
// Waits until each side has made n calls (30 s at most) and both pages have drawn that.
const callsMade = async (n, what) => {
  const end = Date.now() + 30000;
  while ((await refCalls()) < n || ourCalls() < n) {
    if (Date.now() > end) throw new Error(`${what}: upstream made ${await refCalls()} tool calls, ours ${ourCalls()}, not ${n}`);
    await new Promise((r) => setTimeout(r, 20));
  }
  await settled();
};
// Lets the open calls answer and waits until both pages have drawn the answers.
const answered = async () => {
  await releaseAll();
  await networkIdle(ours);
  await settled();
};

await Promise.all([
  ref.evaluate((src) => {
    const { React, createRoot, Renderer, libraries } = window.__Ref;
    const rows = ["first"];
    window.__calls = [];
    const held = (v) => new Promise((r) => { window.__calls.push({ answer: () => r(v) }); });
    const toolProvider = {
      list_items: () => held(null).then(() => ({ rows: rows.slice() })),
      add_item: (a) => held(null).then(() => { rows.push(a.name + " " + rows.length); return { ok: true }; }),
    };
    createRoot(document.getElementById("root")).render(React.createElement(Renderer, { response: src,
      library: libraries.default, isStreaming: false, toolProvider, onAction: () => {} }));
  }, src),
  ours.goto(`${info.url}/p/q`),
]);
let made = 1;
await callsMade(made, "first fetch");
await snap("first fetch loading");
await answered();
await snap("loaded");

for (const [label, button, n] of [["refresh", "Refresh", 1], ["add", "Add", 2]]) {
  await Promise.all([ref.click(`text=${button}`), ours.click(`text=${button}`)]);
  await callsMade(++made, label);
  await snap(`${label}: loading`);
  for (let k = 1; k < n; k++) { await releaseAll(); await callsMade(++made, label); }
  await answered();
  await snap(`${label}: done`);
}

await browser.close();
guard.stop();
fs.rmSync(tmp, { recursive: true, force: true });
finish(checked, failed, "checkpoints match");
