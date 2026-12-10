package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// --allow-host adds Host values the guard serves; everything else is still refused (ADR 0008).
// On a non-loopback address, a peer that is not loopback (another machine, or docker's bridge
// gateway for a published port) is served only under an --allow-host name, whatever Host it
// sends; a loopback peer (this machine, a port forward) keeps the loopback names. The agent
// API keeps the run-token rule for any peer.
func TestAllowHost(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	const local, remote, bridge = "127.0.0.1:50000", "192.0.2.2:50000", "172.17.0.1:50000"
	cases := []struct {
		addr  string
		extra []string
		peer  string
		host  string
		path  string // "" is /p/x
		want  int
	}{
		{"127.0.0.1:7600", nil, local, "127.0.0.1:7600", "", 200},
		{"127.0.0.1:7600", nil, local, "devbox:8080", "", 421},
		{"127.0.0.1:7600", []string{"devbox:8080"}, local, "devbox:8080", "", 200},
		{"127.0.0.1:7600", []string{"devbox:8080"}, local, "devbox:7600", "", 421},
		{"127.0.0.1:7600", []string{"DevBox"}, local, "devbox:7600", "", 200},
		{"127.0.0.1:7600", []string{"devbox"}, local, "devbox", "", 200},
		{"127.0.0.1:7600", []string{"devbox"}, local, "devbox:9999", "", 421},
		{"127.0.0.1:7600", []string{"devbox"}, local, "evil.example:7600", "", 421},
		{"0.0.0.0:7600", nil, local, "127.0.0.1:7600", "", 200},
		{"0.0.0.0:7600", nil, local, "localhost:7600", "", 200},
		{"0.0.0.0:7600", nil, local, "192.168.1.5:7600", "", 421},
		{"0.0.0.0:7600", []string{"192.168.1.5"}, local, "192.168.1.5:7600", "", 200},
		{"[::]:7600", nil, "[::1]:50000", "[::1]:7600", "", 200},
		// Another machine: a faked loopback Host is refused, on every route but the API.
		{"0.0.0.0:7600", nil, remote, "127.0.0.1:7600", "", 421},
		{"0.0.0.0:7600", nil, remote, "localhost:7600", "", 421},
		{"0.0.0.0:7600", nil, remote, "127.0.0.1:7600", "/assets/js/oui.js", 421},
		{"0.0.0.0:7600", nil, remote, "127.0.0.1:7600", "/sse", 421},
		{"0.0.0.0:7600", nil, remote, "127.0.0.1:7600", "/hub", 421},
		{"0.0.0.0:7600", nil, remote, "127.0.0.1:7600", "/api/pages", 403}, // no run token
		{"[::]:7600", nil, "[2001:db8::2]:50000", "[::1]:7600", "", 421},
		{"0.0.0.0:7600", []string{"devbox"}, remote, "127.0.0.1:7600", "", 421},
		{"0.0.0.0:7600", []string{"devbox"}, remote, "devbox:7600", "", 200},
		{"0.0.0.0:7600", []string{"192.168.1.5"}, remote, "192.168.1.5:7600", "", 200},
		{"192.168.1.5:7600", nil, remote, "192.168.1.5:7600", "", 421}, // the bound address is not a name given
		{"192.168.1.5:7600", []string{"192.168.1.5"}, remote, "192.168.1.5:7600", "", 200},
		// A port published from a container (docker run -p): the browser's URL says
		// localhost:PORT, but the peer is the bridge's gateway, so the skill has the agent pass
		// that name with --allow-host.
		{"0.0.0.0:7600", nil, bridge, "localhost:7600", "", 421},
		{"0.0.0.0:7600", []string{"localhost"}, bridge, "localhost:7600", "", 200},
		{"0.0.0.0:7600", []string{"localhost:8080"}, bridge, "localhost:8080", "", 200}, // published as 8080
		// A loopback address cannot be reached from elsewhere: no peer check.
		{"127.0.0.1:7600", nil, remote, "127.0.0.1:7600", "", 200},
	}
	for _, c := range cases {
		g := newGuard(c.addr, c.extra, "tok", func(*http.Request) bool { return false }, ok)
		path := c.path
		if path == "" {
			path = "/p/x"
		}
		r := httptest.NewRequest("GET", path, nil)
		r.Host = c.host
		r.RemoteAddr = c.peer
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("listen %s, allow %v, peer %s, Host %s, GET %s: got %d, want %d", c.addr, c.extra, c.peer, c.host, path, w.Code, c.want)
		}
	}
}
