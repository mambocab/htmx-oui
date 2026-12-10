package lang

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Port of runtime/queryManager.ts: Query() and Mutation() (language.md
// section 6). The manager lives inside a Runtime and shares its lock: every
// method expects the lock to be held. Fetches run on goroutines; their
// results are applied under the lock.

// ToolFunc runs a tool. args is the evaluated arguments object (an empty
// *Object when the statement has none). Return a *ToolNotFoundError (or
// wrap one) when the tool does not exist.
type ToolFunc func(ctx context.Context, name string, args Value) (Value, error)

// Tools is what a Runtime runs queries and mutations with.
type Tools struct {
	// Call runs a tool. A nil Call means no tool provider: queries never
	// fetch (they show their defaults) and mutations do nothing.
	Call ToolFunc
	// Names lists the available tools. When non-nil, a name not in it fails
	// with tool-not-found without calling Call; it also feeds the error hint.
	Names []string
}

// ToolNotFoundError reports a tool name the provider does not have.
type ToolNotFoundError struct {
	Tool      string
	Available []string
}

func (e *ToolNotFoundError) Error() string {
	avail := strings.Join(e.Available, ", ")
	if avail == "" {
		avail = "(none)"
	}
	return fmt.Sprintf(`[openui] No handler for tool "%s". Available: %s`, e.Tool, avail)
}

// queryNode is an evaluated query statement.
type queryNode struct {
	statementID     string
	toolName        string
	args            Value
	defaults        Value
	deps            *Object // nil when there are none
	refreshInterval float64
	complete        bool
	waitFor         []string
}

type queryEntry struct {
	toolName     string
	args         Value
	defaults     Value
	cacheKey     string
	prevCacheKey string
	loading      bool
	everFetched  bool
	refresh      float64
	stopTimer    chan struct{}
	needsRefetch bool
	waiting      bool
	waitFor      []string
	err          *Error
}

type mutationEntry struct {
	toolName string
	result   *Object
	err      *Error
}

type cacheEntry struct {
	data     Value
	hasData  bool // false: no result yet (null is a result)
	inFlight bool
	failed   bool
	version  int // bumped when data is assigned: the identity readers compare
}

// dataRef identifies a query's current data for change detection (upstream
// compares the data objects by identity).
type dataRef struct {
	entry   *cacheEntry
	version int
}

type queryManager struct {
	mu    *sync.Mutex // the runtime's lock
	cond  *sync.Cond
	tools *Tools
	// changed is called (with the lock held) when the snapshot changes.
	changed func()
	// flush delivers notifications; goroutines call it after unlocking.
	flush func()

	queries   map[string]*queryEntry
	qOrder    []string
	mutations map[string]*mutationEntry
	mOrder    []string
	cache     map[string]*cacheEntry

	snapshotKey string
	disposed    bool
	generation  int
	inflight    int
	baseCtx     context.Context
	cancel      context.CancelFunc

	statements []QueryStatement
	ctx        *evalContext
	nodes      map[string]queryNode
	seen       map[string]map[string]dataRef
}

func newQueryManager(mu *sync.Mutex, tools *Tools, changed func()) *queryManager {
	ctx, cancel := context.WithCancel(context.Background())
	if tools != nil && tools.Call == nil {
		tools = nil
	}
	return &queryManager{
		mu: mu, cond: sync.NewCond(mu), tools: tools, changed: changed,
		queries: map[string]*queryEntry{}, mutations: map[string]*mutationEntry{},
		cache: map[string]*cacheEntry{}, baseCtx: ctx, cancel: cancel,
		nodes: map[string]queryNode{}, seen: map[string]map[string]dataRef{},
	}
}

// stableStringify is JSON with sorted keys at every level; values JSON
// drops or merges get markers (undefined is nil here, so it prints null).
func stableStringify(v Value) string {
	var b strings.Builder
	var walk func(v Value)
	walk = func(v Value) {
		switch x := v.(type) {
		case undefinedType:
			b.WriteString(`"__undefined__"`)
		case float64:
			switch {
			case math.IsNaN(x):
				b.WriteString(`"__NaN__"`)
			case math.IsInf(x, 1):
				b.WriteString(`"__Inf__"`)
			case math.IsInf(x, -1):
				b.WriteString(`"__-Inf__"`)
			default:
				b.Write(AppendJSON(nil, x))
			}
		case []Value:
			b.WriteByte('[')
			for i, e := range x {
				if i > 0 {
					b.WriteByte(',')
				}
				walk(e)
			}
			b.WriteByte(']')
		case *Object:
			keys := x.Keys()
			sort.Strings(keys)
			b.WriteByte('{')
			for i, k := range keys {
				if i > 0 {
					b.WriteByte(',')
				}
				b.Write(appendJSONString(nil, k))
				b.WriteByte(':')
				walk(x.Value(k))
			}
			b.WriteByte('}')
		default:
			b.Write(AppendJSON(nil, v))
		}
	}
	walk(v)
	return b.String()
}

func buildCacheKey(toolName string, args Value, deps *Object) string {
	key := toolName + "::" + stableStringify(args)
	if deps != nil {
		key += "::" + stableStringify(deps)
	}
	return key
}

func (m *queryManager) toQueryNode(st QueryStatement) queryNode {
	ctx := m.ctx
	n := queryNode{statementID: st.StatementID, complete: st.Complete, waitFor: st.WaitFor}
	if st.ToolAST != nil {
		if v := evaluate(st.ToolAST, ctx); v != nil {
			n.toolName = ToString(v)
		}
	}
	if len(st.Deps) > 0 {
		n.deps = NewObject()
		for _, ref := range st.Deps {
			n.deps.Set(ref, ctx.state(ref))
		}
	}
	if st.ArgsAST != nil {
		n.args = evaluate(st.ArgsAST, ctx)
	}
	if st.DefaultsAST != nil {
		n.defaults = evaluate(st.DefaultsAST, ctx)
	}
	if st.RefreshAST != nil {
		n.refreshInterval = toNumber(evaluate(st.RefreshAST, ctx))
	}
	return n
}

func (m *queryManager) rebuildSnapshot() bool {
	o := NewObject()
	var loading, refetching []Value
	for _, sid := range m.qOrder {
		q := m.queries[sid]
		o.Set(sid, m.getResult(sid))
		if m.isPending(sid, map[string]bool{}) {
			loading = append(loading, sid)
			if q.everFetched {
				refetching = append(refetching, sid)
			}
		}
	}
	for _, sid := range m.mOrder {
		o.Set(sid, m.mutations[sid].result)
	}
	errs := m.errors()
	ev := make([]Value, len(errs))
	for i, e := range errs {
		ev[i] = e.Code + "|" + e.StatementID + "|" + e.Message
	}
	o.Set("__openui_loading", loading)
	o.Set("__openui_refetching", refetching)
	o.Set("__openui_errors", ev)
	key := JSONString(o)
	if key == m.snapshotKey {
		return false
	}
	m.snapshotKey = key
	return true
}

func (m *queryManager) update() {
	if m.rebuildSnapshot() && m.changed != nil {
		m.changed()
	}
}

// errors are the query errors then the mutation errors (snapshot __openui_errors).
func (m *queryManager) errors() []Error {
	var out []Error
	for _, sid := range m.qOrder {
		if e := m.queries[sid].err; e != nil {
			out = append(out, *e)
		}
	}
	for _, sid := range m.mOrder {
		if e := m.mutations[sid].err; e != nil {
			out = append(out, *e)
		}
	}
	return out
}

func (m *queryManager) loadingIDs() []string {
	var out []string
	for _, sid := range m.qOrder {
		if m.isPending(sid, map[string]bool{}) {
			out = append(out, sid)
		}
	}
	return out
}

func (m *queryManager) callTool(name string, args Value) (v Value, err error) {
	if m.tools.Names != nil {
		found := false
		for _, n := range m.tools.Names {
			if n == name {
				found = true
				break
			}
		}
		if !found {
			return nil, &ToolNotFoundError{Tool: name, Available: append([]string(nil), m.tools.Names...)}
		}
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return m.tools.Call(m.baseCtx, name, args)
}

func toolFailure(kind, toolName string, err error) (code, msg, hint string) {
	var nf *ToolNotFoundError
	if errors.As(err, &nf) {
		if len(nf.Available) > 0 {
			hint = "Available tools: " + strings.Join(nf.Available, ", ")
		}
		return CodeToolNotFound, fmt.Sprintf(`%s tool "%s" not found`, kind, toolName), hint
	}
	return CodeToolError, fmt.Sprintf(`%s "%s" failed: %s`, kind, toolName, err.Error()), ""
}

// executeFetch starts a fetch; the call runs on a goroutine.
func (m *queryManager) executeFetch(cacheKey, sid string) {
	if m.tools == nil {
		return
	}
	q := m.queries[sid]
	if q == nil {
		return
	}
	toolName, args := q.toolName, q.args
	entry := m.cache[cacheKey]
	if entry == nil {
		entry = &cacheEntry{}
		m.cache[cacheKey] = entry
	}
	entry.inFlight = true
	q.loading = true
	m.rebuildSnapshot()
	if m.changed != nil {
		m.changed()
	}
	if args == nil {
		args = NewObject()
	}
	m.inflight++
	go func() {
		data, err := m.callTool(toolName, args)
		m.mu.Lock()
		func() {
			defer func() {
				m.inflight--
				m.cond.Broadcast()
				m.mu.Unlock()
			}()
			m.finishFetch(cacheKey, sid, toolName, entry, data, err)
		}()
		if m.flush != nil {
			m.flush()
		}
	}()
}

func (m *queryManager) finishFetch(fetchKey, sid, toolName string, entry *cacheEntry, data Value, err error) {
	defer func() {
		// finally
		entry.inFlight = false
		current := m.queries[sid]
		if current != nil && current.cacheKey == fetchKey {
			current.loading = false
			m.update()
			if current.needsRefetch {
				current.needsRefetch = false
				m.executeFetch(current.cacheKey, sid)
			}
		} else {
			m.update()
		}
		m.reevaluateReaders()
	}()
	if err == nil {
		if m.disposed {
			return
		}
		current := m.queries[sid]
		if current == nil || current.cacheKey != fetchKey {
			// Stale: the query was removed or its key changed.
			return
		}
		entry.data, entry.hasData, entry.failed = data, true, false
		entry.version++
		current.everFetched = true
		for _, q := range m.queries {
			if q.cacheKey == fetchKey {
				q.err = nil
			}
		}
		if current.prevCacheKey != "" && current.prevCacheKey != fetchKey {
			prev := current.prevCacheKey
			current.prevCacheKey = ""
			m.cleanupCacheEntry(prev)
		}
		return
	}
	code, msg, hint := toolFailure("Query", toolName, err)
	// Every query on this key shares the failure.
	for _, sid := range m.qOrder {
		q := m.queries[sid]
		if q.cacheKey != fetchKey {
			continue
		}
		q.err = &Error{Source: SourceQuery, Code: code, Message: msg, Hint: hint, StatementID: sid, Component: "Query", ToolName: toolName}
		entry.failed = true
	}
}

func (m *queryManager) cleanupCacheEntry(key string) {
	for _, q := range m.queries {
		if q.cacheKey == key || q.prevCacheKey == key {
			return
		}
	}
	delete(m.cache, key)
}

func (m *queryManager) buildNode(st QueryStatement) queryNode {
	reads := map[string]dataRef{}
	for _, id := range st.WaitFor {
		reads[id] = m.dataRef(id)
	}
	n := m.toQueryNode(st)
	m.seen[st.StatementID] = reads
	m.nodes[st.StatementID] = n
	return n
}

// evaluateStatements runs the program's queries with the context's live
// state and results.
func (m *queryManager) evaluateStatements(stmts []QueryStatement, ctx *evalContext) {
	if m.disposed {
		return
	}
	m.statements = stmts
	m.ctx = ctx
	m.nodes = map[string]queryNode{}
	m.seen = map[string]map[string]dataRef{}
	nodes := make([]queryNode, len(stmts))
	for i, st := range stmts {
		nodes[i] = m.buildNode(st)
	}
	m.applyNodes(nodes)
	m.reevaluateReaders()
}

// reevaluateReaders re-evaluates the queries whose waited-on result changed;
// each round follows one link, and the bound stops cycles.
func (m *queryManager) reevaluateReaders() {
	for round := 0; round <= len(m.statements); round++ {
		if m.disposed || m.ctx == nil {
			return
		}
		stale := map[string]bool{}
		for _, st := range m.statements {
			for _, id := range st.WaitFor {
				if m.dataRef(id) != m.seen[st.StatementID][id] {
					stale[st.StatementID] = true
					break
				}
			}
		}
		if len(stale) == 0 {
			return
		}
		nodes := make([]queryNode, len(m.statements))
		for i, st := range m.statements {
			if stale[st.StatementID] {
				nodes[i] = m.buildNode(st)
			} else {
				nodes[i] = m.nodes[st.StatementID]
			}
		}
		m.applyNodes(nodes)
	}
}

func (m *queryManager) applyNodes(nodes []queryNode) {
	if m.disposed {
		return
	}
	active := map[string]bool{}
	for _, n := range nodes {
		active[n.statementID] = true
	}
	kept := m.qOrder[:0:0]
	for _, sid := range m.qOrder {
		q := m.queries[sid]
		if active[sid] {
			kept = append(kept, sid)
			continue
		}
		q.stop()
		delete(m.queries, sid)
		m.cleanupCacheEntry(q.cacheKey)
		if q.prevCacheKey != "" {
			m.cleanupCacheEntry(q.prevCacheKey)
		}
	}
	m.qOrder = kept
	for _, n := range nodes {
		if !n.complete {
			continue
		}
		key := buildCacheKey(n.toolName, n.args, n.deps)
		q := m.queries[n.statementID]
		if q != nil {
			if q.cacheKey != key {
				q.prevCacheKey = q.cacheKey // shown while the new key loads
			}
			q.toolName, q.args, q.defaults, q.cacheKey = n.toolName, n.args, n.defaults, key
		} else {
			q = &queryEntry{toolName: n.toolName, args: n.args, defaults: n.defaults, cacheKey: key}
			m.queries[n.statementID] = q
			m.qOrder = append(m.qOrder, n.statementID)
		}
		q.waitFor = n.waitFor
		q.waiting = false
		for _, dep := range n.waitFor {
			if _, ok := m.getData(dep); !ok {
				q.waiting = true
				break
			}
		}
		if q.waiting {
			continue
		}
		entry := m.cache[key]
		settled := entry != nil && (entry.hasData || entry.failed)
		if m.tools != nil && !settled && (entry == nil || !entry.inFlight) {
			m.executeFetch(key, n.statementID)
		}
		if n.refreshInterval != q.refresh && !math.IsNaN(n.refreshInterval) {
			q.stop()
			if n.refreshInterval > 0 {
				m.startTimer(n.statementID, q, n.refreshInterval)
			}
			q.refresh = n.refreshInterval
		}
	}
	m.update()
}

func (q *queryEntry) stop() {
	if q.stopTimer != nil {
		close(q.stopTimer)
		q.stopTimer = nil
	}
}

// startTimer refetches the query every interval seconds (section 6.1).
func (m *queryManager) startTimer(sid string, q *queryEntry, seconds float64) {
	stop := make(chan struct{})
	q.stopTimer = stop
	d := time.Duration(seconds * float64(time.Second))
	if d <= 0 {
		d = time.Millisecond
	}
	go func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				m.mu.Lock()
				select {
				case <-stop:
					m.mu.Unlock()
					return
				default:
				}
				if !m.disposed && m.tools != nil && !q.waiting {
					if e := m.cache[q.cacheKey]; e == nil || !e.inFlight {
						m.executeFetch(q.cacheKey, sid)
					}
				}
				m.mu.Unlock()
				if m.flush != nil {
					m.flush()
				}
			}
		}
	}()
}

