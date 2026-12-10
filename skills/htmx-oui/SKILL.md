---
name: htmx-oui
description: Show a person something in their browser and read back what they click or type, by writing OpenUI Lang files that the htmx-oui daemon serves as live pages. Use for charts, tables, plans, forms, choices and approvals: anything easier to judge on a page than in chat. Also use when a .oui file or an htmx-oui command appears in the task.
---

# htmx-oui

htmx-oui serves each `<name>.oui` file in a folder as a live page at `/p/<name>`. You change
the page by changing the file. The person's clicks and form input come back as JSON events.

Every command below except `check`, `prompt` and `render` talks to the daemon serving
`--dir DIR` (default: the current directory). Exit codes: 0 done; 1 the program has errors or
the command failed (for `status`: the page has a problem); 2 bad usage; 3 `wait` timed out.
`htmx-oui help COMMAND` lists flags.

If `htmx-oui` is not on PATH, it installs from a clone of the htmx-oui repository with
`go install ./cmd/htmx-oui`, into `$(go env GOPATH)/bin`.

## Start

1. Learn the language once per session. `htmx-oui prompt --bindings` prints OpenUI's own
   system prompt with the parts for `$variables`, `@Set`, `@Reset` and the built-in functions
   (`@Count`, `@Sum`, ...); plain `htmx-oui prompt` leaves those out. If `DIR/tools` holds
   data tools (see "Live data"), use `htmx-oui prompt --dir DIR` instead: it adds `Query`,
   `Mutation`, `@Run` and the list of tools, plus everything `--bindings` adds. Add
   `--edit-mode` for upstream's rules on sending only changed statements (for `patch`).
2. The prompt is written for a chat reply ("Your ENTIRE response must be valid openui-lang
   code"). Here it applies to the file: write only the program to `DIR/<name>.oui`, with no
   code fences and no prose.
3. After writing the first page, run `htmx-oui open <name> --dir DIR`. It prints the page URL,
   or fails with "no daemon serves DIR". Then start one in the background with
   `htmx-oui serve DIR` and run `open` again; page commands wait up to 2 s for a daemon that
   is starting. If `serve` fails with "port 7323 is in use", add `--addr 127.0.0.1:PORT` with
   another port. `serve` logs page URLs only when it starts; for a page added later, use
   `open`. The daemon's root URL lists every page. Give the person the URL once. If you
   restart the daemon, open tabs reload themselves within a few seconds; the person doesn't
   need a new URL. To stop a daemon you started, `kill` the `pid` in
   `DIR/.htmx-oui/daemon.json`. Pages follow the browser's light or dark setting; if the person
   asks for one mode, start the daemon with `--mode light` or `--mode dark` (`status` shows it
   as `theme`). If you run in a container or on another machine and the person's browser
   reaches the daemon through a forwarded port or another hostname, start it with
   `--allow-host NAME:PORT` as the person's URL has it (and `--addr 0.0.0.0:PORT` if the
   browser isn't on this machine's loopback); otherwise every request is refused. In a
   container with a published port (`docker run -p`), the URL is often
   `http://localhost:PORT`: pass `--allow-host localhost:PORT` too, because the requests
   come from the container's gateway, not loopback. Anyone who reaches the port under that
   name can open and answer the pages.

The default library's root is `Stack`. For the chat library (root `Card`), put `// lib: chat` on
the first line of the file and add `--library chat` to `prompt`.

## Change a page

| To | Do |
|---|---|
| Show something new or rewrite it | Write `DIR/<name>.oui`. The page updates within about 100 ms. |
| Check before showing | `htmx-oui check - --dir DIR < draft.oui` (or a file outside DIR). Prints errors as JSON; exit 1 on errors. Then write the file. With `--dir`, `check` uses the library and widgets of the daemon serving DIR. |
| Change a few statements | `htmx-oui patch <name> --dir DIR` with only the changed statements on stdin. They replace the statements of the same name, new names are added, `name = null` deletes one, and statements root no longer reaches are removed (`dropped` lists those that came from your patch). The result is written even when it has errors (exit 1), so fix them with another patch. |
| Show a long program as you write it | Pipe it into `htmx-oui stream <name> --dir DIR`. The page draws as it arrives; end of input ends the stream and writes the file. |

Whole-file writes are fine. Edits never wipe what the person has typed, and never move
their scroll position or focus. Don't write a page's file while a `patch` or `stream` of that
page is running: the patch or stream writes the file when it ends and your write is lost.

After every change, run `htmx-oui status <name> --dir DIR`; it reads the file you just wrote.
A statement with an error can drop out of the page while the rest stays up, so a page can
look almost right and still be missing a part. `status` prints `"ok": false` and exits 1 when
any of these is present:

- `errors`: parser, runtime, query and tool errors; each names the statement and the error
  code.
- `unresolved`: names you referenced but never defined. They render as nothing and are not
  errors, so `check` and `patch` still exit 0; they also print them on stderr.
