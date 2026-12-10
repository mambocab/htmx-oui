package lang

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Port of utils/validation.ts and runtime/field-validator.ts: the form
// validation rules of language.md section 5.4.

// Rule is one parsed validation rule ({type, arg}).
type Rule struct {
	Type string
	// Arg is the rule's argument (a number for min/max/minLength/maxLength
	// strings that parse as numbers), nil when there is none.
	Arg Value
}

// ValidatorFunc checks a value against a rule argument and returns an error
// message, or "" when the value passes.
type ValidatorFunc func(value Value, arg Value) string

// ParseStructuredRules parses a rules object such as {required: true,
// minLength: 5}. Keys whose value is false or null are skipped; true gives
// a rule without an argument.
func ParseStructuredRules(rules Value) []Rule {
	o, ok := rules.(*Object)
	if !ok {
		return nil
	}
	var out []Rule
	for _, k := range o.Keys() {
		v := o.Value(k)
		switch v {
		case false, nil:
			continue
		case true:
			out = append(out, Rule{Type: k})
		default:
			out = append(out, Rule{Type: k, Arg: v})
		}
	}
	return out
}

// isEmptyValue: null, "", [], {} and a field wrapper {value} around an empty value.
func isEmptyValue(v Value) bool {
	switch x := v.(type) {
	case nil, undefinedType:
		return true
	case string:
		return x == ""
	case []Value:
		return len(x) == 0
	case *Object:
		if inner, ok := x.Get("value"); ok {
			return isEmptyValue(inner)
		}
		return x.Len() == 0
	}
	return false
}

// emailOK is /^[^\s@]+@[^\s@]+\.[^\s@]+$/ (\s as in JavaScript).
func emailOK(s string) bool {
	for _, r := range s {
		if isJSSpace(r) {
			return false
		}
	}
	at := strings.IndexByte(s, '@')
	if at <= 0 {
		return false
	}
	domain := s[at+1:]
	if strings.IndexByte(domain, '@') >= 0 {
		return false
	}
	// A dot with at least one character on each side.
	for i := 1; i < len(domain)-1; i++ {
		if domain[i] == '.' {
			return true
		}
	}
	return false
}