// getData is the fetched result, or the previous key's while refetching; ok
// is false before the first result.
func (m *queryManager) getData(sid string) (Value, bool) {
	q := m.queries[sid]
	if q == nil {
		return nil, false
	}
	if e := m.cache[q.cacheKey]; e != nil && e.hasData {
		return e.data, true
	}
	if q.prevCacheKey != "" {
		if e := m.cache[q.prevCacheKey]; e != nil && e.hasData {
			return e.data, true
		}
	}
	return nil, false
}

func (m *queryManager) dataRef(sid string) dataRef {
	q := m.queries[sid]
	if q == nil {
		return dataRef{}
	}
	if e := m.cache[q.cacheKey]; e != nil && e.hasData {
		return dataRef{e, e.version}
	}
	if q.prevCacheKey != "" {
		if e := m.cache[q.prevCacheKey]; e != nil && e.hasData {
			return dataRef{e, e.version}
		}
	}
	return dataRef{}
}

func (m *queryManager) isPending(sid string, seen map[string]bool) bool {
	q := m.queries[sid]
	if q == nil || seen[sid] {
		return false
	}
	seen[sid] = true
	if q.loading {
		return true
	}
	if q.waiting {
		for _, dep := range q.waitFor {
			if m.isPending(dep, seen) {
				return true
			}
		}
	}
	return false
}

