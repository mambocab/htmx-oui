# Review ethos

Reviews of htmx-oui follow [LLM UI Smells & How to Avoid Them](https://gist.github.com/birep/bb865b2799d3f86d55fde62d7911afbb)
at every level: code comments, CLI output and help, error messages, JSON field names,
docs and ADRs, the page chrome we own, examples, skills and the prompt additions.

The rule: every flourish must orient the reader, communicate state, or reduce friction.
If it only shows that its author knew how to make it, delete it.

What that means here, smell by smell:

1. **Eyebrows and fake technical furniture.** No decorative `// SECTION` banners,
   all-caps labels or ASCII art in comments, help text or docs.
2. **Context leakage.** Text a person or agent reads describes what they can do and what
   happened, not how we built it. Implementation detail belongs in ADRs and code comments.
3. **Fake telemetry.** Status output reports exceptional states. No "all systems
   operational" lines, spinners or progress for work that isn't in flight.
4. **Default palettes and gradients** in anything we style ourselves.
5. **Containers.** No boxes in boxes in our own output and docs; use spacing and hierarchy.
6. **Emoji** in headings, CLI output, logs or controls.
7. **Performative copy.** Plain, literal verbs. No "seamlessly", "blazing", "powerful";
   no hints that repeat the label they sit under.
8. **The "tasteful AI" trap.** Don't swap one costume for another; fit the medium.

Compatibility comes first. Upstream's components, CSS, DOM, prompt and language are
reproduced exactly, smells included: a review never "fixes" upstream. The only allowed
deviations are the ones the user approved, listed in the README's Known deviations and
the ADRs.
