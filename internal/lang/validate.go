package lang

import (
	"strings"
)

// Port of parser/validation.ts: checking materialized values against the
// library's JSON Schema with the recovery rules of language.md section 8.

type vstatus uint8

const (
	vSame    vstatus = iota // the value is valid as it is
	vChanged                // a cleaned copy is returned
	vInvalid                // the value is invalid (already reported)
)

type invalidResolution uint8

const (
	useDefault invalidResolution = iota
	omitValue
	stillInvalid
)

// resolveInvalid is the edge rule: an invalid value takes the schema default
// if any; otherwise a required edge stays invalid (the parent is invalid
// too) and an optional one is omitted.
func resolveInvalid(required bool, def Value, hasDef bool) (Value, invalidResolution) {
	if hasDef {
		return def, useDefault
	}
	if required {
		return nil, stillInvalid
	}
	return nil, omitValue
}

// scalarInfo is a schema leaf's scalar type or enum.
type scalarInfo struct {
	expectedType string // "string" | "number" | "boolean" | ""
	enumValues   []Value
	hasEnum      bool
}

func getScalarTypeInfo(s *Object) scalarInfo {
	if e, ok := s.Value("enum").([]Value); ok {
		return scalarInfo{enumValues: e, hasEnum: true}
	}
	if c, ok := s.Get("const"); ok {
		return scalarInfo{enumValues: []Value{c}, hasEnum: true}
	}
	switch s.Value("type") {
	case "string":
		return scalarInfo{expectedType: "string"}
	case "number", "integer":
		return scalarInfo{expectedType: "number"}
	case "boolean":
		return scalarInfo{expectedType: "boolean"}
	}
	return scalarInfo{}
}

// typeFromSchema is the type a signature prints for a param.
func typeFromSchema(schema Value) string {
	p, ok := schema.(*Object)
	if !ok {
		return ""
	}
	if ref := refName(p); ref != "" {
		return ref
	}
	leaf := getScalarTypeInfo(p)
	if leaf.hasEnum {
		parts := make([]string, len(leaf.enumValues))
		for i, v := range leaf.enumValues {
			parts[i] = JSONString(v)
		}
		return strings.Join(parts, "|")
	}
	if leaf.expectedType != "" {
		return leaf.expectedType
	}
	if t, ok := p.Value("type").(string); ok {
		return t
	}
	return ""
}

// buildParamsSignature builds `Header(title*: string, variant: "a"|"b")`.
func buildParamsSignature(component string, params []ParamDef) string {
	parts := make([]string, len(params))
	for i, p := range params {
		marked := p.Name
		if p.Required {
			marked += "*"
		}
		if t := typeFromSchema(p.Schema); t != "" {
			marked += ": " + t
		}
		parts[i] = marked
	}
	return component + "(" + strings.Join(parts, ", ") + ")"
}

