package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type statusAnswer struct {
	OK         bool   `json:"ok"`
	SourceHash string `json:"sourceHash"`
	Session    any    `json:"session"`
	Errors     []struct {
		Code     string `json:"code"`
		Severity string `json:"severity"`
	} `json:"errors"`
}

func getStatus(t *testing.T, s *Server, name string) statusAnswer {
	t.Helper()
	w := serveAPI(s, "GET", "/api/status/"+name, "")
	var st statusAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("status %s: %d %s", name, w.Code, w.Body)
	}
	return st
}

// ok is true with only warnings, and false with a program error or a script error the
// browser reported.
func TestStatusOkFollowsProblems(t *testing.T) {
	s := testServer(t, Options{})
	// No root statement: upstream renders the first Stack, with a warning.
	ss := testSession(t, s, "main = Stack([TextContent(\"x\")])\n")
	st := getStatus(t, s, "p")
	if len(st.Errors) != 1 || st.Errors[0].Severity != "warning" {
		t.Fatalf("errors of a program with no root statement: %+v", st.Errors)
	}
	if !st.OK {
		t.Fatal("status is not ok with only a warning")
	}
	ss.client.apply(clientReport{Errors: []ClientError{{Kind: "error", Message: "boom"}}}, time.Now())
	if getStatus(t, s, "p").OK {
		t.Fatal("status is ok after the browser reported a script error")
	}

	s2 := testServer(t, Options{})
	testSession(t, s2, "root = Stack([TextContent(\"x\"), Nope(1)])\n")
	st = getStatus(t, s2, "p")
	if len(st.Errors) == 0 || st.Errors[0].Severity == "warning" {
		t.Fatalf("errors of a program with an unknown component: %+v", st.Errors)
	}
	if st.OK {
		t.Fatal("status is ok with a program error")
	}
}

// Status reports from a view with a browser connected over more recently seen views without
// one, whatever order the views are listed in.
func TestStatusPrefersConnectedView(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", "root = Stack([TextContent(\"x\")])\n", false)
	vs := newViews(t, s, 6)
	connected := vs[2]
	ch := connected.subscribe()
	defer connected.unsubscribe(ch)
	now := time.Now().UnixNano()
	for i, ss := range vs {
		ss.lastSeen.Store(now + int64(i))
	}
	connected.lastSeen.Store(now - int64(time.Hour))
	for i := 0; i < 20; i++ { // the views are in a map: try several orders
		got, probe, _ := s.liveSession("p", false)
		if probe || got != connected {
			t.Fatalf("picked view %d of 6 (probe %v), want the connected view 2", indexOf(vs, got), probe)
		}
	}
	if st := getStatus(t, s, "p"); st.Session != connected.id {
		t.Fatalf("status reports session %v, want %s", st.Session, connected.id)
	}
	// With no browser, the most recently seen view.
	connected.unsubscribe(ch)
	connected.lastSeen.Store(now - int64(time.Hour))
	if got, _, _ := s.liveSession("p", false); got != vs[5] {
		t.Fatalf("with no browser connected picked view %d, want 5 (seen last)", indexOf(vs, got))
	}
}

func indexOf(vs []*session, ss *session) int {
	for i, x := range vs {
		if x == ss {
			return i
		}
	}
	return -1
}

// catchUp, the API's read of a file written moments ago (ADR 0007). Status right after
// "truncate, then write" answers for what was written; the empty file in between is never
// loaded.
func TestStatusAfterTruncateThenWrite(t *testing.T) {
	s := liveServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "p.oui")
	one := "root = Stack([TextContent(\"one\")])\n"
	two := "root = Stack([TextContent(\"two\")])\n"
	os.WriteFile(p, []byte(one), 0o644)
	if h := getStatus(t, s, "p").SourceHash; h != sourceHash(one) {
		t.Fatalf("status of a new file: hash %s, want %s", h, sourceHash(one))
	}
	if err := os.Truncate(p, 0); err != nil {
		t.Fatal(err)
	}
	if h := getStatus(t, s, "p").SourceHash; h != sourceHash(one) {
		t.Fatalf("status after truncating: hash %s, want the previous program's %s", h, sourceHash(one))
	}
	if src := loadedSrc(s, "p"); src != one {
		t.Fatalf("the truncated file was loaded: %q", src)
	}
	os.WriteFile(p, []byte(two), 0o644)
	if h := getStatus(t, s, "p").SourceHash; h != sourceHash(two) {
		t.Fatalf("status right after the write: hash %s, want %s", h, sourceHash(two))
	}
}

// catchUp leaves a page alone while a patch or stream holds it, and while the page is
// streaming.
func TestCatchUpLeavesWritersAlone(t *testing.T) {
	s := liveServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "p.oui")
	one := "root = Stack([TextContent(\"one\")])\n"
	os.WriteFile(p, []byte(one), 0o644)
	s.catchUp("p")
	if loadedSrc(s, "p") != one {
		t.Fatal("catchUp did not load a new file")
	}

	lk := s.pageLock("p")
	lk.lock("patch")
	os.WriteFile(p, []byte("root = Stack([TextContent(\"other\")])\n"), 0o644)
	done := make(chan struct{})
	go func() { s.catchUp("p"); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		lk.unlock()
		t.Fatal("catchUp waited for a patch")
	}
	lk.unlock()
	if got := loadedSrc(s, "p"); got != one {
		t.Fatalf("catchUp loaded the file while a patch held the page: %q", got)
	}

	partial := "root = Stack([TextCon"
	s.setPage("p", partial, true)
	s.catchUp("p")
	if pg := s.getPage("p"); !pg.streaming || pg.src != partial {
		t.Fatalf("catchUp replaced a streaming page: streaming %v %q", pg.streaming, pg.src)
	}
}

