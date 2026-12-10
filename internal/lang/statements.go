package lang

// Port of parser/statements.ts (language.md sections 1.4 and 4).

type rawStmt struct {
	id          string
	idTokenType tokKind
	tokens      []token
	// start is the byte offset of the identifier, end the offset of the
	// newline (or end of input) that closes the statement.
	start, end int
}

// autoClose closes an unterminated string (adding a `\` first if the text
// ends mid-escape) and then unclosed brackets in reverse order. A closing
// bracket that does not match is skipped and leaves the stack alone
// (section 4, rule 2).
func autoClose(input string) (string, bool) {
	var stack []byte
	var inStr byte
	esc := false
	for i := 0; i < len(input); i++ {
		c := input[i]
		if esc {
			esc = false
			continue
		}
		if c == '\\' && inStr != 0 {
			esc = true
			continue
		}
		if inStr != 0 {
			if c == inStr {
				inStr = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			inStr = c
		case '(', '[', '{':
			stack = append(stack, c)
		case ')':
			if len(stack) > 0 && stack[len(stack)-1] == '(' {
				stack = stack[:len(stack)-1]
			}
		case ']':
			if len(stack) > 0 && stack[len(stack)-1] == '[' {
				stack = stack[:len(stack)-1]
			}
		case '}':
			if len(stack) > 0 && stack[len(stack)-1] == '{' {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if inStr == 0 && len(stack) == 0 {
		return input, false
	}
	out := []byte(input)
	if inStr != 0 {
		if esc {
			out = append(out, '\\')
		}
		out = append(out, inStr)
	}
	for j := len(stack) - 1; j >= 0; j-- {
		switch stack[j] {
		case '(':
			out = append(out, ')')
		case '[':
			out = append(out, ']')
		default:
			out = append(out, '}')
		}
	}
	return string(out), true
}

// splitStatements splits the token stream into `name = expression`
// statements. A newline ends a statement only at bracket depth zero and
// outside an open ternary; a newline followed by a line starting with `?`
// continues it (section 1.4). Lines without the statement shape are skipped.
//
// Note (follows the reference code): the ternary is tracked as a counter of
// `?` minus `:` at depth 0, so `a ? b :` followed by a newline does end the
// statement even though section 1.4 says an empty branch continues it.
func splitStatements(toks []token) []rawStmt {
	var stmts []rawStmt
	pos := 0
	n := len(toks)
	skipLine := func() {
		for pos < n && toks[pos].t != tNewline && toks[pos].t != tEOF {
			pos++
		}
	}
	for pos < n {
		for pos < n && toks[pos].t == tNewline {
			pos++
		}
		if pos >= n || toks[pos].t == tEOF {
			break
		}
		tok := toks[pos]
		if tok.t != tIdent && tok.t != tType && tok.t != tStateVar {
			skipLine()
			continue
		}
		pos++
		if pos >= n || toks[pos].t != tEquals {
			skipLine()
			continue
		}
		pos++
		var expr []token
		depth, ternary := 0, 0
		for pos < n && toks[pos].t != tEOF {
			tt := toks[pos].t
			if tt == tNewline && depth <= 0 && ternary <= 0 {
				peek := pos + 1
				for peek < n && toks[peek].t == tNewline {
					peek++
				}
				next := tEOF
				if peek < n {
					next = toks[peek].t
				}
				if next == tQuestion || (next == tColon && ternary > 0) {
					pos++
					continue
				}
				break
			}
			if tt == tNewline {
				pos++
				continue
			}
			switch {
			case tt == tLParen || tt == tLBrack || tt == tLBrace:
				depth++
			case (tt == tRParen || tt == tRBrack || tt == tRBrace) && depth > 0:
				depth--
			case tt == tQuestion && depth == 0:
				ternary++
			case tt == tColon && depth == 0 && ternary > 0:
				ternary--
			}
			expr = append(expr, toks[pos])
			pos++
		}
		if len(expr) > 0 {
			end := -1
			if pos < n {
				end = toks[pos].start
			}
			stmts = append(stmts, rawStmt{id: tok.s, idTokenType: tok.t, tokens: expr, start: tok.start, end: end})
		}
	}
	return stmts
}
