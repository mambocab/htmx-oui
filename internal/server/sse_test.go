package server

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// A page whose session the server no longer has gets one "gone" event on /sse (oui.js reloads
// it for a fresh session) instead of an error the browser would retry forever.
func TestSSEUnknownSession(t *testing.T) {
	s := testServer(t, Options{})
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest("GET", "/sse?s=nosuch", nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, content type %q", w.Code, w.Header().Get("Content-Type"))
	}
	if got, want := w.Body.String(), "retry: 10000\nevent: gone\ndata: \n\n"; got != want {
		t.Fatalf("body %q, want %q", got, want)
	}
}

// SSE ends a line at CR LF, CR or LF, so each becomes a data line: a CR in a render must not
// cut the rest of the line off.
func TestWriteSSELineEnds(t *testing.T) {
	var b strings.Builder
	writeSSE(&b, push{version: 3, gen: 2, event: "render", data: "a\rb\r\nc\nd"})
	if got, want := b.String(), "id: 3:2\nevent: render\ndata: a\ndata: b\ndata: c\ndata: d\n\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A subscriber that reads slowly skips renders but always gets the latest one.
func TestPushKeepsLatest(t *testing.T) {
	s := testServer(t, Options{})
	ss := testView(t, s, "root = Stack([TextContent(\"0\")])\n")
	ch := ss.subscribe()
	defer ss.unsubscribe(ch)
	for i := 1; i <= 20; i++ {
		ss.setSource(fmt.Sprintf("root = Stack([TextContent(\"v%d\")])\n", i), false)
	}
	p := <-ch
	if !strings.Contains(p.data, "v20") || p.version != ss.version {
		t.Fatalf("got version %d (%q), want the latest %d", p.version, p.data, ss.version)
	}
	select {
	case p := <-ch:
		t.Fatalf("a second render was queued: %d", p.version)
	default:
	}
}
