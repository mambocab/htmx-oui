# Architecture decision records

Each ADR records one decision: the context, the choice, the options rejected, and what it
costs. Status is one of Proposed, Accepted, Superseded.

| # | Decision | Status |
|---|---|---|
| [0001](0001-go.md) | Go, not Zig or Rust | Accepted |
| [0002](0002-server-side-runtime.md) | Server-side runtime with HTMX round trips | Accepted |
| [0003](0003-same-dom-upstream-css.md) | Emit upstream's DOM, serve upstream's CSS verbatim | Accepted |
| [0004](0004-charts-client-side.md) | Charts render client-side, from upstream's own chart source | Accepted |
| [0005](0005-text-pipeline-in-goja.md) | Markdown, code highlighting and prompt generation run upstream JS in goja | Accepted |
| [0006](0006-behaviors-script.md) | First-party behaviors scripts | Accepted |
| [0007](0007-daemon-and-cli.md) | Daemon form factor and agent CLI | Accepted |
| [0008](0008-security.md) | Security model | Accepted |
| [0009](0009-formal-methods.md) | TLA+ for the concurrent parts; no Lean | Accepted |
| [0010](0010-widgets.md) | Widgets from the widgets dirs named at startup | Accepted |
| [0011](0011-pane-templates.md) | Pane templates for on-demand content (standalone export and instant switches) | Accepted |
| [0012](0012-theme-and-mode.md) | Theme and mode chosen by the host, as an upstream app chooses them | Accepted |
| [0013](0013-extras.md) | Extras: prompts for the visualizer pad, outside OpenUI compatibility | Accepted |
