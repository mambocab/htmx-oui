// Generates assets/upstream/lucide.json: every icon name upstream's Icon can resolve
// (lucide-react's dynamicIconImports keys) -> the <svg> lucide-react renders, split into the
// class attribute and the inner markup so Go can render any size.
import fs from "node:fs";
import path from "node:path";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { pathToFileURL } from "node:url";

// Use the lucide-react that @openuidev/react-ui itself resolves (it may pin its own nested copy,
// whose icon paths differ from the top-level one).
const nested = "node_modules/@openuidev/react-ui/node_modules/lucide-react";
const lucideDir = path.resolve(fs.existsSync(nested) ? nested : "node_modules/lucide-react");
const { default: dynamicIconImports } = await import(pathToFileURL(path.join(lucideDir, "dynamicIconImports.mjs")).href);

const out = path.resolve(process.argv[2] ?? "../assets/upstream/lucide.json");
const icons = {};
const names = Object.keys(dynamicIconImports).sort();
for (const name of names) {
  const mod = await dynamicIconImports[name]();
  const html = renderToStaticMarkup(React.createElement(mod.default, { size: 24 }));
  const m = html.match(/^<svg ([^>]*)>(.*)<\/svg>$/s);
  if (!m) throw new Error("unexpected markup for " + name + ": " + html);
  const cls = m[1].match(/class="([^"]*)"/)[1];
  const expectedAttrs = 'xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="' + cls + '" aria-hidden="true"';
  if (m[1] !== expectedAttrs) throw new Error("unexpected attributes for " + name + ": " + m[1]);
  icons[name] = [cls, m[2]];
}
const version = JSON.parse(fs.readFileSync(path.join(lucideDir, "package.json"))).version;
fs.writeFileSync(out, JSON.stringify({ version, svgAttrs: 'xmlns="http://www.w3.org/2000/svg" width="{size}" height="{size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="{class}" aria-hidden="true"', icons }));
console.log("icons:", names.length, "->", out, fs.statSync(out).size, "bytes");
