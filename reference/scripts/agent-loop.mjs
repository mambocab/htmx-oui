// The agent loop of skills/htmx-oui/SKILL.md, followed literally against the real CLI, with
// Chromium as the person:
//   - `open` before any daemon fails with "no daemon serves DIR"; `serve DIR &` and `open` at
//     once prints the URL
//   - a file written and `status` run at once reports that file (its sourceHash), ok for a
//     good program and ok:false with exit 1 for a broken one; the same for `patch`, and `open`
//     right after a new page is written. Repeated with three ways of writing a file (truncate
//     and write, temp file and rename, delete and write), to catch races
//   - the person fills a form field and clicks; `wait` prints the event with that formState
//     and the sourceHash of the file; a patch acknowledges it on the open page
//   - `wait --timeout 1s` exits 3
//   - a click, then a daemon restart: the open tab reloads itself, and `wait` still prints the
//     click, once
//   - text typed into a field that starts with "j:" (as behavior and widget JSON values do) reaches `wait`
//     as typed
//
// Usage: node scripts/agent-loop.mjs [--bin ../htmx-oui] [--port 7420] [--seed N] [--rounds N]
// Exits 1 when a check fails, 2 on bad arguments or a port in use.
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree } from "./interact/serve-guard.mjs";
import { offline } from "./offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const args = process.argv.slice(2);
let bin = path.join(here, "../../htmx-oui"), port = 7420, seed = 1, rounds = 5;
for (let i = 0; i < args.length; i++) {
  const next = () => {
    if (i + 1 >= args.length) { console.error(`${args[i]} needs a value`); process.exit(2); }
    return args[++i];
  };
  if (args[i] === "--bin") bin = path.resolve(next());
  else if (args[i] === "--port") port = +next();
  else if (args[i] === "--seed") seed = +next();
  else if (args[i] === "--rounds") rounds = +next();
  else { console.error(`unknown argument ${args[i]}\nusage: node scripts/agent-loop.mjs [--bin PATH] [--port N] [--seed N] [--rounds N]`); process.exit(2); }
}
const repro = `node scripts/agent-loop.mjs --seed ${seed} --rounds ${rounds}`;
console.log(`seed ${seed}, ${rounds} rounds`);

// mulberry32: the seed picks the order of the write styles and the typed names.
let st = seed >>> 0;
const rand = () => {
  st = (st + 0x6d2b79f5) >>> 0;
  let t = st;
  t = Math.imul(t ^ (t >>> 15), t | 1);
  t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};

const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-agent-loop-"));
const file = (name) => path.join(dir, name + ".oui");
const hash = (s) => crypto.createHash("sha256").update(s).digest("hex").slice(0, 12);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const failures = [];
const fail = (msg) => { failures.push(msg); console.log("FAIL " + msg); };

const writers = {
  "truncate-and-write": (name, src) => fs.writeFileSync(file(name), src),
  "temp-and-rename": (name, src) => {
    const tmp = path.join(dir, `.${name}.agent-tmp`);
    fs.writeFileSync(tmp, src);
    fs.renameSync(tmp, file(name));
  },
  "delete-and-write": (name, src) => {
    fs.rmSync(file(name), { force: true });
    fs.writeFileSync(file(name), src);
  },
};

/** Runs the CLI; resolves {code, out, err}. */
function cli(cmdArgs, stdin) {
  return new Promise((resolve) => {
    const p = spawn(bin, cmdArgs, { stdio: [stdin === undefined ? "ignore" : "pipe", "pipe", "pipe"] });
    let out = "", err = "";
    p.stdout.on("data", (d) => (out += d));
    p.stderr.on("data", (d) => (err += d));
    p.on("close", (code) => resolve({ code, out, err }));
    if (stdin !== undefined) {
      p.stdin.on("error", () => {}); // a command that exits before reading its input
      p.stdin.end(stdin);
    }
  });
}
const page = (name, cmd, ...rest) => cli([cmd, name, "--dir", dir, ...rest]);
const json = (s) => { try { return JSON.parse(s); } catch { return null; } };

