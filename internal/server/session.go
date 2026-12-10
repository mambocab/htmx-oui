package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/render"
	"github.com/mambocab/htmx-oui/internal/textjs"
	"github.com/mambocab/htmx-oui/internal/theme"
)

// push is a render sent to the browser over SSE.
type push struct {
	version uint64
	gen     uint64 // source generation of the render
	event   string // always "render"; @OpenUrl goes back on the event's response (X-Oui-Open-Url)
	data    string
}

// session is one page view: a runtime plus the browser-facing render state (ADR 0002).
// Renders, browser events and source changes run under mu, so every render gets the next
// version (formal/SessionSync.tla). One exception: an action plan runs with mu released (see
// TriggerActionValue), so a file change or another event can render while a slow tool call is
// in flight; the plan itself was taken from the generation that was clicked.
type session struct {
	id    string
	cred  string // the page's credential for /ev and /client-error (pageCredential)
	page  string
	srv   *Server
	rt    *lang.Runtime
	lib   *render.Library
	ctx   context.Context
	close context.CancelFunc

	mu        sync.Mutex
	version   uint64
	reg       *render.Registry
	rendered  *lang.Rendered
	html      string
	needChart bool
	ui        map[string]string
	openURLs  []string
	// Source generation: bumped when the program text changes. The browser
	// sends the generation of the render an event came from; actions from an older one are dropped.
	gen       uint64
	src       string
	streaming bool
	srcHash   string
	// A program change that arrived while no browser was connected: applied by syncLocked when
	// one connects or the view is read.
	pending          bool
	pendingSrc       string
	pendingStreaming bool
	regByGen         map[uint64]*render.Registry // the last render's handlers of recent generations
	inHandler        bool                        // a browser event's handler is running (mu held)
	// Component instances (React mount identity) and the UI keys they own: a key lives while its
	// owner stays mounted with the same type (mark and sweep after each render).
	inst       map[string]instance
	instSeq    uint64
	seen       map[string]bool
	uiOwner    map[string]string
	uiIssued   map[string]string // UI keys issued by the current render (the browser may set these)
	renderErrs []render.RenderError
	// validation registrations seen in the current render, per form
	seenFields map[string]map[string]bool
	validators map[string]map[string]bool

	changes   atomic.Uint64 // bumped by runtime change notifications
	rendered0 uint64        // changes value at the last render
	kick      chan struct{}

	subsMu   sync.Mutex
	subs     map[chan push]bool
	closed   bool // closeIfIdle closed the view: no browser may connect (subsMu)
	lastSeen atomic.Int64
	// reload makes the open page load again when the session is shut down (a widgets dir
	// changed, so the page needs the new scripts).
	reload atomic.Bool
	mode   sessionMode
	// armed is closed once a client that read the page proved it (an SSE connection or a
	// token-bearing event): executable tools wait for it, so a bare GET of /p/NAME from
	// another site can't run them (ADR 0008).
	armed     chan struct{}
	armOnce   sync.Once
	eventErrs []render.RenderError // event handlers that panicked (latest 20)
	// standalone: rendered for `render --standalone` (no server behind the page); panes holds
	// the templates of on-demand content (render.Options.Standalone).
	standalone bool
	// colorMode is the mode the view renders text leaves in ("light" or "dark"): the
	// daemon's --mode, or with --mode system the browser's (docs/adr/0012).
	colorMode string
	panes     string
	hadPanes  bool // the last live render sent pane templates

	client clientReports // what the browser reports about itself (client.go)

	// notRun lists the executable tools a status probe skipped (probeTools).
	notRunMu sync.Mutex
	notRun   map[string]bool
}

type instance struct {
	typ  string
	seq  uint64
	last *lang.Element // render.LastValider
}

type sessionMode int

const (
	// modeView is a browser's page view.
	modeView sessionMode = iota
	// modeStatic renders once for `render`; its tools run at once.
	modeStatic
	// modeProbe evaluates the file for state when no browser has the page open: no tools run,
	// and the session is not registered.
	modeProbe
	// modeProbeTools is modeProbe for status: JSON tools run, executables don't (probeTools).
	modeProbeTools
)

