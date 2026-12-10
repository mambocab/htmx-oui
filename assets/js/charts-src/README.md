# charts-src: the chart islands

The nine charts of the two genui libraries: upstream's own chart components, run in the browser
on a small React-compatible runtime (ADR 0004):

| openui-lang name        | upstream component                                   |
|-------------------------|------------------------------------------------------|
| `BarChart`              | `BarChartCondensed` (`BarChart condensed`)           |
| `LineChart`             | `LineChartCondensed` (`LineChart condensed`)         |
| `AreaChart`             | `AreaChartCondensed` (`AreaChart condensed`)         |
| `HorizontalBarChart`    | `HorizontalBarChart` (`BarChart orientation="horizontal"`) |
| `RadarChart`            | `RadarChart`                                         |
| `PieChart`              | `PieChart` (stacked legend; `PieChartSkeleton` while a query loads) |
| `RadialChart`           | `RadialChart` (stacked legend)                       |
| `SingleStackedBarChart` | `SingleStackedBar` (`SegmentedBar`)                  |
| `ScatterChart`          | `ScatterChart`                                       |

`Series`, `Slice`, `Point` and `ScatterSeries` render nothing; they only carry data inside
the charts' props.

The bundle is `assets/js/charts.js`, built by `npm run build:charts` (in `reference/`, script
`reference/scripts/build-charts.mjs`): one minified IIFE that includes the used parts of
d3-scale, d3-shape, d3-selection and @floating-ui/dom.

## Contract with the Go renderer

### Placeholder

For each chart that renders something, Go emits one element, and that element becomes the
chart's root element:

```html
<div data-oui-island="chart" data-oui-chart="BarChart" data-oui-props="{...}"></div>
```

- `data-oui-island="chart"` is required. It selects the element for charts.js, and oui.js
  keeps the morph out of it.
- `data-oui-chart` is the openui-lang component name from the table above. It is
  `el.Type`.
- `data-oui-props` is `JSON.stringify(props)` of the element's evaluated props, written with
  `lang.JSONString(el.Props)`. The keys are the prop names: `labels`, `series`, `variant`,
  `xLabel`, `yLabel`, `height`, `values`, `appearance`, `datasets`. Nested elements keep
  upstream's ElementNode shape, `{"type":"element","typeName":"Series","props":{...}}`, and
  extra keys such as `statementId` or `partial` are ignored. Values are the ones upstream's
  genui component receives: arrays of strings, arrays of numbers (or `null` for a missing
  value), elements, or 2-D arrays (the tabular `labels`/`series` format).
- `data-oui-loading` (optional, boolean) is set while a query is loading (`c.QueryLoading()`).
  Only `PieChart` reads it: with no data, it renders `PieChartSkeleton` instead of nothing.
- The element's tag, `class` and any other attributes that do not start with `data-oui` are
  provisional. On mount, charts.js removes them and writes the attributes React would give the
  chart's root: `class`, `style` (CSS custom properties for the palette), `data-openui-chart`,
  and so on. Go emits the root container class so the box has upstream's container styles
  until the script runs.
- Go mirrors the genui components' early `return null`s and emits no placeholder in those
  cases:
  - cartesian charts: `labels` or `series` is null, or `buildChartData` returns no rows;
  - Pie/Radial/SingleStackedBar: neither non-empty `labels` + `values` nor `Slice` elements
    in `labels` (PieChart shows the skeleton when a query is loading);
  - ScatterChart: `datasets` is null or empty.

  If charts.js still renders nothing, it empties the placeholder and sets `hidden`.
- Go calls `c.NeedCharts()`, so the page includes `/assets/js/charts.js` after oui.js.

### Lifecycle

- charts.js registers `OUI.behavior('[data-oui-island="chart"]', init)`. oui.js runs `init` on
  load and after every swap, and `init` is idempotent.
