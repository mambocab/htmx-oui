package server

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestDaemonEndToEnd drives the daemon the way an agent and a browser do: the agent writes a
// file, the browser loads the page and clicks a button, the agent reads the event, edits the
// file, and the page's SSE stream delivers the new render.
func TestDaemonEndToEnd(t *testing.T) {
	dir := t.TempDir()
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "hello.oui"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`root = Stack([card])
card = Card([CardHeader("Hello"), Button("Approve", Action([@ToAssistant("approved")]))])
`)
	s, err := New(Options{Dir: dir, Addr: "127.0.0.1:0", Logf: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	// The CLI finds the daemon through daemon.json.
	var info struct{ URL, Token string }
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := os.ReadFile(filepath.Join(dir, ".htmx-oui", "daemon.json"))
		if err == nil && json.Unmarshal(b, &info) == nil && info.URL != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon.json not written: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	get := func(path string, hdr map[string]string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", info.URL+path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	tok := map[string]string{"X-Oui-Token": info.Token}

	// The browser loads the page.
	code, page := get("/p/hello", nil)
	if code != 200 || !strings.Contains(page, "Approve") {
		t.Fatalf("page: %d %s", code, page)
	}
	if !strings.Contains(page, `data-oui-gen="1"`) {
		t.Fatalf("page lacks its source generation")
	}
	sess := regexp.MustCompile(`"X-Oui-Session":\s*"([^"]+)"`).FindStringSubmatch(html.UnescapeString(page))
	if sess == nil {
		t.Fatalf("no session id in page")
	}
	btn := regexp.MustCompile(`<button[^>]*hx-vals="([^"]*)"`).FindStringSubmatch(page)
	if btn == nil {
		t.Fatalf("button is not bound")
	}
	var vals struct{ H string }
	if err := json.Unmarshal([]byte(html.UnescapeString(btn[1])), &vals); err != nil {
		t.Fatal(err)
	}

	// The page carries its session's credential, not the run token. The credential works only
	// for the session's own events and pushes; the run token from daemon.json works only for
	// /api/.
	cred := regexp.MustCompile(`"X-Oui-Token":\s*"([^"]+)"`).FindStringSubmatch(html.UnescapeString(page))
	if cred == nil || cred[1] == info.Token || strings.Contains(page, info.Token) {
		t.Fatalf("the page should carry a session credential and not the run token")
	}
	if !strings.Contains(html.UnescapeString(page), `sse-connect="/sse?s=`+url.QueryEscape(sess[1])+"&t="+url.QueryEscape(cred[1])+`"`) {
		t.Fatalf("the page's SSE URL lacks its session or credential")
	}
	for _, tok := range []string{"", info.Token} {
		if code, _ := get("/sse?s="+url.QueryEscape(sess[1])+"&t="+url.QueryEscape(tok), nil); code != http.StatusForbidden {
			t.Fatalf("SSE with credential %q: got %d, want 403", tok, code)
		}
	}

	// Subscribe to SSE before the edit, as the page does.
	sseReq, _ := http.NewRequestWithContext(ctx, "GET", info.URL+"/sse?s="+url.QueryEscape(sess[1])+"&t="+url.QueryEscape(cred[1]), nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != 200 {
		t.Fatalf("SSE with the page's credential: %d", sseResp.StatusCode)
	}
	click := func(tok string) int {
		form := url.Values{"h": {vals.H}, "k": {"click"}}
		req, _ := http.NewRequest("POST", info.URL+"/ev", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Oui-Session", sess[1])
		req.Header.Set("X-Oui-Gen", "1")
		if tok != "" {
			req.Header.Set("X-Oui-Token", tok)
		}
		req.Header.Set("HX-Request", "true")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := click(""); code != http.StatusForbidden {
		t.Fatalf("event without a credential: got %d, want 403", code)
	}
	if code := click(info.Token); code != http.StatusForbidden {
		t.Fatalf("event with the run token: got %d, want 403", code)
	}
	if code, _ := get("/api/status/hello", map[string]string{"X-Oui-Token": cred[1]}); code != http.StatusForbidden {
		t.Fatalf("agent API with a page credential: got %d, want 403", code)
	}

	// The human clicks.
	if code := click(cred[1]); code != 200 {
		t.Fatalf("click: %d", code)
	}

	// The agent reads the event.
	code, ev := get("/api/events/hello?since=0&wait=2s", tok)
	if code != 200 || !strings.Contains(ev, "continue_conversation") || !strings.Contains(ev, "approved") {
		t.Fatalf("events: %d %s", code, ev)
	}
	// Each event names the source generation and a hash of the program text it ran against.
	if !strings.Contains(ev, `"gen": 1`) || !regexp.MustCompile(`"sourceHash": "[0-9a-f]{12}"`).MatchString(ev) {
		t.Fatalf("events lack gen/sourceHash: %s", ev)
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".htmx-oui", "hello.events.jsonl")); err != nil || !strings.Contains(string(b), "approved") {
		t.Fatalf("events log: %v %q", err, b)
	}

	// The agent edits the file; the open page receives the new render over SSE.
	write(`root = Stack([card])
card = Card([CardHeader("Changed"), Button("Approve", Action([@ToAssistant("approved")]))])
`)
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 0, 1<<16)
		tmp := make([]byte, 4096)
		for {
			n, err := sseResp.Body.Read(tmp)
			buf = append(buf, tmp[:n]...)
			if strings.Contains(string(buf), "Changed") {
				got <- string(buf)
				return
			}
			if err != nil {
				got <- string(buf)
				return
			}
		}
	}()
	select {
	case b := <-got:
		if !strings.Contains(b, "Changed") || !strings.Contains(b, "event: render") || !regexp.MustCompile(`id: \d+:2\n`).MatchString(b) {
			t.Fatalf("sse: %q", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no SSE render after file edit")
	}

	// Status answers with the error report.
	code, st := get("/api/status/hello", tok)
	if code != 200 || !strings.Contains(st, `"errors"`) {
		t.Fatalf("status: %d %s", code, st)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}
