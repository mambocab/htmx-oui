package render

import (
	"math"
	"time"
	"unicode/utf16"
)

// jsDateParse is `new Date(s)` for a string, as V8 parses it (src/date/dateparser*.h): an ES5
// date-time string, else the legacy parser that accepts what Safari did. It returns the time in
// epoch milliseconds, or false for an invalid date. Forms without an offset are local time,
// except ISO date-only forms, which are UTC. A partly streamed date ("2024-", "March 7, 20")
// parses as V8 parses it.
func jsDateParse(s string) (int64, bool) {
	sc := newJSDateScanner(s)
	var day jsDayComposer
	var tm jsTimeComposer
	tz := jsTZComposer{sign: jsNone, hour: jsNone, minute: jsNone}
	tm.hourOffset = jsNone
	day.namedMonth = jsNone

	next := jsParseES5(sc, &day, &tm, &tz)
	if next.tag == jsTokInvalid {
		return 0, false
	}
	hasReadNumber := day.index > 0
	for tok := next; tok.tag != jsTokEnd; tok = sc.next() {
		switch {
		case tok.tag == jsTokNumber:
			hasReadNumber = true
			n := tok.value
			if sc.skipSymbol(':') {
				if sc.skipSymbol(':') {
					if tm.index != 0 {
						return 0, false
					}
					tm.add(n)
					tm.add(0)
				} else {
					if !tm.add(n) {
						return 0, false
					}
					if sc.peek().isSymbol('.') {
						sc.next()
					}
				}
			} else if sc.skipSymbol('.') && tm.isExpecting(n) {
				tm.add(n)
				if sc.peek().tag != jsTokNumber {
					return 0, false
				}
				ms := jsReadMillis(sc.next())
				if ms < 0 {
					return 0, false
				}
				tm.addFinal(ms)
			} else if tz.isExpecting(n) {
				tz.minute = n
			} else if tm.isExpecting(n) {
				tm.addFinal(n)
				p := sc.peek()
				if p.tag != jsTokEnd && p.tag != jsTokSpace && !p.isKeywordZ() && !p.isSign() {
					return 0, false
				}
			} else {
				if !day.add(n) {
					return 0, false
				}
				sc.skipSymbol('-')
			}
		case tok.tag == jsTokKeyword:
			switch {
			case tok.kwType == jsKwAMPM && tm.index != 0:
				tm.hourOffset = tok.value
			case tok.kwType == jsKwMonth:
				day.namedMonth = tok.value
				sc.skipSymbol('-')
			case tok.kwType == jsKwZone && hasReadNumber:
				tz.set(tok.value)
			default:
				// Garbage words are illegal once a number has been read, and must be separated
				// from the first number.
				if hasReadNumber || sc.peek().tag == jsTokNumber {
					return 0, false
				}
			}
		case tok.isSign() && (tz.isUTC() || tm.index != 0):
			tz.setSign(tok.sign())
			n, length := 0, 0
			if sc.peek().tag == jsTokNumber {
				t := sc.next()
				n, length = t.value, t.length
			}
			hasReadNumber = true
			switch {
			case sc.peek().isSymbol(':'):
				tz.hour, tz.minute = n, jsNone
			case length == 1 || length == 2:
				tz.hour, tz.minute = n, 0
			case length == 3 || length == 4:
				tz.hour, tz.minute = n/100, n%100
			default:
				return 0, false
			}
		case (tok.isSign() || tok.isSymbol(')')) && hasReadNumber:
			return 0, false
		}
	}

	y, mo, d, ok := day.write()
	if !ok {
		return 0, false
	}
	h, mi, sec, ms, ok := tm.write()
	if !ok {
		return 0, false
	}
	off, hasOff, ok := tz.write()
	if !ok {
		return 0, false
	}
	// The latest representable date is in year 275760; beyond a little more than that the
	// result is invalid whatever the time of day (and time.Date would overflow).
	if y > 300000 || y < -300000 {
		return 0, false
	}
	const maxMs = 8.64e15
	if !hasOff {
		local := time.Date(y, time.Month(mo), d, h, mi, sec, ms*1e6, time.UTC).UnixMilli()
		if math.Abs(float64(local)) > maxMs+864e6 {
			return 0, false
		}
		t := time.Date(y, time.Month(mo), d, h, mi, sec, ms*1e6, time.Local).UnixMilli()
		if math.Abs(float64(t)) > maxMs {
			return 0, false
		}
		return t, true
	}
	t := time.Date(y, time.Month(mo), d, h, mi, sec, ms*1e6, time.UTC).UnixMilli() - int64(off)*1000
	if math.Abs(float64(t)) > maxMs {
		return 0, false
	}
	return t, true
}

