# 0002: Server-side runtime with HTMX round trips

Status: Accepted

## Context

Upstream runs the OpenUI Lang runtime (state store, queries, actions, validation) in the browser
in React. We want HTML + CSS + HTMX with as little JS as possible.

## Decision

The Go server parses, evaluates and renders. Each page view gets a runtime session holding the
state store, form state and query results. Inputs and clicks post to the server, which applies
the action plan (spec 6.3), re-evaluates, and returns HTML that is morphed into the page
(idiomorph).

Rules:

- Serialize posts per session (`hx-sync` queue) and stamp a monotonic version on every request
  and response; drop stale responses. Never overwrite the focused input's value or break IME
  composition. A field edit counts as unacknowledged from the moment it is queued until it is
  answered or superseded, and a render that lands meanwhile doesn't reset the field. An edit
  whose request doesn't reach the server stays unacknowledged and is sent again (with
  backoff, and at once when the connection is back), so the server ends with the typed value.
- Stamp every event with the source generation of the render it came from (the program text
  version, bumped on each change). An action-triggering event (click, action, keydown...) from
  an older generation, or with none, is dropped: the handler id is a tree path, and after a
  file edit the path may hold another component. Field edits from an older generation apply
  only while the component at the path is the same field (type, form, name). The browser may only report UI-state keys
  the current render issued.
- UI state lives as long as its component instance (path and type, React's mount identity):
  after each render, state of components that were not rendered is deleted. A component root
  that holds UI state, or whose own DOM (not its child components') carries a script hook (any
  `data-oui-*` attribute), carries its mount sequence (`data-oui-inst`). The browser replaces,
  rather than morphs, a node whose instance differs, including when only one side has one, so
  client state (listeners, observers, measured styles) is dropped as a React remount drops it.
  Pane templates (ADR 0011) mark their roots `data-oui-inst="t"`; the browser morphs, never
  replaces, between a `t` node and any other, and a morph from a template never replaces.
  Every component root also carries its mount sequence as `data-oui-mount` (no replace): the
  browser's emulation of React's style updates (a cleared style leaves `style=""`, a value the
  CSSOM rejects keeps the old one) applies only where the instance is the same, as a node React
  mounts fresh has neither.
- Keep upstream timing: validate on blur, clear on focus/change; Button validates the form only
  when its plan has ToAssistant, a mutation or a custom action.
- While streaming, inputs are disabled and queries don't run (spec 4.6).
- State that upstream keeps in React component state (slider drag, table pagination, selected
  tab, carousel position, copy-button feedback) stays in the browser, in the behaviors script
  (ADR 0006), keyed by stable ids derived from statement paths so a morph doesn't reset it.
- Query refresh intervals run as per-session server timers pushing updates over SSE.
- A render error keeps the last good subtree (upstream's ElementErrorBoundary).
- A browser reload starts a new session, like a React remount without initialState. When the
  server no longer has a tab's session (it restarted, the file was removed, the library
  changed), it answers the tab's SSE stream with `gone` and the tab reloads itself, at most once
  every 10 seconds.
- Typed input is sent as a few requests per run of keys, not one per key.

## Consequences

Every state change is a localhost round trip. That's fine for a local daemon and would not be
for a remote server over a slow link.
