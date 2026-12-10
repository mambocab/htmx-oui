package watch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSettledWritesAndTruncation(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "page.oui")
	os.WriteFile(p, []byte("root = Stack([])\n"), 0o644)
	w := New(dir)
	w.Debounce = 20 * time.Millisecond
	w.EmptyGrace = 200 * time.Millisecond
	if got, _ := w.Scan(); len(got) != 1 || got[0].Name != "page" {
		t.Fatalf("scan: %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan Change, 10)
	go w.Run(ctx, out)
	time.Sleep(50 * time.Millisecond)

	// Truncate, then write new content quickly: the empty state must never be reported.
	os.WriteFile(p, nil, 0o644)
	time.Sleep(40 * time.Millisecond)
	os.WriteFile(p, []byte("root = Stack([a])\n"), 0o644)
	select {
	case c := <-out:
		if string(c.Content) != "root = Stack([a])\n" {
			t.Fatalf("got %q", c.Content)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no change")
	}

	// Atomic rename from a temp file is seen.
	tmp := filepath.Join(dir, ".page.oui.tmp")
	os.WriteFile(tmp, []byte("root = Stack([b])\n"), 0o644)
	os.Rename(tmp, p)
	select {
	case c := <-out:
		if string(c.Content) != "root = Stack([b])\n" {
			t.Fatalf("got %q", c.Content)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no change after rename")
	}

	os.Remove(p)
	select {
	case c := <-out:
		if !c.Removed {
			t.Fatalf("want removed, got %+v", c)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no removal")
	}
}

// A file deleted and written again within EmptyGrace is reported as the new content, never as
// removed.
func TestDeleteThenRewrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "page.oui")
	os.WriteFile(p, []byte("root = Stack([])\n"), 0o644)
	w := New(dir)
	w.Debounce = 20 * time.Millisecond
	w.EmptyGrace = 300 * time.Millisecond
	w.Scan()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan Change, 10)
	go w.Run(ctx, out)
	time.Sleep(50 * time.Millisecond)

	os.Remove(p)
	time.Sleep(100 * time.Millisecond)
	os.WriteFile(p, []byte("root = Stack([a])\n"), 0o644)
	select {
	case c := <-out:
		if c.Removed || string(c.Content) != "root = Stack([a])\n" {
			t.Fatalf("got %+v", c)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no change")
	}
}

// A file that changes and changes back within the debounce is reported again in its first
// state: the reader may have moved on from it by other means.
func TestSameStateReportedAgain(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "page.oui")
	os.WriteFile(p, []byte("root = Stack([])\n"), 0o644)
	w := New(dir)
	w.Debounce = 50 * time.Millisecond
	w.Scan()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan Change, 10)
	go w.Run(ctx, out)
	time.Sleep(50 * time.Millisecond)
	os.WriteFile(p, []byte("root = Stack([a])\n"), 0o644)
	os.WriteFile(p, []byte("root = Stack([])\n"), 0o644)
	select {
	case c := <-out:
		if string(c.Content) != "root = Stack([])\n" {
			t.Fatalf("got %q", c.Content)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the file written back to its reported state was not reported")
	}
}

// A settle whose timer fired before a newer file event (its goroutine not yet run, as under
// load) stands down for the settle that event schedules: one report, not two. FileSync.tla
// has one settle at a time; two could report the same state twice, or an older state after
// a newer one.
func TestStaleSettleStandsDown(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "page.oui")
	os.WriteFile(p, []byte("root = Stack([])\n"), 0o644)
	w := New(dir)
	w.Debounce = 3 * time.Millisecond
	w.Scan()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan Change, 10)
	os.WriteFile(p, []byte("root = Stack([a])\n"), 0o644)
	w.schedule(ctx, "page", p, time.Hour, out) // an earlier event: its timer...
	w.mu.Lock()
	stale := w.gen["page"]
	w.mu.Unlock()
	w.schedule(ctx, "page", p, w.Debounce, out) // ...had fired when this event came
	w.settle(ctx, "page", p, stale, out)
	select {
	case c := <-out:
		if string(c.Content) != "root = Stack([a])\n" {
			t.Fatalf("got %q", c.Content)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the write was not reported")
	}
	select {
	case c := <-out:
		t.Fatalf("reported twice: %q", c.Content)
	case <-time.After(200 * time.Millisecond):
	}
}