// jsParseES5 is ParseES5DateTime: it reads an ES5 date-time string into the composers and
// returns the end of input, or the first token it did not handle (the legacy parser goes on
// from there), or an invalid token.
func jsParseES5(sc *jsDateScanner, day *jsDayComposer, tm *jsTimeComposer, tz *jsTZComposer) jsToken {
	if sc.peek().isSign() {
		sign := sc.next()
		if !sc.peek().isFixedNumber(6) {
			return sign
		}
		y := sc.next().value
		if sign.sign() < 0 && y == 0 {
			return sign
		}
		day.add(sign.sign() * y)
	} else if sc.peek().isFixedNumber(4) {
		day.add(sc.next().value)
	} else {
		return sc.next()
	}
	if sc.skipSymbol('-') {
		if p := sc.peek(); !p.isFixedNumber(2) || !jsBetween(p.value, 1, 12) {
			return sc.next()
		}
		day.add(sc.next().value)
		if sc.skipSymbol('-') {
			if p := sc.peek(); !p.isFixedNumber(2) || !jsBetween(p.value, 1, 31) {
				return sc.next()
			}
			day.add(sc.next().value)
		}
	}
	if p := sc.peek(); !(p.tag == jsTokKeyword && p.kwType == jsKwTimeSep) {
		if p.tag != jsTokEnd {
			return sc.next()
		}
	} else {
		sc.next()
		p := sc.peek()
		if !p.isFixedNumber(2) || !jsBetween(p.value, 0, 24) {
			return jsToken{tag: jsTokInvalid}
		}
		hour24 := p.value == 24
		tm.add(sc.next().value)
		if !sc.skipSymbol(':') {
			return jsToken{tag: jsTokInvalid}
		}
		if p := sc.peek(); !p.isFixedNumber(2) || !jsBetween(p.value, 0, 59) || hour24 && p.value > 0 {
			return jsToken{tag: jsTokInvalid}
		}
		tm.add(sc.next().value)
		if sc.skipSymbol(':') {
			if p := sc.peek(); !p.isFixedNumber(2) || !jsBetween(p.value, 0, 59) || hour24 && p.value > 0 {
				return jsToken{tag: jsTokInvalid}
			}
			tm.add(sc.next().value)
			if sc.skipSymbol('.') {
				if p := sc.peek(); p.tag != jsTokNumber || hour24 && p.value > 0 {
					return jsToken{tag: jsTokInvalid}
				}
				tm.add(jsReadMillis(sc.next()))
			}
		}
		if sc.peek().isKeywordZ() {
			sc.next()
			tz.set(0)
		} else if p := sc.peek(); p.isSymbol('+') || p.isSymbol('-') {
			tz.setSign(sc.next().sign())
			if sc.peek().isFixedNumber(4) {
				hm := sc.next().value
				if !jsBetween(hm/100, 0, 23) || !jsBetween(hm%100, 0, 59) {
					return jsToken{tag: jsTokInvalid}
				}
				tz.hour, tz.minute = hm/100, hm%100
			} else {
				if p := sc.peek(); !p.isFixedNumber(2) || !jsBetween(p.value, 0, 23) {
					return jsToken{tag: jsTokInvalid}
				}
				tz.hour = sc.next().value
				if !sc.skipSymbol(':') {
					return jsToken{tag: jsTokInvalid}
				}
				if p := sc.peek(); !p.isFixedNumber(2) || !jsBetween(p.value, 0, 59) {
					return jsToken{tag: jsTokInvalid}
				}
				tz.minute = sc.next().value
			}
		}
		if sc.peek().tag != jsTokEnd {
			return jsToken{tag: jsTokInvalid}
		}
	}
	// Date-only forms without an offset are UTC; date-time forms are local.
	if tz.hour == jsNone && tm.index == 0 {
		tz.set(0)
	}
	day.iso = true
	return jsToken{tag: jsTokEnd}
}

const jsNone = math.MinInt32

func jsBetween(x, lo, hi int) bool { return x >= lo && x <= hi }

// jsReadMillis reads the first three significant digits of a numeral as milliseconds.
func jsReadMillis(t jsToken) int {
	n, length := t.value, t.length
	switch {
	case length == 1:
		n *= 100
	case length == 2:
		n *= 10
	case length > 3:
		if length > 9 {
			length = 9
		}
		f := 1
		for length > 3 {
			f *= 10
			length--
		}
		n /= f
	}
	return n
}

type jsDayComposer struct {
	comp       [3]int
	index      int
	namedMonth int
	iso        bool
}