let daemon = null;
function serve() {
  daemon = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, dir], { stdio: ["ignore", "ignore", "pipe"] });
  let log = "";
  daemon.stderr.on("data", (d) => (log += d));
  const d = daemon;
  d.on("exit", (code, sig) => { if (!d.stopping) fail(`htmx-oui serve exited by itself (${sig || "code " + code}): ${log.trim()}`); });
}
async function stopDaemon() {
  const info = json(fs.readFileSync(path.join(dir, ".htmx-oui/daemon.json"), "utf8"));
  daemon.stopping = true;
  // As the skill says: kill the pid in daemon.json.
  process.kill(info.pid);
  await new Promise((r) => daemon.exitCode !== null || daemon.signalCode !== null ? r() : daemon.once("exit", r));
}

const form = (title) => `root = Stack([title, form])
title = CardHeader(${JSON.stringify(title)})
form = Form("ship", Buttons([send]), [FormControl("Version", Input("version", "Which version?"))])
send = Button("Send", @ToAssistant("sent"))
`;
const broken = (n) => `root = Stack([title, Nope("broken ${n}")])\ntitle = CardHeader("broken ${n}")\n`;

async function expectStatus(name, src, wantOK, what) {
  const r = await page(name, "status");
  const st = json(r.out);
  if (!st) return fail(`${what}: status printed no JSON (exit ${r.code}): ${r.err.trim()}`);
  if (st.sourceHash !== hash(src)) fail(`${what}: status reports sourceHash ${st.sourceHash}, the file written just before is ${hash(src)}`);
  if (st.ok !== wantOK || r.code !== (wantOK ? 0 : 1)) fail(`${what}: status ok=${st.ok} exit ${r.code}, want ok=${wantOK} exit ${wantOK ? 0 : 1}: ${r.out.slice(0, 300)}`);
}

