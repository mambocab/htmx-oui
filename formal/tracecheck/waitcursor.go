package main

import "fmt"

// waitCursor makes a WaitCursor trace per page of a state directory, across the daemon runs
// that use it (formal/trace/WaitCursorTrace.tla): a new run is a crash and a restart. A
// trace starts with an empty events file; a page whose log was there before the trace is
// not checked.
func waitCursor(lines []line) []*trace {
	type state struct {
		t       *trace
		run     string
		skip    bool
		lc      int // the cursor the last wc.load found, for the step that loaded
		appends int
		crashes int
		sends   int
		// callers: an upper bound on the waits at once
		blocked, woken, held, callers int
		taken                         map[int]bool // events a cursor wait took
		done                          bool
	}
	pages := map[string]*state{}
	var order []string
	for i, l := range lines {
		e := l.s("e")
		if len(e) < 3 || e[:3] != "wc." {
			continue
		}
		dir := l.s("dir")
		if dir == "" {
			dir = "run " + l.s("run")
		}
		key := dir + "/" + l.s("page")
		st := pages[key]
		if st == nil {
			st = &state{t: &trace{model: "WaitCursor", name: "dir " + dir + " page " + l.s("page")}, lc: -1, taken: map[int]bool{}}
			pages[key] = st
			order = append(order, key)
		}
		if st.skip || st.done {
			continue
		}
		if st.run != "" && st.run != l.s("run") {
			st.crashes++
			st.t.steps = append(st.t.steps, rec("e", "crash", "seq", 0, "cursor", 0, "lc", -1),
				rec("e", "restart", "seq", 0, "cursor", 0, "lc", -1))
			st.t.src = append(st.t.src, i, i)
			st.blocked, st.woken = 0, 0
		}
		st.run = l.s("run")
		step := e[3:]
		switch step {
		case "load":
			if len(st.t.steps) == 0 && l.n("seq") > 0 {
				st.skip = true
				st.t.skip = true
				st.t.note = "the events file has events from before the log"
				continue
			}
			st.lc = l.n("cursor")
			continue
		case "gone":
			step = "timeout"
		}
		switch step {
		case "append":
			st.appends++
			st.woken = st.blocked
		case "next":
			if st.woken > 0 {
				st.woken--
				st.blocked--
			}
			if l.n("seq") == 0 {
				st.blocked++
			} else {
				st.held++
				st.taken[l.n("seq")] = true
			}
		case "timeout":
			if st.blocked > 0 {
				st.blocked--
				if st.woken > st.blocked {
					st.woken = st.blocked
				}
			}
		case "sent":
			st.sends++
		case "ack":
			if !st.taken[l.n("seq")] {
				st.done = true
				st.t.note = "an acknowledgement of an event no cursor wait took (a test calling the API)"
				continue
			}
			if st.held > 0 {
				st.held--
			}
		}
		if n := st.blocked + st.held; n > st.callers {
			st.callers = n
		}
		st.t.steps = append(st.t.steps, rec("e", step, "seq", l.n("seq"), "cursor", l.n("cursor"), "lc", st.lc))
		st.t.src = append(st.t.src, i)
		st.lc = -1
	}
	var out []*trace
	for _, key := range order {
		st := pages[key]
		t := st.t
		n := st.callers
		if n < 1 {
			n = 1
		}
		var cs []string
		for i := 1; i <= n; i++ {
			cs = append(cs, fmt.Sprintf("c%d", i))
		}
		t.cfg = append(t.cfg,
			"Callers = "+tla(cs),
			fmt.Sprintf("MaxEvents = %d", st.appends),
			fmt.Sprintf("MaxCrashes = %d", st.crashes),
			fmt.Sprintf("MaxKills = %d", st.sends+st.callers),
			"SaveCanFail = FALSE",
			`Mutation = "none"`,
		)
		out = append(out, t)
	}
	return out
}