func (s *Server) newSession(name string, mode sessionMode) (*session, error) {
	return s.newSessionLoad(name, mode, s.startMode(""), 0)
}

// newSessionLoad is newSession for a view that renders in colorMode ("light" or "dark"), for
// page load number load (the trace log's).
func (s *Server) newSessionLoad(name string, mode sessionMode, colorMode string, load uint64) (*session, error) {
	probe := mode == modeProbe || mode == modeProbeTools
	ctx, cancel := context.WithCancel(context.Background())
	ss := &session{
		id: newToken()[:16], cred: newToken(), page: name, srv: s, ctx: ctx, close: cancel,
		mode: mode, armed: make(chan struct{}), colorMode: colorMode,
		ui:         map[string]string{},
		regByGen:   map[uint64]*render.Registry{},
		inst:       map[string]instance{},
		uiOwner:    map[string]string{},
		validators: map[string]map[string]bool{},
		kick:       make(chan struct{}, 1),
		subs:       map[chan push]bool{},
	}
	ss.lastSeen.Store(time.Now().UnixNano())
	// The view takes the page's program and is registered in one step under s.mu, as setPage
	// changes the program and lists the views: a change comes either before (read here) or
	// after (setPage gives it to this view, which waits on ss.mu until its first render is
	// done). Done separately, a change in between would never reach the view
	// (formal/Views.tla). The runtime is made first, for the library of the page as read
	// before; a change of library in between starts again.
	ss.mu.Lock()
	defer ss.mu.Unlock()
	var pg *page
	for {
		read := s.getPage(name)
		if read == nil {
			cancel()
			return nil, errNoPage
		}
		ss.lib = s.renderLib(read.lib)
		switch mode {
		case modeStatic:
			ss.arm()
			ss.rt = lang.NewRuntime(ss.lib.Spec, s.langTools(ss.armed))
		case modeProbe:
			ss.rt = lang.NewRuntime(ss.lib.Spec, nil)
		case modeProbeTools:
			ss.rt = lang.NewRuntime(ss.lib.Spec, ss.probeTools())
		default:
			ss.rt = lang.NewRuntime(ss.lib.Spec, s.langTools(ss.armed))
		}
		s.mu.Lock()
		pg = s.pages[name]
		if pg != nil && pg.lib == read.lib && !probe {
			s.sessions[ss.id] = ss
			if s.tr != nil && mode == modeView {
				s.tr.log("ss.new", "view", ss.id, "page", name, "load", load, "h", textHash([]byte(pg.src)))
			}
		}
		s.mu.Unlock()
		if pg != nil && pg.lib == read.lib {
			break
		}
		ss.rt.Close()
	}
	ss.rt.OnChange(func() {
		ss.changes.Add(1)
		select {
		case ss.kick <- struct{}{}:
		default:
		}
	})
	ss.setGenLocked(pg.src, pg.streaming)
	ss.rt.SetSource(pg.src, pg.streaming)
	ss.renderLocked()
	if s.tr != nil && mode == modeView {
		s.tr.log("ss.init", "view", ss.id, "page", name, "ver", ss.version, "gen", ss.gen)
	}
	if !probe {
		go ss.loop()
	}
	return ss, nil
}

// errNotRun is what a status probe's executable tools return: they run only for a page view.
var errNotRun = errors.New("not run without a browser on the page")

// probeTools runs the JSON tools for a status probe, so a missing tool is reported with no
// browser on the page. Executable tools are not run (ADR 0008); probeErrs leaves out their
// errors.
func (ss *session) probeTools() *lang.Tools {
	t := ss.srv.tools
	return &lang.Tools{Call: func(ctx context.Context, name string, args lang.Value) (lang.Value, error) {
		if t.isExec(name) {
			ss.notRunMu.Lock()
			if ss.notRun == nil {
				ss.notRun = map[string]bool{}
			}
			ss.notRun[name] = true
			ss.notRunMu.Unlock()
			return nil, errNotRun
		}
		return ss.srv.langTools(nil).Call(ctx, name, args)
	}}
}

