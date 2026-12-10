// Fidelity oracle: render OpenUI Lang programs with the upstream React renderer in Chromium.
// Usage: node scripts/oracle.mjs [--lib default|chat] [--width 800] [--png] <file.oui>... 
// Writes <file>.ref.html (client DOM of the rendered tree) and, with --png, <file>.ref.png.
import { createRequire } from "node:module";
import { execSync } from "node:child_process";
const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const { chromium } = pw;
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { offline } from "./offline.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
let lib = "default", width = 800, png = false, files = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--lib") lib = args[++i];
  else if (args[i] === "--width") width = +args[++i];
  else if (args[i] === "--png") png = true;
  else files.push(args[i]);
}
const browser = offline(await chromium.launch());
const page = await browser.newPage({ viewport: { width, height: 600 } });
page.on("pageerror", (e) => console.error("pageerror:", e.message));
for (const f of files) {
  await page.goto("file://" + path.join(here, "../dist/index.html"));
  const src = fs.readFileSync(f, "utf8");
  const libName = src.match(/^\/\/\s*lib:\s*(\w+)/m)?.[1] ?? lib;
  await page.evaluate(([s, l]) => window.renderRef(s, l, false), [src, libName]);
  const html = await page.evaluate(() => document.getElementById("root").innerHTML);
  fs.writeFileSync(f.replace(/\.oui$/, "") + ".ref.html", html);
  if (png) await page.screenshot({ path: f.replace(/\.oui$/, "") + ".ref.png", fullPage: true });
  console.log("ok", f);
}
await browser.close();
