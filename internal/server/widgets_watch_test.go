package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const gaugeJSON = `{"description": "A gauge", "props": {"type": "object", "properties": {"value": {"type": "number"}}, "required": ["value"]}}`

// An edit in any widgets dir is loaded without a restart (ADR 0010): the library, the prompt
// and the served scripts follow it, and open pages are told to load again. An edit that
// doesn't load (bad JSON, a widget two dirs declare) keeps the widgets loaded before and shows
// as widgetsError in status.
func TestWidgetsDirReload(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	writeIn := func(dir, rel, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, content string) { t.Helper(); writeIn(first, rel, content) }
	write("widgets/Gauge.json", gaugeJSON)
	write("widgets/Gauge.js", `OUI.widget("Gauge", {mount() {}}) // v1`)
	s := liveServer(t, Options{WidgetDirs: []string{first, second}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.watchWidgets(ctx, 10*time.Millisecond)
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	status := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/status/p", nil)
		r.SetPathValue("name", "p")
		s.apiStatus(w, r)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	ss := testView(t, s, "root = Stack([Gauge(1), Dial(2)])\n")
	if !strings.Contains(ss.html, `data-oui-widget="Gauge"`) || strings.Contains(ss.html, `data-oui-widget="Dial"`) {
		t.Fatalf("first render: %s", ss.html)
	}
	// The open page's stream ends with "reload" when the dir is loaded again.
	stream := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.handleSSE(stream, httptest.NewRequest("GET", "/sse?s="+ss.id+"&t="+ss.cred, nil))
		close(done)
	}()

	// A new widget in the second dir and an edited script in the first.
	writeIn(second, "widgets/Dial.json", strings.Replace(gaugeJSON, "A gauge", "A dial", 1))
	writeIn(second, "widgets/Dial.js", `OUI.widget("Dial", {mount() {}})`)
	write("widgets/Gauge.js", `OUI.widget("Gauge", {mount() {}}) // v2`)
	until("the new widget was not loaded", func() bool {
		_, ok := s.Widgets().File("widgets/Dial.js")
		return ok
	})
	if b, _ := s.Widgets().File("widgets/Gauge.js"); !strings.HasSuffix(string(b), "// v2") {
		t.Fatalf("Gauge.js is still %s", b)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the open view was not closed")
	}
	if !strings.HasSuffix(stream.Body.String(), "event: reload\ndata: \n\n") {
		t.Fatalf("the stream did not end with reload: %q", stream.Body.String())
	}
	if s.session(ss.id) != nil {
		t.Fatal("the old view is still there")
	}
	ss2, err := s.newSession("p", modeView)
	if err != nil {
		t.Fatal(err)
	}
	defer s.dropSession(ss2)
	if !strings.Contains(ss2.html, `data-oui-widget="Dial"`) {
		t.Fatalf("a new view doesn't draw Dial: %s", ss2.html)
	}
	if st := status(); st["widgetsError"] != nil {
		t.Fatalf("widgetsError after a good load: %v", st["widgetsError"])
	}

	// A broken edit: reported, and the loaded widgets stay.
	writeIn(second, "widgets/Dial.json", `{"description": `)
	until("the broken edit was not reported", func() bool { return s.widgetsError() != "" })
	st := status()
	if msg, _ := st["widgetsError"].(string); !strings.Contains(msg, "Dial.json") || st["ok"] != false {
		t.Fatalf("status: ok %v, widgetsError %v", st["ok"], st["widgetsError"])
	}
	if s.session(ss2.id) == nil {
		t.Fatal("a load that failed closed the view")
	}
	if _, ok := s.Widgets().File("widgets/Dial.js"); !ok {
		t.Fatal("a load that failed dropped the loaded widgets")
	}

	// Fixed.
	writeIn(second, "widgets/Dial.json", strings.Replace(gaugeJSON, "A gauge", "A dial, again", 1))
	until("the fix was not loaded", func() bool { return s.widgetsError() == "" })
	if p, err := s.Widgets().PromptWithTools("default", s.text, nil); err != nil || !strings.Contains(p, "A dial, again") {
		t.Fatalf("prompt lacks the edited description (%v)", err)
	}

	// The first dir declares Dial too: an error naming both files, and the loaded widgets stay.
	write("widgets/Dial.json", gaugeJSON)
	write("widgets/Dial.js", `OUI.widget("Dial", {mount() {}})`)
	until("the duplicate widget was not reported", func() bool { return s.widgetsError() != "" })
	if msg := s.widgetsError(); !strings.Contains(msg, filepath.Join(first, "widgets", "Dial.json")) || !strings.Contains(msg, filepath.Join(second, "widgets", "Dial.json")) {
		t.Fatalf("widgetsError %q does not name both Dial.json files", msg)
	}
	if p, _ := s.Widgets().PromptWithTools("default", s.text, nil); !strings.Contains(p, "A dial, again") {
		t.Fatal("a load that failed replaced the loaded widgets")
	}
}

// Two widgets dirs declaring the same widget: the daemon doesn't start, and says which files.
func TestDuplicateWidgetRefusesToStart(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for _, d := range []string{a, b} {
		os.MkdirAll(filepath.Join(d, "widgets"), 0o755)
		os.WriteFile(filepath.Join(d, "widgets", "Gauge.json"), []byte(gaugeJSON), 0o644)
		os.WriteFile(filepath.Join(d, "widgets", "Gauge.js"), []byte(`OUI.widget("Gauge", {mount() {}})`), 0o644)
	}
	_, err := New(Options{Dir: t.TempDir(), WidgetDirs: []string{a, b}, Static: true, Logf: func(string, ...any) {}})
	if err == nil || !strings.Contains(err.Error(), filepath.Join(a, "widgets", "Gauge.json")) || !strings.Contains(err.Error(), filepath.Join(b, "widgets", "Gauge.json")) {
		t.Fatalf("got %v, want an error naming both Gauge.json files", err)
	}
}
