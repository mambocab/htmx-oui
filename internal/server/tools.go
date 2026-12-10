package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// toolDir provides Query/Mutation tools from a directory (ADR 0007):
//   - tools/<name>.json: a static result, returned for any arguments;
//   - tools/<name> executable (only with AllowExec): args JSON on stdin, result JSON on stdout.
type toolDir struct {
	dir       string
	allowExec bool
	timeout   time.Duration
}

// ToolNames lists the tools a daemon serving dir offers: dir/tools/<name>.json, and executables
// in dir/tools when allowExec is set.
func ToolNames(dir string, allowExec bool) []string {
	return (&toolDir{dir: filepath.Join(dir, "tools"), allowExec: allowExec}).Names()
}

// ErrToolNotFound reports a missing tool; the runtime turns it into tool-not-found with a hint.
type ErrToolNotFound struct {
	Name      string
	Available []string
}

func (e ErrToolNotFound) Error() string {
	return fmt.Sprintf("tool %q not found; available tools: %s", e.Name, strings.Join(e.Available, ", "))
}

// Names lists the tools.
func (t *toolDir) Names() []string {
	entries, err := os.ReadDir(t.dir)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, ".") {
			continue
		}
		if strings.HasSuffix(n, ".json") {
			seen[strings.TrimSuffix(n, ".json")] = true
		} else if t.allowExec && isExecutable(filepath.Join(t.dir, n)) {
			seen[n] = true
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}

func validToolName(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return false
	}
	return true
}

// isExec reports whether name is an executable tool that Call would run (no name.json).
func (t *toolDir) isExec(name string) bool {
	if !t.allowExec || !validToolName(name) {
		return false
	}
	if _, err := os.Stat(filepath.Join(t.dir, name+".json")); err == nil {
		return false
	}
	return isExecutable(filepath.Join(t.dir, name))
}

// toolOutputMax caps what an executable tool may print on stdout (and, separately, stderr).
const toolOutputMax = 16 << 20

// Call runs a tool. Tool names are case-sensitive (spec 6.4). An executable tool first waits
// for armed to close (a nil armed never closes; pass a closed channel to run at once).
func (t *toolDir) Call(ctx context.Context, name string, args any, armed <-chan struct{}) (any, error) {
	if !validToolName(name) {
		return nil, ErrToolNotFound{Name: name, Available: t.Names()}
	}
	if b, err := os.ReadFile(filepath.Join(t.dir, name+".json")); err == nil {
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, fmt.Errorf("tools/%s.json is not valid JSON: %w", name, err)
		}
		return v, nil
	}
	p := filepath.Join(t.dir, name)
	if !t.allowExec || !isExecutable(p) {
		return nil, ErrToolNotFound{Name: name, Available: t.Names()}
	}
	in, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	select {
	case <-armed:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p)
	cmd.Stdin = bytes.NewReader(in)
	// A tool that leaves a child holding stdout open must not hang the call past the timeout.
	cmd.WaitDelay = 2 * time.Second
	out := &cappedBuffer{max: toolOutputMax}
	stderr := &cappedBuffer{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = out, stderr
	err = cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("tools/%s did not finish within %v", name, t.timeout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, fmt.Errorf("tools/%s failed: %v", name, err)
		}
		return nil, fmt.Errorf("tools/%s failed: %v: %s", name, err, msg)
	}
	if out.over {
		return nil, fmt.Errorf("tools/%s printed more than %d MiB", name, toolOutputMax>>20)
	}
	var v any
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		return nil, fmt.Errorf("tools/%s did not print valid JSON: %w", name, err)
	}
	return v, nil
}

// cappedBuffer keeps the first max bytes written and discards the rest. The buffer is not
// embedded: its ReadFrom would let io.Copy (exec's stdout copy) fill it past max.
type cappedBuffer struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room < len(p) {
		b.over = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *cappedBuffer) Bytes() []byte  { return b.buf.Bytes() }
func (b *cappedBuffer) String() string { return b.buf.String() }

// toolStamp identifies one version of a tool file.
type toolStamp struct {
	size int64
	mod  time.Time
	mode os.FileMode
}

// stamps reads the tools folder: tool name to the stamps of its files (name.json and the
// executable name). A missing folder has no tools.
func (t *toolDir) stamps() map[string][2]toolStamp {
	entries, err := os.ReadDir(t.dir)
	if err != nil {
		return nil
	}
	out := map[string][2]toolStamp{}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, ".") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		st := toolStamp{size: fi.Size(), mod: fi.ModTime(), mode: fi.Mode()}
		name, slot := n, 1
		if strings.HasSuffix(n, ".json") {
			name, slot = strings.TrimSuffix(n, ".json"), 0
		}
		v := out[name]
		v[slot] = st
		out[name] = v
	}
	return out
}

// changedTools lists the tool names whose files differ between two stamps.
func changedTools(old, cur map[string][2]toolStamp) []string {
	var out []string
	for n, v := range cur {
		if o, ok := old[n]; !ok || o != v {
			out = append(out, n)
		}
	}
	for n := range old {
		if _, ok := cur[n]; !ok {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// watchTools polls the tools folder and calls changed with the names of tools added, changed
// or removed, until ctx ends.
func (t *toolDir) watchTools(ctx context.Context, every time.Duration, changed func(names []string)) {
	last := t.stamps()
	tk := time.NewTicker(every)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			cur := t.stamps()
			if names := changedTools(last, cur); len(names) > 0 {
				changed(names)
			}
			last = cur
		}
	}
}
