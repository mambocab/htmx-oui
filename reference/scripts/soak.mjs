// Soak: a daemon and a live page under steady use for a few minutes, with limits on what may
// grow. One tab holds a page with tabs, charts, a table, a form and an accordion while the
// program file is rewritten again and again (each write a new program); a second loop loads
// other pages, clicks a button and types into a field; agent commands (status, patch) run
// between. At the end, after a pause, it compares the daemon's open files, threads and memory
// and the tab's DOM nodes, event listeners and JS heap with what they were after a warm-up.
//
// Usage: node scripts/soak.mjs [--bin ../htmx-oui] [--port 7636] [--seconds 180] [--seed N]
// Limits (growth from the warm-up to the end): daemon open files +8, threads +8, resident
// memory +120 MB; the tab's DOM nodes +20%, listeners +20%, JS heap +8 MB. A failure prints
// the numbers and the command to run it again.
import { createRequire } from "node:module";
import { execFileSync, execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./interact/serve-guard.mjs";
import { offline } from "./offline.mjs";
import { makeRandom } from "./lang-diff/cases.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
let bin = path.join(here, "../../htmx-oui"), port = 7636, seconds = 180, seed = Date.now() % 100000;
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--bin") bin = path.resolve(args[++i]);
  else if (args[i] === "--port") port = +args[++i];
  else if (args[i] === "--seconds") seconds = +args[++i];
  else if (args[i] === "--seed") seed = +args[++i];
  else { console.error(`unknown argument ${args[i]}`); process.exit(2); }
}
const rerun = `node scripts/soak.mjs --seed ${seed} --seconds ${seconds}`;
console.log(`seed ${seed}, ${seconds} s`);
if (process.platform !== "linux") { console.log("soak reads the daemon's numbers from /proc: Linux only; skipped"); process.exit(0); }
const rnd = makeRandom(seed);

const prog = (i) => `$t = "a"
$n = ""
root = Stack([Tabs([TabItem("a", "A", [TextContent("# v${i} **md**"), CodeBlock("js", "let x = ${i};")]), TabItem("b", "B", [TextContent("b")])]), Card([BarChart(["a","b","c"], [Series("s", [1, ${i % 7}, 3])]), ${i % 2 ? 'LineChart(["a","b"], [Series("s", [1, 2])]),' : 'PieChart(["a","b"], [1, 2]),'} Table([Col("x", [1, 2, ${i}]), Col("y", ["a", "b", "c"])]), Form("f", Buttons([Button("Go ${i}", Action([@ToAssistant("go")]))]), [FormControl("N", Input("n", "name", "text", null, $n)), FormControl("S", Select("s", [SelectItem("a", "A"), SelectItem("b", "B${i}")]))]), Accordion([AccordionItem("x", "X${i}", [TextContent("in")])])])])
`;
const other = (i) => `$c = 0
root = Stack([CardHeader("Page ${i}"), Button("Count", Action([@Set($c, $c + 1)])), TextContent("count " + $c), Input("q", "type here")])
`;
const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-soak-"));
fs.writeFileSync(path.join(dir, "main.oui"), prog(0));
for (let i = 0; i < 8; i++) fs.writeFileSync(path.join(dir, `other${i}.oui`), other(i));

await assertPortFree(port);
const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, dir], { stdio: ["ignore", "ignore", "pipe"] });
let serverLog = ""; // its log says "updated main" for every write: kept for a failure only
server.stderr.on("data", (d) => { serverLog = (serverLog + d).slice(-4000); });
const guard = guardServer(server);
let info;
for (let i = 0; i < 100 && !info; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { info = JSON.parse(fs.readFileSync(path.join(dir, ".htmx-oui/daemon.json"), "utf8")); } catch {}
}
if (!info) { console.error("daemon did not start"); guard.stop(); process.exit(2); }

const daemon = () => {
  const status = fs.readFileSync(`/proc/${server.pid}/status`, "utf8");
  const num = (k) => +(status.match(new RegExp(`^${k}:\\s+(\\d+)`, "m"))?.[1] ?? 0);
  return { fds: fs.readdirSync(`/proc/${server.pid}/fd`).length, threads: num("Threads"), rssMB: num("VmRSS") / 1024 };
};
const cli = (...a) => execFileSync(bin, [...a, "--dir", dir], { encoding: "utf8", stdio: ["pipe", "pipe", "ignore"], input: a[0] === "patch" ? `$t = "b"\n` : undefined });

