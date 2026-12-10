// Command tracecheck checks trace logs against the TLA+ models (docs/adr/0009-formal-methods.md,
// formal/trace-check.sh). It reads logs written with HTMX_OUI_TRACE=FILE (internal/server/
// trace.go, and assets/js/oui.js for the browser's steps), splits them into one trace per
// model instance (a page of a daemon run for FileSync and Views, a page view for SessionSync,
// a page of a state directory across daemon runs for WaitCursor), writes each as a TLA+ module
// next to the model and its trace spec (formal/trace/*Trace.tla), and runs TLC on it: a trace is
// accepted when TLC finds a behaviour of the model that takes every logged step.
//
// Usage:
//
//	go run ./formal/tracecheck [-out DIR] [-j N] [-states N] [-timeout D] [-only MODEL]
//	    [-require [-allow-unchecked KIND,...]] [-no-browser] [-min-steps N] LOG...
//
// It prints one line per trace that is not accepted (with the step the search could not take
// and where to find the trace), then a summary per model and its step coverage: which kinds
// of step (coverage.go) its accepted traces contain. Exit status 1 when a trace is rejected
// or TLC failed on one, when -require finds a kind no accepted trace has, or when a model has
// fewer accepted steps than -min-steps.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A line of the log.
type line map[string]any

func (l line) s(k string) string {
	v, _ := l[k].(string)
	return v
}

func (l line) b(k string) bool {
	v, _ := l[k].(bool)
	return v
}

