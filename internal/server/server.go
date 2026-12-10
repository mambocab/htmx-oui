// Package server is the htmx-oui daemon: it watches a directory of .oui files, serves each as a
// live page, runs one runtime session per page view, and exposes a small API for the CLI.
package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mambocab/htmx-oui/assets"
	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/libs"
	"github.com/mambocab/htmx-oui/internal/render"
	"github.com/mambocab/htmx-oui/internal/textjs"
	"github.com/mambocab/htmx-oui/internal/theme"
	"github.com/mambocab/htmx-oui/internal/watch"
	"github.com/mambocab/htmx-oui/internal/widgets"
)

var errNoPage = errors.New("no such page")

// Options configures a Server.
type Options struct {
	Dir            string
	Addr           string   // listen address, default 127.0.0.1:7323
	Library        string   // default library for files without a // lib: comment
	WidgetDirs     []string // widgets dirs: widgets and the libraries they use (ADR 0008, 0010)
	AllowHosts     []string // extra Host header values to serve, HOST or HOST:PORT (ADR 0008)
	AllowExecTools bool
	// Mode is the theme mode pages show: "light", "dark", or "system" (the default) to follow
	// each browser's prefers-color-scheme (docs/adr/0012).
	Mode string
	// Theme holds the token overrides of the --theme file; nil for upstream's default theme.
	Theme *theme.Theme
	// ThemeFile is the --theme file's path, for status.
	ThemeFile string
	// Static makes a server for one-off rendering: no state directory, events kept in memory.
	Static bool
	Logf   func(format string, args ...any)
}

// Server is the daemon.
type Server struct {
	opts  Options
	token string
	// probeLimit bounds how long a status probe waits for its queries (5 s unless a test
	// changes it).
	probeLimit time.Duration
	// vmu guards renderLibs, widgets and widgetsErr, which change when the widgets dirs do.
	vmu        sync.RWMutex
	renderLibs map[string]*render.Library
	widgets    *widgets.Set // widgets from WidgetDirs; nil without any
	widgetsErr string       // why the widgets dirs' latest change wasn't loaded; "" when it was
	// widgetsStamp is widgets.Stamp of the widgets dirs as loaded.
	widgetsStamp string
	text         *textjs.Engine
	tools        *toolDir
	events       *eventLog
	stateDir     string
	versionCtr   atomic.Uint64
	textReady    atomic.Bool // the text engine is loaded and primed (pane templates use it only then)

	mu       sync.Mutex
	pages    map[string]*page
	sessions map[string]*session
	url      string
	// pageLocks serializes the writers of a page's program: patch, stream, the watcher's
	// reports (Server.Run) and the API's catch-up read (formal/FileSync.tla).
	pageLocks map[string]*pageLock
	// pageSets makes each setPage one step per page: the page record and every view's program
	// change together, so two setPage calls can't reach the views in the other order.
	pageSets map[string]*sync.Mutex
	// tr is the trace log (trace.go): nil unless HTMX_OUI_TRACE is set.
	tr *tracer
	// loads numbers page loads for the trace.
	loads atomic.Uint64
	// hubs are the open SSE hubs (hub.go): one stream per browser for all its views.
	hubs hubSet
}

// pageLock is a page's writer lock. It records what holds it, so catchUp can wait for the
// watcher's report being applied (short) but not for a patch or stream (which can be long).
type pageLock struct {
	mu     sync.Mutex
	cond   *sync.Cond
	holder string // "" when free; "patch", "stream", "apply" (a watcher report), "catchup"
}

func newPageLock() *pageLock {
	lk := &pageLock{}
	lk.cond = sync.NewCond(&lk.mu)
	return lk
}

// lock waits until the page is free and takes it for holder.
func (lk *pageLock) lock(holder string) {
	lk.mu.Lock()
	for lk.holder != "" {
		lk.cond.Wait()
	}
	lk.holder = holder
	lk.mu.Unlock()
}

// lockUnlessWriting takes the page for holder, first waiting out a watcher report being
// applied. It gives up (false) while a patch or stream holds the page.
func (lk *pageLock) lockUnlessWriting(holder string) bool {
	lk.mu.Lock()
	defer lk.mu.Unlock()
	for lk.holder == "apply" {
		lk.cond.Wait()
	}
	if lk.holder != "" {
		return false
	}
	lk.holder = holder
	return true
}

func (lk *pageLock) unlock() {
	lk.mu.Lock()
	lk.holder = ""
	lk.cond.Broadcast()
	lk.mu.Unlock()
}

// maxViewsPerPage caps the browser views (sessions) kept per page; a new view beyond it closes
// the least recently seen view that has no browser connected.
const maxViewsPerPage = 16

// page is a page's program as loaded. It is not changed once made: setPage replaces it.
type page struct {
	name      string
	src       string
	lib       string
	streaming bool
}

// New creates a server; call Run to start it.
func New(opts Options) (*Server, error) {
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:7323"
	}
	if opts.Library == "" {
		opts.Library = "default"
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	if opts.Mode == "" {
		opts.Mode = theme.System
		if opts.Static {
			opts.Mode = theme.Light // ThemeProvider's default; a file has no server to follow the browser
		}
	}
	if opts.Mode != theme.System && !theme.ValidMode(opts.Mode) {
		return nil, fmt.Errorf("unknown mode %q: light, dark or system", opts.Mode)
	}
	if !opts.Static {
		if fi, err := os.Stat(opts.Dir); err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("no directory %s", opts.Dir)
		}
	}
	abs, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, err
	}
	opts.Dir = abs
	s := &Server{
		opts:       opts,
		token:      newToken(),
		renderLibs: map[string]*render.Library{},
		text:       textjs.Default(),
		tools:      &toolDir{dir: filepath.Join(abs, "tools"), allowExec: opts.AllowExecTools, timeout: 30 * time.Second},
		stateDir:   filepath.Join(abs, ".htmx-oui"),
		pages:      map[string]*page{},
		sessions:   map[string]*session{},
		pageLocks:  map[string]*pageLock{},
		pageSets:   map[string]*sync.Mutex{},
	}
	go func() {
		if s.text.WaitPrimed(context.Background()) == nil {
			s.textReady.Store(true)
		}
	}()
	if opts.Static {
		s.events = newEventLog("")
	} else {
		s.tr = newTracer()
		// The state dir holds the run token and what the human typed: owner only.
		if err := os.MkdirAll(s.stateDir, 0o700); err != nil {
			return nil, err
		}
		if err := os.Chmod(s.stateDir, 0o700); err != nil {
			return nil, err
		}
		s.events = newEventLog(s.stateDir)
		s.events.tr = s.tr
	}
	s.opts.WidgetDirs = nil
	for _, d := range opts.WidgetDirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			return nil, err
		}
		s.opts.WidgetDirs = append(s.opts.WidgetDirs, abs)
	}
	s.widgetsStamp = widgets.Stamp(s.opts.WidgetDirs...)
	if s.widgets, s.renderLibs, err = loadWidgets(s.opts.WidgetDirs); err != nil {
		return nil, err
	}
	return s, nil
}

