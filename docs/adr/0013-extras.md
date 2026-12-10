# 0013: Extras: prompts for the visualizer pad, outside OpenUI compatibility

Status: Accepted

## Context

Agents use htmx-oui as a visual scratch pad for a person: they show something on a page,
read what the person picks and change the page (the "visualizer pad"). Some of what makes
that work well is not about OpenUI Lang at all: when to reach for a widget or d3, how a
zoomable view should decide what to show at each size. Upstream's system prompt doesn't
cover it, and it shouldn't, since upstream has no daemon, widgets or d3.

## Decision

A top-level `extras/` directory holds prompts for agents as markdown files, each with a
`summary:` line in its front matter. The binary embeds them (package `extras`), so they
work from a release binary: `htmx-oui extras` lists the names and summaries, and
`htmx-oui extras zoomable-views` prints one on stdout for the agent to read.

Extras are an htmx-oui addition with no upstream OpenUI equivalent, like the daemon and CLI
(ADR 0007) and widgets (ADR 0010). They sit outside OpenUI compatibility: they change no
component, no part of the language and nothing `htmx-oui prompt` prints, which stays
upstream's prompt byte for byte. The fidelity rule (a difference from upstream is a bug)
does not apply to them, because there is nothing upstream to differ from.

## Options rejected

- **Put the guidance in the skill.** The skill covers running htmx-oui and the language; it
  is read whole at the start of a session. Guidance for one kind of page (zoomable views)
  would make every session read it. The skill points to `htmx-oui extras` instead.
- **Add it to `htmx-oui prompt`.** That prompt is upstream's, byte for byte (with
  `--widgets`, upstream's generator run on the extended spec). Mixing in htmx-oui's own
  advice would break that and make it unclear which text is upstream's.
- **Ship the files next to the binary.** A release binary would then need its files
  installed beside it; embedding keeps one file.

## Consequences

- A new prompt is a new markdown file in `extras/`; `go test ./extras` checks its front
  matter, and the CLI docs test checks the commands it names.
- The prompts can drift from the code they describe; the zoomable-views prompt names the
  example widget (`examples/widgets/widgets/ZoomScatter.js`) and its test
  (`reference/scripts/widgets-check.mjs`) so a reader can check.
