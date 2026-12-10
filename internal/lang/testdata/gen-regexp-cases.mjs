// Writes ../regexp_cases_test.go: each pattern below, tested against each value with upstream's
// `pattern` validator (builtInValidators.pattern from @openuidev/lang-core, which runs
// `new RegExp(arg).test(value)` and lets an invalid pattern pass). TestPatternRuleMatchesUpstream
// checks our pattern rule against the table.
//
// Besides the hand-written patterns, it adds --count random patterns (default 300) built from
// tokens that differ between RE2 and JavaScript, from --seed (default 1).
//
// Usage, from the repository root (needs reference/node_modules):
//   node internal/lang/testdata/gen-regexp-cases.mjs [--seed N] [--count N]
// or `go generate ./internal/lang`. The output depends only on this file, the arguments and the
// JavaScript engine's RegExp, so a rerun with the same Node major version gives the same file.
// A larger one-off run: --count 50000, then go test ./internal/lang -run PatternRule.
import { createRequire } from "node:module";
import fs from "node:fs";
import path from "node:path";

const here = path.dirname(new URL(import.meta.url).pathname);
const repoRoot = path.resolve(here, "../../..");
const require = createRequire(path.join(repoRoot, "reference/"));
const { builtInValidators } = require("@openuidev/lang-core");

let seed = 1, randomCount = 300;
const args = process.argv.slice(2);
for (let i = 0; i < args.length; i++) {
  const v = Number(args[i + 1]);
  if (!["--seed", "--count"].includes(args[i]) || !Number.isInteger(v) || v < 0) {
    console.error("usage: node internal/lang/testdata/gen-regexp-cases.mjs [--seed N] [--count N]");
    process.exit(2);
  }
  if (args[i] === "--seed") seed = v; else randomCount = v;
  i++;
}

const values = ["a", "A", "z", "Z", "p", "pL", "p{L}", "Jos\u00e9 D\u00edaz", "abc", "ABC", "Abc", "a.b",
  "aXb", "Qa.bE", "Qa.b", "a:", "[]", "a]", "[:alpha:]", "x", "\\", "\\c", "k", "\u0001", "\b", "B",
  " ", "\u00a0", "\u2028", "\ufeff", "\t", "\n", "a\nb", "\u{1f600}", "\u00e9", "e\u0301", "-", "5",
  "a5", "5-", "01", "\u0000", "\u0007", "8", "aa", "u", "uuuu", "a{,3}", "{", "}", "^", "$", "/",
  "abc123", "user@example.com", "2024-01-31", "\u00fc", "AZ", "a\u{1f600}", "\u{1f600}\u{1f600}",
  "\ue000"];

