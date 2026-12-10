// Writes internal/render/testdata/jsdate.json: date strings and what `new Date(s)` gives for
// them in Node's V8 (epoch milliseconds, or null for an invalid date), with TZ fixed so local
// times are comparable. The Go test (jsdate_test.go) requires jsDateParse to agree on each.
// The strings are the prefixes of date strings (as a stream cuts them) and seeded mutations.
//   TZ=America/New_York node scripts/gen-jsdate-fixtures.mjs [--seed N] [--count N]
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const out = path.join(here, "../../internal/render/testdata/jsdate.json");
const args = process.argv.slice(2);
let seed = 1, count = 3000;
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--seed") seed = +args[++i];
  else if (args[i] === "--count") count = +args[++i];
}
if (process.env.TZ !== "America/New_York") {
  console.error("run with TZ=America/New_York (the Go test uses that zone)");
  process.exit(2);
}

const bases = [
  "2024-05-01", "2024-02-29T23:30:00Z", "2024-02-29T23:30:00.123+05:30", "2024-01-05T08:00",
  "+002024-05-01", "-000001-01-01T00:00:00Z", "March 7, 2023", "Mar 7 2023 10:20:30 GMT-0800",
  "Tue Mar 07 2023 10:20:30 GMT+0100 (Central European Standard Time)", "1/2/2006 3:04 PM",
  "2006/01/02 15:04:05", "7 March 2023", "2023-3-7", "12:30 2024-01-01", "Thu, 01 Jan 1970 00:00:00 UTC",
  "0099-05-01", "2024-02-30", "24:00 1/1/2024", "2024-01-01T24:00:00Z", "May 5 5 PM EST",
  "2024-12-31T23:59:59.9999999-12:00", "2001.02.03", "2024-06-15 12:00:00 +0200", "garbage", "",
  " 2024-05-01", "2024-05-01 ", "June 31 2024", "1e3", "00:00:00", "Jan", "noon 1/1/24", "1/1/1 1:1:1.1",
];
const pieces = ["0", "1", "9", "12", "24", "31", "59", "60", "99", "100", "2024", "-", "+", ":", ".", "/", " ", ",",
  "T", "Z", "z", "t", "am", "PM", "UTC", "GMT", "EST", "pdt", "Jan", "September", "mon", "(", ")", "(x)", "x", "é", " "];

function rng(s) {
  return () => {
    s |= 0; s = (s + 0x6d2b79f5) | 0;
    let t = Math.imul(s ^ (s >>> 15), 1 | s);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
const r = rng(seed);
const pick = (a) => a[Math.floor(r() * a.length)];

const strs = new Set();
for (const b of bases) for (let i = 0; i <= b.length; i++) strs.add(b.slice(0, i));
while (strs.size < count) {
  let s = pick(bases);
  for (let k = 1 + Math.floor(r() * 3); k > 0; k--) {
    const at = Math.floor(r() * (s.length + 1));
    const op = r();
    if (op < 0.4) s = s.slice(0, at) + pick(pieces) + s.slice(at);
    else if (op < 0.7) s = s.slice(0, at) + s.slice(at + 1 + Math.floor(r() * 3));
    else s = s.slice(0, at) + pick(pieces) + s.slice(at + 1);
  }
  strs.add(s);
}
const cases = [...strs].map((s) => { const t = new Date(s).getTime(); return { s, ms: Number.isNaN(t) ? null : t }; });
fs.mkdirSync(path.dirname(out), { recursive: true });
fs.writeFileSync(out, JSON.stringify({ tz: "America/New_York", seed, cases }, null, 0).replace(/\},\{/g, "},\n{") + "\n");
console.log(`wrote ${cases.length} cases (seed ${seed}) to ${path.relative(process.cwd(), out)}`);
