package server

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// updateMatrix rewrites testdata/security-matrix.txt from the daemon's current answers:
// go test ./internal/server -run TestSecurityMatrix -update-security-matrix
var updateMatrix = flag.Bool("update-security-matrix", false, "rewrite testdata/security-matrix.txt")

// matrixAddr is the address the guard is built for; nothing listens on it.
const matrixAddr = "127.0.0.1:7420"

// matrixColumns are the browser contexts a request can come from, as the headers a browser
// sends (ADR 0008). Browsers send Origin on POST only for these requests, so Origin is set on
// POST only.
var matrixColumns = []struct {
	name   string
	site   string // Sec-Fetch-Site; "" sends no Sec-Fetch-* headers
	mode   string // Sec-Fetch-Mode
	dest   string // Sec-Fetch-Dest
	origin string // Origin on POST
}{
	{"plain", "", "", "", ""},                                         // the CLI, curl
	{"none", "none", "navigate", "document", ""},                      // typed URL, bookmark
	{"same-origin", "same-origin", "cors", "empty", "self"},           // the page's own script; "self": http:// + the Host
	{"same-site", "same-site", "cors", "empty", "http://localhost:9"}, // another local port
	{"cross-nav", "cross-site", "navigate", "document", "http://evil.example"},
	{"cross-fetch", "cross-site", "no-cors", "empty", "http://evil.example"}, // img, script, fetch
}

var matrixHosts = []struct{ name, host string }{
	{"good", matrixAddr},
	{"localhost", "localhost:7420"}, // aliases of the loopback address
	{"ipv6", "[::1]:7420"},
	{"other", "evil.example:7420"}, // DNS rebinding
}

// The remote sections: the daemon listens on all interfaces with --allow-host devbox, and a
// request comes from another machine (or a published container port) or from loopback (this
// machine, a port forward). Another machine may send any Host, a loopback one included.
const (
	remoteAddr  = "0.0.0.0:7420"
	remoteAllow = "devbox"
)

var remoteHosts = []struct{ name, host string }{
	{"loopback", matrixAddr},
	{"localhost", "localhost:7420"},
	{"allowed", "devbox:7420"},
	{"other", "evil.example:7420"},
}

var remotePeers = []struct{ name, addr string }{
	{"another machine", "192.0.2.2:50000"},
	{"loopback", "127.0.0.1:50000"},
}

var remoteCreds = []string{"none", "run-token", "this-view"}

// bearer is the run token sent as "Authorization: Bearer TOKEN" instead of X-Oui-Token.
var matrixCreds = []string{"none", "run-token", "bearer", "this-view", "other-view", "other-page"}

// badNames are page names that must never become a file path: each is refused (400) and
// nothing is written, whatever the credential.
var badNames = []struct{ path, file string }{
	{"..%2Fescaped", "../escaped.oui"},
	{".hidden", ".hidden.oui"},
	{"a%5Cb", `a\b.oui`},
}

