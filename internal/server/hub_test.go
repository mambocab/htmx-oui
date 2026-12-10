package server

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// One hub stream carries the pushes of every view attached to it, each tagged with its view; a
// view attaches only with its own credential, and only to a hub whose secret the caller read
// from the stream (docs/adr/0008, "One stream per browser").
func TestHub(t *testing.T) {
	s := testServer(t, Options{})
	hs := httptest.NewUnstartedServer(nil)
	hs.Config.Handler = newGuard(hs.Listener.Addr().String(), nil, s.token, s.pageCredential, s.routes())
	hs.Start()
	defer hs.Close()
	view := func(name, src string) *session {
		s.setPage(name, src, false)
		ss, err := s.newSession(name, modeView)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.dropSession(ss) })
		return ss
	}
	a := view("a", "root = Stack([TextContent(\"page A\")])\n")
	b := view("b", "root = Stack([TextContent(\"page B\")])\n")

	resp, err := http.Get(hs.URL + "/hub")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	events := make(chan [2]string, 16)
	go func() {
		r := bufio.NewReader(resp.Body)
		var name, data string
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				close(events)
				return
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case line == "":
				if name != "" {
					events <- [2]string{name, data}
				}
				name, data = "", ""
			case strings.HasPrefix(line, "event: "):
				name = line[len("event: "):]
			case strings.HasPrefix(line, "data: "):
				data = line[len("data: "):]
			}
		}
	}()
	next := func() [2]string {
		t.Helper()
		select {
		case e, ok := <-events:
			if !ok {
				t.Fatal("the hub stream ended")
			}
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("no event in 5 s")
		}
		return [2]string{}
	}
	first := next()
	var h struct{ ID, Secret string }
	if first[0] != "hub" || json.Unmarshal([]byte(first[1]), &h) != nil || h.ID == "" || h.Secret == "" {
		t.Fatalf("first event %q", first)
	}

	post := func(path string, view *session, cred, hubID, secret string) int {
		t.Helper()
		req, _ := http.NewRequest("POST", hs.URL+path, nil)
		req.Header.Set("X-Oui-Session", view.id)
		req.Header.Set("X-Oui-Token", cred)
		req.Header.Set("X-Oui-Hub", hubID)
		req.Header.Set("X-Oui-Hub-Secret", secret)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if c := post("/hub/attach", a, b.cred, h.ID, h.Secret); c != http.StatusForbidden {
		t.Fatalf("attach with another view's credential: %d", c)
	}
	if c := post("/hub/attach", a, a.cred, h.ID, "wrong"); c != http.StatusNotFound {
		t.Fatalf("attach with a wrong hub secret: %d", c)
	}
	if c := post("/hub/attach", a, a.cred, h.ID, h.Secret); c != http.StatusNoContent {
		t.Fatalf("attach: %d", c)
	}
	var ev hubEvent
	e := next()
	if e[0] != "v" || json.Unmarshal([]byte(e[1]), &ev) != nil || ev.View != a.id || ev.Event != "render" || !strings.Contains(ev.Data, "page A") {
		t.Fatalf("first push %q", e)
	}
	// B is not attached: its change sends nothing; A's does.
	s.setPage("b", "root = Stack([TextContent(\"page B v2\")])\n", false)
	s.setPage("a", "root = Stack([TextContent(\"page A v2\")])\n", false)
	e = next()
	if json.Unmarshal([]byte(e[1]), &ev) != nil || ev.View != a.id || !strings.Contains(ev.Data, "page A v2") || ev.ID == "" {
		t.Fatalf("push after the edit %q", e)
	}
	if a.subscribers() != 1 {
		t.Fatalf("A has %d subscribers attached", a.subscribers())
	}
	if c := post("/hub/detach", a, a.cred, h.ID, h.Secret); c != http.StatusNoContent {
		t.Fatalf("detach: %d", c)
	}
	deadline := time.Now().Add(2 * time.Second)
	for a.subscribers() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if a.subscribers() != 0 {
		t.Fatal("A still subscribed after detach")
	}
	// A view the daemon no longer has: 410, on which the page reloads.
	gone := &session{id: "nosuch"}
	if c := post("/hub/attach", gone, "x", h.ID, h.Secret); c != http.StatusGone {
		t.Fatalf("attach of an unknown view: %d", c)
	}
}
