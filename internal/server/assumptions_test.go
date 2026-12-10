package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Tests of what the TLA+ models assume about the code (docs/adr/0009-formal-methods.md,
// "Assumed"), and of the code paths trace checking needs in its logs: removals, an aborted
// stream, a stale watcher report, a wait cut off (formal/tracecheck/coverage.go). Run with
// HTMX_OUI_TRACE set (formal/trace-check.sh), their steps are checked against the models.

// runDaemon serves dir with the watcher on, as `serve` does, until the test ends.
func runDaemon(t *testing.T, dir string) *Server {
	t.Helper()
	s := liveServer(t, Options{Dir: dir, Addr: "127.0.0.1:0"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, ok := liveDaemon(s.stateDir); ok {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatal("the daemon did not start")
		}
	}
}

// waitFor polls cond for up to d; it reports whether cond became true.
func waitFor(d time.Duration, cond func() bool) bool {
	for deadline := time.Now().Add(d); ; time.Sleep(20 * time.Millisecond) {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// SessionSync assumes each server step is atomic, while the code runs a click's action plan
// with the session lock released during tool calls (and no model has mutations). A field edit
// and a second click made while the first click's slow mutation runs must end as upstream
// would: the edit is applied at once and kept, the second click's @Run finds the mutation
// loading and stops its plan (upstream's fireMutation: no double submit), so $n counts one
// click and the tool ran once. A program change during the tool call does not stop the plan
// (upstream's query manager keeps its generation until the Renderer unmounts): the later
// steps run, and their event names the generation the click was made on.
func TestSlowToolClickWithEditAndSecondClick(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "tools"), 0o755)
	calls := filepath.Join(dir, "calls")
	os.WriteFile(filepath.Join(dir, "tools", "slow"), []byte("#!/bin/sh\necho x >> '"+calls+"'\nsleep 0.6\necho '{\"ok\": true}'\n"), 0o755)
	s := testServer(t, Options{Dir: dir, AllowExecTools: true})
	src := `$n = 0
root = Stack([b, i, c])
m = Mutation("slow", {})
b = Button("Go", Action([@Run(m), @Set($n, $n + 1), @ToAssistant("done")]))
i = Input("a", "first")
c = TextContent("clicks: " + $n)
`
	ss := testSession(t, s, src)
	ss.arm()
	ids := handlerIDs(t, ss.html)
	if len(ids) < 2 {
		t.Fatalf("want handlers for the button and the input, got %v", ids)
	}
	click, field := ids[0], ids[1]
	gen := ss.gen
	done := make(chan struct{})
	go func() { ss.handle(click, "click", gen, nil, nil); close(done) }()
	time.Sleep(200 * time.Millisecond) // the first click is in its tool call
	start := time.Now()
	ss.handle(field, "input", gen, "typed", nil)
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Errorf("the field edit waited %v for the click's tool call", d)
	}
	ss.handle(click, "click", gen, nil, nil)
	<-done
	ss.mu.Lock()
	html := ss.html
	ss.mu.Unlock()
	b, _ := os.ReadFile(calls)
	if n := strings.Count(string(b), "x"); n != 1 {
		t.Errorf("the tool ran %d times; a click while its mutation is loading must not run it again", n)
	}
	if m := regexp.MustCompile(`clicks: \d+`).FindString(html); m != "clicks: 1" {
		t.Errorf("after a click and a second one during its tool call the render shows %q, want clicks: 1", m)
	}
	if !strings.Contains(html, `value="typed"`) {
		t.Errorf("the value typed during the click's tool call is not in the render after the clicks")
	}
	if evs := eventsOf(s); len(evs) != 1 {
		t.Errorf("%d events after the clicks, want 1 (the first click's @ToAssistant)", len(evs))
	}

	// A program change while the tool runs: the plan goes on, against the clicked generation.
	done2 := make(chan struct{})
	gen2 := ss.gen
	go func() { ss.handle(click, "click", gen2, nil, nil); close(done2) }()
	time.Sleep(200 * time.Millisecond)
	s.setPage("p", strings.Replace(src, `"first"`, `"First"`, 1), false)
	<-done2
	evs := eventsOf(s)
	if len(evs) != 2 {
		t.Fatalf("a click whose program changed during its tool call: %d events, want 2 (its plan goes on, as upstream's)", len(evs))
	}
	if evs[1].Gen != gen2 || gen2 == ss.gen {
		t.Errorf("the event of a click made on generation %d names generation %d (now %d)", gen2, evs[1].Gen, ss.gen)
	}
}

// FileSync assumes the watcher's channel never fills (a blocked send would let two settles of
// one file race). With Run stalled on one page, a burst of writes to more files than the
// channel holds, and two writes of one file a settle apart, must still end with every page on
// its file's last contents, and the stale reports dropped rather than applied.
func TestWatcherBurstWhileRunStalled(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	prog := func(tag string) string { return "root = Stack([TextContent(\"" + tag + "\")])\n" }
	os.WriteFile(filepath.Join(dir, "hold.oui"), []byte(prog("hold0")), 0o644)
	s := runDaemon(t, dir)
	if !waitFor(3*time.Second, func() bool { return loadedSrc(s, "hold") == prog("hold0") }) {
		t.Fatal("the daemon did not load hold.oui")
	}
	// Stall Run: it blocks applying hold.oui's next report until the lock is released.
	lk := s.pageLock("hold")
	lk.lock("patch")
	os.WriteFile(filepath.Join(dir, "hold.oui"), []byte(prog("hold1")), 0o644)
	time.Sleep(300 * time.Millisecond) // Run is now waiting for the lock
	// A second write while Run waits: the report it holds is stale once it gets the lock (the
	// file no longer holds it), so it skips that one and applies the next.
	os.WriteFile(filepath.Join(dir, "hold.oui"), []byte(prog("hold2")), 0o644)
	time.Sleep(300 * time.Millisecond)
	const n = 100 // more than the channel's 64
	for i := 0; i < n; i++ {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("b%03d.oui", i)), []byte(prog(fmt.Sprint("first", i))), 0o644)
	}
	time.Sleep(300 * time.Millisecond) // their settles are blocked on the full channel
	for i := 0; i < n; i += 10 {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("b%03d.oui", i)), []byte(prog(fmt.Sprint("second", i))), 0o644)
	}
	time.Sleep(300 * time.Millisecond)
	lk.unlock()
	ok := waitFor(10*time.Second, func() bool {
		for i := 0; i < n; i++ {
			want := prog(fmt.Sprint("first", i))
			if i%10 == 0 {
				want = prog(fmt.Sprint("second", i))
			}
			if loadedSrc(s, fmt.Sprintf("b%03d", i)) != want {
				return false
			}
		}
		return loadedSrc(s, "hold") == prog("hold2")
	})
	if !ok {
		var wrong []string
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("b%03d", i)
			b, _ := os.ReadFile(filepath.Join(dir, name+".oui"))
			if got := loadedSrc(s, name); got != string(b) {
				wrong = append(wrong, fmt.Sprintf("%s: page %q, file %q", name, got, b))
			}
		}
		t.Fatalf("10 s after the burst, %d pages differ from their files (hold: %q):\n%s", len(wrong),
			loadedSrc(s, "hold"), strings.Join(wrong, "\n"))
	}
}

