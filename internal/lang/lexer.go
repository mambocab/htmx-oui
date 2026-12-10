package lang

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Port of parser/tokens.ts and parser/lexer.ts (language.md section 1.3).

type tokKind uint8

const (
	tNewline tokKind = iota
	tLParen
	tRParen
	tLBrack
	tRBrack
	tLBrace
	tRBrace
	tComma
	tColon
	tEquals
	tTrue
	tFalse
	tNull
	tEOF
	tStr
	tNum
	tIdent // lowercase identifier: a reference
	tType  // uppercase identifier: a component name or reference
	tStateVar
	tDot
	tPlus
	tMinus
	tStar
	tSlash
	tPercent
	tEqEq
	tNotEq
	tGreater
	tLess
	tGreaterEq
	tLessEq
	tAnd
	tOr
	tNot
	tQuestion
	tBuiltinCall // @identifier
)

type token struct {
	t tokKind
	s string  // Str, Ident, Type, StateVar (with $), BuiltinCall (without @)
	n float64 // Num
	// start is the byte offset of identifiers, state names, newlines and EOF.
	start int
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentChar(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// tokenize never fails: unknown characters are skipped (section 1.3).
func tokenize(src string) []token {
	toks := make([]token, 0, len(src)/3)
	n := len(src)
	i := 0
	push := func(t tokKind) { toks = append(toks, token{t: t}) }
	for i < n {
		for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		c := src[i]
		two := func(next byte, a, b tokKind) {
			if i+1 < n && src[i+1] == next {
				push(b)
				i += 2
			} else {
				push(a)
				i++
			}
		}
		switch c {
		case '\n':
			toks = append(toks, token{t: tNewline, start: i})
			i++
			continue
		case '(':
			push(tLParen)
			i++
			continue
		case ')':
			push(tRParen)
			i++
			continue
		case '[':
			push(tLBrack)
			i++
			continue
		case ']':
			push(tRBrack)
			i++
			continue
		case '{':
			push(tLBrace)
			i++
			continue
		case '}':
			push(tRBrace)
			i++
			continue
		case ',':
			push(tComma)
			i++
			continue
		case ':':
			push(tColon)
			i++
			continue
		case '=':
			two('=', tEquals, tEqEq)
			continue
		case '!':
			two('=', tNot, tNotEq)
			continue
		case '>':
			two('=', tGreater, tGreaterEq)
			continue
		case '<':
			two('=', tLess, tLessEq)
			continue
		case '&':
			// A single & means && (section 1.3).
			two('&', tAnd, tAnd)
			continue
		case '|':
			two('|', tOr, tOr)
			continue
		case '.':
			push(tDot)
			i++
			continue
		case '?':
			push(tQuestion)
			i++
			continue
		case '+':
			push(tPlus)
			i++
			continue
		case '*':
			push(tStar)
			i++
			continue
		}
		// Line comment: // or # to the end of the line.
		if c == '#' || (c == '/' && i+1 < n && src[i+1] == '/') {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		switch c {
		case '/':
			push(tSlash)
			i++
			continue
		case '%':
			push(tPercent)
			i++
			continue
		case '"':
			start := i
			i++
			closed := false
			for i < n {
				if src[i] == '\\' {
					i += 2
				} else if src[i] == '"' {
					i++
					closed = true
					break
				} else {
					i++
				}
			}
			if i > n {
				i = n
			}
			raw := src[start:i]
			candidate := raw
			if !closed {
				candidate = raw + `"`
			}
			v, ok := parseJSONStringLiteral(candidate)
			if !ok {
				// Like upstream's fallback when JSON.parse throws (for example a raw
				// newline in the string): the raw text without its quotes.
				v = strings.TrimPrefix(raw, `"`)
				v = strings.TrimSuffix(v, `"`)
			}
			toks = append(toks, token{t: tStr, s: v})
			continue
		case '\'':
			i++
			var b strings.Builder
			for i < n {
				if src[i] == '\\' {
					i++
					if i < n {
						switch src[i] {
						case '\'':
							b.WriteByte('\'')
						case '\\':
							b.WriteByte('\\')
						case 'n':
							b.WriteByte('\n')
						case 't':
							b.WriteByte('\t')
						default:
							// Any other escaped character is kept as is.
							_, size := utf8.DecodeRuneInString(src[i:])
							b.WriteString(src[i : i+size])
							i += size - 1
						}
						i++
					}
				} else if src[i] == '\'' {
					i++
					break
				} else {
					b.WriteByte(src[i])
					i++
				}
			}
			toks = append(toks, token{t: tStr, s: b.String()})
			continue
		}
		if c == '-' {
			afterValue := false
			if len(toks) > 0 {
				switch toks[len(toks)-1].t {
				case tNum, tStr, tIdent, tType, tRParen, tRBrack, tTrue, tFalse, tNull, tStateVar, tBuiltinCall:
					afterValue = true
				}
			}
			if afterValue || !(i+1 < n && isDigit(src[i+1])) {
				push(tMinus)
				i++
				continue
			}
		}
		if isDigit(c) || (c == '-' && i+1 < n && isDigit(src[i+1])) {
			start := i
			if src[i] == '-' {
				i++
			}
			for i < n && isDigit(src[i]) {
				i++
			}
			if i+1 < n && src[i] == '.' && isDigit(src[i+1]) {
				i++
				for i < n && isDigit(src[i]) {
					i++
				}
			}
			if i < n && (src[i] == 'e' || src[i] == 'E') {
				// Always an exponent marker, even with no digits after it (section 1.3).
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				for i < n && isDigit(src[i]) {
					i++
				}
			}
			toks = append(toks, token{t: tNum, n: StringToNumber(src[start:i])})
			continue
		}
		if c == '$' && i+1 < n && isIdentStart(src[i+1]) {
			start := i
			i++
			for i < n && isIdentChar(src[i]) {
				i++
			}
			toks = append(toks, token{t: tStateVar, s: src[start:i], start: start})
			continue
		}
		if isIdentStart(c) {
			start := i
			for i < n && isIdentChar(src[i]) {
				i++
			}
			word := src[start:i]
			switch word {
			case "true":
				push(tTrue)
			case "false":
				push(tFalse)
			case "null":
				push(tNull)
			default:
				kind := tIdent
				if c >= 'A' && c <= 'Z' {
					kind = tType
				}
				toks = append(toks, token{t: kind, s: word, start: start})
			}
			continue
		}
		if c == '@' && i+1 < n && isIdentStart(src[i+1]) {
			i++
			start := i
			for i < n && isIdentChar(src[i]) {
				i++
			}
			toks = append(toks, token{t: tBuiltinCall, s: src[start:i]})
			continue
		}
		i++ // skip any other byte (section 1.3: lexing never fails)
	}
	toks = append(toks, token{t: tEOF, start: n})
	return toks
}

// parseJSONStringLiteral is JSON.parse for a string literal (quotes
// included). It fails like JSON.parse does: on raw control characters, bad
// escapes, a missing closing quote or trailing text.
func parseJSONStringLiteral(s string) (string, bool) {
	if len(s) < 2 || s[0] != '"' {
		return "", false
	}
	var b strings.Builder
	i := 1
	for i < len(s) {
		c := s[i]
		switch {
		case c == '"':
			if i != len(s)-1 {
				return "", false
			}
			return b.String(), true
		case c < 0x20:
			return "", false
		case c == '\\':
			if i+1 >= len(s) {
				return "", false
			}
			e := s[i+1]
			i += 2
			switch e {
			case '"', '\\', '/':
				b.WriteByte(e)
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				if i+4 > len(s) {
					return "", false
				}
				u, err := strconv.ParseUint(s[i:i+4], 16, 16)
				if err != nil {
					return "", false
				}
				i += 4
				r := rune(u)
				if utf16.IsSurrogate(r) {
					// Pair with a following low surrogate escape when there is one.
					if r < 0xDC00 && i+6 <= len(s) && s[i] == '\\' && s[i+1] == 'u' {
						if u2, err := strconv.ParseUint(s[i+2:i+6], 16, 16); err == nil {
							if dec := utf16.DecodeRune(r, rune(u2)); dec != utf8.RuneError {
								b.WriteRune(dec)
								i += 6
								continue
							}
						}
					}
					// A lone surrogate cannot be held in a Go string.
					b.WriteRune(utf8.RuneError)
					continue
				}
				b.WriteRune(r)
			default:
				return "", false
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return "", false
}