// loadWidgets reads the widgets dirs (none: no widgets) and builds the render libraries with
// their widgets.
func loadWidgets(dirs []string) (*widgets.Set, map[string]*render.Library, error) {
	set, err := widgets.Load(dirs...)
	if err != nil {
		return nil, nil, err
	}
	rls := map[string]*render.Library{}
	for _, n := range libs.Names {
		lib, err := set.Library(n)
		if err != nil {
			return nil, nil, err
		}
		rl := render.NewLibrary(n, lib)
		for _, w := range set.Widgets() {
			rl.Register(w.Name, render.Widget(w.Actions, w.Bindable))
		}
		rls[n] = rl
	}
	return set, rls, nil
}

// watchWidgets loads the widgets dirs again when their files change (ADR 0010). A change is
// loaded once the files have been the same for two polls, so a write in progress isn't read.
// Dirs that don't load (a half-made widget, bad JSON, two dirs declaring one widget) leave the
// loaded widgets in place; `status` shows the reason as widgetsError until a later change
// loads.
func (s *Server) watchWidgets(ctx context.Context, every time.Duration) {
	seen := s.widgetsStamp
	tk := time.NewTicker(every)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		cur := widgets.Stamp(s.opts.WidgetDirs...)
		if cur != seen {
			seen = cur
			continue
		}
		if cur != s.widgetsStamp {
			s.widgetsStamp = cur
			s.reloadWidgets()
		}
	}
}

func (s *Server) reloadWidgets() {
	set, rls, err := loadWidgets(s.opts.WidgetDirs)
	s.vmu.Lock()
	if err != nil {
		s.widgetsErr = err.Error()
	} else {
		s.widgets, s.renderLibs, s.widgetsErr = set, rls, ""
	}
	s.vmu.Unlock()
	if err != nil {
		s.opts.Logf("widgets dir changed and was not loaded: %v", err)
		return
	}
	s.opts.Logf("widgets dir changed: loaded %s", strings.Join(s.opts.WidgetDirs, ", "))
	// Views hold the old library and their pages ran the old scripts: close them, and open
	// pages load again for a new view.
	s.mu.Lock()
	var all []*session
	for _, ss := range s.sessions {
		all = append(all, ss)
	}
	s.mu.Unlock()
	for _, ss := range all {
		ss.reload.Store(true)
		s.dropSessionFor("widgets", ss)
	}
}

// Widgets returns the widgets loaded from the widgets dirs (nil without any).
func (s *Server) Widgets() *widgets.Set {
	s.vmu.RLock()
	defer s.vmu.RUnlock()
	return s.widgets
}

func (s *Server) renderLib(name string) *render.Library {
	s.vmu.RLock()
	defer s.vmu.RUnlock()
	return s.renderLibs[name]
}

func (s *Server) widgetsError() string {
	s.vmu.RLock()
	defer s.vmu.RUnlock()
	return s.widgetsErr
}

func (s *Server) nextVersion() uint64 { return s.versionCtr.Add(1) }

// langTools is a session's tool provider. Executable tools wait for armed (see session.arm).
// Names is left nil: the tools folder is read on every call, so a tool added or removed while
// the daemon runs is found (or reported missing) without a reload.
func (s *Server) langTools(armed <-chan struct{}) *lang.Tools {
	return &lang.Tools{
		Call: func(ctx context.Context, name string, args lang.Value) (lang.Value, error) {
			v, err := s.tools.Call(ctx, name, lang.ToGo(args), armed)
			var nf ErrToolNotFound
			if errors.As(err, &nf) {
				return nil, &lang.ToolNotFoundError{Tool: nf.Name, Available: nf.Available}
			}
			if err != nil {
				return nil, err
			}
			return lang.FromGo(v), nil
		},
	}
}

func (s *Server) getPage(name string) *page {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pages[name]
}

func (s *Server) session(id string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

func (s *Server) pageSessions(name string) []*session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pageSessionsLocked(name)
}

func (s *Server) pageSessionsLocked(name string) []*session {
	var out []*session
	for _, ss := range s.sessions {
		if ss.page == name {
			out = append(out, ss)
		}
	}
	return out
}

// pageLock returns the lock that serializes the writers of a page.
func (s *Server) pageLock(name string) *pageLock {
	s.mu.Lock()
	defer s.mu.Unlock()
	lk := s.pageLocks[name]
	if lk == nil {
		lk = newPageLock()
		s.pageLocks[name] = lk
	}
	return lk
}

func (s *Server) pageSet(name string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.pageSets[name]
	if m == nil {
		m = &sync.Mutex{}
		s.pageSets[name] = m
	}
	return m
}

// settleWait is catchUp's pause between two reads of a file (tests replace it).
var settleWait = func(name string) { time.Sleep(20 * time.Millisecond) }

// catchUp loads NAME.oui when the file on disk differs from the page as loaded, so a command
// run right after a write answers for what was written (the watcher reports a change only once
// the file has settled). It waits for a watcher report being applied, and gives up while a
// patch or stream holds the page. A missing file is left to the watcher, which reports a
// removal only once it lasts; so is an empty file replacing content (possibly
// truncate-then-write) and a file that is still changing.
func (s *Server) catchUp(name string) {
	if s.opts.Static {
		return
	}
	p, err := s.pagePath(name)
	if err != nil {
		return
	}
	b, err := watch.ReadPage(s.opts.Dir, p)
	if err != nil {
		return
	}
	if s.tr != nil {
		s.tr.log("fs.cu.start", "page", name, "h", textHash(b))
	}
	lk := s.pageLock(name)
	if !lk.lockUnlessWriting("catchup") {
		s.tr.log("fs.cu.try", "page", name, "got", false)
		return // a patch or stream is writing the page
	}
	s.tr.log("fs.cu.try", "page", name, "got", true)
	defer lk.unlock()
	for range 5 {
		pg := s.getPage(name)
		if pg != nil && (pg.streaming || pg.src == string(b)) ||
			pg != nil && len(bytes.TrimSpace(b)) == 0 && strings.TrimSpace(pg.src) != "" {
			s.tr.log("fs.cu.check", "page", name, "stop", true)
			return
		}
		s.tr.log("fs.cu.check", "page", name, "stop", false)
		settleWait(name)
		b2, err := watch.ReadPage(s.opts.Dir, p)
		if err != nil {
			s.tr.log("fs.cu.fail", "page", name)
			return
		}
		if bytes.Equal(b, b2) {
			s.setPageAs("cu", name, string(b), false)
			s.tr.log("fs.cu.done", "page", name)
			return
		}
		if s.tr != nil {
			s.tr.log("fs.cu.reread", "page", name, "h", textHash(b2))
		}
		b = b2
	}
}

// applyChange applies a settled state the watcher reported, under the page lock, and only if
// the file still holds it: a patch, stream or catch-up may have loaded a newer write since the
// watcher read it (that write raises a report of its own). It reports whether the page
// changed.
func (s *Server) applyChange(c watch.Change) (changed bool) {
	lk := s.pageLock(c.Name)
	lk.lock("apply")
	defer lk.unlock()
	b, err := watch.ReadPage(s.opts.Dir, c.Path)
	if c.Removed {
		if !errors.Is(err, fs.ErrNotExist) {
			s.tr.log("fs.apply", "page", c.Name, "removed", true, "applied", false)
			return false
		}
		s.tr.log("fs.remove", "page", c.Name)
		s.removePage(c.Name)
		return true
	}
	if err != nil || !bytes.Equal(b, c.Content) {
		if s.tr != nil {
			s.tr.log("fs.apply", "page", c.Name, "h", textHash(c.Content), "applied", false)
		}
		return false
	}
	return s.setPageAs("run", c.Name, string(c.Content), false)
}

