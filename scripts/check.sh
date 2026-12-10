#!/usr/bin/env bash
# Runs htmx-oui's checks and prints one line per check and a table at the end. The justfile
# at the repo root is the interface (`just fast`, `just pre-commit`, `just pre-push`, `just ci`,
# or one suite: `just fidelity`); this script holds the suites, their ports, the tiers and the
# path rules that pick suites for what changed.
#
# Usage: scripts/check.sh [--bin PATH] [--jobs N] [--logs DIR] [--keep-logs] [--list]
#                         [--since REF | --all] [--dry-run]
#                         (--tier fast|pre-commit|pre-push|ci|nightly [--group NAME] | SUITE...)
#                         [-- ARGS]
#        scripts/check.sh --groups ci|nightly
#   --tier     run a tier. fast, pre-commit and pre-push check what changed (see "Changed
#              files" and "Path rules" below); ci runs every suite on everything; nightly
#              runs ci and the slow browser variants and the soak
#   --group    with --tier ci or nightly: only the suites of this group (see --list); CI runs
#              each group as its own job
#   --since    the changes are those since REF (default: HEAD for fast and pre-commit; for
#              pre-push, where the branch left its upstream, or origin/main without one)
#   --all      ignore what changed: run everything the tier can pick
#   --dry-run  print the changed files and what the tier would run, and stop
#   SUITE      run these suites, on everything (see --list)
#   --groups   print the tier's groups as a JSON array (for the CI job matrix) and stop
#   -- ARGS    extra arguments for the suite's command (one suite only), e.g. -- --only tabs
#   --bin      test this binary instead of building one into a temporary directory
#              (also OUI_BIN)
#   --jobs     run up to N suites at once (default 1); suites that compare pixels or depend
#              on timing still run one at a time
#   --logs     where to keep logs (default: a new directory under $TMPDIR); logs of passing
#              suites are deleted unless --keep-logs
# Exit code: 0 all passed (or nothing to check), 1 a suite failed, 2 bad arguments or a
# missing prerequisite.
set -uo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
ref="$repo/reference"

# Tiers; times on 4 cores in README, Development.
#   fast        gofmt on the changed .go files, go vet on their packages, node --check on the
#               changed .js/.mjs/.cjs files, and coverage-gate when a path rule picks it
#   pre-commit  fast + go test -short ./... (Go's test cache reruns only the packages a change
#               reaches) + charts-test and a short lang-diff when the path rules pick them
#   pre-push    fast + go test ./... (cached the same way) + what the path rules pick, with a
#               longer lang-diff
#   ci          every suite below on everything, no selection
#   nightly     ci + fidelity in other browser settings (RTL, device pixel ratio 2, 150% zoom,
#               print, a phone) and the soak
tier_pre_push_rules=(charts-test lang-diff fidelity interact-smoke interact-client widgets-check
  agent-loop page-lifecycle assets-regen security-browser interact-typing)
# ci and nightly are split into groups that CI runs as parallel jobs (--group NAME); ci is the
# union of the ci groups, nightly adds the variant groups. Each suite is in one group.
ci_groups=(go fidelity fidelity-more fuzz charts charts-diff interact formal)
nightly_groups=("${ci_groups[@]}" variants variants-more)
declare -A group=(
  [go]="gofmt go-vet node-check go-test go-test-race go-test-long go-fuzz lang-diff lang-diff-long coverage-gate assets-regen"
  [fidelity]="fidelity fidelity-400 fidelity-mutants"
  [fidelity-more]="fidelity-dark fidelity-live hostile-strings"
  [fuzz]="edit-fuzz stream-cuts render-fuzz"
  [charts]="charts-test charts-fidelity charts-fidelity-dark charts-fidelity-themed"
  [charts-diff]="charts-diff"
  [interact]="interact-smoke interact-layout interact-content interact-forms interact-tables interact-client
    interact-edit interact-panes interact-standalone interact-mode interact-typing widgets-check
    page-lifecycle agent-loop security-browser interact-forms-latency interact-tables-latency"
  [formal]="formal trace-check"
  [variants]="fidelity-rtl fidelity-dpr2 fidelity-zoom"
  [variants-more]="fidelity-print fidelity-mobile soak"
)
tier_ci=(); tier_nightly=()
for g in "${ci_groups[@]}"; do read -ra s <<<"${group[$g]//$'\n'/ }"; tier_ci+=("${s[@]}"); done
for g in "${nightly_groups[@]}"; do read -ra s <<<"${group[$g]//$'\n'/ }"; tier_nightly+=("${s[@]}"); done

