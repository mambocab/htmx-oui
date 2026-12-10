package lang

import (
	"net/url"
	"regexp"
	"strings"
)

// Port of message.ts: the message protocol (prompt.md section 7).

const markerPrefix = "]]>openui:"

var (
	markerLine = regexp.MustCompile(`^\]\]>openui:([a-z]+)(?:\?(.*))?$`)
	// A content marker in the middle of a line (Go has no lookahead: the
	// match is checked by hand in splitRetry).
	contentMarker = "]]>openui:content"
	// While streaming, hold back a mid-line `]]>openui:con` that may become a content line.
	retryCut = regexp.MustCompile(`[^\n](\]\]>[a-z:]*)$`)
)

// Message is a stored message split into its parts (section 7.3).
type Message struct {
	// Content is the body of the last content section, or the whole text when there is none.
	Content string
	// Context is the body of the context section: parsed JSON, else the raw
	// text; nil when absent.
	Context Value
	// Attributes are the attributes of the winning content marker.
	Attributes map[string]string
	// End reports an end line after the winning content section.
	End bool
}

// splitRetry starts a mid-line content marker on its own line (section 7.1):
// /([^\n])(?=\]\]>openui:content(?:\?|\r?\n|$))/g → "$1\n".
func splitRetry(s string) string {
	var b strings.Builder
	i := 0
	for {
		j := strings.Index(s[i:], contentMarker)
		if j < 0 {
			b.WriteString(s[i:])
			return b.String()
		}
		at := i + j
		rest := s[at+len(contentMarker):]
		follows := rest == "" || rest[0] == '?' || rest[0] == '\n' || strings.HasPrefix(rest, "\r\n") || rest == "\r"
		b.WriteString(s[i:at])
		if follows && at > 0 && s[at-1] != '\n' {
			b.WriteByte('\n')
		}
		b.WriteString(contentMarker)
		i = at + len(contentMarker)
	}
}

// decodeAttr is decodeURIComponent with + as a space; a malformed escape keeps the text.
func decodeAttr(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	if d, err := url.PathUnescape(s); err == nil {
		return d
	}
	return s
}

func readAttributes(query string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(query, "&") {
		eq := strings.IndexByte(pair, '=')
		var key, val string
		if eq < 0 {
			key = decodeAttr(pair)
		} else {
			key, val = decodeAttr(pair[:eq]), decodeAttr(pair[eq+1:])
		}
		if key != "" {
			out[key] = val
		}
	}
	return out
}

type msgSection struct {
	kind  string
	attrs map[string]string
	lines []string
}

// ParseMessage splits a stored message into content, context, attributes
// and the end flag. With streaming set, a last line that may still become a
// marker is held back.
func ParseMessage(raw string, streaming bool) Message {
	if !strings.Contains(raw, "]]>") {
		nl := strings.LastIndexByte(raw, '\n')
		last := raw[nl+1:]
		content := raw
		if streaming && last != "" && strings.HasPrefix(markerPrefix, last) {
			content = strings.TrimSuffix(raw[:max(nl, 0)], "\r")
		}
		return Message{Content: content, Attributes: map[string]string{}}
	}
	text := splitRetry(raw)
	if streaming {
		if m := retryCut.FindStringSubmatchIndex(text); m != nil && strings.HasPrefix(markerPrefix+"content", text[m[2]:m[3]]) {
			text = text[:m[0]+1]
		}
	}
	lines := strings.Split(text, "\n")
	last := lines[len(lines)-1]
	held := streaming && last != "" && (strings.HasPrefix(last, markerPrefix) || strings.HasPrefix(markerPrefix, last))
	if held {
		lines = lines[:len(lines)-1]
	}
	sections := []*msgSection{{attrs: map[string]string{}}}
	// The newline (and its \r) before a marker is not part of the body.
	closeBody := func() {
		body := sections[len(sections)-1].lines
		if len(body) > 0 {
			body[len(body)-1] = strings.TrimSuffix(body[len(body)-1], "\r")
		}
	}
	endAt := -1
	for i, line := range lines {
		m := markerLine.FindStringSubmatch(strings.TrimSuffix(line, "\r"))
		if m == nil {
			sections[len(sections)-1].lines = append(sections[len(sections)-1].lines, line)
			continue
		}
		closeBody()
		if m[1] == "end" {
			endAt = len(sections) - 1
			if i == len(lines)-2 && lines[i+1] == "" {
				break
			}
			continue
		}
		sections = append(sections, &msgSection{kind: m[1], attrs: readAttributes(m[2])})
	}
	if held {
		closeBody()
	}
	// Last content wins; text before the first marker is content only when there is none.
	win, ctx := 0, -1
	for i, s := range sections {
		if s.kind == "content" {
			win = i
		}
		if s.kind == "context" {
			ctx = i
		}
	}
	msg := Message{
		Content:    strings.Join(sections[win].lines, "\n"),
		Attributes: sections[win].attrs,
		End:        endAt >= win,
	}
	if ctx > win {
		body := strings.Join(sections[ctx].lines, "\n")
		if v, err := ParseJSON([]byte(body)); err == nil {
			msg.Context = v
		} else {
			msg.Context = body
		}
	}
	return msg
}
