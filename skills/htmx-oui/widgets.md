# Widgets

A widget is a component you declare yourself and the browser draws with a script. It plays
the part of a component added to an upstream OpenUI library (`defineComponent` +
`library.extend`): it joins the library, so the parser, `check`, validation and the prompt know
it, and programs use it exactly like a built-in. The differences: it is declared in JSON, not
a zod schema; it is drawn by a browser script, not a React component; and it comes from a
widgets dir chosen when the daemon starts, never from a page.

Use widgets only when no upstream component can show the thing, for example a map, a graph of
nodes, or a chart type upstream lacks. The daemon must have been started with
`--widgets WDIR` (repeat the flag for several dirs); if it wasn't, restart it with the flag
(open tabs load again by themselves). After that, edits in WDIR need no restart.

A working example ships next to this file: `example/widgets` declares `Sparkline`, a line
chart in plain SVG, and `example/signups.oui` uses it. Try it with
`htmx-oui serve DIR --widgets example/widgets` after copying `signups.oui` into DIR.

## Files

```
WDIR/vendor.json           {"scripts": ["chart.umd.min.js", "mylib.js"], "always": false}
WDIR/vendor/mylib.js       a library you copied in (vendored), listed in vendor.json
WDIR/widgets/<Name>.json   what the language sees: description, props, group, slots
WDIR/widgets/<Name>.js     how the browser draws it
```

`vendor.json` lists the libraries the widgets need, loaded in order: names of bundled
libraries or files in `WDIR/vendor/`. A file in `vendor/` that `vendor.json` doesn't list is
not loaded. Pages can't load scripts by any other route. Two libraries are bundled, so you
don't copy them in, and `render --standalone` inlines them (the file works offline):

- `chart.umd.min.js`: Chart.js 4 (`api.lib("Chart")`). Choose it for an ordinary chart type
  upstream lacks, configured rather than drawn: Chart.js gives axes, legends, tooltips and
  animation for free.
- `d3.min.js`: d3 7, the full bundle (`api.lib("d3")`): zoom, brush, drag, force, hierarchy,
  geo, shapes, scales, axes. Choose it when you draw the picture yourself: pan and zoom, a
  tree or network, a map, a custom layout, brushing a range.

A d3 widget, in short (the repo's `examples/widgets/widgets/ZoomScatter.js` is a complete
one: zoom, axes, theme colours, labels that appear as points get room, tap to zoom or pick):

```js
OUI.widget("Dots", {
  mount(el, props, api) {
    const d3 = api.lib("d3");
    const svg = d3.select(el).append("svg").attr("viewBox", "0 0 400 200").style("width", "100%");
    const g = svg.append("g");
    svg.call(d3.zoom().scaleExtent([1, 20]).on("zoom", (e) => g.attr("transform", e.transform)));
    el.__g = g;
    this.update(el, props, api);
  },
  update(el, props, api) {
    const t = api.theme().tokens;
    el.__g.selectAll("circle").data(props.values).join("circle")
      .attr("cx", (v, i) => 20 + i * 30).attr("cy", (v) => 180 - v).attr("r", 5)
      .attr("fill", t.textInfoPrimary);
  },
});
```

For a zoomable view with many items (what to show at each size, taps, phones), read
`htmx-oui extras zoomable-views` first.

With several `--widgets` dirs, the widgets of all of them are available. Libraries load in
the order of the flags, then each dir's `vendor.json` order; a library two dirs list loads
once. Two dirs may not declare the same widget name: that is an error naming both files.

## The declaration

`example/widgets/widgets/Sparkline.json`:

```json
{
  "description": "Small inline line chart drawn as SVG, no library. values: numbers. Clicking a point writes its index to selected and fires onSelect.",
  "group": "Widgets",
  "slots": ["Card"],
  "props": {
    "type": "object",
    "properties": {
      "values": {"type": "array", "items": {"type": "number"}},
      "label": {"type": "string"},
      "color": {"type": "string"},
      "selected": {"type": "number", "bindable": true},
      "onSelect": {"$ref": "#/$defs/ActionExpression"}
    },
    "required": ["values"]
  }
}
```

- The order of `properties` is the order of positional arguments:
  `Sparkline([3, 5, 4], "Signups", null, $day, @ToAssistant("Picked a day"))`.
- `"bindable": true` lets the prop take a `$variable` the widget writes.
- `{"$ref": "#/$defs/ActionExpression"}` makes an action prop, run on the server like a Button's.
- `slots` names the containers whose signature in the prompt lists the widget (`"Card"`,
  `"TabItem.content"`, ...). Leave it out and the prompt lists the widget on its own line
  only. Either way it validates and renders in any container.
- The name may not be one of upstream's components.

Run `htmx-oui prompt --dir DIR` to see the widget as the language describes it, and
`htmx-oui check --dir DIR file.oui` to check a page that uses it: with `--dir`, both use the
widgets dirs of the daemon serving DIR. Without a daemon, pass `--widgets WDIR` instead.

## Editing

The daemon loads the widgets dirs again about a second after a file in one of them changes (a
`.json`, a `.js`, `vendor.json`, a listed library), and open pages load again with the new
scripts. What the person typed on the page is lost then, so finish the widget before you ask
them to fill something in.

After each edit run `htmx-oui status --dir DIR <name>`:

- `widgetsError`: the dirs didn't load (bad JSON, a `.json` without its `.js`, a library
  `vendor.json` lists that isn't there, a widget two dirs declare). The pages still run the
  widgets loaded before. Fix the file; the field goes away when the dirs load.
- `client.errors`: the script threw in the browser.

## The script

`example/widgets/widgets/Sparkline.js` is a complete one. Its shape:

```js
OUI.widget("Sparkline", {
  mount(el, props, api) { /* draw into el */ },
  update(el, props, api) { /* new props after a file edit or a $variable change; omit to remount */ },
  unmount(el) {},
});
```

- `api.set("selected", value)` writes a bindable prop.
- `api.action("onSelect", message)` runs an action prop. `message` becomes the event's
  `humanFriendlyMessage` only when the prop is not set; an `@ToAssistant("...")` plan uses
  its own message. To learn what was picked, write it to a bindable prop with `api.set`: the
  page's `$variable` then shows up in the event's `formState` (`{"$day": 3}`).
- `api.lib("Chart")`, `api.lib("d3")` return a library from `vendor.json`.
- `api.props()` returns the current props. Action props arrive as `true`; the action itself
  stays on the server.
- `api.streaming` is true while the program is streaming; don't fire actions then.
- `api.theme()` returns `{mode, tokens}`, as upstream's `useTheme()`: `mode` is `"light"` or
  `"dark"`, `tokens` the page's theme in that mode (upstream's defaults with the daemon's
  `--theme` overrides; e.g. `tokens.textInfoPrimary`, `tokens.foreground`,
  `tokens.defaultChartPalette` when the theme sets one). Read it inside `mount` and `update`
  rather than hard-coding colours. When the mode changes (the daemon runs with
  `--mode system` and the person's OS switches), `update` runs again with the same props
  (without `update`, the widget remounts), so a widget that reads `api.theme()` there follows
  dark mode. The Sparkline example does this for its line and point colours.

A widget that throws shows up in `htmx-oui status` under `client.errors`, and its mount
status (with its size) under `client.islands`. Check both after the first render.
