package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/render"
)

func serveAPI(s *Server, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

// Repeated cursor waits deliver every event once, in order, including events logged before
// the first wait and between waits; listing events does not move the cursor.
func TestWaitCursorDeliversEachEventOnce(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", "root = Stack([])\n", false)
	for i := 0; i < 3; i++ {
		s.events.Append("p", "x", json.RawMessage(`{}`), 1, "h")
	}
	wait := func(q string) []LoggedEvent {
		t.Helper()
		w := serveAPI(s, "GET", "/api/events/p?wait=50ms"+q, "")
		var evs []LoggedEvent
		if err := json.Unmarshal(w.Body.Bytes(), &evs); err != nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if strings.Contains(q, "next=1") && len(evs) == 1 {
			// As the wait command does once it printed the event.
			serveAPI(s, "POST", fmt.Sprintf("/api/events/p?ack=%d", evs[0].Seq), "")
		}
		return evs
	}
	var got []uint64
	for i := 0; i < 2; i++ {
		got = append(got, wait("&next=1")[0].Seq)
	}
	if evs := s.events.Since("p", 0); len(evs) != 3 {
		t.Fatalf("events: %d", len(evs))
	}
	got = append(got, wait("&next=1")[0].Seq)
	if len(wait("&next=1")) != 0 {
		t.Fatal("a wait after the last event returned one")
	}
	// An event logged while a wait blocks wakes it.
	go func() {
		time.Sleep(20 * time.Millisecond)
		s.events.Append("p", "x", json.RawMessage(`{}`), 1, "h")
	}()
	w := serveAPI(s, "GET", "/api/events/p?wait=2s&next=1", "")
	var evs []LoggedEvent
	json.Unmarshal(w.Body.Bytes(), &evs)
	if len(evs) != 1 {
		t.Fatalf("blocked wait: %s", w.Body)
	}
	got = append(got, evs[0].Seq)
	serveAPI(s, "POST", "/api/events/p?ack=4", "")
	if want := []uint64{1, 2, 3, 4}; !equalSeqs(got, want) {
		t.Fatalf("seqs %v, want %v", got, want)
	}
	// --since N still answers the first event after N.
	if evs := wait("&since=1"); len(evs) != 1 || evs[0].Seq != 2 {
		t.Fatalf("since=1: %+v", evs)
	}
	// Waits that ended do not leave subscriptions behind.
	s.events.mu.Lock()
	n := len(s.events.sub)
	s.events.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d pages with leftover subscriptions", n)
	}
}

func equalSeqs(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Events older than what the log keeps in memory are read back from the file.
func TestEventsBeyondMemoryComeFromFile(t *testing.T) {
	dir := t.TempDir()
	l := newEventLog(dir)
	for i := 0; i < eventMemMax+5; i++ {
		l.Append("p", "x", json.RawMessage(`{}`), 1, "h")
	}
	if len(l.mem["p"]) != eventMemMax {
		t.Fatalf("memory holds %d events", len(l.mem["p"]))
	}
	if evs := l.Since("p", 0); len(evs) != eventMemMax+5 || evs[0].Seq != 1 {
		t.Fatalf("since 0: %d events", len(evs))
	}
	if fi, err := os.Stat(l.path("p")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("events file mode: %v %v", fi.Mode(), err)
	}
}

// Unknown page names answer "no page NAME" with 404 and never show the served directory.
func TestUnknownPage(t *testing.T) {
	s := testServer(t, Options{})
	for _, p := range []string{"/p/nosuch", "/api/events/nosuch", "/api/events/nosuch?wait=10ms&next=1", "/api/status/nosuch", "/api/state/nosuch"} {
		w := serveAPI(s, "GET", p, "")
		if w.Code != 404 || strings.TrimSpace(w.Body.String()) != "no page nosuch" {
			t.Fatalf("%s: %d %q", p, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), s.opts.Dir) {
			t.Fatalf("%s shows the directory", p)
		}
	}
}

// With no browser on the page, status evaluates the file without running tools and without
// keeping a session; it reports what will not render.
func TestStatusWithoutBrowser(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	os.MkdirAll(filepath.Join(dir, "tools"), 0o755)
	os.WriteFile(filepath.Join(dir, "tools", "t"), []byte("#!/bin/sh\ntouch "+marker+"\necho '{}'\n"), 0o755)
	s := testServer(t, Options{Dir: dir, AllowExecTools: true})
	s.setPage("p", "// lib: nope\nroot = Stack([a, missing])\na = TextContent(q.x)\nq = Query(\"t\", {}, {x: \"d\"})\nlost = TextContent(\"x\")\n", false)
	// The executable is skipped at once, not left waiting for a browser until the probe's
	// limit: with no limit, a status that waited for it would never answer.
	s.probeLimit = time.Hour
	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() { answered <- serveAPI(s, "GET", "/api/status/p", "") }()
	var w *httptest.ResponseRecorder
	select {
	case w = <-answered:
	case <-time.After(time.Minute):
		t.Fatal("status with an executable tool and no browser waited for the tool")
	}
	var st map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(w.Body)
	}
	if st["session"] != nil {
		t.Fatalf("session: %v", st["session"])
	}
	if u, _ := st["unresolved"].([]any); len(u) != 1 || u[0] != "missing" {
		t.Fatalf("unresolved: %v", st["unresolved"])
	}
	if o, _ := st["orphans"].([]any); len(o) != 1 || o[0] != "lost" {
		t.Fatalf("orphans: %v", st["orphans"])
	}
	if !strings.Contains(st["libraryError"].(string), "nope") {
		t.Fatalf("libraryError: %v", st["libraryError"])
	}
	if len(s.pageSessions("p")) != 0 {
		t.Fatal("status kept a session")
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("status ran a tool")
	}
}

