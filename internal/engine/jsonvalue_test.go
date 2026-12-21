package engine

import (
	"strings"
	"testing"
	"time"
)

// testJSONSetting is a closed object with one field of each JSON type.
func testJSONSetting() Setting {
	return Setting{Key: "conf", Type: TypeJSON, Group: GroupAdvanced, Help: "A test setting.", JSON: &JSONSpec{
		MaxBytes: 1024, MaxDepth: 1, MaxKeys: 8,
		Fields: []JSONField{
			{Key: "method", Type: JSONChoice, Choices: []string{"mtp", "ngram"}},
			{Key: "count", Type: JSONInt, Min: Known(1.0), Max: Known(16.0)},
			{Key: "ratio", Type: JSONFloat, Min: Known(0.0), Max: Known(1.0)},
			{Key: "on", Type: JSONBool},
			{Key: "name", Type: JSONString, MaxLen: 32},
			{Key: "sizes", Type: JSONIntList, Min: Known(1.0), Max: Known(8192.0), MaxLen: 4},
			{Key: "model", Type: JSONPath},
		},
	}}
}

// testOpenSetting is an open object of depth 3 that denies two keys.
func testOpenSetting(scalars bool) Setting {
	return Setting{Key: "open", Type: TypeJSON, Group: GroupAdvanced, Help: "A test setting.", JSON: &JSONSpec{
		MaxBytes: 4096, MaxDepth: 3, MaxKeys: 64,
		Open: &OpenKeys{KeyPattern: `^[A-Za-z_][A-Za-z0-9_]{0,63}$`, Denied: []string{"auto_map", "trust_remote_code"}, Scalars: scalars},
	}}
}

func checkJSON(t *testing.T, st Setting, text string) error {
	t.Helper()
	return st.Check(String(text))
}

func wantJSONCode(t *testing.T, err error, code Code, key string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted a value that must fail with %s", code)
	}
	if CodeOf(err) != code {
		t.Fatalf("code = %q, want %q (%v)", CodeOf(err), code, err)
	}
	if key != "" && !strings.Contains(err.Error(), key) {
		t.Errorf("message %q does not name %q", err.Error(), key)
	}
}

func TestJSONNotJSON(t *testing.T) {
	err := checkJSON(t, testJSONSetting(), `{"method":`)
	wantJSONCode(t, err, CodeOptionJSONInvalid, "conf")
}

func TestJSONNotObject(t *testing.T) {
	for _, text := range []string{`[1]`, `"x"`, `3`, `null`} {
		err := checkJSON(t, testJSONSetting(), text)
		wantJSONCode(t, err, CodeOptionJSONInvalid, "")
	}
}

func TestJSONOverBytes(t *testing.T) {
	text := `{"name":"` + strings.Repeat("a", 2000) + `"}`
	wantJSONCode(t, checkJSON(t, testJSONSetting(), text), CodeOptionJSONTooLarge, "")
}

func TestJSONTooDeep(t *testing.T) {
	// A value that nests far past the limit must be refused at the limit,
	// with no more than a few tokens read.
	st := testOpenSetting(false)
	st.JSON.MaxBytes = 4096
	text := strings.Repeat(`{"a":`, 2000) + `1` + strings.Repeat(`}`, 2000)
	start := time.Now()
	wantJSONCode(t, checkJSON(t, st, text), CodeOptionJSONTooLarge, "")
	if d := time.Since(start); d > time.Second {
		t.Errorf("refusing a deep value took %v", d)
	}
}

func TestJSONTooDeepClosed(t *testing.T) {
	// The depth check comes first, so a nested object of a flat spec is
	// refused as too deep, whatever its key.
	wantJSONCode(t, checkJSON(t, testJSONSetting(), `{"method":{"x":1}}`), CodeOptionJSONTooLarge, "")
	wantJSONCode(t, checkJSON(t, testJSONSetting(), `{"a":{"b":{"c":1}}}`), CodeOptionJSONTooLarge, "")
}

