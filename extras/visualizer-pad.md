---
summary: Use htmx-oui as a visual scratch pad for a person: show something, read what they pick, change it, repeat.
---

# htmx-oui as a visualizer pad

When something is easier to judge by looking than by reading (numbers to compare, a plan
with options, a structure, a choice among several), put it on a page next to the
conversation and keep that page up to date as you work. The htmx-oui skill (`SKILL.md` in
`skills/htmx-oui` of the htmx-oui repository) has the commands and the language; this is the
working pattern.

## The loop

1. Write `DIR/NAME.oui`. Learn the language first with `htmx-oui prompt --bindings`.
2. `htmx-oui status NAME --dir DIR`: fix anything it reports before the person looks.
3. `htmx-oui open NAME --dir DIR` prints the URL; start the daemon with `htmx-oui serve DIR`
   if it says none serves DIR. Give the person the URL once.
4. Put the questions on the page as controls: buttons with `@ToAssistant("...")`, a Select
   or CheckBoxGroup bound to a `$variable`, a form. Then `htmx-oui wait NAME --dir DIR`
   returns the next thing they do, with the form values.
5. Change the page with what you learned (write the file again or `htmx-oui patch`), and
   wait again. The page updates in place; what they typed and their scroll stay.

One page per topic, a few at most; reuse a page rather than making a new one for each step.
Say in chat what changed on the page, briefly, so the person knows to look.

## Which tool for the picture

- **Built-in components first.** Cards, Tables, the charts (bar, line, area, pie, scatter,
  radar...), Tabs, Steps, forms. They need nothing set up, follow the library's look and
  dark mode, and `render --standalone` exports them.
- **A widget** when no component can show it: a graph of nodes, a map, a chart type upstream
  lacks. It needs a widgets dir named at daemon start (`htmx-oui serve DIR --widgets WDIR`).
  Chart.js is bundled for ordinary charts configured rather than drawn.
- **d3 in a widget** when you draw the picture yourself: pan and zoom over many items, trees,
  force layouts, custom layouts. d3 7 is bundled. For many items to explore, read
  `htmx-oui extras zoomable-views` first.

## Other extras

`htmx-oui extras` lists them; `htmx-oui extras NAME` prints one.