// getResult is the query's data, or its defaults before the first result;
// nil for an unknown query.
func (m *queryManager) getResult(sid string) Value {
	q := m.queries[sid]
	if q == nil {
		return nil
	}
	if d, ok := m.getData(sid); ok {
		return d
	}
	return q.defaults
}

// invalidate refetches the given queries (all with none). A waiting query
// runs when its inputs arrive; one in flight refetches when it lands.
func (m *queryManager) invalidate(ids []string) {
	if m.disposed || m.tools == nil {
		return
	}
	targets := ids
	if len(ids) == 0 {
		targets = append([]string(nil), m.qOrder...)
	}
	for _, sid := range targets {
		q := m.queries[sid]
		if q == nil || q.waiting {
			continue
		}
		if e := m.cache[q.cacheKey]; e != nil && e.inFlight {
			q.needsRefetch = true
		} else {
			m.executeFetch(q.cacheKey, sid)
		}
	}
}

type mutationNode struct {
	statementID string
	toolName    string
}

func (m *queryManager) registerMutations(nodes []mutationNode) {
	active := map[string]bool{}
	for _, n := range nodes {
		active[n.statementID] = true
	}
	kept := m.mOrder[:0:0]
	for _, sid := range m.mOrder {
		if active[sid] {
			kept = append(kept, sid)
		} else {
			delete(m.mutations, sid)
		}
	}
	m.mOrder = kept
	for _, n := range nodes {
		if e := m.mutations[n.statementID]; e != nil {
			if e.toolName != n.toolName {
				e.toolName = n.toolName
				e.result = ObjectOf("status", "idle", "data", nil, "error", nil)
				e.err = nil
			}
			continue
		}
		// A new mutation reads {status: "idle"} as in the reference code (the
		// fixtures' README writes {status, data: null, error: null}).
		m.mutations[n.statementID] = &mutationEntry{toolName: n.toolName, result: ObjectOf("status", "idle")}
		m.mOrder = append(m.mOrder, n.statementID)
	}
	m.update()
}

