package server

import (
	"bytes"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mambocab/htmx-oui/internal/dom"
	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/render"
)

func testServer(t *testing.T, opts Options) *Server {
	t.Helper()
	if opts.Dir == "" {
		opts.Dir = t.TempDir()
	}
	opts.Static = true
	opts.Logf = func(string, ...any) {}
	s, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// testSession returns a view of page p with a browser connected.
func testSession(t *testing.T, s *Server, src string) *session {
	t.Helper()
	ss := testView(t, s, src)
	ch := ss.subscribe()
	t.Cleanup(func() { ss.unsubscribe(ch) })
	// As handleSSE does: apply what changed before the browser connected (a query result that
	// landed before subscribe was not rendered by the session's loop).
	ss.mu.Lock()
	ss.syncLocked()
	ss.mu.Unlock()
	return ss
}

// testView returns a view of page p with no browser connected (a GET of the page).
func testView(t *testing.T, s *Server, src string) *session {
	t.Helper()
	s.setPage("p", src, false)
	ss, err := s.newSession("p", modeView)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.dropSession(ss) })
	return ss
}

var hxValsRE = regexp.MustCompile(`hx-vals="([^"]*)"`)

// handlerIDs returns the handler ids bound in a render, in document order.
func handlerIDs(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	for _, m := range hxValsRE.FindAllStringSubmatch(body, -1) {
		var v struct{ H string }
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v.H)
	}
	return out
}

func eventsOf(s *Server) []LoggedEvent {
	evs := s.events.Since("p", 0)
	return evs
}

// A click rendered from an older source generation must not fire whatever handler sits at
// its path now; a click from the current generation does, and its event names the generation
// and source hash.
func TestStaleClickDropped(t *testing.T) {
	s := testServer(t, Options{})
	approve := "root = Stack([b])\nb = Button(\"Approve\", Action([@ToAssistant(\"approved\")]))\n"
	ss := testSession(t, s, approve)
	ids := handlerIDs(t, ss.html)
	if len(ids) != 1 {
		t.Fatalf("handlers: %v", ids)
	}
	gen1 := ss.gen

	// The same text again is not a new generation.
	ss.setSource(approve, false)
	if ss.gen != gen1 {
		t.Fatalf("identical source bumped the generation: %d -> %d", gen1, ss.gen)
	}

	// The agent replaces the button at the same path.
	reject := "root = Stack([b])\nb = Button(\"Reject\", Action([@ToAssistant(\"rejected\")]))\n"
	ss.setSource(reject, false)
	if ss.gen != gen1+1 {
		t.Fatalf("gen = %d, want %d", ss.gen, gen1+1)
	}
	if got := handlerIDs(t, ss.html); len(got) != 1 || got[0] != ids[0] {
		t.Fatalf("the new button should sit at the same handler id: %v vs %v", got, ids)
	}
	verBefore := ss.version
	body, ver, gen, _ := ss.handle(ids[0], "click", gen1, nil, nil)
	if n := len(eventsOf(s)); n != 0 {
		t.Fatalf("stale click logged %d events", n)
	}
	if ver != verBefore || gen != ss.gen || !strings.Contains(body, "Reject") {
		t.Fatalf("stale click should answer with the current render: ver %d (cur %d) gen %d", ver, verBefore, gen)
	}

	// A click from the current generation runs.
	ss.handle(ids[0], "click", ss.gen, nil, nil)
	evs := eventsOf(s)
	if len(evs) != 1 || !strings.Contains(string(evs[0].Event), "rejected") {
		t.Fatalf("events: %+v", evs)
	}
	if evs[0].Gen != ss.gen || evs[0].SourceHash != sourceHash(reject) || len(evs[0].SourceHash) != 12 {
		t.Fatalf("event stamp: gen %d hash %q, want %d %q", evs[0].Gen, evs[0].SourceHash, ss.gen, sourceHash(reject))
	}
	// A click that names no generation (0) is dropped.
	ss.handle(ids[0], "click", 0, nil, nil)
	if n := len(eventsOf(s)); n != 1 {
		t.Fatalf("click without generation: %d events", n)
	}
}

