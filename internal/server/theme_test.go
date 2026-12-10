package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mambocab/htmx-oui/internal/theme"
)

const darkMark = `openui-text-content-markdown-dark-mode"` // TextContentWrapper in dark mode (the end of its class)

func getPage(s *Server, hint string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/p/p", nil)
	if hint != "" {
		r.Header.Set("Sec-CH-Prefers-Color-Scheme", hint)
	}
	s.routes().ServeHTTP(w, r)
	return w
}

// --mode system: the first render follows the client hint (light without one), the page
// carries no data-openui-theme, and a mode event renders the view again in the browser's mode.
func TestModeSystemFollowsBrowser(t *testing.T) {
	s := testServer(t, Options{Mode: theme.System})
	s.setPage("p", "root = Stack([TextContent(\"**hi**\")])\n", false)

	w := getPage(s, `"dark"`)
	body := w.Body.String()
	if !strings.Contains(body, darkMark) || !strings.Contains(body, `data-oui-mode="dark"`) || strings.Contains(body, "data-openui-theme") {
		t.Fatalf("page for a dark client hint:\n%.600s", body)
	}
	if w.Header().Get("Accept-CH") != "Sec-CH-Prefers-Color-Scheme" || w.Header().Get("Critical-CH") == "" {
		t.Fatalf("no client hint asked for: %v", w.Header())
	}
	if body := getPage(s, "").Body.String(); strings.Contains(body, darkMark) || !strings.Contains(body, `data-oui-mode="light"`) {
		t.Fatalf("page without a hint is not light:\n%.600s", body)
	}

	ss := testSession(t, s, "root = Stack([TextContent(\"**hi**\")])\n")
	v0 := ss.version
	html, v1, _, _ := ss.handle("", "mode", 0, "dark", nil)
	if !strings.Contains(html, darkMark) || v1 <= v0 {
		t.Fatalf("mode event: version %d -> %d, html %.300s", v0, v1, html)
	}
	if _, v2, _, _ := ss.handle("", "mode", 0, "dark", nil); v2 != v1 {
		t.Fatal("the same mode rendered again")
	}
	if html, _, _, _ := ss.handle("", "mode", 0, "purple", nil); !strings.Contains(html, darkMark) {
		t.Fatal("an unknown mode changed the view")
	}
	var st struct {
		Theme map[string]any `json:"theme"`
	}
	json.Unmarshal(serveAPI(s, "GET", "/api/status/p", "").Body.Bytes(), &st)
	if st.Theme["mode"] != "system" || st.Theme["shown"] != "dark" {
		t.Fatalf("status theme %v", st.Theme)
	}
	if html, _, _, _ := ss.handle("", "mode", 0, "light", nil); strings.Contains(html, darkMark) {
		t.Fatal("mode event back to light kept dark text")
	}
}

// A pinned mode is written on <html> as useThemeModePreference writes it, and the browser's
// mode doesn't change it.
func TestModePinned(t *testing.T) {
	th, _, err := theme.Parse([]byte(`{"lightTheme": {"background": "white"}, "darkTheme": {"background": "black", "barChartPalette": ["#123456"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	s := testServer(t, Options{Mode: theme.Dark, Theme: th})
	s.setPage("p", "root = Stack([TextContent(\"**hi**\")])\n", false)
	body := getPage(s, `"light"`).Body.String()
	for _, want := range []string{`<html lang="en" data-openui-theme="dark" style="color-scheme: dark">`, darkMark,
		`<style data-oui-theme="">body { --openui-background: black; }</style>`, `"barChartPalette":["#123456"]`} {
		if !strings.Contains(body, want) {
			t.Fatalf("pinned dark page lacks %s:\n%.900s", want, body)
		}
	}
	if strings.Contains(body, "data-oui-mode") {
		t.Fatal("a pinned page asks the browser for its mode")
	}
	ss := testSession(t, s, "root = Stack([TextContent(\"**hi**\")])\n")
	if html, _, _, _ := ss.handle("", "mode", 0, "light", nil); !strings.Contains(html, darkMark) {
		t.Fatal("a mode event changed a pinned view")
	}
}

// render --standalone: light by default (ThemeProvider's default), dark when asked.
func TestRenderStaticMode(t *testing.T) {
	for _, mode := range []string{"", theme.Dark} {
		s := testServer(t, Options{Mode: mode})
		html, _, err := s.RenderStatic("p", "root = Stack([TextContent(\"**hi**\")])\n", true, 0)
		if err != nil {
			t.Fatal(err)
		}
		want := mode
		if want == "" {
			want = theme.Light
		}
		if !strings.Contains(html, `data-openui-theme="`+want+`"`) || strings.Contains(html, darkMark) != (want == theme.Dark) {
			t.Fatalf("render in mode %q: %.400s", mode, html)
		}
	}
}
