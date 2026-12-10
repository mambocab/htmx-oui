# 0012: Theme and mode chosen by the host, as an upstream app chooses them

Status: Accepted

## Context

Upstream's components don't pick their colors; the app around them does. What upstream
(`@openuidev/react-ui` 0.20.3, which re-exports the theme module of `react-components`)
gives an app:

- **`<ThemeProvider>`** takes `mode` (`"light"` or `"dark"`; default the parent provider's,
  else `"light"`), `lightTheme` and `darkTheme` (partial token objects merged onto the
  built-in `defaultLightTheme` / `defaultDarkTheme`; without `darkTheme`, `lightTheme`'s
  overrides apply to both modes), the deprecated `theme` (read as `lightTheme`; `lightTheme`
  wins when both are given) and `cssSelector` (default `body`; only for nested scopes). It
  writes every token of the active theme as `--openui-<kebab-key>` custom properties into a
  `<style>` rule for `body` and its portal class, and puts `{theme, mode,
  portalThemeClassName}` in a React context. Token values that aren't strings (the chart
  palettes, arrays of colors) are left out of the CSS; unknown keys and non-string values get
  a console warning in development builds and are written anyway. `AgentInterface` and the
  chat layouts take the same props as `theme={{...}}`.
- **`useThemeModePreference()`** holds the person's choice: `"light"`, `"dark"` or
  `"system"` (the default, also when nothing is saved). It writes `data-openui-theme` on
  `<html>` while a mode is pinned (removes it for `"system"`), sets `color-scheme` on `<html>`
  to the resolved mode, and returns the resolved `mode` for `<ThemeProvider mode>`. In
  `"system"` the mode follows `matchMedia("(prefers-color-scheme: dark)")` live
  (`useSystemThemeMode`; the server snapshot is `"light"`), so changing the OS setting
  re-renders the page in the other mode.
- **CSS.** `openui.css` has the light tokens on `:root`, the dark tokens under
  `:root[data-openui-theme=dark]`, and under `@media (prefers-color-scheme: dark)` for a root
  not pinned to light. So pages with no provider at all follow the OS for tokens.
- **What reads the mode.** Only a few components change markup with it, all text leaves and
  charts: `MarkDownRenderer` (code blocks in `vscDarkPlus` instead of `oneLight`),
  `TextContentWrapper` (`data-mode`, `openui-text-content-markdown-dark-mode`),
  `InlineMarkdownRenderer` (`--dark` class), and the charts (horizontal bar inner line,
  heatmap ramps). Charts also read the theme object: `defaultChartPalette` and the per-type
  palettes, and `textLabelXs` for measuring labels. Portalled content (Modal, Select,
  tooltips) gets `portalThemeClassName`.
- Content never chooses: no component, prop or language construct sets the theme or mode.

Before this decision htmx-oui wrote no `data-openui-theme`, rendered text leaves in light mode
always, and had no way to change tokens: on a dark OS the tokens went dark (CSS) and the text
leaves stayed light, and the dark fidelity pass failed on every page with text.

## Decision

The daemon is the app: whoever starts it chooses, as an app's code and its person do.

- `serve --mode light|dark|system` (default `system`, upstream's default preference) and
  `serve --theme FILE`. `render --standalone` takes `--mode light|dark` (default `light`,
  ThemeProvider's default) and `--theme FILE`.
- The theme file is the JSON of ThemeProvider's props: `{"lightTheme": {...}, "darkTheme":
  {...}}`, `"theme"` as the deprecated alias, `"mode"` (`light`/`dark`; `--mode` overrides
  it), `"cssSelector"` only as `"body"`. Merging follows ThemeProvider. Keys are checked
  against upstream's theme keys (generated into `assets/upstream/theme.json`): unknown keys
  and non-string values get a warning, as upstream's dev build, and are used as upstream
  uses them. Keys must be letters and digits and values must not contain `<`, `{`, `}` or
  `;`: they are written into a style rule.
- Pinned modes: the page carries `data-openui-theme` and `color-scheme` on `<html>`, as
  `useThemeModePreference` writes them, and text leaves render in that mode on the server.
- `system`: no `data-openui-theme`, so the tokens follow the OS through upstream's CSS at
  once. The server needs the mode for text leaves. The index and the pages ask for the
  `Sec-CH-Prefers-Color-Scheme` client hint, which Chromium then sends with every later
  request to the daemon (`Critical-CH` asks for a retry of a first load without it, but
  Chromium 158 retries without the hint); without it the first render is light, as
  upstream's server snapshot. `oui.js`
  sets `color-scheme`, compares `matchMedia` with the mode the page was rendered in, and
  sends the mode as an event on the page's htmx queue when they differ and whenever the OS
  setting changes; the server renders the view again in that mode. Text leaves then switch
  one round trip after the tokens.
- Custom tokens become one `<style>` element in the page head: the active theme's overrides
  on `body` (for `system`: each mode's overrides under the media query that selects it), so
  they switch with the OS without the server.
  Only overrides are written: the defaults are already in `openui.css`. The chart palettes
  and the other token values go to the charts in a `<script type="application/json">`
  element; the charts' `useTheme()` returns the default theme merged with the overrides for
  the current mode. Widgets read the same theme with `api.theme()` and are drawn again when
  the mode changes (ADR 0010).
- The mode the view shows is in `status` (`theme`), so an agent can tell.

## Rejected

- **Letting a document choose** (a `// theme:` line like `// lib:`): upstream content
  can't, and the person viewing, not the agent writing, owns the preference.
- **Rendering every text leaf in both modes** and switching with CSS: double the text work
  on every render and a DOM upstream never has.
- **`system` for standalone exports**: a file has no server to render text leaves again when
  the OS setting changes. `render --standalone --mode system` is refused.
- **A Light/Dark/System toggle on the page** (upstream's `ThemeModeToggle` lives in
  `AgentInterface`'s sidebar, which htmx-oui doesn't have): the host page has no chrome.

## Costs

- In `system` mode on a browser without client hints, or on the first visit to the daemon,
  a dark OS sees the first render's text leaves light until the mode event's answer (one
  round trip). An OS switch with the
  page open does the same. Upstream re-renders in the same frame.
- The page writes only the overridden tokens, not ThemeProvider's full rule, and portals
  don't carry ThemeProvider's per-instance `openui-theme-portal-…` class (it styles nothing
  by itself; portals are inside `body`, which carries the tokens).
