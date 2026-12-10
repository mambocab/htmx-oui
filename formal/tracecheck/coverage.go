package main

import (
	"fmt"
	"sort"
	"strings"
)

// Step coverage: which kinds of logged step the accepted traces of each model contain. A kind
// is a log step name (the "e" field); fs.setpage is split by its actor, as each actor is a
// different action of FileSync. A run that checks nothing of a kind says nothing about it, so
// trace-check.sh fails when a kind is missing from the full run (-require) or a model has
// fewer accepted steps than a floor (-min-steps).

// stepKind is a kind of step a model's traces take.
type stepKind struct {
	name    string
	ends    bool // the model stops at it, or it is a check rather than a step: logging it is enough
	browser bool // logged by oui.js (b.*): only the browser suites produce it
}

// modelSteps lists, per model, the kinds of step its traces are made of. Every step the code
// logs is in one of these lists or in notModelled (TestStepsCoverCode checks the sources).
var modelSteps = map[string][]stepKind{
	"FileSync": {
		{name: "fs.patch.read"}, {name: "fs.patch.write"}, {name: "fs.patch.answer"},
		{name: "fs.patch.fail", ends: true}, {name: "fs.patch.missing", ends: true},
		{name: "fs.stream.lock"}, {name: "fs.stream.write"}, {name: "fs.stream.answer"}, {name: "fs.stream.restored"},
		{name: "fs.apply"}, {name: "fs.remove", ends: true},
		{name: "fs.cu.start"}, {name: "fs.cu.try"}, {name: "fs.cu.check"}, {name: "fs.cu.reread"}, {name: "fs.cu.done"},
		{name: "fs.cu.fail", ends: true},
		{name: "fs.setpage(cu)"}, {name: "fs.setpage(patch)"}, {name: "fs.setpage(stream)"}, {name: "fs.setpage(run)"},
		{name: "fs.setpage(restore)"}, {name: "fs.views"},
	},
	"SessionSync": {
		{name: "b.queue", browser: true}, {name: "b.send", browser: true},
		{name: "b.fail", browser: true}, {name: "b.swap", browser: true}, {name: "b.push", browser: true},
		{name: "ss.handle"}, {name: "ss.source"}, {name: "ss.sync"}, {name: "ss.loop"},
		{name: "ss.sse.sub"}, {name: "ss.sse.open"}, {name: "ss.sse.send"}, {name: "ss.sse.gone", ends: true},
	},
	"WaitCursor": {
		{name: "wc.load"}, {name: "wc.append"}, {name: "wc.next"}, {name: "wc.sent"}, {name: "wc.ack"},
		{name: "wc.timeout"}, {name: "wc.gone"},
	},
	"Views": {
		{name: "views.evict"}, {name: "views.drop", ends: true}, {name: "ss.new"}, {name: "ss.sse.sub"}, {name: "ss.sse.gone", ends: true},
		{name: "ss.sse.open"}, {name: "ss.sse.send"}, {name: "ss.sse.close"}, {name: "ss.source"}, {name: "ss.sync"},
		{name: "fs.setpage(cu)"}, {name: "fs.setpage(patch)"}, {name: "fs.setpage(run)"},
	},
}

// notModelled are steps the code logs that no model's trace is made of: context the converters
// read (the browser's page load, a view's first render, a request received, a view closed, a
// page asked for that does not exist), and setPage callers the models have no actor for (a
// test, the startup scan).
var notModelled = []string{"b.load", "ss.init", "ss.recv", "views.close", "views.nopage", "fs.setpage(direct)", "fs.setpage(scan)"}

// kindOf is the kind of step a log line is.
func kindOf(l line) string {
	e := l.s("e")
	if e == "fs.setpage" {
		return e + "(" + l.s("actor") + ")"
	}
	return e
}

// coverage counts, per model, the steps of each kind in its accepted traces, and every kind
// the logs hold.
type coverage struct {
	checked map[string]map[string]int // model -> kind -> steps in accepted traces
	logged  map[string]int            // kind -> log lines
}

func newCoverage(lines []line) *coverage {
	c := &coverage{checked: map[string]map[string]int{}, logged: map[string]int{}}
	for _, l := range lines {
		c.logged[kindOf(l)]++
	}
	return c
}

func (c *coverage) add(t *trace, lines []line) {
	m := c.checked[t.model]
	if m == nil {
		m = map[string]int{}
		c.checked[t.model] = m
	}
	for _, i := range t.src {
		m[kindOf(lines[i])]++
	}
}

// report prints one line per model and returns the problems -require and -min-steps find.
// allow names kinds a run may miss; browser false leaves out the b.* kinds.
func (c *coverage) report(models []string, steps map[string]int, require bool, minSteps int, browser bool, allow map[string]bool) []string {
	var problems []string
	for _, m := range models {
		var seen, missing, loggedOnly []string
		total := 0
		for _, k := range modelSteps[m] {
			if k.browser && !browser {
				continue
			}
			total++
			switch {
			case c.checked[m][k.name] > 0:
				seen = append(seen, k.name)
			case k.ends && c.logged[k.name] > 0:
				seen = append(seen, k.name)
				loggedOnly = append(loggedOnly, k.name)
			default:
				missing = append(missing, k.name)
			}
		}
		msg := fmt.Sprintf("%s step coverage: %d of %d kinds", m, len(seen), total)
		if len(loggedOnly) > 0 {
			msg += " (logged, trace ends there: " + strings.Join(loggedOnly, ", ") + ")"
		}
		if len(missing) > 0 {
			var parts []string
			for _, k := range missing {
				s := k
				if n := c.logged[k]; n > 0 {
					s += fmt.Sprintf(" (logged %d times, in no accepted trace)", n)
				}
				parts = append(parts, s)
			}
			msg += "; not checked: " + strings.Join(parts, ", ")
		}
		fmt.Println(msg)
		if require {
			var bad []string
			for _, k := range missing {
				if !allow[k] {
					bad = append(bad, k)
				}
			}
			if len(bad) > 0 {
				problems = append(problems, fmt.Sprintf("%s: no accepted trace has a step of kind %s (the suites no longer reach it, or its traces are not checked)", m, strings.Join(bad, ", ")))
			}
		}
		if minSteps > 0 && steps[m] < minSteps {
			problems = append(problems, fmt.Sprintf("%s: %d steps accepted, fewer than -min-steps %d", m, steps[m], minSteps))
		}
	}
	// A kind the -allow list names that the run did check: the list is out of date.
	if require {
		var stale []string
		for k := range allow {
			for _, m := range models {
				if c.checked[m][k] > 0 {
					stale = append(stale, k)
					break
				}
			}
		}
		sort.Strings(stale)
		if len(stale) > 0 {
			fmt.Println("now checked, can leave -allow-unchecked: " + strings.Join(stale, ", "))
		}
	}
	return problems
}
