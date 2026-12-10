# 0007: Daemon form factor and agent CLI

Status: Accepted

## Context

The primary user is a coding agent that wants to show a human something in a browser, then
learn what the human did.

## Decision

`htmx-oui serve <dir>` watches a directory; each `<name>.oui` is a page at `/p/<name>`. A settled
file state is rendered as a complete program (stream ended): writes are debounced, renames
handled, and a transient empty or truncated read never replaces a good render (a removal counts
only if the file is still gone after 750 ms). A watcher error triggers a rescan; if the
directory can't be watched at all, the daemon stops with the error. One daemon serves a
directory: `serve` holds an exclusive lock (flock) on `<dir>/.htmx-oui/daemon.lock` while it
runs, so of two started at the same moment one exits naming the other (no lock on Windows);
it also refuses to start while `<dir>/.htmx-oui/daemon.json` names a live daemon, and removes
that file on exit only if it is still its own. `daemon.json` holds the URL, the
run token, the pid, and the library, widgets dirs and `--allow-exec-tools` the daemon was started
with, so `check` and `prompt` can follow them. `serve` refuses a DIR that doesn't exist (a typo
would otherwise give an empty daemon) and binds the port before scanning DIR, so a port in use
fails at once and names `--addr`. `.htmx-oui` is mode 0700 and its files 0600.

CLI for agents. The page commands talk to the daemon serving `--dir`; `check`, `prompt` and
`render` work offline. Page commands wait up to 2 s for `daemon.json` and the port, so
`serve DIR &` followed by a page command works. The API reads NAME.oui before answering when
the file differs from what it has loaded (unless a patch or stream holds the page, or the file
is still changing; it waits for a watcher report being applied), so `status`, `open` and `wait`
right after a write see that write. The watcher reports every settled state of a file, and
the daemon applies a report under the page's lock only if the file still holds it, so a
report never brings back an older text than a patch, stream or catch-up loaded. Exit
codes: 0 done; 1 the program has errors, the page has problems (`status`) or the command
failed; 2 bad usage; 3 `wait` timed out. A page that doesn't exist is `no page NAME` (404,
exit 1).

