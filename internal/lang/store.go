package lang

import "math"

// Port of runtime/store.ts: the reactive state store (language.md section 5).
// It holds $variables and form state. A Store is not safe for concurrent
// use on its own; the Runtime guards it with its lock.

// Store maps state names ("$name" variables, form names, page-level field
// names) to values.
type Store struct {
	state    *Object
	pristine map[string]bool
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{state: NewObject(), pristine: map[string]bool{}}
}

// Get returns a value (nil when absent).
func (s *Store) Get(name string) Value { return s.state.Value(name) }

// Lookup returns a value and whether the key is present.
func (s *Store) Lookup(name string) (Value, bool) { return s.state.Get(name) }

// Set stores a value. pristine marks a declared default that a later parse
// may still replace. It reports whether the stored value changed: an equal
// primitive, the same object, or a plain object with the same keys holding
// identical values is no change.
func (s *Store) Set(name string, v Value, pristine bool) bool {
	if pristine {
		s.pristine[name] = true
	} else {
		delete(s.pristine, name)
	}
	existing, had := s.state.Get(name)
	if had && objectIs(existing, v) {
		return false
	}
	if had {
		if a, ok := v.(*Object); ok {
			if b, ok := existing.(*Object); ok && shallowSame(a, b) {
				return false
			}
		}
	}
	s.put(name, v)
	return true
}

func (s *Store) put(name string, v Value) { s.state.Set(name, v) }

// Initialize adopts declared defaults and persisted values (section 5.1).
// Persisted values always apply. A default fills a missing key, or replaces
// a pristine one (a default read from a truncated statement while streaming);
// it never overwrites a user value. Keys are never deleted. It reports
// whether anything changed.
func (s *Store) Initialize(defaults, persisted *Object) bool {
	changed := false
	if persisted != nil {
		for _, k := range persisted.Keys() {
			delete(s.pristine, k)
			v := persisted.Value(k)
			if cur, ok := s.state.Get(k); !ok || !objectIs(cur, v) {
				s.put(k, v)
				changed = true
			}
		}
	}
	if defaults != nil {
		for _, k := range defaults.Keys() {
			v := defaults.Value(k)
			cur, ok := s.state.Get(k)
			switch {
			case !ok:
				s.put(k, v)
				s.pristine[k] = true
				changed = true
			case s.pristine[k] && !objectIs(cur, v):
				s.put(k, v)
				changed = true
			}
		}
	}
	return changed
}

// Snapshot returns a copy of the state as an object.
func (s *Store) Snapshot() *Object { return s.state.Clone() }

// objectIs is Object.is for language values.
func objectIs(a, b Value) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case undefinedType:
		return IsUndefined(b)
	case float64:
		y, ok := b.(float64)
		if !ok {
			return false
		}
		if math.IsNaN(x) {
			return math.IsNaN(y)
		}
		return x == y && math.Signbit(x) == math.Signbit(y)
	case string, bool:
		return a == b
	}
	return sameObject(a, b)
}

func shallowSame(a, b *Object) bool {
	if a.Len() != b.Len() {
		return false
	}
	for _, k := range a.Keys() {
		bv, ok := b.Get(k)
		if !ok || !objectIs(a.Value(k), bv) {
			return false
		}
	}
	return true
}

// unwrapFieldValue unwraps a {value, componentType} form-field wrapper (any
// object with a "value" key). The result may be Undefined.
func unwrapFieldValue(v Value) Value {
	if o, ok := v.(*Object); ok {
		if inner, ok := o.Get("value"); ok {
			return inner
		}
	}
	return v
}
