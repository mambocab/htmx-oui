package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The agent loop of skills/htmx-oui/SKILL.md through the CLI, without a browser (clicks are
// posted as the page's script posts them); reference/scripts/agent-loop.mjs runs it with
// Chromium. Rerun with: go test ./cmd/htmx-oui -run TestAgentLoop -args -loop-seed N -loop-rounds M
var (
	loopSeed   = flag.Int64("loop-seed", 1, "seed for the order of the write styles")
	loopRounds = flag.Int("loop-rounds", 3, "rounds of write-then-command (more: a longer run)")
)

// The test binary is also the CLI: with OUI_CLI_TEST_MAIN set it runs main with its arguments.
func TestMain(m *testing.M) {
	if os.Getenv("OUI_CLI_TEST_MAIN") != "" {
		os.Args = append([]string{"htmx-oui"}, os.Args[1:]...)
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type run struct {
	code     int
	out, err string
}

// shortParallel runs a test side by side with the others under -short (each runs the CLI in
// its own processes and directories). Full runs keep every test sequential.
func shortParallel(t *testing.T) {
	if testing.Short() {
		t.Parallel()
	}
}

// cli runs a command of the CLI to completion.
func cli(t *testing.T, stdin string, args ...string) run {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "OUI_CLI_TEST_MAIN=1")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return run{code, out.String(), errb.String()}
}

// serveBG starts `serve DIR` (with any extra flags) in the background, as the skill does, and
// returns a function that stops it.
func serveBG(t *testing.T, dir string, flags ...string) func() {
	t.Helper()
	cmd := exec.Command(os.Args[0], append(append([]string{"serve", "--addr", "127.0.0.1:0"}, flags...), dir)...)
	cmd.Env = append(os.Environ(), "OUI_CLI_TEST_MAIN=1")
	var logb bytes.Buffer
	cmd.Stderr = &logb
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	stop := func() {
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			cmd.Process.Kill()
			t.Errorf("serve did not stop within 10 s of SIGTERM")
		}
	}
	t.Cleanup(func() { cmd.Process.Kill() })
	return stop
}

func hash12(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:6])
}

