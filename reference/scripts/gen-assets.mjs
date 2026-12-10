// Generates the assets htmx-oui embeds, from the pinned upstream packages.
import fs from "node:fs";
import path from "node:path";
import { generateSystemPrompt } from "@openuidev/lang-core";
import * as lib from "@openuidev/react-ui/genui-lib";
import { defaultLightTheme, defaultDarkTheme, CHART_PALETTE_KEYS } from "@openuidev/react-components/theme";

const out = path.resolve(process.argv[2] ?? "../assets/upstream");
fs.mkdirSync(out, { recursive: true });
const libs = {
  default: [lib.openuiLibrary, lib.openuiPromptOptions],
  chat: [lib.openuiChatLibrary, lib.openuiChatPromptOptions],
};
for (const [name, [library, promptOptions]] of Object.entries(libs)) {
  const spec = library.toSpec();
  fs.writeFileSync(path.join(out, `library-${name}.json`), JSON.stringify(spec, null, 1));
  fs.writeFileSync(path.join(out, `prompt-options-${name}.json`), JSON.stringify(promptOptions, null, 1) + "\n");
  const prompt = generateSystemPrompt({ library: spec, promptOptions });
  fs.writeFileSync(path.join(out, `prompt-${name}.md`), prompt);
}
// ThemeProvider's default tokens and the chart palette keys: the theme keys `--theme` files
// are checked against (ADR 0012).
fs.writeFileSync(path.join(out, "theme.json"), JSON.stringify(
  { light: defaultLightTheme, dark: defaultDarkTheme, chartPaletteKeys: CHART_PALETTE_KEYS }, null, 1) + "\n");
const css = path.resolve("node_modules/@openuidev/react-ui/dist/styles/index.css");
fs.copyFileSync(css, path.join(out, "openui.css"));
const versions = {};
for (const p of ["react-ui", "react-lang", "lang-core"]) {
  versions["@openuidev/" + p] = JSON.parse(fs.readFileSync(`node_modules/@openuidev/${p}/package.json`)).version;
}
fs.writeFileSync(path.join(out, "VERSIONS.json"), JSON.stringify(versions, null, 1) + "\n");
console.log("wrote", out, versions);

// Bundled third-party browser libraries (served from /vendor/). Pages can only load these and
// the libraries and widget scripts of the --widgets dirs named at startup (ADR 0008, 0010).
const vendor = path.resolve(out, "../vendor");
fs.mkdirSync(vendor, { recursive: true });
const vendorFiles = {
  "htmx.min.js": "node_modules/htmx.org/dist/htmx.min.js",
  "idiomorph-ext.min.js": "node_modules/idiomorph/dist/idiomorph-ext.min.js",
  "htmx-ext-sse.min.js": "node_modules/htmx-ext-sse/dist/sse.min.js",
  "chart.umd.min.js": "node_modules/chart.js/dist/chart.umd.min.js",
  "d3.min.js": "node_modules/d3/dist/d3.min.js",
};
const vv = {};
for (const [dst, src] of Object.entries(vendorFiles)) {
  fs.copyFileSync(src, path.join(vendor, dst));
  const pkg = src.split("/").slice(0, src.startsWith("node_modules/@") ? 3 : 2).join("/");
  vv[dst] = JSON.parse(fs.readFileSync(pkg + "/package.json")).name + "@" + JSON.parse(fs.readFileSync(pkg + "/package.json")).version;
}
fs.writeFileSync(path.join(vendor, "VERSIONS.json"), JSON.stringify(vv, null, 1) + "\n");