// catchUp loads a file only once two reads 20 ms apart agree: a file rewritten between every
// two reads is left to the watcher; one that then stops changing is loaded.
func TestCatchUpWaitsForTheFileToSettle(t *testing.T) {
	s := liveServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "p.oui")
	one := "root = Stack([TextContent(\"one\")])\n"
	os.WriteFile(p, []byte(one), 0o644)
	s.catchUp("p")
	writes := 0
	rewrite := func(string) {
		writes++
		os.WriteFile(p, []byte(fmt.Sprintf("root = Stack([TextContent(\"%d\")])\n", writes)), 0o644)
	}
	settleWait = rewrite
	t.Cleanup(func() { settleWait = func(string) { time.Sleep(20 * time.Millisecond) } })
	rewrite("p")
	s.catchUp("p")
	if got := loadedSrc(s, "p"); got != one {
		t.Fatalf("catchUp loaded a file that changed between its reads (%d writes): %q", writes, got)
	}
	// The file changes between the first two reads, then holds still: the next try loads it.
	first := true
	settleWait = func(name string) {
		if first {
			first = false
			rewrite(name)
		}
	}
	rewrite("p")
	s.catchUp("p")
	if got, want := loadedSrc(s, "p"), fmt.Sprintf("root = Stack([TextContent(\"%d\")])\n", writes); got != want {
		t.Fatalf("catchUp of a settled file loaded %q, want %q", got, want)
	}
}

// A page view's events list rejects a since that is not a number.
func TestEventsSinceMustBeANumber(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", "root = Stack([])\n", false)
	for _, q := range []string{"since=abc", "since=-1", "since=1.5", "since=abc&wait=10ms"} {
		w := serveAPI(s, "GET", "/api/events/p?"+q, "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "since must be") {
			t.Errorf("GET /api/events/p?%s: %d %s, want 400", q, w.Code, w.Body)
		}
	}
	if w := serveAPI(s, "GET", "/api/events/p?since=0", ""); w.Code != 200 {
		t.Errorf("since=0: %d", w.Code)
	}
}