// probeErrs drops the errors of the executable tools a probe did not run.
func (ss *session) probeErrs(errs []lang.Error) []lang.Error {
	ss.notRunMu.Lock()
	defer ss.notRunMu.Unlock()
	var out []lang.Error
	for _, e := range errs {
		if e.Code == lang.CodeToolError && ss.notRun[e.ToolName] {
			continue
		}
		out = append(out, e)
	}
	return out
}

// arm lets the session's executable tools run.
func (ss *session) arm() { ss.armOnce.Do(func() { close(ss.armed) }) }

// loop re-renders after asynchronous runtime changes (query results, timers) and pushes them.
func (ss *session) loop() {
	for {
		select {
		case <-ss.ctx.Done():
			return
		case <-ss.kick:
			if ss.subscribers() == 0 {
				continue // rendered by syncLocked when a browser connects
			}
			ss.mu.Lock()
			if ss.changes.Load() != ss.rendered0 {
				ss.renderLocked()
				if tr := ss.srv.tr; tr != nil && ss.mode == modeView {
					// Before the push: the SSE handler logs taking it.
					tr.log("ss.loop", "view", ss.id, "page", ss.page, "ver", ss.version, "gen", ss.gen)
				}
				ss.pushLocked()
			}
			ss.mu.Unlock()
		}
	}
}

// renderLocked evaluates and renders, bumping the version.
func (ss *session) renderLocked() {
	ss.rendered0 = ss.changes.Load()
	ss.rendered = ss.rt.Evaluate()
	ss.seenFields = map[string]map[string]bool{}
	ss.seen = map[string]bool{}
	res := render.RenderRootOpts(ss.lib, ss, ss.rendered.Root, render.Options{Standalone: ss.standalone, Mode: ss.colorMode})
	ss.panes = res.Panes
	if res.Crashed {
		ss.seen = map[string]bool{} // the root unmounted: every instance ends
	}
	if ss.rendered.Root != nil {
		ss.sweepLocked(res.UIKeys)
	}
	ss.uiIssued = res.UIKeys
	ss.renderErrs = res.Errors
	// Unregister validation for fields that are gone (upstream unregisters on unmount).
	for form, names := range ss.validators {
		for name := range names {
			if !ss.seenFields[form][name] {
				ss.rt.FormValidator(form).UnregisterField(name)
				delete(names, name)
			}
		}
	}
	ss.version = ss.srv.nextVersion()
	ss.reg = res.Registry
	ss.regByGen[ss.gen] = res.Registry
	ss.html = res.HTML
	// Live pane templates (docs/adr/0011) travel at the end of the render; oui.js takes them
	// out of #root before the morph inserts them. An empty container clears the old ones.
	if !ss.standalone && (res.Panes != "" || ss.hadPanes) {
		ss.html += `<div id="oui-panes" hidden>` + res.Panes + `</div>`
		ss.hadPanes = res.Panes != ""
	}
	ss.needChart = ss.needChart || res.NeedCharts
}

// pushLocked sends the render to each connected browser. A subscriber's channel holds one
// render: a render the browser has not read yet is replaced by the new one, so a slow browser
// skips intermediate renders but always gets the latest (formal/SessionSync.tla, PushLatest).
func (ss *session) pushLocked() {
	p := push{version: ss.version, gen: ss.gen, event: "render", data: ss.html}
	ss.subsMu.Lock()
	for ch := range ss.subs {
		select {
		case ch <- p:
		default:
			select {
			case <-ch:
			default:
			}
			ch <- p // only pushLocked sends, under subsMu, so the slot is free
		}
	}
	ss.subsMu.Unlock()
}

