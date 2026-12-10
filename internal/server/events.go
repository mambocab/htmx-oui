package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LoggedEvent wraps a host event (spec 6.3 shape, untouched) with delivery metadata.
type LoggedEvent struct {
	Seq     uint64    `json:"seq"`
	Page    string    `json:"page"`
	Session string    `json:"session"`
	Time    time.Time `json:"time"`
	// Gen is the session's source generation the event ran against (bumped on every file
	// change, patch or stream chunk), SourceHash a short hash of that program text: together
	// they say which version of the page the human clicked.
	Gen        uint64          `json:"gen,omitempty"`
	SourceHash string          `json:"sourceHash,omitempty"`
	Event      json.RawMessage `json:"event"`
}

// waitHook, when set (tests only), runs in a cursor wait just before the event is sent
// ("before-send") and after it was sent ("after-send"), and in an acknowledgement before the
// cursor file moves ("before-save").
var waitHook = func(stage string) {}

// eventMemMax is how many recent events per page are kept in memory; older ones are read back
// from the page's events file when asked for.
const eventMemMax = 1000

// eventLog appends events to <state>/<page>.events.jsonl and wakes waiters.
type eventLog struct {
	dir string
	mu  sync.Mutex
	seq map[string]uint64
	mem map[string][]LoggedEvent // the latest eventMemMax events of each page
	// cursor is the seq of the last event acknowledged in order, per page: every event up to it
	// was printed by a `wait`. It is kept in <state>/<page>.cursor, so a restarted daemon goes
	// on from it. A page with no cursor file starts at the last seq logged, and the file is
	// written then. acked holds the events acknowledged after a gap (a wait still printing an
	// earlier one), sending those a wait is sending now. A cursor wait takes the first event
	// after the cursor that is neither: an event sent and never acknowledged (the wait was
	// killed, or the daemon stopped) goes to the next wait again. Delivery is at least once.
	cursor  map[string]uint64
	acked   map[string]map[uint64]bool
	sending map[string]map[uint64]bool
	sub     map[string]map[chan struct{}]bool
	tr      *tracer // the trace log (trace.go), or nil
}

// traceLog logs a WaitCursor step of page under l.mu, so it is in order with the others.
func (l *eventLog) traceLog(e, page string, kv ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.traceLocked(e, page, kv...)
}

func (l *eventLog) traceLocked(e, page string, kv ...any) {
	if l.tr == nil {
		return
	}
	l.tr.log(e, append([]any{"page", page, "dir", sourceHash(l.dir)}, kv...)...)
}

func newEventLog(dir string) *eventLog {
	return &eventLog{dir: dir, seq: map[string]uint64{}, mem: map[string][]LoggedEvent{},
		cursor: map[string]uint64{}, acked: map[string]map[uint64]bool{}, sending: map[string]map[uint64]bool{},
		sub: map[string]map[chan struct{}]bool{}}
}

func (l *eventLog) path(page string) string { return filepath.Join(l.dir, page+".events.jsonl") }

func (l *eventLog) cursorPath(page string) string { return filepath.Join(l.dir, page+".cursor") }

func (l *eventLog) load(page string) {
	if _, ok := l.seq[page]; ok {
		return
	}
	l.seq[page] = 0
	for _, e := range l.readFile(page) {
		l.keep(page, e)
		if e.Seq > l.seq[page] {
			l.seq[page] = e.Seq
		}
	}
	l.cursor[page] = l.seq[page]
	if l.dir == "" {
		return
	}
	if b, err := os.ReadFile(l.cursorPath(page)); err == nil {
		if n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64); err == nil && n <= l.seq[page] {
			l.cursor[page] = n
			l.traceLocked("wc.load", page, "seq", l.seq[page], "cursor", n, "from", "file")
			return
		}
	}
	l.saveCursor(page, l.cursor[page])
	l.traceLocked("wc.load", page, "seq", l.seq[page], "cursor", l.cursor[page], "from", "last")
}

// saveCursor writes a page's cursor file, through a temporary file and a rename: a daemon
// killed while writing it leaves the old cursor, not an empty file (which reads as no cursor
// and would skip every event not yet delivered).
func (l *eventLog) saveCursor(page string, seq uint64) {
	p := l.cursorPath(page)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, []byte(strconv.FormatUint(seq, 10)+"\n"), 0o600) == nil {
		os.Rename(tmp, p)
	}
}