// A page view's executable tools wait until the page's own script connects (SSE or a
// token-bearing event); a plain GET of the page doesn't run them. The first render shows the
// query's defaults either way.
func TestExecToolsWaitForThePage(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	os.MkdirAll(filepath.Join(dir, "tools"), 0o755)
	os.WriteFile(filepath.Join(dir, "tools", "t"), []byte("#!/bin/sh\ntouch "+marker+"\necho '{\"x\": \"live\"}'\n"), 0o755)
	s := testServer(t, Options{Dir: dir, AllowExecTools: true})
	ss := testView(t, s, "root = Stack([a])\na = TextContent(q.x)\nq = Query(\"t\", {}, {x: \"default\"})\n")
	if !strings.Contains(ss.html, "default") {
		t.Fatalf("first render: %s", ss.html)
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the tool ran before the page connected")
	}
	ch := ss.subscribe()
	defer ss.unsubscribe(ch)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // the first render of text in a test binary waits for the text engine to start
	defer cancel()
	for {
		ss.mu.Lock()
		h := ss.html
		ss.mu.Unlock()
		if strings.Contains(h, "live") {
			break
		}
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatalf("no tool result after connecting: %s", h)
		}
	}
}

// A changed tool file refetches the queries that use it, and the view re-renders.
func TestToolChangeRefetches(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "tools"), 0o755)
	tool := filepath.Join(dir, "tools", "t.json")
	os.WriteFile(tool, []byte(`{"x": "one"}`), 0o644)
	s := testServer(t, Options{Dir: dir})
	ss := testSession(t, s, "root = Stack([a])\na = TextContent(q.x)\nq = Query(\"t\", {}, {x: \"d\"})\n")
	waitFor := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			ss.mu.Lock()
			h := ss.html
			ss.mu.Unlock()
			if strings.Contains(h, want) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("page never showed %q", want)
	}
	waitFor("one")
	before := s.tools.stamps()
	os.WriteFile(tool, []byte(`{"x": "two!"}`), 0o644)
	names := changedTools(before, s.tools.stamps())
	if len(names) != 1 || names[0] != "t" {
		t.Fatalf("changed: %v", names)
	}
	s.toolsChanged(names)
	waitFor("two!")
}

// A patch reports the statements it dropped because root does not reach them.
func TestPatchReportsDropped(t *testing.T) {
	s := testServer(t, Options{})
	os.WriteFile(filepath.Join(s.opts.Dir, "p.oui"), []byte("root = Stack([a])\na = TextContent(\"a\")\n"), 0o644)
	w := serveAPI(s, "POST", "/api/patch/p", "b = TextContent(\"b\")\na = TextContent(\"a2\")\n")
	var res struct {
		Dropped []string
		Errors  []lang.Error
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(w.Body)
	}
	if len(res.Dropped) != 1 || res.Dropped[0] != "b" {
		t.Fatalf("dropped: %v (%s)", res.Dropped, w.Body)
	}
}

