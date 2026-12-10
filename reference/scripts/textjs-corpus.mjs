// Corpus for internal/textjs fixtures and the browser fidelity check (check-textjs.mjs).
// Each case: {id, leaf, props, env?: {mode?, sources?}}.
const sources = [
  { title: "Prism docs", sourceName: "prismjs.com", url: "https://prismjs.com/docs" },
  { title: "KaTeX", sourceName: "katex.org", url: "https://katex.org/" },
  { title: "No URL source", sourceName: "Internal wiki" },
];

const md = {
  basics: "# Heading 1\n\n## Heading 2\n\n### Heading 3\n\nSome *emphasis*, **strong**, ***both***, `inline code` and a [link](https://example.com \"Title\").\n\n> A blockquote\n> spanning lines\n\n---\n\n1. one\n2. two\n   - nested *a*\n   - nested b\n\n![alt text](https://example.com/img.png)",
  gfmTable: "| Name | Qty | Price |\n|:-----|:---:|------:|\n| Apple | 3 | $1.20 |\n| **Banana** | `12` | $0.50 |\n| [Cherry](https://c.example) | 7 | |",
  taskList: "- [x] done task\n- [ ] open task\n- plain item\n\n~~struck~~ and ~single tilde~ and ~$886K approx",
  autolinks: "Visit www.example.com or https://example.org/path?q=1 and mail me@example.com.\n\nFootnote ref[^1].\n\n[^1]: The note.",
  emoji: "Shortcodes :smile: :rocket: :+1: stay as written; unicode 😀 🚀 stays.",
  mathInline: "Euler: $$e^{i\\pi} + 1 = 0$$ inline, single dollars $x^2$ stay text, and $5 vs $10.",
  mathBlock: "Block:\n\n$$\n\\int_0^\\infty e^{-x^2}\\,dx = \\frac{\\sqrt{\\pi}}{2}\n$$\n\nMatrix:\n\n$$\n\\begin{pmatrix} a & b \\\\ c & d \\end{pmatrix} \\quad \\text{and} \\quad \\sum_{n=1}^{N} n^2\n$$",
  mathError: "Bad: $$\\frac{1}{$$ and $$\\unknowncommand{x}$$ done.",
  codeJs: "```js\nconst name = `world`;\nconst css = css`color: ${c};`;\nconst html = html`<b>${name}</b>`;\n/** @param {string} a */\nfunction greet(a) { return `Hello ${a}!`; }\n```",
  codeTsx: "```tsx\nimport React from \"react\";\ntype P = { n: number };\nexport const C = ({ n }: P) => <div className=\"x\" onClick={() => go(n)}>{n > 1 ? `${n} items` : \"one\"}</div>;\n```",
  codePy: "```python\n@decorator\ndef fib(n: int) -> int:\n    \"\"\"Docstring.\"\"\"\n    return n if n < 2 else fib(n - 1) + fib(n - 2)  # recursion\nprint(f\"{fib(10)=}\")\n```",
  codeMisc: "```go\npackage main\n\nfunc main() { fmt.Println(\"hi\") }\n```\n\n```rust\nfn main() { let v: Vec<i32> = vec![1, 2]; println!(\"{:?}\", v); }\n```\n\n```bash\nfor f in *.txt; do echo \"$f\" | wc -c; done\n```\n\n```json\n{\"a\": [1, true, null], \"b\": \"c\"}\n```\n\n```sql\nSELECT id, name FROM users WHERE age > 21 ORDER BY name;\n```\n\n```yaml\nkey: value\nlist:\n  - a\n```\n\n```css\n.a > .b:hover { color: #fff !important; }\n```\n\n```html\n<!doctype html>\n<p class=\"x\">Hi &amp; bye<script>let a = 1;</script></p>\n```",
  codeOther: "```\nno language\n  indented\n```\n\n```text\nplain text\n```\n\n```notalanguage\nfoo(bar)\n```\n\n```c++\nint main() {}\n```\n\n    indented code block\n    second line\n\n```markdown\n# Title\n\n```js\nlet x = 1;\n```\n```",
  rawHtml: "Inline <b>bold html</b> and <span style=\"color:red\">span</span>.\n\n<div class=\"block\">\n  <script>alert(1)</script>\n</div>\n\n<!-- comment -->\n\nEntities: &amp; &copy; &#169; &lt;tag&gt;",
  links: "[relative](/docs), [anchor](#top), [mailto](mailto:a@b.c), [js](javascript:alert(1)), [data](data:text/html,x), <https://auto.example>",
  breaks: "line one\nline two\n\nhard break with spaces  \nnext\n\ntrailing backslash\\\nafter",
  citations: "Prism highlights code [1]. KaTeX renders math [2][3]. Both [1] [2] here. Out of range [9]. Not a citation [a].",
  unicode: "Ünïcödé — “quotes” ‘single’ … ½ → ∞; RTL: مرحبا; CJK: 你好世界",
  nested: "- **Bold item** with `code`\n  1. sub *one*\n  2. sub two\n     > quote in list\n- item with ```inline``` triple\n\nText after list.",
};

