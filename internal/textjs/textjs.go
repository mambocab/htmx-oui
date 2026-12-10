// Package textjs renders text through upstream OpenUI's own JavaScript, run in goja: markdown
// (react-markdown + remark/rehype plugins), syntax highlighting (react-syntax-highlighter/Prism),
// math (KaTeX), inline citations, and the system prompt (lang-core generateSystemPrompt).
//
// The bundle (assets/js/ssr.js, built by reference/scripts/build-ssr.mjs) renders upstream's leaf
// React components with renderToStaticMarkup, so the HTML is exactly what upstream puts in the
// DOM for the same props (light mode by default). htmx-oui's Go renderer emits the structure
// around these leaves itself; see doc.go for which leaf each genui component uses.
//
// An Engine keeps a pool of goja runtimes (warmed in the background when the Engine is created),
// caches results in an LRU keyed by the full input, and interrupts calls that exceed a timeout
// (the interrupted runtime is discarded and replaced).
package textjs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/dop251/goja"

	jsassets "github.com/mambocab/htmx-oui/assets/js"
)

// Leaf names accepted by RenderLeaf (upstream components; props as upstream's TypeScript props).
const (
	// MarkDownRenderer: {textMarkdown, variant?: "clear"|"card"|"sunk", className?}.
	LeafMarkDownRenderer = "MarkDownRenderer"
	// InlineMarkdownRenderer: {content, className?}.
	LeafInlineMarkdownRenderer = "InlineMarkdownRenderer"
	// TextContentWrapper: {textMarkdown, header?: {heading, description?}, variant?, className?}.
	LeafTextContentWrapper = "TextContentWrapper"
	// CodeBlock: {language, codeString, theme?: "oneLight"|"vscDarkPlus"} (omitted → vscDarkPlus).
	LeafCodeBlock = "CodeBlock"
	// InlineHeader: {heading?, description?, className?}.
	LeafInlineHeader = "InlineHeader"
	// TextBlockView: {primary, secondary?, tertiary?, variant?, type?, size?, align?,
	// secondaryMaxLines?, secondaryTone?, className?}.
	LeafTextBlockView = "TextBlockView"
)

// Source is a citation source, as in the chat library's Card `sources` prop.
type Source struct {
	Title      string `json:"title"`
	SourceName string `json:"sourceName"`
	URL        string `json:"url,omitempty"`
}

// Env is the React context a leaf renders in. The zero value is upstream's default: light mode,
// no citation sources (inline [n] citations then render nothing, as upstream outside a sourced Card).
type Env struct {
	// Mode is "" / "light" or "dark".
	Mode string `json:"mode,omitempty"`
	// Sources back inline [n] citations (CardSourceProvider); nil means no provider.
	Sources []Source `json:"sources,omitempty"`
}

// Options configure an Engine.
type Options struct {
	// Runtimes is the number of goja runtimes (each holds its own copy of the bundle, ~1 per
	// concurrent render). Default 1.
	Runtimes int
	// Timeout bounds one JS call; a call running longer is interrupted. Default 5s.
	Timeout time.Duration
	// CacheEntries is the LRU result cache size; negative disables the cache. Default 2048.
	CacheEntries int
	// NoPrime skips running the syntax highlighter's one-time setup in the background after
	// warm-up (~1.8 s; otherwise paid by the first code block rendered).
	NoPrime bool
}

// ErrTimeout is returned (wrapped) when a call was interrupted for exceeding Options.Timeout.
var ErrTimeout = errors.New("timed out")

// Engine renders through the JS bundle. Safe for concurrent use.
type Engine struct {
	opts  Options
	prog  *goja.Program
	pool  chan *runtime
	cache *lru

	mu        sync.Mutex
	loadErr   error
	ready     chan struct{}
	readyOnce sync.Once
	primed    chan struct{}
	stats     Stats
	warmed    map[string]bool // Prewarm: languages registered (reset when a runtime is replaced)
	warmedAt  int64           // stats.Replacement when warmed was valid
}

// Stats reports engine timings and counters.
type Stats struct {
	// ColdStart is the time until the engine is ready: compile the bundle and evaluate it in
	// the first runtime.
	ColdStart time.Duration
	// Compile is the time to compile the bundle (shared by all runtimes).
	Compile time.Duration
	// Prime is the time the first runtime spent on the highlighter's one-time setup.
	Prime                 time.Duration
	Calls, CacheHits      int64
	Timeouts, Replacement int64
}

type runtime struct {
	vm     *goja.Runtime
	render goja.Callable
	prompt goja.Callable
	prime  goja.Callable
}

