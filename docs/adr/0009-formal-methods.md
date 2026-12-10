# 0009: TLA+ for the concurrent parts; no Lean

Status: Accepted

## Decision

The concurrent parts of the daemon are model-checked with TLC: four small TLA+ models in
`formal/`, each checked by `formal/check.sh` (pinned tla2tools v1.7.4, SHA-256 checked; about
4 minutes on 4 cores). Each model follows the code's steps, not the docs: where the code
takes a lock, reads a file, or releases a lock between two steps, so does the model.

`check.sh` runs three kinds of config:

- holds: TLC finds no violation. With `Mutation = "none"` a model is the code. The configs
  under `formal/regressions/` are the ones that found bugs, since fixed; they now hold.
- bug (`formal/bugs/`): TLC must find the named property violated: a limit of the code's
  design that the model reproduces; the config's comment says which. One is left:
  `FileSync-editorLost`.
- teeth (`formal/mutations/`): a `Mutation` constant breaks one rule; TLC must find the
  property that depends on it violated. Every property has one (TypeOK, a type invariant,
  does not). Some mutations put back what the code did before a fix (`noRetry`,
  `suppressLast`, `runNoLock`, `oldRun`, `ackOnSend`, `truncSave`, `oldCreate`, `oldEvict`),
  so each bug a fix closed is still shown to break its property.

When a model finds a bug, the fix goes into the code with a Go regression test where one can
be written; the model takes the fix (its config becomes a holds run under `regressions/`), and
a mutation that puts the old behaviour back keeps the property's teeth.

`formal/check.sh SessionSync` (any list of module names) runs only those models' configs.
Trace checking (below) checks that the code's real runs are behaviours of the models.

### SessionSync.tla: one view, one browser

File generations, a session's versions, one browser view, one field, clicks, one query.
Requests are sent one at a time (the hx-sync queue); responses and SSE pushes arrive in any
order; responses are never lost; pushes go through a one-render slot (an unread push is
replaced). A field edit is pending from the moment it is queued (oui.js counts it in
htmx:confirm) and is released once: when its answer arrives (beforeSwap), when it is
superseded (an input request followed in the queue by another input of the same field is not
sent), or when another request of the field takes over from it after its request failed. A
request that fails to reach the server (no connection: afterRequest with status 0) leaves its
edit pending; oui.js sends the field's value again later (with backoff, and at once when the
SSE stream reopens or the browser goes online) as a new edit, which releases the failed one,
unless the user edits the field first (that edit takes over). The model keeps the code's
counter and a ghost set of released edits.

