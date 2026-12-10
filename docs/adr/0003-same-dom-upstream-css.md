# 0003: Emit upstream's DOM, serve upstream's CSS verbatim

Status: Accepted

## Context

"Any appearance deviation is a bug." Upstream styling is ~14k lines of SCSS compiled into
`@openuidev/react-ui/dist/styles/index.css`, keyed on class names and Radix `data-*` attributes.

## Decision

- Serve upstream's compiled CSS byte for byte (MIT, attribution in NOTICE).
- Each component's Go renderer emits the same elements, classes, attributes and inline styles as
  the upstream React component does after mounting in a browser.
- The fidelity oracle is the upstream React Renderer running in Chromium (reference/): it writes
  the post-mount DOM and a screenshot for a program. React SSR is not the oracle, because effects
  (measurement, portals) don't run in SSR.
- Tests diff normalized DOM per component and pixel-diff screenshots for layout-sensitive ones.
- Upstream versions are pinned in assets/upstream/VERSIONS.json; regenerating assets is a script.

## Consequences

Upgrading upstream means regenerating assets and re-running fidelity tests; diffs show exactly
which renderers need changes.
