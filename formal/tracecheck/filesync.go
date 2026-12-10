package main

import (
	"fmt"
	"strings"
)

// fileSync makes a FileSync trace per page of each daemon run, from the fs.* steps
// (formal/trace/FileSyncTrace.tla). A page's trace starts when its record is created (the
// startup scan, a watcher report, a catch-up, the end of a stream that created it) and ends
// where the model stops: a removal, a library change, a setPage the model has no actor for (a
// test calling it), a failed read or write.
// obs is a read of the file the log shows.
type obs struct {
	h     string
	stale bool // a watcher report Run did not apply: the file had changed since
	own   bool // a write of the daemon's
}

func fileSync(lines []line) []*trace {
	type state struct {
		t        *trace
		started  bool
		done     bool
		init     string
		skip     map[string]int // steps of the creating operation still to skip: e -> count
		patch    string         // the patch holding the page
		patches  int
		streams  int
		calls    int
		inCall   bool
		rereads  int
		hashes   map[string]bool // every text seen
		written  map[string]bool // texts a patch or stream wrote
		empty    bool
		overlap  bool
		creating string // a stream that creates the page: wait for its end
		holder   string // the patch or stream holding the page lock
		obs      []obs  // reads of the file, in log order
	}
	pages := map[string]*state{}
	var order []string
	for i, l := range lines {
		e := l.s("e")
		if !strings.HasPrefix(e, "fs.") {
			continue
		}
		key := l.s("run") + "/" + l.s("page")
		st := pages[key]
		if st == nil {
			st = &state{t: &trace{model: "FileSync", name: "run " + l.s("run") + " page " + l.s("page")},
				skip: map[string]int{}, hashes: map[string]bool{}, written: map[string]bool{}}
			pages[key] = st
			order = append(order, key)
		}
		if st.done {
			continue
		}
		e = strings.TrimPrefix(e, "fs.")
		h := l.s("h")
		end := func(why string) {
			st.done = true
			if st.started {
				st.t.note = why
			}
		}
		if !st.started {
			switch {
			case e == "setpage" && l.b("created") && l.s("actor") == "stream":
				st.creating = "stream"
			case e == "stream.write" && st.creating == "stream":
				st.init = h
			case e == "stream.answer" && st.creating == "stream":
				st.started = true
			case e == "setpage" && l.b("created"):
				// The rest of the creating operation happened before the model's first state.
				st.started, st.init = true, h
				st.skip["views"] = 1
				switch l.s("actor") {
				case "cu":
					st.skip["cu.done"] = 1
				case "patch":
					st.skip["patch.answer"] = 1
				case "restore":
					st.skip["stream.restored"] = 1
				}
			}
			if st.started {
				st.hashes[st.init] = true
			}
			continue
		}
		if st.skip[e] > 0 {
			st.skip[e]--
			continue
		}
		actor := l.s("actor")
		switch {
		case e == "remove":
			end("the page was removed")
			continue
		case e == "cu.fail", e == "patch.fail":
			end("a read or write failed (" + e + ")")
			continue
		case e == "patch.missing":
			continue
		case e == "setpage" && actor == "direct":
			end("setPage called directly (a test)")
			continue
		case e == "setpage" && actor == "scan":
			end("a second startup scan")
			continue
		case e == "setpage" && l.b("libChanged"):
			end("the library changed")
			continue
		case e == "apply" && l.b("removed"):
			continue // a removal the file undid: nothing changes
		case e == "setpage" && actor == "run" && h == "empty" && l.b("changed"):
			end("the empty-file grace expired (FileSync.tla does not model it)")
			continue
		}
		p := ""
		switch e {
		case "patch.read":
			st.holder = "patch"
			st.patches++
			st.patch = "p1" // patches hold the page lock: one at a time
		case "stream.lock":
			st.holder = "stream"
			st.streams++
		case "patch.answer", "stream.answer", "stream.restored":
			st.holder = ""
		case "cu.start":
			if st.inCall {
				st.overlap = true
			}
			st.calls++
			st.inCall, st.rereads = true, 0
		case "cu.try":
			if !l.b("got") {
				st.inCall = false
				if st.holder == "" {
					end("catchUp found the page lock held by something the log does not show (a test)")
					continue
				}
			}
		case "cu.check":
			if l.b("stop") {
				st.inCall = false
			}
		case "cu.done":
			st.inCall = false
		case "cu.reread":
			st.rereads++
			if st.rereads >= 5 {
				st.inCall = false
			}
		}
		if strings.HasPrefix(e, "patch.") || e == "setpage" && actor == "patch" || e == "views" && actor == "patch" {
			p = st.patch
		}
		if h != "" {
			st.hashes[h] = true
			if h == "empty" {
				st.empty = true
			}
		}
		if e == "patch.write" || e == "stream.write" {
			st.written[h] = true
			st.obs = append(st.obs, obs{h: h, own: true})
		}
		switch {
		case e == "patch.read", e == "cu.start", e == "cu.reread", e == "setpage" && (actor == "restore" || actor == "run"):
			st.obs = append(st.obs, obs{h: h})
		case e == "apply":
			st.obs = append(st.obs, obs{h: h, stale: true})
		}
		st.t.steps = append(st.t.steps, rec("e", e, "h", h, "p", p, "actor", actor, "changed", l.b("changed"),
			"streaming", l.b("streaming"), "got", l.b("got"), "stop", l.b("stop")))
		st.t.src = append(st.t.src, i)
	}
	var out []*trace
	for _, key := range order {
		st := pages[key]
		t := st.t
		if !st.started {
			continue
		}
		if st.overlap {
			t.note = "two API calls caught up at once (FileSync.tla models one call at a time)"
			t.skip = true
		}
		bases := map[string]bool{}
		editor := 0
		// The editor's writes: the texts no patch or stream wrote, in the order the file was
		// read with them. A text is read only between its write and the next write, so the
		// order of first reads is the order of the writes; a text read again after another
		// is a second write of it. A stale watcher report counts only for a text no read
		// shows.
		bases[st.init] = true
		read := map[string]bool{}
		for _, o := range st.obs {
			if !o.stale {
				read[o.h] = true
			}
		}
		var seq []string
		last := st.init
		for _, o := range st.obs {
			if o.own {
				last = o.h
				continue
			}
			if o.h == "empty" || o.stale && read[o.h] {
				continue
			}
			if !st.written[o.h] && o.h != last {
				seq = append(seq, o.h)
				bases[o.h] = true
			}
			if !o.stale {
				last = o.h
			}
		}
		editor = len(seq)
		t.data = append(t.data, "EditorSeq == "+tlaSeq(seq))
		// The watcher reports Run took, in order, and how many come before each step.
		var reports []string
		var before []string
		for _, r := range t.steps {
			before = append(before, fmt.Sprint(len(reports)))
			if strings.HasPrefix(r, `[e |-> "apply"`) || strings.Contains(r, `actor |-> "run"`) && strings.HasPrefix(r, `[e |-> "setpage"`) {
				reports = append(reports, fieldOf(r, "h"))
			}
		}
		before = append(before, fmt.Sprint(len(reports)))
		t.data = append(t.data, "Reports == "+tlaSeq(reports), "ReportsBefore == <<"+strings.Join(before, ", ")+">>")
		var ps []string
		if st.patches > 0 {
			ps = []string{"p1"}
		}
		t.data = append(t.data, "InitText == "+tla(st.init))
		t.cfg = append(t.cfg,
			"Bases = "+tla(setOf(bases)),
			"Patches = "+tla(ps),
			fmt.Sprintf("MaxEditor = %d", editor),
			"EditorChoices <- TraceEditorChoices",
			"TruncWrites = "+tla(st.empty),
			fmt.Sprintf("Streams = %d", st.streams),
			fmt.Sprintf("MaxCalls = %d", st.calls),
			"MaxTries = 5",
			`Mutation = "none"`,
			"MoreSteps = TRUE",
			"Init0 <- TraceInit0",
			`Empty = "empty"`,
			`NoC = "nil"`,
			"EditorText <- TraceEditorText",
			"StreamText <- TraceStreamText",
			"Partial <- TracePartial",
			"Merge <- TraceMerge",
		)
		out = append(out, t)
	}
	return out
}

func tlaSeq(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = tla(x)
	}
	return "<<" + strings.Join(q, ", ") + ">>"
}

// fieldOf returns a string field of a record rec made.
func fieldOf(r, k string) string {
	i := strings.Index(r, k+` |-> "`)
	if i < 0 {
		return ""
	}
	r = r[i+len(k)+6:]
	return r[:strings.IndexByte(r, '"')]
}
