# 0011: Pane templates for on-demand content (standalone export and instant switches)

Status: Accepted

## Context

Upstream unmounts inactive Tabs content, closed Accordion items and SectionBlock sections
(both libraries), and Table shows one page of rows. ADR 0006 made each switch a round trip:
the browser reports the new state, the server renders the mounted content. That has two costs:

- `render --standalone` exports a file with no server, so those components were dead there (and a
  click posted to `file:///ev`: a failed request and a console error).
- In the daemon every switch waits for the server; a pane whose Markdown is the first text
  render pays the text engine's cold start (hundreds of ms).

Hiding inactive panes in the DOM instead would be a DOM deviation and would mount charts at
zero size (ADR 0006), so the mounted tree must stay upstream's.

## Decision

Render the content a component mounts on demand a second time, into inert
`<template data-oui-pane="key">` elements outside `#root`, and let the behaviors scripts mount
a template on the switch. The pane element carries `data-oui-pane=key`.

- A template renders as a new mount would (`render.Ctx.Pane`, `paneHost`): it reads the
  session (state store, form values, query results, text) but starts with no UI state, writes
  nothing back (field defaults, validation, UI state stay in the pane render), registers its
  handlers in a scratch registry, and has no mount sequence: roots that would carry
  `data-oui-inst` (ADR 0002) carry `data-oui-inst="t"`. Pane renders run after the main tree,
  so they can't change it.
- On a switch, layout.js applies the new state to the component (trigger attributes) and morphs
  the pane element to the template's content through the same idiomorph hooks a server render
  uses (collapsible exit animation and measurement, islands), so it looks like a server
  render arriving. The pane that closes loses its content, as React unmounts it.

**Standalone** (`render --standalone`): every pane gets a template, mounted or not, at any
depth (so re-opening a pane remounts it fresh), and Table renders one template per page.
`body[data-oui-standalone]` tells the scripts there is no server: component state is applied
locally only; every htmx request is cancelled before it is sent. A click, a toggle, a
Select or DatePicker commit, an EditableTable cell or a widget event (ADR 0010) shows the
notice "This is a saved copy of the page, so this control does nothing." instead of failing
silently. Typing, focus, blur, moving a slider and opening a date picker's calendar show no
notice, because the control already responded on the page. An initially
open Modal closes locally (Escape, overlay, close button) and an auto-dismissing Callout
disappears after 3 s, as upstream unmounts them.

**Live daemon**: templates only for panes that are not mounted, one level deep (no templates
inside templates), at most 64 KiB of HTML each (`render.LivePaneLimit`), and only when every
text leaf rendered without waiting for the text engine's cold start. They travel at the end of
each render in `<div id="oui-panes" hidden>`; oui.js moves them into `<head>` before the morph
would insert them (`beforeNodeAdded`), so `#root` stays upstream's DOM. oui.js recognises that
box by its shape (a hidden div, the last child of `#root`, holding only pane templates), not by
its id alone, which a document could also use. On a switch the pane is mounted from its
template at once, then the usual UI report goes to the server, which renders the mount (mark
and sweep, Query on mount, state) and the morph keeps the swapped-in nodes: the browser
morphs, never replaces, between a `data-oui-inst="t"` node and any other, and an island whose
only change is gaining its instance is not re-drawn. A pane without a template (nested, too
big, text engine cold) switches with the round trip as before. Table pages stay a round trip
live.

## Consequences

- Standalone exports switch tabs, accordion items, sections and table pages; things that need
  the runtime (actions, `@Set`, Query/Mutation, form state and validation, Select, DatePicker,
  EditableTable, widget events) send nothing; the ones the person commits show
  the notice.
- Live switches don't wait for the server when a template exists, so the first switch to a
  pane with Markdown no longer pays the text engine's cold start (hundreds of ms). The cost is
  rendering inactive panes on every render: pages with Markdown in inactive panes load a few
  tens of ms slower.
- The live DOM gains `data-oui-pane` attributes on pane elements (dropped by the comparisons
  like every `data-oui-*`), and `<head>` holds the templates.
- Checked by `reference/scripts/interact/standalone.mjs` (exported file vs upstream, no
  requests, no console errors) and `panes.mjs` (with server answers held back: the DOM equals
  upstream's before the answer, and the answer remounts nothing).
