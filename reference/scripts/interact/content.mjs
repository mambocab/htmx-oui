// Behavior check for the content group: drive the same interactions on upstream's React renderer
// and on htmx-oui (served live), and compare after every step: the normalized DOM of #root and of
// body-level portals (gallery modal, tooltips), host events (upstream onAction vs
// GET /api/events) and state (upstream onStateUpdate vs GET /api/state).
// (Structure copied from interact/forms.mjs.)
//
// Usage: node scripts/interact/content.mjs --bin ../htmx-oui [--port 7402] [--only substr] [--verbose]
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { canonJSON, diffLines, normalize, pageOpts } from "./compare.mjs";
import { finish, parseArgs, settleOurs, tokenApi } from "./harness.mjs";
import { offline, quiet } from "../offline.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const { bin, port, only, verbose } = parseArgs({ port: 7402, only: null, verbose: false });

// Scenarios.
// Each step is [label, async (page) => {...}]. Selectors must match both DOMs (upstream classes).
const nth = (sel, i) => `:nth-match(${sel}, ${i + 1})`;
const click = (sel) => async (p) => p.click(sel);
const key = (k) => async (p) => p.keyboard.press(k);
const focus = (sel) => async (p) => p.focus(sel);
const hover = (sel) => async (p) => p.hover(sel);
const wait = (ms) => async (p) => p.waitForTimeout(ms);
// Moves the pointer in small steps from where it is to the middle of sel.
const moveTo = (sel) => async (p) => { const b = await p.locator(sel).first().boundingBox(); await p.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 10 }); };
const R = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAB4AAAAUCAIAAAAVyRqTAAAAH0lEQVR4nGM4YWNDI8QwavSo0aNGjxo9avSo0UPRaADvge4fs7EFMgAAAABJRU5ErkJggg==";
const B = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAB4AAAAUCAIAAAAVyRqTAAAAH0lEQVR4nGOwqThBI8QwavSo0aNGjxo9avSo0UPRaABdL3rOQwPPywAAAABJRU5ErkJggg==";
const G = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAB4AAAAUCAIAAAAVyRqTAAAAH0lEQVR4nGOw2RJFI8QwavSo0aNGjxo9avSo0UPRaAC1/wWearhtkgAAAABJRU5ErkJggg==";
const imgs = (n) => "[" + Array.from({ length: n }, (_, i) => `{src: "${[R, B, G][i % 3]}"${i === 1 ? ', alt: "Second"' : ""}}`).join(", ") + "]";
const scenarios = [
  {
    name: "codeblock-copy",
    src: `root = Stack([c, m])
c = CodeBlock("javascript", "const x = 1;")
m = MarkDownRenderer("\`\`\`py\\nprint(1)\\n\`\`\`")`,
    steps: [
      ["copy", click(nth(".openui-code-block-copy-button", 0))],
      ["clipboard text", async (p) => p.evaluate(async () => { const d = document.createElement("pre"); d.id = "clip"; d.textContent = await navigator.clipboard.readText(); document.body.appendChild(d); })],
      ["reverts after 1s", async (p) => { await p.evaluate(() => document.getElementById("clip").remove()); await p.waitForTimeout(1000); }],
      ["copy markdown fence", click(nth(".openui-code-block-copy-button", 1))],
      ["copy again while copied", click(nth(".openui-code-block-copy-button", 1))],
      ["reverts", wait(1000)],
    ],
  },
  {
    name: "gallery",
    src: `root = Stack([g, g2])
g = ImageGallery(${imgs(7)})
g2 = ImageGallery(${imgs(2)})`,
    steps: [
      ["open 2nd image", click(nth(".openui-gallery__image", 1))],
      ["thumbnail 3", click(nth(".openui-gallery__modal-thumbnail", 2))],
      ["thumbnail keyboard", async (p) => { await p.focus(nth(".openui-gallery__modal-thumbnail", 4)); await p.keyboard.press("Enter"); }],
      ["thumbnail space", async (p) => { await p.focus(nth(".openui-gallery__modal-thumbnail", 0)); await p.keyboard.press(" "); }],
      ["escape closes", key("Escape")],
      ["show all", click(".openui-gallery__show-all-button button")],
      ["close button", click("[aria-label='Close gallery']")],
      ["open small gallery", click(nth(".openui-gallery__image", 6))],
      ["outside click closes", async (p) => p.mouse.click(5, 5)],
    ],
  },
  {
    name: "callout-dismiss",
    src: `$show = true
root = Stack([c, b])
c = Callout("success", "Saved", "Auto-dismisses.", $show)
b = Button("Show again", Action([@Set($show, true)]))`,
    steps: [
      ["after 3s", wait(3300)],
      ["show again", click("text=Show again")],
      ["dismissed again", wait(3300)],
    ],
  },
  {
    name: "icon-button",
    src: `root = Stack([Stack([a, b], "row")])
a = IconButton("Ask", Icon("send"), @ToAssistant("Ask me"))
b = IconButton("Plain", Icon("star"))`,
    steps: [
      ["click action", click("[aria-label='Ask']")],
      ["click plain", click("[aria-label='Plain']")],
    ],
  },
  {
    name: "cards",
    src: `root = Stack([s, o, c, k, v, plain])
s = SnippetCardBlock([SnippetCardItem("s1", IconText(Icon("clock"), "info", "m", "Duration", "Total"), Text("text", "3h")), SnippetCardItem(null, IconText(Icon("users"), "neutral", "m", "Guests"))], "grid", true, @ToAssistant("Snip", "ctx"))
o = OverviewCardBlock([OverviewCardItem("o1", IconText(Icon("dollar-sign"), "success", "m", "Revenue", "Month"), MetricIndicatorInline("$12k", "vs", {direction: "up", value: 8})), OverviewCardItem(null, Text("text", "Users"))], "grid", true, Action([@ToAssistant("Over", {a: 1})]))
c = ContextCardBlock([ContextCardItem("c1", "Summary", "Body", "gray"), ContextCardItem(null, Tag("Hot"), "Tagged")], "grid", true, @ToAssistant("Ctx"))
k = CompositeCardBlock([CompositeCardItem("k1", Text("text", "Head", "sub"), [Text("text", "x")], {price: BoldText("number", "$9"), button: Button("Buy")}), CompositeCardItem(null, Image("alt img", "${B}"), [])], "grid", true, @ToAssistant("Comp"))
v = VisualCardBlock([VisualCardItem(BoldText("text", "Paris", "FR"), "v1", null, Tag("Top")), VisualCardItem(BoldText("text", ""), null, null, Tag("TagOnly"))], "grid", true, @ToAssistant("Vis"))
plain = SnippetCardBlock([SnippetCardItem(null, IconText(Icon("a-arrow-down"), "neutral", "m", "Static")), SnippetCardItem(null, IconText(Icon("bell"), "neutral", "m", "Card"))])`,
    steps: [
      ["snippet click", click(nth(".openui-value-card--clickable", 0))],
      ["snippet 2 click", click(nth(".openui-value-card--clickable", 1))],
      ["overview click", click(nth(".openui-overview-card--clickable", 0))],
      ["overview 2 Enter", async (p) => { await p.focus(nth(".openui-overview-card--clickable", 1)); await p.keyboard.press("Enter"); }],
      ["context click", click(nth(".openui-context-card--clickable", 0))],
      ["context 2 Space", async (p) => { await p.focus(nth(".openui-context-card--clickable", 1)); await p.keyboard.press(" "); }],
      ["composite click", click(nth(".openui-composite-card--clickable", 0))],
      ["composite 2 click", click(nth(".openui-composite-card--clickable", 1))],
      ["visual click", click(nth(".openui-visual-first-card--clickable", 0))],
      ["visual 2 click", click(nth(".openui-visual-first-card--clickable", 1))],
      ["static card click", click(".openui-value-card--static")],
    ],
  },
  {
    name: "cards-legacy-action",
    src: `root = Stack([a, b])
a = SnippetCardBlock([SnippetCardItem("x", IconText(Icon("clock"), "info", "m", "One")), SnippetCardItem(null, IconText(Icon("bell"), "neutral", "m", "Two"))], "grid", true, {context: "why", params: {a: 1, itemIndex: 9}})
b = VisualCardBlock([VisualCardItem(BoldText("text", "V1")), VisualCardItem(BoldText("text", "V2"))], "grid", true, {type: "custom_thing", url: "u"})`,
    steps: [
      ["legacy snippet", click(nth(".openui-value-card--clickable", 0))],
      ["legacy visual", click(nth(".openui-visual-first-card--clickable", 1))],
    ],
  },
  {
    name: "snippet-tooltip",
    src: `root = Stack([s])
s = SnippetCardBlock([SnippetCardItem(null, IconText(Icon("info"), "neutral", "m", "A very very long title that will certainly be truncated in a narrow snippet card", "And a very long subtitle that also gets truncated for sure in this layout"), Text("text", "A long value that is quite long too, long long long")), SnippetCardItem(null, IconText(Icon("info"), "neutral", "m", "Short"))])`,
    steps: [
      ["hover lhs", hover(".openui-value-card__lhs")],
      ["move to rhs", hover(".openui-value-card__rhs-content")],
      ["leave", async (p) => p.mouse.move(790, 590)],
    ],
  },
  {
    // Radix's pointer grace area: leaving the trigger toward the tooltip keeps it open, so does
    // leaving the tooltip back toward the trigger; leaving anywhere else closes it.
    name: "tooltip-grace",
    src: `root = Stack([s])
s = SnippetCardBlock([SnippetCardItem(null, IconText(Icon("info"), "neutral", "m", "A very very long title that will certainly be truncated in a narrow snippet card", "And a very long subtitle that also gets truncated for sure in this layout"), Text("text", "A long value that is quite long too, long long long")), SnippetCardItem(null, IconText(Icon("info"), "neutral", "m", "Short"))])`,
    steps: [
      ["hover lhs", hover(".openui-value-card__lhs")],
      ["move into the tooltip", moveTo(".openui-tooltip-content")],
      ["back up into the gap", async (p) => {
        const t = await p.locator(".openui-value-card__lhs").first().boundingBox(), c = await p.locator(".openui-tooltip-content").boundingBox();
        await p.mouse.move(c.x + 20, (t.y + t.height + c.y) / 2, { steps: 10 });
      }],
      ["back onto the trigger", moveTo(".openui-value-card__lhs")],
      ["into the tooltip again", moveTo(".openui-tooltip-content")],
      ["leave the tooltip sideways", async (p) => { const c = await p.locator(".openui-tooltip-content").boundingBox(); await p.mouse.move(c.x + c.width + 60, c.y + c.height / 2, { steps: 8 }); }],
      ["hover lhs again", hover(".openui-value-card__lhs")],
      ["leave the trigger away from the tooltip", async (p) => { const t = await p.locator(".openui-value-card__lhs").first().boundingBox(); await p.mouse.move(t.x + t.width / 2, t.y - 40, { steps: 8 }); }],
    ],
  },
  {
    // Inline [n] citations (TextContentCitation): pinnable tooltip listing the cited sources.
    // Favicons: a.example serves a 30x20 image (kept), b.example fails (globe fallback).
    name: "citation",
    lib: "chat",
    src: `root = Card([t, t2], [{title: "Alpha title", sourceName: "Alpha", url: "https://a.example/x"}, {title: "Beta", sourceName: "Beta src", url: "https://b.example"}, {title: "Gamma", sourceName: "G"}, {title: "", sourceName: "blank"}])
t = TextContent("Cited claim [1][2][3] and another [4] [3].")
t2 = TextContent("Second [2].")`,
    steps: [
      ["hover opens", hover(nth(".openui-citation", 0))],
      ["leave closes after 200ms", async (p) => p.mouse.move(790, 590)],
      ["hover again", hover(nth(".openui-citation", 0))],
      ["move into tooltip", hover(".openui-citation-tooltip__content")],
      ["leave tooltip", async (p) => p.mouse.move(790, 590)],
      ["click pins", click(nth(".openui-citation", 0))],
      ["stays open after leaving", async (p) => { await p.mouse.move(790, 590); await p.waitForTimeout(300); }],
      ["click again unpins", click(nth(".openui-citation", 0))],
      ["hover after unpin", hover(nth(".openui-citation", 1))],
      ["pin second", click(nth(".openui-citation", 1))],
      ["hover other opens it, closes pinned", hover(nth(".openui-citation", 2))],
      ["leave", async (p) => p.mouse.move(790, 590)],
      ["pin", click(nth(".openui-citation", 0))],
      ["outside pointerdown closes", async (p) => p.mouse.click(790, 590)],
      ["pin + click item opens url, closes", async (p) => { await p.click(nth(".openui-citation", 0)); await p.click(nth(".openui-citation-item", 0)); }],
      ["window.open calls", async (p) => p.evaluate(() => { const d = document.createElement("pre"); d.id = "opened"; d.textContent = JSON.stringify(window.__opened); document.body.appendChild(d); })],
      ["pin + click content closes", async (p) => { await p.evaluate(() => document.getElementById("opened").remove()); await p.click(nth(".openui-citation", 2)); await p.click(".openui-citation-item__title"); }],
      // Radix's own open state shows in data-state of the next open: "delayed-open" once a
      // hover has lasted 700 ms, "instant-open" after keyboard focus or when the pointer comes
      // back within 300 ms of a close (the provider skips the delay).
      ["leave, focus a citation", async (p) => { await p.mouse.move(790, 590); await p.waitForTimeout(400); await p.focus(nth(".openui-citation", 1)); }],
      ["blur, hover it within 300 ms, stay", async (p) => { await p.evaluate(() => document.activeElement.blur()); await p.waitForTimeout(100); await p.hover(nth(".openui-citation", 1)); await p.waitForTimeout(800); }],
      ["leave, hover it again after 350 ms", async (p) => { await p.mouse.move(790, 590); await p.waitForTimeout(350); await p.hover(nth(".openui-citation", 1)); }],
      ["leave, wait, hover 800 ms", async (p) => { await p.mouse.move(790, 590); await p.waitForTimeout(400); await p.hover(nth(".openui-citation", 0)); await p.waitForTimeout(800); }],
      ["leave, wait, hover it again", async (p) => { await p.mouse.move(790, 590); await p.waitForTimeout(400); await p.hover(nth(".openui-citation", 0)); }],
      ["leave, wait, focus it", async (p) => { await p.mouse.move(790, 590); await p.waitForTimeout(400); await p.focus(nth(".openui-citation", 0)); }],
      ["blur, hover it", async (p) => { await p.evaluate(() => document.activeElement.blur()); await p.hover(nth(".openui-citation", 0)); }],
    ],
  },
  {
    name: "carousel-mask",
    src: `root = Stack([o])
o = OverviewCardBlock([${Array.from({ length: 7 }, (_, i) => `OverviewCardItem(null, Text("text", "Card ${i}"))`).join(", ")}], "carousel")`,
    steps: [
      ["scroll right", async (p) => p.evaluate(() => { document.querySelector(".openui-small-card-block__carousel").scrollLeft = 200; })],
      ["scroll end", async (p) => p.evaluate(() => { const e = document.querySelector(".openui-small-card-block__carousel"); e.scrollLeft = e.scrollWidth; })],
    ],
  },
];