// [pattern, why]. Every pattern is tested against every value.
const patterns = [
  // Go-only syntax the analysis round found (report item 4).
  [String.raw`^[\p{L} ]+$`, "\\p is an identity escape without the u flag"],
  [String.raw`\pL`, "\\pL is the letters pL"],
  [String.raw`\PL`, "\\PL is the letters PL"],
  [String.raw`^\p{L}$`, "\\p{L} is literal p{L}"],
  ["(?i)abc", "an inline flag group is a syntax error: every value passes"],
  ["(?i:abc)", "a modifier group is a syntax error in this Node"],
  ["(?s).", "inline flags"],
  ["(?P<n>a)", "RE2's named group syntax is a syntax error"],
  [String.raw`^a\z`, "\\z is the letter z"],
  [String.raw`\Aa`, "\\A is the letter A"],
  [String.raw`\Qa.b\E`, "\\Q and \\E are letters; . is still any character"],
  ["[[:alpha:]]", "a class of [ : a l p h followed by ]"],
  ["^[[:alpha:]]+$", "the same, anchored"],
  ["[[:^alpha:]]", "a negated POSIX class in RE2"],
  [String.raw`\C`, "\\C is the letter C"],
  [String.raw`\a`, "\\a is the letter a, not BEL"],
  [String.raw`\e`, "\\e is the letter e"],
  // \u, \x, \c and octal escapes.
  [String.raw`^\u0041$`, "\\uXXXX"],
  [String.raw`^\u00e9$`, "\\uXXXX, lower-case hex"],
  [String.raw`^\u00E9$`, "\\uXXXX, upper-case hex"],
  [String.raw`^\x41$`, "\\xXX"],
  [String.raw`^\xe9$`, "\\xXX above ASCII"],
  [String.raw`^\u004$`, "\\u with three hex digits is the letter u"],
  [String.raw`^\u{41}$`, "\\u{41} is u repeated 41 times without the u flag"],
  [String.raw`^\u{4}$`, "u repeated 4 times"],
  [String.raw`^\x4$`, "\\x with one hex digit is the letter x"],
  [String.raw`^\xg1$`, "\\x before a non-hex character"],
  [String.raw`^[\u0041-\u005A]+$`, "a \\u range in a class"],
  [String.raw`^[\x41-\x5a]+$`, "a \\x range in a class"],
  [String.raw`^\uD83D\uDE00$`, "a surrogate pair is one astral character"],
  [String.raw`^\cA$`, "\\cA is U+0001"],
  [String.raw`^\ca$`, "\\ca is U+0001"],
  [String.raw`^\c$`, "\\c before nothing is a backslash and c"],
  [String.raw`^\c1$`, "\\c before a digit outside a class is a backslash and c"],
  [String.raw`^[\c1]$`, "\\c before a digit in a class"],
  [String.raw`^\0$`, "\\0 is NUL"],
  [String.raw`^\07$`, "legacy octal"],
  [String.raw`^\101$`, "legacy octal \\101 is A"],
  [String.raw`^\1$`, "\\1 with no groups is octal 1"],
  [String.raw`^\8$`, "\\8 with no groups is the digit 8"],
  [String.raw`^(a)\1$`, "a backreference (unsupported by RE2)"],
  [String.raw`^(?<x>a)\k<x>$`, "a named backreference (unsupported by RE2)"],
  [String.raw`^\k$`, "\\k with no named groups is the letter k"],
  [String.raw`^(?<word>a)b$`, "a named group"],
  [String.raw`^(?<1x>a)$`, "an invalid group name"],
  // Characters outside the BMP are two UTF-16 code units without the u flag.
  ["^.$", "dot is one code unit"],
  ["^.{2}$", "an emoji is two code units"],
  ["^[\u{1f600}]$", "a class holds the two units separately"],
  ["^[\u{1f600}]+$", "so it matches the pair one unit at a time"],
  ["^\u{1f600}{2}$", "a quantifier repeats the second unit"],
  [String.raw`^[\uD800-\uDFFF]+$`, "a range of surrogates"],
  [String.raw`^[\u0000-\uFFFF]+$`, "a range over the whole BMP covers surrogates"],
  [String.raw`^[\uDC00-\uE000]+$`, "a range from low surrogates into the private use area"],
  [String.raw`^[^a]{2}$`, "a negated class matches one unit"],
  [String.raw`^\uD83D`, "a lone high surrogate matches half of an emoji"],
  [String.raw`\uDE00$`, "a lone low surrogate"],
  ["^[\u{1f600}-\u{1f602}]$", "a range from a low surrogate down to a high one is a syntax error"],
  ["^[a\u{1f600}-\\uFFFF]+$", "a range from an emoji's low unit"],
  // Escapes and classes.
  [String.raw`^\s+$`, "JavaScript's white space set"],
  [String.raw`^\S+$`, "not white space"],
  [String.raw`^[\s]+$`, "\\s in a class"],
  [String.raw`^[\S]+$`, "\\S in a class"],
  [String.raw`^[\s\S]+$`, "anything"],
  [String.raw`^\d+$`, "ASCII digits"],
  [String.raw`^\w+$`, "ASCII word characters"],
  [String.raw`^\W+$`, "not word characters"],
  [String.raw`\bA`, "word boundary"],
  [String.raw`^[\b]$`, "\\b in a class is backspace"],
  [String.raw`^[\B]$`, "\\B in a class is the letter B"],
  [String.raw`^[\d-z]+$`, "a dash after a class escape is literal"],
  [String.raw`^[a-\d]+$`, "a dash before a class escape is literal"],
  [String.raw`^[\s-z]+$`, "a dash after \\s"],
  [String.raw`^[a-z]+$`, "a range"],
  [String.raw`^[^a-z]+$`, "a negated range"],
  ["^[]$", "[] matches nothing"],
  ["[]", "[] matches nothing, unanchored"],
  ["^[^]$", "[^] matches any one character"],
  ["^[^]+$", "[^] matches line terminators too"],
  ["a]", "a lone ] is literal"],
  ["^]$", "a lone ] is literal, anchored"],
  ["^}$", "a lone } is literal"],
  ["^a{,3}$", "{,3} is literal"],
  ["^a{2}$", "a count"],
  ["^a{1,}$", "an open count"],
  ["{2}", "a count with nothing to repeat"],
  ["^*", "a quantified assertion"],
  ["a$*", "a quantified end assertion"],
  [String.raw`\b+`, "a quantified word boundary"],
  ["^.$", "dot is one character"],
  ["^.+$", "dot excludes line terminators"],
  ["^a.b$", "dot"],
  [String.raw`^a\.b$`, "an escaped dot"],
  [String.raw`^\/$`, "an escaped slash"],
  [String.raw`^\-$`, "an escaped dash"],
  [String.raw`^\ $`, "an escaped space is a space"],
  ["^\\\u00e9$", "an escaped non-ASCII character is the character"],
  [String.raw`^\_$`, "an escaped underscore"],
  ["\\", "a trailing backslash is a syntax error"],
  ["(", "an unclosed group"],
  [")", "an unmatched paren"],
  ["[a", "an unclosed class"],
  ["*a", "nothing to repeat"],
  ["a**", "a doubled quantifier"],
  ["a{2}{3}", "a doubled count"],
  ["a{3,2}", "counts out of order"],
  // Features RE2 lacks: the rule passes for them (a known gap).
  ["(?=a)a", "lookahead (unsupported by RE2)"],
  ["(?<=a)b", "lookbehind (unsupported by RE2)"],
  // Patterns from typical programs.
  [String.raw`^[^@\s]+@[^@\s]+\.[^@\s]+$`, "an email shape"],
  [String.raw`^\d{4}-\d{2}-\d{2}$`, "an ISO date"],
  ["^[A-Z]", "starts with a capital"],
  [String.raw`^[a-zA-Z0-9]+$`, "alphanumerics"],
  ["^(abc|ABC)$", "alternation"],
  ["^(?:a|b)+$", "a non-capturing group"],
  ["^a+?$", "a lazy quantifier"],
  ["", "the empty pattern matches everything"],
];

