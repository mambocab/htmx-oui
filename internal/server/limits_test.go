package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// What a page reports about itself is bounded: 10 errors per report, 20 distinct errors per
// session, 200 islands, 500 bytes per string.
func TestClientReportLimits(t *testing.T) {
	var c clientReports
	now := time.Now()
	errs := func(prefix string, n int) []ClientError {
		var out []ClientError
		for i := 0; i < n; i++ {
			out = append(out, ClientError{Kind: "error", Message: prefix + itoa(uint64(i))})
		}
		return out
	}
	c.apply(clientReport{Errors: errs("a", 15)}, now)
	if n := c.errorCount(); n != 10 {
		t.Fatalf("one report of 15 errors kept %d, want the first 10", n)
	}
	c.apply(clientReport{Errors: errs("b", 10)}, now)
	c.apply(clientReport{Errors: errs("c", 10)}, now)
	if n := c.errorCount(); n != clientErrorsMax {
		t.Fatalf("%d distinct errors kept, want %d", n, clientErrorsMax)
	}
	if first := c.errors[0].Message; first != "b0" {
		t.Fatalf("the oldest error kept is %q, want b0 (the latest %d)", first, clientErrorsMax)
	}
	// The same error again counts, it doesn't add an entry.
	c.apply(clientReport{Errors: errs("c", 1)}, now)
	if n := c.errorCount(); n != clientErrorsMax || c.errors[10].Count != 2 {
		t.Fatalf("a repeated error: %d kept, count %d", n, c.errors[10].Count)
	}

	long := strings.Repeat("€", 300) // 900 bytes; byte 500 falls inside a character
	is := make([]IslandStatus, 250)
	for i := range is {
		is[i] = IslandStatus{Path: long, Component: "BarChart", Kind: "chart", Status: "mounted"}
	}
	c.apply(clientReport{Errors: []ClientError{{Kind: "error", Message: long, Source: long}}, Islands: &is}, now)
	if len(c.islands) != clientIslandsMax {
		t.Fatalf("%d islands kept, want %d", len(c.islands), clientIslandsMax)
	}
	last := c.errors[len(c.errors)-1]
	for name, s := range map[string]string{"error message": last.Message, "error source": last.Source, "island path": c.islands[0].Path} {
		if len(s) > clientStringMax+len("…") {
			t.Errorf("%s kept at %d bytes, want at most %d", name, len(s), clientStringMax)
		}
		if !utf8.ValidString(s) {
			t.Errorf("%s clipped inside a character: %q", name, s[len(s)-8:])
		}
	}
}

// A session keeps the handler registries of its latest generations only.
func TestOldGenerationsPruned(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Stack([Button(\"0\")])\n")
	for i := 1; i <= 20; i++ {
		ss.setSource("root = Stack([Button(\""+itoa(uint64(i))+"\")])\n", false)
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if len(ss.regByGen) > 9 {
		t.Fatalf("%d generations kept after 21, want at most 9", len(ss.regByGen))
	}
	for g := range ss.regByGen {
		if g+8 < ss.gen {
			t.Errorf("generation %d kept at generation %d", g, ss.gen)
		}
	}
}

// patch writes a file that ends with a newline, and keeps the file's permissions; so does
// stream.
func TestPatchFileShape(t *testing.T) {
	s := liveServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "p.oui")
	os.WriteFile(p, []byte("root = Stack([a])\na = TextContent(\"a\")"), 0o640)
	os.Chmod(p, 0o640)
	if w := serveAPI(s, "POST", "/api/patch/p", "a = TextContent(\"b\")"); w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	b, _ := os.ReadFile(p)
	if !strings.HasSuffix(string(b), "\n") || !strings.Contains(string(b), `"b"`) {
		t.Fatalf("patched file %q: want the edit and a final newline", b)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 {
		t.Fatalf("patch changed the file mode to %v, want 0640", fi.Mode().Perm())
	}
	os.Chmod(p, 0o604)
	if w := serveAPI(s, "POST", "/api/stream/p", "root = Stack([TextContent(\"c\")])\n"); w.Code != 200 {
		t.Fatalf("stream: %d %s", w.Code, w.Body)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o604 {
		t.Fatalf("stream changed the file mode to %v, want 0604", fi.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(s.opts.Dir, ".*.tmp")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// The event log keeps the latest eventMemMax events of a page in memory and reads older ones
// from the file.
func TestEventMemoryWindow(t *testing.T) {
	if eventMemMax != 1000 {
		t.Fatalf("eventMemMax is %d; ADR 0007 says the daemon keeps the latest 1000 events per page in memory", eventMemMax)
	}
	l := newEventLog(t.TempDir())
	for i := 0; i < eventMemMax+5; i++ {
		l.Append("p", "s", json.RawMessage(`{}`), 1, "h")
	}
	l.mu.Lock()
	n, first := len(l.mem["p"]), l.mem["p"][0].Seq
	l.mu.Unlock()
	if n != eventMemMax || first != 6 {
		t.Fatalf("memory holds %d events from seq %d, want %d from 6", n, first, eventMemMax)
	}
	if evs := l.Since("p", 0); len(evs) != eventMemMax+5 || evs[0].Seq != 1 {
		t.Fatalf("Since(0): %d events", len(evs))
	}
}
