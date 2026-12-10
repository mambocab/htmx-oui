------------------------------ MODULE SessionSync ------------------------------
(***************************************************************************)
(* The sync protocol between a page file, a server session and one browser *)
(* view in htmx-oui (ADR 0002, ADR 0009).                                  *)
(*                                                                         *)
(* Server: one session per page view. It holds the state store, the latest *)
(* file generation it has applied, and a version counter. Every change     *)
(* (file reload, user input, click, query result) is one atomic step that  *)
(* bumps the version and produces a render stamped with that version.      *)
(* Renders reach the browser two ways. A response to the browser's request *)
(* is never lost, but responses and pushes may arrive in any order. A push *)
(* (file reload, query result) goes over SSE through a one-render slot: a  *)
(* push the browser has not read yet is replaced by the new one, so a slow *)
(* browser skips renders but always gets the latest (session.pushLocked). *)
(* The SSE handler takes a push from the slot and writes it to the stream  *)
(* (the wire), which the browser reads in order: a push already taken is   *)
(* not replaced. A (re)connection drops the slot and the wire and sends    *)
(* the current render at once (handleSSE).                                 *)
(*                                                                         *)
(* Browser: sends requests one at a time (hx-sync queue), so requests are   *)
(* never reordered among themselves. It keeps a local value for the one     *)
(* input field. An edit is pending from the moment it is queued until it is *)
(* released, once: when its answer arrives, when it is superseded (an input *)
(* request followed in the queue by another input request of the same      *)
(* field is not sent), or when another request of the field takes over     *)
(* from it after its request failed (assets/js/oui.js: pending is counted  *)
(* in htmx:confirm, released in configRequest, beforeSwap and confirm). A  *)
(* request that fails to reach the server (no connection) leaves its edit  *)
(* pending, and the browser sends the field's value again later (a new     *)
(* edit, which releases the failed one), unless the user edits the field   *)
(* first (that edit takes over). It applies a render only if its version is newer than the *)
(* one shown, and it never overwrites the field's value while an edit is    *)
(* pending (the morph skips that field).                                    *)
(*                                                                         *)
(* Clicks: the user clicks a button of the render shown. The click carries *)
(* the source generation of that render (oui.js stamps it when the user     *)
(* acts, so a click queued behind a slow request keeps it). The server runs *)
(* the click's action only if the generation is still the current one;     *)
(* otherwise the file changed under the click (the button at that path may *)
(* now be another one) and the click is dropped, answered with the current  *)
(* render.                                                                   *)
(*                                                                           *)
(* Query: its argument comes from the state. Fetches can return out of      *)
(* order; a result for arguments other than the current ones is discarded *)
(* (spec 6.1).                                                              *)
(*                                                                           *)
(* Not modeled (internal/server/session.go):                                 *)
(* - The code runs a click's action plan with the session lock released, so *)
(*   a slow tool call doesn't block the page. A file reload or another event *)
(*   can render while the plan runs. Here a click is one atomic step: the   *)
(*   model checks which generation the plan comes from, not what the steps  *)
(*   after a tool call see.                                                 *)
(* - The code applies an edit from an older generation only while the field *)
(*   at its path has the same type, form and name. Here the one field exists *)
(*   with the same identity in every generation, so edits apply always.     *)
(* - A request that reaches the server and fails there (an error status)   *)
(*   is released and not sent again; only network failures are modeled.    *)
(* - Requests of other fields and components, renders that change nothing  *)
(*   modeled (another query, a timer), SSE reconnections, change edits,   *)
(*   and lost requests of other components are steps of the model, off by *)
(*   default (MaxOthers, MaxTicks, MaxConnects, MoreSteps) to keep the     *)
(*   state space small; trace checking turns them on.                       *)
(* The file side (watcher, patch, stream) is FileSync.tla; several views of *)
(* a page are Views.tla.                                                    *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS
    Values,      \* values the user can type into the field
    Defaults,    \* defaults a file generation can declare for the field's state
    MaxGen,      \* bound on file generations
    MaxEdits,    \* bound on user edits
    MaxClicks,   \* bound on user clicks
    MaxFails,    \* bound on edit requests that fail (network error: never reach the server)
    Mutation     \* "none" for the code; any other value breaks one rule (see MutationNames)

ASSUME Defaults \subseteq Values

(* Each mutation breaks the rule a property depends on; formal/mutations/ has a config per  *)
(* mutation, and check.sh expects TLC to report the named property violated.                *)
MutationNames == {"none",
    "pendingFromSend",    \* TypedValueStays: an edit counts as pending only once it is sent (the old oui.js)
    "releaseTwice",       \* ReleasedOnce: an answer releases its edit twice (beforeSwap and afterRequest)
    "noGenCheck",         \* ActionMatchesRender: the server runs a click whatever its generation
    "slotKeepsOld",       \* ConvergedAtRest: a push does not replace one the browser has not read
    "noVersionCheck",     \* VersionMonotone: the browser applies every render it gets
    "genOnStale",         \* GenMonotone: a dropped (stale) render still sets the shown generation
    "reloadOverwrites",   \* UserValueSurvivesReload: a reload applies the file's default anyway
    "acceptStaleQuery",   \* QueryNotStale: any fetch result is accepted
    "reloadSkipsTouched", \* EventuallyQuiet: the server skips a reload once the user wrote the state
    "noRetry"}            \* ConvergedAtRest: a failed edit is released and never sent again (the old oui.js)
ASSUME Mutation \in MutationNames

(* Steps of the code that model checking leaves out (0, FALSE) to keep the state space small; *)
(* trace checking (formal/trace/SessionSyncTrace.tla) sets them from the log.                  *)
MaxOthers == 0      \* requests of other fields and components: they change nothing modeled
MaxTicks == 0       \* renders that change nothing modeled (another query, a timer, a catch-up)
MaxConnects == 0    \* SSE (re)connections
MoreSteps == FALSE  \* change edits, superseded and lost requests of other components
EditTypes == IF MoreSteps THEN {"input", "change"} ELSE {"input"}
(* The SSE handler writing a push (SSEWrite) and the browser reading it later are two steps *)
(* only with these on; otherwise the browser reads the slot in one step, which costs a tenth *)
(* of the states and keeps every property's counterexamples (a written push is read in    *)
(* order, so the split adds only delay).                                                    *)
SplitSSE == MoreSteps \/ MaxConnects > 0

NoValue == "none"

VARIABLES
    fileGen, fileDefault,       \* the file on disk: generation and declared default
    sGen, sVal, sTouched, sVer, \* server: applied generation, state value, user-written flag, version
    sQueryArg, sQueryRes,       \* server: current query argument, accepted result (an argument)
    inflightFetches,            \* set of query arguments being fetched
    net,                        \* responses in flight to the browser: set of [ver, val, gen, ack]
    sse,                        \* the SSE slot: {} or the one push the SSE handler has not taken
    wire,                       \* pushes the SSE handler wrote and the browser has not read (in order)
    reqs,                       \* requests in flight to the server (set of [kind, seq, val, gen, ty])
    bQueue,                     \* browser queue of events not yet sent (sequence of [kind, seq, val, gen, ty]);
                                \* kind "edit" (the field), "click" or "other"; ty: an edit's event type
    bShownVer, bShownGen,       \* browser: version and generation of the shown render
    bShownVal,                  \* browser: value displayed in the field
    bLocal, bSeq,               \* browser: the field's DOM value, edits queued so far (seq of the last)
    pendingN,                   \* browser: the field's pending edit count (oui.js `pending`)
    released,                   \* ghost: seqs of the edits released (answered, superseded, taken over)
    bTyped,                     \* ghost: the last value the user typed
    retry,                      \* the seq of an edit whose request failed, to be sent again; or 0
    edits, clicks, fails, others, ticks, conns,
    opening,                    \* an SSE connection has subscribed and not sent the current render yet
    lastRun                     \* ghost: the last action run: [shown, ran] generations, or NoRun

vars == <<fileGen, fileDefault, sGen, sVal, sTouched, sVer, sQueryArg, sQueryRes,
          inflightFetches, net, sse, wire, reqs, bQueue, bShownVer, bShownGen, bShownVal,
          bLocal, bSeq, pendingN, released, bTyped, retry, edits, clicks, fails, others, ticks, conns,
          opening, lastRun>>

NoRun == [shown |-> 0, ran |-> 0]

Render(ack) == [ver |-> sVer + 1, val |-> sVal, gen |-> sGen, ack |-> ack]
Current == [ver |-> sVer, val |-> sVal, gen |-> sGen, ack |-> 0]   \* the last render, sent again

(* A push replaces the one in the SSE slot, if the browser has not read it. *)
PushLatest(r) == sse' = IF Mutation = "slotKeepsOld" /\ sse # {} THEN sse ELSE {r}

(* The pending count: the code counts an edit from the moment it is queued; the old code *)
(* counted it only once its request was sent.                                          *)
AtSend == Mutation = "pendingFromSend"
Dec(n, k) == IF n >= k THEN n - k ELSE 0

Init ==
    /\ fileGen = 1 /\ fileDefault \in Defaults
    /\ sGen = 1 /\ sVal = fileDefault /\ sTouched = FALSE /\ sVer = 1
    /\ sQueryArg = fileDefault /\ sQueryRes = NoValue /\ inflightFetches = {fileDefault}
    /\ net = {} /\ sse = {} /\ wire = <<>>
    /\ reqs = {} /\ bQueue = <<>>
    /\ bShownVer = 1 /\ bShownGen = 1 /\ bShownVal = fileDefault
    /\ bLocal = fileDefault /\ bSeq = 0 /\ pendingN = 0 /\ released = {} /\ bTyped = NoValue
    /\ retry = 0 /\ edits = 0 /\ clicks = 0 /\ fails = 0 /\ lastRun = NoRun
    /\ others = 0 /\ ticks = 0 /\ conns = 0 /\ opening = FALSE

(* Variable groups, for UNCHANGED. *)
fileVars == <<fileGen, fileDefault>>
serverVars == <<sGen, sVal, sTouched, sVer, sQueryArg, sQueryRes, inflightFetches, lastRun>>
browserVars == <<bQueue, bShownVer, bShownGen, bShownVal, bLocal, bSeq, pendingN, released, bTyped,
                 retry>>
countVars == <<edits, clicks, fails, others, ticks, conns, opening>>

(* The agent rewrites the file, possibly with a new default for the state. *)
FileWrite ==
    /\ fileGen < MaxGen
    /\ fileGen' = fileGen + 1
    /\ fileDefault' \in Defaults
    /\ UNCHANGED <<serverVars, net, sse, wire, reqs, browserVars, countVars>>

(* The watcher delivers the settled file; the server reparses and pushes. A  *)
(* default only applies when the user has not written the value (spec 5.1). *)
ServerReload ==
    /\ sGen < fileGen
    /\ Mutation = "reloadSkipsTouched" => ~sTouched
    /\ sGen' = fileGen
    /\ sVal' = IF sTouched /\ Mutation # "reloadOverwrites" THEN sVal ELSE fileDefault
    /\ sQueryArg' = sVal'
    /\ inflightFetches' = IF sQueryArg' # sQueryArg THEN inflightFetches \cup {sQueryArg'} ELSE inflightFetches
    /\ PushLatest([ver |-> sVer + 1, val |-> sVal', gen |-> fileGen, ack |-> 0])
    /\ sVer' = sVer + 1
    /\ UNCHANGED <<fileVars, sTouched, sQueryRes, lastRun, net, wire, reqs, browserVars, countVars>>

(* The user types: the field shows it at once and an edit is queued; it is pending from now. *)
(* (Edits apply in any generation, so their generation is not modeled: gen 0.)               *)
UserEdit ==
    /\ edits < MaxEdits
    /\ \E v \in Values :
        /\ bLocal' = v /\ bShownVal' = v /\ bTyped' = v
        /\ bSeq' = bSeq + 1
        /\ \E ty \in EditTypes :
            bQueue' = Append(bQueue, [kind |-> "edit", seq |-> bSeq + 1, val |-> v, gen |-> 0, ty |-> ty])
    \* a failed edit of the field waiting to be sent again: this one takes over (and releases it)
    /\ pendingN' = IF AtSend THEN pendingN ELSE pendingN + 1 - (IF retry # 0 THEN 1 ELSE 0)
    /\ released' = IF retry # 0 THEN released \cup {retry} ELSE released
    /\ retry' = 0
    /\ edits' = edits + 1
    /\ UNCHANGED <<fileVars, serverVars, net, sse, wire, reqs, bShownVer, bShownGen, clicks, fails, others,
                   ticks, conns, opening>>

(* The user clicks a button of the shown render; the click carries its generation. *)
UserClick ==
    /\ clicks < MaxClicks
    /\ bQueue' = Append(bQueue, [kind |-> "click", seq |-> 0, val |-> NoValue, gen |-> bShownGen, ty |-> ""])
    /\ clicks' = clicks + 1
    /\ UNCHANGED <<fileVars, serverVars, net, sse, wire, reqs, bShownVer, bShownGen, bShownVal, bLocal,
                   bSeq, pendingN, released, bTyped, retry, edits, fails, others, ticks, conns, opening>>

(* The user acts on another field or component (its request changes nothing modeled). *)
UserOther ==
    /\ others < MaxOthers
    /\ bQueue' = Append(bQueue, [kind |-> "other", seq |-> 0, val |-> NoValue, gen |-> bShownGen, ty |-> ""])
    /\ others' = others + 1
    /\ UNCHANGED <<fileVars, serverVars, net, sse, wire, reqs, bShownVer, bShownGen, bShownVal, bLocal,
                   bSeq, pendingN, released, bTyped, retry, edits, clicks, fails, ticks, conns, opening>>

(* An input edit whose next queued request is an input edit of the same field is superseded: *)
(* it is not sent, and it is released (oui.js dequeue; the model has one field).            *)
Superseded == Len(bQueue) >= 2 /\ bQueue[1].kind = "edit" /\ bQueue[2].kind = "edit"
              /\ bQueue[1].ty = "input" /\ bQueue[2].ty = "input"
(* A request of another component may be superseded by the next one (the same field). *)
OtherSuperseded == MoreSteps /\ Len(bQueue) >= 2 /\ bQueue[1].kind = "other" /\ bQueue[2].kind = "other"

(* hx-sync queue: take the next request when nothing is in flight. *)
BrowserSend ==
    /\ reqs = {} /\ bQueue # <<>>
    /\ bQueue' = Tail(bQueue)
    /\ IF Superseded
       THEN /\ released' = released \cup {Head(bQueue).seq}
            /\ pendingN' = IF AtSend THEN pendingN ELSE Dec(pendingN, 1)
            /\ UNCHANGED reqs
       ELSE \/ /\ reqs' = {Head(bQueue)}
               /\ pendingN' = IF AtSend /\ Head(bQueue).kind = "edit" THEN pendingN + 1 ELSE pendingN
               /\ UNCHANGED released
            \/ OtherSuperseded /\ UNCHANGED <<reqs, pendingN, released>>
    /\ UNCHANGED <<fileVars, serverVars, net, sse, wire, bShownVer, bShownGen, bShownVal, bLocal, bSeq,
                   bTyped, retry, countVars>>

(* An edit request fails before it reaches the server (no connection). The edit stays *)
(* pending, to be sent again (afterRequest); an older failed edit of the field waiting  *)
(* to be sent again is released, as this one is newer (oui.js retryEdit). noRetry: it  *)
(* is released, and that is all.                                                       *)
BrowserFail ==
    /\ fails < MaxFails
    /\ \E e \in reqs :
        /\ e.kind = "edit"
        /\ reqs' = reqs \ {e}
        /\ IF Mutation = "noRetry"
           THEN /\ released' = released \cup {e.seq} /\ pendingN' = Dec(pendingN, 1)
                /\ UNCHANGED retry
           ELSE /\ retry' = e.seq
                /\ released' = IF retry # 0 THEN released \cup {retry} ELSE released
                /\ pendingN' = IF retry # 0 THEN Dec(pendingN, 1) ELSE pendingN
    /\ fails' = fails + 1
    /\ UNCHANGED <<fileVars, serverVars, net, sse, wire, bQueue, bShownVer, bShownGen, bShownVal, bLocal,
                   bSeq, bTyped, edits, clicks, others, ticks, conns, opening>>

(* A request of another component or a click fails before it reaches the server: it is lost *)
(* (oui.js releases it and does not send it again; another field's edit is the other        *)
(* field's business).                                                                        *)
BrowserLose ==
    /\ MoreSteps /\ fails < MaxFails
    /\ \E e \in reqs :
        /\ e.kind # "edit"
        /\ reqs' = reqs \ {e}
    /\ fails' = fails + 1
    /\ UNCHANGED <<fileVars, serverVars, net, sse, wire, browserVars, edits, clicks, others, ticks, conns, opening>>

(* The connection is back: the field's value is sent again as a new edit (counted), and the *)
(* failed one is released.                                                                   *)
BrowserRetry ==
    /\ retry # 0
    /\ bSeq' = bSeq + 1
    /\ \E ty \in EditTypes :
        bQueue' = Append(bQueue, [kind |-> "edit", seq |-> bSeq + 1, val |-> bLocal, gen |-> 0, ty |-> ty])
    /\ released' = released \cup {retry}
    /\ retry' = 0
    /\ UNCHANGED <<fileVars, serverVars, net, sse, wire, reqs, bShownVer, bShownGen, bShownVal, bLocal,
                   pendingN, bTyped, countVars>>

(* The server applies the edit and answers with a render that acks it. (The field *)
(* is the same in every generation, so an edit applies whatever its generation.)  *)
ServerHandleEdit(e) ==
    /\ sVal' = e.val /\ sTouched' = TRUE
    /\ sQueryArg' = e.val
    /\ inflightFetches' = IF e.val # sQueryArg THEN inflightFetches \cup {e.val} ELSE inflightFetches
    /\ net' = net \cup {[ver |-> sVer + 1, val |-> e.val, gen |-> sGen, ack |-> e.seq]}
    /\ sVer' = sVer + 1
    /\ UNCHANGED lastRun

(* With MoreSteps, a click's action (or another component's request) may also write the *)
(* field's state (@Set, @Reset): the server's value changes as a user write does.       *)
ActionSets ==
    \/ UNCHANGED <<sVal, sTouched, sQueryArg, inflightFetches>>
    \/ MoreSteps /\ \E v \in Values :
        /\ sVal' = v /\ sTouched' = TRUE /\ sQueryArg' = v
        /\ inflightFetches' = IF v # sQueryArg THEN inflightFetches \cup {v} ELSE inflightFetches

(* A click runs its action only against the generation it was rendered from; a  *)
(* stale one is dropped. Its answer is the current render with the current       *)
(* version, which the browser already has or gets over SSE, so it is not modeled. *)
ClickCurrent(e) == Mutation = "noGenCheck" \/ e.gen = sGen

ServerHandleClick(e) ==
    /\ IF ClickCurrent(e)
       THEN /\ lastRun' = [shown |-> e.gen, ran |-> sGen]
            /\ ActionSets
            /\ net' = net \cup {[ver |-> sVer + 1, val |-> sVal', gen |-> sGen, ack |-> 0]}
            /\ sVer' = sVer + 1
       ELSE /\ net' = net \cup {Current}   \* dropped: answered with the current render
            /\ UNCHANGED <<sVer, lastRun, sVal, sTouched, sQueryArg, inflightFetches>>

(* Another component's request: it renders, or it is dropped (an edit of a field that is   *)
(* gone) and answered with the current render.                                             *)
ServerHandleOther(e) ==
    /\ \/ /\ ActionSets
          /\ net' = net \cup {[ver |-> sVer + 1, val |-> sVal', gen |-> sGen, ack |-> 0]}
          /\ sVer' = sVer + 1
       \/ net' = net \cup {Current} /\ UNCHANGED <<sVer, sVal, sTouched, sQueryArg, inflightFetches>>
    /\ UNCHANGED lastRun

ServerHandle ==
    /\ \E e \in reqs :
        /\ reqs' = reqs \ {e}
        /\ CASE e.kind = "edit" -> ServerHandleEdit(e)
              [] e.kind = "click" -> ServerHandleClick(e)
              [] OTHER -> ServerHandleOther(e)
    /\ UNCHANGED <<fileVars, sGen, sQueryRes, sse, wire, browserVars, countVars>>

(* A fetch returns. Only a result for the current argument is accepted; the *)
(* new render is pushed.                                                    *)
FetchDone ==
    \E a \in inflightFetches :
        /\ inflightFetches' = inflightFetches \ {a}
        /\ IF a = sQueryArg \/ Mutation = "acceptStaleQuery"
           THEN /\ sQueryRes' = a
                /\ PushLatest(Render(0))
                /\ sVer' = sVer + 1
           ELSE UNCHANGED <<sQueryRes, sse, sVer>>
        /\ UNCHANGED <<fileVars, sGen, sVal, sTouched, sQueryArg, lastRun, net, wire, reqs, browserVars,
                       countVars>>

(* A render that changes nothing modeled (another query's result, a timer, a catch-up render *)
(* of runtime changes) is pushed.                                                             *)
ServerTick ==
    /\ ticks < MaxTicks
    /\ PushLatest(Render(0))
    /\ sVer' = sVer + 1
    /\ ticks' = ticks + 1
    /\ UNCHANGED <<fileVars, sGen, sVal, sTouched, sQueryArg, sQueryRes, inflightFetches, lastRun, net,
                   wire, reqs, browserVars, edits, clicks, fails, others, conns, opening>>

(* The SSE handler takes the push from the slot and writes it. *)
SSEWrite ==
    /\ SplitSSE /\ ~opening
    /\ \E r \in sse : sse' = {} /\ wire' = Append(wire, r)
    /\ UNCHANGED <<fileVars, serverVars, net, reqs, browserVars, countVars>>

(* The SSE stream (re)connects (subscribe): what the old stream had not delivered is gone; *)
(* then (SSEOpen) the current render is sent.                                              *)
SSEConnect ==
    /\ conns < MaxConnects /\ ~opening
    /\ sse' = {} /\ wire' = <<>> /\ opening' = TRUE
    /\ conns' = conns + 1
    /\ UNCHANGED <<fileVars, serverVars, net, reqs, browserVars, edits, clicks, fails, others, ticks>>

SSEOpen ==
    /\ opening
    /\ wire' = Append(wire, Current) /\ opening' = FALSE
    /\ UNCHANGED <<fileVars, serverVars, net, sse, reqs, browserVars, edits, clicks, fails, others, ticks,
                   conns>>

(* The browser applies a render. The answer to an edit releases that edit first (oui.js:  *)
(* beforeSwap), whatever its version. Stale versions are then dropped. The field keeps   *)
(* the user's local value while an edit is pending.                                       *)
Apply(r) ==
    LET pn == IF r.ack = 0 THEN pendingN
              ELSE Dec(pendingN, IF Mutation = "releaseTwice" THEN 2 ELSE 1) IN
    /\ released' = IF r.ack > 0 THEN released \cup {r.ack} ELSE released
    /\ pendingN' = pn
    /\ IF r.ver > bShownVer \/ Mutation = "noVersionCheck"
       THEN /\ bShownVer' = r.ver /\ bShownGen' = r.gen
            /\ bShownVal' = IF pn > 0 THEN bLocal ELSE r.val
            /\ bLocal' = bShownVal'
       ELSE /\ bShownGen' = IF Mutation = "genOnStale" THEN r.gen ELSE bShownGen
            /\ UNCHANGED <<bShownVer, bShownVal, bLocal>>

(* A response arrives, in any order. *)
BrowserReceive ==
    \E r \in net :
        /\ net' = net \ {r}
        /\ Apply(r)
        /\ UNCHANGED <<fileVars, serverVars, sse, wire, reqs, bQueue, bSeq, bTyped, retry,
                       countVars>>

(* The browser reads the next push the SSE handler wrote. *)
BrowserReceivePush ==
    \/ /\ wire # <<>>
       /\ wire' = Tail(wire)
       /\ Apply(Head(wire))
       /\ UNCHANGED <<fileVars, serverVars, net, sse, reqs, bQueue, bSeq, bTyped, retry, countVars>>
    \/ /\ ~SplitSSE
       /\ \E r \in sse :
            /\ sse' = {}
            /\ Apply(r)
            /\ UNCHANGED <<fileVars, serverVars, net, wire, reqs, bQueue, bSeq, bTyped, retry,
                           countVars>>

Next == FileWrite \/ ServerReload \/ UserEdit \/ UserClick \/ UserOther \/ BrowserSend \/ BrowserFail
        \/ BrowserLose \/ BrowserRetry \/ ServerHandle \/ FetchDone \/ ServerTick \/ SSEWrite \/ SSEConnect \/ SSEOpen
        \/ BrowserReceive \/ BrowserReceivePush

Spec == Init /\ [][Next]_vars /\ WF_vars(ServerReload) /\ WF_vars(BrowserSend) /\ WF_vars(SSEWrite)
        /\ WF_vars(SSEOpen)
        /\ WF_vars(ServerHandle) /\ WF_vars(FetchDone) /\ WF_vars(BrowserReceive)
        /\ WF_vars(BrowserReceivePush) /\ WF_vars(BrowserRetry)

-------------------------------------------------------------------------------
(* Safety *)

TypeOK ==
    /\ sVal \in Values /\ bShownVal \in Values /\ bLocal \in Values
    /\ sVer \in Nat /\ bShownVer \in Nat /\ bShownVer <= sVer
    /\ released \subseteq 1..bSeq /\ pendingN \in Nat /\ retry \in 0..bSeq

(* The browser never shows an older render after a newer one. *)
VersionMonotone == [][bShownVer' >= bShownVer]_vars

(* The shown generation never goes backwards. *)
GenMonotone == [][bShownGen' >= bShownGen]_vars

(* What the user typed stays on screen while any edit is pending in the code's sense: queued *)
(* and not yet answered, superseded or taken over.                                              *)
TypedValueStays == (1..bSeq) \ released # {} => bShownVal = bTyped

(* Each edit is released once: the pending count is the number of edits queued and not yet *)
(* answered, superseded or taken over. (The old rule counts from send; it is not checked there.) *)
ReleasedOnce == ~AtSend => pendingN = Cardinality((1..bSeq) \ released)

(* Once the user wrote the state, a file reload never replaces it with a default. *)
UserValueSurvivesReload == [][(sTouched /\ ServerReload) => sVal' = sVal]_vars

(* An accepted query result always belongs to the argument current when it was accepted:  *)
(* it is never a result for arguments the state had already moved away from.               *)
QueryNotStale == [][(sQueryRes' # sQueryRes) => sQueryRes' = sQueryArg]_vars

(* An action runs only against the generation it was rendered from: a click on a *)
(* button the agent's file edit has since replaced never fires what is there now. *)
ActionMatchesRender == lastRun.shown = lastRun.ran

Quiescent == net = {} /\ sse = {} /\ wire = <<>> /\ ~opening /\ reqs = {} /\ bQueue = <<>> /\ inflightFetches = {}
             /\ sGen = fileGen /\ retry = 0

(* At rest, the browser shows the server's latest render, the latest file, the user's last *)
(* edit (if any), and the query result for the current argument, also after edit requests *)
(* failed (they are sent again).                                                            *)
ConvergedAtRest ==
    Quiescent =>
        /\ bShownVer = sVer /\ bShownGen = fileGen
        /\ sQueryRes = sQueryArg
        /\ bShownVal = sVal
        /\ (bSeq > 0 => sVal = bTyped)

(* Liveness: the system always gets back to rest once the agent and the user stop. *)
EventuallyQuiet == <>[](edits = MaxEdits /\ fileGen = MaxGen) ~> Quiescent
=============================================================================