- When a morph reaches an island of the same type, oui.js's `beforeNodeMorphed` copies every
  changed `data-oui-*` attribute onto the live element, dispatches the non-bubbling
  `oui:island-update` event on it, and returns `false`, so the morph never touches the
  chart's DOM. On that event, charts.js re-renders the same component tree with the new
  props. Hover state, springs and legend state carry over, as they would in a React
  re-render. A changed `data-oui-chart` remounts the chart.
- When something else takes an island's place, oui.js replaces the node instead of morphing
  it. An island that has left the page (checked after the mutations settle, since idiomorph
  moves a node by removing and inserting it) is unmounted: its effects' cleanups release the
  ResizeObservers and document listeners.
- Without oui.js (a bare page), charts.js scans the document at `DOMContentLoaded`.
  `window.OUICharts.mount(el)` mounts or updates a single element; `OUICharts.unmount(el)`
  unmounts it.
- Portals go to `document.body`, as upstream does: the chart tooltip
  (`.openui-portal-tooltip`) and the truncated-label tooltip
  (`div[data-radix-popper-content-wrapper]`).

### Light and dark

Light and dark follow the page the way upstream does. Upstream's default themes carry no
chart palette, so the colors come from the built-in ocean ramp in both modes, and everything
else is CSS custom properties from openui.css. The one value read in JS is the theme mode,
which the horizontal bar uses for its inner line color. The mode is `<html
data-openui-theme="light|dark">` when that attribute is set, otherwise
`prefers-color-scheme`. charts.js watches both and re-renders when either changes.

## Source layout

The sources are upstream's own React components, with the TypeScript stripped
(`@openuidev/react-ui` 0.20.3, `src/components/Charts`). The directory layout mirrors
upstream:

- `AreaChart/`, `BarChart/`, `LineChart/`, `PieChart/`, `RadarChart/`, `RadialChart/`,
  `ScatterChart/`, `SegmentedBar/`, `hooks/`, `shared/` and `utils/` mirror
  `components/Charts/*`.
- `ui/` holds the shared components the charts use: `Button`, `IconButton`, `Separator`,
  `Skeleton` and `context/PrintContext`.
- `genui/` holds `genui-lib/helpers` and `charts.jsx`. `charts.jsx` contains the nine genui
  wrappers.
- `index.js` is the entry point and implements the contract above.
- `lib/` replaces the packages upstream imports:
  - `runtime.js` is a small React-compatible renderer. It implements function components,
    the hooks the charts use, keyed reconciliation and bail-outs, React DOM's prop and style
    rules, React's delegated event system, portals, React 19's update scheduling and its
    commit phases. It adopts the placeholder as the root element.
  - `react.js`, `react-dom.js` and `jsx-runtime.js` re-export the runtime under React's
    module names.
  - The rest stand in for other packages:
    - `zustand.js`: zustand;
    - `clsx.js`: clsx;
    - `lucide.js`: the four lucide-react icons the charts use;
    - `floating.js`: `useFloating` from @floating-ui/react-dom, over @floating-ui/dom;
    - `radix-tooltip.js`, `radix-slot.js`, `radix-separator.js`: the Radix primitives;
    - `theme.js`: `useTheme`.
  - `d3-shape.js` and `d3-selection.js` are trimmed, otherwise unchanged copies of the d3
    exports used. The build aliases the packages to them, because their single dist files do
    not tree-shake.
- `testing/vitest.js` is a `node:test` shim for upstream's unit tests (`*.test.js`).

Run the tests with `node reference/scripts/test-charts.mjs` (`npm run test:charts`). Run
the fidelity comparison against upstream's React renderer with
`node reference/scripts/charts-fidelity.mjs`, after `npm run build:charts`, with the
programs in `testdata/fidelity/charts`. Check `runtime.js` against real React with
`node reference/scripts/charts-diff.mjs` (`npm run diff:charts`): it bundles these sources
twice, once on `runtime.js` and once on react/react-dom (the other stand-ins shared), drives
both through the same steps (hover, click, legend, scroll, resize, prop updates, unmount) and
compares DOM, node identity, `onClick` calls, errors and leaked listeners after each step,
plus hook/event semantics cases in `reference/scripts/charts-diff/units.jsx`.
