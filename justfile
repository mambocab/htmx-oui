# htmx-oui checks. `just` lists the recipes. Each tier ends with a table; logs of failed suites
# go to the folder it names. scripts/check.sh holds the suites, their ports, the tiers and the
# path rules that pick suites for what changed.
#
#   just fast            gofmt, go vet and node --check on the changed files (under 1 s)
#   just pre-commit      + go test -short ./... and the quick Node checks the changes pick
#                        (seconds)
#   just pre-push        + go test ./... and the browser checks the changes pick, against the
#                        upstream branch (under a minute)
#   just ci              every suite on everything (~65 min; what CI runs, split into groups:
#                        `just ci --group fidelity`, `just list` names them)
#   just nightly         ci + fidelity in other browser settings and the soak (CI, nightly)
#
# fast and pre-commit check the working tree, index and untracked files against HEAD; pre-push
# also the commits not yet on the upstream branch. Go's test cache reruns only the packages a
# change reaches. Tier options: --since REF (changes since REF), --all (ignore the changes),
# --dry-run (show what would run). No changes: nothing runs.
#
# A suite alone, on everything: `just fidelity`, `just interact-forms --only tabs` (extra
# arguments go to the suite's command, so `--port N` moves its daemon). Set OUI_BIN to test a
# built binary instead of building one; JOBS to run suites side by side.

set positional-arguments

export OUI_BIN := env("OUI_BIN", "")
jobs := env("JOBS", "4")
check := "scripts/check.sh --jobs " + jobs

default:
    @just --list --unsorted

# Tiers

# gofmt, go vet and node --check on the changed files
fast *args:
    @{{check}} --tier fast "$@"

# fast + go test -short and the quick Node checks the changes pick
pre-commit *args:
    @{{check}} --tier pre-commit "$@"

# fast + go test and the browser checks the changes pick, against the upstream branch
pre-push *args:
    @{{check}} --tier pre-push "$@"

# every suite on everything (what CI runs on push, one --group per job)
ci *args:
    @{{check}} --tier ci "$@"

# ci + fidelity with RTL, device pixel ratio 2, 150% zoom, print and a phone, and the soak
nightly *args:
    @{{check}} --tier nightly "$@"

# list the suites each tier runs or can pick
list:
    @scripts/check.sh --list

# build the upstream reference page into reference/dist from reference/node_modules (after
# `npm ci` in reference/); the browser suites compare against it
[working-directory: 'reference']
ref-bundle:
    npx esbuild src/entry.jsx --bundle --format=iife --minify --outfile=dist/ref-bundle.js \
      --define:process.env.NODE_ENV='"production"'
    cp src/page.html dist/index.html
    cp node_modules/@openuidev/react-ui/dist/styles/index.css dist/openui.css

# install git hooks: pre-commit runs `just pre-commit`, pre-push runs `just pre-push`
install-hooks:
    git config core.hooksPath .githooks
    @echo "hooks installed from .githooks; skip once with --no-verify, remove with: git config --unset core.hooksPath"

# Suites. Each takes extra arguments for its command after `--`.

gofmt *args:
    @{{check}} gofmt -- "$@"
go-vet *args:
    @{{check}} go-vet -- "$@"
node-check *args:
    @{{check}} node-check -- "$@"
# go test -short ./...: the slow tests cut to a few rounds or programs
go-test-short *args:
    @{{check}} go-test-short -- "$@"
go-test *args:
    @{{check}} go-test -- "$@"
go-test-race *args:
    @{{check}} go-test-race -- "$@"
# property, fault and agent-loop tests with more programs and rounds
go-test-long *args:
    @{{check}} go-test-long -- "$@"
# the Go fuzz targets (Parse, the stream parser, render), a short run each
go-fuzz *args:
    @{{check}} go-fuzz -- "$@"
# a few fidelity directories
fidelity-smoke *args:
    @{{check}} fidelity-smoke -- "$@"
# every fidelity program against upstream, 800 px, light
fidelity *args:
    @{{check}} fidelity -- "$@"
fidelity-400 *args:
    @{{check}} fidelity-400 -- "$@"
