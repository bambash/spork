package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// unsafeText holds one character of each kind that unsafeRune names, outside
// the range of the control characters that JSON already escapes.
const unsafeText = "\u007f\u009b\u202e\u2066\u200b\ufeff\U000e0041"

func TestWriteJSONEscapes(t *testing.T) {
	value := map[string]any{
		"name" + unsafeText: "Tern" + unsafeText + " 9B é 🦉",
		"list":              []string{"a" + unsafeText},
	}
	var buf bytes.Buffer
	if err := writeJSON(&buf, value); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, r := range out {
		if r != '\n' && unsafeRune(r) {
			t.Fatalf("output holds the raw character %U: %q", r, out)
		}
	}
	// U+E0041 is outside the BMP, so it is a surrogate pair.
	for _, text := range []string{`\u007f`, `\u009b`, `\u202e`, `\u2066`, `\u200b`, `\ufeff`, `\udb40\udc41`} {
		if !strings.Contains(out, text) {
			t.Errorf("output holds no %s: %q", text, out)
		}
	}
	if !strings.Contains(out, "é 🦉") {
		t.Errorf("output lost a letter or an emoji that needs no escape: %q", out)
	}
	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("output does not parse: %v", err)
	}
	var want map[string]any
	data, _ := json.Marshal(value)
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsed value = %v, want %v", got, want)
	}
}

func TestWriteJSONKeepsPlainOutputAsItIs(t *testing.T) {
	var buf bytes.Buffer
	if err := writeJSON(&buf, map[string]string{"name": "Tern 9B é"}); err != nil {
		t.Fatal(err)
	}
	const want = "{\n  \"name\": \"Tern 9B é\"\n}\n"
	if buf.String() != want {
		t.Errorf("output = %q, want %q", buf.String(), want)
	}
}
