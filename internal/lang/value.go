package lang

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Value is any OpenUI runtime value. The dynamic types are:
//
//	nil            null
//	Undefined      JavaScript undefined, where it reaches stored data or JSON
//	               output (see Undefined)
//	bool
//	float64        every number
//	string
//	[]Value        arrays
//	*Object        objects, with JavaScript property order
//	*Element       component instances
//	*ActionPlan    evaluated actions (language.md section 6.3)
//	*Binding       a two-way binding marker (section 5.2)
//
// Materialized (parsed but not yet evaluated) trees may also hold *Node values.
type Value = any

type undefinedType struct{}

func (undefinedType) String() string { return "undefined" }

// Undefined is JavaScript's undefined. Evaluation produces it where
// upstream does: reading a missing field or element ({a: 1}.b, [1][5],
// true.a, "ab"[9]), a $variable that is not in the store, and anything
// computed from those that passes the value on (an object literal holding
// it, @Sort of it, a state default). Coercions follow JavaScript: it is
// falsy, == null, joins as "" in `+` and in arrays, and is 0 for the
// language's toNumber. JSON output follows JSON.stringify: an object key
// holding Undefined is omitted, and Undefined in an array prints null. The
// key still exists for Has and Keys (as `in` and Object.keys see it).
var Undefined Value = undefinedType{}

// IsUndefined reports whether v is Undefined.
func IsUndefined(v Value) bool { _, ok := v.(undefinedType); return ok }

// orNil maps Undefined to nil (JavaScript's `v ?? null`).
func orNil(v Value) Value {
	if IsUndefined(v) {
		return nil
	}
	return v
}

// Object is an ordered string-keyed map with JavaScript property order:
// keys that are array indices ("0", "1", ... below 2^32-1) come first in
// ascending numeric order, then the other keys in insertion order. Programs
// observe this order (for example `{name: 1, 2: "two"}` lists "2" first), so
// the port keeps it everywhere an object is built.
type Object struct {
	keys []string
	m    map[string]Value
}

// NewObject returns an empty object.
func NewObject() *Object { return &Object{m: map[string]Value{}} }

// ObjectOf builds an object from alternating key, value arguments.
func ObjectOf(kv ...Value) *Object {
	o := NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

// Len is the number of keys.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// Keys returns the keys in property order. The slice must not be modified.
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	return o.keys
}

// Get returns the value for key and whether it is present.
func (o *Object) Get(key string) (Value, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.m[key]
	return v, ok
}

// Value returns the value for key, or nil.
func (o *Object) Value(key string) Value {
	v, _ := o.Get(key)
	return v
}

// Has reports whether key is present.
func (o *Object) Has(key string) bool {
	_, ok := o.Get(key)
	return ok
}

// Set sets key to v, keeping the position of an existing key.
func (o *Object) Set(key string, v Value) {
	if _, ok := o.m[key]; ok {
		o.m[key] = v
		return
	}
	o.m[key] = v
	if !isArrayIndex(key) {
		o.keys = append(o.keys, key)
		return
	}
	n, _ := strconv.ParseUint(key, 10, 64)
	// Insert among the leading index keys, ascending.
	i := 0
	for ; i < len(o.keys); i++ {
		k := o.keys[i]
		if !isArrayIndex(k) {
			break
		}
		m, _ := strconv.ParseUint(k, 10, 64)
		if m > n {
			break
		}
	}
	o.keys = append(o.keys, "")
	copy(o.keys[i+1:], o.keys[i:])
	o.keys[i] = key
}

