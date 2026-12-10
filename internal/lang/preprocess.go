package lang

import (
	"strings"
	"unicode/utf8"
)

// Port of the text preparation in parser/parser.ts (language.md section 1.2):
// fence extraction, comment stripping, trimming.

// isStatementStart reports whether s starts an OpenUI Lang statement, as
// upstream's /^\s*\$?[A-Za-z_]\w*\s*=(?!=)/ does.
func isStatementStart(s string) bool {
	i := skipJSSpace(s, 0)
	if i < len(s) && s[i] == '$' {
		i++
	}
	if i >= len(s) || !isIdentStart(s[i]) {
		return false
	}
	for i < len(s) && isIdentChar(s[i]) {
		i++
	}
	i = skipJSSpace(s, i)
	if i >= len(s) || s[i] != '=' {
		return false
	}
	return i+1 >= len(s) || s[i+1] != '='
}

func skipJSSpace(s string, i int) int {
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !isJSSpace(r) {
			break
		}
		i += size
	}
	return i
}

// isLineTerminator reports the characters a JavaScript regex `.` does not match.
func isLineTerminator(r rune) bool {
	return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029
}

// matchFenceLine is /^[ \t]*```[ \t]*([\w.+-]*)[ \t]*(.*?)[ \t]*\r?$/.
func matchFenceLine(line string) (tag, rest string, ok bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if !strings.HasPrefix(line[i:], "```") {
		return "", "", false
	}
	i += 3
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	start := i
	for i < len(line) && (isIdentChar(line[i]) || line[i] == '.' || line[i] == '+' || line[i] == '-') {
		i++
	}
	tag = line[start:i]
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	rest = line[i:]
	rest = strings.TrimSuffix(rest, "\r")
	for _, r := range rest {
		if isLineTerminator(r) {
			return "", "", false
		}
	}
	rest = strings.TrimRight(rest, " \t")
	return tag, rest, true
}

// openerCode is the code on a fence opener's line (```openui root = ... or ```root = ...).
func openerCode(tag, rest string) (string, bool) {
	if isStatementStart(rest) {
		return rest, true
	}
	if tag != "" && strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, "==") {
		return tag + " " + rest, true
	}
	return "", false
}

type fenceScan struct {
	open  bool
	depth int
}

// scanCode tracks an open "..." string and the bracket depth after a line of code.
func (st *fenceScan) scanCode(line string) {
	for i := 0; i < len(line); i++ {
		c := line[i]
		if st.open {
			if c == '\\' {
				i++
			} else if c == '"' {
				st.open = false
			}
		} else if c == '"' {
			st.open = true
		} else if c == '(' || c == '[' || c == '{' {
			st.depth++
		} else if (c == ')' || c == ']' || c == '}') && st.depth > 0 {
			st.depth--
		}
	}
}

// startsProgram reports whether a block's first code line, after blank and
// comment lines, starts a statement.
func startsProgram(block string) bool {
	// Strip /^(\s*(\/\/|#)[^\n]*\n)+/: repeated groups, keeping the last that matched.
	pos := 0
	for {
		i := skipJSSpace(block, pos)
		if !(strings.HasPrefix(block[i:], "//") || strings.HasPrefix(block[i:], "#")) {
			break
		}
		nl := strings.IndexByte(block[i:], '\n')
		if nl < 0 {
			break
		}
		pos = i + nl + 1
	}
	return isStatementStart(block[pos:])
}

// StripFences extracts the program from markdown code fences, or returns the
// input when no fence holds one (section 1.2, step 1).
func StripFences(input string) string {
	if !strings.Contains(input, "```") {
		return input
	}
	var blocks, outside []string
	var body []string
	inBody := false
	script := false
	scan := &fenceScan{}
	for _, line := range strings.Split(input, "\n") {
		var tag, rest string
		isFence := false
		if !scan.open {
			tag, rest, isFence = matchFenceLine(line)
		}
		if !isFence {
			if script {
				continue
			}
			if inBody {
				body = append(body, line)
			} else {
				outside = append(outside, line)
			}
			// Code lines are scanned for strings: every line inside a fence, and
			// outside one a statement and its continuation lines.
			if scan.open || scan.depth > 0 || inBody || isStatementStart(line) {
				scan.scanCode(line)
			}
			continue
		}
		scan.depth = 0 // a fence line ends any statement
		if inBody {
			// Any fence line closes an open fence; what follows it is ignored.
			if !script {
				blocks = append(blocks, strings.Join(body, "\n"))
			}
			body = nil
			inBody = false
			script = false
			continue
		}
		if strings.Contains(rest, "```") {
			continue // a ``` pair on one line is inline code in prose
		}
		code, ok := openerCode(tag, rest)
		script = strings.ToLower(tag) == "openui-js"
		inBody = true
		body = nil
		if ok {
			body = []string{code}
		}
	}
	if inBody && !script {
		blocks = append(blocks, strings.Join(body, "\n")) // unterminated (streaming)
	}
	for _, b := range blocks {
		if startsProgram(b) {
			return strings.Join(blocks, "\n")
		}
	}
	// No fence starts a program: use an unfenced program (a stray closing ```, or ```js helpers).
	unfenced := false
	for _, l := range outside {
		if isStatementStart(l) {
			unfenced = true
			break
		}
	}
	allBlank := true
	for _, b := range blocks {
		if jsTrim(b) != "" {
			allBlank = false
			break
		}
	}
	if unfenced || allBlank {
		return strings.Join(outside, "\n")
	}
	return strings.Join(blocks, "\n")
}

// stripComments removes // and # line comments outside of strings (both
// quote kinds); a string may span lines (section 1.2, step 2).
func stripComments(input string) string {
	var inStr byte
	lines := strings.Split(input, "\n")
	for li, line := range lines {
	scan:
		for i := 0; i < len(line); i++ {
			c := line[i]
			if inStr != 0 {
				if c == '\\' && i+1 < len(line) {
					i++
					continue
				}
				if c == inStr {
					inStr = 0
				}
				continue
			}
			switch {
			case c == '"' || c == '\'':
				inStr = c
			case c == '/' && i+1 < len(line) && line[i+1] == '/', c == '#':
				lines[li] = jsTrimEnd(line[:i])
				break scan
			}
		}
	}
	return strings.Join(lines, "\n")
}

// preprocess is fence extraction, comment stripping and trimming.
func preprocess(input string) string {
	return jsTrim(stripComments(StripFences(jsTrim(input))))
}