func (d *jsDayComposer) add(n int) bool {
	if d.index < 3 {
		d.comp[d.index] = n
		d.index++
		return true
	}
	return false
}

func (d *jsDayComposer) write() (y, m, day int, ok bool) {
	if d.index < 1 {
		return 0, 0, 0, false
	}
	for d.index < 3 {
		d.comp[d.index] = 1
		d.index++
	}
	isDay := func(x int) bool { return jsBetween(x, 1, 31) }
	m, day = jsNone, jsNone
	if d.namedMonth == jsNone {
		if d.iso || !isDay(d.comp[0]) {
			y, m, day = d.comp[0], d.comp[1], d.comp[2]
		} else {
			m, day, y = d.comp[0], d.comp[1], d.comp[2]
		}
	} else {
		m = d.namedMonth
		// The composer is always full here, so V8's one-component case never applies.
		if !isDay(d.comp[0]) {
			y, day = d.comp[0], d.comp[1]
		} else {
			day, y = d.comp[0], d.comp[1]
		}
	}
	if !d.iso {
		if jsBetween(y, 0, 49) {
			y += 2000
		} else if jsBetween(y, 50, 99) {
			y += 1900
		}
	}
	if y < -(1<<30) || y >= 1<<30 || !jsBetween(m, 1, 12) || !isDay(day) {
		return 0, 0, 0, false
	}
	return y, m, day, true
}

type jsTimeComposer struct {
	comp       [4]int
	index      int
	hourOffset int
}

func (t *jsTimeComposer) isExpecting(n int) bool {
	return t.index == 1 && jsBetween(n, 0, 59) || t.index == 2 && jsBetween(n, 0, 59) || t.index == 3 && jsBetween(n, 0, 999)
}

func (t *jsTimeComposer) add(n int) bool {
	if t.index < 4 {
		t.comp[t.index] = n
		t.index++
		return true
	}
	return false
}

func (t *jsTimeComposer) addFinal(n int) bool {
	if !t.add(n) {
		return false
	}
	for t.index < 4 {
		t.comp[t.index] = 0
		t.index++
	}
	return true
}

func (t *jsTimeComposer) write() (h, m, s, ms int, ok bool) {
	for t.index < 4 {
		t.comp[t.index] = 0
		t.index++
	}
	h, m, s, ms = t.comp[0], t.comp[1], t.comp[2], t.comp[3]
	if t.hourOffset != jsNone {
		if !jsBetween(h, 0, 12) {
			return 0, 0, 0, 0, false
		}
		h = h%12 + t.hourOffset
	}
	if !jsBetween(h, 0, 23) || !jsBetween(m, 0, 59) || !jsBetween(s, 0, 59) || !jsBetween(ms, 0, 999) {
		if h != 24 || m != 0 || s != 0 || ms != 0 {
			return 0, 0, 0, 0, false
		}
	}
	return h, m, s, ms, true
}

type jsTZComposer struct{ sign, hour, minute int }

func (z *jsTZComposer) set(hours int) {
	z.sign = 1
	if hours < 0 {
		z.sign = -1
	}
	z.hour, z.minute = hours*z.sign, 0
}

func (z *jsTZComposer) setSign(s int) {
	z.sign = 1
	if s < 0 {
		z.sign = -1
	}
}

func (z *jsTZComposer) isExpecting(n int) bool {
	return z.hour != jsNone && z.minute == jsNone && jsBetween(n, 0, 59)
}

func (z *jsTZComposer) isUTC() bool { return z.hour == 0 && z.minute == 0 }

// write returns the offset in seconds, and whether there is one (else the time is local).
func (z *jsTZComposer) write() (int, bool, bool) {
	if z.sign == jsNone {
		return 0, false, true
	}
	h, m := z.hour, z.minute
	if h == jsNone {
		h = 0
	}
	if m == jsNone {
		m = 0
	}
	total := uint64(uint32(h))*3600 + uint64(uint32(m))*60
	if total > 1<<30-1 {
		return 0, false, false
	}
	if z.sign < 0 {
		return -int(total), true, true
	}
	return int(total), true, true
}

const (
	jsTokInvalid = iota
	jsTokEnd
	jsTokNumber
	jsTokSymbol
	jsTokSpace
	jsTokKeyword
	jsTokUnknown
)

const (
	jsKwInvalid = iota
	jsKwMonth
	jsKwZone
	jsKwTimeSep
	jsKwAMPM
)

type jsToken struct {
	tag, value, length, kwType int
}

