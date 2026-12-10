// Test-only stand-in for charts-src/lib/{runtime,react,react-dom,jsx-runtime}.js:
// the real React 19 / ReactDOM, so the differential harness (../charts-diff.mjs)
// can run the very same chart sources on React and on runtime.js.
import React from "react";
export * from "react";
export { createPortal, flushSync } from "react-dom";
export { jsx, jsxs, jsx as jsxDEV } from "react/jsx-runtime";
export default React;