// A field edit from an older generation applies while the field at its path is the same
// field; once the component there is another one, the edit is dropped.
func TestStaleFieldEdit(t *testing.T) {
	s := testServer(t, Options{})
	v1 := "root = Form(\"f\", btns, [FormControl(\"Name\", Input(\"name\", \"Your name\"))])\nbtns = Buttons([Button(\"Send\")])\n"
	ss := testSession(t, s, v1)
	var input string
	for _, id := range handlerIDs(t, ss.html) {
		if strings.Contains(id, "field") {
			input = id
		}
	}
	if input == "" {
		t.Fatalf("no field handler in %s", ss.html)
	}
	gen1 := ss.gen
	// Another statement changes; the field stays.
	ss.setSource(strings.Replace(v1, `"Send"`, `"Submit"`, 1), false)
	ss.handle(input, "input", gen1, "Ada", nil)
	if v, _ := ss.rt.FieldValue("f", "name"); v != "Ada" {
		t.Fatalf("same field, old generation: value %v, want Ada", v)
	}
	gen2 := ss.gen
	// The field at that path is now a different one (another name): drop.
	ss.setSource(strings.Replace(v1, `Input("name"`, `Input("email"`, 1), false)
	ss.handle(input, "input", gen2, "x@y", nil)
	if v, _ := ss.rt.FieldValue("f", "email"); v != nil {
		t.Fatalf("edit for a replaced field applied: email = %v", v)
	}
}

