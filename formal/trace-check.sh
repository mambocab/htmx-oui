#!/usr/bin/env bash
# Trace checking (ADR 0009): run the code with its trace log on and check that each logged run
# is a behaviour of the TLA+ models.
#
# Builds the daemon into a temporary directory, runs these with HTMX_OUI_TRACE set:
#   go test ./internal/server                      the daemon's own tests (fault and agent-loop
#                                                  tests included)
#   reference/scripts/agent-loop.mjs --seed 1      the agent loop against a daemon, with restarts
#   reference/scripts/interact/{edit,forms,client,query}.mjs   browser groups (oui.js logs its
#                                                  steps)
# then formal/tracecheck, which splits the logs into one trace per model instance and has TLC
# check each against formal/trace/<Model>Trace.tla, and prints each model's step coverage.
# Exit status 1 when a suite fails, a trace is rejected, a model has fewer accepted steps than
# its floor (below), or a kind of step is in no accepted trace (formal/tracecheck/coverage.go)
# other than those listed below as not reached.
#
# Usage: formal/trace-check.sh [--go-only] [--port N] [--keep DIR] [-- TRACECHECK-ARGS...]
#   --go-only   only go test (no Node, Playwright or browser needed)
#   --port N    first of the 5 ports the browser suites use (default 7500)
#   --keep DIR  write the logs and generated traces into DIR and keep them (they are kept in
#               a temporary directory anyway when something fails)
# Needs Java, Go, and for the browser suites Node and `npm ci` in reference/ (with Playwright's
# Chromium). Takes about 4 minutes on 4 cores.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
go_only=0 port=7500 keep="" extra=()
while [ $# -gt 0 ]; do
  case "$1" in
    --go-only) go_only=1 ;;
    --port) port=$2; shift ;;
    --keep) keep=$2; shift ;;
    --) shift; extra=("$@"); break ;;
    *) echo "usage: formal/trace-check.sh [--go-only] [--port N] [--keep DIR] [-- TRACECHECK-ARGS...]" >&2; exit 2 ;;
  esac
  shift
done

source "$root/formal/tla.sh"  # sets jar

if [ -n "$keep" ]; then
  mkdir -p "$keep"
  dir=$(cd "$keep" && pwd)
else
  dir=$(mktemp -d)
  trap 'rm -rf "$dir"' EXIT
fi
rm -f "$dir"/*.jsonl
go build -o "$dir/htmx-oui" ./cmd/htmx-oui
go build -o "$dir/tracecheck" ./formal/tracecheck

failed=()
start=$SECONDS
echo "== running the suites with the trace log on (logs in $dir)"
HTMX_OUI_TRACE="$dir/go.jsonl" go test -count=1 ./internal/server > "$dir/go.out" 2>&1 &
pids=($!) names=(go)
if [ "$go_only" = 0 ]; then
  (cd reference && HTMX_OUI_TRACE="$dir/agent.jsonl" node scripts/agent-loop.mjs --bin "$dir/htmx-oui" --port "$port" --seed 1) > "$dir/agent.out" 2>&1 &
  pids+=($!) names+=(agent)
  p=$((port + 1))
  for g in edit forms client query; do
    (cd reference && HTMX_OUI_TRACE="$dir/$g.jsonl" node "scripts/interact/$g.mjs" --bin "$dir/htmx-oui" --port "$p") > "$dir/$g.out" 2>&1 &
    pids+=($!) names+=("$g")
    p=$((p + 1))
  done
fi
for i in "${!pids[@]}"; do
  if wait "${pids[$i]}"; then
    echo "ok     ${names[$i]}"
  else
    tail -20 "$dir/${names[$i]}.out"
    echo "FAILED ${names[$i]}: the suite failed with the trace log on; its output is above"
    failed+=("${names[$i]}")
  fi
done
echo "suites took $((SECONDS - start))s"

echo "== checking the traces"
start=$SECONDS
# Floors and the kinds of step these suites do not reach yet (each a path the code logs that
# no suite drives with the log on, or a model stops at): a kind missing from a run that is not
# listed here fails it, and so does a model with fewer accepted steps than its floor.
#   fs.cu.fail, fs.patch.fail  a read or write of a page file failing (FileSync stops there)
#   ss.sync                    a deferred render applied when the browser connects (forms
#                              logs one, in a trace cut by -max)
# --go-only also misses ss.sse.gone (a browser connecting to a closed view) and ss.loop (a
# query result pushed to a connected browser): only the browser suites reach them.
cov=(-require -min-steps 100 -allow-unchecked "fs.cu.fail,fs.patch.fail,ss.sync")
if [ "$go_only" = 1 ]; then
  # Without the browser: no b.* steps, and what only browser suites reach.
  cov=(-no-browser -require -min-steps 100 -allow-unchecked "fs.cu.fail,fs.patch.fail,ss.sync,ss.sse.gone,ss.loop")
fi
if ! "$dir/tracecheck" -out "$dir/traces" "${cov[@]}" "${extra[@]}" "$dir"/*.jsonl; then
  failed+=(tracecheck)
fi
echo "tracecheck took $((SECONDS - start))s"

if [ ${#failed[@]} -gt 0 ]; then
  trap - EXIT
  echo "trace checking failed: ${failed[*]} (logs and traces kept in $dir)"
  exit 1
fi
echo "every trace is a behaviour of its model"
