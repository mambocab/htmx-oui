// Writes ../eval_cases_test.go: programs evaluated by upstream's evaluateRoot
// (@openuidev/lang-core, with the default library and no tools, as lang-diff's eval mode runs
// it), for TestEvalMatchesUpstream. The cases are the builtin and @Each lines of
// reference/scripts/lang-diff/expressions.txt, plus the hand-written ones below: @First and
// @Last of empty lists, @Round with decimals and halves, the sign of zero from @Round, @Min and
// @Max, @Sort with ties, every @Filter operator, @Sum/@Avg/@Min/@Max, and @Each nested, with a
// loop variable that shadows a statement, and building action buttons.
//
// Usage, from the repository root (needs reference/node_modules):
//   node internal/lang/testdata/gen-eval-cases.mjs
// or `go generate ./internal/lang`. The output depends only on the inputs, so a rerun gives the
// same file.
import { createRequire } from "node:module";
import fs from "node:fs";
import path from "node:path";

const here = path.dirname(new URL(import.meta.url).pathname);
const repoRoot = path.resolve(here, "../../..");
const require = createRequire(path.join(repoRoot, "reference/"));
const core = require("@openuidev/lang-core");
const lib = require("@openuidev/react-ui/genui-lib").openuiLibrary;
const schema = lib.toJSONSchema();
const warn = console.warn;
console.warn = (...a) => { if (!String(a[0]).startsWith("[openui] Unexpected unmapped Comp node")) warn(...a); };

// The same evaluation as lang-diff.mjs's eval mode.
function upstreamEval(src) {
  const r = core.createParser(schema, lib.root).parse(src);
  const store = core.createStore();
  store.initialize(r.stateDeclarations ?? {}, {});
  const unwrap = (v) => (v && typeof v === "object" && !Array.isArray(v) && "value" in v ? v.value : v);
  const errors = [];
  const queries = new Map((r.queryStatements ?? []).map((q) => [q.statementId, q]));
  const ctx = {
    getState: (n) => unwrap(store.get(n)),
    resolveRef: (n) => {
      const q = queries.get(n);
      return q && q.defaultsAST ? core.evaluate(q.defaultsAST, ctx) : null;
    },
    functions: {},
    actions: schema.actions,
  };
  const root = core.evaluateRoot(r, { ctx, library: lib, store, errors });
  return { root, errors: errors.map((e) => ({ code: e.code, message: e.message, statementId: e.statementId, component: e.component, path: e.path })) };
}

const prelude = '$s = 5\n$obj = {label: "L", n: 1}\n$arr = [1,2]\n$wrapped = {value: 7, label: "seven"}\n$str = "hello"\n';
const expr = (e) => prelude + `root = Stack([TextContent(${e})])`;

