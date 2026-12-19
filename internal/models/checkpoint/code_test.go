package checkpoint

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

// escapeAll writes every byte of an ASCII text as a \u escape, so the text
// in the file is six times as long as the string that a loader reads.
func escapeAll(s string) string {
	var out strings.Builder
	for _, c := range []byte(s) {
		fmt.Fprintf(&out, `\u%04x`, c)
	}
	return out.String()
}

// An auto_map with a member means code of the checkpoint, whatever the reader
// can keep of the member. A loader reads the same bytes without the limits of
// this reader.
func TestAutoMapMeansCustomCode(t *testing.T) {
	const class = "modeling_heron.HeronModel"
	long := strings.Repeat("c", maxTextBytes+1)
	atLimit := strings.Repeat("c", maxTextBytes)
	tests := []struct {
		name     string
		autoMap  string
		required bool
		want     map[string]string
	}{
		{"a class", `{"AutoModel": "` + class + `"}`, true, map[string]string{"AutoModel": class}},
		{"a long value", `{"AutoModel": "` + long + `"}`, true, map[string]string{"AutoModel": Unreadable}},
		{"a value at the limit", `{"AutoModel": "` + atLimit + `"}`, true, map[string]string{"AutoModel": atLimit}},
		{"an escaped value", `{"AutoModel": "` + escapeAll(class) + `"}`, true, map[string]string{"AutoModel": class}},
		{"an escaped value at the limit", `{"AutoModel": "` + escapeAll(atLimit) + `"}`, true, map[string]string{"AutoModel": atLimit}},
		{"an escaped long value", `{"AutoModel": "` + escapeAll(long) + `"}`, true, map[string]string{"AutoModel": Unreadable}},
		{"an escaped key", `{"` + escapeAll("AutoModel") + `": "` + class + `"}`, true, map[string]string{"AutoModel": class}},
		{"a list value", `{"AutoTokenizer": ["a.Slow", "a.Fast"]}`, true, map[string]string{"AutoTokenizer": "a.Slow, a.Fast"}},
		{"a list with a null", `{"AutoTokenizer": [null, "a.Fast"]}`, true, map[string]string{"AutoTokenizer": "a.Fast"}},
		{"a list of escaped values", `{"AutoTokenizer": ["` + escapeAll("a.Slow") + `", "` + escapeAll("a.Fast") + `"]}`, true, map[string]string{"AutoTokenizer": "a.Slow, a.Fast"}},
		{"a list of long values", `{"AutoTokenizer": ["` + long + `", "` + long + `"]}`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{"a list with one long value", `{"AutoTokenizer": ["a.Slow", "` + long + `"]}`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{"a list with a long value first", `{"AutoTokenizer": ["` + long + `", "a.Fast", null]}`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{"a list of the most classes", `{"AutoModel": ["a.A", "a.B", null, "a.C", "a.D", null]}`, true, map[string]string{"AutoModel": "a.A, a.B, a.C, a.D"}},
		{"a list of too many classes", `{"AutoModel": ["a.A", "a.B", "a.C", "a.D", "a.E"]}`, true, map[string]string{"AutoModel": Unreadable}},
		{"a list of nulls", `{"AutoTokenizer": [null, null]}`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{"an empty list", `{"AutoTokenizer": []}`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{"a list with a number", `{"AutoTokenizer": ["a.Slow", 7]}`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{"a list with a list", `{"AutoTokenizer": [["a.Slow"]]}`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{"a list with an empty string", `{"AutoTokenizer": ["a.Slow", ""]}`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{"a number", `{"AutoModel": 7}`, true, map[string]string{"AutoModel": Unreadable}},
		{"a null", `{"AutoModel": null}`, true, map[string]string{"AutoModel": Unreadable}},
		{"an object", `{"AutoModel": {"class": "a.B"}}`, true, map[string]string{"AutoModel": Unreadable}},
		{"an empty string", `{"AutoModel": ""}`, true, map[string]string{"AutoModel": Unreadable}},
		{"a long key", `{"` + long + `": "a.B"}`, true, nil},
		{"a long key and a class", `{"` + long + `": "a.B", "AutoConfig": "a.C"}`, true, map[string]string{"AutoConfig": "a.C"}},
		{"an empty key", `{"": "a.B"}`, true, map[string]string{"": "a.B"}},
		{"the key twice", `{"AutoModel": "a.B", "AutoModel": 7}`, true, map[string]string{"AutoModel": Unreadable}},
		{"an empty object", `{}`, false, nil},
		{"null", `null`, false, nil},
		{"a string", `"` + class + `"`, false, nil},
		{"a number", `7`, false, nil},
		{"the last auto_map is empty", `{"AutoModel": "a.B"}, "auto_map": {}`, false, nil},
		{"the last auto_map is null", `{"AutoModel": "a.B"}, "auto_map": null`, false, nil},
		{"the last auto_map has a member", `{}, "auto_map": {"AutoModel": "a.B"}`, true, map[string]string{"AutoModel": "a.B"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := `{"model_type": "heron", "auto_map": ` + tt.autoMap + `, "sampling_rate": 16000}`
			var cfg config
			var tok tokenizerConfig
			var pre processorConfig
			for name, read := range map[string]func(*lexer) error{"config": cfg.read, "tokenizer config": tok.read, "processor config": pre.read} {
				if err := read(newLexer(strings.NewReader(text))); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			}
			for name, got := range map[string]autoMap{"config": cfg.autoMap, "tokenizer config": tok.autoMap, "processor config": pre.autoMap} {
				if (got.members > 0) != tt.required || !maps.Equal(got.entries, tt.want) {
					t.Errorf("%s: auto_map = %+v, want %v with members: %v", name, got, tt.want, tt.required)
				}
			}

			// The same through Read, from each of the files.
			for _, file := range []string{"config.json", "tokenizer_config.json", "preprocessor_config.json", "processor_config.json", "video_preprocessor_config.json"} {
				files := map[string][]byte{"config.json": []byte(`{}`), "model.safetensors": weightFile(nil)}
				files[file] = []byte(text)
				info, err := Read(t.Context(), writeFolder(t, files))
				if err != nil {
					t.Fatalf("Read with %s: %v", file, err)
				}
				code := info.CustomCode
				got := code.ProcessorAutoMap
				switch file {
				case "config.json":
					got = code.AutoMap
				case "tokenizer_config.json":
					got = code.TokenizerAutoMap
				}
				if code.Required != tt.required || !maps.Equal(got, tt.want) {
					t.Errorf("Read with %s: CustomCode = %+v, want %v with Required: %v", file, code, tt.want, tt.required)
				}
				if len(code.AutoMap)+len(code.TokenizerAutoMap)+len(code.ProcessorAutoMap) != len(tt.want) {
					t.Errorf("Read with %s: CustomCode = %+v, want the entries in one map only", file, code)
				}
			}
		})
	}
}

// A loader reads the key auto_map after it resolves the escapes of the text.
func TestAutoMapKeyWithEscapes(t *testing.T) {
	want := map[string]string{"AutoModel": "modeling_heron.HeronModel"}
	for _, key := range []string{`auto\u005fmap`, escapeAll("auto_map"), `\u0061uto_map`} {
		text := `{"` + key + `": {"AutoModel": "modeling_heron.HeronModel"}}`
		for _, file := range []string{"config.json", "tokenizer_config.json", "preprocessor_config.json"} {
			files := map[string][]byte{"config.json": []byte(`{}`), "model.safetensors": weightFile(nil)}
			files[file] = []byte(text)
			info, err := Read(t.Context(), writeFolder(t, files))
			if err != nil {
				t.Fatalf("Read with %s: %v", file, err)
			}
			code := info.CustomCode
			if !code.Required || (!maps.Equal(code.AutoMap, want) && !maps.Equal(code.TokenizerAutoMap, want) && !maps.Equal(code.ProcessorAutoMap, want)) {
				t.Errorf("%s with the key %s: CustomCode = %+v, want the entry and Required", file, key, code)
			}
		}
	}
	// A key that only looks like auto_map is another key.
	for _, text := range []string{`{"auto_map ": {"A": "a.B"}}`, `{"Auto_map": {"A": "a.B"}}`, `{"auto\u2005map": {"A": "a.B"}}`, `{"text_config": {"auto_map": {"A": "a.B"}}}`} {
		info, err := Read(t.Context(), writeFolder(t, map[string][]byte{"config.json": []byte(text), "model.safetensors": weightFile(nil)}))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if info.CustomCode.Required || info.CustomCode.AutoMap != nil {
			t.Errorf("config %s: CustomCode = %+v, want none", text, info.CustomCode)
		}
	}
}

// An older tokenizer names its classes in a list, without the key
// AutoTokenizer. Only a tokenizer config has that form.
func TestAutoMapListOfATokenizer(t *testing.T) {
	long := strings.Repeat("c", maxTextBytes+1)
	tests := []struct {
		autoMap  string
		required bool
		want     map[string]string
	}{
		{`["tokenization_tern.TernTokenizer", null]`, true, map[string]string{"AutoTokenizer": "tokenization_tern.TernTokenizer"}},
		{`["a.Slow", "a.Fast"]`, true, map[string]string{"AutoTokenizer": "a.Slow, a.Fast"}},
		{`["` + long + `", null]`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{`[null, null]`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{`[7]`, true, map[string]string{"AutoTokenizer": Unreadable}},
		{`[]`, false, nil},
	}
	for _, tt := range tests {
		text := `{"auto_map": ` + tt.autoMap + `}`
		var tok tokenizerConfig
		if err := tok.read(newLexer(strings.NewReader(text))); err != nil {
			t.Fatalf("tokenizer config %s: %v", text, err)
		}
		if (tok.autoMap.members > 0) != tt.required || !maps.Equal(tok.autoMap.entries, tt.want) {
			t.Errorf("tokenizer config %s: auto_map = %+v, want %v", text, tok.autoMap, tt.want)
		}
		// In the other files a list names no code: a loader fails on it.
		var cfg config
		var pre processorConfig
		if err := cfg.read(newLexer(strings.NewReader(text))); err != nil {
			t.Fatalf("config %s: %v", text, err)
		}
		if err := pre.read(newLexer(strings.NewReader(text))); err != nil {
			t.Fatalf("processor config %s: %v", text, err)
		}
		if cfg.autoMap.members != 0 || cfg.autoMap.entries != nil || pre.autoMap.members != 0 || pre.autoMap.entries != nil {
			t.Errorf("config %s: auto_map = %+v and %+v, want nothing", text, cfg.autoMap, pre.autoMap)
		}
	}
}

func TestReadJoinsTheAutoMapsOfTheProcessors(t *testing.T) {
	many := map[string]string{}
	for n := range maxAutoMapEntries {
		many[fmt.Sprintf("Auto%03d", n)] = "processing_heron.Class"
	}
	dir := writeFolder(t, map[string][]byte{
		"config.json":                    []byte(`{"model_type": "heron"}`),
		"model.safetensors":              weightFile(nil),
		"preprocessor_config.json":       []byte(`{"auto_map": {"AutoImageProcessor": "image_heron.HeronImageProcessor", "AutoProcessor": "first.Processor"}}`),
		"processor_config.json":          []byte(`{"auto_map": {"AutoProcessor": "second.Processor"}, "processor_class": "HeronProcessor"}`),
		"video_preprocessor_config.json": []byte(`{"auto_map": {"AutoVideoProcessor": "video_heron.HeronVideoProcessor"}}`),
	})
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := map[string]string{
		"AutoImageProcessor": "image_heron.HeronImageProcessor",
		"AutoProcessor":      "first.Processor",
		"AutoVideoProcessor": "video_heron.HeronVideoProcessor",
	}
	code := info.CustomCode
	if !code.Required || !maps.Equal(code.ProcessorAutoMap, want) || code.AutoMap != nil || code.TokenizerAutoMap != nil {
		t.Errorf("CustomCode = %+v, want the processor entries %v", code, want)
	}

	// The limit holds for the entries of the files together.
	dir = writeFolder(t, map[string][]byte{
		"config.json":              []byte(`{}`),
		"model.safetensors":        weightFile(nil),
		"preprocessor_config.json": []byte(`{"auto_map": ` + mustJSON(many) + `}`),
		"processor_config.json":    []byte(`{"auto_map": {"AutoProcessor": "second.Processor"}}`),
	})
	info, err = Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if code := info.CustomCode; !code.Required || len(code.ProcessorAutoMap) != maxAutoMapEntries || code.ProcessorAutoMap["AutoProcessor"] != "" {
		t.Errorf("ProcessorAutoMap has %d entries, want the %d of the first file", len(code.ProcessorAutoMap), maxAutoMapEntries)
	}
}

// Python files alone do not say that a loader needs them.
func TestPythonFilesDoNotMeanCustomCode(t *testing.T) {
	dir := writeFolder(t, map[string][]byte{
		"config.json":       []byte(`{"model_type": "tern"}`),
		"model.safetensors": weightFile(nil),
		"modeling_tern.py":  []byte("# invented\n"),
	})
	info, err := Read(t.Context(), dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if code := info.CustomCode; code.Required || len(code.PythonFiles) != 1 {
		t.Errorf("CustomCode = %+v, want one Python file and no code that a loader needs", code)
	}
}

// An auto_map can have any number of members and values of any length. The
// reader keeps a bounded number of short ones.
func TestAutoMapDoesNotGrowWithTheFile(t *testing.T) {
	const count = 200_000
	texts := map[string]string{
		"many members": func() string {
			var b strings.Builder
			b.WriteString(`{"auto_map": {`)
			for n := range count {
				fmt.Fprintf(&b, `"Auto%d": "modeling_heron.Class%d", `, n, n)
			}
			b.WriteString(`"AutoLast": "a.B"}}`)
			return b.String()
		}(),
		"one member many times":      `{"auto_map": {` + strings.Repeat(`"AutoModel": "modeling_heron.HeronModel", `, count) + `"AutoModel": 7}}`,
		"a long list":                `{"auto_map": {"AutoModel": [` + strings.Repeat(`"modeling_heron.HeronModel", `, count) + `null]}}`,
		"a long list of nulls":       `{"auto_map": {"AutoModel": [` + strings.Repeat(`null, `, count) + `null]}}`,
		"a long value":               `{"auto_map": {"AutoModel": "` + strings.Repeat("c", 4<<20) + `"}}`,
		"a long key":                 `{"auto_map": {"` + strings.Repeat("k", 4<<20) + `": "a.B"}}`,
		"a long list of a tokenizer": `{"auto_map": [` + strings.Repeat(`"tokenization_heron.HeronTokenizer", `, count) + `null]}`,
	}
	for name, text := range texts {
		t.Run(name, func(t *testing.T) {
			var tok tokenizerConfig
			var err error
			got := allocated(func() { err = tok.read(newLexer(strings.NewReader(text))) })
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if tok.autoMap.members == 0 || len(tok.autoMap.entries) > maxAutoMapEntries {
				t.Errorf("auto_map has %d members and %d entries", tok.autoMap.members, len(tok.autoMap.entries))
			}
			// The read buffer is 64 KiB. A member that the reader keeps
			// makes two short strings each time it is there. They do not
			// stay: the reader holds one value for a key.
			limit := uint64(512 << 10)
			if name == "one member many times" {
				limit = 2 * uint64(len(text))
			}
			if got > limit {
				t.Errorf("the read of %d bytes allocated %d, want at most %d", len(text), got, limit)
			}
		})
	}
}
