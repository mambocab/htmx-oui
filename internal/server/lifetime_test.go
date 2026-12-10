package server

import (
	"testing"
	"time"
)

// newViews makes n views of page p with no browser connected.
func newViews(t *testing.T, s *Server, n int) []*session {
	t.Helper()
	var out []*session
	for i := 0; i < n; i++ {
		ss, err := s.newSession("p", modeView)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.dropSession(ss) })
		out = append(out, ss)
	}
	return out
}

func alive(s *Server, ss *session) bool { return s.session(ss.id) != nil && ss.ctx.Err() == nil }

// The idle collector closes views with no browser that were last seen before the cutoff, and
// keeps a view with a browser connected however long ago it was seen.
func TestIdleViewsDropped(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", "root = Stack([TextContent(\"x\")])\n", false)
	vs := newViews(t, s, 3)
	old, connected, recent := vs[0], vs[1], vs[2]
	ch := connected.subscribe()
	defer connected.unsubscribe(ch)
	now := time.Now().UnixNano()
	old.lastSeen.Store(now - int64(time.Hour))
	connected.lastSeen.Store(now - int64(time.Hour))
	recent.lastSeen.Store(now)
	s.dropIdle(now - int64(time.Minute))
	if alive(s, old) {
		t.Error("an idle view last seen an hour ago was kept")
	}
	if !alive(s, connected) {
		t.Error("a view with a browser connected was dropped")
	}
	if !alive(s, recent) {
		t.Error("a view seen just now was dropped")
	}
	if connected.subscribe() == nil {
		t.Error("the connected view was closed for new browsers")
	}
}

// A page whose // lib: line changes drops its views (they hold the old library; the browser
// reloads into a new view); a change that keeps the library keeps them.
func TestLibraryChangeDropsViews(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Stack([TextContent(\"one\")])\n")
	s.setPage("p", "root = Stack([TextContent(\"two\")])\n", false)
	if !alive(s, ss) {
		t.Fatal("a program change in the same library dropped the view")
	}
	s.setPage("p", "// lib: chat\nroot = Stack([TextContent(\"three\")])\n", false)
	if alive(s, ss) {
		t.Fatal("the view outlived a change of library")
	}
	nv, err := s.newSession("p", modeView)
	if err != nil {
		t.Fatal(err)
	}
	defer s.dropSession(nv)
	if nv.lib.Name != "chat" {
		t.Fatalf("a new view uses library %s, want chat", nv.lib.Name)
	}
}

// A new view beyond maxViewsPerPage closes the least recently seen view with no browser
// connected: not a more recent one, and not an older one with a browser.
func TestEvictsLeastRecentlySeen(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", "root = Stack([TextContent(\"x\")])\n", false)
	vs := newViews(t, s, maxViewsPerPage)
	base := time.Now().UnixNano() - int64(time.Hour)
	// lastSeen in a mixed order (7 and 16 are coprime): view i was seen at rank (7*i)%16.
	rank := map[*session]int{}
	for i, ss := range vs {
		r := (7 * i) % maxViewsPerPage
		rank[ss] = r
		ss.lastSeen.Store(base + int64(r)*int64(time.Second))
	}
	byRank := map[int]*session{}
	for ss, r := range rank {
		byRank[r] = ss
	}
	// The oldest one has a browser: it stays, and the next oldest goes.
	ch := byRank[0].subscribe()
	defer byRank[0].unsubscribe(ch)
	byRank[0].lastSeen.Store(base)
	s.evictViews("p", 0)
	for r := 0; r < maxViewsPerPage; r++ {
		want := r != 1
		if got := alive(s, byRank[r]); got != want {
			t.Errorf("view seen at rank %d (0 oldest; rank 0 connected): alive %v, want %v", r, got, want)
		}
	}
	// Below the cap nothing is evicted.
	s.evictViews("p", 0)
	if n := len(s.pageSessions("p")); n != maxViewsPerPage-1 {
		t.Errorf("%d views after a second eviction below the cap, want %d", n, maxViewsPerPage-1)
	}
}