// The browser can only set UI keys the current render issued.
func TestUIKeysMustBeIssued(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Stack([tabs])\ntabs = Tabs([TabItem(\"a\", \"A\", [CardHeader(\"A\")]), TabItem(\"b\", \"B\", [CardHeader(\"B\")])])\n")
	key := regexp.MustCompile(`data-oui-key="([^"]+)"`).FindStringSubmatch(ss.html)
	if key == nil {
		t.Fatal("no tab key")
	}
	k := html.UnescapeString(key[1])
	ss.handle("", "ui", ss.gen, nil, map[string]string{k: "b", "evil#key": "x", "r.nope#tab": "y"})
	if ss.ui[k] != "b" {
		t.Fatalf("issued key not set: %v", ss.ui)
	}
	if _, ok := ss.ui["evil#key"]; ok {
		t.Fatal("arbitrary key accepted")
	}
	if _, ok := ss.ui["r.nope#tab"]; ok {
		t.Fatal("unissued key accepted")
	}
	if !strings.Contains(ss.html, `aria-selected="true" aria-controls="`) || !regexp.MustCompile(`data-state="active"[^>]*data-oui-value="b"`).MatchString(ss.html) {
		t.Fatalf("tab b not selected")
	}
}

// UI state lives as long as the component that owns it: removing a widget and adding it back
// starts it fresh (a React remount), and a different component at the same path gets a new
// instance (data-oui-inst changes, so the browser replaces the node).
func TestUIStateSweep(t *testing.T) {
	s := testServer(t, Options{})
	tabs := "tabs = Tabs([TabItem(\"a\", \"A\", [CardHeader(\"A\")]), TabItem(\"b\", \"B\", [CardHeader(\"B\")])])\n"
	with := "root = Stack([tabs])\n" + tabs
	ss := testSession(t, s, with)
	k := html.UnescapeString(regexp.MustCompile(`data-oui-key="([^"]+)"`).FindStringSubmatch(ss.html)[1])
	inst := regexp.MustCompile(`data-oui-inst="(\d+)"`)
	inst1 := inst.FindStringSubmatch(ss.html)
	if inst1 == nil {
		t.Fatal("no data-oui-inst on the Tabs root")
	}
	ss.handle("", "ui", ss.gen, nil, map[string]string{k: "b"})
	if ss.ui[k] != "b" {
		t.Fatal("ui not set")
	}
	n := len(ss.ui)

	// Unrelated re-renders keep it.
	ss.setSource(with+"x = 1\n", false)
	if ss.ui[k] != "b" || inst.FindStringSubmatch(ss.html)[1] != inst1[1] {
		t.Fatal("state or instance lost on an unrelated edit")
	}

	// Removed: its keys go.
	ss.setSource("root = Stack([CardHeader(\"none\")])\n"+tabs, false)
	if _, ok := ss.ui[k]; ok {
		t.Fatalf("ui key of a removed Tabs kept: %v", ss.ui)
	}
	if len(ss.ui) >= n {
		t.Fatalf("ui state not swept: %d keys", len(ss.ui))
	}
	// Re-added: fresh (first tab), new instance.
	ss.setSource(with, false)
	if ss.ui[k] != "a" {
		t.Fatalf("re-added Tabs kept old state: %q", ss.ui[k])
	}
	if inst2 := inst.FindStringSubmatch(ss.html); inst2 == nil || inst2[1] == inst1[1] {
		t.Fatalf("re-added Tabs has the same instance %v", inst2)
	}

	// A different component type at the same path drops the state before it renders.
	ss.handle("", "ui", ss.gen, nil, map[string]string{k: "b"})
	ss.setSource("root = Stack([tabs])\ntabs = Accordion([AccordionItem(\"a\", \"A\", [CardHeader(\"A\")])])\n", false)
	if _, ok := ss.ui[k]; ok {
		t.Fatal("tab state survived a type change at its path")
	}
}

// Render errors (a text leaf whose JS fails) reach /api/status with the component and
// statement; client reports go to their own section.
func TestStatusRenderAndClientSections(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Stack([c])\nc = Card([CardHeader(\"x\")])\n")
	ss.mu.Lock()
	ss.renderErrs = nil
	ss.mu.Unlock()
	h := s.routes()

	post := func(body string) int {
		req := httptest.NewRequest("POST", "/client-error", strings.NewReader(body))
		req.Header.Set("X-Oui-Session", ss.id)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	if c := post(`{"errors":[{"kind":"error","message":"boom","source":"/assets/js/charts.js:1:2"}],"islands":[{"path":"r.c.ch","kind":"chart","component":"BarChart","status":"mounted","width":0,"height":0}]}`); c != http.StatusNoContent {
		t.Fatalf("report: %d", c)
	}
	post(`{"errors":[{"kind":"error","message":"boom","source":"/assets/js/charts.js:1:2"}]}`)
	if c := post(strings.Repeat("x", clientBodyMax+10)); c != http.StatusRequestEntityTooLarge && c != http.StatusBadRequest {
		t.Fatalf("oversized report: %d", c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/status/p", nil))
	var st struct {
		Gen        uint64
		SourceHash string
		Render     struct{ Errors []json.RawMessage }
		Client     struct {
			Errors  []ClientError
			Islands []IslandStatus
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err, w.Body.String())
	}
	if st.Gen != ss.gen || st.SourceHash == "" {
		t.Fatalf("status gen/hash: %s", w.Body.String())
	}
	if len(st.Client.Errors) != 1 || st.Client.Errors[0].Count != 2 || st.Client.Errors[0].Message != "boom" {
		t.Fatalf("client errors: %+v", st.Client.Errors)
	}
	if len(st.Client.Islands) != 1 || st.Client.Islands[0].Width != 0 || st.Client.Islands[0].Component != "BarChart" {
		t.Fatalf("islands: %+v", st.Client.Islands)
	}

	// Rate limit.
	limited := false
	for i := 0; i < clientReportsRate+5; i++ {
		if post(`{"errors":[]}`) == http.StatusTooManyRequests {
			limited = true
		}
	}
	if !limited {
		t.Fatal("reports are not rate-limited")
	}
	// Unknown session: ignored.
	req := httptest.NewRequest("POST", "/client-error", strings.NewReader(`{}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("no session: %d", w.Code)
	}
}

// A render error inside a component shows in the status "render" section.
func TestStatusRenderErrors(t *testing.T) {
	s := testServer(t, Options{})
	s.renderLibs["default"].Register("CardHeader", func(c *render.Ctx, el *lang.Element) dom.Node { panic("kaputt") })
	ss := testSession(t, s, "root = Stack([c])\nc = Card([h])\nh = CardHeader(\"x\")\n")
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest("GET", "/api/status/p", nil))
	body := w.Body.String()
	if !strings.Contains(body, `"render-error"`) || !strings.Contains(body, `"component": "CardHeader"`) || !strings.Contains(body, `"statementId": "h"`) || !strings.Contains(body, "kaputt") {
		t.Fatalf("status: %s", body)
	}
	_ = ss
}

// A slow mutation runs without the session lock: the page can still be pushed to, and status
// and state answer, while the tool call is in progress.
func TestToolCallsDoNotHoldSessionLock(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "tools"), 0o755)
	os.WriteFile(filepath.Join(dir, "tools", "slow"), []byte("#!/bin/sh\nsleep 1\necho '{\"ok\": true}'\n"), 0o755)
	s := testServer(t, Options{Dir: dir, AllowExecTools: true})
	ss := testSession(t, s, "root = Stack([b])\nm = Mutation(\"slow\", {})\nb = Button(\"Go\", Action([@Run(m), @ToAssistant(\"done\")]))\n")
	ss.arm() // as the page's own script does with its first request
	id := handlerIDs(t, ss.html)[0]
	done := make(chan struct{})
	go func() {
		ss.handle(id, "click", ss.gen, nil, nil)
		close(done)
	}()
	time.Sleep(300 * time.Millisecond)
	locked := make(chan bool, 1)
	go func() {
		ss.mu.Lock()
		ss.mu.Unlock()
		locked <- true
	}()
	select {
	case <-locked:
	case <-done:
		t.Fatal("the click finished before the lock was tried (tool too fast?)")
	case <-time.After(500 * time.Millisecond):
		t.Fatal("session lock held during the tool call")
	}
	<-done
	evs := eventsOf(s)
	if len(evs) != 1 || !bytes.Contains(evs[0].Event, []byte("done")) {
		t.Fatalf("events after the mutation: %+v", evs)
	}
}

func TestCodeLanguages(t *testing.T) {
	src := "root = Stack([a, b])\na = TextContent(\"x\\n```python\\nprint(1)\\n```\\n``` Go\\n```\")\nb = CodeBlock(\"rust\", \"fn main(){}\")\n"
	got := strings.Join(codeLanguages(src), ",")
	if got != "python,go,rust" {
		t.Fatalf("languages: %q", got)
	}
}

// Content of an inactive tab is unmounted: switching away and back starts its widgets over
// (React remount), without layMount generations.
func TestTabContentRemounts(t *testing.T) {
	s := testServer(t, Options{})
	ss := testSession(t, s, "root = Stack([outer])\nouter = Tabs([TabItem(\"a\", \"A\", [inner]), TabItem(\"b\", \"B\", [CardHeader(\"B\")])])\ninner = Tabs([TabItem(\"x\", \"X\", [CardHeader(\"x\")]), TabItem(\"y\", \"Y\", [CardHeader(\"y\")])])\n")
	keys := regexp.MustCompile(`data-oui-key="([^"]+)"`).FindAllStringSubmatch(ss.html, -1)
	if len(keys) != 2 {
		t.Fatalf("keys: %v", keys)
	}
	outerK, innerK := html.UnescapeString(keys[0][1]), html.UnescapeString(keys[1][1])
	ss.handle("", "ui", ss.gen, nil, map[string]string{innerK: "y"})
	if ss.ui[innerK] != "y" {
		t.Fatal("inner tab not set")
	}
	ss.handle("", "ui", ss.gen, nil, map[string]string{outerK: "b"})
	if _, ok := ss.ui[innerK]; ok {
		t.Fatal("inner Tabs state kept while unmounted")
	}
	// The inner key is not issued while its Tabs is unmounted.
	ss.handle("", "ui", ss.gen, nil, map[string]string{innerK: "y"})
	if _, ok := ss.ui[innerK]; ok {
		t.Fatal("key of an unmounted component accepted")
	}
	ss.handle("", "ui", ss.gen, nil, map[string]string{outerK: "a"})
	if ss.ui[innerK] != "x" {
		t.Fatalf("inner Tabs after remount: %q, want x", ss.ui[innerK])
	}
}

// A view with no browser connected is not rendered on a program change; it catches up when a
// browser connects. Setting the program a page already has renders nothing.
func TestUnconnectedViewDefersRender(t *testing.T) {
	s := testServer(t, Options{})
	ss := testView(t, s, "root = Stack([TextContent(\"one\")])\n")
	ver := ss.version
	s.setPage("p", "root = Stack([TextContent(\"two\")])\n", false)
	if ss.version != ver || strings.Contains(ss.html, "two") {
		t.Fatal("a view with no browser was rendered on change")
	}
	ch := ss.subscribe()
	defer ss.unsubscribe(ch)
	ss.mu.Lock()
	ss.syncLocked()
	html, gen := ss.html, ss.gen
	ss.mu.Unlock()
	if !strings.Contains(html, "two") || gen != 2 {
		t.Fatalf("after connecting: gen %d %s", gen, html)
	}
	ver = ss.version
	s.setPage("p", "root = Stack([TextContent(\"two\")])\n", false)
	if ss.version != ver {
		t.Fatal("the same program rendered again")
	}
}

// Status and state read a view with a browser connected over a more recent one without.
func TestLiveSessionPrefersConnected(t *testing.T) {
	s := testServer(t, Options{})
	connected := testSession(t, s, "root = Stack([TextContent(\"x\")])\n")
	time.Sleep(time.Millisecond)
	idle, err := s.newSession("p", modeView)
	if err != nil {
		t.Fatal(err)
	}
	defer s.dropSession(idle)
	got, probe, _ := s.liveSession("p", false)
	if probe || got != connected {
		t.Fatalf("picked %v (probe %v), want the connected view", got.id, probe)
	}
	if n := s.connectedViews("p"); n != 1 {
		t.Fatalf("connected views: %d", n)
	}
}

// Views beyond maxViewsPerPage close the least recently seen unconnected ones; a page load
// from another site's page is refused.
func TestViewsPerPageCapped(t *testing.T) {
	s := testServer(t, Options{})
	s.setPage("p", "root = Stack([TextContent(\"x\")])\n", false)
	for i := 0; i < maxViewsPerPage+5; i++ {
		if w := serveAPI(s, "GET", "/p/p", ""); w.Code != 200 {
			t.Fatalf("load %d: %d", i, w.Code)
		}
	}
	if n := len(s.pageSessions("p")); n != maxViewsPerPage {
		t.Fatalf("%d views kept, want %d", n, maxViewsPerPage)
	}
	for _, ss := range s.pageSessions("p") {
		s.dropSession(ss)
	}
	req := httptest.NewRequest("GET", "/p/p", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Sec-Fetch-Mode", "no-cors")
	req.Header.Set("Sec-Fetch-Dest", "image")
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || len(s.pageSessions("p")) != 0 {
		t.Fatalf("cross-site load: %d, %d views", w.Code, len(s.pageSessions("p")))
	}
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "document")
	w = httptest.NewRecorder()
	s.routes().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("following a link from another site: %d", w.Code)
	}
}
