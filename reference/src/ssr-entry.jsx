// Server-side text pipeline, run by htmx-oui inside an embedded JS engine (goja); see
// internal/textjs. It renders upstream's own leaf components with React's static renderer so
// markdown, syntax highlighting, math and citations produce exactly upstream's DOM, and
// htmx-oui's Go renderer emits all surrounding structure itself.
//
// The components come from @openuidev/react-ui's per-module ESM build (dist/components, imported
// by path: the package's bundled entries run chart/calendar setup at load that needs Intl and
// costs startup; same sources and version as the genui-lib entry the browser uses).
// build-ssr.mjs applies two load-time patches so the static render equals the browser's settled
// DOM (both asserted at build time):
//   - TextContentWrapper starts with rehype-katex loaded (the browser imports it in an effect
//     and re-renders with KaTeX right after mount);
//   - IconWrapper's icon cache starts with lucide's "globe" (the only IconWrapper icon inside
//     these leaves, used by Citation; the browser loads it in an effect).
import React from "react";
import { renderToStaticMarkup } from "react-dom/server.browser";
import { CardSourceProvider } from "../node_modules/@openuidev/react-ui/dist/components/Sources/SourceContext.js";
import { CodeBlock } from "../node_modules/@openuidev/react-ui/dist/components/CodeBlock/index.js";
import { InlineHeader } from "../node_modules/@openuidev/react-ui/dist/components/InlineHeader/index.js";
import { InlineMarkdownRenderer } from "../node_modules/@openuidev/react-ui/dist/components/InlineMarkdownRenderer/index.js";
import { MarkDownRenderer } from "../node_modules/@openuidev/react-ui/dist/components/MarkDownRenderer/index.js";
import { TextBlockView } from "../node_modules/@openuidev/react-ui/dist/components/TextBlock/index.js";
import { TextContentWrapper } from "../node_modules/@openuidev/react-ui/dist/components/TextContentWrapper/index.js";
import { ThemeContext, defaultDarkTheme } from "@openuidev/react-components/theme";
import { oneLight, vscDarkPlus } from "react-syntax-highlighter/dist/cjs/styles/prism/index.js";
import { generateSystemPrompt } from "@openuidev/lang-core";

const themes = { oneLight, vscDarkPlus };

// CodeBlock's `theme` prop is an object of styles; accept upstream's theme names instead.
// Omitted → CodeBlock's own default (vscDarkPlus), as the genui CodeBlock component renders it.
// MarkDownRenderer passes oneLight (light mode) / vscDarkPlus (dark mode) itself.
function CodeBlockLeaf({ theme, ...props }) {
  if (theme !== undefined && !themes[theme]) throw new Error("unknown CodeBlock theme " + theme);
  return React.createElement(CodeBlock, { ...props, theme: theme === undefined ? undefined : themes[theme] });
}

const leaves = {
  // {textMarkdown, variant?: "clear"|"card"|"sunk", className?}
  MarkDownRenderer,
  // {content, className?}
  InlineMarkdownRenderer,
  // {textMarkdown, header?: {heading, description?}, variant?, className?}
  TextContentWrapper,
  // {language, codeString, theme?: "oneLight"|"vscDarkPlus"}
  CodeBlock: CodeBlockLeaf,
  // {heading?, description?, className?}
  InlineHeader,
  // {primary, secondary?, tertiary?, variant?, type?, size?, align?, secondaryMaxLines?, secondaryTone?, className?}
  TextBlockView,
};

/**
 * Renders leaf `name` with `props` (JSON). `ctxJSON` (optional JSON) sets the surrounding React
 * context: {mode?: "light"|"dark", sources?: [{title, sourceName, url?}]} — sources back inline
 * [n] citations as the chat library's Card provides them (CardSourceProvider).
 */
function render(name, propsJSON, ctxJSON) {
  const leaf = Object.prototype.hasOwnProperty.call(leaves, name) ? leaves[name] : null;
  if (!leaf) throw new Error("unknown leaf " + name);
  const ctx = ctxJSON ? JSON.parse(ctxJSON) : {};
  let el = React.createElement(leaf, JSON.parse(propsJSON));
  if (ctx.sources) el = React.createElement(CardSourceProvider, { sources: ctx.sources }, el);
  if (ctx.mode && ctx.mode !== "light") {
    if (ctx.mode !== "dark") throw new Error("unknown mode " + ctx.mode);
    el = React.createElement(ThemeContext.Provider, { value: { theme: defaultDarkTheme, mode: "dark", portalThemeClassName: "" } }, el);
  }
  return stripResourceHints(renderToStaticMarkup(el));
}

// React's server renderer emits <link rel="preload" as="image"> hints for <img> elements ahead of
// the markup (resources it would hoist into <head>). The browser's client render has no such
// elements, so drop them. Content can't produce a <link> element: markdown's raw HTML is escaped.
function stripResourceHints(html) {
  return html.replace(/^(?:<link rel="preload"[^>]*\/>)+/, "");
}

globalThis.__ssr = {
  leaves: Object.keys(leaves),
  render,
  /** Runs the syntax highlighter's one-time setup (Prism languages that add hooks); see prism-lazy.js. */
  prime() {
    render("CodeBlock", JSON.stringify({ language: "txt", codeString: "" }));
  },
  /** generateSystemPrompt({library: spec, promptOptions}), as gen-assets.mjs calls it. */
  prompt(specJSON, promptOptionsJSON) {
    const spec = { library: JSON.parse(specJSON) };
    if (promptOptionsJSON) spec.promptOptions = JSON.parse(promptOptionsJSON);
    return generateSystemPrompt(spec);
  },
};
