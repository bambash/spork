package main

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// builder turns the Go types of one package into JSON Schema values. A named
// struct or a named string type of that package becomes a component, so that
// the document names it once and refers to it.
type builder struct {
	// typesPath is the import path of the package of the wire types.
	typesPath string
	notes     comments
	// schemas holds the components, by name.
	schemas map[string]map[string]any
}

// newBuilder returns a builder for the wire types at typesPath.
func newBuilder(typesPath string, notes comments) *builder {
	return &builder{typesPath: typesPath, notes: notes, schemas: map[string]map[string]any{}}
}

// typeOf returns the schema of a Go type. A named type of the wire types
// gives a reference to its component.
func (b *builder) typeOf(t reflect.Type) (map[string]any, error) {
	if t == reflect.TypeFor[time.Time]() {
		return map[string]any{"type": "string", "format": "date-time"}, nil
	}
	if t.Kind() == reflect.Pointer {
		return b.typeOf(t.Elem()) // The field decides about null.
	}
	if t.PkgPath() == b.typesPath && t.Name() != "" && (t.Kind() == reflect.Struct || t.Kind() == reflect.String) {
		return b.component(t)
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}, nil
	case reflect.Bool:
		return map[string]any{"type": "boolean"}, nil
	case reflect.Int, reflect.Int32, reflect.Int64:
		return map[string]any{"type": "integer", "format": "int64"}, nil
	case reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer", "minimum": 0}, nil
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}, nil
	case reflect.Interface:
		return map[string]any{}, nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return nil, fmt.Errorf("the type %s has no rule", t)
		}
		items, err := b.typeOf(t.Elem())
		if err != nil {
			return nil, err
		}
		return map[string]any{"type": "array", "items": items}, nil
	case reflect.Map:
		return b.mapOf(t)
	default:
		return nil, fmt.Errorf("the type %s has no rule", t)
	}
}

// component returns the reference to the component of a named type. The
// first visit stores a placeholder before it reads the fields, so a type that
// holds itself ends.
func (b *builder) component(t reflect.Type) (map[string]any, error) {
	name := t.Name()
	ref := map[string]any{"$ref": "#/components/schemas/" + name}
	if _, seen := b.schemas[name]; seen {
		return ref, nil
	}
	b.schemas[name] = map[string]any{}
	var schema map[string]any
	if t.Kind() == reflect.Struct {
		s, err := b.structOf(t)
		if err != nil {
			return nil, err
		}
		schema = s
	} else {
		schema = b.enumOf(t)
	}
	b.schemas[name] = schema
	return ref, nil
}

// structOf returns the schema of a struct. The fields are required in the
// order of the struct, unless they have omitempty or the tag openapi:"optional".
// A request can leave out an optional field, so the description does not
// require it. A field without a json tag is an error, because the name of the
// JSON field is then a guess.
func (b *builder) structOf(t reflect.Type) (map[string]any, error) {
	props := map[string]any{}
	required := []string{}
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Anonymous {
			return nil, fmt.Errorf("the type %s embeds %s: an embedded field has no rule", t, f.Type)
		}
		if !f.IsExported() {
			continue // encoding/json leaves an unexported field out.
		}
		tag, tagged := f.Tag.Lookup("json")
		if tagged && tag == "-" {
			continue
		}
		if !tagged {
			return nil, fmt.Errorf("the field %s of %s has no json tag", f.Name, t)
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		optional, err := markedOptional(f)
		if err != nil {
			return nil, err
		}
		schema, err := b.fieldOf(t, f)
		if err != nil {
			return nil, err
		}
		props[name] = schema
		if !optional && !leftOut(f) {
			required = append(required, name)
		}
	}
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	if d := b.notes.types[t.Name()]; d != "" {
		out["description"] = d
	}
	return out, nil
}

// leftOut reports whether encoding/json leaves the field out when it is empty.
// A nil pointer is then absent, and never null. The option omitzero does the
// same for a field that is zero.
func leftOut(f reflect.StructField) bool {
	_, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
	for _, opt := range strings.Split(opts, ",") {
		if opt == "omitempty" || opt == "omitzero" {
			return true
		}
	}
	return false
}