- `check <file>`: static parse + validation: `errors` in the spec 8.3 JSON shape, plus
  `unresolved` (references to undefined statements), `orphans` (statements root doesn't reach)
  and `incomplete` (the program ends mid-statement). Those three don't render but aren't errors
  upstream, so they don't change the exit code; they are also printed on stderr. When a
  daemon serves `--dir` (default `.`), its library and widgets dirs are the defaults; the file's
  `// lib:` line and explicit flags still win.
- `status <name>`: the live error list, including runtime-error and tool errors (`errors`, the
  spec shape); `unresolved`, `orphans`, `incomplete` as `check`; `libraryError` when the
  `// lib:` comment names no library; `widgetsError` when a widgets dir changed and didn't
  load (ADR 0010); `gen` / `sourceHash` (the program version the session
  runs); `render` (`{errors: [{kind, component, statementId, path, message}]}`: a component
  that panicked, an event handler that panicked (`event-error`), a text leaf whose JS failed or
  timed out); and `client` (`{errors, islands, islandsReported}`: script errors the page
  reported, each island's mount status with its size, so "chart X rendered 0×0" shows, and
  the time of the browser's last island report). `ok` is false, and
  the exit code 1, when any of those but the island sizes is present; `library` names the
  library in use, `browsers` counts the tabs connected to the page and `theme` holds the
  mode `serve --mode` chose, the mode the view shows and the `--theme` file (ADR 0012). It reports on a view
  with a browser connected, else the one seen last; with none, `session` is null and the file
  is evaluated once, running JSON tools but not executables.
- `state <name>`: current state store and form state, from the view `status` reports on (with
  no browser view, the file's defaults).
- `open <name>`: the page URL, after checking that the daemon answers and has the page.
- `wait <name> [--timeout] [--since N]`: block until a host event, print it, exit (timeout
  90 s by default, so it fits inside an agent's tool time limit; loop on exit 3). The daemon
  keeps a cursor per page in `<dir>/.htmx-oui/<name>.cursor`: a bare `wait` prints the first
  event after the cursor that no other wait is sending, then acknowledges it
  (`POST /api/events/NAME?ack=SEQ`), and the cursor moves only on the acknowledgement (past
  every event acknowledged without a gap). Repeated waits deliver every event, in order,
  including events that came between calls or before a restart. Delivery is at least once:
  an event a `wait` received but did not acknowledge (the `wait` was killed, its request was
  cut off, or the daemon crashed or restarted in between) is printed again by the next
  `wait`, and two waits running at once can print the same event when the second asks while
  the first has it but has not acknowledged it yet; compare `seq` to skip a repeat. No event
  is skipped (formal/WaitCursor.tla). A page with no cursor file starts at the last event on
  file when the daemon first loads it. `--since N` prints the first event after seq N and
  acknowledges nothing. No `--follow`: a command that never exits hangs agent shells.
- `events <name> [--since N]`: the logged events; doesn't move the cursor.
- `patch <name>` (stdin): merge an incremental edit (spec 7) atomically into an existing
  page: same-name statements are replaced, new ones added, `name = null` removes one, and
  statements root no longer reaches are dropped. One lock per page covers read, merge and
  write, so concurrent patches don't lose updates. An editor doesn't take that lock: a write
  to the file between a patch's read and its write is lost (formal/FileSync.tla,
  `bugs/FileSync-editorLost.cfg`), so agents don't write a file while a patch of it runs.
  The merge is written even when it has
  errors (exit 1). Prints the merged program's `check` result plus `page`, `url`,
  `statements` and `dropped` (statements from the patch that the merge removed). A `// lib:`
  line is kept: the patch's own, else the file's. The file's permissions are kept. Not
  `.patch.oui` files: a half-written patch merged early garbage-collects statements, and a
  daemon rewriting the agent's file breaks read-before-edit tooling.
- `stream <name>` (stdin): real streaming, EOF ends the stream and writes the file, even when
  the program ends mid-statement. If `stream` is killed before its input ends, the page goes
  back to the file on disk (or goes away if there is none). Prints what `patch` prints,
  without `dropped`. `patch` and `stream` bodies are limited to 8 MiB.
- `prompt [--library default|chat]`: upstream's system prompt, byte-identical with no flags.
  `--tool-calls`, `--bindings`, `--builtin-functions`, `--edit-mode` and `--inline-mode` set
  upstream's PromptOptions of the same names; only the flags given are set, so upstream's
  defaults apply to the rest (`bindings` follows `toolCalls`). `--dir DIR` passes the tools in
  `DIR/tools` and makes the settings of the daemon serving DIR (library, widgets dirs,
  `--allow-exec-tools`) the defaults. Without `--dir`, `prompt` ignores any daemon, so with no
  flags it stays byte-identical to upstream. With
  `--widgets`, the prompt is generated by upstream's generator with the widgets added to the
  library (ADR 0010).
- `render <file>`: the page as HTML. Program errors go to stderr as `{"errors": [...]}` and
  don't change the exit code, as the page renders what it can; `check` is the validating
  command. `--library` overrides the `// lib:` comment.

Events: `<dir>/.htmx-oui/<name>.events.jsonl`, each line `{seq, page, session, time, gen,
sourceHash, event}` where `event` is the spec 6.3 shape untouched, `gen` is the source
generation of the browser view the event ran against and `sourceHash` the first 12 hex digits
of the SHA-256 of that program text, so the agent knows which version of the page was clicked.
`gen` is per view: 1 when the view (a page load) is created, plus 1 for each changed program
text applied to it (file write, patch, stream chunk); changes made while no browser was
connected count as one step when it connects. It can't be compared across views; `sourceHash`
can, with `status`. A click (or any action-triggering
event) that the browser sent from an older generation is dropped, not logged: the button at
its path may be a different one now (formal/SessionSync.tla, `ActionMatchesRender`). The daemon
keeps the latest 1000 events per page in memory and reads older ones back from the file.

Tools for Query/Mutation: `<dir>/tools/<name>.json` (static result) and, only with
`--allow-exec-tools`, executables `<dir>/tools/<name>` (arguments as JSON on stdin, result as
JSON on stdout; 30 s timeout, 16 MiB output limit). Tools are looked up on each call. The
daemon polls `<dir>/tools` every 500 ms; when a tool is added, changed or removed, every open
page refetches the queries that use it and pushes the new render, so editing a tool's JSON
needs no reload.
