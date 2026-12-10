package server

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mambocab/htmx-oui/internal/lang"
	"github.com/mambocab/htmx-oui/internal/textjs"
)

// The fault tests: daemons killed during patch, stream and wait; a slow SSE reader; patch,
// stream and file writes racing on one page. They use a fixed seed (printed); rerun one with
//
//	go test ./internal/server -run TestFault -args -fault-seed N -fault-rounds M
var (
	faultSeed   = flag.Int64("fault-seed", 1, "seed for the fault tests' timings")
	faultRounds = flag.Int("fault-rounds", 4, "rounds of each fault test (more: a longer run)")
)

// shortParallel runs a slow test that shares nothing with the others side by side with them
// under -short. Full runs keep every test sequential.
func shortParallel(t *testing.T) {
	if testing.Short() {
		t.Parallel()
	}
}

// rounds is -fault-rounds, or 1 with -short when the flag is not given.
func rounds() int {
	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == "fault-rounds" })
	if testing.Short() && !given {
		return 1
	}
	return *faultRounds
}

// The test binary is also the daemon the fault tests start and kill: with OUI_TEST_DAEMON_DIR
// set it serves that directory on a free port until SIGTERM. OUI_TEST_WAIT_HOOK=STAGE:DURATION
// makes cursor waits pause at STAGE (see waitHook), after creating DIR/.htmx-oui/at-STAGE so
// the test knows the daemon got there.
func TestMain(m *testing.M) {
	if dir := os.Getenv("OUI_TEST_DAEMON_DIR"); dir != "" {
		if h := os.Getenv("OUI_TEST_WAIT_HOOK"); h != "" {
			stage, d, _ := strings.Cut(h, ":")
			pause, err := time.ParseDuration(d)
			if err != nil {
				fmt.Fprintln(os.Stderr, "OUI_TEST_WAIT_HOOK:", err)
				os.Exit(2)
			}
			waitHook = func(s string) {
				if s == stage {
					os.WriteFile(filepath.Join(dir, ".htmx-oui", "at-"+stage), nil, 0o600)
					time.Sleep(pause)
				}
			}
		}
		// Exit with the test binary that started this daemon, even when it dies without its
		// cleanups (a timeout panic, a kill): its child is then handed to another parent.
		if parent, err := strconv.Atoi(os.Getenv("OUI_TEST_PARENT")); err == nil {
			go func() {
				for range time.Tick(200 * time.Millisecond) {
					if os.Getppid() != parent {
						os.Exit(1)
					}
				}
			}()
		}
		s, err := New(Options{Dir: dir, Addr: "127.0.0.1:0", Logf: func(string, ...any) {}})
		if err == nil {
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
			err = s.Run(ctx)
			stop()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	// -short: start the shared text engine's warm-up (about 2 s of one core) now, beside the
	// first tests, instead of in the first test that renders text.
	flag.Parse()
	if testing.Short() {
		textjs.Default()
	}
	os.Exit(m.Run())
}

// daemonProc is a daemon in a child process.
type daemonProc struct {
	t    *testing.T
	cmd  *exec.Cmd
	info DaemonInfo
	done chan struct{}
}

// startDaemon starts a daemon on dir in a child process and waits until it answers.
func startDaemon(t *testing.T, dir string, env ...string) *daemonProc {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(append(os.Environ(), "OUI_TEST_DAEMON_DIR="+dir, "OUI_TEST_PARENT="+strconv.Itoa(os.Getpid())), env...)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	d := &daemonProc{t: t, cmd: cmd, done: make(chan struct{})}
	go func() { cmd.Wait(); close(d.done) }()
	t.Cleanup(func() { d.kill(syscall.SIGKILL) })
	deadline := time.Now().Add(10 * time.Second)
	for {
		if info, ok := liveDaemon(filepath.Join(dir, ".htmx-oui")); ok && info.PID == cmd.Process.Pid {
			d.info = info
			return d
		}
		select {
		case <-d.done:
			t.Fatalf("the daemon exited at start: %v", cmd.ProcessState)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the daemon did not start within 10 s")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// kill signals the daemon and waits for it to exit.
func (d *daemonProc) kill(sig syscall.Signal) {
	d.cmd.Process.Signal(sig)
	select {
	case <-d.done:
	case <-time.After(10 * time.Second):
		d.t.Errorf("the daemon did not exit within 10 s of %v", sig)
	}
}

// api makes an agent API request.
func (d *daemonProc) api(method, path string, body io.Reader) (int, []byte, error) {
	req, _ := http.NewRequest(method, d.info.URL+path, body)
	req.Header.Set("X-Oui-Token", d.info.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}

// statusHash is the sourceHash /api/status reports for a page.
func statusHash(t *testing.T, base, token, name string) string {
	t.Helper()
	req, _ := http.NewRequest("GET", base+"/api/status/"+name, nil)
	req.Header.Set("X-Oui-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st struct{ SourceHash string }
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || json.Unmarshal(b, &st) != nil {
		t.Fatalf("status of %s: %d %s", name, resp.StatusCode, b)
	}
	return st.SourceHash
}

// tempLeftovers lists the temporary files of the daemon's file writes left in dir.
func tempLeftovers(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, ".*.oui.*.tmp"))
	return m
}

func seeded(t *testing.T, name string) *rand.Rand {
	t.Logf("%s: seed %d, %d rounds (rerun with -args -fault-seed %d -fault-rounds %d)", name, *faultSeed, rounds(), *faultSeed, rounds())
	return rand.New(rand.NewSource(*faultSeed))
}

// A daemon killed (SIGKILL) at any point of a patch leaves the page file as the old program or
// the new one, never part of one; the restarted daemon serves what is on disk and removes the
// temporary files a killed write left.
func TestFaultKillDuringPatch(t *testing.T) {
	shortParallel(t)
	rng := seeded(t, "TestFaultKillDuringPatch")
	dir := t.TempDir()
	p := filepath.Join(dir, "k.oui")
	filler := func(round int) string { return strings.Repeat(fmt.Sprintf("round %d ", round), 1<<16) } // 0.5 MB
	os.WriteFile(p, []byte("root = Stack([m, big])\nm = CardHeader(\"v0\")\nbig = CardHeader(\""+filler(0)+"\")\n"), 0o644)
	// How long a patch takes, so the kills land across it.
	d := startDaemon(t, dir)
	t0 := time.Now()
	if code, b, err := d.api("POST", "/api/patch/k", strings.NewReader("m = CardHeader(\"v1\")\nbig = CardHeader(\""+filler(1)+"\")\n")); code != 200 {
		t.Fatalf("patch: %d %s %v", code, b, err)
	}
	span := time.Since(t0)
	for round := 2; round < 2+rounds(); round++ {
		old, _ := os.ReadFile(p)
		patch := fmt.Sprintf("m = CardHeader(\"v%d\")\nbig = CardHeader(\"%s\")\n", round, filler(round))
		want, _ := lang.MergeEditDropped(string(old), patch)
		if !strings.HasSuffix(want, "\n") {
			want += "\n"
		}
		delay := time.Duration(rng.Int63n(int64(span)))
		go d.api("POST", "/api/patch/k", strings.NewReader(patch))
		time.Sleep(delay)
		d.kill(syscall.SIGKILL)
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("round %d (kill %v into a %v patch): %v", round, delay, span, err)
		}
		switch string(got) {
		case string(old):
		case want:
		default:
			t.Fatalf("round %d (kill %v into a %v patch): the file is neither the old program (%d bytes) nor the patched one (%d bytes): %d bytes, starting %.80q",
				round, delay, span, len(old), len(want), len(got), got)
		}
		// What a kill between the temporary file's creation and its rename leaves.
		os.WriteFile(filepath.Join(dir, fmt.Sprintf(".k.oui.%d.tmp", round)), got[:len(got)/2], 0o644)
		d = startDaemon(t, dir)
		if h := statusHash(t, d.info.URL, d.info.Token, "k"); h != sourceHash(string(got)) {
			t.Fatalf("round %d: after the restart the daemon runs %s, the file is %s", round, h, sourceHash(string(got)))
		}
		if left := tempLeftovers(dir); len(left) > 0 {
			t.Fatalf("round %d: temporary files left after the restart: %v", round, left)
		}
	}
}

// A daemon stopped (SIGKILL or SIGTERM) in the middle of a stream leaves the file as it was
// (or no file, for a new page); after a restart the page is the file on disk, and nothing of
// the half-sent program is served.
func TestFaultRestartMidStream(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	old := "root = Stack([CardHeader(\"on disk\")])\n"
	os.WriteFile(filepath.Join(dir, "s.oui"), []byte(old), 0o644)
	for _, sig := range []syscall.Signal{syscall.SIGKILL, syscall.SIGTERM} {
		for _, page := range []string{"s", "fresh"} {
			if testing.Short() && (sig == syscall.SIGKILL) != (page == "s") {
				continue // -short: SIGKILL to s and SIGTERM to fresh
			}
			label := fmt.Sprintf("%v during a stream to %s", sig, page)
			d := startDaemon(t, dir)
			pr, pw := io.Pipe()
			req, _ := http.NewRequest("POST", d.info.URL+"/api/stream/"+page, pr)
			req.Header.Set("X-Oui-Token", d.info.Token)
			go func() {
				if resp, err := http.DefaultClient.Do(req); err == nil {
					resp.Body.Close()
				}
			}()
			fmt.Fprint(pw, "root = Stack([CardHeader(\"half sent\"), CardHeader(\"")
			// The daemon shows the partial program (streaming) before it is stopped.
			deadline := time.Now().Add(5 * time.Second)
			for {
				if strings.Contains(pageHTML(t, d.info.URL, page), "half sent") {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s: the stream never reached the page", label)
				}
				time.Sleep(20 * time.Millisecond)
			}
			d.kill(sig)
			pw.CloseWithError(io.ErrUnexpectedEOF)
			b, err := os.ReadFile(filepath.Join(dir, page+".oui"))
			if page == "s" && string(b) != old {
				t.Fatalf("%s: the file is %q, want the old program", label, b)
			}
			if page == "fresh" && !os.IsNotExist(err) {
				t.Fatalf("%s: the stream left a file: %q", label, b)
			}
			d = startDaemon(t, dir)
			if left := tempLeftovers(dir); len(left) > 0 {
				t.Fatalf("%s: temporary files left after the restart: %v", label, left)
			}
			code, body, _ := d.api("GET", "/api/page/"+page, nil)
			if page == "fresh" {
				if code != 404 {
					t.Fatalf("%s: after the restart the page answers %d %s, want 404", label, code, body)
				}
			} else if h := statusHash(t, d.info.URL, d.info.Token, page); h != sourceHash(old) {
				t.Fatalf("%s: after the restart the page runs %s, want the file's %s", label, h, sourceHash(old))
			} else if strings.Contains(pageHTML(t, d.info.URL, page), "half sent") {
				t.Fatalf("%s: after the restart the page shows the half-sent program", label)
			}
			d.kill(syscall.SIGTERM)
		}
	}
}

// pageHTML loads /p/NAME as a browser does.
func pageHTML(t *testing.T, base, name string) string {
	t.Helper()
	resp, err := http.Get(base + "/p/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// pageView loads /p/NAME and returns its session, credential and generation, and the handler
// id of the first button.
func pageView(t *testing.T, base, name string) (sess, cred, gen, button string) {
	t.Helper()
	resp, err := http.Get(base + "/p/" + name)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	page := html.UnescapeString(string(b))
	m := regexp.MustCompile(`"X-Oui-Session":\s*"([^"]+)","X-Oui-Token":\s*"([^"]+)"`).FindStringSubmatch(page)
	g := regexp.MustCompile(`data-oui-gen="(\d+)"`).FindStringSubmatch(page)
	if m == nil || g == nil {
		t.Fatalf("page %s: no session in %.200q", name, page)
	}
	if bt := regexp.MustCompile(`<button[^>]*hx-vals="([^"]*)"`).FindStringSubmatch(string(b)); bt != nil {
		var v struct{ H string }
		json.Unmarshal([]byte(html.UnescapeString(bt[1])), &v)
		button = v.H
	}
	return m[1], m[2], g[1], button
}

// click posts a click on a handler as the page's script does.
func click(t *testing.T, base, sess, cred, gen, h string) {
	t.Helper()
	form := url.Values{"h": {h}, "k": {"click"}}
	req, _ := http.NewRequest("POST", base+"/ev", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Oui-Session", sess)
	req.Header.Set("X-Oui-Token", cred)
	req.Header.Set("X-Oui-Gen", gen)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("click: %d", resp.StatusCode)
	}
}

// waitOnce runs one cursor wait and acknowledges the event, as the wait command does once it
// printed it; seq is 0 on a timeout, err set when the daemon went away.
func (d *daemonProc) waitOnce(name string, timeout time.Duration) (uint64, error) {
	code, b, err := d.api("GET", "/api/events/"+name+"?next=1&wait="+timeout.String(), nil)
	if err != nil {
		return 0, err
	}
	var evs []LoggedEvent
	if code != 200 || json.Unmarshal(b, &evs) != nil {
		return 0, fmt.Errorf("wait: %d %s", code, b)
	}
	if len(evs) == 0 {
		return 0, nil
	}
	seq := evs[0].Seq
	if code, b, err := d.api("POST", fmt.Sprintf("/api/events/%s?ack=%d", name, seq), nil); err != nil {
		return seq, err
	} else if code != http.StatusNoContent {
		return seq, fmt.Errorf("ack: %d %s", code, b)
	}
	return seq, nil
}

// A daemon killed right after events are logged, while a wait is sending one, or while the
// acknowledgement moves the cursor, loses none: after the restart, waits return each event.
// The repeat allowed is the event whose acknowledgement the kill cut off ("after-send",
// "before-save"): the killed wait got it, and the waits after the restart get it again.
func TestFaultWaitCursorAcrossCrash(t *testing.T) {
	shortParallel(t)
	src := "root = Stack([Button(\"Go\", Action([@ToAssistant(\"go\")]))])\n"
	for _, stage := range []string{"", "before-send", "after-send", "before-save"} {
		if testing.Short() && stage != "after-send" {
			continue // -short: the kill after sending, whose event comes again
		}
		t.Run("kill-"+map[string]string{"": "after-logging"}[stage]+stage, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "w.oui"), []byte(src), 0o644)
			d := startDaemon(t, dir)
			sess, cred, gen, h := pageView(t, d.info.URL, "w")
			for i := 0; i < 3; i++ {
				click(t, d.info.URL, sess, cred, gen, h)
			}
			if stage != "" {
				// Restart with the wait paused at the stage, and kill the daemon there.
				d.kill(syscall.SIGTERM)
				d = startDaemon(t, dir, "OUI_TEST_WAIT_HOOK="+stage+":30s")
				type result struct {
					seq uint64
					err error
				}
				res := make(chan result, 1)
				go func() { seq, err := d.waitOnce("w", 5*time.Second); res <- result{seq, err} }()
				// Kill once the daemon is paused at the stage, however long it took to get there.
				at := filepath.Join(dir, ".htmx-oui", "at-"+stage)
				for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
					if _, err := os.Stat(at); err == nil {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("the daemon's wait did not reach %s within 20 s", stage)
					}
				}
				d.kill(syscall.SIGKILL)
				os.Remove(at)
				// The killed wait got nothing (before-send) or event 1 without its
				// acknowledgement going through (after-send, before-save).
				r := <-res
				if r.err == nil || stage != "before-send" && r.seq != 1 {
					t.Fatalf("the wait the kill interrupted returned seq %d, err %v", r.seq, r.err)
				}
			}
			d.kill(syscall.SIGKILL)
			d = startDaemon(t, dir)
			var got []uint64
			for {
				seq, err := d.waitOnce("w", 300*time.Millisecond)
				if err != nil {
					t.Fatal(err)
				}
				if seq == 0 {
					break
				}
				got = append(got, seq)
			}
			want := []uint64{1, 2, 3}
			if !equalSeqs(got, want) {
				t.Fatalf("waits after the restart returned %v, want %v", got, want)
			}
		})
	}
}

// sseReader reads an SSE stream slowly through a small receive buffer and keeps the renders.
type sseReader struct {
	mu      sync.Mutex
	renders []sseRender
}

type sseRender struct {
	id   string
	data string
}

func (r *sseReader) last() (sseRender, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.renders) == 0 {
		return sseRender{}, 0
	}
	return r.renders[len(r.renders)-1], len(r.renders)
}

// A browser that reads its SSE stream slowly while renders come in a burst may miss some, but
// the last render it gets is the newest, and renders arrive in version order. The reader
// stops reading during the burst, through a small receive buffer, so the daemon's writes
// block once the socket buffers (up to 4 MB on Linux) are full.
func TestFaultSlowSSEReader(t *testing.T) {
	shortParallel(t)
	rng := seeded(t, "TestFaultSlowSSEReader")
	dir := t.TempDir()
	filler := strings.Repeat("x", 300<<10)
	os.WriteFile(filepath.Join(dir, "slow.oui"), []byte("root = Stack([x])\nx = CardHeader(\"v0 "+filler+"\")\n"), 0o644)
	d := startDaemon(t, dir)
	sess, cred, _, _ := pageView(t, d.info.URL, "slow")
	u, _ := url.Parse(d.info.URL)
	dialer := net.Dialer{Control: func(network, address string, c syscall.RawConn) error {
		var serr error
		c.Control(func(fd uintptr) { serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096) })
		return serr
	}}
	conn, err := dialer.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /sse?s=%s&t=%s HTTP/1.1\r\nHost: %s\r\n\r\n", sess, cred, u.Host)
	rd := &sseReader{}
	resume := make(chan struct{})
	go func() {
		br := bufio.NewReaderSize(&slowConn{conn: conn, resume: resume}, 64<<10)
		var id string
		var data strings.Builder
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "id: "):
				id = line[4:]
			case strings.HasPrefix(line, "data: "):
				data.WriteString(line[6:])
			case line == "" && id != "":
				rd.mu.Lock()
				rd.renders = append(rd.renders, sseRender{id: id, data: data.String()})
				rd.mu.Unlock()
				id = ""
				data.Reset()
			}
		}
	}()
	time.Sleep(200 * time.Millisecond)
	n := 10 * rounds()
	for i := 1; i <= n; i++ {
		if code, b, err := d.api("POST", "/api/patch/slow", strings.NewReader(fmt.Sprintf("x = CardHeader(\"v%d %s\")\n", i, filler))); code != 200 {
			t.Fatalf("patch %d: %d %s %v", i, code, b, err)
		}
		if rng.Intn(4) == 0 {
			time.Sleep(time.Duration(rng.Intn(20)) * time.Millisecond)
		}
	}
	close(resume)
	final := fmt.Sprintf("v%d ", n)
	deadline := time.Now().Add(60 * time.Second)
	for {
		r, _ := rd.last()
		if strings.Contains(r.data, final) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %d renders the slow reader's last render is %s (%.40q), not the newest", n, r.id, r.data)
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	r, count := rd.last()
	if !strings.Contains(r.data, final) {
		t.Fatalf("a render came after the newest: %s (%.40q)", r.id, r.data)
	}
	rd.mu.Lock()
	defer rd.mu.Unlock()
	var prev uint64
	for _, x := range rd.renders {
		var v, g uint64
		fmt.Sscanf(x.id, "%d:%d", &v, &g)
		if v <= prev {
			t.Fatalf("render %s came after version %d", x.id, prev)
		}
		prev = v
	}
	t.Logf("the slow reader got %d of %d renders", count, n+1)
}

