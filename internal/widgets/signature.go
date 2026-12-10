package widgets

import (
	"strings"

	"github.com/mambocab/htmx-oui/internal/lang"
)

// Signature builds a component's prompt signature, `Name(a: T, b?: U)`, from its props JSON
// Schema, the way lang-core's schemaSignature builds it from the zod schema the JSON Schema was
// generated from (signature.ts resolveTypeAnnotation / buildSignature). bindable names the props
// to print as `$binding<T>` (upstream's reactive() marker, which JSON Schema does not carry).
//
// It reproduces every signature of both upstream libraries from their JSON Schemas (see
// TestSignatureMatchesUpstream), so it can rebuild a parent whose content slot gained a
// widget.
func Signature(name string, props *lang.Object, bindable map[string]bool) string {
	properties, _ := props.Value("properties").(*lang.Object)
	required := requiredSet(props)
	params := make([]string, 0, properties.Len())
	for _, key := range properties.Keys() {
		schema := properties.Value(key)
		opt := !required[key] || hasDefault(schema)
		typ := typeAnnotation(schema)
		if bindable[key] {
			typ = "$binding<" + typ + ">"
		}
		if opt {
			params = append(params, key+"?: "+typ)
		} else {
			params = append(params, key+": "+typ)
		}
	}
	return name + "(" + strings.Join(params, ", ") + ")"
}

func requiredSet(o *lang.Object) map[string]bool {
	out := map[string]bool{}
	if req, ok := o.Value("required").([]lang.Value); ok {
		for _, r := range req {
			if s, ok := r.(string); ok {
				out[s] = true
			}
		}
	}
	return out
}

// hasDefault: zod's .default() makes a field optional in the signature even though
// toJSONSchema lists it as required.
func hasDefault(schema lang.Value) bool {
	o, ok := schema.(*lang.Object)
	return ok && o.Has("default")
}

// refName returns X for {"$ref": "#/$defs/X"}.
func refName(schema lang.Value) (string, bool) {
	o, ok := schema.(*lang.Object)
	if !ok {
		return "", false
	}
	ref, ok := o.Value("$ref").(string)
	if !ok {
		return "", false
	}
	return strings.TrimPrefix(ref, "#/$defs/"), true
}

// unwrapNullable mirrors unwrap() for z.nullable, which toJSONSchema writes as
// anyOf [inner, {type: "null"}].
func unwrapNullable(schema lang.Value) lang.Value {
	o, ok := schema.(*lang.Object)
	if !ok {
		return schema
	}
	opts, ok := o.Value("anyOf").([]lang.Value)
	if !ok || len(opts) != 2 {
		return schema
	}
	for i, opt := range opts {
		if t, ok := opt.(*lang.Object); ok && t.Len() == 1 && t.Value("type") == "null" {
			return opts[1-i]
		}
	}
	return schema
}

func isUnion(schema lang.Value) bool {
	o, ok := unwrapNullable(schema).(*lang.Object)
	if !ok {
		return false
	}
	if len(typeList(o)) > 1 {
		return true
	}
	_, any := o.Value("anyOf").([]lang.Value)
	_, one := o.Value("oneOf").([]lang.Value)
	return any || one
}

// typeAnnotation mirrors resolveBaseType on the JSON Schema of a zod type.
func typeAnnotation(schema lang.Value) string {
	schema = unwrapNullable(schema)
	if name, ok := refName(schema); ok {
		return name
	}
	o, ok := schema.(*lang.Object)
	if !ok {
		return "any"
	}
	opts, ok := o.Value("anyOf").([]lang.Value)
	if !ok {
		opts, ok = o.Value("oneOf").([]lang.Value)
	}
	if ok {
		names := make([]string, 0, len(opts))
		for _, opt := range opts {
			names = append(names, typeAnnotation(opt))
		}
		if len(names) > 0 {
			return strings.Join(names, " | ")
		}
	}
	if c, ok := o.Get("const"); ok {
		if s, ok := c.(string); ok {
			return `"` + s + `"`
		}
		return lang.JSONString(c)
	}
	if enum, ok := o.Value("enum").([]lang.Value); ok {
		parts := make([]string, 0, len(enum))
		for _, v := range enum {
			if s, ok := v.(string); ok {
				parts = append(parts, `"`+s+`"`)
			} else {
				parts = append(parts, lang.JSONString(v))
			}
		}
		return strings.Join(parts, " | ")
	}
	if types := typeList(o); len(types) > 1 {
		// z.union of primitives: toJSONSchema writes {type: ["number", "string"]}.
		parts := make([]string, len(types))
		for i, t := range types {
			parts[i] = typeAnnotation(lang.ObjectOf("type", t))
		}
		return strings.Join(parts, " | ")
	} else if len(types) == 1 {
		o = o.Clone()
		o.Set("type", types[0])
	}
	switch o.Value("type") {
	case "array":
		items := o.Value("items")
		inner := typeAnnotation(items)
		if isUnion(items) {
			return "(" + inner + ")[]"
		}
		return inner + "[]"
	case "string":
		return "string"
	case "number", "integer":
		return "number"
	case "boolean":
		return "boolean"
	case "object":
		if props, ok := o.Value("properties").(*lang.Object); ok {
			req := requiredSet(o)
			fields := make([]string, 0, props.Len())
			for _, k := range props.Keys() {
				opt := ""
				if !req[k] || hasDefault(props.Value(k)) {
					opt = "?"
				}
				fields = append(fields, k+opt+": "+typeAnnotation(props.Value(k)))
			}
			return "{" + strings.Join(fields, ", ") + "}"
		}
		if ap, ok := o.Value("additionalProperties").(*lang.Object); ok {
			key := "string"
			if pn, ok := o.Value("propertyNames").(*lang.Object); ok {
				key = typeAnnotation(pn)
			}
			return "Record<" + key + ", " + typeAnnotation(ap) + ">"
		}
	}
	return "any"
}

// typeList returns the non-null members of a {type: [...]} array (z.nullable / z.union of
// primitives), or nil when type is not an array.
func typeList(o *lang.Object) []string {
	arr, ok := o.Value("type").([]lang.Value)
	if !ok {
		return nil
	}
	out := []string{}
	for _, t := range arr {
		if s, ok := t.(string); ok && s != "null" {
			out = append(out, s)
		}
	}
	return out
}
