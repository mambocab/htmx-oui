package server

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The scheme rule is upstream's safeUrl.
func TestSafeURL(t *testing.T) {
	for u, want := range map[string]bool{
		"https://example.com": true, "mailto:a@b.c": true, "tel:+1555": true, "example.com/x": true, "/p/other": true,
		"": false, "  ": false, "javascript:alert(1)": false, " JavaScript :x": false, "java\tscript:x": false,
		"data:text/html,x": false, "vbscript:x": false, "file:///etc/passwd": false,
	} {
		if got := safeURL(u); got != want {
			t.Errorf("safeURL(%q) = %v, want %v", u, got, want)
		}
	}
}

// Every @OpenUrl step of a click comes back on its response, in order.
func TestOpenURLHeader(t *testing.T) {
	dir := t.TempDir()
	src := `root = Stack([Button("Go", Action([@OpenUrl("https://a.example/ü?x=1,2"), @OpenUrl("javascript:alert(1)"), @OpenUrl("tel:+1555")]))])` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "p.oui"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Dir: dir, Addr: "127.0.0.1:0", Logf: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	var info struct{ URL string }
	for deadline := time.Now().Add(5 * time.Second); info.URL == ""; {
		if b, err := os.ReadFile(filepath.Join(dir, ".htmx-oui", "daemon.json")); err == nil {
			json.Unmarshal(b, &info)
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon.json not written")
		}
		time.Sleep(20 * time.Millisecond)
	}
	resp, err := http.Get(info.URL + "/p/p")
	if err != nil {
		t.Fatal(err)
	}
	var page strings.Builder
	buf := make([]byte, 1<<16)
	for {
		n, err := resp.Body.Read(buf)
		page.Write(buf[:n])
		if err != nil {
			break
		}
	}
	resp.Body.Close()
	p := html.UnescapeString(page.String())
	sess := regexp.MustCompile(`"X-Oui-Session":\s*"([^"]+)"`).FindStringSubmatch(p)
	cred := regexp.MustCompile(`"X-Oui-Token":\s*"([^"]+)"`).FindStringSubmatch(p)
	h := regexp.MustCompile(`hx-vals="\{"h":"([^"]+)"\}"`).FindStringSubmatch(p)
	if sess == nil || cred == nil || h == nil {
		t.Fatalf("page lacks session, credential or handler:\n%s", p)
	}
	form := url.Values{"h": {h[1]}, "k": {"click"}}
	req, _ := http.NewRequest("POST", info.URL+"/ev", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Oui-Session", sess[1])
	req.Header.Set("X-Oui-Token", cred[1])
	req.Header.Set("X-Oui-Gen", "1")
	req.Header.Set("HX-Request", "true")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	raw := resp.Header.Get("X-Oui-Open-Url")
	dec, err := url.PathUnescape(raw)
	var urls []string
	if err == nil {
		err = json.Unmarshal([]byte(dec), &urls)
	}
	if want := []string{"https://a.example/ü?x=1,2", "tel:+1555"}; err != nil || !reflect.DeepEqual(urls, want) {
		t.Fatalf("X-Oui-Open-Url %q: %v %v, want %v", raw, urls, err, want)
	}
}