// readFile returns every event in the page's events file (none without a state dir).
func (l *eventLog) readFile(page string) []LoggedEvent {
	if l.dir == "" {
		return nil
	}
	b, err := os.ReadFile(l.path(page))
	if err != nil {
		return nil
	}
	var out []LoggedEvent
	for _, line := range splitLines(b) {
		var e LoggedEvent
		if json.Unmarshal(line, &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

func (l *eventLog) keep(page string, e LoggedEvent) {
	m := append(l.mem[page], e)
	if len(m) > eventMemMax {
		m = append([]LoggedEvent(nil), m[len(m)-eventMemMax:]...)
	}
	l.mem[page] = m
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, c := range b {
		if c == '\n' {
			if i > start {
				out = append(out, b[start:i])
			}
			start = i + 1
		}
	}
	if start < len(b) {
		out = append(out, b[start:])
	}
	return out
}

// Append logs an event and returns it.
func (l *eventLog) Append(page, session string, ev json.RawMessage, gen uint64, sourceHash string) LoggedEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load(page)
	l.seq[page]++
	e := LoggedEvent{Seq: l.seq[page], Page: page, Session: session, Time: time.Now().UTC(), Gen: gen, SourceHash: sourceHash, Event: ev}
	l.keep(page, e)
	l.traceLocked("wc.append", page, "seq", e.Seq)
	if b, err := json.Marshal(e); err == nil && l.dir != "" {
		if f, err := os.OpenFile(l.path(page), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			f.Write(append(b, '\n'))
			f.Close()
		}
	}
	for ch := range l.sub[page] {
		close(ch)
	}
	delete(l.sub, page)
	return e
}

// Since returns the events with seq > after.
func (l *eventLog) Since(page string, after uint64) []LoggedEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sinceLocked(page, after)
}

func (l *eventLog) sinceLocked(page string, after uint64) []LoggedEvent {
	l.load(page)
	mem := l.mem[page]
	if len(mem) > 0 && mem[0].Seq > after+1 && l.dir != "" {
		// Older than what memory holds: the file has them all.
		mem = l.readFile(page)
	}
	var out []LoggedEvent
	for _, e := range mem {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out
}

// Next returns the first event with seq > after; with cursor set, the first event after the
// page's cursor that is not acknowledged and that no wait is sending, which is then marked as
// being sent until Sent. ok is false when there is none yet.
func (l *eventLog) Next(page string, after uint64, cursor bool) (e LoggedEvent, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load(page)
	if !cursor {
		evs := l.sinceLocked(page, after)
		if len(evs) == 0 {
			return LoggedEvent{}, false
		}
		return evs[0], true
	}
	for _, e := range l.sinceLocked(page, l.cursor[page]) {
		if l.acked[page][e.Seq] || l.sending[page][e.Seq] {
			continue
		}
		if l.sending[page] == nil {
			l.sending[page] = map[uint64]bool{}
		}
		l.sending[page][e.Seq] = true
		l.traceLocked("wc.next", page, "seq", e.Seq)
		return e, true
	}
	l.traceLocked("wc.next", page, "seq", 0)
	return LoggedEvent{}, false
}

// Sent records that a cursor wait is done sending the event with seq (or failed to): until it
// is acknowledged, the next cursor wait takes it again.
func (l *eventLog) Sent(page string, seq uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.sending[page], seq)
	l.traceLocked("wc.sent", page, "seq", seq)
}

// Ack records that `wait` printed the event with seq. The cursor moves past every event
// acknowledged without a gap, and the cursor file with it.
func (l *eventLog) Ack(page string, seq uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load(page)
	if seq <= l.cursor[page] || seq > l.seq[page] {
		l.traceLocked("wc.ack", page, "seq", seq, "cursor", l.cursor[page])
		return
	}
	if l.acked[page] == nil {
		l.acked[page] = map[uint64]bool{}
	}
	l.acked[page][seq] = true
	moved := false
	for l.acked[page][l.cursor[page]+1] {
		delete(l.acked[page], l.cursor[page]+1)
		l.cursor[page]++
		moved = true
	}
	if moved && l.dir != "" {
		waitHook("before-save")
		l.saveCursor(page, l.cursor[page])
	}
	l.traceLocked("wc.ack", page, "seq", seq, "cursor", l.cursor[page])
}

// Subscribe returns a channel closed on the page's next append, and a function that drops the
// subscription when the caller stops waiting.
func (l *eventLog) Subscribe(page string) (<-chan struct{}, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ch := make(chan struct{})
	if l.sub[page] == nil {
		l.sub[page] = map[chan struct{}]bool{}
	}
	l.sub[page][ch] = true
	return ch, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if subs := l.sub[page]; subs != nil {
			delete(subs, ch)
			if len(subs) == 0 {
				delete(l.sub, page)
			}
		}
	}
}
