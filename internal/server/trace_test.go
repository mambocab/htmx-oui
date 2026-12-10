package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// tracing gives s a tracer writing to the returned buffer (as HTMX_OUI_TRACE does).
func tracing(s *Server) *bytes.Buffer {
	var b bytes.Buffer
	s.tr = &tracer{w: &b, run: "test"}
	s.events.tr = s.tr
	return &b
}

func traceSteps(t *testing.T, b *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("trace line %q is not JSON: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

// The trace log has the steps of a setPage, a new view and an event, with hashes, not the
// program's text.
func TestTraceLogsStepsNotText(t *testing.T) {
	s := testServer(t, Options{})
	b := tracing(s)
	src := `root = Card([TextContent("secret-words")])`
	ss := testView(t, s, src)
	ss.handle("nope", "click", ss.gen, nil, nil)
	if strings.Contains(b.String(), "secret-words") {
		t.Fatalf("the trace log has the program's text:\n%s", b.String())
	}
	var got []string
	for _, m := range traceSteps(t, b) {
		if m["run"] != "test" {
			t.Errorf("line without the run id: %v", m)
		}
		got = append(got, m["e"].(string))
	}
	for _, want := range []string{"fs.setpage", "fs.views", "ss.new", "ss.init", "ss.handle"} {
		found := false
		for _, e := range got {
			found = found || e == want
		}
		if !found {
			t.Errorf("no %s step in the trace log; steps: %v", want, got)
		}
	}
}

// With tracing off (the default), the page has no trace flag and there is no /trace route.
// With it on, the page has the flag and /trace logs a browser step of a view this daemon has,
// with the view's credential only.
func TestTraceRouteAndPageFlag(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", `root = Card([TextContent("hi")])`, false)
	get := func(h http.Handler) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/p/p", nil))
		return w.Body.String()
	}
	off := s.routes()
	if strings.Contains(get(off), "data-oui-trace") {
		t.Fatal("the page has data-oui-trace with tracing off")
	}
	w := httptest.NewRecorder()
	off.ServeHTTP(w, httptest.NewRequest("POST", "/trace", strings.NewReader(`{"e":"load"}`)))
	if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /trace with tracing off: status %d, want no such route", w.Code)
	}

	b := tracing(s)
	on := s.routes()
	if !strings.Contains(get(on), `data-oui-trace=""`) {
		t.Fatal("the page has no data-oui-trace with tracing on")
	}
	var ss *session
	s.mu.Lock()
	for _, x := range s.sessions {
		if x.mode == modeView {
			ss = x
		}
	}
	s.mu.Unlock()
	if ss == nil {
		t.Fatal("the page load made no view")
	}
	post := func(token string) {
		r := httptest.NewRequest("POST", "/trace", strings.NewReader(`{"e":"load","ver":1,"view":"forged"}`))
		r.Header.Set("X-Oui-Session", ss.id)
		r.Header.Set("X-Oui-Token", token)
		on.ServeHTTP(httptest.NewRecorder(), r)
	}
	post("wrong")
	post(ss.cred)
	var loads []map[string]any
	for _, m := range traceSteps(t, b) {
		if m["e"] == "b.load" {
			loads = append(loads, m)
		}
	}
	if len(loads) != 1 {
		t.Fatalf("b.load logged %d times, want once (only with the view's credential)", len(loads))
	}
	if loads[0]["view"] != ss.id || loads[0]["page"] != "p" {
		t.Errorf("b.load names view %v page %v, want %s and p", loads[0]["view"], loads[0]["page"], ss.id)
	}
}