// TestSecurityMatrix sends every endpoint with every credential, browser context and Host
// header and compares the status codes with testdata/security-matrix.txt. A request names
// view A of page a (X-Oui-Session, or s= on /sse) and carries the credential in X-Oui-Token
// (t= on /sse): the run token (also as Authorization: Bearer), A's own credential, that of
// view B of page a, or that of view C of page b. Every answer, refusals included, must carry
// the CSP and nosniff headers, and the page names in badNames must write no file. The first
// section listens on loopback; the next two listen on all interfaces with --allow-host and
// send each request from another machine, then from loopback (a port forward).
func TestSecurityMatrix(t *testing.T) {
	// The served directory is a subdirectory, so a name escaping it would land in a directory
	// the test can see.
	parent := t.TempDir()
	dir := filepath.Join(parent, "served")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s := liveServer(t, Options{Addr: matrixAddr, Dir: dir, WidgetDirs: []string{"../../examples/widgets"}})
	s.url = "http://" + matrixAddr
	srcA := "root = Stack([x])\nx = TextContent(\"a\")\n"
	srcB := "root = Stack([TextContent(\"b\")])\n"
	os.WriteFile(filepath.Join(s.opts.Dir, "a.oui"), []byte(srcA), 0o644)
	os.WriteFile(filepath.Join(s.opts.Dir, "b.oui"), []byte(srcB), 0o644)
	s.setPage("a", srcA, false)
	s.setPage("b", srcB, false)
	view := func(page string) *session {
		ss, err := s.newSession(page, modeView)
		if err != nil {
			t.Fatal(err)
		}
		// Connected, so the page loads of the matrix don't evict it.
		ch := ss.subscribe()
		t.Cleanup(func() { ss.unsubscribe(ch); s.dropSession(ss) })
		return ss
	}
	a, b, c := view("a"), view("a"), view("b")
	cred := map[string]string{"none": "", "run-token": s.token, "this-view": a.cred, "other-view": b.cred, "other-page": c.cred}

	endpoints := []struct {
		method, path, body string
	}{
		{"GET", "/", ""},
		{"GET", "/p/a", ""},
		{"POST", "/ev", "h=&k=click"},
		{"POST", "/client-error", `{"errors": []}`},
		{"GET", "/sse", ""},
		{"GET", "/hub", ""},
		{"POST", "/hub/attach", ""},
		{"GET", "/assets/js/oui.js", ""},
		{"GET", "/vendor/htmx.min.js", ""},
		{"GET", "/widgets/Sparkline.js", ""},
		{"GET", "/api/pages", ""},
		{"GET", "/api/page/a", ""},
		{"GET", "/api/prompt", ""},
		{"GET", "/api/status/a", ""},
		{"GET", "/api/state/a", ""},
		{"GET", "/api/events/a", ""},
		{"POST", "/api/events/a?ack=1", ""},
		{"POST", "/api/patch/a", "x = TextContent(\"a\")\n"},
		{"POST", "/api/stream/a", srcA},
	}
	for _, bn := range badNames {
		endpoints = append(endpoints,
			struct{ method, path, body string }{"POST", "/api/patch/" + bn.path, "x = TextContent(\"a\")\n"},
			struct{ method, path, body string }{"POST", "/api/stream/" + bn.path, srcA})
	}
	var missing []string

	var b2 strings.Builder
	// section writes one row per endpoint and credential: the status codes for each Host and
	// browser context, as the guard h answers a request from peer.
	section := func(h http.Handler, peer string, hosts []struct{ name, host string }, creds []string) {
		for _, ep := range endpoints {
			for _, cr := range creds {
				fmt.Fprintf(&b2, "%-4s %-28s %-10s", ep.method, ep.path, cr)
				for hi, host := range hosts {
					if hi > 0 {
						b2.WriteString(" |")
					}
					for _, col := range matrixColumns {
						target := ep.path
						if ep.path == "/sse" {
							target += "?s=" + a.id
							if cred[cr] != "" {
								target += "&t=" + cred[cr]
							}
						}
						req := httptest.NewRequest(ep.method, target, strings.NewReader(ep.body))
						req.Host = host.host
						req.RemoteAddr = peer
						if ep.path == "/sse" || ep.path == "/hub" {
							// The stream ends once the current render is written.
							ctx, cancel := context.WithCancel(context.Background())
							cancel()
							req = req.WithContext(ctx)
						}
						if ep.path != "/sse" {
							req.Header.Set("X-Oui-Session", a.id)
							if cr == "bearer" {
								req.Header.Set("Authorization", "Bearer "+s.token)
							} else if cred[cr] != "" {
								req.Header.Set("X-Oui-Token", cred[cr])
							}
						}
						if ep.method == "POST" && ep.path == "/ev" {
							req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
						}
						if col.site != "" {
							req.Header.Set("Sec-Fetch-Site", col.site)
							req.Header.Set("Sec-Fetch-Mode", col.mode)
							req.Header.Set("Sec-Fetch-Dest", col.dest)
						}
						if ep.method == "POST" && col.origin == "self" {
							req.Header.Set("Origin", "http://"+host.host)
						} else if ep.method == "POST" && col.origin != "" {
							req.Header.Set("Origin", col.origin)
						}
						w := httptest.NewRecorder()
						h.ServeHTTP(w, req)
						fmt.Fprintf(&b2, " %d", w.Code)
						hd := w.Result().Header
						if hd.Get("Content-Security-Policy") != csp || hd.Get("X-Content-Type-Options") != "nosniff" {
							missing = append(missing, fmt.Sprintf("%s %s cred %s host %s peer %s context %s: CSP %q, X-Content-Type-Options %q",
								ep.method, ep.path, cr, host.name, peer, col.name, hd.Get("Content-Security-Policy"), hd.Get("X-Content-Type-Options")))
						}
					}
				}
				b2.WriteString("\n")
			}
		}
	}
	columns := func(hosts []struct{ name, host string }) {
		b2.WriteString("# Columns: Host")
		for i, h := range hosts {
			if i > 0 {
				b2.WriteString(",")
			}
			b2.WriteString(" " + h.name)
		}
		b2.WriteString("; within each:")
		for _, col := range matrixColumns {
			b2.WriteString(" " + col.name)
		}
		b2.WriteString("\n")
	}
	b2.WriteString("# Status codes of every endpoint by credential, browser context and Host.\n")
	b2.WriteString("# Regenerate: go test ./internal/server -run TestSecurityMatrix -update-security-matrix\n")
	b2.WriteString("# Listening on " + matrixAddr + ", a request from loopback.\n")
	columns(matrixHosts)
	section(newGuard(matrixAddr, nil, s.token, s.pageCredential, s.routes()), "127.0.0.1:50000", matrixHosts, matrixCreds)
	for _, peer := range remotePeers {
		fmt.Fprintf(&b2, "\n# Listening on %s with --allow-host %s, a request from %s (%s).\n", remoteAddr, remoteAllow, peer.name, peer.addr)
		columns(remoteHosts)
		section(newGuard(remoteAddr, []string{remoteAllow}, s.token, s.pageCredential, s.routes()), peer.addr, remoteHosts, remoteCreds)
	}
	if len(missing) > 0 {
		t.Errorf("%d answers lack the security headers, for example:\n%s", len(missing), strings.Join(missing[:min(len(missing), 10)], "\n"))
	}
	for _, bn := range badNames {
		for _, p := range []string{filepath.Join(dir, bn.file), filepath.Join(parent, "escaped.oui")} {
			if _, err := os.Stat(p); err == nil {
				t.Errorf("a request for page %q wrote %s", bn.path, p)
			}
		}
	}
	if ents, _ := os.ReadDir(parent); len(ents) != 1 {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Errorf("files appeared next to the served directory: %v", names)
	}
	got := b2.String()
	golden := filepath.Join("testdata", "security-matrix.txt")
	if *updateMatrix {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (create it with -update-security-matrix)", err)
	}
	if got != string(want) {
		gl, wl := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		var diff []string
		for i := 0; i < max(len(gl), len(wl)); i++ {
			var g, w string
			if i < len(gl) {
				g = gl[i]
			}
			if i < len(wl) {
				w = wl[i]
			}
			if g != w {
				diff = append(diff, "want: "+w, " got: "+g)
			}
		}
		t.Fatalf("the daemon's answers differ from %s (if the change is intended, rerun with -update-security-matrix and review the diff):\n%s",
			golden, strings.Join(diff, "\n"))
	}
}
