#!/usr/bin/env bash
# Prints what scripts/check.sh kept of the failed suites in DIR (its --logs folder): the last
# 200 lines of each log and the first 120 lines of each diff text it copied, each in a
# collapsible group of the GitHub Actions log, so a failure can be read without the artifact.
# Usage: scripts/ci-failures.sh DIR
dir=${1:?usage: scripts/ci-failures.sh DIR}
[ -d "$dir" ] || { echo "no logs in $dir"; exit 0; }
shopt -s nullglob globstar
for log in "$dir"/*.log; do
  echo "::group::$(basename "$log" .log): end of the log"
  tail -n 200 "$log"
  echo "::endgroup::"
done
for f in "$dir"/*.files/**/*.diff.txt "$dir"/*.files/**/diff.txt; do
  echo "::group::${f#"$dir"/}"
  head -n 120 "$f"
  echo "::endgroup::"
done
