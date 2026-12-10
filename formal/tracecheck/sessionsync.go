package main

import (
	"fmt"
	"sort"
	"strings"
)

// editKinds are the event kinds the server treats as field edits (internal/server/session.go
// editKinds): applied in an older generation while the field is the same.
var editKinds = map[string]bool{
	"input": true, "change": true, "set": true, "local": true, "commit": true, "select": true,
	"cell": true, "focus": true, "blur": true, "open": true, "close": true, "dismiss": true,
}

// sessionSync makes a SessionSync trace per page view a browser loaded, from the view's ss.*
// steps and its browser's b.* steps (formal/trace/SessionSyncTrace.tla). The model's field is
// the field the user edited most in the view; edits of other fields and requests that are not
// clicks are its "other" requests. A trace starts at the view's first render (the page the
// browser loads) and ends when the view is dropped or closed, or at a step the model has no
// counterpart for (noted).
func sessionSync(lines []line) []*trace {
	byView := map[string][]int{}
	var order []string
	for i, l := range lines {
		v := l.s("view")
		e := l.s("e")
		if v == "" || !(strings.HasPrefix(e, "ss.") || strings.HasPrefix(e, "b.")) {
			continue
		}
		v = l.s("run") + "/" + v
		if byView[v] == nil {
			order = append(order, v)
		}
		byView[v] = append(byView[v], i)
	}
	var out []*trace
	for _, v := range order {
		if t := viewTrace(lines, v, byView[v]); t != nil {
			out = append(out, t)
		}
	}
	return out
}

