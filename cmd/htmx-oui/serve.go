package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/server"
	"github.com/mambocab/htmx-oui/internal/theme"
)

func cmdServe(args []string) error {
	fs, err := parseCommand("serve", args, 0, 1)
	if err != nil {
		return err
	}
	if err := checkLibrary("serve", str(fs, "library")); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	mode, th, file, err := themeFlags("serve", fs)
	if err != nil {
		return err
	}
	s, err := server.New(server.Options{Dir: dir, Addr: str(fs, "addr"), Library: str(fs, "library"),
		WidgetDirs: dirsFlag(fs, "widgets"), AllowHosts: dirsFlag(fs, "allow-host"), AllowExecTools: boolFlag(fs, "allow-exec-tools"),
		Mode: mode, Theme: th, ThemeFile: file})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return s.Run(ctx)
}

func cmdRender(args []string) error {
	fs, err := parseCommand("render", args, 1, 1)
	if err != nil {
		return err
	}
	libName := str(fs, "library")
	if err := checkLibrary("render", libName); err != nil {
		return err
	}
	src, err := readInput(fs.Arg(0))
	if err != nil {
		return err
	}
	dir := "."
	if fs.Arg(0) != "-" {
		dir = filepath.Dir(fs.Arg(0))
	}
	if libName != "" {
		// The first library comment wins, so this one overrides any in the file. Comments are
		// not part of the program.
		src = "// lib: " + libName + "\n" + src
	}
	mode, th, _, err := themeFlags("render", fs)
	if err != nil {
		return err
	}
	s, err := server.New(server.Options{Dir: dir, WidgetDirs: dirsFlag(fs, "widgets"), Static: true, Logf: func(string, ...any) {},
		Mode: mode, Theme: th})
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(filepath.Base(fs.Arg(0)), ".oui")
	html, errs, err := s.RenderStatic(name, src, boolFlag(fs, "standalone"), durFlag(fs, "timeout"))
	if err != nil {
		return err
	}
	fmt.Print(html)
	if len(errs) > 0 {
		enc := json.NewEncoder(os.Stderr)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		enc.Encode(map[string]any{"errors": errs})
	}
	return nil
}

// themeFlags reads --mode and --theme (docs/adr/0012). Warnings about the theme file go to
// stderr. render takes light or dark only: a file has no server to follow the browser.
func themeFlags(cmd string, fs *flag.FlagSet) (mode string, th *theme.Theme, file string, err error) {
	mode = str(fs, "mode")
	if file = str(fs, "theme"); file != "" {
		var warn []string
		if th, warn, err = theme.Load(file); err != nil {
			return "", nil, "", err
		}
		for _, w := range warn {
			fmt.Fprintln(os.Stderr, "htmx-oui: warning:", w)
		}
		if abs, err := filepath.Abs(file); err == nil {
			file = abs
		}
		if mode == "" || (cmd == "serve" && !isSet(fs, "mode") && th.Mode != "") {
			mode = th.Mode
		}
	}
	switch {
	case mode == "" && cmd == "render":
		mode = theme.Light
	case mode == theme.System && cmd == "render":
		return "", nil, "", usageError{cmd: cmd, msg: "--mode system needs the daemon (a rendered file can't follow the browser's setting): use light or dark"}
	case mode != theme.Light && mode != theme.Dark && mode != theme.System:
		return "", nil, "", usageError{cmd: cmd, msg: "--mode must be light, dark or system"}
	}
	return mode, th, file, nil
}

