package main

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
)

// apitypesDir is the folder of the wire types, relative to this package.
const apitypesDir = "../apitypes"

// mustBuild returns the description, or stops the test.
func mustBuild(t *testing.T) []byte {
	t.Helper()
	data, err := build(apitypesDir)
	if err != nil {
		t.Fatalf("build the description: %v", err)
	}
	return data
}

// decodeDocument returns the description as a generic JSON object.
func decodeDocument(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("the description is not JSON: %v", err)
	}
	return doc
}

// asObject returns v as a JSON object, or stops the test.
func asObject(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("the value is a %T, not a JSON object", v)
	}
	return m
}

// resolves reports whether a local reference finds its target in the
// description.
func resolves(doc map[string]any, ref string) bool {
	var node any = doc
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		m, ok := node.(map[string]any)
		if !ok {
			return false
		}
		next, found := m[part]
		if !found {
			return false
		}
		node = next
	}
	return true
}

// collectRefs appends every $ref value of the description.
func collectRefs(v any, out *[]string) {
	switch node := v.(type) {
	case map[string]any:
		for key, value := range node {
			if ref, ok := value.(string); ok && key == "$ref" {
				*out = append(*out, ref)
				continue
			}
			collectRefs(value, out)
		}
	case []any:
		for _, value := range node {
			collectRefs(value, out)
		}
	}
}