func viewTrace(lines []line, name string, idx []int) *trace {
	loaded := false
	edits := map[string]int{}
	for _, i := range idx {
		l := lines[i]
		switch l.s("e") {
		case "b.load":
			loaded = true
		case "b.queue":
			if l.b("field") && (l.s("kind") == "input" || l.s("kind") == "change") {
				edits[l.s("hid")]++
			}
		}
	}
	if !loaded {
		return nil // no browser loaded it (a test's view)
	}
	tracked, most := "", 0
	for _, h := range sortedKeys(edits) {
		if edits[h] > most {
			tracked, most = h, edits[h]
		}
	}
	t := &trace{model: "SessionSync", name: "view " + name}
	if tracked != "" {
		t.name += " field " + tracked
	}
	// Versions are numbered per view, in the order the view renders (the model's sVer).
	rank := map[int]int{}
	gens := 1
	started := false
	initVer := 0
	kindOf := map[int]string{} // browser request id -> model kind
	classify := func(kind, hid string, field bool) string {
		switch {
		case tracked != "" && hid == tracked && (kind == "input" || kind == "change"):
			return "edit"
		case kind == "mode", kind == "ui", kind == "ajax", field, editKinds[kind]:
			return "other"
		}
		return "click"
	}
	values := map[string]bool{}
	count := map[string]int{}
	shown := func(l line) (string, int) {
		val, pend := "", -1
		if tracked == "" {
			return val, pend
		}
		if m, ok := l["vals"].(map[string]any); ok {
			if s, ok := m[tracked].(string); ok {
				val = s
				values[s] = true
			}
		}
		if m, ok := l["pend"].(map[string]any); ok {
			if n, ok := m[tracked].(float64); ok {
				pend = int(n)
			}
		}
		return val, pend
	}
	add := func(i int, kv ...any) {
		base := map[string]any{"ver": 0, "gen": 0, "kind": "", "vh": "", "val": "", "pend": -1, "took": false,
			"superseded": false, "applied": false, "ty": "", "out": ""}
		for j := 0; j+1 < len(kv); j += 2 {
			base[kv[j].(string)] = kv[j+1]
		}
		var r []any
		r = append(r, "e", base["e"])
		for _, k := range sortedKeys(base) {
			if k != "e" {
				r = append(r, k, base[k])
			}
		}
		t.steps = append(t.steps, rec(r...))
		t.src = append(t.src, i)
	}
	end := func(why string) { t.note = why }
	ver := func(l line) (int, bool) {
		r, ok := rank[l.n("ver")]
		return r, ok
	}
	render := func(l line) int {
		v := l.n("ver")
		if _, ok := rank[v]; !ok {
			rank[v] = len(rank) + 1
		}
		return rank[v]
	}
	curGen := 1
loop:
	for _, i := range idx {
		l := lines[i]
		e := l.s("e")
		if !started {
			if e == "ss.init" {
				started = true
				initVer = l.n("ver")
				render(l)
				if l.n("gen") != 1 {
					end("the first render is not of generation 1")
					break loop
				}
			}
			continue
		}
		switch e {
		case "b.load":
			if l.n("ver") != initVer {
				end("the browser loaded a render other than the view's first")
				break loop
			}
		case "b.queue":
			kind := classify(l.s("kind"), l.s("hid"), l.b("field"))
			kindOf[l.n("q")] = kind
			switch {
			case kind == "edit" && l.b("retry"):
				count["edit"]++
				add(i, "e", "retry", "kind", kind, "ty", l.s("kind"))
			case kind == "edit":
				count["edit"]++
				values[l.s("vh")] = true
				add(i, "e", "edit", "kind", kind, "ty", l.s("kind"), "vh", l.s("vh"), "took", l.b("took"))
			case kind == "click":
				count["click"]++
				g := l.n("gen")
				add(i, "e", "click", "kind", kind, "gen", g)
			default:
				count["other"]++
				add(i, "e", "other", "kind", kind)
			}
		case "b.send":
			k, ok := kindOf[l.n("q")]
			if !ok {
				end("a request the log did not queue")
				break loop
			}
			add(i, "e", "send", "kind", k, "superseded", l.b("superseded"))
		case "b.fail":
			k, ok := kindOf[l.n("q")]
			if !ok {
				end("a request the log did not queue")
				break loop
			}
			count["fail"]++
			add(i, "e", "fail", "kind", k)
		case "b.swap", "b.push":
			r, ok := ver(l)
			if l.n("ver") == 0 || !ok {
				end(fmt.Sprintf("%s of a render the view's log does not have (version %d)", e, l.n("ver")))
				break loop
			}
			val, pend := shown(l)
			add(i, "e", strings.TrimPrefix(e, "b."), "ver", r, "applied", l.b("applied"), "val", val, "pend", pend)
		case "ss.handle":
			k := classify(l.s("kind"), l.s("hid"), editKinds[l.s("kind")])
			var r int
			ok := true
			if l.s("out") == "applied" {
				r = render(l)
			} else if r, ok = ver(l); !ok {
				end("a dropped request answered with a render the log does not have")
				break loop
			}
			add(i, "e", "handle", "kind", k, "ver", r, "out", l.s("out"))
		case "ss.source", "ss.sync":
			if !l.b("applied") {
				continue
			}
			fallthrough
		case "ss.loop":
			r := render(l)
			g := l.n("gen")
			if g > curGen {
				curGen = g
				if g > gens {
					gens = g
				}
				add(i, "e", "reload", "ver", r, "gen", g)
			} else {
				count["tick"]++
				add(i, "e", "tick", "ver", r, "gen", g)
			}
		case "ss.sse.sub":
			count["conn"]++
			add(i, "e", "subscribe")
		case "ss.sse.open":
			r, ok := ver(l)
			if !ok {
				end("an SSE stream opened with a render the log does not have")
				break loop
			}
			add(i, "e", "open", "ver", r, "gen", l.n("gen"))
		case "ss.sse.send":
			r, ok := ver(l)
			if !ok {
				end("a push of a render the log does not have")
				break loop
			}
			add(i, "e", "ssewrite", "ver", r)
		case "ss.sse.gone":
			end("the view was gone when the browser connected")
			break loop
		case "views.close", "ss.sse.close":
			// Closing ends nothing modeled; a later connection subscribes again.
		}
	}
	if len(values) == 0 {
		values["?"] = true
	}
	vs := setOf(values)
	sort.Strings(vs)
	t.cfg = append(t.cfg,
		"Values = "+tla(vs),
		"Defaults = "+tla(vs),
		fmt.Sprintf("MaxGen = %d", gens),
		fmt.Sprintf("MaxEdits = %d", count["edit"]),
		fmt.Sprintf("MaxClicks = %d", count["click"]),
		fmt.Sprintf("MaxFails = %d", count["fail"]),
		fmt.Sprintf("MaxOthers = %d", count["other"]),
		fmt.Sprintf("MaxTicks = %d", count["tick"]),
		fmt.Sprintf("MaxConnects = %d", count["conn"]),
		"MoreSteps = TRUE",
		`Mutation = "none"`,
	)
	return t
}
