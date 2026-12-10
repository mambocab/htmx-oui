package lang

import (
	"math"
	"reflect"
)

// Test helpers: walking an evaluated tree and comparing values as upstream's fixtures do.

// WalkElements visits every element of an evaluated tree depth-first with
// the name of the nearest enclosing form ("" outside forms; section 5.3).
// Elements are found in props, lists and nested lists. Returning false
// skips the element's children.
func WalkElements(root *Element, lib *Library, fn func(el *Element, formName string) bool) {
	var visit func(v Value, form string)
	visit = func(v Value, form string) {
		switch x := v.(type) {
		case *Element:
			if !fn(x, form) {
				return
			}
			inner := form
			if name, ok := lib.FormName(x); ok {
				inner = name
			}
			for _, k := range x.Props.Keys() {
				visit(x.Props.Value(k), inner)
			}
		case []Value:
			for _, e := range x {
				visit(e, form)
			}
		}
	}
	if root != nil {
		visit(root, "")
	}
}

// DeepEqual compares two values structurally, ignoring object key order (as
// node's isDeepStrictEqual does after a JSON round trip: an Undefined object
// property counts as absent, and Undefined elsewhere as null).
func DeepEqual(a, b Value) bool {
	a, b = orNil(a), orNil(b)
	switch x := a.(type) {
	case []Value:
		y, ok := b.([]Value)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !DeepEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case *Object:
		y, ok := b.(*Object)
		if !ok || definedLen(x) != definedLen(y) {
			return false
		}
		for _, k := range x.Keys() {
			if IsUndefined(x.m[k]) {
				continue
			}
			yv, ok := y.Get(k)
			if !ok || !DeepEqual(x.m[k], yv) {
				return false
			}
		}
		return true
	case float64:
		y, ok := b.(float64)
		return ok && (x == y || (math.IsNaN(x) && math.IsNaN(y)))
	case nil, bool, string:
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

// definedLen counts the keys JSON output keeps.
func definedLen(o *Object) int {
	n := 0
	for _, k := range o.keys {
		if !IsUndefined(o.m[k]) {
			n++
		}
	}
	return n
}