// Delete removes key.
func (o *Object) Delete(key string) {
	if _, ok := o.m[key]; !ok {
		return
	}
	delete(o.m, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// Clone returns a shallow copy.
func (o *Object) Clone() *Object {
	c := &Object{keys: append([]string(nil), o.Keys()...), m: make(map[string]Value, o.Len())}
	for _, k := range c.keys {
		c.m[k] = o.m[k]
	}
	return c
}

// isArrayIndex reports whether k is a canonical array index (ECMA-262 6.1.7).
func isArrayIndex(k string) bool {
	if k == "" || len(k) > 10 {
		return false
	}
	if k == "0" {
		return true
	}
	if k[0] < '1' || k[0] > '9' {
		return false
	}
	for i := 1; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < 4294967295
}

// JavaScript coercions follow (language.md section 3.1).

// isJSSpace reports whether r is ECMAScript WhiteSpace or LineTerminator
// (the set String.prototype.trim, Number(string) and RegExp \s use).
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// jsTrim is String.prototype.trim.
func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

// jsTrimEnd is String.prototype.trimEnd.
func jsTrimEnd(s string) string { return strings.TrimRightFunc(s, isJSSpace) }

// toNumber is the language's toNumber (section 3.1): a number is itself, a
// string goes through ECMA-262 StringToNumber with NaN mapped to 0, true is 1,
// and everything else is 0.
func toNumber(v Value) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		n := StringToNumber(x)
		if math.IsNaN(n) {
			return 0
		}
		return n
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

// StringToNumber is ECMA-262 StringToNumber (what `Number(s)` does): it trims
// JavaScript white space, reads "" as 0, accepts decimal literals with an
// optional sign, `Infinity`, and unsigned 0x/0o/0b integers, and returns NaN
// for anything else.
func StringToNumber(s string) float64 {
	s = jsTrim(s)
	if s == "" {
		return 0
	}
	if len(s) > 2 && s[0] == '0' {
		base := 0
		switch s[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			var f float64
			for i := 2; i < len(s); i++ {
				d := digitVal(s[i])
				if d < 0 || d >= base {
					return math.NaN()
				}
				f = f*float64(base) + float64(d)
			}
			return f
		}
	}
	body := s
	sign := 1.0
	if body[0] == '+' || body[0] == '-' {
		if body[0] == '-' {
			sign = -1
		}
		body = body[1:]
	}
	if body == "Infinity" {
		return sign * math.Inf(1)
	}
	if n := decimalPrefix(body); n != len(body) || n == 0 {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(body, 64)
	if err != nil && !isRangeErr(err) {
		return math.NaN()
	}
	return sign * f
}

func isRangeErr(err error) bool {
	ne, ok := err.(*strconv.NumError)
	return ok && ne.Err == strconv.ErrRange
}

func digitVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return -1
}

// decimalPrefix returns the length of the longest prefix of s that is a
// StrUnsignedDecimalLiteral without `Infinity`: digits [. digits] [exponent],
// or . digits [exponent]. 0 when there is none.
func decimalPrefix(s string) int {
	i := 0
	intDigits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		intDigits++
	}
	fracDigits := 0
	if i < len(s) && s[i] == '.' {
		j := i + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
			fracDigits++
		}
		if intDigits > 0 || fracDigits > 0 {
			i = j
		}
	}
	if intDigits == 0 && fracDigits == 0 {
		return 0
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	return i
}

// parseFloatJS is the global parseFloat: leading white space is skipped and
// the longest decimal (or Infinity) prefix is read; NaN when there is none.
func parseFloatJS(s string) float64 {
	s = strings.TrimLeftFunc(s, isJSSpace)
	sign := 1.0
	body := s
	if body != "" && (body[0] == '+' || body[0] == '-') {
		if body[0] == '-' {
			sign = -1
		}
		body = body[1:]
	}
	if strings.HasPrefix(body, "Infinity") {
		return sign * math.Inf(1)
	}
	n := decimalPrefix(body)
	if n == 0 {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(body[:n], 64)
	if err != nil && !isRangeErr(err) {
		return math.NaN()
	}
	return sign * f
}

// FormatNumber is ECMA-262 Number::toString(x) with radix 10, the text
// JavaScript prints for a number: 0.1+0.2 is "0.30000000000000004", 1e21 is
// "1e+21", -0 is "0", 1e-7 is "1e-7".
func FormatNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case f == 0:
		return "0"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	sign := ""
	if f < 0 {
		sign = "-"
		f = -f
	}
	// Shortest round-trip digits; Go picks the closest when several are shortest,
	// as Number::toString requires.
	es := strconv.FormatFloat(f, 'e', -1, 64)
	mant, expPart, _ := strings.Cut(es, "e")
	digits := strings.Replace(mant, ".", "", 1)
	e, _ := strconv.Atoi(expPart)
	n := e + 1
	k := len(digits)
	var b strings.Builder
	b.WriteString(sign)
	switch {
	case k <= n && n <= 21:
		b.WriteString(digits)
		b.WriteString(strings.Repeat("0", n-k))
	case 0 < n && n <= 21:
		b.WriteString(digits[:n])
		b.WriteByte('.')
		b.WriteString(digits[n:])
	case -6 < n && n <= 0:
		b.WriteString("0.")
		b.WriteString(strings.Repeat("0", -n))
		b.WriteString(digits)
	default:
		b.WriteByte(digits[0])
		if k > 1 {
			b.WriteByte('.')
			b.WriteString(digits[1:])
		}
		b.WriteByte('e')
		if n-1 >= 0 {
			b.WriteByte('+')
		}
		b.WriteString(strconv.Itoa(n - 1))
	}
	return b.String()
}

// ToString is JavaScript String(v): null is "null", numbers use
// FormatNumber, arrays join their elements with "," (null and undefined
// elements as ""),
// and other objects (objects, elements, actions) are "[object Object]".
func ToString(v Value) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case undefinedType:
		return "undefined"
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return FormatNumber(x)
	case []Value:
		return joinArray(x, map[*Value]bool{})
	}
	return "[object Object]"
}

