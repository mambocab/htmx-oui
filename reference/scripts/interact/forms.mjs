// Behavior check for the forms group: drive the same interactions on upstream's React renderer and
// on htmx-oui (served live), and compare after every step: the normalized DOM of #root and of
// body-level portals (Radix popovers, the DatePicker calendar), host events (upstream onAction vs
// GET /api/events) and state (upstream onStateUpdate vs GET /api/state).
//
// Usage: node scripts/interact/forms.mjs --bin ../htmx-oui [--port 7403] [--only substr] [--latency MS] [--verbose]
// --latency MS delays each of our page's requests to the daemon by MS (interact/latency.mjs).
import { createRequire } from "node:module";
import { execSync, spawn } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { assertPortFree, guardServer } from "./serve-guard.mjs";
import { canonJSON, diffLines, normalize, pageOpts } from "./compare.mjs";
import { finish, parseArgs, settleOurs, tokenApi } from "./harness.mjs";
import { offline } from "../offline.mjs";
import { addLatency } from "./latency.mjs";

const require = createRequire(import.meta.url);
let pw;
try { pw = require("playwright"); } catch { pw = require(execSync("npm root -g").toString().trim() + "/playwright"); }
const here = path.dirname(fileURLToPath(import.meta.url));

const { bin, port, only, verbose, latency } = parseArgs({ port: 7403, only: null, verbose: false, latency: 0 });

