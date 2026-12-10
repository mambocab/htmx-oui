// Browser checks of the page's defences (ADR 0008) on a live page of the daemon: what a
// program or a hostile string could get into the page must not run. Each check injects
// something into the open page and checks that the Content-Security-Policy blocked it and
// reported the violation:
//   - an inline <script> added to the DOM
//   - an inline event handler attribute (onclick) on an element, then clicked
//   - a javascript: URL in a link, then clicked
//   - a script loaded from another origin
//   - a program whose strings carry <script>, <img onerror> and javascript: links: rendered as
//     text or dropped, nothing runs
// and that the page's own script still works (a click reaches the daemon).
//
// Usage: node scripts/security-browser.mjs [--bin ../htmx-oui] [--port 7638]
import { createRequire } from "node:module";
import { execFileSync, execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./interact/serve-guard.mjs";
import { offline } from "./offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
let bin = path.join(here, "../../htmx-oui"), port = 7638;
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--bin") bin = path.resolve(args[++i]);
  else if (args[i] === "--port") port = +args[++i];
  else { console.error(`unknown argument ${args[i]}`); process.exit(2); }
}

const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-security-"));
fs.writeFileSync(path.join(dir, "plain.oui"), `root = Stack([CardHeader("Plain"), Button("Go", Action([@ToAssistant("go")]))])\n`);
const hostile = [`<script>window.__pwned = "text"</script>`, `<img src=x onerror="window.__pwned='img'">`, `javascript:window.__pwned='link'`];
fs.writeFileSync(path.join(dir, "hostile.oui"), `root = Stack([${hostile.map((h) => `TextContent(${JSON.stringify(h)})`).join(", ")}, ` +
  `TextContent(${JSON.stringify(`[click me](javascript:window.__pwned='md')`)}), CardHeader(${JSON.stringify(hostile[0])}, ${JSON.stringify(hostile[1])}), ` +
  `Button(${JSON.stringify(hostile[1])}, Action([@OpenUrl("javascript:window.__pwned='open'")])), Image(${JSON.stringify(hostile[1])}, "javascript:window.__pwned='src'")])\n`);
await assertPortFree(port);
const server = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, dir], { stdio: ["ignore", "ignore", "ignore"] });
const guard = guardServer(server);
let info;
for (let i = 0; i < 100 && !info; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { info = JSON.parse(fs.readFileSync(path.join(dir, ".htmx-oui/daemon.json"), "utf8")); } catch {}
}
if (!info) { console.error("daemon did not start"); guard.stop(); process.exit(2); }

const browser = offline(await pw.chromium.launch());
const problems = [];
let checks = 0;
const check = (ok, what) => { checks++; if (!ok) problems.push(what); console.log(`${ok ? "ok  " : "FAIL"} ${what}`); };

async function open(name) {
  const page = await (await browser.newContext({ viewport: { width: 800, height: 600 } })).newPage();
  const violations = [];
  await page.exposeFunction("__violation", (v) => violations.push(v));
  await page.addInitScript(() => document.addEventListener("securitypolicyviolation", (e) => window.__violation(e.violatedDirective + " " + (e.blockedURI || "inline"))));
  page.on("dialog", (d) => d.dismiss());
  const resp = await page.goto(`${info.url}/p/${name}`);
  await page.waitForTimeout(500);
  return { page, violations, csp: resp.headers()["content-security-policy"] || "" };
}
const pwned = (page) => page.evaluate(() => window.__pwned ?? null);

{
  const { page, violations, csp } = await open("plain");
  const scriptSrc = csp.match(/script-src[^;]*/)?.[0] ?? "no script-src";
  check(scriptSrc.trim() === "script-src 'self'", `the page's CSP allows scripts from its own origin only (${scriptSrc})`);
  await page.evaluate(() => { const s = document.createElement("script"); s.textContent = "window.__pwned = 'inline'"; document.body.appendChild(s); });
  await page.waitForTimeout(200);
  check(await pwned(page) === null && violations.some((v) => v.startsWith("script-src")), "an inline <script> added to the page does not run, and is reported");
  violations.length = 0;
  await page.evaluate(() => { const d = document.createElement("div"); d.id = "x"; d.textContent = "x"; d.setAttribute("onclick", "window.__pwned = 'handler'"); document.body.appendChild(d); });
  await page.click("#x");
  await page.waitForTimeout(200);
  check(await pwned(page) === null && violations.length > 0, "an inline onclick attribute does not run, and is reported");
  violations.length = 0;
  await page.evaluate(() => { const a = document.createElement("a"); a.id = "j"; a.href = "javascript:window.__pwned='href'"; a.textContent = "j"; document.body.appendChild(a); });
  await page.click("#j");
  await page.waitForTimeout(200);
  check(await pwned(page) === null && violations.length > 0, "a javascript: link does not run, and is reported");
  violations.length = 0;
  await page.evaluate((u) => { const s = document.createElement("script"); s.src = u; document.body.appendChild(s); }, `http://localhost:${port + 1}/evil.js`);
  await page.waitForTimeout(300);
  check(violations.some((v) => v.startsWith("script-src")), "a script from another origin is refused by the CSP");
  // The page's own script still runs: a click reaches the daemon.
  await page.click("text=Go");
  let events = [];
  for (let i = 0; i < 20 && events.length === 0; i++) {
    await page.waitForTimeout(200);
    events = JSON.parse(execFileSync(bin, ["events", "plain", "--dir", dir], { encoding: "utf8" }));
  }
  check(events.length === 1, `the page's own script works under the CSP (a click logged ${events.length} events)`);
  await page.context().close();
}
{
  const { page } = await open("hostile");
  for (const sel of ["text=click me", "button", "img"]) await page.locator(sel).first().click({ timeout: 2000 }).catch(() => {});
  await page.waitForTimeout(500);
  check(await pwned(page) === null, `hostile strings in a program run nothing (window.__pwned: ${await pwned(page)})`);
  const scripts = await page.evaluate(() => [...document.querySelectorAll("#root script, #root [onerror], #root [onclick], #root a[href^='javascript:' i]")].map((e) => e.outerHTML.slice(0, 80)));
  check(scripts.length === 0, `no script element, inline handler or javascript: link from the program is in the page${scripts.length ? ": " + scripts.join(", ") : ""}`);
  await page.context().close();
}
await browser.close();
guard.stop();
fs.rmSync(dir, { recursive: true, force: true });
console.log(problems.length ? `${problems.length} of ${checks} checks failed` : `all ${checks} checks passed`);
process.exit(problems.length ? 1 : 0);