func joinArray(a []Value, seen map[*Value]bool) string {
	if len(a) == 0 {
		return ""
	}
	// Array.prototype.join renders a cyclic reference as "".
	if seen[&a[0]] {
		return ""
	}
	seen[&a[0]] = true
	defer delete(seen, &a[0])
	parts := make([]string, len(a))
	for i, e := range a {
		switch x := e.(type) {
		case nil, undefinedType:
		case []Value:
			parts[i] = joinArray(x, seen)
		default:
			parts[i] = ToString(x)
		}
	}
	return strings.Join(parts, ",")
}

// Truthy is JavaScript ToBoolean.
func Truthy(v Value) bool {
	switch x := v.(type) {
	case nil, undefinedType:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true
}

// LooselyEqual is ECMA-262 IsLooselyEqual (`==`). Objects compare by
// identity; an object against a primitive compares through ToPrimitive (an
// array's join, "[object Object]" otherwise).
func LooselyEqual(a, b Value) bool {
	a, b = orNil(a), orNil(b)
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch x := a.(type) {
	case float64:
		switch y := b.(type) {
		case float64:
			return x == y
		case string:
			return x == StringToNumber(y)
		case bool:
			return x == boolNum(y)
		default:
			return LooselyEqual(x, toPrimitive(y))
		}
	case string:
		switch y := b.(type) {
		case string:
			return x == y
		case float64:
			return StringToNumber(x) == y
		case bool:
			return StringToNumber(x) == boolNum(y)
		default:
			return LooselyEqual(x, toPrimitive(y))
		}
	case bool:
		return LooselyEqual(boolNum(x), b)
	default:
		switch y := b.(type) {
		case float64, string:
			return LooselyEqual(toPrimitive(a), b)
		case bool:
			return LooselyEqual(a, boolNum(y))
		}
		return sameObject(a, b)
	}
}

func boolNum(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// toPrimitive is OrdinaryToPrimitive with hint "default" for the objects the
// language has: arrays become their join, everything else "[object Object]".
func toPrimitive(v Value) Value { return ToString(v) }

// sameObject is reference identity for objects.
func sameObject(a, b Value) bool {
	switch x := a.(type) {
	case []Value:
		y, ok := b.([]Value)
		if !ok || len(x) != len(y) {
			return false
		}
		if len(x) == 0 {
			// Empty arrays have no identity this port can see; treat them as distinct.
			return false
		}
		return &x[0] == &y[0]
	case *Object, *Element, *ActionPlan, *Binding, *Node:
		return a == b
	}
	return false
}

// strictEqual is SameValueZero-like equality for primitives (Array.includes).
func sameValueZero(a, b Value) bool {
	if x, ok := a.(float64); ok {
		if y, ok := b.(float64); ok {
			return x == y || (math.IsNaN(x) && math.IsNaN(y))
		}
		return false
	}
	switch a.(type) {
	case nil, undefinedType, string, bool:
		return a == b
	}
	return sameObject(a, b)
}

// typeOf is JavaScript typeof for language values.
func typeOf(v Value) string {
	switch v.(type) {
	case undefinedType:
		return "undefined"
	case nil:
		return "object"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	}
	return "object"
}

// jsType is typeof, but "array" for arrays (validation messages).
func jsType(v Value) string {
	if _, ok := v.([]Value); ok {
		return "array"
	}
	if v == nil {
		return "undefined"
	}
	return typeOf(v)
}

// utf16Len is the JavaScript length of s.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// utf16At returns the JavaScript s[i] (one UTF-16 code unit as a string).
func utf16At(s string, i int) (string, bool) {
	if i < 0 {
		return "", false
	}
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			if i == n || i == n+1 {
				// Half of a surrogate pair: a lone surrogate cannot be held
				// in a Go string, so it reads as U+FFFD.
				return string(utf8.RuneError), true
			}
			n += 2
			continue
		}
		if i == n {
			return string(r), true
		}
		n++
	}
	return "", false
}

// getField reads a property the way JavaScript's `obj[key]` does for the
// language's values: object keys, array indices and `length`, string indices
// and `length`. Missing properties (and properties of numbers, booleans,
// elements, actions and bindings) are Undefined. obj must not be null or
// undefined (JavaScript throws there; callers check first).
func getField(v Value, key string) Value {
	switch x := v.(type) {
	case *Object:
		if f, ok := x.Get(key); ok {
			return f
		}
	case []Value:
		if key == "length" {
			return float64(len(x))
		}
		if isArrayIndex(key) {
			i, _ := strconv.Atoi(key)
			if i < len(x) {
				return x[i]
			}
		}
	case string:
		if key == "length" {
			return float64(utf16Len(x))
		}
		if isArrayIndex(key) {
			i, _ := strconv.Atoi(key)
			if s, ok := utf16At(x, i); ok {
				return s
			}
		}
	}
	return Undefined
}