const builtinLine = /@(Count|Sum|Avg|Min|Max|First|Last|Round|Abs|Floor|Ceil|Filter|Sort|Each)\(/;
const fromLangDiff = fs.readFileSync(path.join(repoRoot, "reference/scripts/lang-diff/expressions.txt"), "utf8")
  .split("\n").filter((l) => builtinLine.test(l)).map((e) => [e, expr(e)]);

// [name, program]. A string that starts with "root" or "$" is a whole program; anything else is
// an expression shown in a TextContent.
const hand = [
  // @First/@Last of an empty or missing list (builtin_funcs.go guards).
  "@First([])", "@First(null)", "@Last([])", "@First([[]])", "@Count(@First([]))",
  // @Round: decimals, halves (Math.round rounds them up), negative zero.
  "@Round(2.345, 2)", "@Round(2.5)", "@Round(-2.5)", "@Round(0.5)", "@Round(-0.5)", "@Round(-0.4)",
  "@Round(1.45, 1)", "@Round(-1.45, 1)", "@Round(1234.5, -1)", "@Round(1235, -1)", "@Round(0.49999999999999994)",
  "@Round(4503599627370495.5)", "@Round(-4503599627370495.5)", "@Round([1.25, -1.25, \"2.5\"], 1)",
  "@Round(1.5, \"1\")", "@Round(1.55, 1.5)", "@Round(12345, -4)", "@Round(123456, -5)", "@Round(1.5e26, -26)",
  "@Round(2.5e-21, 21)", "@Round(15, -1)", "@Round(150, -2)", "@Round(0.000123456, 4)", "@Round(1.23456e-17, 17)", "@Round(\"x\")", "@Round(1e21)", "@Round(-1e-7)",
  // 1 / x shows the sign of a zero: "-Infinity" for -0.
  "\"\" + 1 / @Round(-0.4)", "\"\" + 1 / @Round(-0.5)", "\"\" + 1 / @Round(0.4)", "\"\" + 1 / @Round(-0)",
  "\"\" + 1 / @Round(-0.04, 1)", "\"\" + 1 / @Round([-0.2], 0)[0]",
  "\"\" + 1 / @Min([0, -0])", "\"\" + 1 / @Min([-0, 0])", "\"\" + 1 / @Max([0, -0])", "\"\" + 1 / @Max([-0, 0])",
  "\"\" + 1 / @Min([-0])", "\"\" + 1 / @Sum([-0])", "\"\" + 1 / @Floor(-0.5)", "\"\" + 1 / @Ceil(-0.5)",
  // @Sum, @Avg, @Min, @Max.
  "@Sum([0.1, 0.2])", "@Sum([\"1\", \"2\", \"x\"])", "@Sum([[1], [2]])", "@Sum(\"12\")", "@Avg([1, 2, 4])", "@Avg(null)",
  "@Min([2, \"1\", 3])", "@Max([2, \"10\", 3])", "@Min([1, \"x\"])", "@Max([null, -1])", "@Min([true, 2])",
  "@Max([-3, -1, -2])", "@Min([5])", "@Max(\"12\")", "@Min([[3], 1])",
  // @Sort: stable on ties, in both directions; mixed keys.
  "@Sort([{a:1,i:0},{a:0,i:1},{a:1,i:2},{a:0,i:3}], \"a\")",
  "@Sort([{a:1,i:0},{a:0,i:1},{a:1,i:2},{a:0,i:3}], \"a\", \"desc\")",
  "@Sort([{a:\"x\",i:0},{a:\"X\",i:1},{a:\"x\",i:2},{a:\"X\",i:3}], \"a\")",
  "@Sort([{a:null,i:0},{i:1},{a:\"\",i:2},{a:0,i:3}], \"a\")",
  "@Sort([{a:\"b\",i:0},{a:1,i:1},{a:\"a\",i:2},{a:\"2\",i:3}], \"a\")",
  "@Sort([{a:\"b\",i:0},{a:1,i:1},{a:\"a\",i:2},{a:\"2\",i:3}], \"a\", \"desc\")",
  "@Sort([{a:{b:2}},{a:{b:1}}], \"a.b\")", "@Sort([3,1,2], \"\", \"desc\")", "@Sort([3,1,2], null, \"DESC\")",
  "@Sort([{a:\"1e3\"},{a:\"999\"},{a:\" 5 \"}], \"a\")",
  // @Filter: every operator, on numbers, strings and missing fields.
  "@Filter([{a:1},{a:2},{a:3}], \"a\", \"<\", 2)", "@Filter([{a:1},{a:2},{a:3}], \"a\", \">\", \"1\")",
  "@Filter([{a:\"b\"},{a:\"a\"}], \"a\", \">\", \"a\")", "@Filter([{a:\"b\"},{a:\"a\"}], \"a\", \"<\", \"b\")",
  "@Filter([{a:1},{a:null},{}], \"a\", \"!=\", null)", "@Filter([{a:1},{a:null},{}], \"a\", \"==\", null)",
  "@Filter([{a:0},{a:\"\"},{a:false}], \"a\", \"==\", 0)", "@Filter([{a:123},{a:\"x1\"}], \"a\", \"contains\", 1)",
  "@Filter([{a:[1,2]},{a:\"12\"}], \"a\", \"contains\", \"1\")", "@Filter([{a:1},{a:2}], \"a\")",
  "@Filter([{a:1},{a:2}], \"a\", null, 2)", "@Filter([{a:1},{a:2}], \"a\", \">=\", null)",
  "@Filter([{a:\"x\"},{a:2}], \"a\", \"<=\", \"x\")", "@Filter([{a:{b:\"q\"}},{a:{}}], \"a.b\", \"contains\", \"\")",
  // @Each.
  "@Each([1,2], \"i\", @Each([\"a\",\"b\"], \"j\", j + i))",
  "@Each([[1,2],[3]], \"row\", @Each(row, \"x\", x * 10))",
  "@Each([1,2], \"i\", @Each([10], \"i\", i))",
  "@Each([{n:\"a\"},{n:\"b\"}], \"r\", r.n + $str)",
  "@Each([1,2,3], \"i\", i > 1 ? \"big\" : \"small\")",
  "@Each($arr, \"v\", $s + v)",
  "@Each([1], \"i\", [i, [i]])",
  ["each shadowing a statement", "root = Stack([TextContent(@Each([1,2], \"n\", n * 10)), TextContent(n)])\nn = 7"],
  ["each reading a statement", "root = Stack([TextContent(@Each([1,2], \"i\", i + k))])\nk = 100"],
  ["each building buttons", "$sel = \"\"\nroot = Stack(@Each([\"a\",\"b\"], \"t\", Button(\"Pick \" + t, Action([@Set($sel, t), @ToAssistant(\"picked \" + t)]))))"],
  ["each building nested buttons", "$sel = 0\nroot = Stack(@Each([{id:1, tags:[\"x\"]},{id:2, tags:[\"y\",\"z\"]}], \"row\", Stack(@Each(row.tags, \"tag\", Button(tag, Action([@Set($sel, row.id), @ToAssistant(tag + row.id)]))))))"],
  ["each buttons with member access", "$sel = null\nroot = Stack(@Each([{id:1, o:{k:\"p\"}}], \"r\", Button(r.o.k, Action([@Set($sel, r.o), @ToAssistant(\"x\" + r.o.k)]))))"],
  ["each statement template", "root = Stack(@Each([1,2], \"i\", Card([TextContent(\"#\" + i), TextContent(i * i)])))"],
];

const entries = [];
for (const [name, src] of fromLangDiff) entries.push({ name, src });
for (const h of hand) {
  if (typeof h === "string") entries.push({ name: h, src: expr(h) });
  else entries.push({ name: h[0], src: h[1] });
}

function goString(s) {
  let out = '"';
  for (const ch of s) {
    const c = ch.codePointAt(0);
    if (ch === '"' || ch === "\\") out += "\\" + ch;
    else if (ch === "\n") out += "\\n";
    else if (c >= 0x20 && c < 0x7f) out += ch;
    else if (c < 0x10000) out += "\\u" + c.toString(16).padStart(4, "0");
    else out += "\\U" + c.toString(16).padStart(8, "0");
  }
  return out + '"';
}

// A Go raw string where the text allows one (one line, so that gofmt keeps the fields aligned).
const goLit = (s, lines = false) => ((lines ? /^[\x20-\x7e\n]*$/ : /^[\x20-\x7e]*$/).test(s) && !s.includes("`") ? "`" + s + "`" : goString(s));

const rows = entries.map(({ name, src }) => {
  const want = JSON.stringify(upstreamEval(src));
  const program = src.startsWith(prelude) ? `evalPrelude + ${goLit(src.slice(prelude.length))}` : goLit(src);
  return `\t{\n\t\tname: ${goString(name)},\n\t\tsrc:  ${program},\n\t\twant: ${goLit(want)},\n\t},`;
});
const out = `// Code generated by testdata/gen-eval-cases.mjs; DO NOT EDIT.
// Expected results come from upstream's evaluateRoot. Rerun: go generate ./internal/lang

package lang

// evalPrelude declares the state that the expression cases read.
const evalPrelude = ${goLit(prelude, true)}

// evalCases: a program and upstream's evaluation of it ({root, errors}, as JSON).
var evalCases = []struct{ name, src, want string }{
${rows.join("\n")}
}
`;
fs.writeFileSync(path.join(here, "../eval_cases_test.go"), out);
console.log(`wrote ${entries.length} cases`);