// Random patterns: a few tokens each, from a seeded mulberry32.
let state = seed >>> 0;
const random = () => {
  state = (state + 0x6d2b79f5) >>> 0;
  let t = state;
  t = Math.imul(t ^ (t >>> 15), t | 1);
  t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const B = "\\";
const tokens = ["a", "b", "z", "A", "p", "P", "[", "]", "^", "$", ".", "*", "+", "?", "{", "}", "{2}",
  "{1,3}", "{,2}", "(", ")", "(?:", "(?<n>", "(?i)", "-", "|", ":", "[:alpha:]", "[^", "]]", " ",
  "\u00e9", "\u{1f600}", B + "d", B + "D", B + "s", B + "S", B + "w", B + "W", B + "b", B + "B",
  B + "p", B + "z", B + "A", B + "Q", B + "E", B + "c", B + "cA", B + "0", B + "1", B + "7", B + "8",
  B + "x4", B + "x41", B + "u0041", B + "u00", B + "uD83D", B + "uDE00", B + "k", B + "-", B + "]",
  B + "[", B + "^", B + ".", B + "/", B + "n", B + "t", B + "v", B + "f"];
for (let i = 0; i < randomCount; i++) {
  let p = "";
  for (let n = 1 + Math.floor(random() * 6); n > 0; n--) p += tokens[Math.floor(random() * tokens.length)];
  patterns.push([p, `random ${i + 1} (seed ${seed})`]);
}

// For each pattern: the values upstream rejects ("Invalid format"; every other value passes),
// and whether upstream's RegExp rejects the pattern itself (then every value passes).
const entries = [];
let count = 0;
for (const [pat, why] of patterns) {
  let invalid = false;
  try { new RegExp(pat); } catch { invalid = true; }
  const rejects = [];
  for (const v of values) {
    const msg = builtInValidators.pattern(v, pat);
    if (msg !== undefined && msg !== "Invalid format") throw new Error(`unexpected message ${msg}`);
    if (msg) rejects.push(v);
    count++;
  }
  entries.push(`\t{\n\t\tpattern: ${goString(pat)}, invalid: ${invalid},\n\t\twhy:     ${goString(why)},\n` +
    `\t\trejects: []string{${rejects.map(goString).join(", ")}},\n\t},`);
}

function goString(s) {
  let out = '"';
  for (const ch of s) {
    const c = ch.codePointAt(0);
    if (ch === '"' || ch === "\\") out += "\\" + ch;
    else if (c >= 0x20 && c < 0x7f) out += ch;
    else if (c < 0x10000) out += "\\u" + c.toString(16).padStart(4, "0");
    else out += "\\U" + c.toString(16).padStart(8, "0");
  }
  return out + '"';
}

const out = `// Code generated by testdata/gen-regexp-cases.mjs; DO NOT EDIT.
// Expected results come from upstream's pattern validator under Node ${process.versions.node.split(".")[0]},
// with ${randomCount} random patterns from seed ${seed}. Rerun: go generate ./internal/lang

package lang

// regexpValues are tested against every pattern in regexpCases.
var regexpValues = []string{
${values.map((v) => `\t${goString(v)},`).join("\n")}
}

// regexpCases: a pattern, why it is in the table, whether upstream's RegExp rejects it, and
// the values upstream's pattern rule rejects; it accepts every other value in regexpValues.
var regexpCases = []struct {
	pattern, why string
	invalid      bool
	rejects      []string
}{
${entries.join("\n")}
}
`;
fs.writeFileSync(path.join(here, "../regexp_cases_test.go"), out);
console.log(`seed ${seed}: wrote ${patterns.length} patterns x ${values.length} values (${count} cases)`);