func (l line) n(k string) int {
	switch v := l[k].(type) {
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return 0
}

func (l line) strs(k string) []string {
	a, _ := l[k].([]any)
	var out []string
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// trace is one model instance's trace: TLA+ records, the constants of its cfg, and why it
// stops early, if it does.
type trace struct {
	model string
	name  string // what it is: run, page, view
	steps []string
	data  []string // extra TraceData definitions
	cfg   []string // CONSTANT lines
	note  string   // why the trace ends before the log does, or why it is not checked
	skip  bool     // not checked (note says why)
	src   []int    // per step: the log line (1-based)
}

// rec formats a TLA+ record from field/value pairs; values are strings, bools or ints.
func rec(kv ...any) string {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(kv[i].(string) + " |-> " + tla(kv[i+1]))
	}
	b.WriteString("]")
	return b.String()
}

func tla(v any) string {
	switch x := v.(type) {
	case string:
		return strconv.Quote(x)
	case bool:
		if x {
			return "TRUE"
		}
		return "FALSE"
	case int:
		return strconv.Itoa(x)
	case []string:
		q := make([]string, len(x))
		for i, s := range x {
			q[i] = strconv.Quote(s)
		}
		return "{" + strings.Join(q, ", ") + "}"
	case map[string]string:
		if len(x) == 0 {
			return "<<>>" // an empty function (TLC compares it with an empty record's domain)
		}
		ks := sortedKeys(x)
		var parts []string
		for _, k := range ks {
			parts = append(parts, strconv.Quote(k)+" :> "+strconv.Quote(x[k]))
		}
		return "(" + strings.Join(parts, " @@ ") + ")"
	}
	panic(fmt.Sprintf("tla: %T", v))
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func setOf(m map[string]bool) []string { return sortedKeys(m) }

func main() {
	out := flag.String("out", "", "directory for the generated traces (default formal/.cache/traces)")
	jobs := flag.Int("j", runtime.NumCPU(), "TLC runs at once")
	states := flag.Int("states", 20_000_000, "distinct states one TLC run may explore looking for the logged steps: an error past it (a bound on work, the same on a fast or slow machine)")
	timeout := flag.Duration("timeout", time.Hour, "time limit of one TLC run (a guard against a hang; -states bounds the work)")
	only := flag.String("only", "", "check only this model (FileSync, SessionSync, WaitCursor, Views)")
	keep := flag.Bool("v", false, "print every trace's result")
	maxSteps := flag.Int("max", 200, "check at most the first N steps of a trace (0: all)")
	require := flag.Bool("require", false, "fail when a model's accepted traces have no step of a kind it takes (see -allow-unchecked)")
	allowList := flag.String("allow-unchecked", "", "comma-separated step kinds -require lets the run miss")
	noBrowser := flag.Bool("no-browser", false, "the logs have no browser steps: leave the b.* kinds out of the coverage")
	minSteps := flag.Int("min-steps", 0, "fail when a model has fewer accepted steps than this")
	flag.Parse()
	allow := map[string]bool{}
	for _, k := range strings.Split(*allowList, ",") {
		if k = strings.TrimSpace(k); k != "" {
			allow[k] = true
		}
	}
	formal := findFormal()
	if *out == "" {
		*out = filepath.Join(formal, ".cache", "traces")
	}
	jar := filepath.Join(formal, ".cache", "tla2tools-1.7.4.jar")
	if _, err := os.Stat(jar); err != nil {
		fmt.Fprintln(os.Stderr, "no", jar, "(formal/check.sh downloads it)")
		os.Exit(2)
	}
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: tracecheck [-out DIR] [-j N] [-only MODEL] LOG...")
		os.Exit(2)
	}
	var lines []line
	var where []string
	for _, p := range flag.Args() {
		f, err := os.Open(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		n := 0
		for sc.Scan() {
			n++
			var l line
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue
			}
			lines = append(lines, l)
			where = append(where, fmt.Sprintf("%s:%d", p, n))
		}
		f.Close()
	}
	var traces []*trace
	for _, m := range []struct {
		name string
		f    func([]line) []*trace
	}{{"FileSync", fileSync}, {"SessionSync", sessionSync}, {"WaitCursor", waitCursor}, {"Views", views}} {
		if *only == "" || *only == m.name {
			traces = append(traces, m.f(lines)...)
		}
	}
	for _, t := range traces {
		if *maxSteps > 0 && len(t.steps) > *maxSteps {
			t.steps, t.src = t.steps[:*maxSteps], t.src[:*maxSteps]
			if t.note == "" {
				t.note = fmt.Sprintf("the first %d steps (-max)", *maxSteps)
			}
		}
	}
	os.RemoveAll(*out)
	type result struct {
		t       *trace
		verdict string // accepted, rejected, error, skipped, empty
		detail  string
	}
	results := make([]result, len(traces))
	var wg sync.WaitGroup
	sem := make(chan struct{}, *jobs)
	for i, t := range traces {
		if t.skip || len(t.steps) == 0 {
			v := "skipped"
			if !t.skip {
				v = "empty"
			}
			results[i] = result{t, v, t.note}
			continue
		}
		wg.Add(1)
		go func(i int, t *trace) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			dir := filepath.Join(*out, t.model, fmt.Sprintf("%03d", i))
			v, d := check(formal, jar, dir, t, *states, *timeout)
			if v == "rejected" || v == "error" {
				d += "; trace in " + dir
				if k := matchedOf(d); k >= 0 && k < len(t.src) {
					d += "; first step not taken: log line " + where[t.src[k]]
					// The steps up to it, so a log (CI's) shows the failure without the files.
					d += "\n  steps before it and the step not taken:"
					for j := max(0, k-8); j <= k; j++ {
						d += fmt.Sprintf("\n  %4d %s", j+1, t.steps[j])
					}
				}
			}
			results[i] = result{t, v, d}
		}(i, t)
	}
	wg.Wait()
	sum := map[string]map[string]int{}
	steps := map[string]int{}
	cov := newCoverage(lines)
	bad := 0
	for _, r := range results {
		if sum[r.t.model] == nil {
			sum[r.t.model] = map[string]int{}
		}
		sum[r.t.model][r.verdict]++
		if r.verdict == "accepted" {
			steps[r.t.model] += len(r.t.steps)
			cov.add(r.t, lines)
		}
		show := *keep || r.verdict == "rejected" || r.verdict == "error"
		if show {
			msg := fmt.Sprintf("%-8s %s %s (%d steps)", r.verdict, r.t.model, r.t.name, len(r.t.steps))
			if r.detail != "" {
				msg += ": " + r.detail
			}
			if r.t.note != "" && r.verdict != "skipped" {
				msg += " [trace ends early: " + r.t.note + "]"
			}
			fmt.Println(msg)
		}
		if r.verdict == "rejected" || r.verdict == "error" {
			bad++
		}
	}
	var models []string
	for _, m := range []string{"FileSync", "SessionSync", "WaitCursor", "Views"} {
		if *only != "" && *only != m {
			continue
		}
		models = append(models, m)
		c := sum[m]
		fmt.Printf("%s: %d accepted (%d steps), %d rejected, %d TLC errors, %d not checked\n", m,
			c["accepted"], steps[m], c["rejected"], c["error"], c["skipped"]+c["empty"])
	}
	problems := cov.report(models, steps, *require, *minSteps, !*noBrowser, allow)
	for _, p := range problems {
		fmt.Println("coverage: " + p)
	}
	if bad > 0 || len(problems) > 0 {
		os.Exit(1)
	}
}

