package server

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mambocab/htmx-oui/internal/lang"
)

// TestWidgets: with --widgets, a page that uses a widget gets the fixed script list and an
// island; its action prop fires a host event and its $binding prop takes writes from the
// browser; a page without one loads no widget script.
func TestWidgets(t *testing.T) {
	dir := t.TempDir()
	// A copy of examples/widgets, plus a dot-dir that must never be served.
	wdir := t.TempDir()
	filepath.WalkDir("../../examples/widgets", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel("../../examples/widgets", p)
		b, _ := os.ReadFile(p)
		os.MkdirAll(filepath.Join(wdir, filepath.Dir(rel)), 0o755)
		return os.WriteFile(filepath.Join(wdir, rel), b, 0o644)
	})
	os.WriteFile(filepath.Join(dir, "spark.oui"), []byte(`$day = -1
root = Stack([Sparkline([1, 2, 3], "x", null, $day, @ToAssistant("picked")), TextContent("day " + $day)])
`), 0o644)
	os.WriteFile(filepath.Join(dir, "plain.oui"), []byte(`root = Stack([TextContent("plain")])`), 0o644)
	for _, sub := range []string{".secret", "vendor/.secret", "widgets/.secret"} {
		os.MkdirAll(filepath.Join(wdir, sub), 0o755)
		os.WriteFile(filepath.Join(wdir, sub, "x.js"), []byte("secret"), 0o644)
	}

	s, err := New(Options{Dir: dir, Addr: "127.0.0.1:0", WidgetDirs: []string{wdir}, Logf: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	var info struct{ URL, Token string }
	for deadline := time.Now().Add(5 * time.Second); ; {
		b, err := os.ReadFile(filepath.Join(dir, ".htmx-oui", "daemon.json"))
		if err == nil && json.Unmarshal(b, &info) == nil && info.URL != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	do := func(method, path string, form url.Values, hdr map[string]string) (int, string) {
		t.Helper()
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, _ := http.NewRequest(method, info.URL+path, body)
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	_, page := do("GET", "/p/spark", nil, nil)
	scripts := regexp.MustCompile(`<script src="([^"]+)"`).FindAllStringSubmatch(page, -1)
	var srcs []string
	for _, m := range scripts {
		srcs = append(srcs, m[1])
	}
	want := "/assets/js/oui-behaviors.js /assets/js/oui-widgets.js /vendor/chart.umd.min.js /vendor/d3.min.js /widgets/ChartJS.js /widgets/Sparkline.js /widgets/ZoomScatter.js"
	if got := strings.Join(srcs, " "); !strings.HasSuffix(got, want) {
		t.Fatalf("scripts: %s", got)
	}
	island := regexp.MustCompile(`<div id="[^"]+" data-oui-island="widget" data-oui-widget="Sparkline" data-oui-props="([^"]*)"[^>]*hx-vals="([^"]*)"`).FindStringSubmatch(page)
	if island == nil {
		t.Fatalf("no island in %s", page)
	}
	if props := html.UnescapeString(island[1]); props != `{"values":[1,2,3],"label":"x","color":null,"selected":-1,"onSelect":true}` {
		t.Fatalf("props %s", props)
	}
	var vals struct{ H string }
	json.Unmarshal([]byte(html.UnescapeString(island[2])), &vals)
	sess := regexp.MustCompile(`"X-Oui-Session":\s*"([^"]+)"`).FindStringSubmatch(html.UnescapeString(page))[1]
	cred := regexp.MustCompile(`"X-Oui-Token":\s*"([^"]+)"`).FindStringSubmatch(html.UnescapeString(page))[1]
	hdr := map[string]string{"X-Oui-Session": sess, "X-Oui-Token": cred, "X-Oui-Gen": "1", "HX-Request": "true"}

	// api.set("selected", 2), then api.action("onSelect", "...").
	code, body := do("POST", "/ev", url.Values{"h": {vals.H}, "k": {"set"}, "j": {"2"}, "d": {`{"prop":"selected"}`}}, hdr)
	if code != 200 || !strings.Contains(body, "day 2") || !strings.Contains(html.UnescapeString(body), `"selected":2`) {
		t.Fatalf("set: %d %s", code, body)
	}
	// Writing a prop that is not bindable, or firing one that is not an action, does nothing.
	do("POST", "/ev", url.Values{"h": {vals.H}, "k": {"set"}, "j": {"9"}, "d": {`{"prop":"values"}`}}, hdr)
	do("POST", "/ev", url.Values{"h": {vals.H}, "k": {"action"}, "d": {`{"prop":"label"}`}}, hdr)
	do("POST", "/ev", url.Values{"h": {vals.H}, "k": {"action"}, "d": {`{"prop":"onSelect","message":"Point 2"}`}}, hdr)
	tok := map[string]string{"X-Oui-Token": info.Token}
	_, ev := do("GET", "/api/events/spark?since=0&wait=2s", nil, tok)
	var events []struct {
		Event map[string]any `json:"event"`
	}
	json.Unmarshal([]byte(ev), &events)
	if len(events) != 1 || events[0].Event["type"] != "continue_conversation" || events[0].Event["humanFriendlyMessage"] != "picked" {
		t.Fatalf("events: %s", ev)
	}

	// Scripts are served; dot-files in the widgets dir are not.
	if code, js := do("GET", "/widgets/Sparkline.js", nil, nil); code != 200 || !strings.Contains(js, `OUI.widget("Sparkline"`) {
		t.Fatalf("widget script: %d", code)
	}
	for _, p := range []string{"/assets/js/oui-widgets.js", "/assets/js/oui-behaviors.js"} {
		if code, _ := do("GET", p, nil, nil); code != 200 {
			t.Fatalf("%s: %d", p, code)
		}
	}
	for _, p := range []string{"/vendor/.secret/x.js", "/widgets/.secret/x.js", "/vendor/widgets/.secret/x.js"} {
		if code, _ := do("GET", p, nil, nil); code != 404 {
			t.Fatalf("dot-file %s served: %d", p, code)
		}
	}

	// A page without widgets loads none of their scripts. It names them (and charts.js) for
	// oui.js to add if a later render brings a widget.
	_, plain := do("GET", "/p/plain", nil, nil)
	if strings.Contains(plain, `src="/assets/js/oui-widgets.js"`) || strings.Contains(plain, `src="/widgets/`) {
		t.Fatal("plain page loads widget scripts")
	}
	lateAttr := regexp.MustCompile(`<body[^>]* data-oui-late="([^"]*)"`).FindStringSubmatch(plain)
	if lateAttr == nil {
		t.Fatalf("plain page has no data-oui-late: %s", plain)
	}
	if got, want := html.UnescapeString(lateAttr[1]), `{"chart":["/assets/js/charts.js"],"widget":["/assets/js/oui-widgets.js","/vendor/chart.umd.min.js","/vendor/d3.min.js","/widgets/ChartJS.js","/widgets/Sparkline.js","/widgets/ZoomScatter.js"]}`; got != want {
		t.Fatalf("data-oui-late %s, want %s", got, want)
	}
	// The page that loaded the widget scripts only names charts.js.
	if m := regexp.MustCompile(`<body[^>]* data-oui-late="([^"]*)"`).FindStringSubmatch(page); m == nil || html.UnescapeString(m[1]) != `{"chart":["/assets/js/charts.js"]}` {
		t.Fatalf("spark page data-oui-late: %v", m)
	}

	// The prompt includes the widgets; check/patch know them.
	if code, p := do("GET", "/api/prompt?library=chat", nil, tok); code != 200 || !strings.Contains(p, "\nSparkline(values: number[]") {
		t.Fatalf("prompt: %d", code)
	}
	if code, _ := do("GET", "/api/prompt", nil, nil); code != 403 {
		t.Fatalf("prompt without token: %d", code)
	}
	if res := s.checkResult("spark", "root = Stack([Sparkline([1])])"); len(res["errors"].([]lang.Error)) != 0 {
		t.Fatalf("check: %v", res["errors"])
	}
}

// TestBundledLibraries: every library in assets/vendor is served at /vendor/ and has a
// version in VERSIONS.json; `check` knows the d3 widget; and a page that uses it, exported
// with render --standalone, carries d3 inline: no script loads from anywhere.
func TestBundledLibraries(t *testing.T) {
	s := testServer(t, Options{WidgetDirs: []string{"../../examples/widgets"}})
	var versions map[string]string
	b, err := os.ReadFile("../../assets/vendor/VERSIONS.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &versions); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("../../assets/vendor/*.js")
	if len(files) != len(versions) {
		t.Fatalf("assets/vendor has %d scripts, VERSIONS.json lists %d: %v", len(files), len(versions), versions)
	}
	for _, f := range files {
		name := filepath.Base(f)
		if versions[name] == "" {
			t.Errorf("VERSIONS.json lacks %s", name)
		}
		if w := serveAPI(s, "GET", "/vendor/"+name, ""); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
			t.Errorf("/vendor/%s: %d %s", name, w.Code, w.Header().Get("Content-Type"))
		}
	}
	if !strings.HasPrefix(versions["d3.min.js"], "d3@7.") {
		t.Errorf("d3.min.js: %q, want d3 7.x", versions["d3.min.js"])
	}

	src := `root = Card([ZoomScatter([{x: 1, y: 2}, {x: 3, y: 5, group: "b"}], "x", "y")])`
	if res := s.checkResult("zoom", src); len(res["errors"].([]lang.Error)) != 0 {
		t.Fatalf("check: %v", res["errors"])
	}
	if res := s.checkResult("zoom", `root = Card([ZoomScatter([{x: "a"}])])`); len(res["errors"].([]lang.Error)) == 0 {
		t.Fatal("check: ZoomScatter with a point lacking y passed")
	}
	page, errs, err := s.RenderStatic("zoom", src, true, 10*time.Second)
	if err != nil || len(errs) > 0 {
		t.Fatalf("render: %v %v", err, errs)
	}
	if m := regexp.MustCompile(`<script[^>]* src=`).FindString(page); m != "" {
		t.Fatalf("standalone page loads a script: %s", m)
	}
	d3, _ := os.ReadFile("../../assets/vendor/d3.min.js")
	if !strings.Contains(page, string(d3[:200])) || !strings.Contains(page, `OUI.widget("ZoomScatter"`) {
		t.Fatal("standalone page does not carry d3 and the ZoomScatter script inline")
	}
	if !strings.Contains(page, `data-oui-widget="ZoomScatter"`) {
		t.Fatal("no ZoomScatter island")
	}
}