// A request body over the limit answers 413, and a stream that breaks off puts the page back
// to its file.
func TestStreamAbortRestoresFile(t *testing.T) {
	s := testServer(t, Options{})
	src := "root = Stack([TextContent(\"on disk\")])\n"
	os.WriteFile(filepath.Join(s.opts.Dir, "p.oui"), []byte(src), 0o644)
	s.setPage("p", src, false)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/stream/p", &failingReader{data: "root = Stack([TextContent(\"half"})
	s.routes().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("code %d", w.Code)
	}
	if pg := s.getPage("p"); pg.src != src || pg.streaming {
		t.Fatalf("page after abort: %q streaming=%v", pg.src, pg.streaming)
	}
	big := strings.Repeat("x", bodyMax+1)
	if w := serveAPI(s, "POST", "/api/patch/p", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("patch over the limit: %d", w.Code)
	}
	if w := serveAPI(s, "POST", "/api/stream/p", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("stream over the limit: %d", w.Code)
	}
	if pg := s.getPage("p"); pg.src != src {
		t.Fatal("page not restored after an oversized stream")
	}
}

type failingReader struct {
	data string
	done bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if !r.done {
		r.done = true
		return copy(p, r.data), nil
	}
	return 0, context.Canceled
}

// A panicking event handler is reported in status, under render errors.
func TestHandlerPanicReported(t *testing.T) {
	s := testServer(t, Options{})
	var id string
	s.renderLibs["default"].Register("Button", func(c *render.Ctx, el *lang.Element) dom.Node {
		id = c.On("press", "click", func(render.Event) { panic("boom") })
		return dom.E("button")
	})
	ss := testSession(t, s, "root = Stack([Button(\"x\")])\n")
	ss.handle(id, "click", ss.gen, nil, nil)
	w := serveAPI(s, "GET", "/api/status/p", "")
	if !strings.Contains(w.Body.String(), `"event-error"`) || !strings.Contains(w.Body.String(), "boom") {
		t.Fatalf("status: %s", w.Body)
	}
	// The session keeps the latest 20.
	for i := 0; i < 24; i++ {
		ss.handle(id, "click", ss.gen, nil, nil)
	}
	ss.mu.Lock()
	n := len(ss.eventErrs)
	ss.mu.Unlock()
	if n != 20 {
		t.Fatalf("%d event errors kept after 25 panics, want the latest 20", n)
	}
}

// A second daemon on the same directory refuses to start, and the first one's daemon.json
// survives the attempt.
func TestOneDaemonPerDir(t *testing.T) {
	dir := t.TempDir()
	start := func() (*Server, chan error, context.CancelFunc) {
		s, err := New(Options{Dir: dir, Addr: "127.0.0.1:0", Logf: func(string, ...any) {}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		return s, done, cancel
	}
	s1, done1, cancel1 := start()
	defer cancel1()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := liveDaemon(s1.stateDir); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first daemon not up")
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, done2, cancel2 := start()
	defer cancel2()
	select {
	case err := <-done2:
		if err == nil || !strings.Contains(err.Error(), "already serves") {
			t.Fatalf("second daemon: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second daemon started")
	}
	if info, ok := liveDaemon(s1.stateDir); !ok || info.Token != s1.token {
		t.Fatal("first daemon's daemon.json lost")
	}
	if fi, err := os.Stat(s1.stateDir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("state dir mode: %v", fi.Mode())
	}
	cancel1()
	<-done1
	if _, err := os.Stat(filepath.Join(s1.stateDir, "daemon.json")); !os.IsNotExist(err) {
		t.Fatal("daemon.json left after exit")
	}
}

// Two daemons started at the same moment on one directory: exactly one serves it, the other
// exits naming it (the lock on .htmx-oui/daemon.lock; before it, both passed the daemon.json
// check most of the time).
func TestOneDaemonPerDirAtOnce(t *testing.T) {
	for round := 0; round < 5; round++ {
		dir := t.TempDir()
		for i := 0; i < 50; i++ {
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("p%d.oui", i)), []byte(`root = TextContent("x")`), 0o644)
		}
		var servers [2]*Server
		for i := range servers {
			s, err := New(Options{Dir: dir, Addr: "127.0.0.1:0", Logf: func(string, ...any) {}})
			if err != nil {
				t.Fatal(err)
			}
			servers[i] = s
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 2)
		for _, s := range servers {
			go func() { done <- s.Run(ctx) }()
		}
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "already serves") {
				cancel()
				t.Fatalf("round %d: the first daemon to stop said %v, want \"already serves\"", round, err)
			}
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatalf("round %d: both daemons serve %s", round, dir)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("round %d: the serving daemon: %v", round, err)
		}
	}
}