// setPage updates a page's program and gives it to every view of the page, in one step per
// page: a view registered before the record changes gets the program from here, one
// registered after reads it (newSession). Setting the program a page already has does
// nothing, and returns false.
func (s *Server) setPage(name, src string, streaming bool) bool {
	return s.setPageAs("direct", name, src, streaming)
}

// setPageAs is setPage for the trace log: actor names the caller ("patch", "stream",
// "restore", "run" for a watcher report, "cu" for catchUp, "scan" at start, "direct" for
// others).
func (s *Server) setPageAs(actor, name, src string, streaming bool) bool {
	lib := libs.FromSource(src, s.opts.Library)
	set := s.pageSet(name)
	set.Lock()
	defer set.Unlock()
	s.mu.Lock()
	pg := s.pages[name]
	if pg != nil && pg.src == src && pg.streaming == streaming {
		if s.tr != nil {
			s.tr.log("fs.setpage", "page", name, "actor", actor, "h", textHash([]byte(src)), "streaming", streaming, "changed", false)
		}
		s.mu.Unlock()
		return false
	}
	if streaming && pg != nil && libs.PartialDirective(src) {
		lib = pg.lib // the first line may still become a "// lib:" comment
	}
	libChanged := pg != nil && pg.lib != lib
	// A new value, not an update in place: readers hold the page they got from getPage.
	s.pages[name] = &page{name: name, src: src, lib: lib, streaming: streaming}
	views := s.pageSessionsLocked(name)
	if s.tr != nil {
		ids := make([]string, 0, len(views))
		for _, ss := range views {
			ids = append(ids, ss.id)
		}
		s.tr.log("fs.setpage", "page", name, "actor", actor, "h", textHash([]byte(src)), "streaming", streaming,
			"changed", true, "created", pg == nil, "libChanged", libChanged, "views", ids)
	}
	s.mu.Unlock()
	if !streaming {
		// Register the code languages the page uses in the text engine now, in the background,
		// rather than on the first render that needs one (under a session lock).
		if langs := codeLanguages(src); len(langs) > 0 {
			go s.text.Prewarm(langs)
		}
	}
	for _, ss := range views {
		if libChanged {
			s.dropSessionFor("lib", ss) // the browser reconnects to a fresh session on reload
			continue
		}
		ss.setSource(src, streaming)
	}
	s.tr.log("fs.views", "page", name, "actor", actor)
	return true
}

func (s *Server) removePage(name string) {
	s.mu.Lock()
	delete(s.pages, name)
	s.mu.Unlock()
	for _, ss := range s.pageSessions(name) {
		s.dropSessionFor("removed", ss)
	}
}

func (s *Server) dropSession(ss *session) { s.dropSessionFor("other", ss) }

// dropSessionFor is dropSession for the trace log, which records why: "evict", "idle", "lib",
// "removed", "widgets" or "other".
func (s *Server) dropSessionFor(why string, ss *session) {
	s.mu.Lock()
	delete(s.sessions, ss.id)
	if s.tr != nil && ss.mode == modeView {
		s.tr.log("views.drop", "page", ss.page, "view", ss.id, "why", why)
	}
	s.mu.Unlock()
	ss.shutdown()
}

// prewarmText renders a Markdown document with a fenced code block and a CodeBlock once, in
// the background, when the daemon starts: the first call of each leaf runs the bundle's lazy
// setup (markdown pipeline, highlighter), which would otherwise land on the first page that
// shows Markdown, under its session lock.
func (s *Server) prewarmText() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if s.text.WaitPrimed(ctx) != nil {
		return
	}
	s.text.RenderMarkdown("# Warm-up\n\nSome *text* with `code`, a [link](https://example.com) and a list:\n\n- one\n- two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```js\nconst x = 1;\n```\n", "")
	s.text.RenderTextContent("Warm-up *text* $x^2$.", nil)
	s.text.RenderCode("python", "def f(x):\n    return x\n")
}

// Run serves until ctx is cancelled. It fails when another daemon serves the directory, and
// stops with an error when the directory can no longer be watched.
func (s *Server) Run(ctx context.Context) error {
	release, busy, err := lockDir(s.stateDir)
	if err != nil {
		return err
	}
	if busy {
		// The holder may still be starting: give it a moment to write daemon.json.
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if info, ok := liveDaemon(s.stateDir); ok {
				return fmt.Errorf("a daemon (pid %d) already serves %s at %s", info.PID, s.opts.Dir, info.URL)
			}
		}
		return fmt.Errorf("a daemon already serves %s (it holds %s)", s.opts.Dir, filepath.Join(s.stateDir, "daemon.lock"))
	}
	defer release()
	if info, ok := liveDaemon(s.stateDir); ok {
		return fmt.Errorf("a daemon (pid %d) already serves %s at %s", info.PID, s.opts.Dir, info.URL)
	}
	// A daemon killed during a patch or stream can leave the temporary file of its write
	// (writeFileAtomic); this daemon is the only writer of those.
	if left, _ := filepath.Glob(filepath.Join(s.opts.Dir, ".*.oui.*.tmp")); len(left) > 0 {
		for _, p := range left {
			os.Remove(p)
		}
	}
	ln, err := net.Listen("tcp", s.opts.Addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			_, port, _ := net.SplitHostPort(s.opts.Addr)
			return fmt.Errorf("port %s is in use; pick another with --addr 127.0.0.1:PORT", port)
		}
		return err
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var watchErr atomic.Pointer[error]
	go s.prewarmText()
	w := watch.New(s.opts.Dir)
	w.Logf = s.opts.Logf
	initial, err := w.Scan()
	if err != nil {
		return err
	}
	for _, c := range initial {
		s.setPageAs("scan", c.Name, string(c.Content), false)
	}
	changes := make(chan watch.Change, 64)
	go func() {
		if err := w.Run(ctx, changes); err != nil {
			err = fmt.Errorf("watching %s: %w", s.opts.Dir, err)
			watchErr.Store(&err)
			cancel()
		}
	}()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case c := <-changes:
				if !s.applyChange(c) {
					break
				}
				if c.Removed {
					s.opts.Logf("removed %s", c.Name)
				} else {
					s.opts.Logf("updated %s", c.Name)
				}
			}
		}
	}()
	go s.tools.watchTools(ctx, 500*time.Millisecond, s.toolsChanged)
	go s.gc(ctx)
	if len(s.opts.WidgetDirs) > 0 {
		go s.watchWidgets(ctx, 500*time.Millisecond)
	}

	s.url = "http://" + ln.Addr().String()
	if err := s.writeDaemonFile(); err != nil {
		return err
	}
	defer s.removeDaemonFile()
	hs := &http.Server{Handler: newGuard(ln.Addr().String(), s.opts.AllowHosts, s.token, s.pageCredential, s.routes()), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		hs.Shutdown(sctx)
	}()
	s.opts.Logf("serving %s at %s", s.opts.Dir, s.url)
	if h, _, _ := net.SplitHostPort(ln.Addr().String()); !loopbackHost(h) {
		if len(s.opts.AllowHosts) == 0 {
			s.opts.Logf("listening beyond loopback: other machines are refused pages; name the host their browser uses with --allow-host")
		} else {
			s.opts.Logf("listening beyond loopback: anyone who reaches this port as %s can open and answer the pages", strings.Join(s.opts.AllowHosts, ", "))
		}
	}
	for _, name := range s.pageNames() {
		s.opts.Logf("  %s/p/%s", s.url, name)
	}
	err = hs.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		if err := watchErr.Load(); err != nil {
			return *err
		}
		return nil
	}
	return err
}

