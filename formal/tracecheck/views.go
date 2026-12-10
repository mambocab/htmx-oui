package main

import "fmt"

// views makes a Views trace per page of each daemon run, from the views.*, ss.* and
// fs.setpage steps (formal/trace/ViewsTrace.tla). A tab is a page load; a view created
// without one (a test calling newSession) is a tab of its own. A trace ends where the model
// stops: a view dropped for another reason than eviction (idle, the library changed, the
// page was removed), a second SSE stream on one view, an eviction the model's cap rule
// would not make.
func views(lines []line) []*trace {
	type state struct {
		t       *trace
		done    bool
		views   map[string]bool
		tabs    map[string]bool
		tabOf   map[string]string // view -> tab
		evicted map[string]bool   // loads whose eviction is logged
		writes  int
		closes  int
		subs    map[string]int // view -> SSE streams open
	}
	pages := map[string]*state{}
	var order []string
	pageOf := map[string]string{} // run/view -> page
	// The next step of each view, to tell syncLocked's apply on opening the stream from one by
	// another request.
	nextOfView := map[int]string{}
	last := map[string]int{}
	for i, l := range lines {
		if v := l.s("view"); v != "" && (len(l.s("e")) > 3 && l.s("e")[:3] == "ss." || l.s("e") == "views.drop") {
			k := l.s("run") + "/" + v
			if j, ok := last[k]; ok {
				nextOfView[j] = l.s("e")
			}
			last[k] = i
		}
	}
	for i, l := range lines {
		e := l.s("e")
		page := l.s("page")
		if e == "ss.new" {
			pageOf[l.s("run")+"/"+l.s("view")] = page
		}
		if page == "" && l.s("view") != "" {
			page = pageOf[l.s("run")+"/"+l.s("view")]
		}
		switch e {
		case "views.evict", "ss.new", "ss.sse.sub", "ss.sse.gone", "ss.sse.open", "ss.sse.send",
			"ss.sse.close", "fs.setpage", "ss.source", "ss.sync", "views.drop":
		default:
			continue
		}
		if page == "" {
			continue
		}
		key := l.s("run") + "/" + page
		st := pages[key]
		if st == nil {
			st = &state{t: &trace{model: "Views", name: "run " + l.s("run") + " page " + page},
				views: map[string]bool{}, tabs: map[string]bool{}, tabOf: map[string]string{},
				evicted: map[string]bool{}, subs: map[string]int{}}
			pages[key] = st
			order = append(order, key)
		}
		if st.done {
			continue
		}
		v := l.s("view")
		if v != "" && e != "ss.new" && !st.views[v] {
			continue // a view of another mode, or created before the log
		}
		end := func(why string) { st.done, st.t.note = true, why }
		add := func(kv ...any) {
			r := map[string]any{"t": "", "v": "", "tried": []string{}, "dropped": []string{}, "views": []string{},
				"applied": false}
			for j := 0; j+1 < len(kv); j += 2 {
				r[kv[j].(string)] = kv[j+1]
			}
			args := []any{"e", r["e"]}
			for _, k := range sortedKeys(r) {
				if k != "e" {
					args = append(args, k, r[k])
				}
			}
			st.t.steps = append(st.t.steps, rec(args...))
			st.t.src = append(st.t.src, i)
		}
		switch e {
		case "views.evict":
			t := fmt.Sprintf("load%d", l.n("load"))
			st.evicted[t] = true
			st.tabs[t] = true
			add("e", "evict", "t", t, "tried", nonNil(l.strs("tried")))
			add("e", "drop", "t", t, "dropped", nonNil(l.strs("dropped")))
		case "ss.new":
			t := fmt.Sprintf("load%d", l.n("load"))
			if l.n("load") == 0 || !st.evicted[t] {
				t = "view " + v
				add("e", "evict", "t", t)
				add("e", "drop", "t", t)
			}
			delete(st.evicted, t)
			st.tabs[t] = true
			st.views[v] = true
			st.tabOf[v] = t
			add("e", "create", "t", t, "v", v)
		case "ss.sse.sub":
			st.subs[v]++
			if st.subs[v] > 1 {
				end("a second SSE stream on one view (the model has one per tab)")
				continue
			}
			add("e", "sub", "v", v)
		case "ss.sse.gone":
			add("e", "gone", "v", v)
		case "ss.sse.open":
			add("e", "open", "v", v, "applied", false)
		case "ss.sync":
			if !l.b("applied") {
				continue
			}
			if nextOfView[i] == "ss.sse.open" {
				// Applied on opening the stream: the open step says so.
				st.t.steps = append(st.t.steps, "")
				st.t.src = append(st.t.src, i)
				continue
			}
			add("e", "apply", "v", v)
		case "ss.sse.send":
			add("e", "send", "v", v)
		case "ss.sse.close":
			st.subs[v]--
			st.closes++
			add("e", "close", "v", v)
		case "fs.setpage":
			if !l.b("changed") || l.b("created") {
				continue
			}
			if l.b("libChanged") {
				end("the library changed")
				continue
			}
			var vs []string
			for _, x := range l.strs("views") {
				if st.views[x] {
					vs = append(vs, x)
				}
			}
			st.writes++
			add("e", "write", "views", nonNil(vs))
		case "ss.source":
			add("e", "source", "v", v, "applied", l.b("applied"))
		case "views.drop":
			if l.s("why") != "evict" {
				end("a view was dropped (" + l.s("why") + ")")
			}
		}
	}
	var out []*trace
	for _, key := range order {
		st := pages[key]
		t := st.t
		// An apply merged into the open step that follows it: mark that open as applied.
		var steps []string
		var src []int
		pendingApply := map[string]bool{}
		for j, s := range t.steps {
			if s == "" {
				pendingApply[lines[t.src[j]].s("view")] = true
				continue
			}
			if v := fieldOf(s, "v"); fieldOf(s, "e") == "open" && pendingApply[v] {
				s = rec("e", "open", "applied", true, "dropped", []string{}, "t", "", "tried", []string{}, "v", v,
					"views", []string{})
				delete(pendingApply, v)
			}
			steps = append(steps, s)
			src = append(src, t.src[j])
		}
		t.steps, t.src = steps, src
		if len(st.views) == 0 {
			continue
		}
		// The model lets a tab evict only while a view id is unused (EvictCheck: used #
		// ViewIds). A load's view can be created past the end of its trace (the trace ends at
		// a library change, or -max cuts it), so each load gets a spare id: its eviction can
		// be taken; create steps name the logged ids, so no step takes a spare.
		ids := map[string]bool{}
		for v := range st.views {
			ids[v] = true
		}
		for tab := range st.tabs {
			ids["spare "+tab] = true
		}
		t.cfg = append(t.cfg,
			"Tabs = "+tla(setOf(st.tabs)),
			"ViewIds = "+tla(setOf(ids)),
			"Cap = 16",
			fmt.Sprintf("MaxProg = %d", st.writes+1),
			fmt.Sprintf("MaxDisconnects = %d", st.closes),
			`Mutation = "none"`,
			"MoreSteps = TRUE",
			"Victims <- TraceVictims",
		)
		out = append(out, t)
	}
	return out
}

func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}