const cases = [];
const add = (id, leaf, props, env) => cases.push(env ? { id, leaf, props, env } : { id, leaf, props });

for (const [k, v] of Object.entries(md)) {
  add(`TextContentWrapper/${k}`, "TextContentWrapper", { textMarkdown: v });
  add(`MarkDownRenderer/${k}`, "MarkDownRenderer", { textMarkdown: v });
}
add("TextContentWrapper/citations+sources", "TextContentWrapper", { textMarkdown: md.citations }, { sources });
add("TextContentWrapper/header", "TextContentWrapper", { textMarkdown: "Body **text**.", header: { heading: "Head *it*", description: "Desc `x`" } });
add("TextContentWrapper/empty", "TextContentWrapper", { textMarkdown: "" });
add("TextContentWrapper/dark", "TextContentWrapper", { textMarkdown: md.codePy + "\n\n" + md.mathInline }, { mode: "dark" });
for (const variant of ["clear", "card", "sunk"]) add(`MarkDownRenderer/variant-${variant}`, "MarkDownRenderer", { textMarkdown: "Variant **" + variant + "**", variant });
add("MarkDownRenderer/dark", "MarkDownRenderer", { textMarkdown: md.codeJs }, { mode: "dark" });
add("MarkDownRenderer/empty", "MarkDownRenderer", { textMarkdown: "" });

const inline = {
  plain: "Just text",
  marks: "**Bold** _em_ `code` [link](https://x.example) ~~gone~~",
  blocks: "# Heading\n\n- a\n- b\n\n1. c\n\nPara two",
  citations: "Claim [1][2] end",
  html: "<b>x</b> & <i>y</i>",
  math: "$$x^2$$ stays",
  breaks: "a\nb",
  table: "| a | b |\n|---|---|\n| 1 | 2 |",
};
for (const [k, v] of Object.entries(inline)) add(`InlineMarkdownRenderer/${k}`, "InlineMarkdownRenderer", { content: v });
add("InlineMarkdownRenderer/className", "InlineMarkdownRenderer", { content: "x", className: "openui-text-block__primary" });
add("InlineMarkdownRenderer/empty", "InlineMarkdownRenderer", { content: "" });
add("InlineMarkdownRenderer/citations+sources", "InlineMarkdownRenderer", { content: inline.citations }, { sources });

