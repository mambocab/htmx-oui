package render

import (
	"encoding/json"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/mambocab/htmx-oui/internal/theme"
)

// PageOptions configures the HTML page around a rendered tree.
type PageOptions struct {
	Title      string
	Session    string // session id; empty for a static page
	Token      string // per-run token required on POSTs
	Version    uint64
	Gen        uint64 // source generation of the render (stale-click detection)
	NeedCharts bool
	// Standalone inlines all CSS and JS so the file works from disk with no server.
	Standalone bool
	// Panes are the standalone page's templates (Result.Panes), placed after #root.
	Panes string
	// Inline returns the content of an embedded asset for standalone pages.
	Inline func(path string) string
	// WidgetScripts are the widget scripts the page needs (the widget runtime, libraries from
	// vendor.json, widget scripts), in load order.
	WidgetScripts []string
	// LateWidgets are the widget scripts (in load order) a live page without widgets adds when
	// a later render brings one. Empty when WidgetScripts has them.
	LateWidgets []string
	// Mode is the host's choice (docs/adr/0012): "light" or "dark" pin the mode the way
	// useThemeModePreference does (data-openui-theme and color-scheme on <html>); "system"
	// follows the browser, and oui.js reports its mode to the server. "" writes neither.
	Mode string
	// Shown is the mode the body was rendered in ("light" or "dark"); with "system" it is
	// written as <html data-oui-mode>, which oui.js compares with the browser's mode.
	Shown string
	// ThemeHead is the custom theme's head HTML (theme.Theme.HeadHTML), or "".
	ThemeHead string
}

const chartsScript = "/assets/js/charts.js"

// Page wraps body HTML (the output of RenderRoot) in a full document.
func Page(body string, o PageOptions) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"en\"")
	switch o.Mode {
	case "light", "dark":
		b.WriteString(` data-openui-theme="` + o.Mode + `" style="color-scheme: ` + o.Mode + `"`)
	case "system":
		b.WriteString(` style="color-scheme: ` + html.EscapeString(o.Shown) + `" data-oui-mode="` + html.EscapeString(o.Shown) + `"`)
	}
	b.WriteString(">\n<head>\n<meta charset=\"utf-8\">\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	b.WriteString("<title>" + html.EscapeString(o.Title) + "</title>\n")
	css := []string{"/assets/upstream/openui.css", "/assets/page.css"}
	js := []string{"/vendor/htmx.min.js", "/vendor/idiomorph-ext.min.js", "/vendor/htmx-ext-sse.min.js", "/assets/js/oui.js", "/assets/js/oui-behaviors.js"}
	if o.NeedCharts {
		js = append(js, chartsScript)
	}
	js = append(js, o.WidgetScripts...)
	for _, c := range css {
		if o.Standalone {
			b.WriteString("<style>" + o.Inline(c) + "</style>\n")
		} else {
			b.WriteString(`<link rel="stylesheet" href="` + c + "\">\n")
		}
	}
	b.WriteString(o.ThemeHead)
	if len(o.WidgetScripts) > 0 || len(o.LateWidgets) > 0 {
		b.WriteString(widgetThemeDefaults(o.Mode))
	}
	for _, s := range js {
		if o.Standalone {
			b.WriteString("<script>" + inlineScript(o.Inline(s)) + "</script>\n")
		} else {
			b.WriteString(`<script src="` + s + "\"></script>\n")
		}
	}
	b.WriteString("</head>\n<body")
	if o.Session != "" {
		b.WriteString(` hx-ext="morph, sse" hx-target="#root" hx-swap="morph:innerHTML" hx-sync="#root:queue all"`)
		b.WriteString(` hx-headers='{"X-Oui-Session":"` + html.EscapeString(o.Session) + `","X-Oui-Token":"` + html.EscapeString(o.Token) + `"}'`)
	}
	if o.Standalone {
		b.WriteString(` data-oui-standalone=""`)
	}
	if o.Session != "" {
		// Scripts for islands this render has none of. oui.js adds them when a later render
		// brings a chart or a widget (ADR 0010). The server writes the list; a
		// document can't.
		late := map[string][]string{}
		if !o.NeedCharts {
			late["chart"] = []string{chartsScript}
		}
		if len(o.LateWidgets) > 0 {
			late["widget"] = o.LateWidgets
		}
		if len(late) > 0 {
			j, _ := json.Marshal(late)
			b.WriteString(` data-oui-late="` + html.EscapeString(string(j)) + `"`)
		}
	}
	b.WriteString(` data-oui-version="` + strconv.FormatUint(o.Version, 10) + `"`)
	if o.Gen != 0 {
		b.WriteString(` data-oui-gen="` + strconv.FormatUint(o.Gen, 10) + `"`)
	}
	b.WriteString(">\n")
	b.WriteString(`<div id="root"`)
	if o.Session != "" {
		b.WriteString(` sse-connect="/sse?s=` + html.EscapeString(url.QueryEscape(o.Session)) + `&amp;t=` +
			html.EscapeString(url.QueryEscape(o.Token)) + `" sse-swap="render"`)
	}
	b.WriteString(">" + body + "</div>\n")
	if o.Standalone {
		b.WriteString(o.Panes)
	}
	b.WriteString("</body>\n</html>\n")
	return b.String()
}

// widgetThemeDefaults is upstream's default theme for the modes a page in mode can show, for
// the widgets' api.theme() (oui-widgets.js merges the custom overrides of #oui-theme onto
// it, as ThemeProvider merges lightTheme/darkTheme onto the defaults). A pinned mode carries
// only its own theme.
func widgetThemeDefaults(mode string) string {
	d := map[string]any{}
	if mode != theme.Dark {
		d[theme.Light] = theme.Default(theme.Light)
	}
	if mode != theme.Light {
		d[theme.Dark] = theme.Default(theme.Dark)
	}
	// json.Marshal escapes "<", so the element can't end early.
	j, _ := json.Marshal(d)
	return `<script type="application/json" id="oui-theme-defaults">` + string(j) + "</script>\n"
}

var scriptEnd = regexp.MustCompile(`(?i)</script|<!--`)

// inlineScript makes JS safe to put inside a <script> element: the HTML parser ends the
// element at "</script" in any letter case, and "<!--" followed by "<script" changes where it
// looks for the end. Both only occur inside JS strings, regular expressions and comments,
// where "<\/" and "\x21" mean the same characters.
func inlineScript(js string) string {
	return scriptEnd.ReplaceAllStringFunc(js, func(m string) string {
		if m == "<!--" {
			return `<\x21--`
		}
		return `<\/` + m[2:]
	})
}