// TestTheCheckedInFileIsFresh holds internal/api/openapi.json to the description
// that the code makes now. A change of a route, a record or a type shows here.
func TestTheCheckedInFileIsFresh(t *testing.T) {
	got := mustBuild(t)
	want, err := os.ReadFile("../openapi.json")
	if err != nil {
		t.Fatalf("read the checked-in description: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Error("internal/api/openapi.json is stale: run go generate ./internal/api/... and commit the file")
	}
}

func TestBuildIsStable(t *testing.T) {
	first := mustBuild(t)
	second := mustBuild(t)
	if !bytes.Equal(first, second) {
		t.Error("two builds of the description give other bytes")
	}
}

func TestReferencesResolve(t *testing.T) {
	doc := decodeDocument(t, mustBuild(t))
	var refs []string
	collectRefs(doc, &refs)
	if len(refs) == 0 {
		t.Fatal("the description has no reference, so the check proves nothing")
	}
	for _, ref := range refs {
		if !resolves(doc, ref) {
			t.Errorf("the reference %s has no target in the description", ref)
		}
	}
}

// TestALogoutBodyDoesNotRequireAll checks the body of POST /api/v1/auth/logout.
// The route takes the body {} and answers 204, so the field all can be left out.
func TestALogoutBodyDoesNotRequireAll(t *testing.T) {
	doc := decodeDocument(t, mustBuild(t))
	schemas := asObject(t, asObject(t, doc["components"])["schemas"])
	logout := asObject(t, schemas["LogoutRequest"])
	if _, ok := asObject(t, logout["properties"])["all"]; !ok {
		t.Fatal("LogoutRequest has no property all")
	}
	if required, _ := logout["required"].([]any); len(required) != 0 {
		t.Errorf("LogoutRequest requires %v, but the body {} is accepted", required)
	}
}

// TestTheChatRouteAnswersItsGatewayErrors holds the chat route to the shape of
// the gateway: the default answer, every listed error status (503 included),
// and the error event of a stream.
func TestTheChatRouteAnswersItsGatewayErrors(t *testing.T) {
	doc := decodeDocument(t, mustBuild(t))
	schemas := asObject(t, asObject(t, doc["components"])["schemas"])
	gateway := asObject(t, schemas["GatewayError"])
	if required, _ := gateway["required"].([]any); len(required) != 1 || required[0] != "error" {
		t.Errorf("GatewayError requires %v, want error", required)
	}
	paths := asObject(t, doc["paths"])
	post := asObject(t, asObject(t, paths["/api/v1/chat/completions"])["post"])
	responses := asObject(t, post["responses"])
	ref := func(v any) string { return asObject(t, v)["$ref"].(string) }
	if got := ref(asObject(t, asObject(t, asObject(t, responses["default"])["content"])["application/json"])["schema"]); got != "#/components/schemas/GatewayError" {
		t.Errorf("the default answer of chat is %s, want GatewayError", got)
	}
	for _, status := range []string{"500", "503"} {
		schema := asObject(t, asObject(t, asObject(t, responses[status])["content"])["application/json"])["schema"]
		anyOf, _ := asObject(t, schema)["anyOf"].([]any)
		found := false
		for _, alt := range anyOf {
			if asObject(t, alt)["$ref"] == "#/components/schemas/GatewayError" {
				found = true
			}
		}
		if len(anyOf) != 2 || !found {
			t.Errorf("the status %s of chat is %v, want the control body or the gateway body", status, schema)
		}
	}
	stream := asObject(t, asObject(t, asObject(t, responses["200"])["content"])["text/event-stream"])
	events, _ := asObject(t, stream["x-spork-event-schema"])["anyOf"].([]any)
	if len(events) != 2 || ref(events[0]) != "#/components/schemas/ChatChunk" || ref(events[1]) != "#/components/schemas/GatewayError" {
		t.Errorf("the stream of chat has the events %v, want ChatChunk or the gateway error", events)
	}
}

func TestPathParametersAreDeclared(t *testing.T) {
	doc := decodeDocument(t, mustBuild(t))
	for path, item := range asObject(t, doc["paths"]) {
		for method, raw := range asObject(t, item) {
			declared := map[string]bool{}
			params, _ := asObject(t, raw)["parameters"].([]any)
			for _, p := range params {
				param := asObject(t, p)
				if param["in"] == "path" {
					declared[param["name"].(string)] = true
				}
			}
			for _, m := range pathParam.FindAllStringSubmatch(path, -1) {
				if !declared[m[1]] {
					t.Errorf("%s %s has the path parameter {%s} with no declaration", method, path, m[1])
				}
			}
		}
	}
}

// TestOnlyTheseOptionalFieldsCanBeNull holds the optional fields that accept
// null to the five that can hold it. A pointer with omitempty is left out
// when it is nil, so it is never null. The two chat fields keep null because
// an engine writes them. The three fields of a request keep it because the
// request sends null to clear the value.
func TestOnlyTheseOptionalFieldsCanBeNull(t *testing.T) {
	doc := decodeDocument(t, mustBuild(t))
	schemas := asObject(t, asObject(t, doc["components"])["schemas"])
	var got []string
	for name, raw := range schemas {
		schema := asObject(t, raw)
		required, _ := schema["required"].([]any)
		isRequired := map[string]bool{}
		for _, r := range required {
			isRequired[r.(string)] = true
		}
		props, _ := schema["properties"].(map[string]any)
		for prop, v := range props {
			if isRequired[prop] || !acceptsNull(asObject(t, v)) {
				continue
			}
			got = append(got, name+"."+prop)
		}
	}
	sort.Strings(got)
	want := []string{
		"ChatChunk.usage",
		"ChatDelta.content",
		"ModelFactsRequest.max_output_tokens",
		"ModelFactsRequest.reasoning",
		"ModelFactsRequest.vision",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the optional fields that accept null are\n%v\nwant\n%v", got, want)
	}
}

// acceptsNull reports whether a schema accepts null: a type list with "null",
// or an anyOf with the schema {"type":"null"}.
func acceptsNull(schema map[string]any) bool {
	switch typ := schema["type"].(type) {
	case string:
		if typ == "null" {
			return true
		}
	case []any:
		if slices.Contains(typ, any("null")) {
			return true
		}
	}
	alts, _ := schema["anyOf"].([]any)
	for _, alt := range alts {
		if m, ok := alt.(map[string]any); ok && m["type"] == "null" {
			return true
		}
	}
	return false
}