func cmdClient(cmd string, args []string) error {
	fs, err := parseCommand(cmd, args, 1, 1)
	if err != nil {
		return err
	}
	since := ""
	if cmd == "wait" || cmd == "events" {
		since = str(fs, "since")
		if _, err := strconv.ParseUint(since, 10, 64); since != "" && err != nil {
			return usageError{cmd: cmd, msg: "--since must be an event seq (a whole number)"}
		}
	}
	dir := str(fs, "dir")
	name := strings.TrimSuffix(filepath.Base(fs.Arg(0)), ".oui")
	d, err := findDaemon(dir, 2*time.Second)
	if err != nil {
		return err
	}
	esc := url.PathEscape(name)
	switch cmd {
	case "open":
		body, err := d.fetch(http.MethodGet, "/api/page/"+esc, nil, 5*time.Second)
		if err != nil {
			return err
		}
		var p struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(body, &p); err != nil || p.URL == "" {
			return fmt.Errorf("the daemon at %s answered with something other than the page", d.info.URL)
		}
		fmt.Println(p.URL)
		return nil
	case "status":
		body, err := d.fetch(http.MethodGet, "/api/status/"+esc, nil, 0)
		if err != nil {
			return err
		}
		os.Stdout.Write(body)
		var res struct {
			OK bool `json:"ok"`
		}
		if json.Unmarshal(body, &res) == nil && !res.OK {
			return exitError(1)
		}
		return nil
	case "state":
		return d.get("/api/state/" + esc)
	case "events":
		q := ""
		if since != "" {
			q = "?since=" + since
		}
		return d.get("/api/events/" + esc + q)
	case "wait":
		timeout := durFlag(fs, "timeout")
		q := "?wait=" + url.QueryEscape(timeout.String())
		if since != "" {
			q += "&since=" + since
		} else {
			q += "&next=1"
		}
		body, err := d.fetch(http.MethodGet, "/api/events/"+esc+q, nil, timeout+10*time.Second)
		if err != nil {
			return err
		}
		var evs []json.RawMessage
		if err := json.Unmarshal(body, &evs); err != nil {
			return fmt.Errorf("the daemon at %s answered with something other than events", d.info.URL)
		}
		if len(evs) == 0 {
			fmt.Fprintf(os.Stderr, "htmx-oui: no event within %v\n", timeout)
			return exitError(3)
		}
		var pretty bytes.Buffer
		json.Indent(&pretty, evs[0], "", "  ")
		if _, err := fmt.Println(pretty.String()); err != nil {
			return err // not printed: the next wait gets the event again
		}
		if since == "" {
			// Printed: acknowledge it, so the cursor moves past it. A wait killed before this
			// leaves the event to the next wait (at least once, ADR 0007).
			var ev struct {
				Seq uint64 `json:"seq"`
			}
			json.Unmarshal(evs[0], &ev)
			if _, err := d.fetch(http.MethodPost, "/api/events/"+esc+"?ack="+strconv.FormatUint(ev.Seq, 10), nil, 10*time.Second); err != nil {
				fmt.Fprintf(os.Stderr, "htmx-oui: the event was printed but not acknowledged (%v); the next wait prints it again\n", err)
			}
		}
		return nil
	case "patch", "stream":
		body, err := d.fetch(http.MethodPost, "/api/"+cmd+"/"+esc, os.Stdin, 0)
		if err != nil {
			return err
		}
		os.Stdout.Write(body)
		var res struct {
			Errors     []lang.Error `json:"errors"`
			Unresolved []string     `json:"unresolved"`
			Orphans    []string     `json:"orphans"`
			Dropped    []string     `json:"dropped"`
			Incomplete bool         `json:"incomplete"`
			Statements int          `json:"statements"`
			LibError   string       `json:"libraryError"`
		}
		if json.Unmarshal(body, &res) == nil {
			if res.LibError != "" {
				fmt.Fprintln(os.Stderr, "htmx-oui:", res.LibError)
			}
			reportNotRendered(res.Unresolved, res.Orphans, res.Dropped, res.Incomplete, res.Statements == 0)
			if server.HasError(res.Errors) {
				return exitError(1)
			}
		}
		return nil
	}
	return fmt.Errorf("unknown command %s", cmd)
}

// daemon is a running daemon found through DIR/.htmx-oui/daemon.json.
type daemon struct {
	dir  string
	info server.DaemonInfo
}

// findDaemon finds the daemon serving dir, waiting up to wait for one that is starting (its
// daemon.json missing, or naming a daemon not listening yet).
func findDaemon(dir string, wait time.Duration) (*daemon, error) {
	deadline := time.Now().Add(wait)
	for {
		d, err := tryDaemon(dir)
		if err == nil || !time.Now().Before(deadline) {
			return d, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func tryDaemon(dir string) (*daemon, error) {
	start := fmt.Sprintf("start one with: htmx-oui serve %s", dir)
	b, err := os.ReadFile(filepath.Join(dir, ".htmx-oui", "daemon.json"))
	if err != nil {
		return nil, fmt.Errorf("no daemon serves %s; %s", dir, start)
	}
	d := &daemon{dir: dir}
	if err := json.Unmarshal(b, &d.info); err != nil || d.info.URL == "" {
		return nil, fmt.Errorf("no daemon serves %s (%s is not a daemon file); %s", dir, filepath.Join(dir, ".htmx-oui", "daemon.json"), start)
	}
	if !pidRunning(d.info.PID) {
		return nil, fmt.Errorf("no daemon serves %s (daemon.json names pid %d, which is not running); %s", dir, d.info.PID, start)
	}
	u, err := url.Parse(d.info.URL)
	if err == nil {
		var c net.Conn
		if c, err = net.DialTimeout("tcp", u.Host, time.Second); err == nil {
			c.Close()
			return d, nil
		}
	}
	return nil, fmt.Errorf("the daemon serving %s (pid %d) does not answer at %s", dir, d.info.PID, d.info.URL)
}

// daemonFor returns the daemon serving dir, or nil when dir is empty or no daemon runs. With
// wait, it waits up to 2 s for a daemon that is starting, as page commands do.
func daemonFor(dir string, wait bool) *daemon {
	if dir == "" {
		return nil
	}
	w := time.Duration(0)
	if wait {
		w = 2 * time.Second
	}
	d, err := findDaemon(dir, w)
	if err != nil {
		return nil
	}
	return d
}

// fetch makes an agent API request. An error carries the daemon's message only.
func (d *daemon) fetch(method, path string, body io.Reader, timeout time.Duration) ([]byte, error) {
	req, err := http.NewRequest(method, d.info.URL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Oui-Token", d.info.Token)
	c := &http.Client{Timeout: timeout}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the daemon serving %s (pid %d) stopped answering", d.dir, d.info.PID)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("the daemon serving %s (pid %d) stopped answering", d.dir, d.info.PID)
	}
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(b))
		if msg == "" {
			msg = "the daemon refused the request: " + strings.ToLower(http.StatusText(resp.StatusCode))
		}
		return nil, errors.New(msg)
	}
	return b, nil
}

func (d *daemon) get(path string) error {
	b, err := d.fetch(http.MethodGet, path, nil, 0)
	if err != nil {
		return err
	}
	os.Stdout.Write(b)
	return nil
}