const browser = offline(await pw.chromium.launch({ args: ["--js-flags=--expose-gc"] }));
const ctx = await browser.newContext({ viewport: { width: 800, height: 600 }, reducedMotion: "reduce" });
const main = await ctx.newPage();
const errors = [];
main.on("pageerror", (e) => errors.push("main: " + e.message));
await main.goto(`${info.url}/p/main`);
await main.waitForTimeout(1000);
const cdp = await ctx.newCDPSession(main);
await cdp.send("Performance.enable");
const tab = async () => {
  await main.evaluate(() => { gc(); gc(); });
  await main.waitForTimeout(300);
  const { metrics } = await cdp.send("Performance.getMetrics");
  const g = (n) => metrics.find((x) => x.name === n).value;
  return { nodes: g("Nodes"), listeners: g("JSEventListeners"), heapMB: g("JSHeapUsedSize") / 1e6 };
};

let edits = 0, loads = 0, clicks = 0, commands = 0;
const deadline = Date.now() + seconds * 1000;
const warmupEnd = Date.now() + Math.min(30, seconds / 4) * 1000;
let base = null;
// The second loop: other pages, opened, clicked, typed into and closed.
const visitor = (async () => {
  while (Date.now() < deadline) {
    const p = await ctx.newPage();
    p.on("pageerror", (e) => errors.push("other: " + e.message));
    try {
      await p.goto(`${info.url}/p/other${rnd.int(8)}`);
      await p.locator("button", { hasText: "Count" }).click();
      await p.locator("input").first().fill("soak " + rnd.int(1000));
      clicks++; loads++;
      await p.waitForTimeout(100 + rnd.int(200));
    } catch (e) { errors.push("visitor: " + e.message.split("\n")[0]); }
    await p.close();
  }
})();
while (Date.now() < deadline) {
  fs.writeFileSync(path.join(dir, "main.oui"), prog(++edits));
  await main.waitForTimeout(100 + rnd.int(150));
  if (rnd.int(10) === 0) { try { cli(rnd.int(2) ? "status" : "state", "main"); commands++; } catch { /* status exits 1 for a page with problems */ commands++; } }
  if (rnd.int(15) === 0) { await main.locator(".openui-tabs button, [role=tab]").nth(rnd.int(2)).click().catch(() => {}); }
  if (!base && Date.now() > warmupEnd) {
    await main.waitForTimeout(1500);
    base = { ...daemon(), ...(await tab()) };
    console.log(`after the warm-up (${edits} edits): ${JSON.stringify(round(base))}`);
  }
}
await visitor;
await main.waitForTimeout(2000);
const end = { ...daemon(), ...(await tab()) };
const last = await main.evaluate(() => document.querySelector("#root")?.textContent ?? "");
if (!last.includes(`v${edits} md`) && !last.includes(`v${edits}`)) errors.push(`the tab does not show the last program (v${edits}): ${last.slice(0, 80)}`);
console.log(`at the end (${edits} edits, ${loads} page loads, ${clicks} clicks, ${commands} commands): ${JSON.stringify(round(end))}`);
await browser.close();
guard.stop();
fs.rmSync(dir, { recursive: true, force: true });

function round(o) { return Object.fromEntries(Object.entries(o).map(([k, v]) => [k, Math.round(v * 10) / 10])); }
const limits = [
  ["daemon open files", end.fds - base.fds, 8],
  ["daemon threads", end.threads - base.threads, 8],
  ["daemon resident memory (MB)", end.rssMB - base.rssMB, 120],
  ["tab DOM nodes", end.nodes - base.nodes, Math.max(50, base.nodes * 0.2)],
  ["tab event listeners", end.listeners - base.listeners, Math.max(20, base.listeners * 0.2)],
  ["tab JS heap (MB)", end.heapMB - base.heapMB, 8],
];
let bad = 0;
for (const [what, grew, max] of limits) {
  const ok = grew <= max;
  if (!ok) bad++;
  console.log(`${ok ? "ok  " : "FAIL"} ${what}: grew ${Math.round(grew * 10) / 10} (limit ${Math.round(max * 10) / 10})`);
}
if (errors.length) { bad++; console.log("FAIL script errors:\n  " + [...new Set(errors)].slice(0, 10).join("\n  ")); }
if (edits < 50) { bad++; console.log(`FAIL only ${edits} edits ran: nothing was soaked`); }
if (bad) console.log(`the daemon's last log lines:\n${serverLog.split("\n").slice(-15).join("\n")}\nsoak failed; reproduce: ${rerun}`);
else console.log("soak passed");
process.exit(bad ? 1 : 0);