// An executable tool that leaves a child holding its output open returns at the timeout.
func TestExecToolTimeoutWithChild(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "hang"), []byte("#!/bin/sh\nsleep 30 &\necho '{}'\nsleep 30\n"), 0o755)
	td := &toolDir{dir: dir, allowExec: true, timeout: 200 * time.Millisecond}
	armed := make(chan struct{})
	close(armed)
	start := time.Now()
	_, err := td.Call(context.Background(), "hang", map[string]any{}, armed)
	if err == nil || !strings.Contains(err.Error(), "did not finish within") {
		t.Fatalf("err: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

// /vendor/ serves bundled libraries and the libraries vendor.json lists; /widgets/ serves the
// widget scripts read at startup. Nothing else.
func TestServesOnlyStartupScripts(t *testing.T) {
	s := testServer(t, Options{WidgetDirs: []string{"../../examples/widgets"}})
	if w := serveAPI(s, "GET", "/widgets/ChartJS.js", ""); w.Code != 200 {
		t.Fatalf("widget script: %d", w.Code)
	}
	if w := serveAPI(s, "GET", "/vendor/htmx.min.js", ""); w.Code != 200 {
		t.Fatalf("bundled: %d", w.Code)
	}
	for _, p := range []string{"/widgets/ChartJS.json", "/vendor/vendor.json", "/vendor/widgets/ChartJS.js", "/widgets/vendor.json"} {
		if w := serveAPI(s, "GET", p, ""); w.Code != 404 {
			t.Fatalf("%s: %d", p, w.Code)
		}
	}
}

// liveServer is a daemon's server (state dir, file reloads) that is not listening.
func liveServer(t *testing.T, opts Options) *Server {
	t.Helper()
	if opts.Dir == "" {
		opts.Dir = t.TempDir()
	}
	opts.Logf = func(string, ...any) {}
	s, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The API answers for the file as written, before the watcher reports it: a new file is a
// page at once, and a changed one is reloaded.
func TestAPIReadsFileJustWritten(t *testing.T) {
	s := liveServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "new.oui")
	os.WriteFile(p, []byte("root = Stack([TextContent(\"v1\")])\n"), 0o644)
	for _, path := range []string{"/api/page/new", "/api/events/new", "/api/state/new"} {
		if w := serveAPI(s, "GET", path, ""); w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	src := "root = Stack([Nope(\"v2\")])\n"
	os.WriteFile(p, []byte(src), 0o644)
	w := serveAPI(s, "GET", "/api/status/new", "")
	var st struct {
		OK         bool
		SourceHash string
		Errors     []lang.Error
	}
	json.Unmarshal(w.Body.Bytes(), &st)
	if st.SourceHash != sourceHash(src) || len(st.Errors) == 0 || st.OK {
		t.Fatalf("status after the write: %s", w.Body)
	}
}

// patch needs the page to exist; it keeps a // lib: line, its own or the file's.
func TestPatchMissingPageAndLibLine(t *testing.T) {
	s := liveServer(t, Options{})
	if w := serveAPI(s, "POST", "/api/patch/typo", "a = TextContent(\"x\")\n"); w.Code != 404 || strings.TrimSpace(w.Body.String()) != "no page typo" {
		t.Fatalf("patch of a missing page: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(s.opts.Dir, "typo.oui")); err == nil {
		t.Fatal("patch created the file")
	}
	p := filepath.Join(s.opts.Dir, "c.oui")
	os.WriteFile(p, []byte("// lib: chat\nroot = Card([a])\na = TextContent(\"x\")\n"), 0o644)
	serveAPI(s, "POST", "/api/patch/c", "a = TextContent(\"y\")\n")
	if b, _ := os.ReadFile(p); !strings.HasPrefix(string(b), "// lib: chat\n") {
		t.Fatalf("file's lib line lost: %q", b)
	}
	os.WriteFile(p, []byte("root = Card([a])\na = TextContent(\"x\")\n"), 0o644)
	serveAPI(s, "POST", "/api/patch/c", "// lib: chat\na = TextContent(\"z\")\n")
	if b, _ := os.ReadFile(p); !strings.HasPrefix(string(b), "// lib: chat\n") {
		t.Fatalf("patch's lib line lost: %q", b)
	}
}

// Patches to one page run one at a time: parallel patches of different statements all land.
func TestConcurrentPatches(t *testing.T) {
	s := liveServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "race.oui")
	os.WriteFile(p, []byte("root = Stack([a, b])\na = TextContent(\"a0\")\nb = TextContent(\"b0\")\n"), 0o644)
	for round := 1; round <= 10; round++ {
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, st := range []string{"a", "b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = serveAPI(s, "POST", "/api/patch/race", fmt.Sprintf("%s = TextContent(\"%s%d\")\n", st, st, round)).Code
			}()
		}
		wg.Wait()
		b, _ := os.ReadFile(p)
		for _, want := range []string{fmt.Sprintf("a%d", round), fmt.Sprintf("b%d", round)} {
			if !strings.Contains(string(b), want) || codes[0] != 200 || codes[1] != 200 {
				t.Fatalf("round %d: %v %s", round, codes, b)
			}
		}
	}
}

// With no browser, status runs the JSON tools (a missing tool is reported) but not the
// executables, and ok says whether anything is wrong.
func TestStatusProbeTools(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "tools"), 0o755)
	os.WriteFile(filepath.Join(dir, "tools", "data.json"), []byte(`{"x": "json"}`), 0o644)
	os.WriteFile(filepath.Join(dir, "tools", "run"), []byte("#!/bin/sh\necho '{}'\n"), 0o755)
	s := testServer(t, Options{Dir: dir, AllowExecTools: true})
	status := func(src string) map[string]any {
		s.setPage("p", src, false)
		var st map[string]any
		json.Unmarshal(serveAPI(s, "GET", "/api/status/p", "").Body.Bytes(), &st)
		return st
	}
	st := status("root = Stack([TextContent(a.x), TextContent(b.x)])\na = Query(\"data\", {}, {x: \"d\"})\nb = Query(\"run\", {}, {x: \"d\"})\n")
	if st["ok"] != true || len(st["errors"].([]any)) != 0 {
		t.Fatalf("clean page: %v", st)
	}
	st = status("root = Stack([TextContent(a.x)])\na = Query(\"nope\", {}, {x: \"d\"})\n")
	errs, _ := json.Marshal(st["errors"])
	if st["ok"] != false || !strings.Contains(string(errs), "tool-not-found") || !strings.Contains(string(errs), "Available tools: data, run") {
		t.Fatalf("missing tool: %v", st)
	}
}