// slowConn reads the first render, then nothing until resume is closed.
type slowConn struct {
	conn   net.Conn
	resume chan struct{}
	n      int
}

func (s *slowConn) Read(p []byte) (int, error) {
	if s.n > 400<<10 {
		<-s.resume
	}
	n, err := s.conn.Read(p)
	s.n += n
	return n, err
}

// Patches, streams and writes of the file by another program, all at once on one page: no
// patch is lost (each one is in the file read right after it unless a whole-file write came in
// between), and at rest the page the daemon serves, and the open view, are the file on disk.
func TestFaultConcurrentWriters(t *testing.T) {
	shortParallel(t)
	rng := seeded(t, "TestFaultConcurrentWriters")
	dir := t.TempDir()
	p := filepath.Join(dir, "c.oui")
	program := func(tag string) string {
		return "root = Stack([p0, p1, w])\np0 = CardHeader(\"p0-" + tag + "\")\np1 = CardHeader(\"p1-" + tag + "\")\nw = CardHeader(\"" + tag + "\")\n"
	}
	os.WriteFile(p, []byte(program("init")), 0o644)
	s := liveServer(t, Options{Addr: "127.0.0.1:0"})
	s.opts.Dir = dir
	s.stateDir = filepath.Join(dir, ".htmx-oui")
	os.MkdirAll(s.stateDir, 0o700)
	s.events = newEventLog(s.stateDir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	var info DaemonInfo
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var ok bool
		if info, ok = liveDaemon(s.stateDir); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the daemon did not start")
		}
	}
	api := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, info.URL+path, strings.NewReader(body))
		req.Header.Set("X-Oui-Token", info.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	// An open view of the page, with a browser connected.
	view, err := func() (*session, error) { s.catchUp("c"); return s.newSession("c", modeView) }()
	if err != nil {
		t.Fatal(err)
	}
	ch := view.subscribe()
	defer view.unsubscribe(ch)
	go func() {
		for range ch {
		}
	}()

	// Whole-file writes (stream, external) started and finished: a patch is checked only when
	// none was in flight from its start until the file was read after it.
	var wholeStarted, wholeDone atomic.Int64
	var wg sync.WaitGroup
	stop := time.Now().Add(time.Duration(rounds()) * 500 * time.Millisecond)
	var failMu sync.Mutex
	var fails []string
	fail := func(f string, a ...any) {
		failMu.Lock()
		fails = append(fails, fmt.Sprintf(f, a...))
		failMu.Unlock()
	}
	seeds := []int64{rng.Int63(), rng.Int63(), rng.Int63(), rng.Int63()}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewSource(seeds[i]))
			for k := 0; time.Now().Before(stop); k++ {
				val := fmt.Sprintf("p%d-%d", i, k)
				done0 := wholeDone.Load()
				started0 := wholeStarted.Load()
				code, body := api("POST", "/api/patch/c", fmt.Sprintf("p%d = CardHeader(%q)\n", i, val))
				if code != 200 {
					fail("patch %s: %d %s", val, code, body)
					return
				}
				b, _ := os.ReadFile(p)
				quiet := started0 == done0 && wholeStarted.Load() == started0
				if quiet && !strings.Contains(string(b), `"`+val+`"`) {
					fail("patch %s is not in the file read right after it, and no whole-file write came in between:\n%s", val, b)
				}
				time.Sleep(time.Duration(r.Intn(5)) * time.Millisecond)
			}
		}()
	}
	wg.Add(2)
	go func() { // stream
		defer wg.Done()
		r := rand.New(rand.NewSource(seeds[2]))
		for k := 0; time.Now().Before(stop); k++ {
			wholeStarted.Add(1)
			prog := program(fmt.Sprintf("stream-%d", k))
			pr, pw := io.Pipe()
			go func() {
				for len(prog) > 0 {
					n := min(len(prog), 1+r.Intn(40))
					pw.Write([]byte(prog[:n]))
					prog = prog[n:]
					time.Sleep(time.Millisecond)
				}
				pw.Close()
			}()
			req, _ := http.NewRequest("POST", info.URL+"/api/stream/c", pr)
			req.Header.Set("X-Oui-Token", info.Token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				fail("stream: %v", err)
				return
			}
			resp.Body.Close()
			wholeDone.Add(1)
			time.Sleep(time.Duration(r.Intn(30)) * time.Millisecond)
		}
	}()
	go func() { // another program writing the file: truncate and write, or a rename
		defer wg.Done()
		r := rand.New(rand.NewSource(seeds[3]))
		for k := 0; time.Now().Before(stop); k++ {
			wholeStarted.Add(1)
			prog := program(fmt.Sprintf("ext-%d", k))
			if r.Intn(2) == 0 {
				os.WriteFile(p, []byte(prog), 0o644)
			} else {
				tmp := filepath.Join(dir, "c.oui.editor-tmp")
				os.WriteFile(tmp, []byte(prog), 0o644)
				os.Rename(tmp, p)
			}
			wholeDone.Add(1)
			time.Sleep(time.Duration(r.Intn(40)) * time.Millisecond)
		}
	}()
	wg.Wait()
	for _, f := range fails {
		t.Error(f)
	}
	// At rest, without an API call (which would read the file itself): the loaded page and
	// the open view run the file on disk.
	disk, _ := os.ReadFile(p)
	var pageSrc, viewSrc string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		pageSrc = loadedSrc(s, "c")
		view.mu.Lock()
		viewSrc = view.src
		view.mu.Unlock()
		if pageSrc == string(disk) && viewSrc == string(disk) {
			break
		}
	}
	if pageSrc != string(disk) || viewSrc != string(disk) {
		t.Fatalf("3 s after the last write the daemon is not at the file on disk:\n file: %q\n page: %q\n view: %q", disk, pageSrc, viewSrc)
	}
}