var (
	defaultOnce   sync.Once
	defaultEngine *Engine
)

// Default returns a process-wide Engine with default options, created (and warming up in the
// background) on first use. Call it early (e.g. at server start) to hide the cold start.
func Default() *Engine {
	defaultOnce.Do(func() { defaultEngine = New(Options{}) })
	return defaultEngine
}

// New creates an Engine and starts warming its runtimes in the background.
func New(opts Options) *Engine {
	if opts.Runtimes <= 0 {
		opts.Runtimes = 1
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Second
	}
	if opts.CacheEntries == 0 {
		opts.CacheEntries = 2048
	}
	e := &Engine{opts: opts, pool: make(chan *runtime, opts.Runtimes), ready: make(chan struct{}), primed: make(chan struct{})}
	if opts.CacheEntries > 0 {
		e.cache = newLRU(opts.CacheEntries)
	}
	go e.warm()
	return e
}

func (e *Engine) warm() {
	defer e.markReady()
	defer close(e.primed)
	t := time.Now()
	prog, err := goja.Compile("ssr.js", jsassets.SSR, false)
	e.mu.Lock()
	e.stats.Compile = time.Since(t)
	e.mu.Unlock()
	if err != nil {
		e.setErr(fmt.Errorf("textjs: compiling bundle: %w", err))
		return
	}
	e.prog = prog
	for i := 0; i < e.opts.Runtimes; i++ {
		// The first runtime serves requests as soon as it is loaded; the others join primed.
		rt, err := e.newRuntime(i > 0 && !e.opts.NoPrime)
		if err != nil {
			e.setErr(err)
			return
		}
		e.pool <- rt
		if i == 0 {
			e.mu.Lock()
			e.stats.ColdStart = time.Since(t)
			e.mu.Unlock()
			e.markReady()
		}
	}
	if !e.opts.NoPrime {
		t := time.Now()
		// Input-independent one-time setup: not subject to the per-call timeout.
		if _, err := e.callTimeout(context.Background(), nil, max(e.opts.Timeout, time.Minute), func(rt *runtime) (goja.Value, error) {
			return rt.prime(goja.Undefined())
		}); err == nil {
			e.mu.Lock()
			e.stats.Prime = time.Since(t)
			e.mu.Unlock()
		}
	}
}

func (e *Engine) markReady() { e.readyOnce.Do(func() { close(e.ready) }) }

func (e *Engine) setErr(err error) {
	e.mu.Lock()
	e.loadErr = err
	e.mu.Unlock()
}

func (e *Engine) newRuntime(prime bool) (*runtime, error) {
	vm := goja.New()
	noop := func(goja.FunctionCall) goja.Value { return goja.Undefined() }
	console := vm.NewObject()
	for _, k := range []string{"log", "warn", "error", "info", "debug"} {
		_ = console.Set(k, noop)
	}
	_ = vm.Set("console", console)
	if _, err := vm.RunProgram(e.prog); err != nil {
		return nil, fmt.Errorf("textjs: evaluating bundle: %w", err)
	}
	ssr := vm.Get("__ssr")
	if ssr == nil || goja.IsUndefined(ssr) {
		return nil, errors.New("textjs: bundle did not define __ssr")
	}
	obj := ssr.ToObject(vm)
	render, ok1 := goja.AssertFunction(obj.Get("render"))
	prompt, ok2 := goja.AssertFunction(obj.Get("prompt"))
	primeFn, ok3 := goja.AssertFunction(obj.Get("prime"))
	if !ok1 || !ok2 || !ok3 {
		return nil, errors.New("textjs: __ssr.render/prompt/prime missing")
	}
	rt := &runtime{vm: vm, render: render, prompt: prompt, prime: primeFn}
	if prime {
		if _, err := primeFn(goja.Undefined()); err != nil {
			return nil, fmt.Errorf("textjs: priming: %w", err)
		}
	}
	return rt, nil
}

// WaitPrimed blocks until background warm-up, including the highlighter setup, has finished.
func (e *Engine) WaitPrimed(ctx context.Context) error {
	select {
	case <-e.primed:
	case <-ctx.Done():
		return ctx.Err()
	}
	return e.Wait(ctx)
}

// Wait blocks until the engine can serve calls (or ctx is done) and reports a load failure.
func (e *Engine) Wait(ctx context.Context) error {
	select {
	case <-e.ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.loadErr
}

// Stats returns a snapshot of the engine's timings and counters.
func (e *Engine) Stats() Stats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stats
}