// setSource applies a new program text (file change, patch, stream chunk) and pushes. A view
// with no browser connected keeps the text and applies it in syncLocked.
func (ss *session) setSource(src string, streaming bool) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.mode == modeView && ss.subscribers() == 0 {
		ss.pending, ss.pendingSrc, ss.pendingStreaming = true, src, streaming
		ss.srv.tr.log("ss.source", "view", ss.id, "page", ss.page, "applied", false)
		return
	}
	ss.pending = false
	ss.setGenLocked(src, streaming)
	ss.rt.SetSource(src, streaming)
	ss.renderLocked()
	if tr := ss.srv.tr; tr != nil && ss.mode == modeView {
		// Before the push: the SSE handler logs taking it.
		tr.log("ss.source", "view", ss.id, "page", ss.page, "applied", true, "ver", ss.version, "gen", ss.gen)
	}
	ss.pushLocked()
}

// syncLocked applies a program change held back while no browser was connected, and renders
// when the runtime changed since the last render.
func (ss *session) syncLocked() {
	if ss.pending {
		ss.pending = false
		ss.setGenLocked(ss.pendingSrc, ss.pendingStreaming)
		ss.rt.SetSource(ss.pendingSrc, ss.pendingStreaming)
		ss.renderLocked()
		if tr := ss.srv.tr; tr != nil && ss.mode == modeView {
			tr.log("ss.sync", "view", ss.id, "page", ss.page, "applied", true, "ver", ss.version, "gen", ss.gen)
		}
		return
	}
	if ss.changes.Load() != ss.rendered0 {
		ss.renderLocked()
		if tr := ss.srv.tr; tr != nil && ss.mode == modeView {
			tr.log("ss.sync", "view", ss.id, "page", ss.page, "applied", false, "ver", ss.version, "gen", ss.gen)
		}
	}
}

// setGenLocked records the program text, bumping the source generation when it changed.
func (ss *session) setGenLocked(src string, streaming bool) {
	if ss.gen != 0 && src == ss.src && streaming == ss.streaming {
		return
	}
	ss.gen++
	ss.src, ss.streaming = src, streaming
	ss.srcHash = sourceHash(src)
	for g := range ss.regByGen {
		if g+8 < ss.gen {
			delete(ss.regByGen, g)
		}
	}
}

// sourceHash is a short hash of a program text, as stamped on events and shown by status.
func sourceHash(src string) string {
	h := sha256.Sum256([]byte(src))
	return hex.EncodeToString(h[:6])
}

// editKinds are the event kinds that edit a field value or a component's own UI state (field
// input, a slider commit, a date pick, an editable-table cell, focus/blur validation, a popover
// opening or closing). They never run an action, so one from an older generation still applies
// while the component at its path is the same field. Every other kind (click, action, activate,
// keydown, submit...) can trigger an action plan and is dropped when stale.
var editKinds = map[string]bool{
	"input": true, "change": true, "set": true, "local": true, "commit": true, "select": true,
	"cell": true, "focus": true, "blur": true, "open": true, "close": true, "dismiss": true,
}

func fieldKind(kind string) bool { return editKinds[kind] }

