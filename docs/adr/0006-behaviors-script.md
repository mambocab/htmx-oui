# 0006: First-party behaviors scripts

Status: Accepted

## Context

Upstream's interactive components are built on Radix primitives (Select, Dialog, Tabs,
Accordion, Slider, Switch, Checkbox, Radio, Tooltip), react-day-picker and tanstack-table. The
CSS targets Radix's `data-state`, `data-orientation` etc. Native `<details>`, `<dialog>` or the
popover API would change DOM, ARIA, keyboard behavior and therefore styling.

## Decision

The server renders the DOM upstream has after mount. Small first-party scripts reproduce Radix's
keyboard and focus model, measured styles (indicator positions, collapsible sizes, scroll
masks), portals and client-local state: `oui.js` (core) plus one behavior script per component
group under `assets/js/behaviors/`, served concatenated as `oui-behaviors.js` and registered
with `OUI.behavior(selector, init)`. They talk to the server only through htmx requests
(`OUI.send`). State that upstream keeps in React and that decides what is mounted (selected
tab, open accordion item, table page) is reported to the server, which renders the mounted
content (one localhost round trip; ADR 0002).

## Consequences

- No framework on the page for these components. Charts are the exception (ADR 0004).
- Upstream unmounts inactive content, so the client doesn't have it in the DOM. Hiding inactive
  panes instead would be a DOM deviation and would mount charts at zero size. Since ADR 0011
  the server also sends that content as inert templates, which the scripts mount on the switch
  (instantly in the daemon, and in `render --standalone` exports, which have no server);
  without a template a switch costs a localhost round trip.