func (e *Engine) acquire(ctx context.Context) (*runtime, error) {
	for {
		select {
		case rt := <-e.pool:
			return rt, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-e.ready:
			e.mu.Lock()
			err := e.loadErr
			e.mu.Unlock()
			if err != nil {
				return nil, err
			}
			select {
			case rt := <-e.pool:
				return rt, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
}

// call runs fn on a pooled runtime with the engine's timeout; returns its string result. key
// identifies the input for the cache (nil: internal call, not cached or counted).
func (e *Engine) call(ctx context.Context, key []string, fn func(rt *runtime) (goja.Value, error)) (string, error) {
	return e.callTimeout(ctx, key, e.opts.Timeout, fn)
}

func (e *Engine) callTimeout(ctx context.Context, key []string, timeout time.Duration, fn func(rt *runtime) (goja.Value, error)) (string, error) {
	var k [32]byte
	if e.cache != nil && key != nil {
		h := sha256.New()
		for _, s := range key {
			fmt.Fprintf(h, "%d:%s", len(s), s)
		}
		copy(k[:], h.Sum(nil))
		if v, ok := e.cache.get(k); ok {
			e.mu.Lock()
			e.stats.Calls++
			e.stats.CacheHits++
			e.mu.Unlock()
			return v, nil
		}
	}
	rt, err := e.acquire(ctx)
	if err != nil {
		return "", err
	}
	// Run on its own goroutine so the caller gets control back at the deadline even if the VM is
	// inside a long native operation (goja checks interrupts between instructions, not inside a
	// single regexp match); the abandoned runtime is discarded once it stops.
	done := make(chan result, 1)
	go func() {
		v, err := fn(rt)
		r := result{err: err}
		if err == nil {
			r.s = v.String()
		}
		done <- r
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var r result
	select {
	case r = <-done:
	case <-timer.C:
		return "", e.abandon(rt, done, ErrTimeout, fmt.Errorf("%w after %v", ErrTimeout, timeout))
	case <-ctx.Done():
		return "", e.abandon(rt, done, ctx.Err(), ctx.Err())
	}
	var ie *goja.InterruptedError
	if errors.As(r.err, &ie) {
		return "", e.abandon(rt, done, nil, r.err)
	}
	e.pool <- rt
	if key != nil { // not internal (priming)
		e.mu.Lock()
		e.stats.Calls++
		e.mu.Unlock()
	}
	if r.err != nil {
		var ex *goja.Exception
		if errors.As(r.err, &ex) {
			return "", fmt.Errorf("failed: %s", ex.Value().String())
		}
		return "", fmt.Errorf("failed: %w", r.err)
	}
	if e.cache != nil && key != nil {
		e.cache.put(k, r.s)
	}
	return r.s, nil
}

type result struct {
	s   string
	err error
}

// abandon interrupts rt (if interrupt is non-nil), discards it and starts a replacement: after an
// interrupted call its state (e.g. a half-registered Prism language) can't be trusted.
func (e *Engine) abandon(rt *runtime, done <-chan result, interrupt any, err error) error {
	if interrupt != nil {
		rt.vm.Interrupt(interrupt)
		go func() { <-done }() // let the call finish (and the runtime be collected)
	}
	e.mu.Lock()
	if errors.Is(err, ErrTimeout) {
		e.stats.Timeouts++
	}
	e.stats.Replacement++
	e.mu.Unlock()
	go e.replace()
	return err
}

func (e *Engine) replace() {
	for {
		rt, err := e.newRuntime(!e.opts.NoPrime)
		if err == nil {
			e.pool <- rt
			return
		}
		time.Sleep(time.Second)
	}
}

// RenderLeaf renders upstream leaf component name (one of the Leaf* constants) with props
// (marshalled to JSON) in the default Env (light mode, no citation sources).
func (e *Engine) RenderLeaf(name string, props any) (string, error) {
	return e.RenderLeafEnv(context.Background(), name, props, Env{})
}

// leafLabels name what a leaf renders, for error messages a person reads.
var leafLabels = map[string]string{
	LeafMarkDownRenderer: "Markdown", LeafInlineMarkdownRenderer: "Markdown",
	LeafTextContentWrapper: "Markdown", LeafTextBlockView: "Markdown",
	LeafCodeBlock: "Code highlighting", LeafInlineHeader: "Header text",
}

// RenderLeafEnv is RenderLeaf with a context (cancellation) and an Env. Errors read as
// "Markdown timed out after 5s" or "Code highlighting failed: ...".
func (e *Engine) RenderLeafEnv(ctx context.Context, name string, props any, env Env) (string, error) {
	out, err := e.renderLeaf(ctx, name, props, env)
	if err != nil {
		label := leafLabels[name]
		if label == "" {
			label = name
		}
		return "", fmt.Errorf("%s %w", label, err)
	}
	return out, nil
}

func (e *Engine) renderLeaf(ctx context.Context, name string, props any, env Env) (string, error) {
	pj, err := json.Marshal(props)
	if err != nil {
		return "", fmt.Errorf("failed: props: %w", err)
	}
	var ej []byte
	if env.Mode != "" || env.Sources != nil {
		if ej, err = json.Marshal(env); err != nil {
			return "", err
		}
	}
	return e.call(ctx, []string{"render", name, string(pj), string(ej)}, func(rt *runtime) (goja.Value, error) {
		args := []goja.Value{rt.vm.ToValue(name), rt.vm.ToValue(string(pj))}
		if ej != nil {
			args = append(args, rt.vm.ToValue(string(ej)))
		}
		return rt.render(goja.Undefined(), args...)
	})
}

// Prewarm registers syntax-highlighting languages (code fence info strings, CodeBlock
// languages) by highlighting a tiny sample in each, so the first real render that needs one
// doesn't pay for the registration. Languages already warmed are skipped; Prism ignores
// unknown names. Meant to run in the background.
func (e *Engine) Prewarm(languages []string) {
	for _, l := range languages {
		e.mu.Lock()
		if e.warmed == nil || e.warmedAt != e.stats.Replacement {
			e.warmed, e.warmedAt = map[string]bool{}, e.stats.Replacement
		}
		done := e.warmed[l]
		e.warmed[l] = true
		e.mu.Unlock()
		if done {
			continue
		}
		pj, _ := json.Marshal(map[string]any{"language": l, "codeString": " "})
		_, _ = e.callTimeout(context.Background(), nil, max(e.opts.Timeout, 30*time.Second), func(rt *runtime) (goja.Value, error) {
			return rt.render(goja.Undefined(), rt.vm.ToValue(LeafCodeBlock), rt.vm.ToValue(string(pj)))
		})
	}
}

// RenderMarkdown renders upstream MarkDownRenderer (as genui MarkDownRenderer, Callout's
// description and Steps' string details do). variant is "", "clear", "card" or "sunk".
func (e *Engine) RenderMarkdown(textMarkdown, variant string) (string, error) {
	p := map[string]any{"textMarkdown": textMarkdown}
	if variant != "" {
		p["variant"] = variant
	}
	return e.RenderLeaf(LeafMarkDownRenderer, p)
}

// RenderTextContent renders upstream TextContentWrapper (GFM, math, line breaks, citations), as
// the genui TextContent component does. sources are the enclosing chat Card's sources (nil if
// none).
func (e *Engine) RenderTextContent(textMarkdown string, sources []Source) (string, error) {
	return e.RenderLeafEnv(context.Background(), LeafTextContentWrapper, map[string]any{"textMarkdown": textMarkdown}, Env{Sources: sources})
}

// RenderInlineMarkdown renders upstream InlineMarkdownRenderer (className may be "").
func (e *Engine) RenderInlineMarkdown(content, className string) (string, error) {
	p := map[string]any{"content": content}
	if className != "" {
		p["className"] = className
	}
	return e.RenderLeaf(LeafInlineMarkdownRenderer, p)
}

// RenderCode renders upstream CodeBlock as the genui CodeBlock component does (no theme prop,
// i.e. CodeBlock's default vscDarkPlus styles).
func (e *Engine) RenderCode(language, code string) (string, error) {
	return e.RenderLeaf(LeafCodeBlock, map[string]any{"language": language, "codeString": code})
}

// SystemPrompt returns lang-core's generateSystemPrompt({library: spec, promptOptions}).
// specJSON is a library spec (library.toSpec(), e.g. assets/upstream/library-default.json);
// promptOptionsJSON the prompt options (e.g. assets/upstream/prompt-options-default.json) or "".
func (e *Engine) SystemPrompt(specJSON, promptOptionsJSON string) (string, error) {
	return e.call(context.Background(), []string{"prompt", specJSON, promptOptionsJSON}, func(rt *runtime) (goja.Value, error) {
		args := []goja.Value{rt.vm.ToValue(specJSON)}
		if promptOptionsJSON != "" {
			args = append(args, rt.vm.ToValue(promptOptionsJSON))
		}
		return rt.prompt(goja.Undefined(), args...)
	})
}