// handle runs a browser event and returns the new render. gen is the source generation of the
// render the event came from (0: not sent). An event from an older generation runs only if it
// is a field edit whose field still exists with the same identity; anything else (a click, an
// action) is dropped without running its handler, so a stale "Approve" can't fire whatever now
// sits at that path. An action-kind event with no generation is dropped too. A dropped event
// answers with the current render.
func (ss *session) handle(id, kind string, gen uint64, value lang.Value, data map[string]string) (html string, version, curGen uint64, openURLs []string) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.lastSeen.Store(time.Now().UnixNano())
	ss.syncLocked()
	stale := gen != 0 && gen != ss.gen
	dropped := func() (string, uint64, uint64, []string) {
		ss.srv.tr.log("ss.handle", "view", ss.id, "page", ss.page, "kind", kind, "hid", id, "gen", gen, "out", "dropped", "ver", ss.version, "curGen", ss.gen)
		return ss.html, ss.version, ss.gen, nil
	}
	switch {
	case kind == "mode":
		// The browser's prefers-color-scheme, sent by oui.js when the daemon follows it.
		m, _ := value.(string)
		if ss.srv.opts.Mode != theme.System || !theme.ValidMode(m) || m == ss.colorMode {
			return dropped()
		}
		ss.colorMode = m
	case kind == "ui":
		// Only keys the current render issued: a page can't grow the session's UI state with
		// arbitrary keys, and a key of a component that is gone is ignored.
		for k, v := range data {
			if _, ok := ss.uiIssued[k]; ok {
				ss.ui[k] = v
			}
		}
	case (stale || gen == 0) && !fieldKind(kind):
		return dropped()
	case stale && (ss.regByGen[gen] == nil || ss.regByGen[gen].Identity(id) == "" || ss.regByGen[gen].Identity(id) != ss.reg.Identity(id)):
		return dropped()
	default:
		if h := ss.reg.Lookup(id, kind); h != nil {
			func() {
				defer func() {
					// A panicking handler must not kill the session; status shows it.
					if r := recover(); r != nil {
						ss.recordEventErrLocked(id, kind, r)
					}
				}()
				ss.inHandler = true
				defer func() { ss.inHandler = false }()
				h(render.Event{Kind: kind, Value: value, Data: data})
			}()
		}
	}
	ss.renderLocked()
	ss.srv.tr.log("ss.handle", "view", ss.id, "page", ss.page, "kind", kind, "hid", id, "gen", gen, "out", "applied", "ver", ss.version, "curGen", ss.gen)
	urls := ss.openURLs
	ss.openURLs = nil
	return ss.html, ss.version, ss.gen, urls
}

// recordEventErrLocked keeps a handler panic for status (the latest 20).
func (ss *session) recordEventErrLocked(id, kind string, r any) {
	comp, _, _ := strings.Cut(ss.reg.Identity(id), "\x00")
	e := render.RenderError{Kind: "event-error", Component: comp, Path: id,
		Message: fmt.Sprintf("the %s event failed: %v", kind, r)}
	ss.eventErrs = append(ss.eventErrs, e)
	if len(ss.eventErrs) > 20 {
		ss.eventErrs = ss.eventErrs[len(ss.eventErrs)-20:]
	}
}

// subscribe adds an SSE listener. handleSSE checked the session's credential, which only the
// page HTML carries, so a connection means a browser that loaded the page: the session's tools
// may run.
// It returns nil for a view already closed (dropIfIdle): the browser then gets "gone".
func (ss *session) subscribe() chan push {
	ss.subsMu.Lock()
	defer ss.subsMu.Unlock()
	if ss.closed {
		ss.srv.tr.log("ss.sse.gone", "view", ss.id, "page", ss.page)
		return nil
	}
	ss.arm()
	ch := make(chan push, 1)
	ss.subs[ch] = true
	ss.srv.tr.log("ss.sse.sub", "view", ss.id, "page", ss.page, "subs", len(ss.subs))
	return ch
}

// closeIfIdle closes the view for new browsers if it has none connected (and, with before set,
// was last seen before it), checked under the same lock as subscribe: a browser that
// connects in between keeps its view (formal/Views.tla, EvictOnlyIdle).
func (ss *session) closeIfIdle(before int64) bool {
	ss.subsMu.Lock()
	defer ss.subsMu.Unlock()
	if ss.closed || len(ss.subs) > 0 || before != 0 && ss.lastSeen.Load() >= before {
		return false
	}
	ss.closed = true
	ss.srv.tr.log("views.close", "view", ss.id, "page", ss.page)
	return true
}

func (ss *session) unsubscribe(ch chan push) {
	ss.subsMu.Lock()
	delete(ss.subs, ch)
	ss.srv.tr.log("ss.sse.close", "view", ss.id, "page", ss.page, "subs", len(ss.subs))
	ss.subsMu.Unlock()
	ss.lastSeen.Store(time.Now().UnixNano())
}

func (ss *session) subscribers() int {
	ss.subsMu.Lock()
	defer ss.subsMu.Unlock()
	return len(ss.subs)
}