// A file written back to the state the watcher last reported, right after a patch (or after an
// API call loaded a newer write), is what the page shows: the watcher reports the settled state
// even though it is the one it reported before.
func TestFileWrittenBackAfterDaemonChange(t *testing.T) {
	shortParallel(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "c.oui")
	x := "root = Stack([a])\na = CardHeader(\"x\")\n"
	os.WriteFile(p, []byte(x), 0o644)
	s := liveServer(t, Options{Dir: dir, Addr: "127.0.0.1:0"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(5 * time.Second); s.getPage("c") == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the daemon did not load the page")
		}
	}
	time.Sleep(300 * time.Millisecond) // the watcher has settled on x
	hows := []string{"patch", "status after a write"}
	if testing.Short() {
		hows = hows[:1]
	}
	for _, how := range hows {
		if how == "patch" {
			if w := serveAPI(s, "POST", "/api/patch/c", "a = CardHeader(\"y\")\n"); w.Code != 200 {
				t.Fatalf("patch: %d %s", w.Code, w.Body)
			}
		} else {
			os.WriteFile(p, []byte("root = Stack([a])\na = CardHeader(\"z\")\n"), 0o644)
			serveAPI(s, "GET", "/api/status/c", "")
		}
		os.WriteFile(p, []byte(x), 0o644) // back to x, within the watcher's debounce
		var src string
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if src = loadedSrc(s, "c"); src == x {
				break
			}
		}
		if src != x {
			t.Fatalf("%s, then the file written back: 3 s later the page is %q, the file %q", how, src, x)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// loadedSrc is the program the daemon has loaded for a page ("" for none).
func loadedSrc(s *Server, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pg := s.pages[name]; pg != nil {
		return pg.src
	}
	return ""
}

// Loading a page, and the API reading it, while its program changes (run with -race).
func TestPageReadDuringChanges(t *testing.T) {
	shortParallel(t)
	s := liveServer(t, Options{})
	p := filepath.Join(s.opts.Dir, "r.oui")
	srcs := []string{"root = Stack([CardHeader(\"a\")])\n", "// lib: chat\nroot = Card([CardHeader(\"b\")])\n"}
	os.WriteFile(p, []byte(srcs[0]), 0o644)
	s.setPage("r", srcs[0], false)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			s.setPage("r", srcs[i%2], i%3 == 0)
		}
	}()
	for i := 0; i < 50; i++ {
		serveAPI(s, "GET", "/p/r", "")
		serveAPI(s, "GET", "/api/pages", "")
		serveAPI(s, "GET", "/api/page/r", "")
	}
	close(stop)
	<-done
}