// fieldOf returns the schema of one field. A pointer can be null, unless the
// field has omitempty: a nil pointer is then absent. A field whose tstype names
// null can be null too, because another program, such as an engine, can send
// it. A slice and a map never are. A field that holds any follows its tstype
// text.
func (b *builder) fieldOf(owner reflect.Type, f reflect.StructField) (map[string]any, error) {
	ts := tsType(f.Tag.Get("tstype"))
	var schema map[string]any
	var err error
	switch {
	case f.Type.Kind() == reflect.Interface:
		schema, err = anyValue(ts)
	case f.Type.Kind() == reflect.Map && f.Type.Elem().Kind() == reflect.Interface && ts != "":
		if strings.HasPrefix(ts, "{") {
			schema, err = anyValue(ts)
		} else {
			err = fmt.Errorf("tstype %q has no rule for a map", ts)
		}
	default:
		schema, err = b.typeOf(f.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("the field %s of %s: %w", f.Name, owner, err)
	}
	base := f.Type
	for base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	holdsNull := strings.Contains(ts, "| null")
	nullable := (holdsNull || (f.Type.Kind() == reflect.Pointer && !leftOut(f))) &&
		base.Kind() != reflect.Slice && base.Kind() != reflect.Map && base.Kind() != reflect.Interface
	if nullable {
		schema = nullableOf(schema)
	}
	if d := b.notes.fields[owner.Name()+"."+f.Name]; d != "" {
		schema["description"] = d
	}
	return schema, nil
}

// markedOptional reports whether a field carries the tag openapi:"optional",
// which says that a request can leave the field out. Any other value of the
// tag is an error, so that a misspelled marker is not ignored.
func markedOptional(f reflect.StructField) (bool, error) {
	switch value := f.Tag.Get("openapi"); value {
	case "":
		return false, nil
	case "optional":
		return true, nil
	default:
		return false, fmt.Errorf("the field %s has the openapi tag %q, which has no rule", f.Name, value)
	}
}

// tsType is the text of a tstype tag without its ",required" flag. The JSON
// Schema takes that from the omitempty option of the json tag instead.
func tsType(tag string) string {
	return strings.TrimSpace(strings.TrimSuffix(tag, ",required"))
}

// anyValue returns the schema of a value of type any, from its tstype text.
// The texts that the API uses have a rule. Any other text is an error, so
// that a new text gets a rule on purpose.
func anyValue(ts string) (map[string]any, error) {
	switch ts {
	case "":
		return map[string]any{}, nil
	case "string | number | boolean":
		return map[string]any{"type": []string{"string", "number", "boolean"}}, nil
	case "string | number | boolean | null":
		return map[string]any{"type": []string{"string", "number", "boolean", "null"}}, nil
	case "{ [key: string]: string | number | boolean }":
		return map[string]any{
			"type":                 "object",
			"additionalProperties": map[string]any{"type": []string{"string", "number", "boolean"}},
		}, nil
	}
	return nil, fmt.Errorf("tstype %q has no rule", ts)
}

// nullableOf adds null to a schema. A reference becomes an anyOf with null, and
// a type gets "null" beside it. A schema without a type accepts null already.
func nullableOf(schema map[string]any) map[string]any {
	if ref, ok := schema["$ref"]; ok {
		out := map[string]any{"anyOf": []any{map[string]any{"$ref": ref}, map[string]any{"type": "null"}}}
		for k, v := range schema {
			if k != "$ref" {
				out[k] = v
			}
		}
		return out
	}
	switch typ := schema["type"].(type) {
	case string:
		schema["type"] = []string{typ, "null"}
	case []string:
		if !slices.Contains(typ, "null") {
			schema["type"] = append(slices.Clone(typ), "null")
		}
	}
	return schema
}

// enumOf returns the schema of a named string type. Its typed constants make
// the enum, in source order.
func (b *builder) enumOf(t reflect.Type) map[string]any {
	out := map[string]any{"type": "string"}
	if d := b.notes.types[t.Name()]; d != "" {
		out["description"] = d
	}
	if values := b.notes.values[t.Name()]; len(values) > 0 {
		out["enum"] = values
	}
	return out
}

// mapOf returns the schema of a map with string keys. A named key type also
// gives the names of the keys.
func (b *builder) mapOf(t reflect.Type) (map[string]any, error) {
	if t.Key().Kind() != reflect.String {
		return nil, fmt.Errorf("the type %s has no rule: its keys are not strings", t)
	}
	value, err := b.typeOf(t.Elem())
	if err != nil {
		return nil, err
	}
	out := map[string]any{"type": "object", "additionalProperties": value}
	if t.Key() != reflect.TypeFor[string]() {
		keys, err := b.typeOf(t.Key())
		if err != nil {
			return nil, err
		}
		out["propertyNames"] = keys
	}
	return out, nil
}