func TestJSONTooManyKeys(t *testing.T) {
	var b strings.Builder
	b.WriteString("{")
	for i := range 9 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"k` + string(rune('a'+i)) + `":1`)
	}
	b.WriteString("}")
	wantJSONCode(t, checkJSON(t, testJSONSetting(), b.String()), CodeOptionJSONTooLarge, "")
}

func TestJSONLongText(t *testing.T) {
	text := `{"name":"` + strings.Repeat("a", 300) + `"}`
	st := testJSONSetting()
	st.JSON.MaxBytes = 4096
	wantJSONCode(t, checkJSON(t, st, text), CodeOptionJSONTooLarge, "")
}

func TestJSONLongList(t *testing.T) {
	wantJSONCode(t, checkJSON(t, testJSONSetting(), `{"sizes":[1,2,3,4,5]}`), CodeOptionJSONTooLarge, "")
}

func TestJSONDuplicateKey(t *testing.T) {
	wantJSONCode(t, checkJSON(t, testJSONSetting(), `{"count":2,"count":3}`), CodeOptionJSONInvalid, "count")
}

func TestJSONTrailingData(t *testing.T) {
	for _, text := range []string{`{"count":2} {}`, `{"count":2}}`, `{"count":2} x`} {
		wantJSONCode(t, checkJSON(t, testJSONSetting(), text), CodeOptionJSONInvalid, "")
	}
}

func TestJSONClosedUnknownKey(t *testing.T) {
	wantJSONCode(t, checkJSON(t, testJSONSetting(), `{"revision":"x"}`), CodeOptionJSONKeyRefused, "revision")
}

func TestJSONOpenDeniedKeyAtDepth(t *testing.T) {
	wantJSONCode(t, checkJSON(t, testOpenSetting(false), `{"x":{"y":{"auto_map":1}}}`), CodeOptionJSONKeyRefused, "auto_map")
	wantJSONCode(t, checkJSON(t, testOpenSetting(false), `{"x":{"y":{"z":{"w":1}}}}`), CodeOptionJSONTooLarge, "")
	wantJSONCode(t, checkJSON(t, testOpenSetting(false), `{"bad-key":1}`), CodeOptionJSONKeyRefused, "bad-key")
}

func TestJSONOpenAcceptsAnyFittingKey(t *testing.T) {
	if err := checkJSON(t, testOpenSetting(false), `{"rope_scaling":{"factor":2}}`); err != nil {
		t.Errorf("open object refused a fitting key: %v", err)
	}
	wantJSONCode(t, checkJSON(t, testOpenSetting(true), `{"x":{"y":1}}`), CodeOptionJSONInvalid, "x")
	wantJSONCode(t, checkJSON(t, testOpenSetting(true), `{"x":[1]}`), CodeOptionJSONInvalid, "x")
}

func TestJSONTextNoURLOrPath(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{"an address", `{"name":"https://example.invalid/x"}`},
		{"a backslash", `{"name":"a\\b"}`},
		{"a leading slash", `{"name":"/x"}`},
		{"a control character", `{"name":"a\u0001b"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantJSONCode(t, checkJSON(t, testJSONSetting(), tt.text), CodeOptionJSONInvalid, "name")
		})
	}
	open := testOpenSetting(false)
	wantJSONCode(t, checkJSON(t, open, `{"x":"http://a"}`), CodeOptionJSONInvalid, "x")
}

