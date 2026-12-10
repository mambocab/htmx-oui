---
summary: Build a d3-zoom widget that shows more as items grow on screen, with taps that follow the same rule, and that works on a phone.
---

# Zoomable views with progressive disclosure

Use this when a person needs to explore many items (hundreds to thousands) by panning and
zooming: a map of things placed by similarity, a dense scatter, a large tree, a grid of
thumbnails. With a few dozen items, a built-in chart or a Table is better; start there.

At full view each item gets a few pixels, so it can show almost nothing. Progressive
disclosure means each item shows only what is readable at its current size, more appears as
the person zooms in, and the rest is one tap away.

## In htmx-oui

Build it as a widget (see the htmx-oui skill's `widgets.md`). d3 is bundled, d3-zoom
included: list it in the widgets dir's `vendor.json` and get it with `api.lib("d3")`.

```
WDIR/vendor.json             {"scripts": ["d3.min.js"]}
WDIR/widgets/ThemeMap.json   props: items, plus a bindable "selected" and an "onSelect" action
WDIR/widgets/ThemeMap.js     OUI.widget("ThemeMap", {mount, update, unmount})
```

The htmx-oui repository has a small complete example that follows the rules below:
`examples/widgets/widgets/ZoomScatter.js` (labels appear as points get room, a tap on a
small point zooms to it, a tap on a labelled point picks it, colours from `api.theme()`).
`reference/scripts/widgets-check.mjs` shows how to test one in a browser.

## Rules

1. **Key detail to the item's size on screen, not to the zoom factor.** Compute `s`, the
   item's width on screen in CSS px: its size in data units × `transform.k` × CSS px per
   drawing unit (an svg with a `viewBox` scales, so divide its on-screen width by the
   `viewBox` width). For points, which have no size, use their room: the distance to the
   nearest neighbour on screen (`d3.Delaunay` finds neighbours). Keyed to `s`, a filtered or
   sparser view shows more detail by itself, and dense clusters need more zoom than lone
   items, which is right.
2. **Order the levels by what most helps the person decide.** Three to five levels. Zoomed
   out, show the one property people steer by (a colour, a cluster); each level adds the
   next most useful thing (a name, a preview, the full detail). Write the levels as a table
   before coding: size range, what is drawn, what it tells the person.
3. **Taps follow the same thresholds as drawing.** Write one function, say `level(item, k)`
   or `room(item, k)`, and one set of constants, and call them from both the drawing code and
   the tap handler. A tap on an item too small to read zooms towards it (new `k` = 3 × `k`,
   capped at the maximum); a tap on an item showing its detail picks it (`api.set` on the
   bindable prop, `api.action` on the action prop, so `htmx-oui wait` gets it) or opens its
   details. A tap on empty space clears the selection.
4. **Turn off double-tap zoom** (`zoom.on("dblclick.zoom", null)`) so a tap has one meaning,
   and give a visible Reset control instead.
5. **Crossfade near the thresholds.** Fade the next level in over the first quarter or so of
   its range (opacity from 0 to 1 as `s` goes from the threshold to 1.25 × it), so content
   doesn't pop in one frame.
6. **Use canvas for thousands of items.** SVG is fine up to about a thousand elements. Past
   that, draw on one `<canvas>`: on each zoom event clear it and draw only the items inside
   the view, scaled by `devicePixelRatio`; find the tapped item with `transform.invert` on
   the tap point and a grid lookup or `d3.quadtree`.
7. **Thresholds are in CSS px; test at phone width.** A phone is about 390 CSS px wide. Open
   the page at that width (a Playwright viewport of 390 × 844, or ask the person to try on
   their phone) and check that every level is reachable: the zoom's `scaleExtent` maximum must
   make the smallest item reach the top level. Touch needs larger targets: give small items an
   invisible hit area of at least 24 px.
8. **Search and filters are shortcuts that fly the camera.** A search picks an item, moves
   the camera to it with a transition (`selection.transition().call(zoom.transform, t)`) and
   opens it; if a filter hides it, clear the filter first. Keep filters behind one button that
   says how many are on, so people who never use them never see them.
9. **Keep the view across updates.** d3 keeps the zoom transform on the element
   (`d3.zoomTransform(node)`). In `update`, redraw from it instead of resetting, so a file edit
   or a dark-mode switch (`update` runs again; read `api.theme()` there) doesn't throw the
   person back to full view.

## Worked example: a theme map

This guidance generalises a write-up by another agent of a theme map it built: a page for
choosing a terminal colour theme on a phone, with the 1,247 themes of the
[iTerm2-Color-Schemes](https://github.com/mbadolato/iTerm2-Color-Schemes) collection. A build
step placed each theme in a cell of a square grid so that similar themes are neighbours (light
at the top, dark at the bottom); the page draws the grid on one canvas and d3-zoom turns pinch
and pan into a transform. At full view on a phone each theme got about 9 px.

Levels, keyed to the tile's width `s` on screen:

| `s` | Drawn | Tells the person |
|---|---|---|
| under 5 px | a square of the background colour | the map's regions: light, dark, blue, brown |
| 5 to 26 px | background, a bar in the text colour, a strip of six palette colours | bright or soft text, pastel or saturated palette |
| 26 to 110 px | coloured bars shaped like code; the name from 60 px | roughly how code looks; the name |
| 110 px and up | a fake terminal session in real monospace text, all 16 colours | whether it is pleasant to read |
| tap at 110 px and up | a sheet with the colours as copyable values and a link to the file | exact values, to adopt it |

The order follows how people choose a theme, background first, and matches how the layout
weighted similarity (background about 45%, palette 35%, text colour 15%), so the zoomed-out
mosaic summarises the map honestly. A tap on a tile under 110 px zoomed towards it; on a
larger tile it opened the sheet; double-tap zoom was off. Search flew the camera to the theme
and opened it, clearing filters that hid it.

What it got wrong, and the rule that prevents it:

- The tap handler tested the zoom factor (`k < 110`) while drawing tested the tile size
  (`s = 0.9 × k`), so between `k` 110 and about 122 tiles still showed code bars but a tap
  opened the sheet. Rule 3: one function for both.
- Levels switched in a single frame. Rule 5.
- Filtered result sets often fit at 55 to 70 px per tile, just under the 60 px name
  threshold on some phones, so names were missing until the person zoomed. Choose thresholds
  from what fits at phone width (rule 7), or draw the name below the tile.
- The thresholds were tuned in a phone emulator only. Rule 7: check on a real phone when you
  can.

## Check it

- `htmx-oui status NAME --dir DIR` after each change: `client.errors` for script errors,
  `client.islands` for the size the widget drew at.
- Drive it in a browser: wheel or drag changes `d3.zoomTransform(node)`; at several zoom
  levels, every item showing detail is one a tap would pick and every other is one a tap would
  zoom to; switch the colour scheme and check `update` redrew in the new palette.
- Tap an item, then `htmx-oui wait NAME --dir DIR` to see the event and the picked value.
