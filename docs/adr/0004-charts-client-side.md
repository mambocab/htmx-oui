# 0004: Charts render client-side, from upstream's own chart source

Status: Accepted

## Context

Upstream charts are custom React + d3 (not recharts). They size from a ResizeObserver, measure
label text with canvas `measureText` (re-measured after fonts load), measure legend height, and
show hover/portal tooltips with springs and a legend store. The server can't know any of these.

## Decision

Run upstream's own chart components (`@openuidev/react-ui` 0.20.3, TypeScript stripped, not
rewritten) in the browser on a small React-compatible runtime (`assets/js/charts-src/lib/runtime.js`)
plus small stand-ins for zustand, Radix tooltip and floating-ui's React binding. The server emits
an island `<div data-oui-island="chart" data-oui-props=...>`; morphs never touch its inside and
forward prop changes so hover, spring and legend state survive updates. When a render removes
an island, charts.js unmounts its tree, so effects clean up and listeners go. `charts.js` (about 200 KB minified, 70 KB gzip) loads only on pages with charts.

Rejected: a hand port of the charts to plain JS with d3. Nine charts that measure the page
would diverge from upstream far more than its own source run on a small runtime.

## Consequences

- Charts match upstream's DOM and pixels on load, hover, leave, click and resize
  (`npm run fidelity:charts` in `reference/`, over `testdata/fidelity/charts`).
- Charts are the largest piece of client JS, against "as little JS as possible". Matching
  measured layout and interactions requires it.
- The runtime and stand-ins re-implement React and Radix semantics, so they can differ from
  them. `npm run diff:charts` builds the same chart sources against real React 19 and, after
  every interaction step, compares DOM, node identity, callbacks, errors and listeners left
  after unmount; a second suite compares hook, ref, reconciliation and event semantics.
  Deliberate gaps, each unused by the charts: DOM is patched during render rather
  than in a mutation phase (only visible to a component reading the DOM while rendering); no
  error boundaries, Suspense, transitions or lane-level update skipping (React 19 renders
  Sync, Continuous and Default updates as one batch anyway); enter/leave treat the page around
  an island as part of the React tree, as upstream's page is (real React on a page where
  `<body>` is a portal container fires a second onMouseEnter when the pointer comes from
  `<body>`).
- If the differential test keeps finding bugs, ship real React for chart pages (about 45 KB
  gzip more) instead of growing the runtime.