// FileSync assumes a truncating editor finishes its write within the watcher's empty-file
// grace (750 ms). One that takes longer: the page shows the empty program for a while, and
// then the written one; the API answers with the written program as soon as the write is done.
func TestSlowTruncateThenWrite(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "t.oui")
	x, y := "root = Stack([TextContent(\"x\")])\n", "root = Stack([TextContent(\"y\")])\n"
	os.WriteFile(p, []byte(x), 0o644)
	s := runDaemon(t, dir)
	if !waitFor(3*time.Second, func() bool { return loadedSrc(s, "t") == x }) {
		t.Fatal("the daemon did not load t.oui")
	}
	time.Sleep(200 * time.Millisecond)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond) // longer than the grace
	emptied := loadedSrc(s, "t") == ""
	f.WriteString(y)
	f.Close()
	if w := serveAPI(s, "GET", "/api/page/t", ""); w.Code != 200 || loadedSrc(s, "t") != y {
		t.Errorf("a command right after the write answered %d with the page on %q, want the written program", w.Code, loadedSrc(s, "t"))
	}
	if !waitFor(3*time.Second, func() bool { return loadedSrc(s, "t") == y }) {
		t.Fatalf("3 s after the write the page is %q, want %q", loadedSrc(s, "t"), y)
	}
	t.Logf("page empty during the slow write: %v", emptied)
}