// Shared.
// Our server.
const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-content-"));
for (const s of scenarios) fs.writeFileSync(path.join(dir, s.name + ".oui"), (s.lib === "chat" ? "// lib: chat\n" : "") + s.src);
await assertPortFree(port);
const srv = spawn(bin, ["serve", "--addr", `127.0.0.1:${port}`, dir], { stdio: ["ignore", "pipe", "pipe"] });
const guard = guardServer(srv);
srv.stderr.on("data", (d) => verbose && process.stderr.write(d));
let token = null;
for (let i = 0; i < 100 && !token; i++) {
  await new Promise((r) => setTimeout(r, 100));
  try { token = JSON.parse(fs.readFileSync(path.join(dir, ".htmx-oui/daemon.json"), "utf8")).token; } catch {}
}
if (!token) { console.error("FAIL: daemon did not start"); guard.stop(); process.exit(2); }
const api = tokenApi(`http://127.0.0.1:${port}`, token);

const browser = offline(await pw.chromium.launch());
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce", timezoneId: "UTC", permissions: ["clipboard-read", "clipboard-write"] };
let failures = 0, checks = 0;
// As long as upstream gets after each step, then until the page is still.
const settle = async (page) => { await settleOurs(page, { after: 350 }); await quiet(page); };
for (const sc of scenarios) {
  if (only && !sc.name.includes(only)) continue;
  const ctxA = await browser.newContext(ctxOpts), ctxB = await browser.newContext(ctxOpts);
  const A = await ctxA.newPage(), B = await ctxB.newPage();
  for (const ctx of [ctxA, ctxB]) {
    // Deterministic favicons (citation tooltips) and no real navigation from window.open.
    await ctx.route("https://www.google.com/s2/favicons**", (r) => r.request().url().endsWith("domain=a.example")
      ? r.fulfill({ contentType: "image/png", body: Buffer.from(R.split(",")[1], "base64") }) : r.abort());
    await ctx.addInitScript(() => { window.__opened = []; window.open = (...a) => { window.__opened.push(a); return null; }; });
  }
  const errs = [];
  A.on("pageerror", (e) => errs.push("upstream: " + e.message));
  B.on("pageerror", (e) => errs.push("ours: " + e.message));
  await A.goto("file://" + path.join(here, "../../dist/index.html"));
  await A.evaluate(([src, lib]) => new Promise((resolve) => {
    const { React, createRoot, Renderer, libraries } = window.__Ref;
    window.__events = []; window.__state = null;
    const root = createRoot(document.getElementById("root"));
    root.render(React.createElement(Renderer, { response: src, library: libraries[lib], isStreaming: false,
      onAction: (e) => window.__events.push(JSON.parse(JSON.stringify(e))),
      onStateUpdate: (s) => { window.__state = JSON.parse(JSON.stringify(s)); } }));
    setTimeout(resolve, 300);
  }), [sc.src, sc.lib || "default"]);
  await B.goto(`http://127.0.0.1:${port}/p/${sc.name}`);
  await settle(B);
  const steps = [["initial", async () => {}], ...sc.steps];
  for (const [label, fn] of steps) {
    checks++;
    const problems = [];
    try { await fn(A); } catch (e) { problems.push("upstream step error: " + e.message.split("\n")[0]); }
    await A.waitForTimeout(350);
    try { await quiet(A); } catch (e) { problems.push("upstream: " + e.message); }
    // Each side is read as soon as it has settled from its own step, so what changes on a
    // timer (a copy button's 1 s "copied" state) is compared at the same age on both, however
    // long the other side took.
    const da = await A.evaluate(normalize, pageOpts);
    try { await fn(B); } catch (e) { problems.push("ours step error: " + e.message.split("\n")[0]); }
    try { await settle(B); } catch (e) { problems.push("ours: " + e.message); }
    const db = await B.evaluate(normalize, pageOpts);
    if (da !== db) problems.push("DOM:\n" + diffLines(da, db));
    const evA = await A.evaluate(() => window.__events);
    const evB = (await api(`/api/events/${sc.name}`)).map((e) => e.event ?? e.Event ?? e);
    const nA = canonJSON(evA), nB = canonJSON(evB);
    if (nA !== nB) problems.push("events:\n  upstream " + nA + "\n  ours     " + nB);
    const stA = await A.evaluate(() => window.__state);
    const stB = (await api(`/api/state/${sc.name}`)).state;
    // Upstream reports state only on change (onStateUpdate); compare once it has.
    if (stA !== null) {
      const sA = canonJSON(stA || {}), sB = canonJSON(stB || {});
      if (sA !== sB) problems.push("state:\n  upstream " + sA + "\n  ours     " + sB);
    }
    if (errs.length) { problems.push("page errors: " + errs.join("; ")); errs.length = 0; }
    if (problems.length) {
      failures++;
      console.log(`FAIL ${sc.name} / ${label}\n  ` + problems.join("\n").split("\n").join("\n  "));
    } else console.log(`ok   ${sc.name} / ${label}`);
  }
  await ctxA.close(); await ctxB.close();
}
await browser.close();
guard.stop();
finish(checks, failures, "steps match");