// The wait cursor survives a daemon restart, and moves only on an acknowledgement: an event
// sent and never acknowledged goes to the next wait again, with or without a restart.
func TestWaitCursorPersists(t *testing.T) {
	dir := t.TempDir()
	l := newEventLog(dir)
	for i := 0; i < 3; i++ {
		l.Append("p", "s", json.RawMessage(`{}`), 1, "h")
	}
	l2 := newEventLog(dir)
	if e, ok := l2.Next("p", 0, true); !ok || e.Seq != 1 {
		t.Fatalf("first wait after restart: %v %+v", ok, e)
	}
	l2.Sent("p", 1)
	l2.Ack("p", 1)
	l3 := newEventLog(dir)
	if e, ok := l3.Next("p", 0, true); !ok || e.Seq != 2 {
		t.Fatalf("second wait after restart: %v %+v", ok, e)
	}
	if fi, err := os.Stat(filepath.Join(dir, "p.cursor")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("cursor file: %v", err)
	}
	// Sent, not acknowledged (the wait was killed before printing): the next wait gets it again.
	l3.Sent("p", 2)
	if e, ok := l3.Next("p", 0, true); !ok || e.Seq != 2 {
		t.Fatalf("wait after an unacknowledged send: %v %+v, want seq 2 again", ok, e)
	}
	// While one wait is sending event 2, another takes event 3; acknowledging 3 alone does not
	// move the cursor past 2.
	if e, ok := l3.Next("p", 0, true); !ok || e.Seq != 3 {
		t.Fatalf("concurrent wait: %v %+v, want seq 3", ok, e)
	}
	l3.Sent("p", 3)
	l3.Ack("p", 3)
	if e, ok := newEventLog(dir).Next("p", 0, true); !ok || e.Seq != 2 {
		t.Fatalf("after a restart with 2 unacknowledged and 3 acknowledged: %v %+v, want seq 2", ok, e)
	}
	l3.Sent("p", 2)
	l3.Ack("p", 2)
	if _, ok := l3.Next("p", 0, true); ok {
		t.Fatal("every event acknowledged, yet a wait got one")
	}
	if _, ok := newEventLog(dir).Next("p", 0, true); ok {
		t.Fatal("every event acknowledged, yet a wait after a restart got one")
	}
}

// serve refuses a directory that does not exist, and a port in use.
func TestServeRefusals(t *testing.T) {
	if _, err := New(Options{Dir: filepath.Join(t.TempDir(), "nope")}); err == nil || !strings.HasPrefix(err.Error(), "no directory ") {
		t.Fatalf("missing dir: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s := liveServer(t, Options{Addr: ln.Addr().String()})
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if err := s.Run(context.Background()); err == nil || err.Error() != "port "+port+" is in use; pick another with --addr 127.0.0.1:PORT" {
		t.Fatalf("port in use: %v", err)
	}
}