// A page file removed while the daemon runs is removed after the grace; one removed and
// written again within it is kept (fs.remove, fs.apply of a removal the file undid).
func TestRemovedPageFile(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	x := "root = Stack([TextContent(\"x\")])\n"
	os.WriteFile(filepath.Join(dir, "gone.oui"), []byte(x), 0o644)
	os.WriteFile(filepath.Join(dir, "back.oui"), []byte(x), 0o644)
	s := runDaemon(t, dir)
	if !waitFor(3*time.Second, func() bool { return loadedSrc(s, "gone") == x && loadedSrc(s, "back") == x }) {
		t.Fatal("the daemon did not load the pages")
	}
	time.Sleep(200 * time.Millisecond)
	os.Remove(filepath.Join(dir, "gone.oui"))
	os.Remove(filepath.Join(dir, "back.oui"))
	time.Sleep(200 * time.Millisecond)
	os.WriteFile(filepath.Join(dir, "back.oui"), []byte(x), 0o644)
	if !waitFor(3*time.Second, func() bool { return s.getPage("gone") == nil }) {
		t.Fatal("a removed file's page is still there 3 s later")
	}
	if loadedSrc(s, "back") != x {
		t.Fatalf("a file removed and written again within the grace lost its page: %q", loadedSrc(s, "back"))
	}
}

// failingBody returns some of a program, then fails as a dropped connection does.
type failingBody struct{ r io.Reader }

func (b *failingBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

// A stream whose body fails puts the page back to its file (fs.stream.restored), and one that
// created the page removes it.
func TestAbortedStreamRestores(t *testing.T) {
	dir := t.TempDir()
	x := "root = Stack([TextContent(\"x\")])\n"
	os.WriteFile(filepath.Join(dir, "s.oui"), []byte(x), 0o644)
	s := runDaemon(t, dir)
	if !waitFor(3*time.Second, func() bool { return loadedSrc(s, "s") == x }) {
		t.Fatal("the daemon did not load s.oui")
	}
	for _, name := range []string{"s", "fresh"} {
		req := httptest.NewRequest("POST", "/api/stream/"+name, &failingBody{strings.NewReader("root = Stack([TextContent(\"half")})
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, req)
		if w.Code < 400 {
			t.Errorf("stream %s with a failing body answered %d", name, w.Code)
		}
	}
	if got := loadedSrc(s, "s"); got != x {
		t.Errorf("after an aborted stream the page is %q, want the file's %q", got, x)
	}
	if s.getPage("fresh") != nil {
		t.Errorf("an aborted stream that created a page left it")
	}
}

// A cursor wait whose client goes away before an event is logged (wc.gone) takes nothing:
// the next wait gets the event.
func TestCursorWaitClientGone(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "w.oui"), []byte("root = Stack([])\n"), 0o644)
	s := runDaemon(t, dir)
	hs := httptest.NewServer(s.routes())
	defer hs.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", hs.URL+"/api/events/w?wait=5s&next=1", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil || !errors.Is(err, context.DeadlineExceeded) {
		if err == nil {
			resp.Body.Close()
		}
		t.Fatalf("the wait was not cut off: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	s.events.Append("w", "sess", []byte(`{"type":"continue_conversation"}`), 1, "h")
	resp, err := http.Get(hs.URL + "/api/events/w?wait=1s&next=1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), "continue_conversation") {
		t.Fatalf("the wait after a cut-off one got %s, want the event", b)
	}
}