- `orphans`: statements root doesn't reach, so they aren't shown.
- `incomplete`: the program ends mid-statement.
- `libraryError`: the `// lib:` line names no library.
- `widgetsError`: a `--widgets` dir changed and didn't load; see [widgets.md](widgets.md).
- `render.errors`: a component failed on the server.
- `client.errors`: script errors the browser reported.

`ok` doesn't cover drawing: also check that each entry of `client.islands` (charts,
widgets) has `"status": "mounted"` and a non-zero `width` and `height`.
`client` comes from a browser tab that has the page open, else from the one used last.
`browsers` counts the tabs open now; if it is 0, the person has closed the page (or never
opened it: then `session` is null and `client` is empty). `library` names the library the
page uses, and `theme.shown` the mode (`light` or `dark`) the tab shows.

## Hear back

| To | Do |
|---|---|
| Wait for the next click or submit | `htmx-oui wait <name> --dir DIR [--timeout 90s]` prints one event and exits; exit 3 on timeout (default 90s). |
| See what happened so far | `htmx-oui events <name> --dir DIR [--since SEQ]` prints a JSON array. |
| Read what is typed but not submitted | `htmx-oui state <name> --dir DIR` |

Each `wait` prints the event after the one the previous `wait` printed, so calling it in a
loop gives you every event, in order, even those that arrived while you were busy. `events`
doesn't change what the next `wait` prints, and a daemon restart doesn't either. Give
`--timeout` a value below your shell's time limit and call `wait` again on exit 3.

No event is skipped, but one can come twice: after a `wait` was killed or the daemon
restarted, the next `wait` prints again an event that may already have reached you. Keep the
last `seq` you handled and ignore an event whose `seq` is not above it. Run one `wait` per
page at a time.

Buttons reach you through actions. A form's submit button:

```
form = Form("signup", Buttons([send]), [FormControl("Name", Input("name", "Your name"))])
send = Button("Send", @ToAssistant("sent"))
```

prints, when clicked:

```json
{
  "seq": 2,
  "page": "hello",
  "session": "fb0633521005c2af",
  "time": "2026-12-08T20:30:42.158571329Z",
  "gen": 1,
  "sourceHash": "8bb55e89ffed",
  "event": {
    "type": "continue_conversation",
    "params": {},
    "humanFriendlyMessage": "sent",
    "formState": {"signup": {"name": {"value": "Ada"}}},
    "formName": "signup"
  }
}
```

- `.event.humanFriendlyMessage` is the `@ToAssistant` message; `@ToAssistant("picked", {id: 42})`
  puts the second argument in `.event.params.context`.
- `.event.formState` maps form name to field name to `{"value": ...}`; `.event.formName` is
  the form the button is in. For a button inside a form, `formState` holds only that form.
  For a button outside any form it holds every form and, at the top level, each
  `$variable`: `{"vote": {...}, "$day": 3}`. A `$variable` bound to a field's `value` or to a
  widget is the simplest way to read what the person picked.
- Each `@OpenUrl(url)` step of an action opens its URL in a new tab and logs
  `{"type": "open_url", "params": {"url": ...}}`.
- `sourceHash` is the first 12 hex digits of the SHA-256 of the program the person was
  looking at; compare it with the `sourceHash` from `status`. `gen` counts program changes
  within one browser tab and can't be compared across tabs. A click on a version older than
  the current file is dropped, so you never receive an answer to a question you have since
  replaced.

## Live data

`Query("tool", args, defaults)` reads from `DIR/tools/<tool>.json`, a static JSON result you
write. Change the JSON file to change the data: open pages refetch the queries that use it,
with no reload. With `serve --allow-exec-tools`, an executable `DIR/tools/<tool>` is run
instead: arguments as JSON on stdin, result as JSON on stdout, 30 s limit. Only use
executables when the person asked for live data from a command.

## Conventions

- One page per topic, named for it: `build-health.oui`, not `page1.oui`. Reuse the page when
  the topic continues, so the person keeps one tab. Give a new question a new form name: a
  tab keeps what was typed into a form name, and a reused name comes up filled in.
- After you read an event, change the page to show what you received (for example "Got it:
  shipping v2"). Otherwise the page looks the same after the click, and the person can't tell
  it landed.
- Ask one question per page when you need a decision, and put the choices in buttons.
- Prefer upstream components (charts, tables, forms) to text. Don't put a summary in the
  page that you also write in chat.
- To hand someone a copy, `htmx-oui render --standalone DIR/<name>.oui > name.html` makes
  one self-contained file. Tabs and tables still switch in it; buttons and forms don't.

## Your own components: widgets

If upstream's components can't show something, start the daemon with `--widgets WDIR` and
declare a widget there: a component the browser draws with a script, which programs then use
like any other. See [widgets.md](widgets.md).

## Extras

`htmx-oui extras` lists further prompts built into the binary, outside OpenUI itself: the
visualizer-pad working loop, and guidance for zoomable d3 views. `htmx-oui extras NAME`
prints one; read it when its summary matches the task.