func (ss *session) shutdown() {
	ss.close()
	ss.rt.Close()
}

// The methods below implement render.Host.

func (ss *session) Streaming() bool    { return ss.rendered != nil && ss.rendered.Streaming }
func (ss *session) QueryLoading() bool { return ss.rendered != nil && ss.rendered.Loading }

func (ss *session) GetFieldValue(form, name string) lang.Value {
	v, _ := ss.rt.FieldValue(form, name)
	return v
}

func (ss *session) SetFieldValue(form, componentType, name string, value lang.Value, save bool) {
	ss.rt.SetFieldValue(form, componentType, name, value)
}

func (ss *session) StateFieldValue(form, name string, value lang.Value) lang.Value {
	return ss.rt.ResolveField(form, name, value).Value
}

func (ss *session) SetStateField(form, name string, prop, value lang.Value, componentType string) {
	ss.rt.SetField(form, componentType, ss.rt.ResolveField(form, name, prop), value)
}

func (ss *session) RegisterValidation(form, name string, rules lang.Value) {
	rt := ss.rt
	ss.RegisterValidationFunc(form, name, rules, func() lang.Value {
		v, _ := rt.FieldValue(form, name)
		return v
	})
}

func (ss *session) RegisterValidationFunc(form, name string, rules lang.Value, getValue func() lang.Value) {
	parsed := lang.ParseStructuredRules(rules)
	if len(parsed) == 0 {
		return
	}
	if ss.seenFields[form] == nil {
		ss.seenFields[form] = map[string]bool{}
	}
	ss.seenFields[form][name] = true
	if ss.validators[form] == nil {
		ss.validators[form] = map[string]bool{}
	}
	ss.validators[form][name] = true
	ss.rt.FormValidator(form).RegisterField(name, parsed, getValue)
}

func (ss *session) ValidateField(form, name string, value, rules lang.Value) bool {
	return ss.rt.FormValidator(form).ValidateField(name, value, lang.ParseStructuredRules(rules))
}

func (ss *session) ValidateForm(form string) bool { return ss.rt.FormValidator(form).ValidateForm() }

func (ss *session) ClearFieldError(form, name string) {
	ss.rt.FormValidator(form).ClearFieldError(name)
}

func (ss *session) FieldError(form, name string) string {
	return ss.rt.FormValidator(form).FieldError(name)
}

func (ss *session) TriggerAction(userMessage, form string, plan *lang.ActionPlan) {
	var action lang.Value
	if plan != nil {
		action = plan
	}
	ss.TriggerActionValue(userMessage, form, action)
}

func (ss *session) TriggerActionValue(userMessage, form string, action lang.Value) {
	ctx, cancel := context.WithTimeout(ss.ctx, 30*time.Second)
	defer cancel()
	gen, hash := ss.gen, ss.srcHash
	// Tool calls (mutations) can be slow: run the plan without the session lock (the runtime
	// has its own, released during tool calls), so pushes, status and other requests go on.
	unlocked := ss.inHandler
	if unlocked {
		ss.inHandler = false
		ss.mu.Unlock()
		defer func() {
			ss.mu.Lock()
			ss.inHandler = true
		}()
	}
	events, _ := ss.rt.Dispatch(ctx, action, lang.DispatchOptions{Label: userMessage, FormName: form})
	if unlocked {
		ss.mu.Lock()
		defer ss.mu.Unlock() // runs before the relock above
	}
	for _, e := range events {
		b, _ := json.Marshal(e)
		ss.srv.events.Append(ss.page, ss.id, b, gen, hash)
		if e.Type == lang.StepOpenURL && e.Params != nil {
			if u, ok := e.Params.Value("url").(string); ok && safeURL(u) {
				ss.openURLs = append(ss.openURLs, u)
			}
		}
	}
}

// TextReady reports whether text leaves render without waiting for the engine's cold start
// (render.TextReadier): pane templates that need text are sent only then.
func (ss *session) TextReady() bool { return ss.srv.textReady.Load() }

