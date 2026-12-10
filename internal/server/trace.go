package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
)

// Trace log (formal/trace-check.sh, docs/adr/0009-formal-methods.md): with HTMX_OUI_TRACE=FILE
// set, the daemon appends the protocol steps the TLA+ models name to FILE, one JSON object per
// line, and its pages log the browser's steps through POST /trace. Off by default; every call
// site checks s.tr first, so tracing costs nothing when it is off. Lines carry hashes of file
// texts and typed values, never the texts, tokens or credentials.
//
// A line is {"run": the daemon run, "e": the step, ...}. ADR 0009 (Trace checking) lists the
// steps; formal/tracecheck turns the log into TLA+ traces.

// tracer appends trace lines to the file named by HTMX_OUI_TRACE. One per process: every
// Server of the process (tests make many) writes to it, under mu, so lines are whole and in
// the order the steps were logged.
type tracer struct {
	w   io.Writer
	run string // this Server's run id (random; not the token)
}

var (
	traceOnce sync.Once
	traceOut  *os.File
)

// newTracer returns a tracer for a new Server, or nil when HTMX_OUI_TRACE is not set.
func newTracer() *tracer {
	traceOnce.Do(func() {
		p := os.Getenv("HTMX_OUI_TRACE")
		if p == "" {
			return
		}
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			os.Stderr.WriteString("HTMX_OUI_TRACE: " + err.Error() + "\n")
			return
		}
		traceOut = f
	})
	if traceOut == nil {
		return nil
	}
	return &tracer{w: traceOut, run: newToken()[:8]}
}

var traceMu sync.Mutex // the file is shared by every tracer of the process

// log writes one line: the step e and key/value pairs (keys are strings).
func (t *tracer) log(e string, kv ...any) {
	if t == nil {
		return
	}
	b := make([]byte, 0, 128)
	b = append(b, `{"run":"`...)
	b = append(b, t.run...)
	b = append(b, `","e":`...)
	b = strconv.AppendQuote(b, e)
	for i := 0; i+1 < len(kv); i += 2 {
		k, _ := kv[i].(string)
		v, err := json.Marshal(kv[i+1])
		if err != nil {
			continue
		}
		b = append(b, ',')
		b = strconv.AppendQuote(b, k)
		b = append(b, ':')
		b = append(b, v...)
	}
	b = append(b, '}', '\n')
	traceMu.Lock()
	t.w.Write(b) // one write per line: O_APPEND keeps lines of several processes whole
	traceMu.Unlock()
}

// textHash is the hash the trace logs for a file text or program: sourceHash, and "empty" for
// a text with nothing but white space (the models' empty file).
func textHash(b []byte) string {
	if len(trimSpace(b)) == 0 {
		return "empty"
	}
	return sourceHash(string(b))
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\n' || b[0] == '\t' || b[0] == '\r') {
		b = b[1:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\n' || b[len(b)-1] == '\t' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// handleTrace takes the browser's steps (oui.js, only on pages of a tracing daemon): a JSON
// object with "e" and the step's fields. A step of a view this daemon does not have (it was
// dropped, or the page was opened from an earlier daemon) is not logged.
func (s *Server) handleTrace(w http.ResponseWriter, r *http.Request) {
	ss := s.session(r.Header.Get("X-Oui-Session"))
	var m map[string]any
	if ss == nil || !s.pageCredential(r) || json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&m) != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	e, _ := m["e"].(string)
	delete(m, "e")
	kv := []any{"view", ss.id, "page", ss.page}
	for k, v := range m {
		if k != "view" && k != "page" && k != "run" {
			kv = append(kv, k, v)
		}
	}
	s.tr.log("b."+e, kv...)
	w.WriteHeader(http.StatusNoContent)
}