func TestAgentLoop(t *testing.T) {
	shortParallel(t)
	rounds := *loopRounds
	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == "loop-rounds" })
	if testing.Short() && !given {
		rounds = 1
	}
	t.Logf("seed %d, %d rounds (rerun with -args -loop-seed %d -loop-rounds %d)", *loopSeed, rounds, *loopSeed, rounds)
	rng := rand.New(rand.NewSource(*loopSeed))
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name+".oui") }
	writers := map[string]func(name, src string){
		"truncate-and-write": func(name, src string) { os.WriteFile(path(name), []byte(src), 0o644) },
		"temp-and-rename": func(name, src string) {
			tmp := filepath.Join(dir, "."+name+".agent-tmp")
			os.WriteFile(tmp, []byte(src), 0o644)
			os.Rename(tmp, path(name))
		},
		"delete-and-write": func(name, src string) {
			os.Remove(path(name))
			os.WriteFile(path(name), []byte(src), 0o644)
		},
	}
	styles := []string{"truncate-and-write", "temp-and-rename", "delete-and-write"}
	form := func(title string) string {
		return "root = Stack([title, form])\ntitle = CardHeader(" + fmt.Sprintf("%q", title) + ")\n" +
			"form = Form(\"ship\", Buttons([send]), [FormControl(\"Version\", Input(\"version\", \"Which version?\"))])\n" +
			"send = Button(\"Send\", @ToAssistant(\"sent\"))\n"
	}
	status := func(name, src string, wantOK bool, what string) {
		t.Helper()
		r := cli(t, "", "status", name, "--dir", dir)
		var st struct {
			OK         bool
			SourceHash string
		}
		if err := json.Unmarshal([]byte(r.out), &st); err != nil {
			t.Fatalf("%s: status printed no JSON (exit %d): %s", what, r.code, r.err)
		}
		if st.SourceHash != hash12(src) {
			t.Errorf("%s: status reports sourceHash %s, the file written just before is %s", what, st.SourceHash, hash12(src))
		}
		wantCode := map[bool]int{true: 0, false: 1}[wantOK]
		if st.OK != wantOK || r.code != wantCode {
			t.Errorf("%s: status ok=%v exit %d, want ok=%v exit %d: %.300s", what, st.OK, r.code, wantOK, wantCode, r.out)
		}
	}

	writers["truncate-and-write"]("ask", form("Question 0"))
	if r := cli(t, "", "open", "ask", "--dir", dir); r.code != 1 || !strings.Contains(r.err, "no daemon serves") {
		t.Fatalf("open with no daemon: exit %d %s", r.code, r.err)
	}
	stop := serveBG(t, dir)
	r := cli(t, "", "open", "ask", "--dir", dir)
	if r.code != 0 || !strings.HasSuffix(strings.TrimSpace(r.out), "/p/ask") {
		t.Fatalf("open right after serve: exit %d %q %s", r.code, r.out, r.err)
	}
	base := strings.TrimSuffix(strings.TrimSpace(r.out), "/p/ask")

	for round := 0; round < rounds; round++ {
		rng.Shuffle(len(styles), func(i, j int) { styles[i], styles[j] = styles[j], styles[i] })
		for _, style := range styles {
			what := fmt.Sprintf("round %d, %s", round, style)
			good := form(fmt.Sprintf("Question %d %s", round, style))
			writers[style]("ask", good)
			status("ask", good, true, what+", good program")
			bad := fmt.Sprintf("root = Stack([Nope(\"broken %d\")])\n", round)
			writers[style]("ask", bad)
			status("ask", bad, false, what+", broken program")
			writers[style]("ask", good)
			status("ask", good, true, what+", fixed again")
			fresh := fmt.Sprintf("new-%d-%s", round, style)
			writers[style](fresh, form(fresh))
			if r := cli(t, "", "open", fresh, "--dir", dir); r.code != 0 || !strings.Contains(r.out, "/p/"+fresh) {
				t.Errorf("%s: open right after writing a new page: exit %d %s", what, r.code, r.err)
			}
			if r := cli(t, fmt.Sprintf("title = CardHeader(\"patched %d\")\n", round), "patch", "ask", "--dir", dir); r.code != 0 {
				t.Errorf("%s: patch: exit %d %s %s", what, r.code, r.err, r.out)
			}
			b, _ := os.ReadFile(path("ask"))
			status("ask", string(b), true, what+", after patch")
		}
	}
	if r := cli(t, "", "status", "nosuch", "--dir", dir); r.code != 1 || strings.TrimSpace(r.err) != "htmx-oui: no page nosuch" {
		t.Errorf("status of a missing page: exit %d %q", r.code, r.err)
	}
	if r := cli(t, "", "wait", "ask", "--dir", dir, "--since", "x"); r.code != 2 {
		t.Errorf("wait --since x: exit %d, want 2", r.code)
	}

	// Hear back: a click (as the page posts it), then wait prints it, once.
	question := form("Which version ships?")
	writers["truncate-and-write"]("ask", question)
	status("ask", question, true, "the question")
	clickSend := func(typed string) {
		t.Helper()
		resp, err := http.Get(base + "/p/ask")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		page := string(b)
		hdr := regexp.MustCompile(`"X-Oui-Session":"([^"]+)","X-Oui-Token":"([^"]+)"`).FindStringSubmatch(html.UnescapeString(page))
		gen := regexp.MustCompile(`data-oui-gen="(\d+)"`).FindStringSubmatch(page)
		var handlers []string
		for _, m := range regexp.MustCompile(`hx-vals="([^"]*)"`).FindAllStringSubmatch(page, -1) {
			var v struct{ H string }
			json.Unmarshal([]byte(html.UnescapeString(m[1])), &v)
			handlers = append(handlers, v.H)
		}
		if hdr == nil || gen == nil || len(handlers) < 2 {
			t.Fatalf("the page lacks its session or handlers: %.300s", page)
		}
		post := func(form url.Values) {
			req, _ := http.NewRequest("POST", base+"/ev", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("X-Oui-Session", hdr[1])
			req.Header.Set("X-Oui-Token", hdr[2])
			req.Header.Set("X-Oui-Gen", gen[1])
			resp, err := http.DefaultClient.Do(req)
			if err != nil || resp.StatusCode != 200 {
				t.Fatalf("event %v: %v %v", form, err, resp)
			}
			resp.Body.Close()
		}
		// The input's handler, then the button's (document order).
		post(url.Values{"h": {handlers[0]}, "k": {"input"}, "v": {typed}})
		post(url.Values{"h": {handlers[len(handlers)-1]}, "k": {"click"}})
	}
	typed := fmt.Sprintf("v%d", rng.Intn(1e6))
	clickSend(typed)
	r = cli(t, "", "wait", "ask", "--dir", dir, "--timeout", "10s")
	var ev struct {
		Seq        uint64
		SourceHash string
		Event      struct {
			HumanFriendlyMessage string
			FormState            map[string]map[string]struct{ Value any }
		}
	}
	if r.code != 0 || json.Unmarshal([]byte(r.out), &ev) != nil {
		t.Fatalf("wait after the click: exit %d %s %s", r.code, r.out, r.err)
	}
	if v := ev.Event.FormState["ship"]["version"].Value; v != typed || ev.Event.HumanFriendlyMessage != "sent" || ev.SourceHash != hash12(question) {
		t.Errorf("wait printed %s; want formState ship.version %q, message \"sent\", sourceHash %s", r.out, typed, hash12(question))
	}
	if r := cli(t, "title = CardHeader(\"Got it\")\n", "patch", "ask", "--dir", dir); r.code != 0 {
		t.Errorf("acknowledging patch: exit %d %s", r.code, r.err)
	}
	if r := cli(t, "", "wait", "ask", "--dir", dir, "--timeout", "300ms"); r.code != 3 {
		t.Errorf("wait with nothing to report: exit %d, want 3: %s", r.code, r.out)
	}

	// A click, then a daemon restart before the agent waits: the click is not lost, nor
	// printed twice.
	clickSend("again")
	stop()
	serveBG(t, dir)
	r = cli(t, "", "wait", "ask", "--dir", dir, "--timeout", "5s")
	var ev2 struct{ Seq uint64 }
	if r.code != 0 || json.Unmarshal([]byte(r.out), &ev2) != nil || ev2.Seq != ev.Seq+1 {
		t.Fatalf("wait after the restart: exit %d %s %s, want seq %d", r.code, r.out, r.err, ev.Seq+1)
	}
	if r := cli(t, "", "wait", "ask", "--dir", dir, "--timeout", "300ms"); r.code != 3 {
		t.Errorf("a second wait after the restart: exit %d, want 3: %s", r.code, r.out)
	}
}
