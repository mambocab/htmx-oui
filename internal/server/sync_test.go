package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mambocab/htmx-oui/internal/watch"
)

// Regression tests for the races formal/FileSync.tla, Views.tla and WaitCursor.tla found
// (ADR 0009). Each fails, or fails often, on the code before the fix.

// A watcher report the file no longer holds is not applied: a patch (or catch-up) loaded a
// newer write after the watcher read the file, and the page must keep it.
func TestStaleWatcherReportDropped(t *testing.T) {
	s := testServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "p.oui")
	x, y := "root = Stack([TextContent(\"x\")])\n", "root = Stack([TextContent(\"y\")])\n"
	os.WriteFile(p, []byte(y), 0o644)
	s.setPage("p", y, false)
	if s.applyChange(watch.Change{Name: "p", Path: p, Content: []byte(x)}) {
		t.Fatal("a report of x was applied while the file holds y")
	}
	if got := loadedSrc(s, "p"); got != y {
		t.Fatalf("the page is %q after a stale report, want the file's %q", got, y)
	}
	// A removal reported while the file exists again (deleted, then written) is not applied.
	if s.applyChange(watch.Change{Name: "p", Path: p, Removed: true}) || s.getPage("p") == nil {
		t.Fatal("a removal was applied while the file exists")
	}
	os.WriteFile(p, []byte(x), 0o644)
	if !s.applyChange(watch.Change{Name: "p", Path: p, Content: []byte(x)}) || loadedSrc(s, "p") != x {
		t.Fatalf("a report of the file as it is was not applied: page %q", loadedSrc(s, "p"))
	}
}

// catchUp waits for a watcher report being applied rather than answering from the page as it
// was; it still gives up at once while a patch or stream holds the page.
func TestCatchUpWaitsForApply(t *testing.T) {
	s := liveServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "p.oui")
	x, y := "root = Stack([TextContent(\"x\")])\n", "root = Stack([TextContent(\"y\")])\n"
	os.WriteFile(p, []byte(x), 0o644)
	s.setPage("p", x, false)
	os.WriteFile(p, []byte(y), 0o644)

	lk := s.pageLock("p")
	lk.lock("patch")
	start := time.Now()
	s.catchUp("p")
	if time.Since(start) > time.Second || loadedSrc(s, "p") != x {
		t.Fatal("catchUp waited for a patch, or loaded the file under it")
	}
	lk.unlock()

	lk.lock("apply")
	done := make(chan struct{})
	go func() { s.catchUp("p"); close(done) }()
	select {
	case <-done:
		t.Fatal("catchUp returned while a watcher report was being applied")
	case <-time.After(200 * time.Millisecond):
	}
	lk.unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("catchUp did not return once the report was applied")
	}
	if got := loadedSrc(s, "p"); got != y {
		t.Fatalf("after catchUp the page is %q, want the file's %q", got, y)
	}
}

// Concurrent setPage calls leave every connected view on the page's program: the record and
// the views change in one step per page.
func TestSetPageViewsFollowRecord(t *testing.T) {
	s := testServer(t, Options{})
	srcs := []string{"root = Stack([TextContent(\"a\")])\n", "root = Stack([TextContent(\"b\")])\n",
		"root = Stack([TextContent(\"c\")])\n"}
	ss := testSession(t, s, srcs[0])
	for round := 0; round < 100; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 3; i++ {
			wg.Add(1)
			go func(i int) { defer wg.Done(); s.setPage("p", srcs[(round+i)%3], false) }(i)
		}
		wg.Wait()
		ss.mu.Lock()
		got := ss.src
		ss.mu.Unlock()
		if want := loadedSrc(s, "p"); got != want {
			t.Fatalf("round %d: the view runs %q, the page is %q", round, got, want)
		}
	}
}

// A view created while the page changes ends up on the page's program (formal/Views.tla,
// ConnectedLatest): newSession reads the program and registers the view in one step.
func TestNewViewDuringChange(t *testing.T) {
	s := testServer(t, Options{})
	stale := 0
	n := 300
	if testing.Short() {
		n = 30
	}
	for i := 0; i < n; i++ {
		a := fmt.Sprintf("root = TextContent(\"a%d\")\n", i)
		b := fmt.Sprintf("root = TextContent(\"b%d\")\n", i)
		s.setPage("p", a, false)
		var ss *session
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); ss, _ = s.newSession("p", modeView) }()
		go func() { defer wg.Done(); s.setPage("p", b, false) }()
		wg.Wait()
		ss.mu.Lock()
		ss.syncLocked()
		got := ss.src
		ss.mu.Unlock()
		if got != b {
			stale++
		}
		s.dropSession(ss)
	}
	if stale > 0 {
		t.Fatalf("%d of %d views created during a change kept the old program", stale, n)
	}
}

