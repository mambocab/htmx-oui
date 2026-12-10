// Package watch reports settled states of the *.oui files in a directory.
//
// Agents write files in many ways: truncate-and-write, write-in-chunks, write-temp-then-rename.
// A reader that reacts to every fsnotify event can catch a file empty or half written. This
// package only reports a file's content after it has stopped changing for the debounce period,
// and never reports a transient empty read of a file that previously had content (ADR 0007).
package watch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Change is a settled file state. Removed is true when the file is gone.
type Change struct {
	Name    string // page name: file name without the .oui extension
	Path    string
	Content []byte
	Removed bool
}

// Watcher watches one directory (not recursive) for *.oui files.
type Watcher struct {
	Dir      string
	Debounce time.Duration // quiet period before a change counts as settled
	// EmptyGrace is how long an empty read must persist before it is reported. Truncate-then-write
	// produces a short-lived empty file; we don't want to blank the page for it.
	// EmptyGrace is also how long a removed file must stay gone before the removal is
	// reported: some editors and tools delete a file and then write it again.
	EmptyGrace time.Duration
	// Logf reports watch errors (the watcher then rescans the directory). Nil: not logged.
	Logf func(format string, args ...any)

	mu      sync.Mutex
	last    map[string][]byte
	pending map[string]*time.Timer
	gone    map[string]bool // removal seen, waiting out EmptyGrace
	// gen counts each page's schedules. A settle whose timer had already fired when a newer
	// one was scheduled stands down: the newer settle reads the file later and reports it.
	// Without this, both would report (twice the same state, or an older one after a newer).
	gen map[string]uint64
}

// New returns a watcher with defaults suited to agents editing files.
func New(dir string) *Watcher {
	return &Watcher{Dir: dir, Debounce: 60 * time.Millisecond, EmptyGrace: 750 * time.Millisecond,
		last: map[string][]byte{}, pending: map[string]*time.Timer{}, gone: map[string]bool{},
		gen: map[string]uint64{}}
}

// PageName returns the page name for a path, or "" if it isn't a page file.
func PageName(path string) string {
	base := filepath.Base(path)
	if !strings.HasSuffix(base, ".oui") || strings.HasPrefix(base, ".") {
		return ""
	}
	return strings.TrimSuffix(base, ".oui")
}

// ErrOutside is the error of a page file that is a symbolic link to a file outside the
// directory: it reads as no file (errors.Is(err, fs.ErrNotExist)), so the daemon neither
// serves nor patches what it points to.
var ErrOutside = fmt.Errorf("a link to a file outside the directory: %w", fs.ErrNotExist)

// ReadPage reads the page file path of dir. A symbolic link is followed only when, every link
// resolved, it leads to a file inside dir; one that leads outside fails with ErrOutside.
func ReadPage(dir, path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return nil, &fs.PathError{Op: "read", Path: path, Err: ErrOutside}
		}
	}
	return os.ReadFile(path)
}

// Scan reads every page file once, synchronously.
func (w *Watcher) Scan() ([]Change, error) {
	entries, err := os.ReadDir(w.Dir)
	if err != nil {
		return nil, err
	}
	var out []Change
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, e := range entries {
		name := PageName(e.Name())
		if name == "" || e.IsDir() {
			continue
		}
		p := filepath.Join(w.Dir, e.Name())
		b, err := ReadPage(w.Dir, p)
		if err != nil {
			if errors.Is(err, ErrOutside) && w.Logf != nil {
				w.Logf("%s: not served (%v)", e.Name(), ErrOutside)
			}
			continue
		}
		w.last[name] = b
		out = append(out, Change{Name: name, Path: p, Content: b})
	}
	return out, nil
}