// toolsChanged refetches, in every view, the queries that use a tool whose file was added,
// changed or removed; the views re-render when the results arrive.
func (s *Server) toolsChanged(names []string) {
	s.opts.Logf("tools changed: %s", strings.Join(names, ", "))
	s.mu.Lock()
	var all []*session
	for _, ss := range s.sessions {
		all = append(all, ss)
	}
	s.mu.Unlock()
	for _, ss := range all {
		ss.rt.RefetchTools(names)
	}
}

// URL is the server's base URL once Run has started listening.
func (s *Server) URL() string { return s.url }

// Token is the per-run token CLI calls must send.
func (s *Server) Token() string { return s.token }

// DaemonInfo is written to <dir>/.htmx-oui/daemon.json for the CLI: where the daemon listens,
// the token the agent API needs, and the settings check and prompt follow.
type DaemonInfo struct {
	URL            string   `json:"url"`
	Token          string   `json:"token"`
	PID            int      `json:"pid"`
	Library        string   `json:"library"`
	Widgets        []string `json:"widgets,omitempty"`
	AllowExecTools bool     `json:"allowExecTools,omitempty"`
}

// liveDaemon reads stateDir/daemon.json and reports whether the daemon it names answers.
func liveDaemon(stateDir string) (DaemonInfo, bool) {
	var info DaemonInfo
	b, err := os.ReadFile(filepath.Join(stateDir, "daemon.json"))
	if err != nil || json.Unmarshal(b, &info) != nil || info.URL == "" {
		return info, false
	}
	req, err := http.NewRequest(http.MethodGet, info.URL+"/api/pages", nil)
	if err != nil {
		return info, false
	}
	req.Header.Set("X-Oui-Token", info.Token)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return info, false
	}
	resp.Body.Close()
	return info, resp.StatusCode == http.StatusOK
}

// removeDaemonFile removes daemon.json if it still names this daemon.
func (s *Server) removeDaemonFile() {
	p := filepath.Join(s.stateDir, "daemon.json")
	var info DaemonInfo
	if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &info) == nil && info.Token == s.token {
		os.Remove(p)
	}
}

func (s *Server) writeDaemonFile() error {
	b, _ := json.MarshalIndent(DaemonInfo{URL: s.url, Token: s.token, PID: os.Getpid(), Library: s.opts.Library,
		Widgets: s.opts.WidgetDirs, AllowExecTools: s.opts.AllowExecTools}, "", "  ")
	p := filepath.Join(s.stateDir, "daemon.json")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (s *Server) pageNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for n := range s.pages {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// gc closes sessions whose browser has been gone for a while.
func (s *Server) gc(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.dropIdle(time.Now().Add(-5 * time.Minute).UnixNano())
		}
	}
}

