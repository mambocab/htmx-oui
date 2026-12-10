package lang

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"unicode/utf8"
)

// ParseJSON decodes JSON into a Value, keeping object key order (with the
// JavaScript property order rules of Object). Numbers become float64.
func ParseJSON(data []byte) (Value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("lang: trailing data after JSON value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (Value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	return decodeFrom(dec, tok)
}

func decodeFrom(dec *json.Decoder, tok json.Token) (Value, error) {
	switch t := tok.(type) {
	case nil, bool, string:
		return t, nil
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil && !isRangeErr(err) {
			return nil, err
		}
		return f, nil
	case json.Delim:
		switch t {
		case '[':
			arr := []Value{}
			for dec.More() {
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		case '{':
			obj := NewObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				obj.Set(k, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		}
	}
	return nil, fmt.Errorf("lang: unexpected JSON token %v", tok)
}

// MarshalJSON writes the object's keys in property order.
func (o *Object) MarshalJSON() ([]byte, error) {
	return AppendJSON(nil, o), nil
}

// JSONString is JSON.stringify(v) for language values.
func JSONString(v Value) string { return string(AppendJSON(nil, v)) }

// AppendJSON appends v as JSON the way JSON.stringify writes it: numbers with
// Number::toString, NaN and infinities as null, object keys in property order.
func AppendJSON(b []byte, v Value) []byte {
	switch x := v.(type) {
	case nil, undefinedType:
		return append(b, "null"...)
	case bool:
		if x {
			return append(b, "true"...)
		}
		return append(b, "false"...)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return append(b, "null"...)
		}
		return append(b, FormatNumber(x)...)
	case string:
		return appendJSONString(b, x)
	case []Value:
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			b = AppendJSON(b, e)
		}
		return append(b, ']')
	case *Object:
		if x == nil {
			return append(b, "null"...)
		}
		b = append(b, '{')
		first := true
		for _, k := range x.keys {
			if IsUndefined(x.m[k]) {
				continue // JSON.stringify omits undefined properties
			}
			if !first {
				b = append(b, ',')
			}
			first = false
			b = appendJSONString(b, k)
			b = append(b, ':')
			b = AppendJSON(b, x.m[k])
		}
		return append(b, '}')
	case *Element:
		return AppendJSON(b, x.jsonObject())
	case *ActionPlan:
		return AppendJSON(b, x.jsonObject())
	case *Binding:
		return AppendJSON(b, x.jsonObject())
	case *Node:
		return AppendJSON(b, x.jsonObject())
	case int:
		return append(b, strconv.Itoa(x)...)
	}
	// Host values that slipped in: fall back to encoding/json.
	out, err := json.Marshal(v)
	if err != nil {
		return append(b, "null"...)
	}
	return append(b, out...)
}

func appendJSONString(b []byte, s string) []byte {
	const hex = "0123456789abcdef"
	b = append(b, '"')
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			switch c {
			case '"':
				b = append(b, '\\', '"')
			case '\\':
				b = append(b, '\\', '\\')
			case '\b':
				b = append(b, '\\', 'b')
			case '\f':
				b = append(b, '\\', 'f')
			case '\n':
				b = append(b, '\\', 'n')
			case '\r':
				b = append(b, '\\', 'r')
			case '\t':
				b = append(b, '\\', 't')
			default:
				if c < 0x20 {
					b = append(b, '\\', 'u', '0', '0', hex[c>>4], hex[c&0xF])
				} else {
					b = append(b, c)
				}
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b = append(b, `�`...)
		} else {
			b = append(b, s[i:i+size]...)
		}
		i += size
	}
	return append(b, '"')
}

// FromGo converts a host Go value (as returned by a tool or function) into a
// Value: integers and other number kinds become float64, maps become objects
// with sorted keys, slices become arrays, and anything else goes through
// encoding/json (so struct field order is kept).
func FromGo(v any) Value {
	switch x := v.(type) {
	case nil:
		return nil
	case bool, string, float64:
		return x
	case *Object, *Element, *ActionPlan, *Binding:
		return x
	case []Value:
		out := make([]Value, len(x))
		for i, e := range x {
			out[i] = FromGo(e)
		}
		return out
	case map[string]any:
		o := NewObject()
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			o.Set(k, FromGo(x[k]))
		}
		return o
	case json.Number:
		f, _ := strconv.ParseFloat(string(x), 64)
		return f
	case json.RawMessage:
		v, err := ParseJSON(x)
		if err != nil {
			return nil
		}
		return v
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int8:
		return float64(x)
	case int16:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint:
		return float64(x)
	case uint8:
		return float64(x)
	case uint16:
		return float64(x)
	case uint32:
		return float64(x)
	case uint64:
		return float64(x)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil
		}
		out := make([]Value, rv.Len())
		for i := range out {
			out[i] = FromGo(rv.Index(i).Interface())
		}
		return out
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return nil
		}
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	out, err := ParseJSON(data)
	if err != nil {
		return nil
	}
	return out
}

// ToGo converts a Value into plain Go data for encoding/json-based hosts:
// objects become map[string]any (losing key order), arrays []any.
func ToGo(v Value) any {
	switch x := v.(type) {
	case undefinedType:
		return nil
	case []Value:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = ToGo(e)
		}
		return out
	case *Object:
		out := make(map[string]any, x.Len())
		for _, k := range x.Keys() {
			if !IsUndefined(x.m[k]) {
				out[k] = ToGo(x.m[k])
			}
		}
		return out
	case *Element, *ActionPlan, *Binding, *Node:
		var out any
		_ = json.Unmarshal(AppendJSON(nil, x), &out)
		return out
	}
	return v
}