// Eviction and gc drop a view only if no browser has connected, checked under the lock
// subscribe takes (formal/Views.tla, EvictOnlyIdle); a browser that comes after gets "gone".
func TestCloseIfIdle(t *testing.T) {
	s := testServer(t, Options{})
	ss := testView(t, s, "root = Stack([])\n")
	ch := ss.subscribe()
	if ss.closeIfIdle(0) {
		t.Fatal("a view with a browser connected was closed")
	}
	ss.unsubscribe(ch)
	if ss.closeIfIdle(time.Now().Add(-time.Hour).UnixNano()) {
		t.Fatal("gc closed a view seen within its cutoff")
	}
	if !ss.closeIfIdle(0) {
		t.Fatal("an idle view was not closed")
	}
	if ss.subscribe() != nil {
		t.Fatal("a browser connected to a closed view")
	}
	// Eviction at the cap with a browser connecting at the same time never drops its view.
	for round := 0; round < 50; round++ {
		var views []*session
		for i := 0; i < maxViewsPerPage; i++ {
			v, err := s.newSession("p", modeView)
			if err != nil {
				t.Fatal(err)
			}
			views = append(views, v)
		}
		target := views[round%len(views)]
		var got chan push
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); got = target.subscribe() }()
		go func() { defer wg.Done(); s.evictViews("p", 0) }()
		wg.Wait()
		if got != nil && target.ctx.Err() != nil {
			t.Fatalf("round %d: eviction dropped a view a browser had connected to", round)
		}
		for _, v := range views {
			s.dropSession(v)
		}
	}
}

// A wait whose client goes away while its event is being sent does not lose the event: the
// next wait gets it, since the cursor moves only on an acknowledgement.
func TestCancelledWaitKeepsEvent(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", "root = TextContent(\"x\")\n", false)
	// The hook is set before the server starts and put back once it has stopped (handlers read
	// it); pause turns the pause on and off.
	var pause atomic.Bool
	pause.Store(true)
	waitHook = func(stage string) {
		if stage == "before-send" && pause.Load() {
			time.Sleep(300 * time.Millisecond)
		}
	}
	defer func() { waitHook = func(string) {} }()
	hs := httptest.NewServer(s.routes())
	defer hs.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	go func() {
		time.Sleep(50 * time.Millisecond)
		s.events.Append("p", "sess", json.RawMessage(`{"type":"continue_conversation"}`), 1, "h")
	}()
	req, _ := http.NewRequestWithContext(ctx, "GET", hs.URL+"/api/events/p?wait=5s&next=1", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("the first wait was not cut off: %s", b)
	}
	time.Sleep(400 * time.Millisecond)
	pause.Store(false)
	get := func() []LoggedEvent {
		resp, err := http.Get(hs.URL + "/api/events/p?wait=300ms&next=1")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var evs []LoggedEvent
		json.NewDecoder(resp.Body).Decode(&evs)
		return evs
	}
	evs := get()
	if len(evs) != 1 || evs[0].Seq != 1 {
		t.Fatalf("the next wait got %+v, want event 1, which the cut-off wait never printed", evs)
	}
	// Not acknowledged: again. Acknowledged: never again.
	if evs = get(); len(evs) != 1 || evs[0].Seq != 1 {
		t.Fatalf("an unacknowledged event did not come again: %+v", evs)
	}
	resp, err := http.Post(hs.URL+"/api/events/p?ack=1", "", nil)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("ack: %v %v", err, resp)
	}
	resp.Body.Close()
	if evs = get(); len(evs) != 0 {
		t.Fatalf("an acknowledged event came again: %+v", evs)
	}
}

// Another local port (Sec-Fetch-Site: same-site) can't open views of a page from a script or
// a frame; following a link from it still loads the page.
func TestPageRefusesSameSiteLoads(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", "root = Stack([])\n", false)
	for _, c := range []struct {
		site, mode, dest string
		want             int
	}{
		{"same-site", "cors", "empty", http.StatusForbidden},
		{"same-site", "navigate", "iframe", http.StatusForbidden},
		{"same-site", "navigate", "document", http.StatusOK},
		{"same-origin", "cors", "empty", http.StatusOK},
	} {
		r := httptest.NewRequest("GET", "/p/p", nil)
		r.Header.Set("Sec-Fetch-Site", c.site)
		r.Header.Set("Sec-Fetch-Mode", c.mode)
		r.Header.Set("Sec-Fetch-Dest", c.dest)
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("GET /p/p from %s %s %s: %d, want %d", c.site, c.mode, c.dest, w.Code, c.want)
		}
	}
}