# Path rules: what a changed file (path from the repo root) picks; the first match wins.
# pre-commit uses the Node ones (charts-test, lang-diff); pre-push all of them. "smoke" is
# fidelity of testdata/fidelity/core and /forms plus interact-smoke: for files many pages
# share (render.go, page.go, CSS, oui.js, the server) and anything no rule names.
route() {
  case $1 in
    *_test.go) ;;  # go test covers it
    internal/render/c_forms*.go|assets/js/behaviors/forms.js)     fid+=(testdata/fidelity/forms) ;;
    internal/render/c_layout*.go|assets/js/behaviors/layout.js)   fid+=(testdata/fidelity/layout) ;;
    internal/render/c_content*.go|assets/js/behaviors/content.js) fid+=(testdata/fidelity/content) ;;
    internal/render/c_tables*.go|assets/js/behaviors/tables.js)   fid+=(testdata/fidelity/tables) ;;
    internal/render/c_charts.go) fid+=(testdata/fidelity/charts/*-basic.oui) ;;
    testdata/fidelity/*.oui) [ ! -f "$repo/$1" ] || fid+=("$1"); pick coverage-gate ;;
    testdata/coverage-gaps.txt|reference/scripts/coverage-gate.mjs) pick coverage-gate ;;
    assets/upstream/*|assets/vendor/*|reference/package.json|reference/package-lock.json|reference/scripts/gen-assets.mjs|reference/scripts/gen-icons.mjs)
      pick assets-regen coverage-gate; smoke ;;
    internal/lang/*|reference/scripts/lang-diff/*) pick lang-diff; smoke ;;
    assets/js/charts-src/*|assets/js/charts.js|reference/scripts/test-charts.mjs|reference/scripts/charts-test-hooks.mjs)
      pick charts-test ;;
    internal/widgets/*|internal/render/c_widget.go|assets/js/oui-widgets.js|examples/widgets/*|reference/scripts/widgets-check.mjs)
      pick widgets-check ;;
    cmd/htmx-oui/*|skills/*|extras/*|reference/scripts/agent-loop.mjs) pick agent-loop ;;
    assets/js/oui.js|reference/scripts/interact/client.mjs) pick interact-client security-browser; smoke ;;
    internal/server/security*.go|reference/scripts/security-browser.mjs) pick security-browser; smoke ;;
    reference/scripts/interact/typing.mjs) pick interact-typing ;;
    reference/scripts/page-lifecycle.mjs) pick page-lifecycle ;;
    *.md|docs/*|formal/*|examples/*|testdata/*|*/testdata/*|.github/*|.githooks/*|.gitignore|LICENSE|justfile|scripts/check.sh) ;;
    *) smoke ;;
  esac
}
picked=" "; fid=()
pick() { local s; for s; do [[ $picked == *" $s "* ]] || picked+="$s "; done; }
smoke() { fid+=(testdata/fidelity/core testdata/fidelity/forms); pick interact-smoke; }
picks() { [[ $picked == *" $1 "* ]]; }

# Selections the tiers set; empty means everything (a suite run alone, ci).
sel_go=(); sel_pkgs=(); sel_test=(); sel_js=(); sel_fid=(); langdiff_args=()

# gofmt_check FILES: fails listing the files gofmt would change (no FILES: every .go file).
gofmt_check() {
  [ $# -gt 0 ] || mapfile -t -d '' files < <(git ls-files -z -co --exclude-standard '*.go')
  [ $# -gt 0 ] || set -- "${files[@]}"
  local out; out=$(gofmt -l "$@") || return 1
  if [ -n "$out" ]; then echo "$out"; echo "$(grep -c . <<<"$out") files not gofmt-formatted (gofmt -w FILE)"; return 1; fi
  echo "$# files formatted"
}

# node_check FILES: node --check on each (no FILES: every tracked .js/.mjs/.cjs file).
node_check() {
  [ $# -gt 0 ] || mapfile -t -d '' files < <(git ls-files -z -co --exclude-standard '*.js' '*.mjs' '*.cjs' ':!:reference/node_modules')
  [ $# -gt 0 ] || set -- "${files[@]}"
  if ! printf '%s\0' "$@" | xargs -0 -n 1 -P "$(nproc 2>/dev/null || echo 2)" node --check; then
    echo "node --check failed; $# files checked"; return 1
  fi
  echo "$# files parse"
}

# sharded SCRIPT WORD PATHS [FLAGS...]: runs `node SCRIPT FLAGS... FILES...` over every .oui
# file under PATHS (space-separated directories or files), split round-robin into $OUI_SHARDS
# processes (default: the core count, at most 4), each with its own TMPDIR and OUI_SHARD (0,
# 1, ...: fidelity --live adds it to its port), and adds up their "N/M WORD" lines. It fails
# when there are no programs, or when the shards compared fewer programs than it gave them.
# For fidelity.mjs and charts-fidelity.mjs, which take files and compare one at a time.
sharded() {
  local script=$1 word=$2 dirs=$3; shift 3
  local n=${OUI_SHARDS:-$(nproc 2>/dev/null || echo 2)} files=() i st=0 pass=0 total=0 l top=$TMPDIR
  [ "$n" -le 4 ] || n=4
  # shellcheck disable=SC2086
  mapfile -t files < <(find $dirs -name '*.oui' | sort -u)
  if [ ${#files[@]} -eq 0 ]; then echo "no .oui programs in $dirs: nothing compared"; echo "0/0 $word"; return 1; fi
  [ ${#files[@]} -ge "$n" ] || n=${#files[@]}
  for ((i = 0; i < n; i++)); do
    local part=() j
    for ((j = i; j < ${#files[@]}; j += n)); do part+=("${files[j]}"); done
    mkdir -p "$top/shard$i"
    TMPDIR="$top/shard$i" OUI_SHARD=$i node "$script" "$@" "${part[@]}" >"$top/shard$i.log" 2>&1 &
  done
  for ((i = 0; i < n; i++)); do wait -n || st=1; done
  for ((i = 0; i < n; i++)); do
    echo "== shard $((i + 1))/$n"; cat "$top/shard$i.log"
    l=$(grep -E "^[0-9]+/[0-9]+ $word" "$top/shard$i.log" | tail -1)
    [ -n "$l" ] || { st=1; continue; }
    l=${l%% *}; pass=$((pass + ${l%/*})); total=$((total + ${l#*/}))
  done
  echo "$pass/$total $word"
  if [ "$total" -lt ${#files[@]} ]; then echo "the shards compared $total of ${#files[@]} programs"; st=1; fi
  return $st
}

# assets_regen: regenerates the upstream assets (gen-assets.mjs, gen-icons.mjs) from
# reference/node_modules into a temporary directory and fails naming each file that differs
# from assets/upstream and assets/vendor (an upgrade or a generator change not committed).
assets_regen() {
  local t f n=0 bad=0; t=$(mktemp -d) || return 1
  if ! { node scripts/gen-assets.mjs "$t/upstream" >/dev/null && node scripts/gen-icons.mjs "$t/upstream/lucide.json" >/dev/null; }; then
    rm -rf "$t"; return 1
  fi
  while IFS= read -r f; do
    n=$((n + 1))
    cmp -s "$t/$f" "$repo/assets/$f" || { echo "differs: assets/$f"; bad=1; }
  done < <(cd "$t" && find upstream vendor -type f | sort)
  rm -rf "$t"
  if [ $bad -eq 1 ]; then echo "regenerate and commit: cd reference && node scripts/gen-assets.mjs && node scripts/gen-icons.mjs"; return 1; fi
  echo "$n generated files match assets/"
}

# Ports: 7520-7559, 7610-7629 and 7630-7649, one per daemon suite (mode uses 7532-7534,
# fidelity-live 7630-7633, trace-check 7640-7644).
# suite NAME: sets dir (where to run), cmd (array), needs (go bin node npm ref browser java;
# bin: the htmx-oui binary, npm: reference/node_modules), serial (1: never alongside another
# suite) for NAME. Returns 1 for an unknown name.
suite() {
  dir=$ref; cmd=(); needs="go"; serial=0
  local fids="${sel_fid[*]:-$repo/testdata/fidelity}" B="go bin node npm ref browser"
  case $1 in
    gofmt)         dir=$repo; cmd=(gofmt_check ${sel_go[@]+"${sel_go[@]}"}) ;;
    go-vet)        dir=$repo; cmd=(go vet "${sel_pkgs[@]:-./...}") ;;
    node-check)    dir=$repo; needs="node"; cmd=(node_check ${sel_js[@]+"${sel_js[@]}"}) ;;
    go-test-short) dir=$repo; cmd=(go test -short "${sel_test[@]:-./...}") ;;
    go-test)       dir=$repo; serial=1; cmd=(go test ./...) ;;  # has latency tests
    go-test-race)  dir=$repo; cmd=(go test -race ./...); serial=1 ;;
    go-fuzz)       dir=$repo; serial=1; cmd=(bash -c '
        go test -run "^$" -fuzz "^FuzzParse$" -fuzztime 20s ./internal/lang &&
        go test -run "^$" -fuzz "^FuzzStreamParse$" -fuzztime 20s ./internal/lang &&
        go test -run "^$" -fuzz "^FuzzRender$" -fuzztime 30s ./internal/server && echo "3 fuzz targets ok"') ;;
    go-test-long)  dir=$repo; serial=1; cmd=(bash -c '
        go test -count=1 ./internal/lang -run Property -args -programs 3000 &&
        go test -count=1 ./internal/server -run Fault -args -fault-rounds 20 &&
        go test -count=1 ./cmd/htmx-oui -run AgentLoop -args -loop-rounds 15') ;;
    fidelity-smoke) needs=$B; serial=1
                   cmd=(sharded scripts/fidelity.mjs passed "$repo/testdata/fidelity/core $repo/testdata/fidelity/forms" --bin "$bin") ;;
    fidelity)      needs=$B; serial=1; cmd=(sharded scripts/fidelity.mjs passed "$fids" --bin "$bin") ;;
    fidelity-400)  needs=$B; serial=1; cmd=(sharded scripts/fidelity.mjs passed "$repo/testdata/fidelity" --bin "$bin" --width 400) ;;
    fidelity-dark) needs=$B; serial=1; cmd=(sharded scripts/fidelity.mjs passed "$repo/testdata/fidelity" --bin "$bin" --theme dark) ;;
    fidelity-live) needs=$B; serial=1; cmd=(sharded scripts/fidelity.mjs passed "$repo/testdata/fidelity" --bin "$bin" --live --port 7630) ;; # 7630-7633
    fidelity-rtl|fidelity-dpr2|fidelity-zoom|fidelity-print|fidelity-mobile)
                   needs=$B; serial=1; local v=${1#fidelity-}; [ "$v" != zoom ] || v=zoom150
                   cmd=(sharded scripts/fidelity.mjs passed "$repo/testdata/fidelity" --bin "$bin" --variant "$v") ;;
    fidelity-mutants) needs=$B; serial=1; cmd=(node scripts/fidelity-mutants.mjs --bin "$bin") ;;
    coverage-gate)  needs="node npm"; cmd=(node scripts/coverage-gate.mjs) ;;
    assets-regen)   needs="node npm"; cmd=(assets_regen) ;;
    interact-smoke)      needs=$B; cmd=(node scripts/interact/query.mjs --bin "$bin" --port 7535) ;;
    interact-layout)     needs=$B; cmd=(node scripts/interact/layout.mjs --bin "$bin" --port 7520) ;;
    interact-content)    needs=$B; cmd=(node scripts/interact/content.mjs --bin "$bin" --port 7521) ;;
    interact-forms)      needs=$B; cmd=(node scripts/interact/forms.mjs --bin "$bin" --port 7522) ;;
    interact-tables)     needs=$B; cmd=(node scripts/interact/tables.mjs --bin "$bin" --port 7523) ;;
    interact-client)     needs=$B; cmd=(node scripts/interact/client.mjs --bin "$bin" --port 7524) ;;
    interact-edit)       needs=$B; cmd=(node scripts/interact/edit.mjs --bin "$bin" --port 7525) ;;
    interact-panes)      needs=$B; serial=1; cmd=(node scripts/interact/panes.mjs --bin "$bin" --port 7526) ;;
    interact-query)      needs=$B; serial=1; cmd=(node scripts/interact/query.mjs --bin "$bin" --port 7527) ;;
    interact-standalone) needs=$B; cmd=(node scripts/interact/standalone.mjs --bin "$bin") ;;
    interact-mode)       needs=$B; serial=1; cmd=(node scripts/interact/mode.mjs --bin "$bin" --port 7532) ;; # 7532-7534
    interact-typing)     needs=$B; serial=1; cmd=(node scripts/interact/typing.mjs --bin "$bin" --port 7635) ;;
    interact-forms-latency)  needs=$B; serial=1; cmd=(node scripts/interact/forms.mjs --bin "$bin" --port 7611 --latency 150) ;;
    interact-tables-latency) needs=$B; serial=1; cmd=(node scripts/interact/tables.mjs --bin "$bin" --port 7612 --latency 150) ;;
    hostile-strings) needs=$B; serial=1; cmd=(node scripts/hostile-strings.mjs --bin "$bin") ;;
    stream-cuts)    needs=$B; serial=1; cmd=(node scripts/stream-cuts.mjs --bin "$bin" --port 7610) ;;
    render-fuzz)    needs=$B; serial=1; cmd=(node scripts/render-fuzz.mjs --bin "$bin") ;;
    soak)           needs="go bin node npm browser"; serial=1; cmd=(node scripts/soak.mjs --bin "$bin" --port 7636) ;;
    security-browser) needs="go bin node npm browser"; cmd=(node scripts/security-browser.mjs --bin "$bin" --port 7638) ;;
    edit-fuzz)      needs=$B; cmd=(node scripts/interact/edit-fuzz.mjs --bin "$bin" --port 7531) ;;
    widgets-check)  needs="go bin node npm browser"; cmd=(node scripts/widgets-check.mjs --bin "$bin" --port 7528) ;;
    page-lifecycle) needs="go bin node npm browser"; serial=1; cmd=(node scripts/page-lifecycle.mjs --bin "$bin" --port 7529) ;;
    agent-loop)     needs="go bin node npm browser"; serial=1; cmd=(node scripts/agent-loop.mjs --bin "$bin" --port 7530) ;;
    lang-diff)      needs="go node npm"; cmd=(node scripts/lang-diff/lang-diff.mjs ${langdiff_args[@]+"${langdiff_args[@]}"}) ;;
    lang-diff-long) needs="go node npm"; cmd=(node scripts/lang-diff/lang-diff.mjs --count 3000) ;;
    charts-test)    needs="node npm"; cmd=(node scripts/test-charts.mjs) ;;
    charts-fidelity)        needs="node npm ref browser"; serial=1; cmd=(sharded scripts/charts-fidelity.mjs "states passed" "$repo/testdata/fidelity/charts") ;;
    charts-fidelity-dark)   needs="node npm ref browser"; serial=1; cmd=(sharded scripts/charts-fidelity.mjs "states passed" "$repo/testdata/fidelity/charts" --theme dark) ;;
    charts-fidelity-themed) needs="node npm ref browser"; serial=1
                            cmd=(sharded scripts/charts-fidelity.mjs "states passed" "$repo/testdata/fidelity/charts" --theme dark --theme-file ../testdata/theme/brand.json) ;;
    charts-diff)    needs="node npm ref browser"; cmd=(node scripts/charts-diff.mjs) ;;
    formal)         needs="java"; dir=$repo; serial=1; cmd=(formal/check.sh) ;;
    trace-check)    needs="go node npm ref browser java"; dir=$repo; serial=1
                    cmd=(formal/trace-check.sh --port 7640) ;; # 7640-7644
    *) return 1 ;;
  esac
}