// refName is `{ $ref: "#/$defs/Name" }` → "Name".
func refName(s *Object) string {
	ref, ok := s.Value("$ref").(string)
	if !ok {
		return ""
	}
	if i := strings.LastIndexByte(ref, '/'); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

func isCompositeSchema(s *Object) bool {
	return s.Has("$ref") || s.Has("anyOf") || s.Has("oneOf") || s.Has("allOf")
}

func checkTypeMismatch(value Value, info scalarInfo) (expected, actual string, bad bool) {
	actualType := typeOf(value)
	if info.hasEnum {
		if actualType != "string" && actualType != "number" && actualType != "boolean" {
			return "", "", false
		}
		for _, e := range info.enumValues {
			if sameValueZero(e, value) {
				return "", "", false
			}
		}
		parts := make([]string, len(info.enumValues))
		for i, v := range info.enumValues {
			parts[i] = JSONString(v)
		}
		return "one of [" + strings.Join(parts, ", ") + "]", JSONString(value), true
	}
	if info.expectedType != "" && info.expectedType != actualType {
		return info.expectedType, jsType(value), true
	}
	return "", "", false
}

// slotRefNames are the $ref names a slot allows: one for $ref, several for anyOf/oneOf.
func slotRefNames(s *Object) []string {
	opts, ok := s.Value("anyOf").([]Value)
	if !ok {
		opts, ok = s.Value("oneOf").([]Value)
	}
	if !ok {
		return []string{refName(s)}
	}
	out := make([]string, len(opts))
	for i, o := range opts {
		if oo, ok := o.(*Object); ok {
			out[i] = refName(oo)
		}
	}
	return out
}

// isOnlyComponentSlot is true when every option of the slot is a $ref to a component.
func (c *matCtx) isOnlyComponentSlot(s *Object) bool {
	names := slotRefNames(s)
	if len(names) == 0 || c.cat == nil {
		return false
	}
	for _, n := range names {
		if n == "" {
			return false
		}
		if _, ok := c.cat.catalog[n]; !ok {
			return false
		}
	}
	return true
}

// validateElementPosition: a component in a data slot (a plain type, enum or
// const) is a type-mismatch; slots that admit components are not checked here.
func (c *matCtx) validateElementPosition(el *Element, s *Object, component, path string) bool {
	if isCompositeSchema(s) {
		return false
	}
	t, isStr := s.Value("type").(string)
	_, isEnum := s.Value("enum").([]Value)
	if isStr || isEnum || s.Has("const") {
		expected := "a literal value"
		if isStr {
			expected = t
		}
		c.push(component, path, issue{code: CodeTypeMismatch, expected: expected, actual: `component "` + el.Type + `"`})
		return true
	}
	return false
}

// validateSchemaValue checks a materialized value against a schema fragment.
// Objects and arrays descend recursively (nested errors carry JSON-pointer
// paths), leaves check type and enum, and component elements get a position
// check only. Invalid children follow the edge rule; array items are pruned.
// It never mutates: it returns the value itself, a cleaned copy, or invalid.
func (c *matCtx) validateSchemaValue(value, schema Value, component, path string) (Value, vstatus) {
	s, ok := schema.(*Object)
	if !ok || orNil(value) == nil {
		return value, vSame
	}
	switch v := value.(type) {
	case *Node:
		// Runtime expressions resolve later.
		return value, vSame
	case *Element:
		if c.validateElementPosition(v, s, component, path) {
			return nil, vInvalid
		}
		return value, vSame
	}
	if isCompositeSchema(s) {
		if !c.isOnlyComponentSlot(s) {
			return value, vSame
		}
		actual := typeOf(value)
		switch value.(type) {
		case []Value:
			actual = "array"
		case *Object:
			actual = "plain object"
		}
		c.push(component, path, issue{code: CodeTypeMismatch, expected: strings.Join(slotRefNames(s), " | "), actual: actual})
		return nil, vInvalid
	}
	switch s.Value("type") {
	case "object":
		return c.validateObjectValue(value, s, component, path)
	case "array":
		return c.validateArrayValue(value, s, component, path)
	}
	if c.validateLeafValue(value, s, component, path) {
		return nil, vInvalid
	}
	return value, vSame
}

func (c *matCtx) validateObjectValue(value Value, s *Object, component, path string) (Value, vstatus) {
	obj, ok := value.(*Object)
	if !ok {
		if _, isArr := value.([]Value); isArr || typeOf(value) != "object" {
			c.push(component, path, issue{code: CodeTypeMismatch, expected: "object", actual: jsType(value)})
			return nil, vInvalid
		}
		// Actions and bindings are objects too; they have no keys to check.
		return value, vSame
	}
	props, _ := s.Value("properties").(*Object)
	required := map[string]bool{}
	var requiredList []string
	if req, ok := s.Value("required").([]Value); ok {
		for _, r := range req {
			if k, ok := r.(string); ok {
				required[k] = true
				requiredList = append(requiredList, k)
			}
		}
	}
	var out *Object
	cow := func() *Object {
		if out == nil {
			out = obj.Clone()
		}
		return out
	}
	invalid := false
	// Structural checks are streaming-sensitive: only on complete input.
	if !c.partial {
		for _, key := range requiredList {
			v, present := obj.Get(key)
			if !present || orNil(v) == nil {
				if dv, ok := schemaDefault(props.Value(key)); ok {
					cow().Set(key, dv)
					continue
				}
				code := CodeMissingRequired
				if present {
					code = CodeNullRequired
				}
				c.push(component, path+"/"+key, issue{code: code})
				invalid = true
			}
		}
	}
	for _, key := range props.Keys() {
		cur, present := obj.Get(key)
		if !present {
			continue
		}
		sub := props.Value(key)
		next, st := c.validateSchemaValue(cur, sub, component, path+"/"+key)
		if st == vInvalid {
			dv, hasDef := schemaDefault(sub)
			nv, res := resolveInvalid(required[key], dv, hasDef)
			switch res {
			case stillInvalid:
				invalid = true
				continue
			case omitValue:
				cow().Delete(key)
				continue
			default:
				cow().Set(key, nv)
				continue
			}
		}
		if st == vSame {
			continue
		}
		cow().Set(key, next)
	}
	if invalid {
		return nil, vInvalid
	}
	if out != nil {
		return out, vChanged
	}
	return obj, vSame
}

func (c *matCtx) validateArrayValue(value Value, s *Object, component, path string) (Value, vstatus) {
	arr, ok := value.([]Value)
	if !ok {
		c.push(component, path, issue{code: CodeTypeMismatch, expected: "array", actual: jsType(value)})
		return nil, vInvalid
	}
	items, ok := s.Value("items").(*Object)
	if !ok {
		return value, vSame
	}
	var out []Value
	copied := false
	for i, item := range arr {
		next, st := c.validateSchemaValue(item, items, component, path+"/"+itoa(i))
		if st != vSame && !copied {
			out = append([]Value{}, arr[:i]...)
			copied = true
		}
		if copied && st != vInvalid {
			out = append(out, next)
		}
	}
	if copied {
		return out, vChanged
	}
	return value, vSame
}

// validateLeafValue checks a scalar or enum leaf. Enum membership waits for
// the stream to end; scalar type checks run while streaming (section 8.2).
func (c *matCtx) validateLeafValue(value Value, s *Object, component, path string) bool {
	leaf := getScalarTypeInfo(s)
	if leaf.expectedType == "" && !leaf.hasEnum {
		return false
	}
	if leaf.hasEnum && c.partial {
		return false
	}
	if expected, actual, bad := checkTypeMismatch(value, leaf); bad {
		c.push(component, path, issue{code: CodeTypeMismatch, expected: expected, actual: actual})
		return true
	}
	return false
}

func itoa(i int) string { return FormatNumber(float64(i)) }