// dropIdle closes the sessions with no browser connected that were last seen before cutoff.
func (s *Server) dropIdle(cutoff int64) {
	s.mu.Lock()
	var dead []*session
	for _, ss := range s.sessions {
		if ss.closeIfIdle(cutoff) {
			dead = append(dead, ss)
		}
	}
	s.mu.Unlock()
	for _, ss := range dead {
		s.dropSessionFor("idle", ss)
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /p/{name}", s.handlePage)
	mux.HandleFunc("POST /ev", s.handleEvent)
	mux.HandleFunc("POST /client-error", s.handleClientError)
	mux.HandleFunc("GET /sse", s.handleSSE)
	mux.HandleFunc("GET /hub", s.handleHub)
	mux.HandleFunc("POST /hub/attach", s.handleHubAttach)
	mux.HandleFunc("POST /hub/detach", s.handleHubDetach)
	mux.HandleFunc("GET /assets/", s.handleAsset)
	mux.HandleFunc("GET /vendor/", s.handleVendor)
	mux.HandleFunc("GET /widgets/", s.handleWidget)
	mux.HandleFunc("GET /api/pages", s.apiPages)
	mux.HandleFunc("GET /api/page/{name}", s.apiPage)
	mux.HandleFunc("GET /api/prompt", s.apiPrompt)
	mux.HandleFunc("GET /api/status/{name}", s.apiStatus)
	mux.HandleFunc("GET /api/state/{name}", s.apiState)
	mux.HandleFunc("GET /api/events/{name}", s.apiEvents)
	mux.HandleFunc("POST /api/events/{name}", s.apiAck)
	mux.HandleFunc("POST /api/patch/{name}", s.apiPatch)
	mux.HandleFunc("POST /api/stream/{name}", s.apiStream)
	if s.tr != nil {
		mux.HandleFunc("POST /trace", s.handleTrace)
	}
	return mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	// The index follows --mode and --theme as the pages do; it has no text that depends on
	// the mode, so "system" is left to the CSS.
	html := `<html style="color-scheme: light dark">`
	if theme.ValidMode(s.opts.Mode) {
		html = `<html data-openui-theme="` + s.opts.Mode + `" style="color-scheme: ` + s.opts.Mode + `">`
	}
	b.WriteString("<!DOCTYPE html>" + html + "<head><meta charset=\"utf-8\"><title>htmx-oui</title><link rel=\"stylesheet\" href=\"/assets/upstream/openui.css\"><link rel=\"stylesheet\" href=\"/assets/page.css\">" +
		s.opts.Theme.HeadHTML(s.opts.Mode) + "</head><body><div class=\"openui-card openui-card-card openui-card-standard\"><div class=\"openui-header\"><div class=\"openui-header-top\"><div class=\"openui-header-top-left\">htmx-oui</div></div><div class=\"openui-header-bottom\">")
	b.WriteString(htmlEscape(s.opts.Dir))
	b.WriteString("</div></div><ul>")
	for _, n := range s.pageNames() {
		b.WriteString(`<li><a href="/p/` + url.PathEscape(n) + `">` + htmlEscape(n) + "</a></li>")
	}
	b.WriteString("</ul></div></body></html>")
	if s.opts.Mode == theme.System {
		w.Header().Set("Accept-CH", "Sec-CH-Prefers-Color-Scheme") // pages opened from here get it
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, b.String())
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	// Another site can't open views of a page from its own (each one is a session the daemon
	// keeps), and neither can another local port (same-site: another app on localhost);
	// following a link to the page from either still works.
	if site := r.Header.Get("Sec-Fetch-Site"); (site == "cross-site" || site == "same-site") &&
		(r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document") {
		http.Error(w, "loading this page from another site is refused", http.StatusForbidden)
		return
	}
	s.catchUp(name)
	load := s.loads.Add(1)
	s.evictViews(name, load)
	if s.opts.Mode == theme.System {
		// Chromium sends the OS color scheme with requests to an origin that asked for it
		// before (Critical-CH also asks it to retry a first load without it; Chromium 158
		// retries without the hint all the same), so the first render's text leaves are in
		// the right mode. Other browsers, and a first visit, get light first; oui.js then
		// reports the mode.
		w.Header().Set("Accept-CH", "Sec-CH-Prefers-Color-Scheme")
		w.Header().Set("Critical-CH", "Sec-CH-Prefers-Color-Scheme")
		w.Header().Set("Vary", "Sec-CH-Prefers-Color-Scheme")
	}
	ss, err := s.newSessionLoad(name, modeView, s.startMode(r.Header.Get("Sec-CH-Prefers-Color-Scheme")), load)
	if err != nil {
		s.tr.log("views.nopage", "page", name, "load", load)
		noPage(w, name)
		return
	}
	ss.mu.Lock()
	body, ver, gen, charts, shown := ss.html, ss.version, ss.gen, ss.needChart, ss.colorMode
	ss.mu.Unlock()
	now, late := s.widgetScripts(body)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	doc := render.Page(body, render.PageOptions{
		Title: name, Session: ss.id, Token: ss.cred, Version: ver, Gen: gen, NeedCharts: charts,
		WidgetScripts: now, LateWidgets: late,
		Mode: s.opts.Mode, Shown: shown, ThemeHead: s.opts.Theme.HeadHTML(s.opts.Mode),
	})
	if s.tr != nil {
		// oui.js logs the browser's steps on pages that carry this flag.
		doc = strings.Replace(doc, "<body", `<body data-oui-trace=""`, 1)
	}
	io.WriteString(w, doc)
}

// startMode is the mode a new view renders in: the daemon's pinned mode, else the browser's
// from the Sec-CH-Prefers-Color-Scheme hint ("light" or "dark", quoted), else light (upstream's
// server snapshot of the system mode).
func (s *Server) startMode(hint string) string {
	if theme.ValidMode(s.opts.Mode) {
		return s.opts.Mode
	}
	if m := strings.Trim(hint, `"`); theme.ValidMode(m) {
		return m
	}
	return theme.Light
}

// evictViews closes the least recently seen views of a page with no browser connected until a
// new view fits under maxViewsPerPage.
func (s *Server) evictViews(name string, load uint64) {
	var idle []*session
	n := 0
	for _, ss := range s.pageSessions(name) {
		if ss.mode != modeView {
			continue
		}
		n++
		if ss.subscribers() == 0 {
			idle = append(idle, ss)
		}
	}
	sort.Slice(idle, func(i, j int) bool { return idle[i].lastSeen.Load() < idle[j].lastSeen.Load() })
	var tried, dropped []string
	for i := 0; n >= maxViewsPerPage && i < len(idle); i++ {
		// A browser may have connected since the count: then the view stays.
		tried = append(tried, idle[i].id)
		if idle[i].closeIfIdle(0) {
			dropped = append(dropped, idle[i].id)
			s.dropSessionFor("evict", idle[i])
			n--
		}
	}
	s.tr.log("views.evict", "page", name, "load", load, "tried", tried, "dropped", dropped)
}

// pageCredential reports whether a request to /ev or /client-error carries the credential of
// the session it names. The page HTML is the only place a session's credential appears. A
// request naming no live session passes: the handlers answer it without doing anything (the
// page reloads for a fresh session).
func (s *Server) pageCredential(r *http.Request) bool {
	ss := s.session(r.Header.Get("X-Oui-Session"))
	if ss == nil {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Oui-Token")), []byte(ss.cred)) == 1
}

func (s *Server) handleEvent(w http.ResponseWriter, r *http.Request) {
	ss := s.session(r.Header.Get("X-Oui-Session"))
	if ss == nil {
		// The session is gone (daemon restarted, GC): reload the page for a fresh one.
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ss.arm() // the guard checked the session's credential: this is the page's own script
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var data map[string]string
	if d := r.PostForm.Get("d"); d != "" {
		_ = json.Unmarshal([]byte(d), &data)
	}
	gen, _ := strconv.ParseUint(r.Header.Get("X-Oui-Gen"), 10, 64)
	s.tr.log("ss.recv", "view", ss.id, "page", ss.page, "q", r.Header.Get("X-Oui-Trace-Req"), "kind", r.PostForm.Get("k"), "hid", r.PostForm.Get("h"), "gen", gen)
	html, ver, curGen, urls := ss.handle(r.PostForm.Get("h"), r.PostForm.Get("k"), gen, parseValue(r.PostForm), data)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Oui-Version", itoa(ver))
	w.Header().Set("X-Oui-Gen", itoa(curGen))
	if len(urls) > 0 {
		// Every @OpenUrl step of the action, in order (oui.js opens each, as upstream's chat
		// does): a JSON array, percent-encoded so any URL fits in a header.
		b, _ := json.Marshal(urls)
		w.Header().Set("X-Oui-Open-Url", url.PathEscape(string(b)))
	}
	io.WriteString(w, html)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	q := r.URL.Query()
	ss := s.session(q.Get("s"))
	if ss != nil && subtle.ConstantTimeCompare([]byte(q.Get("t")), []byte(ss.cred)) != 1 {
		// The pushes carry what the page shows (form values included): only the page that
		// holds the session's credential may read them.
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if ss == nil {
		// The session is gone (daemon restarted, page file removed, library changed): one
		// "gone" event, on which oui.js reloads the page for a fresh session. A 404 would make
		// the browser retry the dead session forever. retry slows the reconnects while oui.js
		// holds back a reload it already made.
		s.tr.log("ss.sse.gone", "view", q.Get("s"))
		io.WriteString(w, "retry: 10000\nevent: gone\ndata: \n\n")
		fl.Flush()
		return
	}
	ch := ss.subscribe()
	if ch == nil {
		io.WriteString(w, "retry: 10000\nevent: gone\ndata: \n\n")
		fl.Flush()
		return
	}
	defer ss.unsubscribe(ch)
	// Send the current render so a change between page load and connect isn't missed (and
	// changes made while no browser was connected are applied now).
	ss.mu.Lock()
	ss.syncLocked()
	cur := push{version: ss.version, gen: ss.gen, event: "render", data: ss.html}
	s.tr.log("ss.sse.open", "view", ss.id, "page", ss.page, "ver", cur.version, "gen", cur.gen)
	ss.mu.Unlock()
	writeSSE(w, cur)
	fl.Flush()
	keep := time.NewTicker(25 * time.Second)
	defer keep.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ss.ctx.Done():
			if ss.reload.Load() {
				io.WriteString(w, "event: reload\ndata: \n\n")
				fl.Flush()
			}
			return
		case p := <-ch:
			s.tr.log("ss.sse.send", "view", ss.id, "page", ss.page, "ver", p.version, "gen", p.gen)
			writeSSE(w, p)
			fl.Flush()
		case <-keep.C:
			io.WriteString(w, ": keepalive\n\n")
			fl.Flush()
		}
	}
}

// sseLines splits data at CR LF, CR and LF: SSE ends a line at each of them.
var sseLines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// writeSSE writes a push; the event id is "<version>:<generation>" (oui.js reads both). The
// browser joins the data lines with LF.
func writeSSE(w io.Writer, p push) {
	fmt.Fprintf(w, "id: %d:%d\nevent: %s\n", p.version, p.gen, p.event)
	for _, line := range strings.Split(sseLines.Replace(p.data), "\n") {
		fmt.Fprintf(w, "data: %s\n", line)
	}
	io.WriteString(w, "\n")
}

// behaviorsJS concatenates assets/js/behaviors/*.js into /assets/js/oui-behaviors.js.
func behaviorsJS() string {
	var b strings.Builder
	entries, _ := fs.ReadDir(assets.FS, "js/behaviors")
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".js") {
			c, _ := assets.FS.ReadFile("js/behaviors/" + e.Name())
			b.WriteString("// " + e.Name() + "\n")
			b.Write(c)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// Asset returns an embedded asset by its served path (for standalone pages).
func Asset(p string) string {
	p = strings.TrimPrefix(p, "/")
	if p == "assets/js/oui-behaviors.js" {
		return behaviorsJS()
	}
	if strings.HasPrefix(p, "assets/") {
		p = strings.TrimPrefix(p, "assets/")
	}
	b, err := assets.FS.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(path.Clean(r.URL.Path), "/assets/")
	if strings.HasSuffix(p, ".go") || strings.HasPrefix(p, "js/ssr") {
		http.NotFound(w, r)
		return
	}
	if p == "js/oui-behaviors.js" {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		io.WriteString(w, behaviorsJS())
		return
	}
	b, err := assets.FS.ReadFile(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	serveBytes(w, p, b)
}

func (s *Server) handleVendor(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(path.Clean(r.URL.Path), "/vendor/")
	if b, ok := s.vendorFile(p); ok {
		serveBytes(w, p, b)
		return
	}
	http.NotFound(w, r)
}

// handleWidget serves the widget scripts of the widgets dirs as last loaded.
func (s *Server) handleWidget(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if b, ok := s.Widgets().File(p); ok && strings.HasPrefix(p, "widgets/") {
		serveBytes(w, p, b)
		return
	}
	http.NotFound(w, r)
}

// vendorFile resolves a path below /vendor/: a bundled library, else a library a widgets dir's
// vendor.json lists, as last loaded. Nothing else in a widgets dir is served.
func (s *Server) vendorFile(p string) ([]byte, bool) {
	if b, err := assets.FS.ReadFile("vendor/" + p); err == nil {
		return b, true
	}
	return s.Widgets().File("vendor/" + p)
}

// widgetScripts are the widget scripts (ADR 0010): the widget runtime, the libraries the
// vendor.json files list and the widget scripts. The widgets dirs alone decide the list; a
// document only decides when the page gets it: now, at page load, when the page uses a widget
// (or a vendor.json says "always"), else late, when a later render brings one. body is the
// rendered tree: the ` data-oui-island="widget"` marker can only come from the renderer, since
// document text and attribute values are escaped (quotes included).
func (s *Server) widgetScripts(body string) (now, late []string) {
	set := s.Widgets()
	if set == nil {
		return nil, nil
	}
	if set.Always || strings.Contains(body, ` data-oui-island="widget"`) {
		return set.Scripts(), nil
	}
	if len(set.Widgets()) == 0 {
		return nil, nil
	}
	return nil, set.Scripts()
}

// inline returns a served script or stylesheet for standalone pages.
func (s *Server) inline(p string) string {
	if rest, ok := strings.CutPrefix(p, "/vendor/"); ok {
		b, _ := s.vendorFile(rest)
		return string(b)
	}
	if rest, ok := strings.CutPrefix(p, "/widgets/"); ok {
		b, _ := s.Widgets().File("widgets/" + rest)
		return string(b)
	}
	return Asset(p)
}

func serveBytes(w http.ResponseWriter, p string, b []byte) {
	ct := mime.TypeByExtension(path.Ext(p))
	if path.Ext(p) == ".js" {
		ct = "text/javascript; charset=utf-8"
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(b)
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// safeURL is upstream's safeUrl (react-ui _shared/utils/safeUrl.ts): an empty URL and the
// schemes that run script in the page's origin (javascript, data, vbscript, file) are refused,
// after removing the control characters browsers ignore in a scheme.
func safeURL(u string) bool {
	t := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(u)))
	if t == "" {
		return false
	}
	i := strings.IndexByte(t, ':')
	if i < 0 {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(t[:i])) {
	case "javascript", "data", "vbscript", "file":
		return false
	}
	return true
}

// The agent API (the CLI's client commands) follows.

// writeJSON answers with v as JSON. The length is sent first, so a client has the whole answer
// once the body is flushed, before the handler returns (apiEvents relies on it).
func writeJSON(w http.ResponseWriter, v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(v)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
	w.Write(b.Bytes())
}

func (s *Server) apiPages(w http.ResponseWriter, r *http.Request) {
	type pg struct {
		Name     string `json:"name"`
		URL      string `json:"url"`
		Library  string `json:"library"`
		Sessions int    `json:"sessions"`
	}
	var out []pg
	for _, n := range s.pageNames() {
		p := s.getPage(n)
		if p == nil {
			continue // removed since pageNames
		}
		out = append(out, pg{Name: n, URL: s.url + "/p/" + url.PathEscape(n), Library: p.lib, Sessions: len(s.pageSessions(n))})
	}
	writeJSON(w, out)
}

// apiPage describes one page (as an entry of /api/pages), after catching up with its file.
func (s *Server) apiPage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.catchUp(name)
	p := s.getPage(name)
	if p == nil {
		noPage(w, name)
		return
	}
	writeJSON(w, map[string]any{"name": name, "url": s.url + "/p/" + url.PathEscape(name), "library": p.lib,
		"sessions": len(s.pageSessions(name))})
}

// liveSession returns the browser view of a page to report on: one with a browser connected,
// the most recently active first. With no view, it returns a probe: the file evaluated once,
// which the caller must shut down. A probe for status runs the JSON tools (executables are not
// run; see probeTools); one for state runs none.
func (s *Server) liveSession(name string, tools bool) (ss *session, probe bool, err error) {
	s.catchUp(name)
	connected := false
	for _, x := range s.pageSessions(name) {
		if x.mode != modeView {
			continue
		}
		c := x.subscribers() > 0
		if ss == nil || c && !connected || c == connected && x.lastSeen.Load() > ss.lastSeen.Load() {
			ss, connected = x, c
		}
	}
	if ss != nil {
		return ss, false, nil
	}
	mode := modeProbe
	if tools {
		mode = modeProbeTools
	}
	ss, err = s.newSession(name, mode)
	return ss, true, err
}

// connectedViews counts the views of a page with a browser connected.
func (s *Server) connectedViews(name string) int {
	n := 0
	for _, ss := range s.pageSessions(name) {
		if ss.mode == modeView && ss.subscribers() > 0 {
			n++
		}
	}
	return n
}

// apiStatus reports a page's problems, from the view liveSession picks. ok is false when any
// of them is present.
func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request) {
	ss, probe, err := s.liveSession(r.PathValue("name"), true)
	if err != nil {
		noPage(w, r.PathValue("name"))
		return
	}
	if probe {
		defer ss.shutdown()
		limit := s.probeLimit
		if limit == 0 {
			limit = 5 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), limit)
		ss.rt.Wait(ctx)
		cancel()
	}
	ss.mu.Lock()
	if !probe {
		ss.syncLocked()
	}
	errs := ss.rt.Errors()
	if probe {
		errs = ss.probeErrs(errs)
	}
	gen, hash, src := ss.gen, ss.srcHash, ss.src
	rerrs := append(append([]render.RenderError{}, ss.renderErrs...), ss.eventErrs...)
	var meta lang.Meta
	if p := ss.rt.Program(); p != nil {
		meta = p.Meta
	}
	lib := ss.lib.Name
	shown := ss.colorMode
	ss.mu.Unlock()
	var sessionID any = ss.id
	if probe {
		sessionID = nil
	}
	// The mode the view shows. With --mode system and no browser on the page, it is up to the
	// browser that opens it: null.
	th := map[string]any{"mode": s.opts.Mode, "shown": shown}
	if probe && s.opts.Mode == theme.System {
		th["shown"] = nil
	}
	if s.opts.ThemeFile != "" {
		th["file"] = s.opts.ThemeFile
	}

	libErr := libs.DirectiveProblem(src, s.opts.Library)
	widgetsErr := s.widgetsError()
	ok := !HasError(errs) && len(meta.Unresolved) == 0 && len(meta.Orphaned) == 0 && !meta.Incomplete &&
		libErr == "" && widgetsErr == "" && len(rerrs) == 0 && ss.client.errorCount() == 0
	out := map[string]any{
		"ok":   ok,
		"page": ss.page, "session": sessionID, "browsers": s.connectedViews(ss.page), "errors": nonNilErrs(errs),
		"url": s.url + "/p/" + url.PathEscape(ss.page), "library": lib,
		"gen": gen, "sourceHash": hash, "theme": th,
		// What will not render: references to statements that don't exist, statements root
		// doesn't reach, and a program cut off mid-statement (as `check`).
		"unresolved": nonNilStrs(meta.Unresolved), "orphans": nonNilStrs(meta.Orphaned),
		"incomplete": meta.Incomplete,
		// Problems rendering the page on the server (a component that panicked, a text leaf
		// whose JS failed or timed out, an event handler that failed) and what the browser
		// reported (script errors, chart and widget sizes).
		"render": map[string]any{"errors": rerrs},
		"client": ss.client.snapshot(),
	}
	if libErr != "" {
		out["libraryError"] = libErr
	}
	if widgetsErr != "" {
		// A widgets dir changed and didn't load; the page runs the widgets loaded before.
		out["widgetsError"] = widgetsErr
	}
	writeJSON(w, out)
}

// HasError reports whether errs holds an error (a warning is not one).
func HasError(errs []lang.Error) bool {
	for _, e := range errs {
		if e.Severity != "warning" {
			return true
		}
	}
	return false
}

func nonNilErrs(e []lang.Error) []lang.Error {
	if e == nil {
		return []lang.Error{}
	}
	return e
}

// apiState returns a page's state store and form state, from the view liveSession picks; with
// no view of the page, "session" is null and the state is the file's defaults.
func (s *Server) apiState(w http.ResponseWriter, r *http.Request) {
	ss, probe, err := s.liveSession(r.PathValue("name"), false)
	if err != nil {
		noPage(w, r.PathValue("name"))
		return
	}
	if probe {
		defer ss.shutdown()
	}
	ss.mu.Lock()
	if !probe {
		ss.syncLocked()
	}
	snap := ss.rt.Snapshot()
	ss.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	var sessionID lang.Value = ss.id
	if probe {
		sessionID = nil
	}
	var b bytes.Buffer
	json.Indent(&b, lang.AppendJSON(nil, lang.ObjectOf("page", ss.page, "session", sessionID, "state", snap)), "", "  ")
	b.WriteByte('\n')
	w.Write(b.Bytes())
}

// apiEvents returns the events after ?since=N (all without it). With ?wait=DURATION it returns
// at most one event, blocking until it is logged: the first after since=N, or with ?next=1 the
// first after the page's cursor that is not acknowledged and not being sent to another wait.
// The cursor moves only when `wait` acknowledges the event after printing it (apiAck): an
// event whose wait was killed, or whose daemon stopped, before that goes to the next wait
// again. Delivery is at least once: a crash or a killed wait can repeat an event, never skip
// one.
func (s *Server) apiEvents(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.catchUp(name)
	if s.getPage(name) == nil {
		noPage(w, name)
		return
	}
	q := r.URL.Query()
	var since uint64
	if v := q.Get("since"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			http.Error(w, "since must be an event seq (a whole number)", http.StatusBadRequest)
			return
		}
		since = n
	}
	if q.Get("wait") == "" {
		evs := s.events.Since(name, since)
		if evs == nil {
			evs = []LoggedEvent{}
		}
		writeJSON(w, evs)
		return
	}
	d, err := time.ParseDuration(q.Get("wait"))
	if err != nil {
		http.Error(w, "wait must be a duration such as 30s or 10m", http.StatusBadRequest)
		return
	}
	cursor := q.Get("next") == "1"
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		ch, unsub := s.events.Subscribe(name)
		if e, ok := s.events.Next(name, since, cursor); ok {
			unsub()
			if cursor {
				defer s.events.Sent(name, e.Seq)
			}
			waitHook("before-send")
			writeJSON(w, []LoggedEvent{e})
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			waitHook("after-send")
			return
		}
		select {
		case <-ch:
			unsub()
		case <-timer.C:
			unsub()
			if cursor && s.tr != nil {
				s.events.traceLog("wc.timeout", name)
			}
			writeJSON(w, []LoggedEvent{})
			return
		case <-r.Context().Done():
			unsub()
			if cursor && s.tr != nil {
				s.events.traceLog("wc.gone", name)
			}
			return
		}
	}
}

