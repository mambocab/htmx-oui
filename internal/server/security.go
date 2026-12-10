package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// newToken returns a random hex token.
func newToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// csp is the Content-Security-Policy for every page (ADR 0008). Scripts come only from this
// origin: the bundled assets and the --widgets dirs named at startup. Inline styles are allowed
// because upstream components and the Prism themes use style attributes.
const csp = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src * data: blob:; font-src 'self' data:; connect-src 'self'; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'self'"

// guard enforces the localhost security model (ADR 0008):
//   - the Host header must name the address we listen on (blocks DNS rebinding),
//   - on a non-loopback address, a request from another machine (its TCP peer is not
//     loopback) is served only under a name given with --allow-host: the Host header is the
//     client's to choose, so the loopback names prove nothing there (the agent API keeps the
//     run-token rule below),
//   - the agent API (/api/, any method) needs the run token from daemon.json: it exposes what
//     the human typed and writes files,
//   - other state-changing requests (a page's /ev and /client-error) must come from our own
//     origin and carry the credential of the page's session (pageAuth); the run token is not
//     in any page.
type guard struct {
	allowedHosts map[string]bool
	remoteHosts  map[string]bool // the --allow-host names, for peers that are not loopback
	checkPeer    bool            // we listen on a non-loopback address
	token        string
	pageAuth     func(*http.Request) bool
	next         http.Handler
}

func newGuard(addr string, extra []string, token string, pageAuth func(*http.Request) bool, next http.Handler) *guard {
	g := &guard{allowedHosts: map[string]bool{}, remoteHosts: map[string]bool{}, token: token, pageAuth: pageAuth, next: next}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = addr, ""
	}
	g.checkPeer = !loopbackHost(host)
	names := []string{host}
	// A loopback or all-interfaces address answers on loopback; its loopback names are ours.
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) || host == "localhost" {
		names = append(names, "localhost", "127.0.0.1", "[::1]")
	}
	for _, n := range names {
		g.allowedHosts[strings.ToLower(n)] = true
		if port != "" {
			g.allowedHosts[strings.ToLower(net.JoinHostPort(strings.Trim(n, "[]"), port))] = true
		}
	}
	// --allow-host: a name the person's browser uses to reach us (a forwarded port, another
	// machine's or a container's hostname). HOST alone also allows HOST with our port; HOST:PORT
	// is taken as given, for a forward to a different port.
	for _, n := range extra {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		g.allowedHosts[n], g.remoteHosts[n] = true, true
		if _, _, err := net.SplitHostPort(n); err != nil && port != "" {
			hp := net.JoinHostPort(strings.Trim(n, "[]"), port)
			g.allowedHosts[hp], g.remoteHosts[hp] = true, true
		}
	}
	return g
}

// loopbackHost reports whether host (an address's host part) is a loopback name or address.
func loopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// remotePeer reports whether the request's TCP peer is another machine (not loopback). A
// browser on this machine, directly or through a port forward (ssh -L, VS Code), connects
// from loopback; one on another machine or outside a container (docker's published port: the
// bridge's gateway) does not.
func remotePeer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return !loopbackHost(host)
}

func (g *guard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// On every answer, refusals included.
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if !g.allowedHosts[strings.ToLower(r.Host)] {
		http.Error(w, "unexpected Host header", http.StatusMisdirectedRequest)
		return
	}
	api := strings.HasPrefix(r.URL.Path, "/api/")
	if g.checkPeer && !api && !g.remoteHosts[strings.ToLower(r.Host)] && remotePeer(r) {
		http.Error(w, "this daemon serves other machines only under a name given with --allow-host", http.StatusMisdirectedRequest)
		return
	}
	if api || r.Method != http.MethodGet && r.Method != http.MethodHead {
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || !g.allowedHosts[strings.ToLower(u.Host)] {
				http.Error(w, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
		var ok bool
		if api {
			tok := r.Header.Get("X-Oui-Token")
			if tok == "" {
				tok = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			}
			ok = subtle.ConstantTimeCompare([]byte(tok), []byte(g.token)) == 1
		} else {
			ok = g.pageAuth(r)
		}
		if !ok {
			http.Error(w, "missing or wrong token", http.StatusForbidden)
			return
		}
	}
	g.next.ServeHTTP(w, r)
}