fidelity-dark *args:
    @{{check}} fidelity-dark -- "$@"
# every fidelity program against the daemon's live pages instead of standalone files
fidelity-live *args:
    @{{check}} fidelity-live -- "$@"
# fidelity in other browser settings (nightly)
fidelity-rtl *args:
    @{{check}} fidelity-rtl -- "$@"
fidelity-dpr2 *args:
    @{{check}} fidelity-dpr2 -- "$@"
fidelity-zoom *args:
    @{{check}} fidelity-zoom -- "$@"
fidelity-print *args:
    @{{check}} fidelity-print -- "$@"
fidelity-mobile *args:
    @{{check}} fidelity-mobile -- "$@"
# fidelity against binaries with pages changed on purpose: each change must be caught
fidelity-mutants *args:
    @{{check}} fidelity-mutants -- "$@"
# every component, prop and enum value of upstream's libraries is used by a fidelity program
coverage-gate *args:
    @{{check}} coverage-gate -- "$@"
# the generated upstream assets match what the pinned packages generate
assets-regen *args:
    @{{check}} assets-regen -- "$@"
# interact/query.mjs on its own port
interact-smoke *args:
    @{{check}} interact-smoke -- "$@"
interact-layout *args:
    @{{check}} interact-layout -- "$@"
interact-content *args:
    @{{check}} interact-content -- "$@"
interact-forms *args:
    @{{check}} interact-forms -- "$@"
interact-tables *args:
    @{{check}} interact-tables -- "$@"
interact-client *args:
    @{{check}} interact-client -- "$@"
interact-edit *args:
    @{{check}} interact-edit -- "$@"
interact-panes *args:
    @{{check}} interact-panes -- "$@"
interact-query *args:
    @{{check}} interact-query -- "$@"
interact-standalone *args:
    @{{check}} interact-standalone -- "$@"
interact-mode *args:
    @{{check}} interact-mode -- "$@"
# double clicks, caret moves, undo, paste, IME, scroll and selection across edits, resizing
interact-typing *args:
    @{{check}} interact-typing -- "$@"
# forms and tables with every POST from the page held back 150 ms, keys typed at full speed
interact-forms-latency *args:
    @{{check}} interact-forms-latency -- "$@"
interact-tables-latency *args:
    @{{check}} interact-tables-latency -- "$@"
# every string prop of every component set to strings that try to escape their context
hostile-strings *args:
    @{{check}} hostile-strings -- "$@"
# every fidelity program streamed in, compared with upstream at seeded cut points
stream-cuts *args:
    @{{check}} stream-cuts -- "$@"
# seeded literal mutations of the fidelity programs compared with upstream (--seed, --count)
render-fuzz *args:
    @{{check}} render-fuzz -- "$@"
# the CSP blocks injected scripts on a live page; hostile program strings run nothing
security-browser *args:
    @{{check}} security-browser -- "$@"
# a daemon and a live page under steady use for 3 minutes, with limits on what may grow
soak *args:
    @{{check}} soak -- "$@"
edit-fuzz *args:
    @{{check}} edit-fuzz -- "$@"
widgets-check *args:
    @{{check}} widgets-check -- "$@"
page-lifecycle *args:
    @{{check}} page-lifecycle -- "$@"
agent-loop *args:
    @{{check}} agent-loop -- "$@"
lang-diff *args:
    @{{check}} lang-diff -- "$@"
lang-diff-long *args:
    @{{check}} lang-diff-long -- "$@"
charts-test *args:
    @{{check}} charts-test -- "$@"
charts-fidelity *args:
    @{{check}} charts-fidelity -- "$@"
charts-fidelity-dark *args:
    @{{check}} charts-fidelity-dark -- "$@"
charts-fidelity-themed *args:
    @{{check}} charts-fidelity-themed -- "$@"
charts-diff *args:
    @{{check}} charts-diff -- "$@"
# the code's trace logs checked against the TLA+ models (needs Java; --go-only: no browser)
trace-check *args:
    @{{check}} trace-check -- "$@"
# TLA+ models with TLC (downloads tla2tools.jar; needs Java)
formal *args:
    @{{check}} formal -- "$@"