// apiAck acknowledges ?ack=SEQ, an event a cursor wait sent and `wait` printed: the page's
// cursor moves past it once every earlier event is acknowledged too.
func (s *Server) apiAck(w http.ResponseWriter, r *http.Request) {
	seq, err := strconv.ParseUint(r.URL.Query().Get("ack"), 10, 64)
	if err != nil {
		http.Error(w, "ack must be an event seq (a whole number)", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	if s.getPage(name) == nil {
		noPage(w, name)
		return
	}
	s.events.Ack(name, seq)
	w.WriteHeader(http.StatusNoContent)
}

// noPage answers 404 for a page name with no file.
func noPage(w http.ResponseWriter, name string) {
	http.Error(w, "no page "+name, http.StatusNotFound)
}

// writeFileAtomic writes via a temp file and rename so the watcher never sees a partial file.
// An existing file keeps its permissions.
func writeFileAtomic(p string, b []byte) error {
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(p); err == nil {
		mode = fi.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, mode)
	}
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func (s *Server) pagePath(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return "", errors.New("bad page name")
	}
	return filepath.Join(s.opts.Dir, name+".oui"), nil
}

// checkResult is CheckResult for page name as this daemon parses it, with its URL.
func (s *Server) checkResult(name, src string) map[string]any {
	libName := libs.FromSource(src, s.opts.Library)
	lib, _ := s.Widgets().Library(libName)
	out, _ := CheckResult(src, lib, libName, libs.DirectiveProblem(src, s.opts.Library))
	out["page"], out["url"] = name, s.url+"/p/"+url.PathEscape(name)
	return out
}

// CheckResult parses src with lib (the library named libName) and returns it with the report
// that check, patch and stream print: library, errors, unresolved, orphans, incomplete,
// statements, and libraryError when libErr (a problem with the // lib: line) is not "".
func CheckResult(src string, lib *lang.Library, libName, libErr string) (map[string]any, *lang.Program) {
	prog := lang.Parse(src, lib)
	out := map[string]any{
		"library": libName, "errors": nonNilErrs(prog.Errors()), "unresolved": nonNilStrs(prog.Meta.Unresolved),
		"orphans": nonNilStrs(prog.Meta.Orphaned), "incomplete": prog.Meta.Incomplete,
		"statements": len(prog.Statements),
	}
	if libErr != "" {
		out["libraryError"] = libErr
	}
	return out, prog
}

func nonNilStrs(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// fsReason is a file error without the path (messages name the page, not the server's directory).
func fsReason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err.Error()
	}
	return err.Error()
}

