------------------------------ MODULE WaitCursor ------------------------------
(***************************************************************************)
(* The event log and the `wait` cursor of one page                         *)
(* (internal/server/events.go, apiEvents and apiAck in server.go, the wait *)
(* command in cmd/htmx-oui/serve.go; ADR 0007).                            *)
(*                                                                         *)
(* Append (under l.mu): load the page if needed, seq++, append the event's *)
(* line to <page>.events.jsonl, wake the waiters. A crash before the line  *)
(* is written loses the event before anyone could see it, so Append is one *)
(* step here.                                                              *)
(*                                                                         *)
(* A bare `wait`: the CLI asks apiEvents with next=1. Next, under l.mu,    *)
(* takes the first event after the cursor that is neither acknowledged    *)
(* nor being sent to another wait, and marks it as being sent. The        *)
(* handler writes the response and then (Sent) unmarks it. The CLI prints  *)
(* the event, then acknowledges it (apiAck). Ack, under l.mu, records the  *)
(* event as acknowledged and moves the cursor past every event             *)
(* acknowledged without a gap; when it moved, it saves the cursor file     *)
(* with a temp file and a rename (an error is ignored). With no event, the *)
(* wait blocks until an Append wakes it or it times out (the CLI exits 3   *)
(* and the agent calls `wait` again).                                      *)
(*                                                                         *)
(* load, on the first use of the page after a (re)start: seq = the last    *)
(* seq in the events file; the cursor is the number in the cursor file if  *)
(* it parses and is <= seq, else seq, and then the file is written.        *)
(*                                                                         *)
(* The daemon can crash at any step: memory (cursor, the acknowledged and  *)
(* being-sent marks, waiters, responses being sent) is lost, the files     *)
(* stay as they are (a process crash keeps written data; an OS crash that  *)
(* loses unsynced writes is not modeled). A `wait` client can be killed at *)
(* any point: while the response is on the way, after it got the event,    *)
(* or after it printed it but before the acknowledgement. A client that    *)
(* got its event acknowledges to the daemon running then, restarted or     *)
(* not.                                                                    *)
(*                                                                         *)
(* Delivery is at least once. An event is printed again when the daemon    *)
(* crashed or a client was killed before its acknowledgement, and when a   *)
(* second wait asked while the first had the event but had not             *)
(* acknowledged it yet (`overlap`).                                        *)
(*                                                                         *)
(* The mutations "ackOnSend" (the cursor moves when the event is taken)    *)
(* and "truncSave" (the cursor file is written with os.WriteFile, which    *)
(* truncates first) put back what the code did before (ADR 0009).          *)
(***************************************************************************)
EXTENDS Integers, FiniteSets

CONSTANTS
    Callers,      \* concurrent `wait` callers
    MaxEvents,    \* bound on events appended
    MaxCrashes,   \* bound on daemon crashes
    MaxKills,     \* bound on `wait` clients killed
    SaveCanFail,  \* TRUE: writing the cursor file can fail (disk full...); the error is ignored
    Mutation      \* "none", or one rule broken on purpose

MutationNames == {"none",
    "ackJumps",      \* NoSkip: Ack moves the cursor to the event, past earlier ones not acknowledged
    "ackOnSend",     \* NoSkip: the cursor moves when Next takes the event (the code before)
    "truncSave",     \* NoSkip: the cursor file is truncated, then written (the code before)
    "nextUnlocked"}  \* RepeatOnlyAfterFault: Next picks the event and marks it in two steps
ASSUME Mutation \in MutationNames

NoFile == -1    \* no cursor file
EmptyFile == -2 \* a cursor file that was truncated and not written (does not parse)
Events == 1..MaxEvents

VARIABLES
    up,        \* the daemon is running
    loaded,    \* the page's log is loaded in memory (l.seq has the page)
    logged,    \* events in the events file (seq 1..logged)
    cur,       \* the cursor in memory: every event up to it is acknowledged
    acked,     \* events acknowledged after a gap (in memory)
    sending,   \* events a handler is sending (in memory)
    dcur,      \* the cursor file: NoFile, EmptyFile or a seq
    cst,       \* per caller: "idle", "blocked", "picked" (nextUnlocked only), "send" (response on
               \* the way), "got" (the CLI has the event), "printed", "save" (truncSave only)
    cev,       \* per caller: the event it took
    woken,     \* per caller: its subscription was closed by an Append
    recv,      \* ghost: per event, how many times a caller printed it
    overlap,   \* ghost: a wait took an event another client had and had not acknowledged
    crashes, kills

vars == <<up, loaded, logged, cur, acked, sending, dcur, cst, cev, woken, recv, overlap, crashes,
          kills>>

Init ==
    /\ up = TRUE /\ loaded = FALSE /\ logged = 0 /\ cur = 0 /\ acked = {} /\ sending = {}
    /\ dcur = NoFile
    /\ cst = [c \in Callers |-> "idle"] /\ cev = [c \in Callers |-> 0]
    /\ woken = [c \in Callers |-> FALSE]
    /\ recv = [e \in Events |-> 0] /\ overlap = FALSE
    /\ crashes = 0 /\ kills = 0

Busy == \E c \in Callers : cst[c] = "save"   \* truncSave: a caller holds l.mu while writing

(* load: the cursor after a (re)start. *)
FileOK == dcur >= 0 /\ dcur <= logged
LoadedCursor == IF FileOK THEN dcur ELSE logged
C0 == IF loaded THEN cur ELSE LoadedCursor
D0 == IF loaded \/ FileOK THEN dcur ELSE logged

Append ==
    /\ up /\ ~Busy /\ logged < MaxEvents
    /\ loaded' = TRUE /\ cur' = C0 /\ dcur' = D0
    /\ logged' = logged + 1
    /\ woken' = [c \in Callers |-> woken[c] \/ cst[c] = "blocked"]
    /\ UNCHANGED <<up, acked, sending, cst, cev, recv, overlap, crashes, kills>>

(* The first event Next would take, with the cursor at c0; 0 for none. *)
Candidates(c0) == {e \in (c0 + 1)..logged : e \notin acked \cup sending}
First(c0) == IF Candidates(c0) = {} THEN 0 ELSE CHOOSE e \in Candidates(c0) : \A f \in Candidates(c0) : e <= f

(* Another client has e and has not acknowledged it. *)
Held(c, e) == \E d \in Callers \ {c} : cst[d] \in {"got", "printed"} /\ cev[d] = e

(* A bare `wait` call starts, or a blocked one was woken: subscribe, then Next under l.mu. *)
NextStart(c) ==
    /\ up /\ ~Busy
    /\ \/ cst[c] = "idle"
       \/ cst[c] = "blocked" /\ woken[c]
    /\ woken' = [woken EXCEPT ![c] = FALSE]
    /\ loaded' = TRUE
    /\ LET e == First(C0) IN
       IF e # 0
       THEN /\ cev' = [cev EXCEPT ![c] = e]
            /\ overlap' = (overlap \/ Held(c, e))
            /\ CASE Mutation = "nextUnlocked" ->
                      \* picks the event now and marks it as being sent in a later step
                      /\ cst' = [cst EXCEPT ![c] = "picked"]
                      /\ cur' = C0 /\ dcur' = D0 /\ UNCHANGED sending
                 [] Mutation \in {"ackOnSend", "truncSave"} ->
                      \* the old code: the cursor moves to the event and the file is saved now
                      /\ cur' = e /\ UNCHANGED sending
                      /\ IF Mutation = "truncSave"
                         THEN dcur' = EmptyFile /\ cst' = [cst EXCEPT ![c] = "save"]
                         ELSE dcur' = e /\ cst' = [cst EXCEPT ![c] = "send"]
                 [] OTHER ->
                      /\ sending' = sending \cup {e}
                      /\ cst' = [cst EXCEPT ![c] = "send"]
                      /\ cur' = C0 /\ dcur' = D0
       ELSE /\ cst' = [cst EXCEPT ![c] = "blocked"]
            /\ cur' = C0 /\ dcur' = D0
            /\ UNCHANGED <<cev, sending, overlap>>
    /\ UNCHANGED <<up, logged, acked, recv, crashes, kills>>

(* nextUnlocked only: the event is marked as being sent. *)
NextPicked(c) ==
    /\ up /\ cst[c] = "picked"
    /\ sending' = sending \cup {cev[c]}
    /\ cst' = [cst EXCEPT ![c] = "send"]
    /\ UNCHANGED <<up, loaded, logged, cur, acked, dcur, cev, woken, recv, overlap, crashes, kills>>

(* truncSave only: the truncated cursor file is written; l.mu is released. *)
TruncWritten(c) ==
    /\ up /\ cst[c] = "save"
    /\ \/ dcur' = cur
       \/ SaveCanFail /\ UNCHANGED dcur
    /\ cst' = [cst EXCEPT ![c] = "send"]
    /\ UNCHANGED <<up, loaded, logged, cur, acked, sending, cev, woken, recv, overlap, crashes,
                   kills>>

(* The response reaches the CLI; the handler returns (Sent). *)
Deliver(c) ==
    /\ up /\ cst[c] = "send"
    /\ sending' = sending \ {cev[c]}
    /\ cst' = [cst EXCEPT ![c] = "got"]
    /\ UNCHANGED <<up, loaded, logged, cur, acked, dcur, cev, woken, recv, overlap, crashes, kills>>

(* The CLI prints the event. *)
Print(c) ==
    /\ cst[c] = "got"
    /\ recv' = [recv EXCEPT ![cev[c]] = @ + 1]
    /\ cst' = [cst EXCEPT ![c] = "printed"]
    /\ UNCHANGED <<up, loaded, logged, cur, acked, sending, dcur, cev, woken, overlap, crashes,
                   kills>>

(* The CLI acknowledges the event (apiAck): Ack under l.mu, the cursor file saved if it moved. *)
Ack(c) ==
    /\ up /\ ~Busy /\ cst[c] = "printed"
    /\ loaded' = TRUE
    /\ LET e == cev[c]
           c0 == C0
           a0 == IF e > c0 THEN acked \cup {e} ELSE acked
           \* the cursor moves past every event acknowledged without a gap
           c1 == IF Mutation = "ackJumps" /\ e > c0 THEN e
                 ELSE CHOOSE n \in c0..MaxEvents : (\A k \in (c0 + 1)..n : k \in a0) /\ (n + 1) \notin a0 IN
       /\ cur' = c1
       /\ acked' = {k \in a0 : k > c1}
       /\ \/ dcur' = IF c1 # c0 THEN c1 ELSE D0
          \/ SaveCanFail /\ c1 # c0 /\ dcur' = D0
    /\ cst' = [cst EXCEPT ![c] = "idle"]
    /\ UNCHANGED <<up, logged, sending, cev, woken, recv, overlap, crashes, kills>>

(* A blocked wait times out (exit 3); the agent calls again later. *)
Timeout(c) ==
    /\ cst[c] = "blocked"
    /\ cst' = [cst EXCEPT ![c] = "idle"]
    /\ woken' = [woken EXCEPT ![c] = FALSE]
    /\ UNCHANGED <<up, loaded, logged, cur, acked, sending, dcur, cev, recv, overlap, crashes, kills>>

(* The wait client is killed: with its response on the way (the handler then returns), with *)
(* the event before printing it, or after printing it but before acknowledging it.          *)
Kill(c) ==
    /\ kills < MaxKills /\ cst[c] \in {"send", "got", "printed"}
    /\ sending' = IF cst[c] = "send" /\ up THEN sending \ {cev[c]} ELSE sending
    /\ cst' = [cst EXCEPT ![c] = "idle"]
    /\ kills' = kills + 1
    /\ UNCHANGED <<up, loaded, logged, cur, acked, dcur, cev, woken, recv, overlap, crashes>>

(* The daemon crashes: memory and every response on the way are gone; the files stay. A CLI *)
(* that has its event goes on: it prints it and acknowledges it to the restarted daemon.     *)
Crash ==
    /\ up /\ crashes < MaxCrashes
    /\ up' = FALSE /\ loaded' = FALSE /\ acked' = {} /\ sending' = {}
    /\ cst' = [c \in Callers |-> IF cst[c] \in {"got", "printed"} THEN cst[c] ELSE "idle"]
    /\ woken' = [c \in Callers |-> FALSE]
    /\ crashes' = crashes + 1
    /\ UNCHANGED <<logged, cur, dcur, cev, recv, overlap, kills>>

Restart ==
    /\ ~up
    /\ up' = TRUE
    /\ UNCHANGED <<loaded, logged, cur, acked, sending, dcur, cst, cev, woken, recv, overlap,
                   crashes, kills>>

(* An acknowledgement sent while the daemon is down fails: the CLI exits. *)
AckFails(c) ==
    /\ ~up /\ cst[c] = "printed"
    /\ cst' = [cst EXCEPT ![c] = "idle"]
    /\ UNCHANGED <<up, loaded, logged, cur, acked, sending, dcur, cev, woken, recv, overlap,
                   crashes, kills>>

Next ==
    \/ Append \/ Crash \/ Restart
    \/ \E c \in Callers : NextStart(c) \/ NextPicked(c) \/ TruncWritten(c) \/ Deliver(c)
                          \/ Print(c) \/ Ack(c) \/ Timeout(c) \/ Kill(c) \/ AckFails(c)

Spec == Init /\ [][Next]_vars

-------------------------------------------------------------------------------
(* Properties *)

TypeOK ==
    /\ logged \in 0..MaxEvents /\ cur \in 0..MaxEvents
    /\ acked \subseteq Events /\ sending \subseteq Events
    /\ dcur \in {NoFile, EmptyFile} \cup (0..MaxEvents)
    /\ \A c \in Callers : cst[c] \in {"idle", "blocked", "picked", "send", "got", "printed", "save"}

(* The cursor a wait would go on from: the one in memory, or the one load would find. *)
Cursor == IF loaded THEN cur ELSE LoadedCursor

(* No event is skipped: every event the cursor has passed was printed by a wait. With the *)
(* cursor moving only on acknowledgements, this holds through crashes and killed waits.  *)
NoSkip == \A e \in 1..Cursor : recv[e] > 0

(* An event is printed twice only after a daemon crash, a killed wait, or a wait that asked *)
(* while another had the event and had not acknowledged it yet.                            *)
RepeatOnlyAfterFault ==
    \A e \in Events : recv[e] <= 1 \/ crashes > 0 \/ kills > 0 \/ overlap

(* No event is printed twice (one wait at a time, no crash, no kill). *)
NoDuplicate == \A e \in Events : recv[e] <= 1
=============================================================================