// urlOK approximates `new URL(s)` succeeding (WHATWG URL parsing without a
// base): the string needs a scheme; the special schemes (http, https, ws,
// wss, ftp, file) need a host, except file; ports must be numbers up to 65535.
// Interpretation: not a full WHATWG parser (IDNA and IPv4 normalization are
// not checked).
func urlOK(s string) bool {
	s = strings.TrimFunc(s, func(r rune) bool { return r <= 0x20 })
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)
	colon := strings.IndexByte(s, ':')
	if colon <= 0 {
		return false
	}
	scheme := s[:colon]
	for i, c := range scheme {
		alpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if i == 0 && !alpha {
			return false
		}
		if !alpha && !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	scheme = strings.ToLower(scheme)
	rest := strings.ReplaceAll(s[colon+1:], `\`, "/")
	switch scheme {
	case "http", "https", "ws", "wss", "ftp":
		rest = strings.TrimLeft(rest, "/")
		end := strings.IndexAny(rest, "/?#")
		if end < 0 {
			end = len(rest)
		}
		authority := rest[:end]
		if at := strings.LastIndexByte(authority, '@'); at >= 0 {
			authority = authority[at+1:]
		}
		host, port := authority, ""
		if strings.HasPrefix(host, "[") {
			close := strings.IndexByte(host, ']')
			if close < 0 {
				return false
			}
			port = strings.TrimPrefix(host[close+1:], ":")
			if host[close+1:] != "" && !strings.HasPrefix(host[close+1:], ":") {
				return false
			}
			host = host[:close+1]
		} else if i := strings.LastIndexByte(host, ':'); i >= 0 {
			host, port = host[:i], host[i+1:]
		}
		if host == "" || strings.ContainsFunc(host, func(r rune) bool { return r < 0x20 || strings.ContainsRune(" <>^|", r) }) {
			return false
		}
		if port != "" {
			n, err := strconv.Atoi(port)
			if err != nil || n < 0 || n > 65535 {
				return false
			}
		}
	}
	return true
}

var builtInValidators = map[string]ValidatorFunc{
	"required": func(v, _ Value) string {
		if isEmptyValue(v) {
			return "This field is required"
		}
		// A checkbox group object with every option false.
		if o, ok := v.(*Object); ok && o.Len() > 0 {
			all, any := true, false
			for _, k := range o.Keys() {
				b, isBool := o.Value(k).(bool)
				if !isBool {
					all = false
					break
				}
				any = any || b
			}
			if all && !any {
				return "At least one option is required"
			}
		}
		return ""
	},
	"email": func(v, _ Value) string {
		if isEmptyValue(v) {
			return ""
		}
		if s, ok := v.(string); ok && emailOK(s) {
			return ""
		}
		return "Please enter a valid email"
	},
	"url": func(v, _ Value) string {
		if isEmptyValue(v) {
			return ""
		}
		if s, ok := v.(string); ok && urlOK(s) {
			return ""
		}
		return "Please enter a valid URL"
	},
	"numeric": func(v, _ Value) string {
		if isEmptyValue(v) {
			return ""
		}
		switch x := v.(type) {
		case float64:
			if !math.IsNaN(x) {
				return ""
			}
		case string:
			if !math.IsNaN(parseFloatJS(x)) && jsTrim(x) != "" {
				return ""
			}
		}
		return "Must be a number"
	},
	"min": func(v, arg Value) string {
		return compareRule(v, arg, func(n, m float64) bool { return n >= m }, "Must be at least ")
	},
	"max": func(v, arg Value) string {
		return compareRule(v, arg, func(n, m float64) bool { return n <= m }, "Must be no more than ")
	},
	"minLength": func(v, arg Value) string {
		return lengthRule(v, arg, func(n, m float64) bool { return n >= m }, "Must be at least ")
	},
	"maxLength": func(v, arg Value) string {
		return lengthRule(v, arg, func(n, m float64) bool { return n <= m }, "Must be no more than ")
	},
	"pattern": func(v, arg Value) string {
		if isEmptyValue(v) {
			return ""
		}
		s, ok := v.(string)
		pat, ok2 := arg.(string)
		if !ok || !ok2 {
			return ""
		}
		re, err := compileJSRegexp(pat)
		if err != nil {
			return "" // an invalid pattern passes, as upstream's try/catch
		}
		if re.MatchString(jsUnits(s)) {
			return ""
		}
		return "Invalid format"
	},
}

func compareRule(v, arg Value, ok func(n, m float64) bool, prefix string) string {
	if isEmptyValue(v) {
		return ""
	}
	n, isNum := v.(float64)
	if !isNum {
		n = parseFloatJS(ToString(v))
	}
	if math.IsNaN(n) {
		return ""
	}
	m := toNumber(arg)
	if ok(n, m) {
		return ""
	}
	return prefix + FormatNumber(m)
}

func lengthRule(v, arg Value, ok func(n, m float64) bool, prefix string) string {
	if isEmptyValue(v) {
		return ""
	}
	s, isStr := v.(string)
	if !isStr {
		return ""
	}
	m := toNumber(arg)
	if ok(float64(utf16Len(s)), m) {
		return ""
	}
	return prefix + FormatNumber(m) + " characters"
}

// Validate runs the rules in order and returns the first error message.
// Unknown rule types are skipped. ok is false when a rule failed.
func Validate(value Value, rules []Rule) (msg string, ok bool) {
	return ValidateWith(value, rules, nil)
}

// ValidateWith is Validate with custom validators, which take precedence
// over the built-in ones.
func ValidateWith(value Value, rules []Rule, custom map[string]ValidatorFunc) (string, bool) {
	for _, r := range rules {
		fn := custom[r.Type]
		if fn == nil {
			fn = builtInValidators[r.Type]
		}
		if fn == nil {
			continue
		}
		if msg := fn(value, r.Arg); msg != "" {
			return msg, false
		}
	}
	return "", true
}

// JavaScript regular expressions, translated to Go's regexp, follow.

var jsRegexpCache sync.Map

const jsSpaceClass = `\t\n\x{0B}\f\r \x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}\x{FEFF}`

// jsNonSpaceClass is the complement of jsSpaceClass, for \S in a class.
const jsNonSpaceClass = `\x00-\x08\x{0E}-\x{1F}\x{21}-\x{9F}\x{A1}-\x{167F}\x{1681}-\x{1FFF}\x{200B}-\x{2027}\x{202A}-\x{202E}\x{2030}-\x{205E}\x{2060}-\x{2FFF}\x{3001}-\x{FEFE}\x{FF00}-\x{10FFFF}`

// A JavaScript pattern without the u flag matches UTF-16 code units, so a
// character outside the Basic Multilingual Plane is two units (a surrogate
// pair). Go matches code points and can't hold a surrogate, so both the
// pattern and the value write each surrogate as a code point in
// U+F0000-U+F07FF instead (see jsUnits). That range is outside the BMP, so a
// value never holds it after the rewrite.
const surrogateBase = 0xF0000

func surrogateRune(unit rune) rune { return surrogateBase + unit - 0xD800 }

// jsUnits rewrites s so that each UTF-16 code unit is one rune, for matching
// with a pattern from compileJSRegexp.
func jsUnits(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r > 0xFFFF }) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r > 0xFFFF {
			hi, lo := utf16.EncodeRune(r)
			b.WriteRune(surrogateRune(hi))
			b.WriteRune(surrogateRune(lo))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// compileJSRegexp compiles a pattern as JavaScript's `new RegExp(pat)` reads
// it (no flags, so with the web-compatibility syntax of ECMAScript Annex B),
// using Go's RE2. Match it against jsUnits(value). Go-only syntax means what
// it means in JavaScript: `\p`, `\z`, `\A` and `\Q` are the letters p, z, A
// and Q, `[[:alpha:]]` is a class holding `[`, `:` and letters followed by a
// literal `]`, and `(?i)` or `(?P<n>...)` is invalid. \s uses JavaScript's
// white space set and `.` excludes JavaScript's line terminators. An invalid
// pattern returns an error, and so do features RE2 lacks (lookaround and
// backreferences, and counts over 1000); the pattern rule then passes, as an
// invalid pattern does upstream.
func compileJSRegexp(pat string) (*regexp.Regexp, error) {
	if re, ok := jsRegexpCache.Load(pat); ok {
		return re.(*regexp.Regexp), nil
	}
	src, err := translateJSRegexp(pat)
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, err
	}
	jsRegexpCache.Store(pat, re)
	return re, nil
}

type regexpError string

func (e regexpError) Error() string { return string(e) }

const (
	errUnsupportedRegexp = regexpError("unsupported regular expression")
	errInvalidRegexp     = regexpError("invalid regular expression")
)

// noAtom marks a class item that isn't a single character (\d, \s, \w and
// their negations).
const noAtom = -1

// translateJSRegexp rewrites a JavaScript pattern as RE2 syntax.
func translateJSRegexp(pat string) (string, error) {
	groups, named := countJSGroups(pat)
	var b strings.Builder
	inClass := false
	pending := rune(noAtom)   // in a class: a character not written yet, in case a range follows
	rangeFrom := rune(noAtom) // in a class: the start of a range whose end comes next
	flush := func() {
		if pending != noAtom {
			fmt.Fprintf(&b, `\x{%X}`, unitRune(pending))
			pending = noAtom
		}
	}
	for i := 0; i < len(pat); {
		c := pat[i]
		if inClass {
			var r rune
			var out string
			var size int
			switch {
			case c == ']':
				flush()
				inClass = false
				b.WriteByte(']')
				i++
				continue
			case c == '-' && pending != noAtom && i+1 < len(pat) && pat[i+1] != ']' &&
				!(pat[i+1] == '\\' && i+2 < len(pat) && strings.IndexByte("dDsSwW", pat[i+2]) >= 0):
				// A range. (Annex B: a dash next to a class escape is a literal dash.)
				rangeFrom, pending = pending, noAtom
				i++
				continue
			case c == '\\':
				var err error
				out, r, size, err = translateJSEscape(pat, i, true, groups, named)
				if err != nil {
					return "", err
				}
			default:
				r, size = utf8.DecodeRuneInString(pat[i:])
				if r > 0xFFFF {
					// Two code units: the first is a character of its own, the second may start a range.
					hi, lo := utf16.EncodeRune(r)
					if err := addClassUnit(&b, &pending, &rangeFrom, hi); err != nil {
						return "", err
					}
					r = lo
				}
			}
			i += size
			if r == noAtom {
				flush()
				if rangeFrom != noAtom { // only after an escaped astral character
					fmt.Fprintf(&b, `\x{%X}\-`, unitRune(rangeFrom))
					rangeFrom = noAtom
				}
				b.WriteString(out)
				continue
			}
			if err := addClassUnit(&b, &pending, &rangeFrom, r); err != nil {
				return "", err
			}
			continue
		}
		switch {
		case c == '\\':
			out, _, size, err := translateJSEscape(pat, i, false, groups, named)
			if err != nil {
				return "", err
			}
			if (out == `\b` || out == `\B`) && i+2 < len(pat) && isJSQuantifier(pat[i+2:]) {
				return "", errInvalidRegexp // an assertion can't be quantified
			}
			b.WriteString(out)
			i += size
			continue
		case c == '[':
			negated := i+1 < len(pat) && pat[i+1] == '^'
			if negated {
				i++
			}
			if i+1 < len(pat) && pat[i+1] == ']' {
				// JavaScript `[]` matches nothing and `[^]` anything.
				if negated {
					b.WriteString(`[\x00-\x{10FFFF}]`)
				} else {
					b.WriteString(`[^\x00-\x{10FFFF}]`)
				}
				i += 2
				continue
			}
			inClass, pending, rangeFrom = true, noAtom, noAtom
			b.WriteByte('[')
			if negated {
				b.WriteByte('^')
			}
		case c == ']':
			b.WriteString(`\]`)
		case c == '.':
			b.WriteString(`[^\n\r\x{2028}\x{2029}]`)
		case c == '(' && i+1 < len(pat) && pat[i+1] == '?':
			rest := pat[i+2:]
			switch {
			case strings.HasPrefix(rest, ":"):
				b.WriteString("(?:")
				i += 3
				continue
			case strings.HasPrefix(rest, "="), strings.HasPrefix(rest, "!"),
				strings.HasPrefix(rest, "<="), strings.HasPrefix(rest, "<!"):
				return "", errUnsupportedRegexp // lookaround
			case strings.HasPrefix(rest, "<"):
				end := strings.IndexByte(rest, '>')
				if end < 0 || !isJSGroupName(rest[1:end]) {
					return "", errInvalidRegexp
				}
				b.WriteString("(?:") // the name doesn't change what matches; "(" could start "(?" in RE2
				i += 2 + end + 1
				continue
			default:
				return "", errInvalidRegexp // (?i), (?P<n>...) and other RE2 groups
			}
		case c == '^' || c == '$':
			if i+1 < len(pat) && isJSQuantifier(pat[i+1:]) {
				return "", errInvalidRegexp // an assertion can't be quantified; RE2 accepts `^*`
			}
			b.WriteByte(c)
		case c >= utf8.RuneSelf:
			r, size := utf8.DecodeRuneInString(pat[i:])
			if r > 0xFFFF {
				b.WriteString(jsUnits(string(r))) // two units, so a quantifier repeats the second
			} else {
				b.WriteString(pat[i : i+size])
			}
			i += size
			continue
		default:
			b.WriteByte(c)
		}
		i++
	}
	if inClass {
		return "", errInvalidRegexp
	}
	return b.String(), nil
}

// unitRune is the rune that stands for a UTF-16 code unit in a pattern.
func unitRune(u rune) rune {
	if u >= 0xD800 && u <= 0xDFFF {
		return surrogateRune(u)
	}
	return u
}

// addClassUnit adds the code unit u to a class: it ends the range that
// rangeFrom starts, or waits in pending in case a range follows.
func addClassUnit(b *strings.Builder, pending, rangeFrom *rune, u rune) error {
	if *rangeFrom == noAtom {
		if *pending != noAtom {
			fmt.Fprintf(b, `\x{%X}`, unitRune(*pending))
		}
		*pending = u
		return nil
	}
	lo, hi := *rangeFrom, u
	*rangeFrom = noAtom
	if lo > hi {
		return errInvalidRegexp
	}
	// The range's code points below and above the surrogates, and its
	// surrogates in their rewritten form.
	for _, part := range [][2]rune{{lo, min(hi, 0xD7FF)}, {max(lo, 0xE000), hi}, {max(lo, 0xD800), min(hi, 0xDFFF)}} {
		if part[0] <= part[1] {
			fmt.Fprintf(b, `\x{%X}-\x{%X}`, unitRune(part[0]), unitRune(part[1]))
		}
	}
	return nil
}

// translateJSEscape translates the escape at pat[i] (a backslash). It returns
// the RE2 text, the character the escape stands for (noAtom for \d, \s, \w,
// their negations and assertions), and the number of pattern bytes read.
func translateJSEscape(pat string, i int, inClass bool, groups int, named bool) (string, rune, int, error) {
	if i+1 == len(pat) {
		return "", noAtom, 0, errInvalidRegexp // `\` at end of pattern
	}
	// A character as a hex escape, so that it can't join what follows (`{\8}` is not `{8}`).
	char := func(r rune, size int) (string, rune, int, error) {
		return fmt.Sprintf(`\x{%X}`, unitRune(r)), r, size, nil
	}
	n := pat[i+1]
	switch {
	case n >= utf8.RuneSelf:
		r, size := utf8.DecodeRuneInString(pat[i+1:])
		if r > 0xFFFF {
			return jsUnits(string(r)), noAtom, 1 + size, nil // two units: not a range end
		}
		return char(r, 1+size)
	case n == 's':
		if inClass {
			return jsSpaceClass, noAtom, 2, nil
		}
		return "[" + jsSpaceClass + "]", noAtom, 2, nil
	case n == 'S':
		if inClass {
			return jsNonSpaceClass, noAtom, 2, nil
		}
		return "[^" + jsSpaceClass + "]", noAtom, 2, nil
	case strings.IndexByte("dDwW", n) >= 0:
		return `\` + string(n), noAtom, 2, nil
	case n == 'b' && inClass:
		return char(8, 2) // backspace
	case n == 'b' || n == 'B' && !inClass:
		return `\` + string(n), noAtom, 2, nil
	case n == 'f':
		return char('\f', 2)
	case n == 'n':
		return char('\n', 2)
	case n == 'r':
		return char('\r', 2)
	case n == 't':
		return char('\t', 2)
	case n == 'v':
		return char('\v', 2)
	case n == 'u' && i+6 <= len(pat) && isHex(pat[i+2:i+6]):
		u, _ := strconv.ParseUint(pat[i+2:i+6], 16, 32)
		return char(rune(u), 6)
	case n == 'x' && i+4 <= len(pat) && isHex(pat[i+2:i+4]):
		u, _ := strconv.ParseUint(pat[i+2:i+4], 16, 32)
		return char(rune(u), 4)
	case n == 'c':
		if i+2 < len(pat) {
			l := pat[i+2]
			if l >= 'a' && l <= 'z' || l >= 'A' && l <= 'Z' || inClass && (l >= '0' && l <= '9' || l == '_') {
				return char(rune(l%32), 3)
			}
		}
		// Annex B: the backslash is literal, and the c is read next.
		return `\\`, '\\', 1, nil
	case n >= '0' && n <= '9':
		j := i + 1
		for j < len(pat) && pat[j] >= '0' && pat[j] <= '9' {
			j++
		}
		if v, err := strconv.Atoi(pat[i+1 : j]); !inClass && n != '0' && (err != nil || v <= groups) {
			return "", noAtom, 0, errUnsupportedRegexp // backreference
		}
		if n >= '8' {
			return char(rune(n), 2)
		}
		// Annex B: a legacy octal escape, at most \377.
		digits := 3
		if n >= '4' {
			digits = 2
		}
		j = i + 1
		v := 0
		for j < len(pat) && j-(i+1) < digits && pat[j] >= '0' && pat[j] <= '7' {
			v = v*8 + int(pat[j]-'0')
			j++
		}
		return char(rune(v), j-i)
	case n == 'k' && named:
		return "", noAtom, 0, errUnsupportedRegexp // named backreference
	default:
		// An identity escape: \p, \z, \A, \Q, \x, \u, \B in a class, punctuation, ...
		return char(rune(n), 2)
	}
}

// countJSGroups counts a pattern's capturing groups and reports whether any
// is named.
func countJSGroups(pat string) (int, bool) {
	n, named, inClass := 0, false, false
	for i := 0; i < len(pat); i++ {
		switch c := pat[i]; {
		case c == '\\':
			i++
		case inClass:
			inClass = c != ']'
		case c == '[':
			inClass = true
			if strings.HasPrefix(pat[i+1:], "]") || strings.HasPrefix(pat[i+1:], "^]") {
				inClass = false
				i += strings.IndexByte(pat[i:], ']')
			}
		case c == '(':
			rest := pat[i+1:]
			if !strings.HasPrefix(rest, "?") {
				n++
			} else if strings.HasPrefix(rest, "?<") && !strings.HasPrefix(rest, "?<=") && !strings.HasPrefix(rest, "?<!") {
				n++
				named = true
			}
		}
	}
	return n, named
}

// isJSQuantifier reports whether s starts with a quantifier: *, +, ?, {n},
// {n,} or {n,m}.
func isJSQuantifier(s string) bool {
	if s[0] == '*' || s[0] == '+' || s[0] == '?' {
		return true
	}
	if s[0] != '{' {
		return false
	}
	i := 1
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 1 {
		return false
	}
	if i < len(s) && s[i] == ',' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	return i < len(s) && s[i] == '}'
}

// isJSGroupName reports whether s is a valid JavaScript group name (an
// identifier).
func isJSGroupName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		ok := r == '$' || r == '_' || unicode.IsLetter(r) ||
			i > 0 && (unicode.IsDigit(r) || unicode.In(r, unicode.Mn, unicode.Mc, unicode.Pc))
		if !ok {
			return false
		}
	}
	return true
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// Field validation follows (port of field-validator.ts).

// FieldValidator validates the fields of one form (section 5.4). Inputs
// register their rules; a plan step that submits the form validates every
// registered field first.
type FieldValidator struct {
	mu     sync.Mutex
	fields map[string]fieldReg
	order  []string
	errs   map[string]string
}

type fieldReg struct {
	rules    []Rule
	getValue func() Value
}

// NewFieldValidator returns an empty validator.
func NewFieldValidator() *FieldValidator {
	return &FieldValidator{fields: map[string]fieldReg{}, errs: map[string]string{}}
}

// FieldError returns the field's current error message ("" for none).
func (v *FieldValidator) FieldError(name string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.errs[name]
}

// Errors returns a copy of all current field errors.
func (v *FieldValidator) Errors() map[string]string {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := map[string]string{}
	for k, e := range v.errs {
		if e != "" {
			out[k] = e
		}
	}
	return out
}

// ValidateField validates one value and records its error; it reports whether it passed.
func (v *FieldValidator) ValidateField(name string, value Value, rules []Rule) bool {
	msg, ok := Validate(value, rules)
	v.mu.Lock()
	v.errs[name] = msg
	v.mu.Unlock()
	return ok
}

// RegisterField registers a field's rules and how to read its value.
func (v *FieldValidator) RegisterField(name string, rules []Rule, getValue func() Value) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.fields[name]; !ok {
		v.order = append(v.order, name)
	}
	v.fields[name] = fieldReg{rules, getValue}
}

// UnregisterField removes a field.
func (v *FieldValidator) UnregisterField(name string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.fields, name)
	for i, n := range v.order {
		if n == name {
			v.order = append(v.order[:i], v.order[i+1:]...)
			break
		}
	}
}

// ValidateForm validates every registered field, replacing all errors. A
// stored {value, componentType} wrapper is unwrapped first.
func (v *FieldValidator) ValidateForm() bool {
	v.mu.Lock()
	regs := make([]fieldReg, len(v.order))
	names := append([]string(nil), v.order...)
	for i, n := range names {
		regs[i] = v.fields[n]
	}
	v.mu.Unlock()
	errs := map[string]string{}
	all := true
	for i, reg := range regs {
		value := reg.getValue()
		if o, ok := value.(*Object); ok && o.Has("value") && o.Has("componentType") {
			value = o.Value("value")
		}
		msg, ok := Validate(value, reg.rules)
		errs[names[i]] = msg
		all = all && ok
	}
	v.mu.Lock()
	v.errs = errs
	v.mu.Unlock()
	return all
}

// ClearFieldError removes a field's error.
func (v *FieldValidator) ClearFieldError(name string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.errs, name)
}