// bodyMax caps a patch or stream request body.
const bodyMax = 8 << 20

// readBodyError answers a failed body read: 413 when the body is over bodyMax.
func readBodyError(w http.ResponseWriter, err error) {
	var mb *http.MaxBytesError
	if errors.As(err, &mb) {
		http.Error(w, fmt.Sprintf("request body over %d MiB", bodyMax>>20), http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, "reading the request body failed: "+err.Error(), http.StatusBadRequest)
}

// apiPatch merges an edit into the page's file (lang.MergeEdit). "dropped" lists the patch's
// statements the merge removed because root does not reach them. The page must exist: stream
// is the command that creates one.
func (s *Server) apiPatch(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p, err := s.pagePath(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	patch, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyMax))
	if err != nil {
		readBodyError(w, err)
		return
	}
	lk := s.pageLock(name)
	lk.lock("patch")
	defer lk.unlock()
	b, err := watch.ReadPage(s.opts.Dir, p)
	if errors.Is(err, fs.ErrNotExist) {
		s.tr.log("fs.patch.missing", "page", name)
		noPage(w, name)
		return
	}
	if err != nil {
		s.tr.log("fs.patch.fail", "page", name)
		http.Error(w, "reading "+name+".oui failed: "+fsReason(err), http.StatusInternalServerError)
		return
	}
	if s.tr != nil {
		s.tr.log("fs.patch.read", "page", name, "h", textHash(b))
	}
	cur := string(b)
	merged, dropped := lang.MergeEditDropped(cur, string(patch))
	if !strings.HasSuffix(merged, "\n") {
		merged += "\n"
	}
	// Keep the library directive (the merge works on statements only): the patch's own, else
	// the file's.
	lib := libs.FromSource(string(patch), "")
	if lib == "" {
		lib = libs.FromSource(cur, "")
	}
	if lib != "" && libs.FromSource(merged, "") != lib {
		merged = "// lib: " + lib + "\n" + merged
	}
	if err := writeFileAtomic(p, []byte(merged)); err != nil {
		s.tr.log("fs.patch.fail", "page", name)
		http.Error(w, "writing "+name+".oui failed: "+fsReason(err), http.StatusInternalServerError)
		return
	}
	if s.tr != nil {
		s.tr.log("fs.patch.write", "page", name, "h", textHash([]byte(merged)))
	}
	s.setPageAs("patch", name, merged, false)
	out := s.checkResult(name, merged)
	out["dropped"] = nonNilStrs(dropped)
	s.tr.log("fs.patch.answer", "page", name)
	writeJSON(w, out)
}

