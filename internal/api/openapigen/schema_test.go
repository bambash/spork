package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The types below live in this package. The builder is given this package as
// the package of the wire types, which is what a test of the rules needs.

// sampleBox has a field that is left out, and one that can be left out.
type sampleBox struct {
	Name   string `json:"name"`
	Count  int    `json:"count,omitempty"`
	Hidden string `json:"-"`
}

// sampleLink holds its own type, and a pointer that can be left out. A nil
// Note is absent, so it is not null. A Word has a tstype that names null, so
// it can be null.
type sampleLink struct {
	Next *sampleLink `json:"next"`
	Note *string     `json:"note,omitempty"`
	Word *string     `json:"word,omitempty" tstype:"string | null"`
}

// sampleZero has a pointer that the option omitzero leaves out when it is nil.
type sampleZero struct {
	Score *int `json:"score,omitzero"`
}

// sampleKey is a named string that names the keys of a map.
type sampleKey string

// sampleStamps holds a time, and a map with a named key.
type sampleStamps struct {
	At     time.Time            `json:"at"`
	Labels map[sampleKey]int    `json:"labels"`
	Items  []sampleBox          `json:"items"`
	Extra  map[string]sampleBox `json:"extra,omitempty"`
}

// sampleState is a named string with typed constants, given to the builder
// as notes in the table below.
type sampleState string

// sampleAny holds each text of a tstype that the API uses.
type sampleAny struct {
	Plain    any            `json:"plain" tstype:"string | number | boolean,required"`
	Nullable any            `json:"nullable,omitempty" tstype:"string | number | boolean | null"`
	Object   map[string]any `json:"object" tstype:"{ [key: string]: string | number | boolean },required"`
	Free     any            `json:"free"`
	FreeMap  map[string]any `json:"free_map"`
}

// sampleBadAny has a tstype with no rule.
type sampleBadAny struct {
	Bad any `json:"bad" tstype:"Thing"`
}

// sampleBytes has a byte slice, which has no rule.
type sampleBytes struct {
	Data []byte `json:"data"`
}

// sampleUntagged has a field with no json tag.
type sampleUntagged struct {
	Name string
}

// sampleRequest has a field that a request can leave out, marked as optional.
type sampleRequest struct {
	Set  bool   `json:"set" openapi:"optional"`
	Name string `json:"name"`
}

// sampleBadMark has an openapi tag with no rule.
type sampleBadMark struct {
	Flag bool `json:"flag" openapi:"maybe"`
}

// sampleEmbedding embeds another struct, which has no rule.
type sampleEmbedding struct {
	sampleBox
	Extra int `json:"extra"`
}

// describe returns the schema of the type of v. A reference gives the
// component that it names, so the test sees the structure of the type.
func describe(v any, notes comments) (map[string]any, error) {
	typ := reflect.TypeOf(v)
	b := newBuilder(typ.PkgPath(), notes)
	schema, err := b.typeOf(typ)
	if err != nil {
		return nil, err
	}
	if ref, ok := schema["$ref"].(string); ok {
		return b.schemas[strings.TrimPrefix(ref, "#/components/schemas/")], nil
	}
	return schema, nil
}

// normalize returns a schema as the JSON values of its text, so that the
// order of the keys and the kind of a list do not matter.
func normalize(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal the schema: %v", err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal the schema: %v", err)
	}
	return out
}

func TestSchemaRules(t *testing.T) {
	tests := []struct {
		name  string
		value any
		notes comments
		want  string
	}{
		{
			name:  "a struct with a skipped field and an optional one",
			value: sampleBox{},
			notes: comments{
				types:  map[string]string{"sampleBox": "A box with a name."},
				fields: map[string]string{"sampleBox.Name": "The name."},
			},
			want: `{"type":"object","description":"A box with a name.",
				"properties":{"name":{"type":"string","description":"The name."},
				"count":{"type":"integer","format":"int64"}},"required":["name"]}`,
		},
		{
			name:  "a type that holds itself, and a pointer that can be left out",
			value: sampleLink{},
			want: `{"type":"object","properties":{
				"next":{"anyOf":[{"$ref":"#/components/schemas/sampleLink"},{"type":"null"}]},
				"note":{"type":"string"},
				"word":{"type":["string","null"]}},"required":["next"]}`,
		},
		{
			name:  "a pointer that omitzero leaves out is optional and not null",
			value: sampleZero{},
			want:  `{"type":"object","properties":{"score":{"type":"integer","format":"int64"}}}`,
		},
		{
			name:  "a time, a map with a named key, a slice and a map of structs",
			value: sampleStamps{},
			want: `{"type":"object","properties":{
				"at":{"type":"string","format":"date-time"},
				"labels":{"type":"object","additionalProperties":{"type":"integer","format":"int64"},
					"propertyNames":{"$ref":"#/components/schemas/sampleKey"}},
				"items":{"type":"array","items":{"$ref":"#/components/schemas/sampleBox"}},
				"extra":{"type":"object","additionalProperties":{"$ref":"#/components/schemas/sampleBox"}}},
				"required":["at","labels","items"]}`,
		},
		{
			name:  "a field that a request can leave out is not required",
			value: sampleRequest{},
			want:  `{"type":"object","properties":{"set":{"type":"boolean"},"name":{"type":"string"}},"required":["name"]}`,
		},
		{
			name:  "a named string with typed constants is an enum",
			value: sampleState(""),
			notes: comments{values: map[string][]string{"sampleState": {"ready", "busy"}}},
			want:  `{"type":"string","enum":["ready","busy"]}`,
		},
		{
			name:  "each any text of the API",
			value: sampleAny{},
			want: `{"type":"object","properties":{
				"plain":{"type":["string","number","boolean"]},
				"nullable":{"type":["string","number","boolean","null"]},
				"object":{"type":"object","additionalProperties":{"type":["string","number","boolean"]}},
				"free":{},
				"free_map":{"type":"object","additionalProperties":{}}},
				"required":["plain","object","free","free_map"]}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := describe(tc.value, tc.notes)
			if err != nil {
				t.Fatalf("describe: %v", err)
			}
			var want any
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatalf("the test wants bad JSON: %v", err)
			}
			if gotValue := normalize(t, got); !reflect.DeepEqual(gotValue, want) {
				data, _ := json.Marshal(gotValue)
				t.Errorf("schema = %s\nwant    %s", data, tc.want)
			}
		})
	}
}

func TestSchemaErrors(t *testing.T) {
	tests := []struct {
		name     string
		value    any
		wantText string
	}{
		{"an unknown tstype", sampleBadAny{}, "Bad"},
		{"a byte slice", sampleBytes{}, "Data"},
		{"a field with no json tag", sampleUntagged{}, "Name"},
		{"an embedded field", sampleEmbedding{}, "sampleEmbedding"},
		{"an openapi tag with no rule", sampleBadMark{}, "Flag"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := describe(tc.value, comments{})
			if err == nil {
				t.Fatal("the builder gave a schema, and it should have refused the type")
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("the error %q does not name %q", err, tc.wantText)
			}
		})
	}
}