usage() { sed -n '2,/^# missing prerequisite/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2; }

bin=${OUI_BIN:-}; jobs=1; logs=${OUI_LOGS:-}; keep=0; tier=""; suites=(); extra=()
since=""; all=0; dry=0; grp=""
while [ $# -gt 0 ]; do
  case $1 in
    --bin)  [ $# -ge 2 ] || usage; bin=$(realpath "$2"); shift 2 ;;
    --jobs) [[ ${2:-} =~ ^[1-9][0-9]*$ ]] || { echo "--jobs needs a whole number" >&2; exit 2; }; jobs=$2; shift 2 ;;
    --logs) [ $# -ge 2 ] || usage; logs=$2; shift 2 ;;
    --keep-logs) keep=1; shift ;;
    --tier) [ $# -ge 2 ] || usage; tier=$2; shift 2 ;;
    --since) [ $# -ge 2 ] || usage; since=$2; shift 2 ;;
    --group) [ $# -ge 2 ] || usage; grp=$2; shift 2 ;;
    --groups)
      case ${2:-} in
        ci) gs=("${ci_groups[@]}") ;;
        nightly) gs=("${nightly_groups[@]}") ;;
        *) echo "--groups needs ci or nightly" >&2; exit 2 ;;
      esac
      printf '['; printf '"%s",' "${gs[@]}" | sed 's/,$//'; echo ']'; exit 0 ;;
    --all) all=1; shift ;;
    --dry-run) dry=1; shift ;;
    --list)
      echo "fast: gofmt go-vet node-check (on the changed files); by path rule: coverage-gate"
      echo "pre-commit: fast + go-test-short (changed packages); by path rule: charts-test lang-diff (short)"
      echo "pre-push: fast + go-test; by path rule: ${tier_pre_push_rules[*]}"
      echo "ci: ${tier_ci[*]}"
      echo "nightly: ci + ${tier_nightly[*]:${#tier_ci[@]}}"
      echo "groups (--group; ci: ${ci_groups[*]}; nightly adds ${nightly_groups[*]:${#ci_groups[@]}}):"
      for g in "${nightly_groups[@]}"; do echo "  $g: $(echo ${group[$g]})"; done; exit 0 ;;
    --) shift; [ "${1:-}" = -- ] && shift; extra=("$@"); break ;;
    -h|--help) usage ;;
    -*) echo "unknown argument $1" >&2; usage ;;
    *) suite "$1" || { echo "unknown suite $1 (scripts/check.sh --list)" >&2; exit 2; }; suites+=("$1"); shift ;;
  esac
