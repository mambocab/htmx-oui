package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// A hub carries the pushes of many views over one SSE stream (docs/adr/0008, "One stream per
// browser"). A browser allows 6 HTTP/1.1 connections per host; with one EventSource per tab,
// the 7th tab never loads and the open tabs' requests queue behind the streams. oui.js runs
// the stream in a SharedWorker (assets/js/sse-worker.js), which opens GET /hub once and
// attaches each tab's view with that view's own credential (POST /hub/attach, checked by the
// guard like /ev). The worker hands each view's pushes only to the tab that attached it.
//
// The stream's first event names the hub and its secret; only the stream's reader has them, and
// attaching or detaching needs both. An attachment is an SSE subscription of the view: the
// view gets its current render on attach, then every push, as GET /sse sends them.

const (
	maxHubs         = 64
	maxViewsPerHub  = 256
	hubKeepalive    = 25 * time.Second
	hubGoneRetryMsg = "retry: 3000\n"
)

type hub struct {
	id, secret string
	mu         sync.Mutex
	w          io.Writer
	fl         http.Flusher
	closed     bool
	views      map[string]context.CancelFunc
}

type hubSet struct {
	mu   sync.Mutex
	hubs map[string]*hub
}

func (hs *hubSet) get(id, secret string) *hub {
	hs.mu.Lock()
	h := hs.hubs[id]
	hs.mu.Unlock()
	if h == nil || subtle.ConstantTimeCompare([]byte(secret), []byte(h.secret)) != 1 {
		return nil
	}
	return h
}

// hubEvent is one push for one view on the hub stream.
type hubEvent struct {
	View  string `json:"s"`
	Event string `json:"e"`
	ID    string `json:"id,omitempty"`
	Data  string `json:"d"`
}

// send writes an event for view; it reports false once the stream has ended.
func (h *hub) send(ev hubEvent) bool {
	b, _ := json.Marshal(ev)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	io.WriteString(h.w, "event: v\ndata: ")
	h.w.Write(b)
	io.WriteString(h.w, "\n\n")
	h.fl.Flush()
	return true
}

func (s *Server) handleHub(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	// Only our own pages' worker opens a hub.
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
		http.Error(w, "cross-site request refused", http.StatusForbidden)
		return
	}
	h := &hub{id: newToken(), secret: newToken(), w: w, fl: fl, views: map[string]context.CancelFunc{}}
	s.hubs.mu.Lock()
	if s.hubs.hubs == nil {
		s.hubs.hubs = map[string]*hub{}
	}
	if len(s.hubs.hubs) >= maxHubs {
		s.hubs.mu.Unlock()
		http.Error(w, "too many hubs", http.StatusServiceUnavailable)
		return
	}
	s.hubs.hubs[h.id] = h
	s.hubs.mu.Unlock()
	defer func() {
		s.hubs.mu.Lock()
		delete(s.hubs.hubs, h.id)
		s.hubs.mu.Unlock()
		h.mu.Lock()
		h.closed = true
		for _, cancel := range h.views {
			cancel()
		}
		h.mu.Unlock()
	}()
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-store")
	b, _ := json.Marshal(map[string]string{"id": h.id, "secret": h.secret})
	h.mu.Lock()
	io.WriteString(w, hubGoneRetryMsg+"event: hub\ndata: "+string(b)+"\n\n")
	fl.Flush()
	h.mu.Unlock()
	keep := time.NewTicker(hubKeepalive)
	defer keep.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keep.C:
			h.mu.Lock()
			io.WriteString(w, ": keepalive\n\n")
			fl.Flush()
			h.mu.Unlock()
		}
	}
}

// handleHubAttach attaches the view the request names (X-Oui-Session; the guard checked its
// X-Oui-Token) to the hub (X-Oui-Hub, X-Oui-Hub-Secret). 204: attached; 410: the view is gone
// (the page reloads for a new one); 404: no such hub.
func (s *Server) handleHubAttach(w http.ResponseWriter, r *http.Request) {
	h := s.hubs.get(r.Header.Get("X-Oui-Hub"), r.Header.Get("X-Oui-Hub-Secret"))
	if h == nil {
		http.Error(w, "no such hub", http.StatusNotFound)
		return
	}
	ss := s.session(r.Header.Get("X-Oui-Session"))
	if ss == nil {
		s.tr.log("ss.sse.gone", "view", r.Header.Get("X-Oui-Session"))
		w.WriteHeader(http.StatusGone)
		return
	}
	h.mu.Lock()
	if h.closed || len(h.views) >= maxViewsPerHub && h.views[ss.id] == nil {
		h.mu.Unlock()
		http.Error(w, "hub closed or full", http.StatusConflict)
		return
	}
	h.mu.Unlock()
	ch := ss.subscribe()
	if ch == nil {
		w.WriteHeader(http.StatusGone)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		cancel()
		ss.unsubscribe(ch)
		http.Error(w, "hub closed", http.StatusConflict)
		return
	}
	if old := h.views[ss.id]; old != nil {
		old()
	}
	h.views[ss.id] = cancel
	h.mu.Unlock()
	go s.hubPump(h, ss, ch, ctx)
	w.WriteHeader(http.StatusNoContent)
}

// hubPump sends a view's pushes to the hub until it is detached, the hub ends or the view
// closes, as handleSSE sends them to a view's own stream.
func (s *Server) hubPump(h *hub, ss *session, ch chan push, ctx context.Context) {
	defer ss.unsubscribe(ch)
	ss.mu.Lock()
	ss.syncLocked()
	cur := push{version: ss.version, gen: ss.gen, event: "render", data: ss.html}
	s.tr.log("ss.sse.open", "view", ss.id, "page", ss.page, "ver", cur.version, "gen", cur.gen)
	ss.mu.Unlock()
	ev := func(p push) hubEvent {
		return hubEvent{View: ss.id, Event: p.event, ID: strconv.FormatUint(p.version, 10) + ":" + strconv.FormatUint(p.gen, 10), Data: p.data}
	}
	if !h.send(ev(cur)) {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ss.ctx.Done():
			// The view closed: a page's own stream would end and reconnect to "gone".
			if ss.reload.Load() {
				h.send(hubEvent{View: ss.id, Event: "reload"})
			}
			h.send(hubEvent{View: ss.id, Event: "gone"})
			h.mu.Lock()
			delete(h.views, ss.id)
			h.mu.Unlock()
			return
		case p := <-ch:
			s.tr.log("ss.sse.send", "view", ss.id, "page", ss.page, "ver", p.version, "gen", p.gen)
			if !h.send(ev(p)) {
				return
			}
		}
	}
}

// handleHubDetach ends the attachment of the view the request names (its tab closed).
func (s *Server) handleHubDetach(w http.ResponseWriter, r *http.Request) {
	h := s.hubs.get(r.Header.Get("X-Oui-Hub"), r.Header.Get("X-Oui-Hub-Secret"))
	if h != nil {
		id := r.Header.Get("X-Oui-Session")
		h.mu.Lock()
		if cancel := h.views[id]; cancel != nil {
			cancel()
			delete(h.views, id)
		}
		h.mu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}
