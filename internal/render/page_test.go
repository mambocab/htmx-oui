package render

import (
	"encoding/json"
	"strings"
	"testing"
)

// An inlined script can't end its <script> element early or change how its end is found.
func TestPageInlineScript(t *testing.T) {
	js := `var a = "</script>", b = "</SCRIPT >", c = /<!--/, d = "<!-- <script>";`
	page := Page("", PageOptions{Standalone: true, Inline: func(p string) string {
		if strings.HasSuffix(p, ".js") {
			return js
		}
		return ""
	}})
	low := strings.ToLower(page)
	if n, want := strings.Count(low, "</script"), strings.Count(page, "\n<script>"); n != want || want == 0 {
		t.Fatalf("%d script end tags for %d scripts:\n%s", n, want, page)
	}
	if strings.Contains(page, "<!--") {
		t.Fatalf("<!-- left in an inlined script:\n%s", page)
	}
	if !strings.Contains(page, `var a = "<\/script>", b = "<\/SCRIPT >", c = /<\x21--/, d = "<\x21-- <script>";`) {
		t.Fatalf("script changed in other ways:\n%s", page)
	}
}

// A page that can draw widgets carries upstream's default theme for the modes it can show
// (api.theme() in oui-widgets.js); a page without widgets carries none.
func TestPageWidgetThemeDefaults(t *testing.T) {
	const tag = `<script type="application/json" id="oui-theme-defaults">`
	for _, c := range []struct {
		name              string
		o                 PageOptions
		want, light, dark bool
	}{
		{"no widgets", PageOptions{Mode: "system"}, false, false, false},
		{"widgets, system", PageOptions{Mode: "system", WidgetScripts: []string{"/assets/js/oui-widgets.js"}}, true, true, true},
		{"late widgets, system", PageOptions{Mode: "system", Session: "s", LateWidgets: []string{"/assets/js/oui-widgets.js"}}, true, true, true},
		{"widgets, light", PageOptions{Mode: "light", WidgetScripts: []string{"/assets/js/oui-widgets.js"}}, true, true, false},
		{"widgets, dark", PageOptions{Mode: "dark", WidgetScripts: []string{"/assets/js/oui-widgets.js"}}, true, false, true},
	} {
		page := Page("", c.o)
		i := strings.Index(page, tag)
		if (i >= 0) != c.want {
			t.Errorf("%s: theme defaults present = %v, want %v", c.name, i >= 0, c.want)
			continue
		}
		if i < 0 {
			continue
		}
		body := page[i+len(tag):]
		body = body[:strings.Index(body, "</script>")]
		var d map[string]map[string]any
		if err := json.Unmarshal([]byte(body), &d); err != nil {
			t.Fatalf("%s: theme defaults are not JSON: %v", c.name, err)
		}
		_, light := d["light"]
		_, dark := d["dark"]
		if light != c.light || dark != c.dark {
			t.Errorf("%s: modes light=%v dark=%v, want light=%v dark=%v", c.name, light, dark, c.light, c.dark)
		}
		if light && d["light"]["textInfoPrimary"] == nil || dark && d["dark"]["foreground"] == nil {
			t.Errorf("%s: theme defaults lack upstream tokens: %.200s", c.name, body)
		}
	}
}