Properties: `TypedValueStays` (a render never overwrites the field while an edit is pending),
`ReleasedOnce` (the counter equals the edits queued and not released), `VersionMonotone`,
`GenMonotone`, `UserValueSurvivesReload` (spec 5.1), `QueryNotStale` (spec 6.1),
`ActionMatchesRender` (a click runs only against the generation it was rendered from),
`ConvergedAtRest` (also after failed edit requests: the field's value reaches the server),
and the liveness `EventuallyQuiet`. The mutation `pendingFromSend` (the old oui.js rule:
pending only from send) breaks `TypedValueStays`: an edit queued behind a request, then a
push from a file reload, resets the field. `noRetry` (the old oui.js: a failed edit is
released and never sent again) breaks `ConvergedAtRest`: the server keeps the older value,
and the next render resets the field.

Assumed: each server step is atomic (the code runs a click's action plan with the session lock
released while tools are called); one field that every generation keeps (the code applies an
older generation's edit only while the field at its path has the same type, form and name);
no mutations; only network failures (a request that reaches the server and fails there is
released and not sent again).

Steps that model checking leaves out, to keep the state space small, and trace checking turns
on (`MaxOthers`, `MaxTicks`, `MaxConnects`, `MoreSteps`, all 0 or FALSE in the configs): the
SSE stream as a slot plus the pushes written and not yet read (`wire`), the stream
(re)connecting (subscribe, then the current render sent), requests of other fields and
components, renders that change nothing modelled (a query result, a timer), `change` edits
(only `input` edits supersede), a lost click or other request, and an action that writes the
field. With these off the browser reads the slot in one step (`SplitSSE`), which keeps the
default configs at their size (the split costs ten times the states). A dropped (stale)
click is answered with the current render. Trace checking found one
gap that made the model miss code behaviour: an edit request could fail only when no failed
edit was waiting to be sent again; oui.js releases the older one and retries the newer
(`regressions/SessionSync-twoFails.cfg` covers two failures).

### FileSync.tla: the file and the loaded program

The file on disk (abstract contents: a base plus the set of patches merged in), the agent's
editor (atomic writes, and truncate-then-write), `patch` (under the page lock: read, merge,
write atomically, setPage, answer), `stream` (under the page lock: setPage each chunk as
streaming; at the end write the file and setPage; on a failed body restorePage reads the file
and setPages it), the watcher (after an event: read, read again; retry if they differ or if
the file went empty; else report, also a read equal to its own last report), Server.Run
applying each report under the page lock and only if the file still holds it
(applyChange), and the API's catchUp before a command answers (read the file; take the page
lock, waiting while Run applies a report and giving up while a patch or stream holds it;
compare with the page record, read again, setPage). setPage is two steps as in the code: the
page record (doing nothing for the text it has), then each view; a per-page mutex holds
across both, so no setPage starts between another's steps. One view with a browser stands
for all views.

Properties: `NoPatchLost` (an answered patch's statements are in the file unless a later
whole-file write replaced them), `RenderOnce` (setPage never gives a view the program it
already has), `ConvergedAtRest` (at rest the page record and the view hold
the file), `AnswerFresh` (an answer reflects every write the agent completed before asking,
when no other writer was active around the call), `RestoreFresh` (an aborted stream never
wipes a write that came in during the stream), `EventuallyQuiet`.

The code keeps all of them. One design limit stays (`bugs/FileSync-editorLost.cfg`,
`NoEditorWriteLost`): the editor does not take the page lock, so an editor write between a
patch's read and its write is overwritten. Agents should not edit a file while a patch of it
runs.

Bugs the model found, fixed in internal/server and internal/watch with Go regression tests
(`internal/server/sync_test.go`, `fault_test.go`, `internal/watch/watch_test.go`); each
config is now a holds run under `regressions/`, and a mutation puts the old behaviour back:

- revert: after a patch, the editor wrote back the text the watcher last reported; the
  watcher reported nothing, and the page kept the patched program until a command caught up.
  Fixed: the watcher reports every settled read (mutation `suppressLast`).
- runRace: Server.Run setPage'd without the page lock, so a patch's setPage could land after
  Run applied a newer file, and two setPage calls could reach a view in the other order (the
  later setPage of the newer text then did nothing, as the page record had it). Fixed: Run
  applies a report under the page lock, only if the file still holds it, and setPage is one
  step per page (`runNoLock`).
- stale: two patches in quick succession; the watcher's report of patch 1's file reached Run
  after patch 2's setPage, so the page went back to patch 1's program (rendered a second
  time) until the watcher reported patch 2's file. Fixed by the same (`oldRun`: `runNoLock`
  with setPage calls interleaving).
- answer: catchUp compared the file with the page record, which Run had updated while the
  view had not; the command answered from the view's older program. Run could also apply a
  report older than what catchUp had just loaded. Fixed: catchUp waits for a report being
  applied instead of giving up (`runNoLock`).
- restore: an editor write during a stream reached the page record through Run while the
  view took the stream's chunk last; restorePage then did nothing and the view kept the
  partial, streaming program (`oldRun`).

