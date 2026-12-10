package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// toolFixture makes DIR/tools with a JSON tool and executable tools; each executable touches
// DIR/ran-NAME when it runs. It returns DIR.
func toolFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tools := filepath.Join(dir, "tools")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := func(p, name string) {
		t.Helper()
		script := "#!/bin/sh\ntouch '" + filepath.Join(dir, "ran-"+name) + "'\necho '{\"ran\": \"" + name + "\"}'\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe(filepath.Join(tools, "run"), "run")
	exe(filepath.Join(tools, ".hidden"), "hidden")
	exe(filepath.Join(tools, `a\b`), "backslash")
	exe(filepath.Join(dir, "outside"), "outside") // tools/../outside
	os.MkdirAll(filepath.Join(tools, "sub"), 0o755)
	exe(filepath.Join(tools, "sub", "x"), "sub")
	os.WriteFile(filepath.Join(dir, "secret.json"), []byte(`{"secret": true}`), 0o644)
	os.WriteFile(filepath.Join(tools, ".hidden.json"), []byte(`{"hidden": true}`), 0o644)
	return dir
}

func closedChan() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

func ran(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "ran-*"))
	for i := range m {
		m[i] = filepath.Base(m[i])
	}
	return m
}

// Without --allow-exec-tools an executable tool is not found and does not run, even for an
// armed session.
func TestExecToolsNeedTheFlag(t *testing.T) {
	dir := toolFixture(t)
	td := &toolDir{dir: filepath.Join(dir, "tools"), allowExec: false, timeout: 5 * time.Second}
	_, err := td.Call(context.Background(), "run", map[string]any{}, closedChan())
	var nf ErrToolNotFound
	if !errors.As(err, &nf) {
		t.Fatalf("Call(run) without the flag: %v, want tool not found", err)
	}
	if td.isExec("run") {
		t.Error("isExec(run) without the flag")
	}
	if got := td.Names(); len(got) != 0 {
		t.Errorf("Names without the flag: %v (only JSON tools count)", got)
	}
	// The same through a page: the query reports tool-not-found.
	s := testServer(t, Options{Dir: dir})
	ss := testSession(t, s, "root = Stack([a])\na = TextContent(q.ran)\nq = Query(\"run\", {}, {ran: \"default\"})\n")
	ss.arm()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ss.rt.Wait(ctx)
	found := false
	for _, e := range ss.rt.Errors() {
		if e.Code == "tool-not-found" && e.ToolName == "run" {
			found = true
		}
	}
	if !found {
		t.Errorf("errors after a query of an executable without the flag: %+v", ss.rt.Errors())
	}
	if r := ran(dir); len(r) != 0 {
		t.Fatalf("tools ran without --allow-exec-tools: %v", r)
	}
}

// A tool name is a file name in tools/: names with a path separator or a leading dot are not
// found, so a document can't run or read a file elsewhere.
func TestToolNamesStayInToolsDir(t *testing.T) {
	dir := toolFixture(t)
	td := &toolDir{dir: filepath.Join(dir, "tools"), allowExec: true, timeout: 5 * time.Second}
	for _, name := range []string{"../outside", "../secret", ".hidden", `a\b`, "sub/x", ""} {
		v, err := td.Call(context.Background(), name, map[string]any{}, closedChan())
		var nf ErrToolNotFound
		if !errors.As(err, &nf) {
			t.Errorf("Call(%q) = %v, %v; want tool not found", name, v, err)
		}
		if td.isExec(name) {
			t.Errorf("isExec(%q)", name)
		}
	}
	if r := ran(dir); len(r) != 0 {
		t.Fatalf("tools outside the allowed names ran: %v", r)
	}
	// The valid executable still runs, so the refusals above are about the names.
	v, err := td.Call(context.Background(), "run", map[string]any{}, closedChan())
	if err != nil || v.(map[string]any)["ran"] != "run" {
		t.Fatalf("Call(run) = %v, %v", v, err)
	}
}

// With name.json and an executable name, the JSON tool is the one that answers: isExec says
// no (a status probe may call it) and the executable doesn't run.
func TestJSONToolWinsOverExecutable(t *testing.T) {
	dir := toolFixture(t)
	os.WriteFile(filepath.Join(dir, "tools", "run.json"), []byte(`{"ran": "json"}`), 0o644)
	td := &toolDir{dir: filepath.Join(dir, "tools"), allowExec: true, timeout: 5 * time.Second}
	if td.isExec("run") {
		t.Error("isExec(run) with run.json present")
	}
	v, err := td.Call(context.Background(), "run", nil, closedChan())
	if err != nil || v.(map[string]any)["ran"] != "json" {
		t.Fatalf("Call(run) = %v, %v; want the JSON result", v, err)
	}
	if r := ran(dir); len(r) != 0 {
		t.Fatalf("the executable ran: %v", r)
	}
}

// A tool that prints more than toolOutputMax fails with a message that says so.
func TestToolOutputCap(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "tools"), 0o755)
	script := "#!/bin/sh\nprintf '\"'\nhead -c " + itoa(toolOutputMax+1) + " /dev/zero | tr '\\0' a\nprintf '\"'\n"
	os.WriteFile(filepath.Join(dir, "tools", "big"), []byte(script), 0o755)
	td := &toolDir{dir: filepath.Join(dir, "tools"), allowExec: true, timeout: 20 * time.Second}
	_, err := td.Call(context.Background(), "big", nil, closedChan())
	if err == nil || !strings.Contains(err.Error(), "printed more than 16 MiB") {
		t.Fatalf("Call(big) = %v; want the output limit error", err)
	}
}

// The tools watcher reports tools added, changed and removed.
func TestChangedToolsReportsRemovals(t *testing.T) {
	st := toolStamp{size: 1}
	old := map[string][2]toolStamp{"kept": {st}, "gone": {st}, "edited": {st}}
	cur := map[string][2]toolStamp{"kept": {st}, "edited": {{size: 2}}, "new": {st}}
	got := strings.Join(changedTools(old, cur), ",")
	if got != "edited,gone,new" {
		t.Fatalf("changedTools = %s, want edited,gone,new", got)
	}
}

// An event the page's own script sent (it carries the view's credential) lets the view's
// executable tools run, as an SSE connection does.
func TestPageEventArmsTools(t *testing.T) {
	dir := toolFixture(t)
	s := testServer(t, Options{Dir: dir, AllowExecTools: true})
	ss := testView(t, s, "root = Stack([a])\na = TextContent(q.ran)\nq = Query(\"run\", {}, {ran: \"default\"})\n")
	time.Sleep(200 * time.Millisecond)
	if r := ran(dir); len(r) != 0 {
		t.Fatalf("the tool ran before the page sent anything: %v", r)
	}
	req := httptest.NewRequest("POST", "/ev", strings.NewReader("h=&k=ui"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Oui-Session", ss.id)
	s.routes().ServeHTTP(httptest.NewRecorder(), req)
	for deadline := time.Now().Add(20 * time.Second); len(ran(dir)) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the tool did not run within 20 s of the page's first event")
		}
	}
}