func (t jsToken) isFixedNumber(n int) bool { return t.tag == jsTokNumber && t.length == n }
func (t jsToken) isSymbol(c int) bool      { return t.tag == jsTokSymbol && t.value == c }
func (t jsToken) isSign() bool             { return t.isSymbol('+') || t.isSymbol('-') }
func (t jsToken) sign() int                { return 44 - t.value }
func (t jsToken) isKeywordZ() bool {
	return t.tag == jsTokKeyword && t.kwType == jsKwZone && t.length == 1 && t.value == 0
}

var jsDateKeywords = []struct {
	prefix string
	typ    int
	value  int
}{
	{"jan", jsKwMonth, 1}, {"feb", jsKwMonth, 2}, {"mar", jsKwMonth, 3}, {"apr", jsKwMonth, 4},
	{"may", jsKwMonth, 5}, {"jun", jsKwMonth, 6}, {"jul", jsKwMonth, 7}, {"aug", jsKwMonth, 8},
	{"sep", jsKwMonth, 9}, {"oct", jsKwMonth, 10}, {"nov", jsKwMonth, 11}, {"dec", jsKwMonth, 12},
	{"am\x00", jsKwAMPM, 0}, {"pm\x00", jsKwAMPM, 12},
	{"ut\x00", jsKwZone, 0}, {"utc", jsKwZone, 0}, {"z\x00\x00", jsKwZone, 0}, {"gmt", jsKwZone, 0},
	{"cdt", jsKwZone, -5}, {"cst", jsKwZone, -6}, {"edt", jsKwZone, -4}, {"est", jsKwZone, -5},
	{"mdt", jsKwZone, -6}, {"mst", jsKwZone, -7}, {"pdt", jsKwZone, -7}, {"pst", jsKwZone, -8},
	{"t\x00\x00", jsKwTimeSep, 0},
}

// jsDateScanner is V8's DateStringTokenizer over the string's UTF-16 code units.
type jsDateScanner struct {
	s   []uint16
	pos int
	tok jsToken
}

func newJSDateScanner(s string) *jsDateScanner {
	sc := &jsDateScanner{s: utf16.Encode([]rune(s))}
	sc.tok = sc.scan()
	return sc
}

func (sc *jsDateScanner) peek() jsToken { return sc.tok }

func (sc *jsDateScanner) next() jsToken {
	t := sc.tok
	sc.tok = sc.scan()
	return t
}

func (sc *jsDateScanner) skipSymbol(c int) bool {
	if sc.tok.isSymbol(c) {
		sc.next()
		return true
	}
	return false
}

func (sc *jsDateScanner) ch() int {
	if sc.pos < len(sc.s) {
		return int(sc.s[sc.pos])
	}
	return 0
}

func jsDateSpace(c int) bool {
	switch c {
	case 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x20, 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return c >= 0x2000 && c <= 0x200a
}

func (sc *jsDateScanner) scan() jsToken {
	start := sc.pos
	if sc.pos >= len(sc.s) {
		return jsToken{tag: jsTokEnd}
	}
	c := sc.ch()
	if c >= '0' && c <= '9' {
		n, i := 0, 0
		for sc.ch() == '0' {
			sc.pos++
		}
		for c := sc.ch(); c >= '0' && c <= '9'; c = sc.ch() {
			if i < 9 {
				n = n*10 + c - '0'
			}
			i++
			sc.pos++
		}
		return jsToken{tag: jsTokNumber, value: n, length: sc.pos - start}
	}
	switch c {
	case ':', '-', '+', '.', ')':
		sc.pos++
		return jsToken{tag: jsTokSymbol, value: c}
	}
	if c >= 'A' && !jsDateSpace(c) {
		var pre [3]int
		n := 0
		for c := sc.ch(); sc.pos < len(sc.s) && c >= 'A' && !jsDateSpace(c); c = sc.ch() {
			if n < 3 {
				pre[n] = c | 0x20
			}
			n++
			sc.pos++
		}
		for _, k := range jsDateKeywords {
			if pre == [3]int{int(k.prefix[0]), int(k.prefix[1]), int(k.prefix[2])} && (n <= 3 || k.typ == jsKwMonth) {
				return jsToken{tag: jsTokKeyword, kwType: k.typ, value: k.value, length: n}
			}
		}
		return jsToken{tag: jsTokKeyword, kwType: jsKwInvalid, length: n}
	}
	if jsDateSpace(c) {
		sc.pos++
		return jsToken{tag: jsTokSpace, length: 1}
	}
	if c == '(' {
		bal := 0
		for {
			switch sc.ch() {
			case ')':
				bal--
			case '(':
				bal++
			}
			sc.pos++
			if bal <= 0 || sc.pos >= len(sc.s) {
				break
			}
		}
		return jsToken{tag: jsTokUnknown}
	}
	sc.pos++
	return jsToken{tag: jsTokUnknown}
}