func (ss *session) Text(leaf string, props any, env *render.TextEnv) (string, error) {
	var e textjs.Env
	if env != nil {
		e.Mode = env.Mode
		for _, s := range env.Sources {
			e.Sources = append(e.Sources, textjs.Source{Title: s.Title, SourceName: s.SourceName, URL: s.URL})
		}
	}
	out, err := ss.srv.text.RenderLeafEnv(context.Background(), leaf, props, e)
	if err != nil {
		return "", err
	}
	return out, nil
}

func (ss *session) UIState(key string) (string, bool) {
	v, ok := ss.ui[key]
	return v, ok
}

func (ss *session) SetUIState(key, v string) { ss.ui[key] = v }

// Mount implements render.Mounter: React's mount identity for the element at path.
func (ss *session) Mount(path, componentType string) uint64 {
	ss.seen[path] = true
	in, ok := ss.inst[path]
	if ok && in.typ == componentType {
		return in.seq
	}
	if ok {
		// A different component at the same path: React remounts it and its subtree.
		ss.dropSubtreeLocked(path)
	}
	ss.instSeq++
	ss.inst[path] = instance{typ: componentType, seq: ss.instSeq}
	return ss.instSeq
}

// LastValid implements render.LastValider.
func (ss *session) LastValid(path string, seq uint64) *lang.Element {
	if in, ok := ss.inst[path]; ok && in.seq == seq {
		return in.last
	}
	return nil
}

// SetLastValid implements render.LastValider.
func (ss *session) SetLastValid(path string, seq uint64, el *lang.Element) {
	if in, ok := ss.inst[path]; ok && in.seq == seq {
		in.last = el
		ss.inst[path] = in
	}
}

// Remount implements render.Remounter: an error boundary remounts its subtree.
func (ss *session) Remount(path, componentType string) uint64 {
	ss.dropSubtreeLocked(path)
	ss.instSeq++
	ss.inst[path] = instance{typ: componentType, seq: ss.instSeq}
	return ss.instSeq
}

func under(p, root string) bool {
	return p == root || len(p) > len(root) && p[:len(root)] == root && p[len(root)] == '.'
}

// dropSubtreeLocked forgets the instances at and below path and the UI state they own.
func (ss *session) dropSubtreeLocked(path string) {
	for p := range ss.inst {
		if under(p, path) {
			delete(ss.inst, p)
		}
	}
	for k, owner := range ss.uiOwner {
		if under(owner, path) {
			delete(ss.ui, k)
			delete(ss.uiOwner, k)
		}
	}
}

// sweepLocked ends the instances the last render did not mount (React unmounted them) and
// deletes the UI state they owned, so a component that comes back starts fresh, as a React
// remount does, and the UI state stays bounded by what is on the page.
func (ss *session) sweepLocked(issued map[string]string) {
	for p := range ss.inst {
		if !ss.seen[p] {
			delete(ss.inst, p)
		}
	}
	for k, owner := range issued {
		ss.uiOwner[k] = owner
	}
	alive := func(owner string) bool { _, ok := ss.inst[owner]; return ok || owner == "r" }
	for k := range ss.ui {
		if owner, ok := ss.uiOwner[k]; !ok || !alive(owner) {
			delete(ss.ui, k)
		}
	}
	for k, owner := range ss.uiOwner {
		if !alive(owner) {
			delete(ss.uiOwner, k)
		}
	}
}

// parseValue turns a posted value into a lang value. Behaviors and widgets post JSON in j
// (oui.js takes it from OUI.send's "j:<JSON>" values); native fields post their text in v,
// which stays text whatever it starts with.
func parseValue(form url.Values) lang.Value {
	if j, ok := form["j"]; ok && len(j) > 0 {
		if x, err := lang.ParseJSON([]byte(j[0])); err == nil {
			return x
		}
		return nil
	}
	if v, ok := form["v"]; ok && len(v) > 0 {
		return v[0]
	}
	return nil
}

func itoa(v uint64) string { return strconv.FormatUint(v, 10) }