Assumed: no removals (the 750 ms grace, restorePage removing the page), no library change, the
watcher's channel never fills (a blocked send would let two settles race), and a truncating
editor finishes its write within the empty-file grace. One settle runs at a time: the code
had two when a settle's timer fired but its goroutine had not yet run as a newer file event
came (under load), and both reported the file: Run took the same report twice (trace checking
found it under load), and could take an older one after a newer. A settle now stands down when a newer one is
scheduled (watch.go's `gen`). A write can still raise a second file event that comes late,
after the watcher has read the write (truncate then write, a chmod or touch after it): the
model has it (WatchLate, at most one per write), and the file is reported again. Every
setPage caller in the model holds the page lock, so the per-page setPage mutex adds nothing
there; in the code it also covers setPage called without the lock (the startup scan, tests).

For trace checking, `Streams` counts streams (one after another) and `MoreSteps` allows more
chunks per stream, a stream aborted before its first chunk, and a patch after a patch; the
editor's texts, the stream's text and the merge are operators a trace spec replaces with the
hashes the log names.

### WaitCursor.tla: the event log and the wait cursor

Append (under l.mu: load, seq++, append the line, wake waiters), concurrent bare `wait`
callers, timeouts, a daemon crash at any step (memory and responses on the way lost, files
kept), restart (load: the cursor file's number if it parses and is not past the last event,
else the last event), and `wait` clients killed at any point. A cursor wait: Next under l.mu
takes the first event after the cursor that is neither acknowledged nor being sent to another
wait, and marks it as being sent; the handler sends it and unmarks it; the CLI prints it, then
acknowledges it (`POST /api/events/NAME?ack=SEQ`). Ack, under l.mu, moves the cursor past
every event acknowledged without a gap and saves the cursor file by temp file and rename (an
error is ignored). An event sent and never acknowledged goes to the next wait again.

Properties: `NoSkip` (every event the cursor has passed was printed), `RepeatOnlyAfterFault`
(an event is printed twice only after a daemon crash, a killed wait, or a wait that asked
while another had the event and had not acknowledged it yet) and, with one wait at a time
and no faults, `NoDuplicate`. The code keeps them all, with crashes and killed clients:
delivery is at least once.

Bugs the model found, fixed (events.go, apiEvents and apiAck in server.go, the wait command),
now holds runs under `regressions/`:

- truncate: the cursor file was written with os.WriteFile (truncate, then write); a crash in
  between left it empty, the cursor jumped to the last event at restart, and every event not
  yet printed was skipped. Fixed by temp file and rename (mutation `truncSave`).
- lostResponse: the cursor moved when a wait took the event, before the CLI printed it; a
  crash, a killed `wait` or a cancelled request in between skipped it. Fixed by the
  acknowledgement (mutation `ackOnSend`).
- saveFails: a failed cursor save followed by a restart prints the events since again;
  allowed under at-least-once, and none is skipped.

Assumed: process crashes only (an OS crash that loses unsynced writes could also repeat
events); `--since` reads are not modelled (they don't move the cursor).

### Views.tla: several views of a page

Several tabs, each page load creating a view; the cap (small: 2 for the code's 16); eviction
(count the views; while at the cap, pick ones with no browser connected, then drop each one
only if it still has none, checked under the lock subscribe takes: closeIfIdle; a closed view
refuses a browser, which gets "gone"); newSession (read the program and register the view in
one step under s.mu, as setPage changes the program and lists the views; then render);
setPage (setSource on each view: a connected view applies and pushes into its one-render
slot, an unconnected one keeps the program pending); the SSE connection (subscribe,
syncLocked applies a pending program, send the current render; "gone" for a view that no
longer exists, and the tab reloads); dropped connections and closed tabs.

Properties: `ConnectedLatest` (a connected view at rest shows the latest program),
`EvictOnlyIdle` (eviction never drops a view with a browser connected). The code keeps both.
Bugs the model found, fixed in session.go and server.go, now holds runs under
`regressions/`:

- create: the program changed while newSession rendered a new view; setPage's list of views
  did not have it yet, and the view kept the older program (mutation `oldCreate`).
- evict: evictViews checked that a view had no browser, the browser connected, and
  evictViews then dropped it; the tab got "gone" and reloaded (mutation `oldEvict`). gc,
  which drops views idle for 5 minutes, now uses the same check.

Assumed: any idle view may be evicted (the code takes the least recently seen); gc is not
modelled (it uses evictViews' check); the 10 s limit on "gone" reloads is not modelled.
With `MoreSteps` (trace checking only), a request other than the SSE stream (an event, the
status API) applies a program kept as pending (`ServeApply`).

## Trace checking

The models are checked against the code's real runs too. With `HTMX_OUI_TRACE=FILE` the daemon
appends one JSON line per protocol step to FILE (`internal/server/trace.go`; off by default,
and then each site costs a nil check). The page then carries `data-oui-trace`, and oui.js posts
its own steps (an edit queued, a request sent or superseded or failed, a render applied or
dropped, with the shown value and pending count of the fields the user edited) to
`POST /trace` with a synchronous request, so the log is in causal order. Values are hashes
(FNV-1a in the browser, a 12-hex SHA-256 prefix in the daemon); no text, secret or credential
is logged. Steps per model:

- FileSync (`fs.*`): patch read/write/answer, stream lock/write/answer/restore, the watcher's
  reports Run applied or dropped as stale, catchUp's reads, lock attempts and checks, setPage
  (with the actor and whether it changed the page).
- SessionSync (`ss.*`, `b.*`): a view's renders (first, reload, deferred sync, loop), events
  handled (applied or dropped), the SSE stream (subscribe, open, send, close), and the
  browser's steps above.
- WaitCursor (`wc.*`): load (cursor found), append, Next (event taken or none), sent, ack (new
  cursor), timeout and client gone.
- Views (`views.*` and the above): eviction (views tried and dropped), view creation (by page
  load), drops and why, setPage's list of views, setSource applied or kept pending.

`formal/tracecheck` (Go) splits the logs into one trace per model instance (a page of a run;
a view; a page of a state directory across runs, a new run being a crash and restart), writes
it as a TLA+ module (`TraceData`) and runs TLC with `formal/trace/<Model>Trace.tla`. A trace
spec extends the model: each logged step must be taken by the model action it names, with the
logged values (versions are renumbered per view; hashes stand for texts), and steps the log
cannot show (the agent's editor, the watcher reading, the CLI printing, a file write the view
sees later) may happen between logged steps. The invariant `TraceMatched` is violated once
every step is taken: violated means accepted, "no error" means rejected, and tracecheck names
the first step no behaviour could take. Constants (bounds, values) come from the trace; the
knobs above are overridden in the generated cfg. A trace ends early, with a note, where the
model stops (a library change, a page removed, a test calling setPage or the API directly,
two API calls catching up at once, the watcher's empty-file grace expiring); its first 200
steps are checked (`-max`). A TLC run explores at most 20 million distinct states (`-states`)
looking for the steps, and reports an error past that: a bound on work, not time, so a slow
machine gives the same verdicts.

`formal/trace-check.sh` runs `go test ./internal/server`, `agent-loop.mjs --seed 1` and the
`edit`, `forms`, `client` and `query` interaction groups with the log on, then tracecheck
(about 6 minutes on 4 cores; `--go-only` without the browser). It also counts, per model, the
kinds of step the accepted traces took (`formal/tracecheck/coverage.go`; the setPage actors
count apart) and fails when a kind the code logs is in no accepted trace, or a model has fewer
than 100 accepted steps: a suite that stops reaching a step, or whose traces all end early,
no longer passes silently. A few kinds are allowed unseen (`fs.cu.fail`, `fs.patch.fail`: a
read or write error; `ss.sync`: a deferred sync, timing-dependent), and `--go-only` also
allows the browser-only ones. `go test ./formal/tracecheck` checks the lists against the log
calls in `internal/server` and `oui.js`.

Assumptions the models make but do not check have Go tests instead
(`internal/server/assumptions_test.go`): a slow tool during a click while the program is
edited and clicked again (the edit is applied at once, the second click does nothing as
upstream's double-submit guard, the plan continues across the edit); a watcher burst larger
than its channel while Run is stalled (every page converges); a truncating editor slower than
the empty-file grace (the page is empty meanwhile; a command right after the write answers
the new program); a removed page file; a stream whose body fails. SessionSync does not need the
`Mutation` component's tool calls modelled: the click and the edit each run whole
under the view's lock, and the tests pin the rest. Its teeth: an
oui.js that counts an edit as pending only once sent (the model's `pendingFromSend`, the old
code) gives `edit.mjs` traces that are rejected at the first render applied while an edit was
queued (the log's pending count is 0, the model's 1).

## No Lean

Streaming-equals-batch is better checked by splitting every fixture at every byte offset and
comparing with the batch parse (and with upstream lang-core in Node).