// Run watches until ctx is done, sending settled changes on out. It returns an error when the
// directory can't be watched (at start, or when the watch ends while ctx is still live).
func (w *Watcher) Run(ctx context.Context, out chan<- Change) error {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fw.Close()
	if err := fw.Add(w.Dir); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-fw.Events:
			if !ok {
				return errors.New("the file watch ended")
			}
			name := PageName(ev.Name)
			if name == "" {
				continue
			}
			w.schedule(ctx, name, ev.Name, w.Debounce, out)
		case err, ok := <-fw.Errors:
			if !ok {
				return errors.New("the file watch ended")
			}
			// Usually an event queue overflow: events were lost, so look at every file again.
			if w.Logf != nil {
				w.Logf("watching %s: %v; rescanning", w.Dir, err)
			}
			if _, statErr := os.Stat(w.Dir); statErr != nil {
				return statErr
			}
			w.rescan(ctx, out)
		}
	}
}

// rescan schedules a settle for every page file present and every page file known before.
func (w *Watcher) rescan(ctx context.Context, out chan<- Change) {
	names := map[string]string{}
	if entries, err := os.ReadDir(w.Dir); err == nil {
		for _, e := range entries {
			if n := PageName(e.Name()); n != "" && !e.IsDir() {
				names[n] = filepath.Join(w.Dir, e.Name())
			}
		}
	}
	w.mu.Lock()
	for n := range w.last {
		if _, ok := names[n]; !ok {
			names[n] = filepath.Join(w.Dir, n+".oui")
		}
	}
	w.mu.Unlock()
	for n, p := range names {
		w.schedule(ctx, n, p, w.Debounce, out)
	}
}

func (w *Watcher) schedule(ctx context.Context, name, path string, d time.Duration, out chan<- Change) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t := w.pending[name]; t != nil {
		t.Stop()
	}
	w.gen[name]++
	g := w.gen[name]
	w.pending[name] = time.AfterFunc(d, func() { w.settle(ctx, name, path, g, out) })
}

// settle reads the file of the schedule numbered g and reports it once it has settled.
func (w *Watcher) settle(ctx context.Context, name, path string, g uint64, out chan<- Change) {
	b, err := ReadPage(w.Dir, path)
	removed := errors.Is(err, fs.ErrNotExist)
	if errors.Is(err, ErrOutside) && w.Logf != nil {
		w.Logf("%s: not served (%v)", filepath.Base(path), ErrOutside)
	}
	if err != nil && !removed {
		if w.Logf != nil {
			w.Logf("reading %s: %v", filepath.Base(path), err)
		}
		return
	}
	// A second read after a short pause must agree, or the writer is still going.
	if !removed {
		time.Sleep(w.Debounce / 3)
		b2, err2 := ReadPage(w.Dir, path)
		if err2 != nil || !bytes.Equal(b, b2) {
			w.schedule(ctx, name, path, w.Debounce, out)
			return
		}
	}
	w.mu.Lock()
	if w.gen[name] != g {
		w.mu.Unlock()
		return
	}
	prev, had := w.last[name]
	graced := w.gone[name]
	w.gone[name] = removed && had && !graced
	w.mu.Unlock()
	if removed && had && !graced {
		// Possibly delete-then-write. Report the removal only if it lasts.
		w.schedule(ctx, name, path, w.EmptyGrace, out)
		return
	}
	if !removed && len(bytes.TrimSpace(b)) == 0 && had && len(bytes.TrimSpace(prev)) > 0 {
		// Possibly truncate-then-write. Re-check after the grace period.
		fi, statErr := os.Stat(path)
		if statErr == nil && time.Since(fi.ModTime()) < w.EmptyGrace {
			w.schedule(ctx, name, path, w.EmptyGrace, out)
			return
		}
	}
	// A state equal to the last one reported is reported again: the reader's copy may have
	// changed since by other means (the daemon reads and writes page files itself), and a file
	// written back to that state must win over them.
	w.mu.Lock()
	if w.gen[name] != g {
		w.mu.Unlock()
		return
	}
	delete(w.gone, name)
	if removed {
		delete(w.last, name)
	} else {
		w.last[name] = b
	}
	delete(w.pending, name)
	w.mu.Unlock()
	select {
	case out <- Change{Name: name, Path: path, Content: b, Removed: removed}:
	case <-ctx.Done():
	}
}