// fireMutation runs a mutation's tool and reports success. The lock is
// released during the call.
func (m *queryManager) fireMutation(sid string, args Value) bool {
	if m.disposed || m.tools == nil {
		return false
	}
	e := m.mutations[sid]
	if e == nil || e.result.Value("status") == "loading" {
		return false // no double submit
	}
	gen := m.generation
	e.result = ObjectOf("status", "loading")
	m.rebuildSnapshot()
	if m.changed != nil {
		m.changed()
	}
	toolName := e.toolName
	m.inflight++
	m.mu.Unlock()
	data, err := m.callTool(toolName, args)
	m.mu.Lock()
	m.inflight--
	m.cond.Broadcast()
	if m.disposed || gen != m.generation {
		return false
	}
	if err == nil {
		e.result = ObjectOf("status", "success", "data", data)
		e.err = nil
	} else {
		e.result = ObjectOf("status", "error", "error", err.Error())
		code, msg, hint := toolFailure("Mutation", toolName, err)
		e.err = &Error{Source: SourceMutation, Code: code, Message: msg, Hint: hint, StatementID: sid, Component: "Mutation", ToolName: toolName}
	}
	m.rebuildSnapshot()
	if m.changed != nil {
		m.changed()
	}
	return err == nil
}

func (m *queryManager) getMutationResult(sid string) (*Object, bool) {
	e := m.mutations[sid]
	if e == nil {
		return nil, false
	}
	return e.result, true
}

// dispose stops the timers and in-flight work; results are ignored afterwards.
func (m *queryManager) dispose() {
	m.disposed = true
	m.generation++
	m.cancel()
	for _, q := range m.queries {
		q.stop()
		q.refresh = 0
		q.loading = false
		q.needsRefetch = false
	}
	m.mutations = map[string]*mutationEntry{}
	m.mOrder = nil
}
