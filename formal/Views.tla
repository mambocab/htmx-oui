-------------------------------- MODULE Views --------------------------------
(***************************************************************************)
(* The views of one page (internal/server/server.go handlePage,            *)
(* evictViews, handleSSE, setPage; session.go setSource, syncLocked,       *)
(* pushLocked; ADR 0002, 0007, 0009).                                      *)
(*                                                                         *)
(* Each page load (a browser tab) creates a view: a session holding the    *)
(* program it has applied and a render version. The page's program        *)
(* changes (file writes); setPage takes the list of the page's views and   *)
(* calls setSource on each: a view with a browser connected applies the    *)
(* program and pushes the render into the subscriber's one-render slot (a  *)
(* render not read yet is replaced); a view with none keeps the program    *)
(* as pending, applied when a browser connects (handleSSE: subscribe, then *)
(* syncLocked, then send the current render).                              *)
(*                                                                         *)
(* A page load first evicts: it counts the page's views and, while there   *)
(* are Cap or more, closes the least recently seen one with no browser     *)
(* connected (here: any such view). Then newSession reads the program,     *)
(* renders, and registers the view. A tab whose view is gone gets "gone"   *)
(* on its SSE connection and reloads (a new view).                         *)
(*                                                                         *)
(* Steps that are separate in the code are separate here: evictViews       *)
(* counts the views and picks idle ones, then drops each one only if it    *)
(* still has no browser (closeIfIdle, under the lock subscribe takes: a    *)
(* closed view refuses a browser, which gets "gone"). newSession reads the *)
(* program and registers the view in one step under s.mu, as setPage       *)
(* changes the program and lists the views, so setPage either lists the    *)
(* view or the view read the new program. The mutations "oldEvict" and     *)
(* "oldCreate" put back what the code did before (ADR 0009).               *)
(*                                                                         *)
(* Not modeled: gc (it drops views idle for 5 minutes with the same        *)
(* closeIfIdle check as evictViews), the order of eviction (least recently  *)
(* seen; here any idle view), the 10 s limit on "gone" reloads, versions   *)
(* shared across views (each view counts its own here), queries.            *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets

CONSTANTS
    Tabs,           \* browser tabs that open the page
    ViewIds,        \* view ids (one per page load; bounds the reloads)
    Cap,            \* maxViewsPerPage (16 in the code)
    MaxProg,        \* bound on program changes
    MaxDisconnects, \* bound on SSE connections that drop (network) and reconnect
    Mutation        \* "none", or one rule broken on purpose

MutationNames == {"none",
    "evictAny",        \* EvictOnlyIdle: eviction takes any view, connected or not
    "oldEvict",        \* EvictOnlyIdle: a view picked as idle is dropped without checking again
    "oldCreate",       \* ConnectedLatest: newSession reads the program, renders, then registers
    "noDeferredApply", \* ConnectedLatest: connecting does not apply a program kept as pending
    "slotKeepsOld"}    \* ConnectedLatest: a push does not replace one the browser has not read
ASSUME Mutation \in MutationNames
AtomicCreate == Mutation # "oldCreate"

(* Steps of the code that model checking leaves out to keep the state space small; trace *)
(* checking (formal/trace/ViewsTrace.tla) turns them on.                                 *)
MoreSteps == FALSE   \* ServeApply

NoPush == [ver |-> 0, prog |-> 0]
NoView == "none"

VARIABLES
    prog,               \* the page's program (pg.src), numbered
    todo, todoProg,     \* setPage in progress: views still to give todoProg (setPage's snapshot)
    alive,              \* registered views (s.sessions)
    used,               \* view ids ever created
    vsrc, vver, vpend,  \* per view: applied program, render version, pending program (0: none)
    conn,               \* per view: a browser is subscribed
    slot,               \* per view: the push not yet read, or NoPush
    tstate, tview,      \* per tab: state, view
    tver, tprog,        \* per tab: version and program shown
    tvict,              \* per tab: the views its eviction chose (between the check and the drop)
    disconnects,
    badEvict            \* ghost: eviction dropped a view with a browser connected

vars == <<prog, todo, todoProg, alive, used, vsrc, vver, vpend, conn, slot, tstate, tview, tver,
          tprog, tvict, disconnects, badEvict>>

viewVars == <<vsrc, vver, vpend, conn, slot>>
tabVars == <<tstate, tview, tver, tprog, tvict>>

Init ==
    /\ prog = 1 /\ todo = {} /\ todoProg = 0
    /\ alive = {} /\ used = {}
    /\ vsrc = [v \in ViewIds |-> 0] /\ vver = [v \in ViewIds |-> 0]
    /\ vpend = [v \in ViewIds |-> 0] /\ conn = [v \in ViewIds |-> FALSE]
    /\ slot = [v \in ViewIds |-> NoPush]
    /\ tstate = [t \in Tabs |-> "start"] /\ tview = [t \in Tabs |-> NoView]
    /\ tver = [t \in Tabs |-> 0] /\ tprog = [t \in Tabs |-> 0] /\ tvict = [t \in Tabs |-> {}]
    /\ disconnects = 0 /\ badEvict = FALSE

(* The tab applies a render only if it is newer than the one shown (oui.js). *)
Show(t, ver, p) ==
    IF ver > tver[t]
    THEN tver' = [tver EXCEPT ![t] = ver] /\ tprog' = [tprog EXCEPT ![t] = p]
    ELSE UNCHANGED <<tver, tprog>>

-------------------------------------------------------------------------------
(* The program changes: setPage. *)

Write ==
    /\ todo = {} /\ prog < MaxProg
    /\ prog' = prog + 1
    /\ todo' = alive
    /\ todoProg' = prog + 1
    /\ UNCHANGED <<alive, used, viewVars, tabVars, disconnects, badEvict>>

(* setSource on one view of the snapshot. *)
SetSource(v) ==
    /\ v \in todo
    /\ todo' = todo \ {v}
    /\ IF v \notin alive
       THEN UNCHANGED viewVars
       ELSE IF conn[v]
       THEN /\ vsrc' = [vsrc EXCEPT ![v] = todoProg]
            /\ vver' = [vver EXCEPT ![v] = @ + 1]
            /\ vpend' = [vpend EXCEPT ![v] = 0]
            /\ slot' = [slot EXCEPT ![v] = IF Mutation = "slotKeepsOld" /\ @ # NoPush THEN @
                                            ELSE [ver |-> vver[v] + 1, prog |-> todoProg]]
            /\ UNCHANGED conn
       ELSE /\ vpend' = [vpend EXCEPT ![v] = todoProg]
            /\ UNCHANGED <<vsrc, vver, conn, slot>>
    /\ UNCHANGED <<prog, todoProg, alive, used, tabVars, disconnects, badEvict>>

-------------------------------------------------------------------------------
(* A page load: evict, then create the view. *)

Idle(v) == ~conn[v]

(* The views evictViews would close now: while Cap or more views, drop idle ones. *)
Victims ==
    LET n == Cardinality(alive)
        cand == IF Mutation = "evictAny" THEN alive ELSE {v \in alive : Idle(v)}
        k == IF n >= Cap THEN n - Cap + 1 ELSE 0 IN
    {S \in SUBSET cand : Cardinality(S) = IF k <= Cardinality(cand) THEN k ELSE Cardinality(cand)}

Drop(S) ==
    /\ alive' = alive \ S
    /\ badEvict' = (badEvict \/ \E v \in S \cap alive : conn[v])

(* evictViews picks the views that are idle ... *)
EvictCheck(t) ==
    /\ tstate[t] = "start" /\ used # ViewIds
    /\ \E S \in Victims :
        tvict' = [tvict EXCEPT ![t] = S] /\ tstate' = [tstate EXCEPT ![t] = "evict"]
    /\ UNCHANGED <<alive, badEvict>>
    /\ UNCHANGED <<prog, todo, todoProg, used, viewVars, tview, tver, tprog, disconnects>>

(* ... and drops each one that still has no browser connected. *)
EvictDrop(t) ==
    /\ tstate[t] = "evict"
    /\ Drop(IF Mutation \in {"oldEvict", "evictAny"} THEN tvict[t] ELSE {v \in tvict[t] : Idle(v)})
    /\ tvict' = [tvict EXCEPT ![t] = {}]
    /\ tstate' = [tstate EXCEPT ![t] = "create"]
    /\ UNCHANGED <<prog, todo, todoProg, used, viewVars, tview, tver, tprog, disconnects>>

(* newSession reads the program and registers the view (oldCreate: reads only) ... *)
CreateRead(t) ==
    /\ tstate[t] = "create"
    /\ \E v \in ViewIds \ used :
        /\ used' = used \cup {v}
        /\ tview' = [tview EXCEPT ![t] = v]
        /\ vsrc' = [vsrc EXCEPT ![v] = prog]
        /\ vver' = [vver EXCEPT ![v] = 1]
        /\ alive' = IF AtomicCreate THEN alive \cup {v} ELSE alive
    /\ tstate' = [tstate EXCEPT ![t] = IF AtomicCreate THEN "loaded" ELSE "register"]
    /\ tver' = [tver EXCEPT ![t] = 1] /\ tprog' = [tprog EXCEPT ![t] = prog]
    /\ UNCHANGED <<prog, todo, todoProg, vpend, conn, slot, tvict, disconnects, badEvict>>

(* ... oldCreate: then registers the view; the tab shows the page as rendered. *)
CreateRegister(t) ==
    /\ tstate[t] = "register"
    /\ alive' = alive \cup {tview[t]}
    /\ tstate' = [tstate EXCEPT ![t] = "loaded"]
    /\ UNCHANGED <<prog, todo, todoProg, used, viewVars, tview, tver, tprog, tvict, disconnects,
                   badEvict>>

(* MoreSteps: a request for the view other than its SSE stream (an event of its tab while *)
(* the stream is not connected, the status API) runs syncLocked, which applies a program  *)
(* kept as pending. The render goes in that request's answer, not to the tab's stream.   *)
ServeApply(v) ==
    /\ MoreSteps /\ v \in alive /\ vpend[v] # 0
    /\ vsrc' = [vsrc EXCEPT ![v] = vpend[v]]
    /\ vver' = [vver EXCEPT ![v] = @ + 1]
    /\ vpend' = [vpend EXCEPT ![v] = 0]
    /\ UNCHANGED <<prog, todo, todoProg, alive, used, conn, slot, tabVars, disconnects, badEvict>>

-------------------------------------------------------------------------------
(* The tab's SSE connection. *)

(* handleSSE: a view that is gone answers "gone"; else subscribe. *)
Subscribe(t) ==
    /\ tstate[t] = "loaded"
    /\ IF tview[t] \in alive
       THEN /\ conn' = [conn EXCEPT ![tview[t]] = TRUE]
            /\ tstate' = [tstate EXCEPT ![t] = "subscribed"]
       ELSE /\ tstate' = [tstate EXCEPT ![t] = "gone"]
            /\ UNCHANGED conn
    /\ UNCHANGED <<prog, todo, todoProg, alive, used, vsrc, vver, vpend, slot, tview, tver, tprog,
                   tvict, disconnects, badEvict>>

(* syncLocked applies a pending program; the current render is sent. *)
Sync(t) ==
    /\ tstate[t] = "subscribed"
    /\ LET v == tview[t]
           apply == vpend[v] # 0 /\ Mutation # "noDeferredApply"
           src == IF apply THEN vpend[v] ELSE vsrc[v]
           ver == IF apply THEN vver[v] + 1 ELSE vver[v] IN
       /\ vsrc' = [vsrc EXCEPT ![v] = src]
       /\ vver' = [vver EXCEPT ![v] = ver]
       /\ vpend' = [vpend EXCEPT ![v] = 0]
       /\ Show(t, ver, src)
    /\ tstate' = [tstate EXCEPT ![t] = "open"]
    /\ UNCHANGED <<prog, todo, todoProg, alive, used, conn, slot, tview, tvict, disconnects,
                   badEvict>>

(* The SSE handler sends the push in the slot. *)
ReadSlot(t) ==
    /\ tstate[t] = "open" /\ slot[tview[t]] # NoPush
    /\ Show(t, slot[tview[t]].ver, slot[tview[t]].prog)
    /\ slot' = [slot EXCEPT ![tview[t]] = NoPush]
    /\ UNCHANGED <<prog, todo, todoProg, alive, used, vsrc, vver, vpend, conn, tstate, tview,
                   tvict, disconnects, badEvict>>

(* The connection drops (network), or ends because the view was dropped; the EventSource *)
(* reconnects. A push left in the slot goes with the subscriber.                          *)
Disconnect(t) ==
    /\ tstate[t] \in {"subscribed", "open"}
    /\ tview[t] \notin alive \/ disconnects < MaxDisconnects
    /\ disconnects' = IF tview[t] \in alive THEN disconnects + 1 ELSE disconnects
    /\ conn' = [conn EXCEPT ![tview[t]] = FALSE]
    /\ slot' = [slot EXCEPT ![tview[t]] = NoPush]
    /\ tstate' = [tstate EXCEPT ![t] = "loaded"]
    /\ UNCHANGED <<prog, todo, todoProg, alive, used, vsrc, vver, vpend, tview, tver, tprog, tvict,
                   badEvict>>

(* The tab is closed: its view stays, with no browser. *)
Close(t) ==
    /\ tstate[t] = "open"
    /\ conn' = [conn EXCEPT ![tview[t]] = FALSE]
    /\ slot' = [slot EXCEPT ![tview[t]] = NoPush]
    /\ tstate' = [tstate EXCEPT ![t] = "closed"]
    /\ UNCHANGED <<prog, todo, todoProg, alive, used, vsrc, vver, vpend, tview, tver, tprog, tvict,
                   disconnects, badEvict>>

(* "gone": the tab reloads the page (a new view). *)
Reload(t) ==
    /\ tstate[t] = "gone"
    /\ tstate' = [tstate EXCEPT ![t] = "start"]
    /\ UNCHANGED <<prog, todo, todoProg, alive, used, viewVars, tview, tver, tprog, tvict,
                   disconnects, badEvict>>

Next ==
    \/ Write \/ \E v \in ViewIds : SetSource(v) \/ ServeApply(v)
    \/ \E t \in Tabs : \/ EvictCheck(t) \/ EvictDrop(t) \/ CreateRead(t) \/ CreateRegister(t)
                       \/ Subscribe(t) \/ Sync(t) \/ ReadSlot(t) \/ Disconnect(t) \/ Close(t)
                       \/ Reload(t)

Spec == Init /\ [][Next]_vars

-------------------------------------------------------------------------------
(* Properties *)

TypeOK ==
    /\ prog \in 1..MaxProg /\ alive \subseteq used /\ used \subseteq ViewIds
    /\ \A t \in Tabs : tstate[t] \in {"start", "evict", "create", "register", "loaded",
                                      "subscribed", "open", "gone", "closed"}

(* Eviction never drops a view with a browser connected. *)
EvictOnlyIdle == ~badEvict

(* At rest: no setPage running, no tab between steps, every slot read, every open tab's *)
(* view still there. A tab not opened yet, or out of view ids, does not count.         *)
Quiescent ==
    /\ todo = {}
    /\ \A t \in Tabs :
        /\ tstate[t] \in {"start", "open", "gone", "closed"}
        /\ tstate[t] = "gone" => used = ViewIds
        /\ tstate[t] = "open" => tview[t] \in alive /\ slot[tview[t]] = NoPush

(* A connected view at rest shows the latest program. *)
ConnectedLatest ==
    Quiescent => \A t \in Tabs : tstate[t] = "open" => tprog[t] = prog
=============================================================================
