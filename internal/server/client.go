package server

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// What a page reports about itself (assets/js/oui.js): script errors (window error and
// unhandledrejection, behavior inits, widgets) and the mount status of its islands (charts,
// widgets), so `htmx-oui status` can say "chart X rendered 0×0".

// ClientError is a client-side error, deduplicated by kind, message and source.
type ClientError struct {
	Kind      string    `json:"kind"` // "error", "unhandledrejection", "behavior" or "island"
	Message   string    `json:"message"`
	Source    string    `json:"source,omitempty"`    // script:line:col, or the behavior selector
	Component string    `json:"component,omitempty"` // island component type
	Path      string    `json:"path,omitempty"`      // island path
	Count     int       `json:"count"`
	Time      time.Time `json:"time"` // last occurrence
}

// IslandStatus is the mount status of one island as the browser last saw it.
type IslandStatus struct {
	Path      string  `json:"path"`
	Component string  `json:"component"`
	Kind      string  `json:"kind"`   // "chart" or "widget"
	Status    string  `json:"status"` // "mounted", "empty" (mounted, drew nothing) or "error"
	Width     float64 `json:"width"`
	Height    float64 `json:"height"`
	Error     string  `json:"error,omitempty"`
}

const (
	clientBodyMax     = 32 << 10 // bytes per report
	clientErrorsMax   = 20       // distinct errors kept per session
	clientIslandsMax  = 200
	clientStringMax   = 500
	clientReportsRate = 30 // reports per minute per session
)

type clientReports struct {
	mu        sync.Mutex
	errors    []ClientError
	islands   []IslandStatus
	islandsAt time.Time
	window    time.Time
	n         int
	dropped   int
}

// allow rate-limits reports per session.
func (c *clientReports) allow(now time.Time) bool {
	if now.Sub(c.window) > time.Minute {
		c.window, c.n = now, 0
	}
	if c.n >= clientReportsRate {
		c.dropped++
		return false
	}
	c.n++
	return true
}

// clip cuts s to clientStringMax bytes, at a character boundary.
func clip(s string) string {
	if len(s) > clientStringMax {
		n := clientStringMax
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		return s[:n] + "…"
	}
	return s
}

func (c *clientReports) addError(e ClientError, now time.Time) {
	e.Kind, e.Message, e.Source, e.Component, e.Path = clip(e.Kind), clip(e.Message), clip(e.Source), clip(e.Component), clip(e.Path)
	for i := range c.errors {
		x := &c.errors[i]
		if x.Kind == e.Kind && x.Message == e.Message && x.Source == e.Source && x.Path == e.Path {
			x.Count++
			x.Time = now
			return
		}
	}
	e.Count, e.Time = 1, now
	c.errors = append(c.errors, e)
	if len(c.errors) > clientErrorsMax {
		c.errors = c.errors[len(c.errors)-clientErrorsMax:]
	}
}

type clientReport struct {
	Errors  []ClientError   `json:"errors"`
	Islands *[]IslandStatus `json:"islands"`
}

func (c *clientReports) apply(r clientReport, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, e := range r.Errors {
		if i == 10 {
			break
		}
		c.addError(e, now)
	}
	if r.Islands != nil {
		is := *r.Islands
		if len(is) > clientIslandsMax {
			is = is[:clientIslandsMax]
		}
		for i := range is {
			x := &is[i]
			x.Path, x.Component, x.Kind, x.Status, x.Error = clip(x.Path), clip(x.Component), clip(x.Kind), clip(x.Status), clip(x.Error)
		}
		c.islands, c.islandsAt = is, now
	}
}

// errorCount is how many distinct client errors are kept.
func (c *clientReports) errorCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.errors)
}

// snapshot is the "client" section of /api/status.
func (c *clientReports) snapshot() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	errs := append([]ClientError{}, c.errors...)
	islands := append([]IslandStatus{}, c.islands...)
	out := map[string]any{"errors": errs, "islands": islands}
	if !c.islandsAt.IsZero() {
		out["islandsReported"] = c.islandsAt
	}
	if c.dropped > 0 {
		out["dropped"] = c.dropped
	}
	return out
}

// handleClientError takes a page's report: POST /client-error, guarded like /ev (token and
// Origin, ADR 0008), size-capped and rate-limited per session.
func (s *Server) handleClientError(w http.ResponseWriter, r *http.Request) {
	ss := s.session(r.Header.Get("X-Oui-Session"))
	if ss == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, clientBodyMax))
	if err != nil {
		http.Error(w, "report too large", http.StatusRequestEntityTooLarge)
		return
	}
	var rep clientReport
	if err := json.Unmarshal(b, &rep); err != nil {
		http.Error(w, "bad report", http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	ss.client.mu.Lock()
	ok := ss.client.allow(now)
	ss.client.mu.Unlock()
	if !ok {
		http.Error(w, "too many reports", http.StatusTooManyRequests)
		return
	}
	ss.client.apply(rep, now)
	w.WriteHeader(http.StatusNoContent)
}

// codeLanguages lists the syntax-highlighting languages a program names: fenced code info
// strings in its text (```python) and CodeBlock("language", ...) literals.
func codeLanguages(src string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(l string) {
		if l != "" && len(l) < 40 && !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	for _, m := range fenceRE.FindAllStringSubmatch(src, 50) {
		add(strings.ToLower(m[1]))
	}
	for _, m := range codeBlockRE.FindAllStringSubmatch(src, 50) {
		add(strings.ToLower(m[1]))
	}
	return out
}

var (
	fenceRE     = regexp.MustCompile("```\\s*([A-Za-z][A-Za-z0-9_+#-]*)")
	codeBlockRE = regexp.MustCompile(`CodeBlock\(\s*"([A-Za-z][A-Za-z0-9_+#-]*)"`)
)