let browser;
try {
  await assertPortFree(port);
  // Start, step 3: open before a daemon runs fails and names the fix.
  writers["truncate-and-write"]("ask", form("Question 0"));
  let r = await page("ask", "open");
  if (r.code !== 1 || !r.err.includes("no daemon serves")) fail(`open with no daemon: exit ${r.code}, ${r.err.trim()}`);
  serve();
  r = await page("ask", "open");
  const url = `http://127.0.0.1:${port}/p/ask`;
  if (r.code !== 0 || r.out.trim() !== url) fail(`open right after serve: exit ${r.code}, printed ${JSON.stringify(r.out.trim())} ${r.err.trim()}, want ${url}`);

  // Change a page, then status at once.
  const styles = Object.keys(writers);
  for (let round = 0; round < rounds; round++) {
    const order = [...styles].sort(() => rand() - 0.5);
    for (const style of order) {
      const what = `round ${round}, ${style}`;
      const good = form(`Question ${round} ${style}`);
      writers[style]("ask", good);
      await expectStatus("ask", good, true, `${what}, good program`);
      const bad = broken(`${round} ${style}`);
      writers[style]("ask", bad);
      await expectStatus("ask", bad, false, `${what}, broken program`);
      writers[style]("ask", good);
      await expectStatus("ask", good, true, `${what}, fixed again`);
      const fresh = `new-${round}-${style}`;
      writers[style](fresh, form(fresh));
      r = await page(fresh, "open");
      if (r.code !== 0 || !r.out.includes(`/p/${fresh}`)) fail(`${what}: open right after writing a new page: exit ${r.code} ${r.err.trim()}`);
      // patch, then status at once.
      r = await cli(["patch", "ask", "--dir", dir], `title = CardHeader("patched ${round} ${style}")\n`);
      if (r.code !== 0) fail(`${what}: patch exit ${r.code}: ${r.err.trim()} ${r.out.slice(0, 200)}`);
      await expectStatus("ask", fs.readFileSync(file("ask"), "utf8"), true, `${what}, after patch`);
    }
  }

  // Hear back: the person fills the form and clicks Send.
  const question = form("Which version ships?");
  writers["truncate-and-write"]("ask", question);
  await expectStatus("ask", question, true, "the question");
  browser = offline(await pw.chromium.launch());
  const tab = await browser.newPage();
  const errors = [];
  tab.on("pageerror", (e) => errors.push(e.message));
  await tab.goto(url);
  await tab.getByText("Which version ships?").waitFor({ timeout: 5000 });
  const typed = "v" + Math.floor(rand() * 1e6);
  await tab.fill('input[name="version"]', typed);
  await tab.getByRole("button", { name: "Send" }).click();
  r = await page("ask", "wait", "--timeout", "10s");
  const ev = json(r.out);
  if (r.code !== 0 || !ev) fail(`wait after the click: exit ${r.code} ${r.err.trim()}`);
  else {
    const value = ev.event?.formState?.ship?.version?.value;
    if (value !== typed) fail(`wait: formState.ship.version.value is ${JSON.stringify(value)}, the person typed ${JSON.stringify(typed)}: ${r.out}`);
    if (ev.event?.humanFriendlyMessage !== "sent") fail(`wait: humanFriendlyMessage ${JSON.stringify(ev.event?.humanFriendlyMessage)}, want "sent"`);
    if (ev.sourceHash !== hash(question)) fail(`wait: the event's sourceHash ${ev.sourceHash} is not the file's ${hash(question)}`);
  }
  // Acknowledge on the page.
  r = await cli(["patch", "ask", "--dir", dir], `title = CardHeader("Got it: ${typed}")\n`);
  if (r.code !== 0) fail(`acknowledging patch: exit ${r.code} ${r.err.trim()}`);
  try { await tab.getByText(`Got it: ${typed}`).waitFor({ timeout: 5000 }); } catch { fail("the open page did not show the acknowledgement within 5 s"); }
  // Nothing more happened: wait times out with exit 3.
  r = await page("ask", "wait", "--timeout", "1s");
  if (r.code !== 3) fail(`wait with nothing to report: exit ${r.code}, want 3: ${r.out}${r.err}`);

  // A click, then a daemon restart before the agent waits.
  const session = () => tab.evaluate(() => JSON.parse(document.body.getAttribute("hx-headers"))["X-Oui-Session"]);
  const s1 = await session();
  await tab.getByRole("button", { name: "Send" }).click();
  // The click is logged once its request returns.
  await sleep(500);
  await stopDaemon();
  serve();
  let reloaded = false;
  for (let i = 0; i < 150 && !reloaded; i++) {
    await sleep(100);
    try { reloaded = (await session()) !== s1; } catch {}
  }
  if (!reloaded) fail("the open tab did not reload itself within 15 s of the daemon restart");
  try { await tab.getByText(`Got it: ${typed}`).waitFor({ timeout: 5000 }); } catch { fail("after the restart the tab does not show the page"); }
  r = await page("ask", "wait", "--timeout", "5s");
  const ev2 = json(r.out);
  if (r.code !== 0 || !ev2) fail(`wait after the restart lost the click made before it: exit ${r.code} ${r.err.trim()}`);
  else if (ev2.seq !== ev.seq + 1) fail(`wait after the restart printed seq ${ev2.seq}, want ${ev.seq + 1}`);
  r = await page("ask", "wait", "--timeout", "1s");
  if (r.code !== 3) fail(`a second wait after the restart printed an event again (exit ${r.code}): ${r.out}`);
  // A click on the reloaded tab arrives too.
  await tab.getByRole("button", { name: "Send" }).click();
  r = await page("ask", "wait", "--timeout", "10s");
  const ev3 = json(r.out);
  if (r.code !== 0 || !ev3 || ev3.seq !== ev.seq + 2) fail(`wait for a click on the reloaded tab: exit ${r.code} ${r.out}${r.err}`);
  // Text typed into a field reaches the agent as typed, also when it looks like the "j:" JSON
  // values behaviors and widgets send.
  for (const [i, text] of ["j:1", 'j:{"a":1}'].entries()) {
    await tab.fill('input[name="version"]', "");
    await tab.locator('input[name="version"]').pressSequentially(text);
    await tab.getByRole("button", { name: "Send" }).click();
    r = await page("ask", "wait", "--timeout", "10s");
    const evj = json(r.out);
    const value = evj?.event?.formState?.ship?.version?.value;
    if (r.code !== 0 || !evj || evj.seq !== ev.seq + 3 + i) fail(`wait after typing ${JSON.stringify(text)}: exit ${r.code} ${r.out}${r.err}`);
    else if (value !== text) fail(`the person typed ${JSON.stringify(text)}; wait printed formState.ship.version.value ${JSON.stringify(value)}`);
  }
  if (errors.length) fail(`script errors on the page: ${errors.join(" | ")}`);
} finally {
  if (browser) await browser.close();
  if (daemon && daemon.exitCode === null && daemon.signalCode === null) await stopDaemon();
}
if (failures.length) {
  console.log(`${failures.length} checks failed; rerun with: ${repro} (files in ${dir})`);
  process.exit(1);
}
fs.rmSync(dir, { recursive: true, force: true });
console.log("all passed");