// Scenarios.
// Each step is [label, async (page) => {...}]. Selectors must match both DOMs (upstream classes).
const nth = (sel, i) => `:nth-match(${sel}, ${i + 1})`;
const click = (sel) => async (p) => p.click(sel);
const type = (sel, text) => async (p) => { await p.click(sel); await p.keyboard.type(text, { delay: 20 }); };
const key = (k) => async (p) => p.keyboard.press(k);
// Held key: Radix radios check on focus only while an arrow key is down, and the roving focus
// moves in a setTimeout, so a bare press races keyup (on upstream too).
const hold = (k) => async (p) => { await p.keyboard.down(k); await p.waitForTimeout(80); await p.keyboard.up(k); };
const ym = (() => { const d = new Date(); return d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0"); })();
const dayN = (n) => `.openui-date-picker-renderer-floating-content td:not([data-hidden]) >> nth=${n - 1} >> button`;
const focus = (sel) => async (p) => p.focus(sel);
const blur = async (p) => { await p.mouse.click(790, 590); };
// Select keyboard steps: the list opens, and the highlight moves, after the key press returns
// (focus moves in a setTimeout on both sides), so a following key must wait for it or it races
// under load. selectOpened waits for the open list with a focused option and returns that
// option's text; highlightMoved waits for focus to leave the option with that text.
const focusedOption = () => { const a = document.activeElement; return a && a.getAttribute("role") === "option" ? a.textContent : null; };
const selectOpened = async (p) => {
  await p.waitForSelector("button[role=combobox][aria-expanded=true]", { timeout: 5000 });
  return (await p.waitForFunction(focusedOption, null, { timeout: 5000 })).jsonValue();
};
const highlightMoved = async (p, from) => p.waitForFunction((f) => {
  const a = document.activeElement;
  return a && a.getAttribute("role") === "option" && a.textContent !== f;
}, from, { timeout: 5000 });
const scenarios = [
  {
    // A person typing and clicking faster than the server answers (run with --latency).
    name: "fast-typing",
    src: `root = Stack([Form("f", Buttons([Button("Send", Action([@ToAssistant("send")]))]), [FormControl("Name", Input("name", "n")), FormControl("Bio", TextArea("bio", "b")), FormControl("Ok", CheckBoxGroup("c", [CheckBoxItem("A", "d", "a"), CheckBoxItem("B", "d", "b")])), FormControl("Pick", RadioGroup("r", [RadioItem("X", "d", "x"), RadioItem("Y", "d", "y")]))])])`,
    steps: [
      ["type, click, type", async (p) => {
        await p.click("#name"); await p.keyboard.type("hello world", { delay: 25 });
        await p.click("button[role=checkbox] >> nth=0"); await p.click("button[role=checkbox] >> nth=1");
        await p.click("button[role=checkbox] >> nth=0");
        await p.click("textarea"); await p.keyboard.type("line one", { delay: 25 });
        await p.click("button[role=radio] >> nth=1");
      }],
      ["edit and send at once", async (p) => {
        await p.click("#name"); await p.keyboard.press("End"); await p.keyboard.type("!!", { delay: 25 });
        await p.click("text=Send");
      }],
    ],
  },
  {
    name: "input-validation",
    src: `root = Stack([f])
f = Form("contact", btns, [c1, c2, c3])
c1 = FormControl("Name", Input("name", "Your name", "text", {required: true, minLength: 3}), "hint here")
c2 = FormControl("Email", Input("email", "you@x.com", "email", {required: true, email: true}))
c3 = FormControl("Bio", TextArea("bio", "About", 3, {maxLength: 10}))
btns = Buttons([Button("Submit", Action([@ToAssistant("Submit")])), Button("Cancel", null, "secondary")])`,
    steps: [
      ["submit empty", click("text=Submit")],
      ["focus name clears", focus("#name")],
      ["type short", async (p) => p.keyboard.type("ab", { delay: 20 })],
      ["blur name", focus("#email")],
      ["type bad email", async (p) => p.keyboard.type("nope", { delay: 20 })],
      ["blur email", blur],
      ["fix name", async (p) => { await p.click("#name"); await p.keyboard.type("c", { delay: 20 }); }],
      ["fix email", async (p) => { await p.click("#email"); await p.keyboard.press("End"); await p.keyboard.type("@x.io", { delay: 20 }); }],
      ["bio long", type("textarea", "this is far too long")],
      ["blur bio", blur],
      ["bio fix", async (p) => { await p.click("textarea"); await p.keyboard.press("Control+A"); await p.keyboard.type("short", { delay: 20 }); }],
      ["submit valid", click("text=Submit")],
      ["secondary", click("text=Cancel")],
    ],
  },
  {
    name: "select",
    src: `root = Stack([f, s2])
f = Form("f", Buttons([Button("Go")]), [c1])
c1 = FormControl("Country", Select("country", [SelectItem("us", "USA"), SelectItem("uk", "UK"), SelectItem("fr", "France")], "Pick one", {required: true}))
s2 = Select("size", [SelectItem("s", "Small"), SelectItem("m", "Medium"), SelectItem("l", "Large")], null, null, "m", "small")`,
    steps: [
      ["submit empty", click("text=Go")],
      ["open", click(nth("button[role=combobox]", 0))],
      ["hover UK", async (p) => p.hover("[role=option] >> text=UK")],
      ["pick UK", click("[role=option] >> text=UK")],
      ["open again", click(nth("button[role=combobox]", 0))],
      ["arrow down", key("ArrowDown")],
      ["enter", key("Enter")],
      ["open by keyboard", key("Enter")],
      ["escape", key("Escape")],
      ["typeahead closed", key("u")],
      ["open second", click(nth("button[role=combobox]", 1))],
      ["click outside", async (p) => p.mouse.click(700, 500)],
      ["submit", click("text=Go")],
    ],
  },
  {
    // Typeahead in the open list: a key moves focus to the next item starting with it; the
    // same key again cycles; keys typed within 1 s make one search.
    name: "select-typeahead",
    src: `root = Stack([Select("fruit", [SelectItem("ap", "Apple"), SelectItem("ba", "Banana"), SelectItem("bl", "Blueberry"), SelectItem("ch", "Cherry"), SelectItem("cl", "Clementine"), SelectItem("gr", "Grape")], "Pick")])`,
    steps: [
      ["open", click("button[role=combobox]")],
      ["type b", key("b")],
      ["type b again cycles", key("b")],
      ["search resets after 1 s", async (p) => p.waitForTimeout(1100)],
      ["type cl", async (p) => p.keyboard.type("cl", { delay: 50 })],
      ["space while searching", key(" ")],
      ["enter picks", async (p) => { await p.waitForTimeout(1100); await p.keyboard.press("Enter"); }],
      ["reopen, type g", async (p) => { await p.keyboard.press("Enter"); await selectOpened(p); await p.keyboard.press("g"); }],
      ["type unknown letter", key("z")],
      ["escape", key("Escape")],
    ],
  },
  {
    // Ways an open list closes besides a pick or Escape: a press on the trigger dragged onto
    // an item (picks it) or away from the list, the window losing focus, a window resize.
    name: "select-dismiss",
    src: `root = Stack([Select("fruit", [SelectItem("ap", "Apple"), SelectItem("ba", "Banana"), SelectItem("ch", "Cherry")], "Pick"), TextContent("below")])`,
    steps: [
      ["press, drag onto Banana, release", async (p) => {
        const t = await p.locator("button[role=combobox]").boundingBox();
        await p.mouse.move(t.x + t.width / 2, t.y + t.height / 2);
        await p.mouse.down();
        await p.waitForTimeout(150);
        const o = await p.locator("[role=option] >> text=Banana").boundingBox();
        await p.mouse.move(o.x + o.width / 2, o.y + o.height / 2, { steps: 6 });
        await p.mouse.up();
      }],
      ["press, drag away, release", async (p) => {
        const t = await p.locator("button[role=combobox]").boundingBox();
        await p.mouse.move(t.x + t.width / 2, t.y + t.height / 2);
        await p.mouse.down();
        await p.waitForTimeout(150);
        await p.mouse.move(700, 500, { steps: 6 });
        await p.mouse.up();
      }],
      ["open, window blur", async (p) => { await p.click("button[role=combobox]"); await p.waitForTimeout(150); await p.evaluate(() => window.dispatchEvent(new Event("blur"))); }],
      ["open, window resize", async (p) => { await p.click("button[role=combobox]"); await p.waitForTimeout(150); await p.setViewportSize({ width: 780, height: 600 }); }],
      ["size back", async (p) => p.setViewportSize({ width: 800, height: 600 })],
    ],
  },
  {
    name: "choice",
    src: `root = Stack([f])
f = Form("prefs", Buttons([Button("Save", Action([@ToAssistant("Save")]))]), [c1, c2, c3, c4, c5])
c1 = FormControl("Toppings", CheckBoxGroup("top", [CheckBoxItem("Cheese", "melty", "cheese"), CheckBoxItem("Ham", "", "ham", true)], {required: true}))
c2 = FormControl("Size", RadioGroup("size", [RadioItem("S", "small", "s"), RadioItem("M", "", "m"), RadioItem("L", "", "l")], null, {required: true}))
c3 = FormControl("Opts", SwitchGroup("opts", [SwitchItem("Wifi", "wireless", "wifi"), SwitchItem("BT", null, "bt", true)], "card"))
c4 = FormControl("Tags", Chips("tags", "multiple", [ChipItem("a", "Alpha"), ChipItem("b", "Beta"), ChipItem("c", "Gamma")], {required: true}))
c5 = FormControl("Plan", OptionCards("plan", "single", [OptionCard("free", "Free", "**0** cost"), OptionCard("pro", "Pro", "more")], {required: true}, "free"))`,
    steps: [
      ["uncheck ham", click("button[role=checkbox] >> nth=1")],
      ["submit invalid", click("text=Save")],
      ["check cheese", click("button[role=checkbox] >> nth=0")],
      ["space toggles", key("Space")],
      ["space again", key("Space")],
      ["radio click M", click("button[role=radio] >> nth=1")],
      ["radio arrow down", hold("ArrowDown")],
      ["radio arrow up", hold("ArrowUp")],
      ["radio arrow left wraps", hold("ArrowLeft")],
      ["radio arrow right", hold("ArrowRight")],
      ["radio End", key("End")],
      ["tab out of radios", key("Tab")],
      ["switch click", click("button[role=switch] >> nth=0")],
      ["switch space", async (p) => { await p.focus("button[role=switch] >> nth=1"); await p.keyboard.press("Space"); }],
      ["chip beta", click("text=Beta")],
      ["chip gamma", click("text=Gamma")],
      ["chip beta off", click("text=Beta")],
      ["option pro", click("text=Pro")],
      ["option free", click("text=Free")],
      ["submit valid", click("text=Save")],
    ],
  },
  {
    name: "slider",
    src: `root = Stack([f, s3, s4])
f = Form("sf", Buttons([Button("Send", Action([@ToAssistant("Send")]))]), [c1, c2])
c1 = FormControl("Volume", Slider("vol", "continuous", 0, 100, null, [30], "Volume", {min: 20}))
c2 = FormControl("Range", Slider("price", "continuous", 0, 5000, 100, [1000, 2500], "Price"))
s3 = Slider("st", "discrete", 0, 10, 2, [2, 6], "Stepper")
s4 = Slider("d1", "discrete", 1, 5, null, [3], "Rating")`,
    steps: [
      ["click track", async (p) => { const r = await p.locator(".openui-slider-root >> nth=0").boundingBox(); await p.mouse.click(r.x + r.width * 0.1, r.y + r.height / 2); }],
      ["arrow right", key("ArrowRight")],
      ["shift arrow right", key("Shift+ArrowRight")],
      ["page down", key("PageDown")],
      ["end", key("End")],
      ["home", key("Home")],
      ["drag thumb", async (p) => {
        const t = await p.locator("[role=slider] >> nth=0").boundingBox();
        const r = await p.locator(".openui-slider-root >> nth=0").boundingBox();
        await p.mouse.move(t.x + t.width / 2, t.y + t.height / 2); await p.mouse.down();
        for (const f of [0.3, 0.5, 0.65]) await p.mouse.move(r.x + r.width * f, r.y + r.height / 2, { steps: 3 });
        await p.mouse.up();
      }],
      ["type input", async (p) => { await p.click("input.openui-slider-block__input >> nth=0", { clickCount: 3 }); await p.keyboard.type("45", { delay: 30 }); }],
      ["type letters", async (p) => p.keyboard.type("x", { delay: 30 })],
      ["blur input", blur],
      ["out of range", async (p) => { await p.click("input.openui-slider-block__input >> nth=0", { clickCount: 3 }); await p.keyboard.type("500", { delay: 30 }); }],
      ["blur 2", blur],
      ["submit", click("text=Send")],
      ["range drag crossing", async (p) => {
        const t = await p.locator("[role=slider] >> nth=1").boundingBox();
        const r = await p.locator(".openui-slider-root >> nth=1").boundingBox();
        await p.mouse.move(t.x + t.width / 2, t.y + t.height / 2); await p.mouse.down();
        for (const f of [0.4, 0.6, 0.8]) await p.mouse.move(r.x + r.width * f, r.y + r.height / 2, { steps: 4 });
        await p.mouse.up();
      }],
      ["range max input", async (p) => { await p.click("input.openui-slider-block__input >> nth=2", { clickCount: 3 }); await p.keyboard.type("100", { delay: 30 }); }],
      ["range tab", key("Tab")],
      ["discrete click", async (p) => { const r = await p.locator(".openui-slider-root >> nth=2").boundingBox(); await p.mouse.click(r.x + r.width * 0.95, r.y + r.height / 2); }],
      ["discrete arrow", key("ArrowLeft")],
      ["discrete select open", async (p) => { await p.locator(".openui-slider-block").nth(2).locator("button[role=combobox]").first().focus(); await p.keyboard.press("Enter"); }],
      ["discrete select pick", click("[role=option] >> text=4")],
      ["discrete max select", async (p) => {
        await p.locator(".openui-slider-block").nth(2).locator("button[role=combobox]").nth(1).focus();
        await p.keyboard.press("ArrowDown"); const from = await selectOpened(p);
        await p.keyboard.press("ArrowUp"); await highlightMoved(p, from);
        await p.keyboard.press("Enter");
      }],
      ["single select", async (p) => { await p.locator(".openui-slider-block").nth(3).locator("button[role=combobox]").click(); await p.click("[role=option] >> text=5"); }],
      ["submit 2", click("text=Send")],
    ],
  },
  {
    name: "datepicker",
    src: `root = Stack([f, d3])
f = Form("df", Buttons([Button("Book", Action([@ToAssistant("Book")]))]), [c1, c2])
c1 = FormControl("Day", DatePicker("day", "single", {required: true}))
c2 = FormControl("Trip", DatePicker("trip", "range", {required: true}))
d3 = DatePicker("given", "single", null, "2024-05-01")`,
    steps: [
      ["submit empty", click("text=Book")],
      ["open", click(nth(".openui-date-picker-renderer-floating-input-container", 0))],
      ["pick 15", click(dayN(15))],
      ["pick 15 again", click(dayN(15))],
      ["pick 20", click(dayN(20))],
      // The nav buttons are hidden by upstream's CSS; drive them programmatically.
      ["next month", async (p) => p.evaluate(() => document.querySelector("[aria-label='Go to the Next Month']").click())],
      ["prev month", async (p) => p.evaluate(() => document.querySelector("[aria-label='Go to the Previous Month']").click())],
      ["arrow keys", async (p) => { await p.focus(dayN(20)); await p.keyboard.press("ArrowRight"); await p.keyboard.press("ArrowDown"); }],
      ["page down", key("PageDown")],
      ["home/end", async (p) => { await p.keyboard.press("End"); await p.keyboard.press("Home"); }],
      ["shift page up", key("Shift+PageUp")],
      ["year select keyboard", async (p) => { await p.focus(".openui-calendar-years-dropdown"); await p.keyboard.press("Enter"); }],
      ["year down enter", async (p) => { await p.keyboard.press("ArrowDown"); await p.keyboard.press("Enter"); }],
      // Opening a dropdown locks scroll, which moves the page (body padding), which re-renders
      // the Calendar through useFloating and remounts (closes) the dropdown: on both sides.
      ["month select mouse", click(".openui-calendar-months-dropdown")],
      ["pick 3", click(dayN(3))],
      ["toggle closed", click(nth(".openui-date-picker-renderer-floating-input-container", 0))],
      ["reopen", click(nth(".openui-date-picker-renderer-floating-input-container", 0))],
      ["tab into grid", async (p) => { await p.focus(".openui-calendar-years-dropdown"); await p.keyboard.press("Tab"); }],
      ["enter picks", key("Enter")],
      ["click outside", blur],
      ["open range", click(nth(".openui-date-picker-renderer-floating-input-container", 1))],
      ["range 10", click(dayN(10))],
      ["range 5", click(dayN(5))],
      ["range 20", click(dayN(20))],
      ["range 20 again", click(dayN(20))],
      ["open other closes", click(nth(".openui-date-picker-renderer-floating-input-container", 2))],
      ["submit", click("text=Book")],
      ["toggle other closed", click(nth(".openui-date-picker-renderer-floating-input-container", 2))],
    ],
  },
  {
    name: "datepicker-values",
    src: `root = Stack([d1, d2, d3, d4])
d1 = DatePicker("given", "single", null, "${ym}-05")
d2 = DatePicker("half", "range", null, {from: "${ym}-03"})
d3 = DatePicker("num", "single", null, ${Date.UTC(+ym.slice(0, 4), +ym.slice(5) - 1, 9)})
d4 = DatePicker("bad", "range", null, {from: "${ym}-03", to: "${ym}-04"})`,
    steps: [
      ["open given", click(nth(".openui-date-picker-renderer-floating-input-container", 0))],
      ["deselect given", click(dayN(5))],
      ["deselect again", click(dayN(5))],
      ["pick 7", click(dayN(7))],
      ["pick 7 again", click(dayN(7))],
      ["open half", click(nth(".openui-date-picker-renderer-floating-input-container", 1))],
      ["half pick 3", click(dayN(3))],
      ["open num", click(nth(".openui-date-picker-renderer-floating-input-container", 1))],
      ["num pick 1", click(dayN(1))],
    ],
  },
  {
    name: "streaming",
    stream: true,
    src: `root = Stack([f, s1, s2, d1])
f = Form("sf", Buttons([Button("Go")]), [c1, c2, c3, c4, c5, c6])
c1 = FormControl("Name", Input("n", "Name", "text", {required: true}))
c2 = FormControl("Bio", TextArea("b", "Bio"))
c3 = FormControl("Pick", Select("p", [SelectItem("a", "A"), SelectItem("b", "B")]))
c4 = FormControl("Checks", CheckBoxGroup("cb", [CheckBoxItem("X", "", "x", true)]))
c5 = FormControl("Radio", RadioGroup("r", [RadioItem("One", "", "1"), RadioItem("Two", "", "2")], "1"))
c6 = FormControl("Sw", SwitchGroup("sw", [SwitchItem("On", "", "on", true)]))
s1 = Slider("vol", "continuous", 0, 100, null, [30], "Volume")
s2 = Slider("st", "discrete", 0, 10, 2, [2, 6], "Stepper")
d1 = Stack([Chips("ch", "single", [ChipItem("a", "Alpha")]), OptionCards("oc", "multiple", [OptionCard("1", "One")]), DatePicker("dp")])`,
    steps: [
      ["click checkbox", async (p) => p.click("button[role=checkbox]", { force: true })],
      ["click radio", async (p) => p.click("button[role=radio] >> nth=1", { force: true })],
      ["click chip", async (p) => p.click("text=Alpha", { force: true })],
      ["click option card", async (p) => p.click("text=One", { force: true })],
      ["type in input", async (p) => { await p.click("#n", { force: true }); await p.keyboard.type("x"); }],
      ["slider key", async (p) => { await p.focus("[role=slider] >> nth=0").catch(() => {}); await p.keyboard.press("ArrowRight"); }],
      ["open datepicker", click(".openui-date-picker-renderer-floating-input-container")],
    ],
  },
  {
    name: "binding",
    src: `$name = "Ann"
$sel = "b"
$vol = [40]
$cb = {x: true}
$sw = {w: false}
$bio = ""
root = Stack([f, TextContent("N=" + $name + " S=" + $sel + " V=" + $vol[0] + " B=" + $bio), out])
out = TextContent("cb.x=" + $cb.x + " sw.w=" + $sw.w)
f = Form("bf", Buttons([Button("Send", Action([@ToAssistant("Send")])), Button("Reset", Action([@Set($name, "Zed"), @Set($sel, "a"), @Set($vol, [10])]))]), [c1, c2, c3, c4, c5, c6])
c1 = FormControl("Name", Input("name", "Name", "text", {required: true, minLength: 2}, $name))
c2 = FormControl("Bio", TextArea("bio", "Bio", 3, null, $bio))
c3 = FormControl("Sel", Select("sel", [SelectItem("a", "A"), SelectItem("b", "B")], null, null, $sel))
c4 = FormControl("Vol", Slider("vol", "continuous", 0, 100, null, null, "Vol", null, $vol))
c5 = FormControl("CB", CheckBoxGroup("cb", [CheckBoxItem("X", "", "x"), CheckBoxItem("Y", "", "y")], null, $cb))
c6 = FormControl("SW", SwitchGroup("sw", [SwitchItem("W", "", "w")], null, null, $sw))`,
    steps: [
      ["type name", async (p) => { await p.click("#name"); await p.keyboard.press("End"); await p.keyboard.type("ie", { delay: 20 }); }],
      ["clear name", async (p) => { await p.keyboard.press("Control+A"); await p.keyboard.press("Backspace"); }],
      ["blur", blur],
      ["type bio", async (p) => { await p.click("textarea"); await p.keyboard.type("hi", { delay: 20 }); }],
      ["pick A", async (p) => { await p.click("button[role=combobox]"); await p.click("[role=option] >> text=A"); }],
      ["slider key", async (p) => { await p.focus("[role=slider]"); await p.keyboard.press("ArrowRight"); }],
      ["check y", click("button[role=checkbox] >> nth=1")],
      ["uncheck x", click("button[role=checkbox] >> nth=0")],
      ["switch", click("button[role=switch]")],
      ["send", click("text=Send")],
      ["reset via action", click("text=Reset")],
      ["send 2", click("text=Send")],
    ],
  },
];

// Shared.
// Our server.
const dir = fs.mkdtempSync(path.join(os.tmpdir(), "oui-forms-"));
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
const ctxOpts = { viewport: { width: 800, height: 600 }, deviceScaleFactor: 1, reducedMotion: "reduce", timezoneId: "UTC" };
let failures = 0, checks = 0;
let lat = { busy: () => false };
const settle = (page) => settleOurs(page, { busy: () => lat.busy(), latency });
for (const sc of scenarios) {
  if (only && !sc.name.includes(only)) continue;
  const ctxA = await browser.newContext(ctxOpts), ctxB = await browser.newContext(ctxOpts);
  const A = await ctxA.newPage(), B = await ctxB.newPage();
  lat = await addLatency(B, latency);
  const errs = [];
  A.on("pageerror", (e) => errs.push("upstream: " + e.message));
  B.on("pageerror", (e) => errs.push("ours: " + e.message));
  await A.goto("file://" + path.join(here, "../../dist/index.html"));
  await A.evaluate(([src, lib, streaming]) => new Promise((resolve) => {
    const { React, createRoot, Renderer, libraries } = window.__Ref;
    window.__events = []; window.__state = null;
    const root = createRoot(document.getElementById("root"));
    root.render(React.createElement(Renderer, { response: src, library: libraries[lib], isStreaming: streaming,
      onAction: (e) => window.__events.push(JSON.parse(JSON.stringify(e))),
      onStateUpdate: (s) => { window.__state = JSON.parse(JSON.stringify(s)); } }));
    setTimeout(resolve, 300);
  }), [sc.src, sc.lib || "default", !!sc.stream]);
  // A streaming scenario keeps a POST /api/stream open (the page stays isStreaming) until its end.
  let streamReq = null;
  if (sc.stream) {
    streamReq = http.request({ host: "127.0.0.1", port, method: "POST", path: `/api/stream/${sc.name}`,
      headers: { "X-Oui-Token": token, "Content-Type": "text/plain", "Transfer-Encoding": "chunked" } });
    streamReq.on("error", () => {});
    streamReq.write(sc.src);
    await new Promise((r) => setTimeout(r, 300));
  }
  await B.goto(`http://127.0.0.1:${port}/p/${sc.name}`);
  await settle(B);
  const steps = [["initial", async () => {}], ...sc.steps];
  for (const [label, fn] of steps) {
    checks++;
    const problems = [];
    try { await fn(A); } catch (e) { problems.push("upstream step error: " + e.message.split("\n").slice(0, verbose ? 30 : 1).join("\n")); }
    await A.waitForTimeout(350);
    try { await fn(B); } catch (e) { problems.push("ours step error: " + e.message.split("\n")[0]); }
    await settle(B);
    const [da, db] = [await A.evaluate(normalize, pageOpts), await B.evaluate(normalize, pageOpts)];
    if (da !== db) problems.push("DOM:\n" + diffLines(da, db));
    const evA = await A.evaluate(() => window.__events);
    const evB = (await api(`/api/events/${sc.name}`)).map((e) => e.event ?? e.Event ?? e);
    const nA = canonJSON(evA), nB = canonJSON(evB);
    if (nA !== nB) problems.push("events:\n  upstream " + nA + "\n  ours     " + nB);
    const stA = await A.evaluate(() => window.__state);
    const stB = (await api(`/api/state/${sc.name}`)).state;
    // Upstream reports state only on a save (onStateUpdate); before the first one there is nothing
    // to compare (our /api/state is the live store, which also holds unsaved hydrated defaults).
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
  if (streamReq) streamReq.end();
  await ctxA.close(); await ctxB.close();
}
await browser.close();
guard.stop();
finish(checks, failures, "steps match", latency ? ` (latency ${latency} ms)` : "");
