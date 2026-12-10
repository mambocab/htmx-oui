------------------------------- MODULE FileSync -------------------------------
(***************************************************************************)
(* A page file on disk and the program the daemon has loaded for it        *)
(* (internal/server/server.go, internal/watch/watch.go; ADR 0007, 0009).   *)
(*                                                                         *)
(* File contents are abstract: a base (what the agent's editor wrote, or   *)
(* "S" for a stream's text) plus the set of patches merged into it. The    *)
(* editor writes a whole new file, atomically (write a temp file, rename)  *)
(* or by truncating first (the file is empty in between). Every write and  *)
(* every stream chunk gets a stamp: its index in the ghost `hist`.         *)
(*                                                                         *)
(* Writers of the page:                                                    *)
(* - patch (apiPatch): under the page lock, read the file, merge, write    *)
(*   it atomically, setPage, answer.                                       *)
(* - stream (apiStream): under the page lock, setPage each chunk as a      *)
(*   streaming program; at the end write the file, setPage, answer. If the *)
(*   body fails, restorePage reads the file and setPage's it.              *)
(* - the watcher (watch.go): after a file event and the debounce, read the *)
(*   file, read it again; if the two reads differ, or the file is empty    *)
(*   where the last report had content, try again later; else report it   *)
(*   (also when it equals the watcher's own last report). Server.Run takes *)
(*   the reports from a channel in order and applies each one under the    *)
(*   page lock, only if the file still holds it (applyChange). A write may  *)
(*   raise a second, late file event (WatchLate): the file is reported     *)
(*   again. One settle runs at a time: one whose timer fired before a newer *)
(*   event stands down (watch.go's gen).                                   *)
(* - the API's catch-up (catchUp), before a command answers: read the      *)
(*   file; take the page lock, waiting while Run applies a report and      *)
(*   giving up while a patch or stream holds it; if the loaded page is     *)
(*   streaming or equals the read, or the read is empty and the page is    *)
(*   not, stop; else read again: equal, setPage; different, loop (at most  *)
(*   MaxTries times).                                                      *)
(*                                                                         *)
(* setPage is two steps: it sets the page record (pg.src) under s.mu,     *)
(* doing nothing when the text and streaming flag are the same, then calls *)
(* setSource on each view, under the view's own lock. A per-page mutex     *)
(* (pageSet) holds across both, so no other setPage starts between them.   *)
(* One view, with a browser connected, stands for every view (Views.tla    *)
(* models several).                                                        *)
(*                                                                         *)
(* Not modeled: removals (a missing file: the watcher's 750 ms grace,      *)
(* restorePage removing the page), library changes, a full watcher        *)
(* channel (64 reports; a blocked send would let two settles race), and   *)
(* the empty-file grace expiring (here a truncating editor always finishes *)
(* its write).                                                             *)
(***************************************************************************)
(*                                                                         *)
(* The mutations "suppressLast", "runNoLock" and "oldRun" put back what    *)
(* the code did before the fixes ADR 0009 describes; each breaks a         *)
(* property (mutations/FileSync-*.cfg). Every setPage caller holds the     *)
(* page lock, so pageSet adds nothing here; it covers setPage called       *)
(* without the lock (the startup scan, tests).                             *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS
    Bases,        \* contents the editor can write (whole files)
    Patches,      \* patch ids (strings); each patch adds its own statements
    MaxEditor,    \* bound on editor writes
    TruncWrites,  \* TRUE: the editor may also write by truncating first
    Streams,      \* how many streams (one after the other)
    MaxCalls,     \* bound on API calls (one at a time)
    MaxTries,     \* catchUp's loop bound (5 in the code)
    Mutation      \* "none", or one rule broken on purpose (MutationNames)

MutationNames == {"none",
    "noLock",            \* NoPatchLost: patch reads and writes without the page lock
    "noCatchUp",         \* AnswerFresh: the API answers without reading the file
    "restoreSnapshot",   \* RestoreFresh: an aborted stream restores the program it started from
    "watcherSuppressAll", \* ConvergedAtRest: the watcher reports nothing the page has had before
    "cuKeepsLock",        \* EventuallyQuiet: catchUp keeps the page lock when the page is up to date
    "noDedupe",           \* RenderOnce: setPage passes on a text the page already has
    "suppressLast",       \* ConvergedAtRest: the watcher skips a read equal to its last report
    "runNoLock",          \* ConvergedAtRest, AnswerFresh: Run applies reports without the page lock or a check
    "oldRun"}             \* RenderOnce, RestoreFresh: "runNoLock", and another setPage can start
                          \* between setPage's two steps (the code before ADR 0009's fixes)
ASSUME Mutation \in MutationNames

Empty == [b |-> "empty", p |-> {}]
Partial == [b |-> "partial", p |-> {}]   \* a streaming program (chunks so far); never on disk
NoC == [b |-> "nil", p |-> {}]
None == [c |-> NoC, s |-> FALSE]         \* no program (spend, sSnap)
NoRead == [c |-> NoC, st |-> 0]          \* no read (local)
Init0 == [b |-> CHOOSE b \in Bases : TRUE, p |-> {}]
EditorText(b) == [b |-> b, p |-> {}]   \* a whole file the editor writes
EditorChoices == Bases                 \* the bases the editor's next write may have
StreamText == [b |-> "S", p |-> {}]    \* the text a stream writes at its end

(* Steps of the code that model checking leaves out to keep the state space small; trace     *)
(* checking (formal/trace/) turns them on: several chunks per stream, a body that fails      *)
(* before its first chunk, and a patch id used again once its patch answered (patches hold   *)
(* the page lock, so a log of any number of them needs one id).                              *)
MoreSteps == FALSE

(* Merging patch i: its statements are added (into an empty file, they are the file). *)
Merge(c, i) == IF c = Empty THEN [b |-> "none", p |-> {i}] ELSE [b |-> c.b, p |-> c.p \cup {i}]

Actors == Patches \cup {"stream", "run", "cu"}

VARIABLES
    hist,       \* ghost: contents of every write and stream chunk, in order (stamp = index)
    file,       \* the file: [c, st] (st: the stamp of the write that made it)
    done,       \* ghost: stamp of the latest completed write (editor done, patch or stream answered)
    lock,       \* the page lock: "free" or its holder
    pg,         \* the page record (s.pages[name]): [c, s] (s: streaming)
    sess,       \* the view's program: [c, s]
    double,     \* ghost: a view was given the program it already had (a second render of it)
    spend,      \* per actor: None, or the program its setPage still has to give the view
    ePhase, eTarget, nEditor,                \* the editor
    pc, local, wst, acked, wrote, replaced,  \* patches; wst: stamp of the patch's write
    lostEditor,                              \* ghost: a patch overwrote an editor write it never read
    sPc, sSnap, sNeed, badRestore, nStreams, \* the stream
    wDirty, wPhase, wRead, wLast, chan,      \* the watcher and its channel to Server.Run
    wLate,                                   \* a write's file event may still come late
    cPc, cB, cTries, cNeed, cExempt, nCalls, badAnswer  \* the API call

vars == <<hist, file, done, lock, pg, sess, double, spend, ePhase, eTarget, nEditor, pc, local, wst, acked,
          wrote, replaced, lostEditor, sPc, sSnap, sNeed, badRestore, nStreams, wDirty, wPhase, wRead, wLast,
          chan, wLate, cPc, cB, cTries, cNeed, cExempt, nCalls, badAnswer>>

editorVars == <<ePhase, eTarget, nEditor>>
patchVars == <<pc, local, wst, acked, wrote, replaced, lostEditor>>
streamVars == <<sPc, sSnap, sNeed, badRestore, nStreams>>
watchVars == <<wDirty, wPhase, wRead, wLast, chan, wLate>>
callVars == <<cPc, cB, cTries, cNeed, cExempt, nCalls, badAnswer>>

Init ==
    /\ hist = <<Init0>> /\ file = [c |-> Init0, st |-> 1] /\ done = 1 /\ lock = "free"
    /\ pg = [c |-> Init0, s |-> FALSE] /\ sess = pg /\ double = FALSE
    /\ spend = [a \in Actors |-> None]
    /\ ePhase = "idle" /\ eTarget = "nil" /\ nEditor = 0
    /\ pc = [i \in Patches |-> "idle"] /\ local = [i \in Patches |-> NoRead]
    /\ wst = [i \in Patches |-> 0] /\ acked = {} /\ wrote = {} /\ replaced = {}
    /\ lostEditor = FALSE
    /\ sPc = (IF Streams > 0 THEN "idle" ELSE "done") /\ sSnap = None /\ sNeed = 0
    /\ badRestore = FALSE /\ nStreams = 0
    /\ wDirty = FALSE /\ wPhase = "idle" /\ wRead = NoC /\ wLast = Init0 /\ chan = <<>>
    /\ wLate = FALSE
    /\ cPc = "idle" /\ cB = NoC /\ cTries = 0 /\ cNeed = 0 /\ cExempt = FALSE /\ nCalls = 0
    /\ badAnswer = FALSE

Max(a, b) == IF a > b THEN a ELSE b
NewStamp == Len(hist) + 1

(* Write c to the file (a rename, or a truncate). Every write raises a watcher event, and *)
(* may raise another that comes late (WatchLate).                                       *)
WriteFile(c) ==
    /\ hist' = Append(hist, c)
    /\ file' = [c |-> c, st |-> NewStamp]
    /\ wDirty' = TRUE
    /\ wLate' = TRUE

(* A whole-file write (editor, stream end) replaces what patches wrote before it. *)
Replace == replaced' = replaced \cup wrote

(* No setPage is between its two steps (pageSet). *)
SetPageFree == Mutation = "oldRun" \/ \A a \in Actors : spend[a] = None

(* setPage, first step: the page record. Equal text and flag: nothing to do. *)
(* Every action that uses it also requires SetPageFree.                     *)
SetPage(a, v) ==
    IF pg = v /\ Mutation # "noDedupe"
    THEN UNCHANGED <<pg, spend>>
    ELSE /\ pg' = v
         /\ spend' = [spend EXCEPT ![a] = v]

(* setPage, second step: the view takes the program (setSource). *)
ViewSet ==
    \E a \in Actors :
        /\ spend[a] # None
        /\ sess' = spend[a]
        /\ double' = (double \/ spend[a] = sess)
        /\ spend' = [spend EXCEPT ![a] = None]
        /\ UNCHANGED <<hist, file, done, lock, pg, editorVars, patchVars, streamVars, watchVars,
                       callVars>>

Idle(a) == spend[a] = None

(* The view reflects every write up to stamp n: it shows the content of write n or of a later one. *)
Reflects(v, n) == \E k \in n..Len(hist) : hist[k] = v.c

-------------------------------------------------------------------------------
(* The agent's editor *)

EditorWrite ==
    /\ ePhase = "idle" /\ nEditor < MaxEditor
    /\ \E b \in EditorChoices :
        /\ WriteFile(EditorText(b))
        /\ done' = NewStamp
    /\ Replace
    /\ nEditor' = nEditor + 1
    /\ UNCHANGED <<lock, pg, sess, double, spend, ePhase, eTarget, pc, local, wst, acked, wrote, lostEditor,
                   streamVars, wPhase, wRead, wLast, chan, callVars>>

EditorTruncate ==
    /\ TruncWrites /\ ePhase = "idle" /\ nEditor < MaxEditor
    /\ \E b \in EditorChoices : eTarget' = b
    /\ WriteFile(Empty)
    /\ Replace
    /\ ePhase' = "trunc" /\ nEditor' = nEditor + 1
    /\ UNCHANGED <<done, lock, pg, sess, double, spend, pc, local, wst, acked, wrote, lostEditor,
                   streamVars, wPhase, wRead, wLast, chan, callVars>>

EditorFinish ==
    /\ ePhase = "trunc"
    /\ WriteFile(EditorText(eTarget))
    /\ done' = NewStamp
    /\ Replace
    /\ ePhase' = "idle" /\ eTarget' = "nil"
    /\ UNCHANGED <<lock, pg, sess, double, spend, nEditor, pc, local, wst, acked, wrote, lostEditor,
                   streamVars, wPhase, wRead, wLast, chan, callVars>>

-------------------------------------------------------------------------------
(* patch *)

UsesLock == Mutation # "noLock"

PatchLockRead(i) ==
    /\ pc[i] = "idle" \/ (MoreSteps /\ pc[i] = "done")   \* MoreSteps: a patch id is used again
    /\ UsesLock => lock = "free"
    /\ lock' = IF UsesLock THEN i ELSE lock
    /\ local' = [local EXCEPT ![i] = file]
    /\ pc' = [pc EXCEPT ![i] = "read"]
    /\ UNCHANGED <<hist, file, done, pg, sess, double, spend, editorVars, wst, acked, wrote, replaced,
                   lostEditor, streamVars, watchVars, callVars>>

(* An editor write between this patch's read and its write is overwritten unseen. *)
PatchWrite(i) ==
    /\ pc[i] = "read"
    /\ WriteFile(Merge(local[i].c, i))
    /\ wst' = [wst EXCEPT ![i] = NewStamp]
    /\ wrote' = wrote \cup {i}
    /\ lostEditor' = (lostEditor \/ (file.st # local[i].st /\ ~(\E j \in Patches : wst[j] = file.st)))
    /\ pc' = [pc EXCEPT ![i] = "written"]
    /\ UNCHANGED <<done, lock, pg, sess, double, spend, editorVars, local, acked, replaced, streamVars,
                   wPhase, wRead, wLast, chan, callVars>>

PatchSetPage(i) ==
    /\ pc[i] = "written" /\ SetPageFree
    /\ SetPage(i, [c |-> hist[wst[i]], s |-> FALSE])
    /\ pc' = [pc EXCEPT ![i] = "setting"]
    /\ UNCHANGED <<hist, file, done, lock, sess, double, editorVars, local, wst, acked, wrote, replaced,
                   lostEditor, streamVars, watchVars, callVars>>

PatchAnswer(i) ==
    /\ pc[i] = "setting" /\ Idle(i)
    /\ lock' = IF UsesLock THEN "free" ELSE lock
    /\ acked' = acked \cup {i}
    /\ done' = Max(done, wst[i])
    /\ pc' = [pc EXCEPT ![i] = "done"]
    /\ UNCHANGED <<hist, file, pg, sess, double, spend, editorVars, local, wst, wrote, replaced, lostEditor,
                   streamVars, watchVars, callVars>>

-------------------------------------------------------------------------------
(* stream: one chunk, then the end of the body or a failed body *)

StreamLock ==
    /\ sPc \in {"idle", "done"} /\ nStreams < Streams /\ lock = "free"
    /\ lock' = "stream"
    /\ sSnap' = pg
    /\ sPc' = "locked"
    /\ nStreams' = nStreams + 1
    /\ UNCHANGED <<hist, file, done, pg, sess, double, spend, editorVars, patchVars, sNeed, badRestore,
                   watchVars, callVars>>

(* A chunk; with MoreSteps, more chunks after the first (each one waits for the last one's *)
(* setPage, as apiStream calls setPage once per read).                                    *)
StreamChunk ==
    /\ \/ sPc = "locked"
       \/ MoreSteps /\ sPc = "chunked" /\ Idle("stream")
    /\ SetPageFree
    /\ hist' = Append(hist, Partial)
    /\ SetPage("stream", [c |-> Partial, s |-> TRUE])
    /\ sPc' = "chunked"
    /\ UNCHANGED <<file, done, lock, sess, double, editorVars, patchVars, sSnap, sNeed, badRestore,
                   nStreams, watchVars, callVars>>

StreamWrite ==
    /\ sPc = "chunked" /\ Idle("stream")
    /\ WriteFile(StreamText)
    /\ Replace
    /\ sNeed' = NewStamp   \* the stamp of the stream's own write
    /\ sPc' = "written"
    /\ UNCHANGED <<done, lock, pg, sess, double, spend, editorVars, pc, local, wst, acked, wrote, lostEditor,
                   sSnap, badRestore, nStreams, wPhase, wRead, wLast, chan, callVars>>

StreamSetPage ==
    /\ sPc = "written" /\ SetPageFree
    /\ SetPage("stream", [c |-> hist[sNeed], s |-> FALSE])
    /\ sPc' = "setting"
    /\ UNCHANGED <<hist, file, done, lock, sess, double, editorVars, patchVars, sSnap, sNeed, badRestore,
                   nStreams, watchVars, callVars>>

StreamAnswer ==
    /\ sPc = "setting" /\ Idle("stream")
    /\ lock' = "free"
    /\ done' = Max(done, sNeed)
    /\ sPc' = "done"
    /\ UNCHANGED <<hist, file, pg, sess, double, spend, editorVars, patchVars, sSnap, sNeed, badRestore,
                   nStreams, watchVars, callVars>>

(* The body fails: restorePage reads the file and setPage's it. sNeed records the writes *)
(* completed by then: the restored view must reflect them.                              *)
StreamAbort ==
    /\ \/ sPc = "chunked"
       \/ MoreSteps /\ sPc = "locked"
    /\ Idle("stream") /\ SetPageFree
    /\ SetPage("stream", IF Mutation = "restoreSnapshot" THEN sSnap ELSE [c |-> file.c, s |-> FALSE])
    /\ sNeed' = done
    /\ sPc' = "restoring"
    /\ UNCHANGED <<hist, file, done, lock, sess, double, editorVars, patchVars, sSnap, badRestore, nStreams,
                   watchVars, callVars>>

(* restorePage has returned; the page lock is released. Checked here: the restored view   *)
(* reflects every write completed before the abort, unless the editor is mid-write.       *)
StreamRestored ==
    /\ sPc = "restoring" /\ Idle("stream")
    /\ badRestore' = (badRestore \/ ~(ePhase # "idle" \/ Reflects(sess, sNeed)))
    /\ lock' = "free"
    /\ sPc' = "done"
    /\ UNCHANGED <<hist, file, done, pg, sess, double, spend, editorVars, patchVars, sSnap, sNeed,
                   nStreams, watchVars, callVars>>

-------------------------------------------------------------------------------
(* The watcher and Server.Run *)

WatchRead ==
    /\ wDirty /\ wPhase = "idle"
    /\ wRead' = file.c
    /\ wDirty' = FALSE
    /\ wPhase' = "read"
    /\ UNCHANGED <<hist, file, done, lock, pg, sess, double, double, spend, editorVars, patchVars, streamVars,
                   wLast, chan, wLate, callVars>>

(* The second read. The code reports every settled read. *)
Suppressed(c) ==
    CASE Mutation = "watcherSuppressAll" -> c \in {hist[k] : k \in 1..Len(hist)} \ {Partial}
      [] Mutation = "suppressLast" -> c = wLast
      [] OTHER -> FALSE

WatchSettle ==
    /\ wPhase = "read"
    /\ wPhase' = "idle"
    /\ CASE file.c # wRead \/ (wRead = Empty /\ wLast # Empty) ->
              \* still changing, or possibly truncate-then-write: look again later
              /\ wDirty' = TRUE /\ UNCHANGED <<wLast, chan>>
         [] Suppressed(wRead) ->
              UNCHANGED <<wDirty, wLast, chan>>
         [] OTHER ->
              /\ wLast' = wRead
              /\ chan' = Append(chan, wRead)
              /\ UNCHANGED wDirty
    /\ UNCHANGED <<hist, file, done, lock, pg, sess, double, double, spend, editorVars, patchVars, streamVars,
                   wRead, wLate, callVars>>

(* A file event no write in this step raised: a write's event the watcher gets late, after   *)
(* it has read what the write wrote (a write raises several events, e.g. truncate and write, *)
(* or a chmod or touch follows it). The settle it schedules reports the same file again;      *)
(* Run's setPage of it changes nothing. At most one per write, so the daemon still comes to  *)
(* rest.                                                                                     *)
WatchLate ==
    /\ wLate /\ ~wDirty /\ wLate' = FALSE /\ wDirty' = TRUE
    /\ UNCHANGED <<hist, file, done, lock, pg, sess, double, spend, editorVars, patchVars, streamVars,
                   wPhase, wRead, wLast, chan, callVars>>

(* Server.Run takes the next report and, under the page lock, setPage's it if the   *)
(* file still holds it (the write that changed it raises a new report). It holds    *)
(* the lock until the view has the program.                                        *)
RunUsesLock == Mutation \notin {"runNoLock", "oldRun"}

RunApply ==
    /\ chan # <<>> /\ Idle("run") /\ SetPageFree
    /\ RunUsesLock => lock = "free"
    /\ lock' = IF RunUsesLock THEN "run" ELSE lock
    /\ IF RunUsesLock /\ Head(chan) # file.c
       THEN UNCHANGED <<pg, spend>>
       ELSE SetPage("run", [c |-> Head(chan), s |-> FALSE])
    /\ chan' = Tail(chan)
    /\ UNCHANGED <<hist, file, done, sess, double, editorVars, patchVars, streamVars, wDirty, wPhase,
                   wRead, wLast, wLate, callVars>>

RunUnlock ==
    /\ lock = "run" /\ Idle("run")
    /\ lock' = "free"
    /\ UNCHANGED <<hist, file, done, pg, sess, double, spend, editorVars, patchVars, streamVars, watchVars,
                   callVars>>

-------------------------------------------------------------------------------
(* An API call (status, state, wait, open...): catch up, then answer from the view. *)

(* Another writer is active: the property is about writes the agent completed and then asked. *)
WriterActive ==
    \/ ePhase # "idle"
    \/ \E i \in Patches : pc[i] \notin {"idle", "done"}
    \/ sPc \notin {"idle", "done"}

CallStart ==
    /\ cPc = "idle" /\ nCalls < MaxCalls
    /\ cNeed' = done
    /\ cB' = file.c
    /\ cTries' = 0
    /\ cExempt' = WriterActive
    /\ cPc' = IF Mutation = "noCatchUp" THEN "answer" ELSE "try"
    /\ nCalls' = nCalls + 1
    /\ UNCHANGED <<hist, file, done, lock, pg, sess, double, double, spend, editorVars, patchVars, streamVars,
                   watchVars, badAnswer>>

CallTry ==
    /\ cPc = "try"
    /\ RunUsesLock => lock # "run"
    /\ IF lock = "free"
       THEN lock' = "cu" /\ cPc' = "check" /\ UNCHANGED cExempt
       ELSE /\ cPc' = "answer" /\ UNCHANGED lock
            /\ cExempt' = (lock \in Patches \cup {"stream"})   \* a patch or stream holds the page
    /\ UNCHANGED <<hist, file, done, pg, sess, double, spend, editorVars, patchVars, streamVars, watchVars,
                   cB, cTries, cNeed, nCalls, badAnswer>>

CallCheck ==
    /\ cPc = "check"
    /\ IF pg.s \/ pg.c = cB \/ (cB = Empty /\ pg.c # Empty)
       THEN lock' = (IF Mutation = "cuKeepsLock" THEN lock ELSE "free") /\ cPc' = "answer"
       ELSE cPc' = "reread" /\ UNCHANGED lock
    /\ UNCHANGED <<hist, file, done, pg, sess, double, spend, editorVars, patchVars, streamVars, watchVars,
                   cB, cTries, cNeed, cExempt, nCalls, badAnswer>>

CallReread ==
    /\ cPc = "reread" /\ SetPageFree
    /\ IF file.c = cB
       THEN /\ SetPage("cu", [c |-> file.c, s |-> FALSE])
            /\ cPc' = "setting" /\ UNCHANGED <<lock, cB, cTries>>
       ELSE /\ cB' = file.c
            /\ cTries' = cTries + 1
            /\ IF cTries + 1 >= MaxTries
               THEN lock' = "free" /\ cPc' = "answer"
               ELSE cPc' = "check" /\ UNCHANGED lock
            /\ UNCHANGED <<pg, spend>>
    /\ UNCHANGED <<hist, file, done, sess, double, editorVars, patchVars, streamVars, watchVars, cNeed,
                   cExempt, nCalls, badAnswer>>

CallSet ==
    /\ cPc = "setting" /\ Idle("cu")
    /\ lock' = "free" /\ cPc' = "answer"
    /\ UNCHANGED <<hist, file, done, pg, sess, double, spend, editorVars, patchVars, streamVars, watchVars,
                   cB, cTries, cNeed, cExempt, nCalls, badAnswer>>

(* The answer comes from the view. A writer active at any point of the call exempts it. *)
CallAnswer ==
    /\ cPc = "answer"
    /\ badAnswer' = (badAnswer \/ ~(cExempt \/ WriterActive \/ Reflects(sess, cNeed)))
    /\ cPc' = "idle"
    /\ UNCHANGED <<hist, file, done, lock, pg, sess, double, double, spend, editorVars, patchVars, streamVars,
                   watchVars, cB, cTries, cNeed, cExempt, nCalls>>

-------------------------------------------------------------------------------

Next ==
    \/ EditorWrite \/ EditorTruncate \/ EditorFinish
    \/ \E i \in Patches : PatchLockRead(i) \/ PatchWrite(i) \/ PatchSetPage(i) \/ PatchAnswer(i)
    \/ StreamLock \/ StreamChunk \/ StreamWrite \/ StreamSetPage \/ StreamAnswer \/ StreamAbort
    \/ StreamRestored
    \/ WatchRead \/ WatchSettle \/ WatchLate \/ RunApply \/ RunUnlock \/ ViewSet
    \/ CallStart \/ CallTry \/ CallCheck \/ CallReread \/ CallSet \/ CallAnswer

(* Everything the daemon does on its own makes progress; the agent's steps need not happen. *)
Spec == Init /\ [][Next]_vars
        /\ WF_vars(EditorFinish) /\ WF_vars(WatchRead) /\ WF_vars(WatchSettle) /\ WF_vars(RunApply)
        /\ WF_vars(RunUnlock)
        /\ WF_vars(ViewSet)
        /\ \A i \in Patches : WF_vars(PatchWrite(i) \/ PatchSetPage(i) \/ PatchAnswer(i))
        /\ WF_vars(StreamChunk \/ StreamWrite \/ StreamSetPage \/ StreamAnswer \/ StreamRestored)
        /\ WF_vars(CallTry \/ CallCheck \/ CallReread \/ CallSet \/ CallAnswer)

-------------------------------------------------------------------------------
(* Properties *)

Content == [b: Bases \cup {"S", "none"}, p: SUBSET Patches]   \* "none": patches merged into an empty file

TypeOK ==
    /\ file.c \in Content \cup {Empty}
    /\ pg.c \in Content \cup {Empty, Partial} /\ sess.c \in Content \cup {Empty, Partial}
    /\ lock \in {"free", "stream", "cu", "run"} \cup Patches

FileP == file.c.p

(* No patch is lost: an answered patch's statements are in the file, unless a whole-file *)
(* write (the editor, a stream's end) came after the patch's write.                     *)
NoPatchLost == \A i \in acked : i \in FileP \/ i \in replaced

(* A patch never overwrites an editor write it did not read. The code cannot promise this *)
(* (the editor does not take the page lock): expected to fail, see check.sh.            *)
NoEditorWriteLost == ~lostEditor

Quiescent ==
    /\ ePhase = "idle" /\ \A i \in Patches : pc[i] \in {"idle", "done"}
    /\ sPc \in {"idle", "done"} /\ cPc = "idle" /\ lock = "free"
    /\ ~wDirty /\ wPhase = "idle" /\ chan = <<>> /\ \A a \in Actors : spend[a] = None

(* At rest, the page record and the view hold the file, as a finished program. *)
ConvergedAtRest ==
    Quiescent => /\ pg.c = file.c /\ ~pg.s
                 /\ sess.c = file.c /\ ~sess.s

(* An API answer reflects every write the agent completed before asking, when no other *)
(* writer was active around the call (a patch or stream holding the page is documented *)
(* to make catchUp give up: ADR 0007).                                                 *)
AnswerFresh == ~badAnswer

(* No double render: setPage never gives a view the program it already has (each change *)
(* renders each view once).                                                             *)
RenderOnce == ~double

(* An aborted stream restores the file as it is then: it never wipes a write that came in *)
(* while the stream ran.                                                                 *)
RestoreFresh == ~badRestore

(* Liveness: once the agent stops, the daemon gets back to rest. *)
EventuallyQuiet ==
    <>[](nEditor = MaxEditor /\ nCalls = MaxCalls /\ \A i \in Patches : pc[i] = "done"
         /\ sPc = "done") ~> Quiescent
=============================================================================
