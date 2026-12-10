// Package jsassets embeds the JavaScript text pipeline (upstream's markdown, syntax highlighting,
// math and system-prompt code) that internal/textjs runs in goja.
//
// ssr.js is generated: cd reference && npm run build:ssr (scripts/build-ssr.mjs).
package jsassets

import _ "embed"

// SSR is the bundle; evaluating it defines globalThis.__ssr (see reference/src/ssr-entry.jsx).
//
//go:embed ssr.js
var SSR string