done
case $tier in
  ""|fast|pre-commit|pre-push|ci|nightly) ;;
  *) echo "unknown tier $tier: fast, pre-commit, pre-push, ci or nightly" >&2; exit 2 ;;
esac
if { [ -n "$since" ] || [ $all -eq 1 ] || [ $dry -eq 1 ]; } && [[ ! $tier =~ ^(fast|pre-commit|pre-push)$ ]]; then
  echo "--since, --all and --dry-run go with --tier fast, pre-commit or pre-push" >&2; exit 2
fi
[ -z "$since" ] || [ $all -eq 0 ] || { echo "--since and --all exclude each other" >&2; exit 2; }
if [ -n "$grp" ]; then
  [[ $tier =~ ^(ci|nightly)$ ]] || { echo "--group goes with --tier ci or nightly" >&2; exit 2; }
  if [ "$tier" = ci ]; then gs=" ${ci_groups[*]} "; else gs=" ${nightly_groups[*]} "; fi
  [[ $gs == *" $grp "* ]] || { echo "unknown $tier group $grp:$gs" >&2; exit 2; }
fi

# Changed files: the working tree and index against the base, plus untracked files that are
# not ignored. The base is HEAD for fast and pre-commit; for pre-push, also the commits not
# yet on the upstream branch (where HEAD left @{upstream}, else origin/main, else HEAD).
if [[ $tier =~ ^(fast|pre-commit|pre-push)$ ]]; then
  cd "$repo" || exit 2
  if [ $all -eq 1 ]; then
    mapfile -t -d '' sel_go < <(git ls-files -z -co --exclude-standard '*.go')
    mapfile -t -d '' sel_js < <(git ls-files -z -co --exclude-standard '*.js' '*.mjs' '*.cjs' ':!:reference/node_modules')
    picked=" ${tier_pre_push_rules[*]} coverage-gate "; fid=(testdata/fidelity)
    langdiff_args=(--count 200)
    echo "all files (--all)"
  else
    base=HEAD; label=HEAD
    if [ -n "$since" ]; then
      git rev-parse -q --verify "$since^{commit}" >/dev/null || { echo "--since: no commit $since" >&2; exit 2; }
      base=$(git merge-base HEAD "$since" 2>/dev/null || echo "$since"); label=$since
    elif [ "$tier" = pre-push ]; then
      for up in '@{upstream}' origin/main; do
        if git rev-parse -q --verify "$up^{commit}" >/dev/null 2>&1; then
          base=$(git merge-base HEAD "$up") && label=$(git rev-parse --abbrev-ref "$up") && break
        fi
      done
    fi
    mapfile -t changed < <({ git diff --name-only "$base" --; git ls-files -o --exclude-standard; } | sort -u)
    what="since $label ($(git rev-parse --short "$base"))"
    if [ ${#changed[@]} -eq 0 ]; then echo "no changes $what: nothing to check"; exit 0; fi
    echo "${#changed[@]} files changed $what"
    for f in "${changed[@]}"; do
      [ $dry -eq 0 ] || echo "  $f"
      route "$f"
      # The Go package a file belongs to, for pre-commit's tests: its own directory (above any
      # testdata) or the nearest one above it with Go files; go.mod or go.sum: every package.
      case $f in
        go.mod|go.sum) sel_test+=(./...) ;;
        *) d=$(dirname "$f"); d=${d%%/testdata*}
           while [ "$d" != . ] && ! compgen -G "$d/*.go" >/dev/null; do d=$(dirname "$d"); done
           [ "$d" = . ] || sel_test+=("./$d") ;;
      esac
      [ -f "$f" ] || continue
      case $f in
        *.go) sel_go+=("$f")
              d=$(dirname "$f"); [[ /$d/ == */testdata/* ]] || sel_pkgs+=("./$d") ;;
        *.js|*.mjs|*.cjs) sel_js+=("$f") ;;
      esac
    done
    mapfile -t sel_pkgs < <(printf '%s\n' ${sel_pkgs[@]+"${sel_pkgs[@]}"} | sort -u | grep .)
    mapfile -t sel_test < <(printf '%s\n' ${sel_test[@]+"${sel_test[@]}"} | sort -u | grep .)
    [[ " ${sel_test[*]} " != *" ./... "* ]] || sel_test=(./...)
  fi
  [ ${#sel_go[@]} -eq 0 ] || suites+=(gofmt)
  [ ${#sel_pkgs[@]} -eq 0 ] && [ $all -eq 0 ] || suites+=(go-vet)
  [ ${#sel_js[@]} -eq 0 ] || suites+=(node-check)
  ! picks coverage-gate || suites+=(coverage-gate)
  case $tier in
    pre-commit)
      [ ${#sel_test[@]} -eq 0 ] && [ $all -eq 0 ] || suites+=(go-test-short)
      ! picks charts-test || suites+=(charts-test)
      ! picks lang-diff || { suites+=(lang-diff); langdiff_args=(--count 20 --only parse,eval,merge); } ;;
    pre-push)
      suites+=(go-test)
      [ ${#langdiff_args[@]} -gt 0 ] || langdiff_args=(--count 200)
      for s in "${tier_pre_push_rules[@]}"; do
        if [ "$s" = fidelity ]; then
          [ ${#fid[@]} -eq 0 ] || { sel_fid=("${fid[@]/#/$repo/}"); suites+=(fidelity); }
        elif picks "$s"; then suites+=("$s"); fi
      done ;;
  esac
  [ ${#sel_fid[@]} -eq 0 ] || echo "fidelity: $(cd "$repo" && find "${fid[@]}" -name '*.oui' | sort -u | wc -l) programs in $(printf '%s\n' "${fid[@]}" | sed 's,^testdata/fidelity$,all,; s,^testdata/fidelity/,,; s,/[^/]*$,,' | sort -u | xargs)"
  [ ${#langdiff_args[@]} -eq 0 ] || ! [[ " ${suites[*]} " == *" lang-diff "* ]] || echo "lang-diff: ${langdiff_args[*]}"
  if [ $dry -eq 1 ]; then echo "would run: ${suites[*]:-nothing}"; exit 0; fi
  if [ ${#suites[@]} -eq 0 ]; then echo "nothing for $tier to check in these changes"; exit 0; fi
elif [ -n "$grp" ]; then
  read -ra g <<<"${group[$grp]//$'\n'/ }"; suites+=("${g[@]}")
elif [ "$tier" = ci ]; then
  suites+=("${tier_ci[@]}")
elif [ "$tier" = nightly ]; then
  suites+=("${tier_nightly[@]}")
fi
[ ${#suites[@]} -gt 0 ] || usage
if [ ${#extra[@]} -gt 0 ] && [ ${#suites[@]} -ne 1 ]; then echo "-- ARGS needs exactly one suite" >&2; exit 2; fi

# Prerequisites: only those the chosen suites need; everything missing is listed at once.
need=" "
for s in "${suites[@]}"; do suite "$s"; need+="$needs "; done
missing=()
has() { [[ $need == *" $1 "* ]]; }
if has go; then
  want=$(sed -n 's/^go \([0-9.]*\)$/\1/p' "$repo/go.mod")
  if ! command -v go >/dev/null; then missing+=("Go $want (https://go.dev/dl/)")
  else
    have=$(go env GOVERSION | sed 's/^go//')
    [ "$(printf '%s\n%s\n' "$want" "$have" | sort -V | head -1)" = "$want" ] || missing+=("Go $want or later (found $have)")
  fi
fi
if has node || has npm || has ref || has browser; then
  if ! command -v node >/dev/null; then missing+=("Node 22 (https://nodejs.org/)")
  else
    nv=$(node -p 'process.versions.node')
    [ "${nv%%.*}" -ge 22 ] || missing+=("Node 22 or later (found $nv)")
    if has npm || has ref || has browser; then
      [ -d "$ref/node_modules/@openuidev/react-lang" ] || missing+=("npm packages in reference/ (cd reference && npm ci)")
    fi
  fi
fi
if has ref; then
  for f in ref-bundle.js index.html openui.css; do
    [ -f "$ref/dist/$f" ] || { missing+=("reference/dist/$f (npm ci in reference/, then just ref-bundle)"); break; }
  done
  # A bundle older than what it is built from compares against an upstream that is not the
  # pinned one (or not this page): rebuild it.
  for pair in "ref-bundle.js src/entry.jsx" "ref-bundle.js package-lock.json" "ref-bundle.js node_modules/.package-lock.json" \
              "index.html src/page.html" "openui.css node_modules/@openuidev/react-ui/dist/styles/index.css"; do
    set -- $pair
    if [ -f "$ref/dist/$1" ] && [ -e "$ref/$2" ] && [ "$ref/dist/$1" -ot "$ref/$2" ]; then
      missing+=("reference/dist/$1 is older than reference/$2: rebuild it with just ref-bundle")
    fi
  done
fi
if has browser && command -v node >/dev/null; then
  pw=$(cd "$ref" && node -e '
    let pw; try { pw = require("playwright"); } catch { try { pw = require(require("child_process").execSync("npm root -g").toString().trim() + "/playwright"); } catch { console.log("noplaywright"); process.exit(); } }
    console.log(require("fs").existsSync(pw.chromium.executablePath()) ? "ok" : "nochromium " + pw.chromium.executablePath());' 2>/dev/null)
  case $pw in
    ok) ;;
    noplaywright) missing+=("Playwright (npm i -g playwright)") ;;
    *) missing+=("Playwright's Chromium (npx playwright install chromium; looked for ${pw#nochromium })") ;;
  esac
fi
if has java; then command -v java >/dev/null || missing+=("Java 11 or later, for formal/check.sh"); fi
if [ ${#missing[@]} -gt 0 ]; then
  echo "missing prerequisites:" >&2; printf '  %s\n' "${missing[@]}" >&2; exit 2
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/htmx-oui-check.XXXXXX")
trap 'rm -rf "$work"' EXIT
logs=${logs:-$(mktemp -d "${TMPDIR:-/tmp}/htmx-oui-logs.XXXXXX")}
mkdir -p "$logs"; logs=$(cd "$logs" && pwd)

if has bin && [ -z "$bin" ]; then
  bin="$work/htmx-oui"
  if ! (cd "$repo" && go build -o "$bin" ./cmd/htmx-oui) >"$logs/build.log" 2>&1; then
    cat "$logs/build.log"; echo "FAIL build (log: $logs/build.log)"; exit 1
  fi
  rm -f "$logs/build.log"
fi

# A short count for the summary line, from the end of a suite's log.
counts() {
  local log=$1 l
  case $2 in
    go-vet) [ -s "$log" ] && echo "$(grep -c . "$log") lines of findings" || echo "clean"; return ;;
    gofmt|node-check) l=$(grep . "$log" | tail -1); echo "${l:0:70}"; return ;;
    go-test*)
      echo "$(grep -c '^ok ' "$log") packages ok, $(grep -cE '^(FAIL|--- FAIL)' "$log") failures"; return ;;
    trace-check|coverage-gate|assets-regen|soak|go-fuzz) l=$(grep . "$log" | tail -1); echo "${l:0:70}"; return ;;
    formal) echo "$(grep -cE '^(holds|bug|teeth)' "$log") runs ok, $(grep -c '^FAILED' "$log") failed"; return ;;
    charts-test) echo "$(sed -n 's/^# pass /pass /p' "$log" | tail -1), $(sed -n 's/^# fail /fail /p' "$log" | tail -1)"; return ;;
  esac
  l=$(grep -E '^[0-9]+/[0-9]+ |cases, no differences|^all passed|^[0-9]+ (failed|checks failed)' "$log" | tail -1)
  [ -n "$l" ] || l="$(grep -cE '^(ok|PASS)\b' "$log") ok, $(grep -cE '^FAIL\b' "$log") failed"
  echo "${l:0:70}"
}

# run NAME: runs one suite, writes $work/result/NAME (status, seconds, counts).
run() {
  local name=$1 log="$logs/$1.log" t0; t0=$(date +%s%N); local st tmp="$work/tmp/$1"
  suite "$name"
  mkdir -p "$tmp" "$work/result"
  touch "$tmp/.start"
  # Node suites get their own TMPDIR (some write fixed names there); Go's test cache would
  # miss on a new TMPDIR every run, so Go suites keep the caller's.
  (cd "$dir" || exit 2
   if [[ " $needs " == *" node "* ]]; then export TMPDIR="$tmp"; fi
   "${cmd[@]}" ${extra[@]+"${extra[@]}"}) >"$log" 2>&1 </dev/null
  st=$?
  local secs c; secs=$(since_ms "$t0"); c=$(counts "$log" "$name")
  if [ $st -eq 0 ]; then
    [ $keep -eq 1 ] || rm -f "$log"
    printf '%-4s %-24s %6ss  %s\n' ok "$name" "$secs" "$c"
  else
    # Diff files the suite left: next to fidelity programs, or in its temporary directory.
    local out="$logs/$name.files"
    while IFS= read -r f; do
      mkdir -p "$out/$(dirname "${f#"$repo"/}")"; cp "$f" "$out/${f#"$repo"/}"
    done < <(find "$repo/testdata" -newer "$tmp/.start" \( -name '*.diff.*' -o -name '*.ref.png' -o -name '*.ours.png' \) 2>/dev/null)
    while IFS= read -r f; do
      mkdir -p "$out/tmp"; cp "$f" "$out/tmp/$(basename "$(dirname "$f")")-$(basename "$f")"
    done < <(find "$tmp" -mindepth 2 -maxdepth 2 -name 'diff.txt' 2>/dev/null)
    printf '%-4s %-24s %6ss  %s  (log: %s)\n' FAIL "$name" "$secs" "$c" "$log"
  fi
  printf '%s\t%s\t%s\n' "$st" "$secs" "$c" >"$work/result/$name"
}

# since_ms T0: seconds since T0 (from date +%s%N), with one decimal.
since_ms() { local ms=$((($(date +%s%N) - $1) / 1000000)); echo "$((ms / 1000)).$((ms % 1000 / 100))"; }

echo "binary: ${bin:-none}; logs: $logs"
t0=$(date +%s%N)
# Parallel suites first (up to --jobs at once), then the serial ones one at a time.
par=(); ser=()
# The longest parallel suites start first (charts-diff takes about 15 minutes).
long=" charts-diff edit-fuzz interact-layout interact-standalone "
for s in "${suites[@]}"; do
  suite "$s"
  if [ $serial -eq 1 ] || [ "$jobs" -eq 1 ]; then ser+=("$s")
  elif [[ $long == *" $s "* ]]; then par=("$s" ${par[@]+"${par[@]}"})
  else par+=("$s"); fi
done
for s in ${par[@]+"${par[@]}"}; do
  while [ "$(jobs -rp | wc -l)" -ge "$jobs" ]; do wait -n; done
  run "$s" &
done
wait
for s in ${ser[@]+"${ser[@]}"}; do run "$s"; done
total=$(since_ms "$t0")

echo
printf '%-24s %-6s %7s  %s\n' suite result time counts
failed=0
for s in "${suites[@]}"; do
  IFS=$'\t' read -r st secs c <"$work/result/$s"
  r=ok; [ "$st" -eq 0 ] || { r=FAIL; failed=$((failed + 1)); }
  printf '%-24s %-6s %6ss  %s\n' "$s" "$r" "$secs" "$c"
done
printf '%-24s %-6s %6ss  %s\n' "${tier:-total}${grp:+ $grp}" "$([ $failed -eq 0 ] && echo ok || echo FAIL)" "$total" \
  "$((${#suites[@]} - failed))/${#suites[@]} suites passed"
if [ $failed -gt 0 ]; then
  echo "logs of the failed suites: $logs"; exit 1
fi
[ $keep -eq 1 ] || rmdir "$logs" 2>/dev/null
exit 0
