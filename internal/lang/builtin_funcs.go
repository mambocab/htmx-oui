package lang

import (
	"math"
	"sort"
	"strings"
)

// The built-in functions of language.md section 3.4 (parser/builtins.ts).

// resolveField reads a field path ("customer.name") from a value; Undefined
// when a step is null or undefined.
func resolveField(obj Value, path string) Value {
	if path == "" || orNil(obj) == nil {
		return Undefined
	}
	if !strings.Contains(path, ".") {
		return getField(obj, path)
	}
	cur := obj
	for _, p := range strings.Split(path, ".") {
		if orNil(cur) == nil {
			return Undefined
		}
		cur = getField(cur, p)
	}
	return cur
}

func sumOf(arr []Value) float64 {
	s := 0.0
	for _, v := range arr {
		s += toNumber(v)
	}
	return s
}

// elementwise applies fn to a number, or to each element of a list (nested lists too).
func elementwise(v Value, fn func(float64) float64) Value {
	if arr, ok := v.([]Value); ok {
		out := make([]Value, len(arr))
		for i, e := range arr {
			out[i] = elementwise(e, fn)
		}
		return out
	}
	return fn(toNumber(v))
}

// jsRound is Math.round: the closest integer, halves toward +∞.
func jsRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	f := math.Floor(x)
	r := f
	if x-f >= 0.5 {
		r = f + 1
	}
	if r == 0 && (x < 0 || math.Signbit(x)) {
		return math.Copysign(0, -1)
	}
	return r
}

// jsMin and jsMax are Math.min and Math.max for two numbers.
func jsMin(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	if a == b && a == 0 {
		if math.Signbit(a) {
			return a
		}
		return b
	}
	return math.Min(a, b)
}

func jsMax(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	if a == b && a == 0 {
		if !math.Signbit(a) {
			return a
		}
		return b
	}
	return math.Max(a, b)
}

func isNumericForSort(v Value) bool {
	switch x := v.(type) {
	case float64:
		return true
	case string:
		return x != "" && !math.IsNaN(StringToNumber(x))
	}
	return false
}

func callBuiltin(name string, args *Object) Value {
	// An arg the call leaves out is undefined.
	arg := func(k string) Value {
		if v, ok := args.Get(k); ok {
			return v
		}
		return Undefined
	}
	switch name {
	case "Count":
		if a, ok := arg("array").([]Value); ok {
			return float64(len(a))
		}
		return 0.0
	case "First":
		if a, ok := arg("array").([]Value); ok && len(a) > 0 {
			return orNil(a[0])
		}
		return nil
	case "Last":
		if a, ok := arg("array").([]Value); ok && len(a) > 0 {
			return orNil(a[len(a)-1])
		}
		return nil
	case "Sum":
		if a, ok := arg("numbers").([]Value); ok {
			return sumOf(a)
		}
		return 0.0
	case "Avg":
		if a, ok := arg("numbers").([]Value); ok && len(a) > 0 {
			return sumOf(a) / float64(len(a))
		}
		return 0.0
	case "Min", "Max":
		a, ok := arg("numbers").([]Value)
		if !ok || len(a) == 0 {
			return 0.0
		}
		acc := toNumber(a[0])
		for _, v := range a {
			if name == "Min" {
				acc = jsMin(acc, toNumber(v))
			} else {
				acc = jsMax(acc, toNumber(v))
			}
		}
		return acc
	case "Sort":
		return builtinSort(arg("array"), arg("field"), arg("direction"))
	case "Filter":
		return builtinFilter(arg("array"), arg("field"), arg("operator"), arg("value"))
	case "Round":
		d := 0.0
		if dv := orNil(arg("decimals")); dv != nil {
			d = toNumber(dv)
		}
		factor := pow10(d)
		return elementwise(arg("number"), func(n float64) float64 { return jsRound(n*factor) / factor })
	case "Abs":
		return elementwise(arg("number"), math.Abs)
	case "Floor":
		return elementwise(arg("number"), math.Floor)
	case "Ceil":
		return elementwise(arg("number"), math.Ceil)
	}
	return nil
}

// builtinSort is @Sort: a stable sort on a field. Two numbers (or numeric
// strings) compare as numbers; otherwise their strings (null as "") compare
// with localeCompare (see Collate). As Array.prototype.sort does, undefined
// elements go last without being compared.
func builtinSort(array, field, direction Value) Value {
	arr, ok := array.([]Value)
	if !ok {
		return array
	}
	f := strOrEmpty(field)
	dir := "asc"
	if orNil(direction) != nil {
		dir = ToString(direction)
	}
	desc := dir == "desc"
	out := make([]Value, 0, len(arr))
	undefs := 0
	for _, v := range arr {
		if IsUndefined(v) {
			undefs++
		} else {
			out = append(out, v)
		}
	}
	key := func(v Value) Value {
		if f != "" {
			return resolveField(v, f)
		}
		return v
	}
	cmp := func(a, b Value) float64 {
		av, bv := key(a), key(b)
		var c float64
		if isNumericForSort(av) && isNumericForSort(bv) {
			c = toNumber(av) - toNumber(bv)
		} else {
			c = float64(Collate(strOrEmpty(av), strOrEmpty(bv)))
		}
		if math.IsNaN(c) {
			c = 0 // a NaN comparator result counts as equal
		}
		if desc {
			return -c
		}
		return c
	}
	sort.SliceStable(out, func(i, j int) bool { return cmp(out[i], out[j]) < 0 })
	for ; undefs > 0; undefs-- {
		out = append(out, Undefined)
	}
	return out
}

func builtinFilter(array, field, operator, value Value) Value {
	arr, ok := array.([]Value)
	if !ok {
		return []Value{}
	}
	f := strOrEmpty(field)
	op := "=="
	if orNil(operator) != nil {
		op = ToString(operator)
	}
	out := []Value{}
	for _, item := range arr {
		v := item
		if f != "" {
			v = resolveField(item, f)
		}
		keep := false
		switch op {
		case "==":
			keep = LooselyEqual(v, value)
		case "!=":
			keep = !LooselyEqual(v, value)
		case ">":
			keep = toNumber(v) > toNumber(value)
		case "<":
			keep = toNumber(v) < toNumber(value)
		case ">=":
			keep = toNumber(v) >= toNumber(value)
		case "<=":
			keep = toNumber(v) <= toNumber(value)
		case "contains":
			keep = strings.Contains(strOrEmpty(v), strOrEmpty(value))
		}
		if keep {
			out = append(out, item)
		}
	}
	return out
}