// apiStream streams a program: each chunk of the request body re-renders the page as a
// streaming program; the end of the body ends the stream (spec section 4.7) and writes the file,
// creating it if needed. If the body fails (the client went away, or it is over bodyMax) the
// page goes back to the file on disk.
func (s *Server) apiStream(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p, err := s.pagePath(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	lk := s.pageLock(name)
	lk.lock("stream")
	defer lk.unlock()
	s.tr.log("fs.stream.lock", "page", name)
	body := http.MaxBytesReader(w, r.Body, bodyMax)
	var buf strings.Builder
	chunk := make([]byte, 4096)
	for {
		n, err := body.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			s.setPageAs("stream", name, buf.String(), true)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			s.restorePage(name, p)
			readBodyError(w, err)
			return
		}
	}
	final := buf.String()
	if err := writeFileAtomic(p, []byte(final)); err != nil {
		s.restorePage(name, p)
		http.Error(w, "writing "+name+".oui failed: "+fsReason(err), http.StatusInternalServerError)
		return
	}
	if s.tr != nil {
		s.tr.log("fs.stream.write", "page", name, "h", textHash([]byte(final)))
	}
	s.setPageAs("stream", name, final, false)
	s.tr.log("fs.stream.answer", "page", name)
	writeJSON(w, s.checkResult(name, final))
}

// restorePage puts a page back to its file after an aborted stream, or removes it when there
// is no file.
func (s *Server) restorePage(name, p string) {
	b, err := watch.ReadPage(s.opts.Dir, p)
	if err != nil {
		s.tr.log("fs.remove", "page", name)
		s.removePage(name)
		return
	}
	s.setPageAs("restore", name, string(b), false)
	s.tr.log("fs.stream.restored", "page", name)
}

// RenderStatic renders a program once, after its queries settle (or the timeout passes), as a
// full HTML page. With standalone, CSS and JS are inlined so the file works from disk. The
// errors include the renderer's own (source "render"), so a broken pane is reported too.
func (s *Server) RenderStatic(name, src string, standalone bool, timeout time.Duration) (string, []lang.Error, error) {
	s.setPage(name, src, false)
	ss, err := s.newSession(name, modeStatic)
	if err != nil {
		return "", nil, err
	}
	defer s.dropSession(ss)
	if err := s.text.Wait(context.Background()); err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ss.rt.Wait(ctx)
	ss.mu.Lock()
	ss.standalone = standalone
	ss.renderLocked()
	body, charts, panes := ss.html, ss.needChart, ss.panes
	errs := ss.rt.Errors()
	for _, e := range ss.renderErrs {
		errs = append(errs, lang.Error{Source: "render", Code: e.Kind, Message: e.Message, StatementID: e.StatementID, Component: e.Component, Path: e.Path})
	}
	ss.mu.Unlock()
	now, _ := s.widgetScripts(body + panes)
	return render.Page(body, render.PageOptions{Title: name, NeedCharts: charts, Standalone: standalone, Panes: panes, Inline: s.inline, WidgetScripts: now,
		Mode: s.opts.Mode, Shown: ss.colorMode, ThemeHead: s.opts.Theme.HeadHTML(s.opts.Mode)}), errs, nil
}

// apiPrompt returns upstream's system prompt for ?library= (default: the daemon's default
// library), including the widgets and the daemon's tools.
func (s *Server) apiPrompt(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("library")
	if name == "" {
		name = s.opts.Library
	}
	p, err := s.Widgets().PromptWithTools(name, s.text, s.tools.Names())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	io.WriteString(w, p)
}
