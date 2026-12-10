// Browser bundle for check-textjs.mjs: upstream's leaf components as the browser runs them
// (@openuidev/react-ui's package entry, client React, effects included).
import React from "react";
import { createRoot } from "react-dom/client";
import {
  CardSourceProvider, CodeBlock, InlineHeader, InlineMarkdownRenderer, MarkDownRenderer,
  TextBlockView, TextContentWrapper, ThemeProvider,
} from "@openuidev/react-ui";
import { oneLight, vscDarkPlus } from "react-syntax-highlighter/dist/esm/styles/prism/index.js";

const themes = { oneLight, vscDarkPlus };
const CodeBlockLeaf = ({ theme, ...p }) => React.createElement(CodeBlock, { ...p, theme: theme === undefined ? undefined : themes[theme] });
const leaves = { MarkDownRenderer, InlineMarkdownRenderer, TextContentWrapper, CodeBlock: CodeBlockLeaf, InlineHeader, TextBlockView };

window.__Leaves = {
  render(container, name, props, env) {
    env = env || {};
    let el = React.createElement(leaves[name], props);
    if (env.sources) el = React.createElement(CardSourceProvider, { sources: env.sources }, el);
    if (env.mode === "dark") el = React.createElement(ThemeProvider, { mode: "dark" }, el);
    const root = createRoot(container);
    root.render(el);
    return root;
  },
};