func TestJSONFieldTypes(t *testing.T) {
	tests := []struct {
		name string
		text string
		code Code
	}{
		{"choice in range", `{"method":"mtp"}`, ""},
		{"choice out of range", `{"method":"other"}`, CodeOptionJSONInvalid},
		{"int in range", `{"count":16}`, ""},
		{"int below range", `{"count":0}`, CodeOptionJSONInvalid},
		{"int above range", `{"count":17}`, CodeOptionJSONInvalid},
		{"int with fraction", `{"count":2.5}`, CodeOptionJSONInvalid},
		{"int as text", `{"count":"3"}`, CodeOptionJSONInvalid},
		{"float in range", `{"ratio":0.25}`, ""},
		{"float above range", `{"ratio":1.5}`, CodeOptionJSONInvalid},
		{"bool", `{"on":true}`, ""},
		{"bool as text", `{"on":"yes"}`, CodeOptionJSONInvalid},
		{"text in length", `{"name":"abc"}`, ""},
		{"int list in range", `{"sizes":[1,8192]}`, ""},
		{"int list item above range", `{"sizes":[8193]}`, CodeOptionJSONInvalid},
		{"int list with text", `{"sizes":[1,"x"]}`, CodeOptionJSONInvalid},
		{"path that is relative", `{"model":"models/a"}`, CodeOptionPathRefused},
		{"path that is absolute", `{"model":"/models/a"}`, ""},
		{"null", `{"on":null}`, CodeOptionJSONInvalid},
		{"empty object", `{}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkJSON(t, testJSONSetting(), tt.text)
			if tt.code == "" {
				if err != nil {
					t.Fatalf("refused a fitting value: %v", err)
				}
				return
			}
			wantJSONCode(t, err, tt.code, "")
		})
	}
}

func TestJSONCanonical(t *testing.T) {
	spec := testJSONSetting().JSON
	a, err := spec.Canonical(`{"name":"a", "count" : 2}`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := spec.Canonical("{\n  \"count\": 2.0,\n  \"name\": \"a\"\n}")
	if err != nil {
		t.Fatal(err)
	}
	if a != b || a != `{"count":2,"name":"a"}` {
		t.Errorf("canonical forms differ: %q and %q, want %q", a, b, `{"count":2,"name":"a"}`)
	}
	if !strings.HasPrefix(a, "{") {
		t.Errorf("canonical text %q does not start with a brace", a)
	}
}

func TestJSONCanonicalNumbers(t *testing.T) {
	spec := testOpenSetting(true).JSON
	same := []string{`{"x":1}`, `{"x":1.0}`, `{"x":1e0}`, `{"x":10e-1}`}
	for _, text := range same {
		got, err := spec.Canonical(text)
		if err != nil || got != `{"x":1}` {
			t.Errorf("Canonical(%s) = %q, %v; want {\"x\":1}", text, got, err)
		}
	}
	got, err := spec.Canonical(`{"x":0.5}`)
	if err != nil || got != `{"x":0.5}` {
		t.Errorf("Canonical of 0.5 = %q, %v", got, err)
	}
	if _, err := spec.Canonical(`{"x":9007199254740993}`); CodeOf(err) != CodeOptionJSONInvalid {
		t.Errorf("a whole number above 2^53 gave %v, want refusal", err)
	}
	if _, err := spec.Canonical(`{"x":1e400}`); CodeOf(err) != CodeOptionJSONInvalid {
		t.Errorf("an infinite number gave %v, want refusal", err)
	}
}

func TestJSONSpecValidate(t *testing.T) {
	tests := []struct {
		name string
		spec JSONSpec
	}{
		{"no size", JSONSpec{MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONBool}}}},
		{"size over the ceiling", JSONSpec{MaxBytes: 4097, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONBool}}}},
		{"depth over the ceiling", JSONSpec{MaxBytes: 1, MaxDepth: 5, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONBool}}}},
		{"keys over the ceiling", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 65, Fields: []JSONField{{Key: "a", Type: JSONBool}}}},
		{"no fields and no open keys", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1}},
		{"fields and open keys", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONBool}}, Open: &OpenKeys{KeyPattern: "."}}},
		{"field key not plain", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a b", Type: JSONBool}}}},
		{"field named twice", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONBool}, {Key: "a", Type: JSONBool}}}},
		{"limit on a text", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONString, Min: Known(1.0)}}}},
		{"limits out of order", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONInt, Min: Known(2.0), Max: Known(1.0)}}}},
		{"choice with no choices", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONChoice}}}},
		{"choices on an int", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONInt, Choices: []string{"1"}}}}},
		{"list with no length", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: JSONIntList}}}},
		{"unknown field type", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Fields: []JSONField{{Key: "a", Type: "object"}}}},
		{"open keys with no pattern", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Open: &OpenKeys{}}},
		{"open keys with a bad pattern", JSONSpec{MaxBytes: 1, MaxDepth: 1, MaxKeys: 1, Open: &OpenKeys{KeyPattern: "("}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.spec.Validate(); err == nil {
				t.Error("Validate accepted a bad spec")
			}
		})
	}
	if err := testJSONSetting().JSON.Validate(); err != nil {
		t.Errorf("Validate refused a good spec: %v", err)
	}
}

func TestJSONSettingWithoutBounds(t *testing.T) {
	st := testJSONSetting()
	st.JSON = nil
	if err := st.Check(String("{}")); CodeOf(err) != CodeOptionValueInvalid {
		t.Errorf("a JSON setting with no bounds gave %v", err)
	}
}

func TestSettingCheckPathRefusesWithCode(t *testing.T) {
	st := Setting{Key: "hf-config-path", Type: TypePath, Group: GroupAdvanced, Help: "A model folder."}
	for _, text := range []string{"models/a", "/models/a/", `/models/a/../b`, `\\server\share\a`, `/models/a:stream`, `/models/CON`} {
		wantJSONCode(t, st.Check(String(text)), CodeOptionPathRefused, "hf-config-path")
	}
	if err := st.Check(String("/models/a")); err != nil {
		t.Errorf("a plain path was refused: %v", err)
	}
}

// FuzzJSONCanonical checks that the canonical form is stable: it is a fixed
// point, and it never panics on any input.
func FuzzJSONCanonical(f *testing.F) {
	for _, seed := range []string{
		`{"method":"mtp","count":2}`,
		`{"x":{"y":[1,2.5,"a"]}}`,
		`{"x":1e2,"y":-0}`,
		`{"x":true}`,
		`{`,
		`{"a":{"b":{"c":{"d":1}}}}`,
	} {
		f.Add(seed)
	}
	spec := testOpenSetting(false).JSON
	f.Fuzz(func(t *testing.T, text string) {
		out, err := spec.Canonical(text)
		if err != nil {
			return
		}
		again, err := spec.Canonical(out)
		if err != nil {
			t.Fatalf("the canonical form %q is refused: %v", out, err)
		}
		if again != out {
			t.Fatalf("canonical form is not stable: %q then %q", out, again)
		}
	})
}
