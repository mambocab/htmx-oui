# 0005: Markdown, code highlighting and prompt generation run upstream JS in goja

Status: Accepted

## Context

Text rendering is everywhere (TextContent, Callout, Steps, cards...). Upstream uses
react-markdown (micromark) with remark-gfm/breaks/emoji/math, rehype-katex, and
react-syntax-highlighter (Prism/refractor) with inline-style themes. A Go reimplementation
(goldmark + a Go highlighter) would diverge on edge cases and on inline styles. Shipping the
pipeline to the browser costs ~2 MB of JS. The system prompt must be byte-identical to
upstream's `generateSystemPrompt` for any options.

## Decision

Bundle upstream's own leaf components and `generateSystemPrompt` and run them server-side in
goja, a pure-Go JS engine. The Go renderers emit surrounding structure and call into JS only for
text. Results are cached by input. Prism languages register lazily on first use; a build step
proves the lazy grammars equal the eager ones, because some languages modify others.

## Consequences

- No client JS for text; exact upstream DOM.
- Larger binary and a cold start for the JS engine; it warms up in the background.
- Each call is a few ms in goja; the cache hides that for unchanged text.