const code = {
  javascript: "const a = `x${1}`;\nconst s = css`a { color: red; }`;\n// c\nclass A extends B { #p = 1; async *g() { yield await 1; } }",
  js: "let re = /ab+c/gi; const o = { a: 1, 'b': [2, 3] };",
  typescript: "interface A<T> { x: T; y?: readonly string[] }\nenum E { A = 1 }\nconst f = <T,>(a: T): T => a as T;",
  tsx: "const el = <Foo bar={`${x}`} {...rest}>text {cond && <b>y</b>}</Foo>;",
  jsx: "function App() { return <div style={{ color: 'red' }}>Hi {name}</div>; }",
  python: "import os\nclass A(B):\n    def __init__(self, x=1, *a, **k):\n        self.x = x  # comment\n        return f'{x!r}'\n",
  go: "func (s *S) Do(ctx context.Context) (int, error) {\n\tdefer s.mu.Unlock()\n\treturn 0, nil\n}",
  rust: "#[derive(Debug)]\nstruct P<'a> { s: &'a str }\nimpl P<'_> { fn n(&self) -> usize { self.s.len() } }",
  java: "public class A { @Override public String toString() { return \"A\" + 1L; } }",
  c: "#include <stdio.h>\nint main(void) { printf(\"%d\\n\", 1); return 0; }",
  cpp: "template <typename T> auto f(T&& t) -> decltype(t) { return std::forward<T>(t); }",
  csharp: "public record P(string N) { public int Len => N?.Length ?? 0; }",
  bash: "#!/bin/bash\nif [[ -f \"$1\" ]]; then echo ${VAR:-default} | grep -E '^a'; fi",
  shell: "$ ls -la\n$ export A=1",
  json: "{\n  \"a\": [1, 2.5e3, true, null],\n  \"b\": {\"c\": \"d\"}\n}",
  yaml: "a: 1\nb:\n  - x: \"y\"\n    z: [1, 2]\n# comment\nanchors: &a\n  k: v",
  sql: "WITH t AS (SELECT * FROM x) SELECT COUNT(*) AS n FROM t WHERE a LIKE '%b%';",
  html: "<!DOCTYPE html><html><head><style>p{color:red}</style><script>var x=1;</script></head><body onload=\"go()\">&amp;</body></html>",
  markup: "<svg viewBox=\"0 0 1 1\"><path d=\"M0 0\"/></svg>",
  xml: "<?xml version=\"1.0\"?><root a=\"1\"><![CDATA[x]]></root>",
  css: "@media (max-width: 600px) { .a::before { content: '\\201C'; width: calc(100% - 2px); } }",
  scss: "$c: red; .a { &:hover { color: darken($c, 10%); } @include m; }",
  markdown: "# T\n\n```python\nprint(1)\n```\n\n```js\nlet a = 1;\n```\n\n*a* **b**",
  php: "<?php\nnamespace A;\nfunction f(array $a): ?int { return $a['x'] ?? null; }\n?>\n<p><?= $x ?></p>",
  ruby: "class A < B\n  def m(a, *b) = a.map { |x| x * 2 }\nend",
  kotlin: "data class P(val n: String) { fun l() = n.length }",
  swift: "struct P { let n: String; var l: Int { n.count } }",
  graphql: "query Q($id: ID!) { user(id: $id) { name ...F } }",
  dockerfile: "FROM node:20\nRUN npm ci && npm run build\nCMD [\"node\", \"x.js\"]",
  diff: "--- a\n+++ b\n@@ -1 +1 @@\n-old\n+new",
  latex: "\\documentclass{article}\\begin{document}$x^2$\\end{document}",
  haskell: "main :: IO ()\nmain = mapM_ print [x * 2 | x <- [1..3]]",
  lua: "local t = { a = 1 }\nfor k, v in pairs(t) do print(k, v) end",
  r: "x <- c(1, 2, 3)\nmean(x[x > 1])",
  powershell: "Get-ChildItem | Where-Object { $_.Length -gt 1KB }",
  toml: "[a]\nb = \"c\"\nd = [1, 2]",
  ini: "[s]\nk=v ; c",
  vue: "<template><div>{{ x }}</div></template>",
  text: "plain text <b>not html</b>",
  unknownlang: "foo(bar) // not highlighted",
  "": "empty language",
};
for (const [lang, src] of Object.entries(code)) {
  add(`CodeBlock/${lang || "empty"}`, "CodeBlock", { language: lang, codeString: src });
}
add("CodeBlock/oneLight-tsx", "CodeBlock", { language: "tsx", codeString: code.tsx, theme: "oneLight" });
add("CodeBlock/oneLight-python", "CodeBlock", { language: "python", codeString: code.python, theme: "oneLight" });
add("CodeBlock/vscDarkPlus-js", "CodeBlock", { language: "js", codeString: code.js, theme: "vscDarkPlus" });

add("InlineHeader/both", "InlineHeader", { heading: "Heading **bold**", description: "Description with `code`" });
add("InlineHeader/heading", "InlineHeader", { heading: "Only heading" });
add("InlineHeader/none", "InlineHeader", {});
add("TextBlockView/default", "TextBlockView", { primary: "Primary **b**", secondary: "Secondary", tertiary: "Tertiary" });
add("TextBlockView/clamp", "TextBlockView", { primary: "P", secondary: "Clamped `s`", variant: "text-subtext", size: "xs", secondaryMaxLines: 2, secondaryTone: "positive" });

export default cases;
