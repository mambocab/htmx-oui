#!/usr/bin/env bash
# Model-check the TLA+ models in formal/ with TLC (ADR 0009).
#
# Three kinds of run:
#   holds: TLC must find no violation. The model is the code; regressions/*.cfg are the
#          configs that found bugs since fixed (ADR 0009), kept as holds runs.
#   bug:   TLC must find the named property violated: a limit of the code's design that the
#          model reproduces (bugs/*.cfg; each file says which).
#   teeth: a mutation breaks one rule on purpose; TLC must find the property that depends on
#          it violated, which shows the property can fail (mutations/*.cfg). Some mutations
#          put back what the code did before a fix.
#
# Downloads tla2tools.jar (release v1.7.4) into formal/.cache on first use and checks its
# SHA-256 before every run. Takes about 5 minutes on 4 idle cores.
#
# Usage: check.sh [MODULE...]   (no arguments: every model; else only the models named, e.g.
# check.sh SessionSync)
set -euo pipefail
cd "$(dirname "$0")"
source "$PWD/tla.sh"  # sets jar
tlc() { java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers auto -deadlock -nowarning -metadir "$PWD/.cache/states" "$@" 2>&1; }

failed=()
only=" $* "
# skip MODULE: true if models were named and MODULE is not one of them.
skip() { [ "$only" != "  " ] && [[ "$only" != *" $1 "* ]]; }

# holds MODULE CFG: TLC finds no violation.
holds() {
  skip "$1" && return 0
  local start=$SECONDS out
  if out=$(tlc -config "$2" "$1.tla"); then
    echo "holds  $2: $(echo "$out" | grep -o '[0-9,]* distinct states found' | tail -1), $((SECONDS - start))s"
  else
    echo "$out" | tail -80
    echo "FAILED $2: expected no violation; TLC's output is above"
    failed+=("$2")
  fi
}

# violated MODULE CFG PROPERTY KIND: TLC reports PROPERTY violated. KIND is "bug" or "teeth".
violated() {
  skip "$1" && return 0
  local start=$SECONDS out
  out=$(tlc -config "$2" "$1.tla") || true
  if echo "$out" | grep -qE "(Invariant|Action property) $3 is violated" ||
     { echo "$out" | grep -q "Temporal properties were violated" && grep -q "^PROPERTIES $3\$" "$2"; }; then
    printf '%-6s %s: %s violated as expected, %ss\n' "$4" "$2" "$3" "$((SECONDS - start))"
  else
    echo "$out" | tail -40
    echo "FAILED $2: expected TLC to report $3 violated; TLC's output is above"
    failed+=("$2")
  fi
}
bug() { violated "$1" "$2" "$3" bug; }
teeth() { violated "$1" "$2" "$3" teeth; }

echo "== SessionSync: one view, field edits, clicks, queries"
holds SessionSync SessionSync.cfg
holds SessionSync clicks/SessionSync.cfg
holds SessionSync live/SessionSync.cfg
holds SessionSync regressions/SessionSync-twoFails.cfg
teeth SessionSync mutations/SessionSync-pendingFromSend.cfg TypedValueStays
teeth SessionSync mutations/SessionSync-releaseTwice.cfg ReleasedOnce
teeth SessionSync mutations/SessionSync-slotKeepsOld.cfg ConvergedAtRest
teeth SessionSync mutations/SessionSync-noRetry.cfg ConvergedAtRest
teeth SessionSync mutations/SessionSync-noGenCheck.cfg ActionMatchesRender
teeth SessionSync mutations/SessionSync-noVersionCheck.cfg VersionMonotone
teeth SessionSync mutations/SessionSync-genOnStale.cfg GenMonotone
teeth SessionSync mutations/SessionSync-reloadOverwrites.cfg UserValueSurvivesReload
teeth SessionSync mutations/SessionSync-acceptStaleQuery.cfg QueryNotStale
teeth SessionSync mutations/SessionSync-reloadSkipsTouched.cfg EventuallyQuiet

echo "== FileSync: the file, patch, stream, the watcher, the API's catch-up"
holds FileSync FileSync.cfg
holds FileSync FileSync-calls.cfg
holds FileSync FileSync-stream.cfg
holds FileSync FileSync-live.cfg
holds FileSync regressions/FileSync-revert.cfg
holds FileSync regressions/FileSync-runRace.cfg
holds FileSync regressions/FileSync-stale.cfg
holds FileSync regressions/FileSync-answer.cfg
holds FileSync regressions/FileSync-restore.cfg
bug FileSync bugs/FileSync-editorLost.cfg NoEditorWriteLost
teeth FileSync mutations/FileSync-noLock.cfg NoPatchLost
teeth FileSync mutations/FileSync-watcherSuppressAll.cfg ConvergedAtRest
teeth FileSync mutations/FileSync-suppressLast.cfg ConvergedAtRest
teeth FileSync mutations/FileSync-runNoLock.cfg ConvergedAtRest
teeth FileSync mutations/FileSync-runNoLock-answer.cfg AnswerFresh
teeth FileSync mutations/FileSync-oldRun-stale.cfg RenderOnce
teeth FileSync mutations/FileSync-oldRun-restore.cfg RestoreFresh
teeth FileSync mutations/FileSync-noCatchUp.cfg AnswerFresh
teeth FileSync mutations/FileSync-restoreSnapshot.cfg RestoreFresh
teeth FileSync mutations/FileSync-noDedupe.cfg RenderOnce
teeth FileSync mutations/FileSync-cuKeepsLock.cfg EventuallyQuiet

echo "== WaitCursor: the event log, the wait cursor, acknowledgements, crashes"
holds WaitCursor WaitCursor.cfg
holds WaitCursor WaitCursor-one.cfg
holds WaitCursor WaitCursor-crash.cfg
holds WaitCursor regressions/WaitCursor-truncate.cfg
holds WaitCursor regressions/WaitCursor-lostResponse.cfg
holds WaitCursor regressions/WaitCursor-saveFails.cfg
teeth WaitCursor mutations/WaitCursor-ackJumps.cfg NoSkip
teeth WaitCursor mutations/WaitCursor-ackOnSend.cfg NoSkip
teeth WaitCursor mutations/WaitCursor-truncSave.cfg NoSkip
teeth WaitCursor mutations/WaitCursor-nextUnlocked.cfg RepeatOnlyAfterFault

echo "== Views: several views of a page, the cap, eviction, deferred renders"
holds Views Views.cfg
holds Views regressions/Views-create.cfg
holds Views regressions/Views-evict.cfg
teeth Views mutations/Views-evictAny.cfg EvictOnlyIdle
teeth Views mutations/Views-oldEvict.cfg EvictOnlyIdle
teeth Views mutations/Views-oldCreate.cfg ConnectedLatest
teeth Views mutations/Views-noDeferredApply.cfg ConnectedLatest
teeth Views mutations/Views-slotKeepsOld.cfg ConnectedLatest

if [ ${#failed[@]} -gt 0 ]; then
  echo "${#failed[@]} run(s) did not give the expected result: ${failed[*]}"
  exit 1
fi
echo "all runs gave the expected result"