var matchedRe = regexp.MustCompile(`matched (\d+) of`)

func matchedOf(d string) int {
	m := matchedRe.FindStringSubmatch(d)
	if m == nil {
		return -1
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// findFormal returns the formal/ directory: next to this command's sources, from the
// working directory up.
func findFormal() string {
	d, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(d, "formal", "FileSync.tla")); err == nil {
			return filepath.Join(d, "formal")
		}
		if _, err := os.Stat(filepath.Join(d, "FileSync.tla")); err == nil {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			fmt.Fprintln(os.Stderr, "run tracecheck in the repository")
			os.Exit(2)
		}
		d = up
	}
}

var printRe = regexp.MustCompile(`<<"matched", (\d+)>>`)

// check writes the trace's modules into dir and runs TLC on it.
func check(formal, jar, dir string, t *trace, states int, timeout time.Duration) (verdict, detail string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "error", err.Error()
	}
	for _, f := range []string{t.model + ".tla", filepath.Join("trace", t.model+"Trace.tla")} {
		b, err := os.ReadFile(filepath.Join(formal, f))
		if err != nil {
			return "error", err.Error()
		}
		os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o644)
	}
	var data bytes.Buffer
	data.WriteString("---- MODULE TraceData ----\nEXTENDS Integers, Sequences, TLC\n")
	data.WriteString("\\* " + t.model + " " + t.name + "\n")
	data.WriteString("Trace == <<\n")
	for i, s := range t.steps {
		if i > 0 {
			data.WriteString(",\n")
		}
		data.WriteString("  " + s)
	}
	data.WriteString("\n>>\n")
	// The state budget (-states): states past it are not explored, and the first one prints
	// "budget" once (register 2), so a search cut short is told from a trace that is not a
	// behaviour.
	fmt.Fprintf(&data, "WithinBudget == TLCGet(\"distinct\") < %d \\/ (TLCGet(2) = 0 /\\ TLCSet(2, 1) /\\ PrintT(<<\"budget\">>) /\\ FALSE)\nASSUME TLCSet(2, 0)\n", states)
	for _, d := range t.data {
		data.WriteString(d + "\n")
	}
	data.WriteString("====\n")
	os.WriteFile(filepath.Join(dir, "TraceData.tla"), data.Bytes(), 0o644)
	cfg := "INIT TraceInit\nNEXT TraceNext\nINVARIANT TraceMatched\nCONSTRAINT WithinBudget\nVIEW TraceView\nCONSTANTS\n"
	for _, c := range t.cfg {
		cfg += "    " + c + "\n"
	}
	os.WriteFile(filepath.Join(dir, "Trace.cfg"), []byte(cfg), 0o644)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "java", "-XX:+UseParallelGC", "-Xss64m", "-Djava.io.tmpdir="+dir, "-cp", jar, "tlc2.TLC", "-workers", "1",
		"-deadlock", "-nowarning", "-metadir", filepath.Join(dir, "states"), "-config", "Trace.cfg", t.model+"Trace.tla")
	cmd.Dir = dir
	outb, _ := cmd.CombinedOutput()
	os.WriteFile(filepath.Join(dir, "tlc.out"), outb, 0o644)
	os.RemoveAll(filepath.Join(dir, "states"))
	out := string(outb)
	matched := 0
	for _, m := range printRe.FindAllStringSubmatch(out, -1) {
		if n, _ := strconv.Atoi(m[1]); n > matched {
			matched = n
		}
	}
	switch {
	case strings.Contains(out, "Invariant TraceMatched is violated"):
		return "accepted", ""
	case ctx.Err() != nil:
		return "error", fmt.Sprintf("TLC did not finish within %v (matched %d of %d steps)", timeout, matched, len(t.steps))
	case strings.Contains(out, `<<"budget">>`):
		return "error", fmt.Sprintf("TLC explored %d distinct states (-states) without taking every logged step (matched %d of %d steps)", states, matched, len(t.steps))
	case strings.Contains(out, "Model checking completed. No error has been found."):
		return "rejected", fmt.Sprintf("matched %d of %d steps", matched, len(t.steps))
	}
	tail := out
	if i := strings.Index(tail, "Error:"); i >= 0 {
		tail = tail[i:]
	}
	if len(tail) > 600 {
		tail = tail[:600]
	}
	return "error", "TLC: " + strings.ReplaceAll(strings.TrimSpace(tail), "\n", " | ")
}
