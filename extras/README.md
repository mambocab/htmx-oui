# Extras

Prompts for agents that use htmx-oui as a visual scratch pad for a person (the "visualizer
pad" use case). They are an htmx-oui addition with no upstream OpenUI equivalent and sit
outside OpenUI compatibility, like the CLI and widgets ([ADR 0013](../docs/adr/0013-extras.md)).

Each prompt is a markdown file with a `summary:` line in its front matter. The binary embeds
them: `htmx-oui extras` lists them, `htmx-oui extras NAME` prints one.

- [visualizer-pad](visualizer-pad.md): the working loop, and when to use built-in
  components, a widget or d3.
- [zoomable-views](zoomable-views.md): d3-zoom widgets with progressive disclosure.
