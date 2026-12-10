package dom

import (
	"strings"
	"unicode"
)

// React sets each style value on its own (style[name] = value, or style.setProperty for custom
// properties), and the browser drops a value its property can't take. The server writes all of
// an element's declarations into one style attribute instead, where a value holding a top-level
// ";" or "!", an unmatched bracket or an unfinished string, comment or url() would end its
// declaration early, run into the next one or add new ones.
//
// cssValue returns the value as the attribute must carry it so that the browser reads exactly
// one declaration with the same tokens it would read from setProperty, or ok=false when no
// property accepts it (then setProperty ignores it, and so must we). What is left (whether the
// property accepts the value) the browser decides the same way in both places.
//
// The rules are those of CSS Syntax 3: <declaration-value> excludes bad strings and bad urls,
// unmatched ")", "]" and "}", and top-level ";" and "!"; at the end of input, open strings,
// comments, urls and blocks are closed. Those closers come back as open for a custom property,
// whose value the browser keeps as written (Decl.Open), and are added to any other value.
func cssValue(prop, v string) (value, open string, ok bool) {
	if plainCSS(v) {
		return v, "", true
	}
	custom := strings.HasPrefix(prop, "--")
	if !custom {
		v = strings.TrimFunc(v, jsSpace) // React: ('' + value).trim()
	}
	if strings.TrimFunc(v, cssSpace) == "" {
		return "", "", false
	}
	var closers []byte
	var b, tail strings.Builder
	b.Grow(len(v) + 2)
	i := 0
	for i < len(v) {
		c := v[i]
		switch {
		case c == '/' && i+1 < len(v) && v[i+1] == '*':
			end := strings.Index(v[i+2:], "*/")
			if end < 0 {
				i = len(v) // an open comment runs to the end and is ignored
				continue
			}
			b.WriteString(v[i : i+2+end+2])
			i += 2 + end + 2
		case c == '"' || c == '\'':
			j, ok := cssString(v, i, &b, &tail)
			if !ok {
				return "", "", false
			}
			i = j
		case c == '\\':
			if i+1 == len(v) {
				b.WriteString(`\` + replacement) // an escape at the end of input is U+FFFD
				i++
				continue
			}
			if isNewline(v[i+1]) {
				b.WriteByte(c) // not an escape: a "\" delimiter
				i++
				continue
			}
			b.WriteString(v[i : i+2])
			i += 2
		case (c == 'u' || c == 'U') && isURLStart(v, i):
			j := i + 4
			for j < len(v) && cssSpaceByte(v[j]) {
				j++
			}
			if j < len(v) && (v[j] == '"' || v[j] == '\'') {
				// A quoted argument makes url( an ordinary function.
				closers = append(closers, ')')
				b.WriteString(v[i:j])
				i = j
				continue
			}
			j, ok := cssURL(v, i, &b, &tail)
			if !ok {
				return "", "", false
			}
			i = j
		case c == '(' || c == '[' || c == '{':
			closers = append(closers, map[byte]byte{'(': ')', '[': ']', '{': '}'}[c])
			b.WriteByte(c)
			i++
		case c == ')' || c == ']' || c == '}':
			if len(closers) == 0 || closers[len(closers)-1] != c {
				return "", "", false
			}
			closers = closers[:len(closers)-1]
			b.WriteByte(c)
			i++
		case (c == ';' || c == '!') && len(closers) == 0:
			return "", "", false
		default:
			b.WriteByte(c)
			i++
		}
	}
	for k := len(closers) - 1; k >= 0; k-- {
		tail.WriteByte(closers[k])
	}
	if custom {
		return b.String(), tail.String(), true
	}
	return b.String() + tail.String(), "", true // the browser serializes the closed value
}

// cssString copies the string token starting at v[i] (a quote) and returns the index after it.
// A newline inside makes it a bad string. What the end of input closes goes to tail.
func cssString(v string, i int, b, tail *strings.Builder) (int, bool) {
	q := v[i]
	b.WriteByte(q)
	i++
	for i < len(v) {
		c := v[i]
		switch {
		case c == q:
			b.WriteByte(c)
			return i + 1, true
		case isNewline(c):
			return 0, false
		case c == '\\':
			if i+1 == len(v) {
				i++ // "\" at the end of input inside a string does nothing
				continue
			}
			b.WriteString(v[i : i+2]) // an escape, or an escaped newline (a continuation)
			i += 2
			if v[i-1] == '\r' && i < len(v) && v[i] == '\n' {
				b.WriteByte('\n')
				i++
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	tail.WriteByte(q) // closed at the end of input
	return i, true
}

// isURLStart reports whether v[i:] starts the ident "url" followed by "(", not as the tail of a
// longer name.
func isURLStart(v string, i int) bool {
	if i+4 > len(v) || !strings.EqualFold(v[i:i+4], "url(") {
		return false
	}
	if i > 0 {
		p := v[i-1]
		if p == '-' || p == '_' || p == '\\' || p >= 0x80 || ('a' <= p|0x20 && p|0x20 <= 'z') || ('0' <= p && p <= '9') {
			return false
		}
	}
	return true
}

// cssURL copies the url token url(...) with an unquoted argument starting at v[i]. It is a bad
// url if it holds a quote, "(", a control character, an invalid escape or space before more text.
func cssURL(v string, i int, b, tail *strings.Builder) (int, bool) {
	j := i + 4
	for j < len(v) && cssSpaceByte(v[j]) {
		j++
	}
	b.WriteString(v[i:j])
	for j < len(v) {
		c := v[j]
		switch {
		case c == ')':
			b.WriteByte(c)
			return j + 1, true
		case cssSpaceByte(c):
			k := j
			for k < len(v) && cssSpaceByte(v[k]) {
				k++
			}
			if k == len(v) {
				b.WriteString(v[j:k])
				tail.WriteByte(')')
				return k, true
			}
			if v[k] != ')' {
				return 0, false
			}
			b.WriteString(v[j : k+1])
			return k + 1, true
		case c == '"' || c == '\'' || c == '(' || (c >= 0x01 && c <= 0x08) || c == 0x0b || (c >= 0x0e && c <= 0x1f) || c == 0x7f:
			return 0, false
		case c == '\\':
			if j+1 < len(v) && isNewline(v[j+1]) {
				return 0, false
			}
			if j+1 == len(v) {
				b.WriteString(`\` + replacement)
				tail.WriteByte(')')
				return j + 1, true
			}
			b.WriteString(v[j : j+2])
			j += 2
		default:
			b.WriteByte(c)
			j++
		}
	}
	tail.WriteByte(')') // closed at the end of input
	return j, true
}

// replacement is U+FFFD, what an escape at the end of input stands for.
const replacement = string(rune(0xfffd))

func isNewline(c byte) bool { return c == '\n' || c == '\r' || c == '\f' }

func cssSpaceByte(c byte) bool { return c == ' ' || c == '\t' || isNewline(c) }

func cssSpace(r rune) bool { return r < 0x80 && cssSpaceByte(byte(r)) }

// jsSpace is what String.prototype.trim removes: WhiteSpace and LineTerminator.
func jsSpace(r rune) bool {
	switch r {
	case '\t', '\v', '\f', ' ', '\n', '\r', 0xa0, 0xfeff, 0x2028, 0x2029:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

// plainCSS reports whether v needs no checking: no characters that delimit tokens or blocks, and
// nothing to trim.
func plainCSS(v string) bool {
	if v == "" || v[0] <= ' ' || v[0] >= 0x80 || v[len(v)-1] <= ' ' || v[len(v)-1] >= 0x80 {
		return false
	}
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '"', '\'', '\\', '/', '(', ')', '[', ']', '{', '}', ';', '!', '\n', '\r', '\f':
			return false
		}
	}
	return true
}
