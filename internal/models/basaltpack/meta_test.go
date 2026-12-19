package basaltpack

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParseMetaKeepsWhatItCanRead(t *testing.T) {
	// Known keys with values of another type. The reader leaves them out
	// and still reads the keys that are right.
	raw := []byte(`{
		"name": 42,
		"gguf_kv": {
			"general.architecture": ["tern"],
			"general.name": "Tern 9B",
			"general.sampling.temp": "0.7",
			"general.sampling.top_p": null,
			"general.sampling.top_k": 40.0,
			"general.sampling.min_p": 1e999,
			"tern.context_length": "long"
		},
		"license": 7,
		"sources": [
			"tern.gguf",
			{"path": "tern-9b.gguf", "size": "big"},
			{"path": 3, "size": 100, "sha256": "ab"},
			{"path": "shrunk.gguf", "size": -5}
		]
	}`)
	m, hasTemplate, err := parseMeta(raw)
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != "" || m.Architecture != "" || m.SourceName != "Tern 9B" || m.ContextLength != 0 {
		t.Errorf("Name, Architecture, SourceName, ContextLength = %q, %q, %q, %d", m.Name, m.Architecture, m.SourceName, m.ContextLength)
	}
	s := m.Sampling
	if s.Temperature != nil || s.TopP != nil || s.MinP != nil {
		t.Errorf("Sampling = %+v, want only TopK", s)
	}
	if s.TopK == nil || *s.TopK != 40 {
		t.Errorf("TopK = %v, want 40 from the float form", s.TopK)
	}
	if m.License != (License{}) {
		t.Errorf("License = %+v, want empty", m.License)
	}
	want := []Source{{Path: "tern-9b.gguf"}, {Bytes: 100, SHA256: "ab"}, {Path: "shrunk.gguf"}}
	if !slices.Equal(m.Sources, want) {
		t.Errorf("Sources = %+v, want %+v", m.Sources, want)
	}
	if hasTemplate {
		t.Error("hasTemplate = true without the key")
	}
	// No float64 holds the value of general.sampling.min_p.
	if m.KVCut != 1 {
		t.Errorf("KVCut = %d, want 1", m.KVCut)
	}
}

func TestParseMetaWithoutTheKnownKeys(t *testing.T) {
	m, hasTemplate, err := parseMeta([]byte(`{"format":"basalt","engram":{"type_id":3}}`))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != "" || m.Architecture != "" || m.ContextLength != 0 || m.Sources != nil || m.Sampling != (Sampling{}) || hasTemplate || m.KV != nil || m.KVCut != 0 {
		t.Errorf("meta = %+v, want no facts", m)
	}
	if string(m.Raw) != `{"format":"basalt","engram":{"type_id":3}}` {
		t.Errorf("Raw = %s", m.Raw)
	}
}

func TestParseMetaTrimsPadding(t *testing.T) {
	raw := append([]byte("  {\"name\":\"Heron\"}\n"), make([]byte, 16)...)
	m, _, err := parseMeta(raw)
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != "Heron" || string(m.Raw) != `{"name":"Heron"}` {
		t.Errorf("Name = %q, Raw = %q", m.Name, m.Raw)
	}
}

func TestParseMetaRefusesWhatIsNotAnObject(t *testing.T) {
	for _, raw := range []string{``, `   `, `null`, `"meta"`, `[1]`, `12`, `{`, `{"name":}`, `{"name":"a"} trailing`, "{\"name\":\"a\x01\"}"} {
		if _, _, err := parseMeta([]byte(raw)); !errors.Is(err, ErrCorrupt) {
			t.Errorf("parseMeta(%q): error = %v, want ErrCorrupt", raw, err)
		}
	}
}

func TestContextLength(t *testing.T) {
	long := strings.Repeat("x", maxValueBytes+1)
	tests := []struct {
		name string
		kv   string
		want int64
	}{
		// A context length that the values do not hold: the only key that
		// is left can be the wrong one.
		{"the key of the architecture is cut", `{"general.architecture":"tern","tern.context_length":1e999,"heron.context_length":4096}`, 0},
		{"a key is cut and none is for the architecture", `{"heron.context_length":32768,"tern.context_length":"` + long + `"}`, 0},
		{"a key with an escape is cut", `{"heron.context_length":32768,"tern.context\u005flength":1e999}`, 0},
		{"a key is cut, then the same key has a value", `{"tern.context_length":1e999,"tern.context_length":4096}`, 0},
		{"another key is cut and the key of the architecture is there", `{"general.architecture":"tern","tern.context_length":8192,"heron.context_length":1e999}`, 8192},
		{"a value that is no context length is cut", `{"heron.context_length":32768,"general.description":"` + long + `","general.context_length_note":1e999}`, 32768},
		{"a context length of another kind is not cut", `{"heron.context_length":32768,"tern.context_length":[1e999],"osprey.context_length":null}`, 32768},

		{"the key of the architecture", `{"general.architecture":"tern","tern.context_length":8192}`, 8192},
		{"the key of the architecture among others", `{"general.architecture":"tern","tern.context_length":8192,"tern.vision.context_length":576}`, 8192},
		{"one key and no architecture", `{"heron.context_length":32768}`, 32768},
		{"one key for another architecture", `{"general.architecture":"tern","heron.context_length":32768}`, 32768},
		{"several keys and none for the architecture", `{"general.architecture":"tern","a.context_length":1,"b.context_length":2}`, 0},
		{"float form", `{"general.architecture":"tern","tern.context_length":4.0e3}`, 4000},
		{"not a whole number", `{"general.architecture":"tern","tern.context_length":4.5}`, 0},
		{"zero", `{"general.architecture":"tern","tern.context_length":0}`, 0},
		{"negative", `{"general.architecture":"tern","tern.context_length":-1}`, 0},
		{"above 64 bits", `{"general.architecture":"tern","tern.context_length":1e30}`, 0},
		{"no key", `{"general.architecture":"tern"}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _, err := parseMeta([]byte(`{"gguf_kv":` + tt.kv + `}`))
			if err != nil {
				t.Fatalf("parseMeta: %v", err)
			}
			if m.ContextLength != tt.want {
				t.Errorf("ContextLength = %d, want %d", m.ContextLength, tt.want)
			}
		})
	}
}

func TestParseLicenseForms(t *testing.T) {
	tests := []struct {
		raw  string
		want License
	}{
		{`{"name":"Tern Community License","text":"Terms.\nMore terms.","quantized_by":"Someone"}`, License{Name: "Tern Community License", Text: "Terms.\nMore terms."}},
		{`{"name":"Apache License 2.0"}`, License{Name: "Apache License 2.0"}},
		{`{"name":1,"text":"The text."}`, License{Text: "The text."}},
		{`"apache-2.0"`, License{Name: "apache-2.0"}},
		{`"Line one.\nLine two."`, License{Text: "Line one.\nLine two."}},
		{`null`, License{}},
		{`["apache-2.0"]`, License{}},
	}
	for _, tt := range tests {
		m, _, err := parseMeta([]byte(`{"license":` + tt.raw + `}`))
		if err != nil {
			t.Fatalf("parseMeta(%s): %v", tt.raw, err)
		}
		if m.License != tt.want {
			t.Errorf("license %s = %+v, want %+v", tt.raw, m.License, tt.want)
		}
	}
}

func TestParseMetaLimitsTheSources(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"sources":[`)
	for n := range maxSources + 50 {
		if n > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"path":"shard-%d.gguf","size":%d}`, n, n+1)
	}
	b.WriteString(`]}`)
	m, _, err := parseMeta([]byte(b.String()))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if len(m.Sources) != maxSources {
		t.Errorf("got %d sources, want the limit %d", len(m.Sources), maxSources)
	}
}

func TestParseMetaSkipsTheTensorTable(t *testing.T) {
	// The tensor table is most of a real meta section. The reader must not
	// build it in memory a second time.
	var b bytes.Buffer
	b.WriteString(`{"name":"Heron","tensors":{`)
	for n := range 20000 {
		if n > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"blk.%d.weight":{"type":"NVFP4","type_id":40,"shape":[4096,4096],"bytes":8388608,"offset":%d}`, n, n*8388608)
	}
	b.WriteString(`}}`)
	raw := b.Bytes()

	var m *Meta
	var err error
	got := allocated(func() { m, _, err = parseMeta(raw) })
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != "Heron" {
		t.Errorf("Name = %q, want Heron", m.Name)
	}
	if limit := uint64(len(raw) / 4); got > limit {
		t.Errorf("parseMeta allocated %d bytes for a section of %d, want at most %d", got, len(raw), limit)
	}
}

func TestParseMetaKeepsTheSmallValuesOfTheKeys(t *testing.T) {
	long := strings.Repeat("x", maxValueBytes+1)
	raw := `{"gguf_kv": {
		"general.architecture": "tern",
		"tern.block_count": 24,
		"tern.attention.head_count": 16,
		"tern.attention.head_count_kv": 4,
		"tern.embedding_length": 2048,
		"tern.rope.freq_base": 10000.0,
		"tern.attention.layer_norm_rms_epsilon": 1e-05,
		"tern.use_parallel_residual": true,
		"tern.tied": false,
		"general.seed": 18446744073709551615,
		"general.offset": -9223372036854775808,
		"general.huge": 123456789012345678901234567890,
		"caf\u00e9": "au lait",
		"general.tags": ["chat"],
		"general.base_model": {"name": "Tern"},
		"general.none": null,
		"general.too_big": 1e999,
		"general.long_text": "` + long + `",
		"general.long_number": 1` + strings.Repeat("0", maxNumberBytes) + `,
		"` + strings.Repeat("k", maxKeyBytes+1) + `": 1,
		"` + strings.Repeat("k", maxKeyBytes) + `": 2,
		"tokenizer.chat_template": "{{ messages }} and more"
	}}`
	m, hasTemplate, err := parseMeta([]byte(raw))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	want := Values{
		"general.architecture":                  "tern",
		"tern.block_count":                      int64(24),
		"tern.attention.head_count":             int64(16),
		"tern.attention.head_count_kv":          int64(4),
		"tern.embedding_length":                 int64(2048),
		"tern.rope.freq_base":                   float64(10000),
		"tern.attention.layer_norm_rms_epsilon": 1e-05,
		"tern.use_parallel_residual":            true,
		"tern.tied":                             false,
		"general.seed":                          uint64(math.MaxUint64),
		"general.offset":                        int64(math.MinInt64),
		"general.huge":                          123456789012345678901234567890.0,
		"café":                                  "au lait",
		strings.Repeat("k", maxKeyBytes):        int64(2),
		"tokenizer.chat_template":               "{{ messages }} and more",
	}
	if !reflect.DeepEqual(m.KV, want) {
		t.Errorf("KV = %#v, want %#v", m.KV, want)
	}
	if !hasTemplate || m.Architecture != "tern" {
		t.Errorf("hasTemplate = %v, Architecture = %q", hasTemplate, m.Architecture)
	}
	// The number that no float64 holds, the long text and the long number
	// are cut. The list, the object, the null and the value under the long
	// key do not count.
	if m.KVCut != 3 {
		t.Errorf("KVCut = %d, want 3", m.KVCut)
	}

	// The accessors.
	if n, ok := m.KV.Int("tern.block_count"); !ok || n != 24 {
		t.Errorf("Int(block_count) = %d, %v", n, ok)
	}
	if n, ok := m.KV.Int("tern.rope.freq_base"); !ok || n != 10000 {
		t.Errorf("Int of a whole float = %d, %v", n, ok)
	}
	if _, ok := m.KV.Int("tern.attention.layer_norm_rms_epsilon"); ok {
		t.Error("Int returned a number with a fraction")
	}
	if _, ok := m.KV.Int("general.seed"); ok {
		t.Error("Int returned a number above an int64")
	}
	if f, ok := m.KV.Float("general.seed"); !ok || f != math.MaxUint64 {
		t.Errorf("Float(seed) = %v, %v", f, ok)
	}
	if f, ok := m.KV.Float("tern.block_count"); !ok || f != 24 {
		t.Errorf("Float(block_count) = %v, %v", f, ok)
	}
	if b, ok := m.KV.Bool("tern.use_parallel_residual"); !ok || !b {
		t.Errorf("Bool = %v, %v", b, ok)
	}
	if s, ok := m.KV.Text("general.architecture"); !ok || s != "tern" {
		t.Errorf("Text = %q, %v", s, ok)
	}
	for _, key := range []string{"general.architecture", "none"} {
		_, isInt := m.KV.Int(key)
		_, isFloat := m.KV.Float(key)
		_, isBool := m.KV.Bool(key)
		if isInt || isFloat || isBool {
			t.Errorf("key %q: Int, Float, Bool = %v, %v, %v, want none", key, isInt, isFloat, isBool)
		}
	}
	if _, ok := m.KV.Text("tern.block_count"); ok {
		t.Error("Text returned a number")
	}
}

func TestParseMetaLimitsTheValues(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"gguf_kv":{`)
	for n := range maxValues + 100 {
		fmt.Fprintf(&b, `"key.%d":%d,`, n, n)
	}
	// A key that the values hold can still change when the values are full.
	b.WriteString(`"key.0":"changed","tokenizer.chat_template":"{{ messages }}","key.1":[1],"key.late":7}}`)
	m, hasTemplate, err := parseMeta([]byte(b.String()))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if len(m.KV) != maxValues {
		t.Errorf("got %d values, want the limit %d", len(m.KV), maxValues)
	}
	if v, _ := m.KV.Text("key.0"); v != "changed" {
		t.Errorf("key.0 = %v, want the last value", m.KV["key.0"])
	}
	if _, ok := m.KV["key.1"]; ok {
		t.Error("key.1 is there, its last value is a list")
	}
	if _, ok := m.KV[fmt.Sprintf("key.%d", maxValues)]; ok {
		t.Error("a key after the limit is there")
	}
	if _, ok := m.KV[templateKey]; ok || !hasTemplate {
		t.Errorf("hasTemplate = %v: the template comes after the limit, so it is not stored and still counts", hasTemplate)
	}
	if n, _ := m.KV.Int("key.late"); n != 7 {
		t.Error("key.late is not there: it takes the place of the key that was removed")
	}
	// The 100 keys after the limit. The template does not count.
	if m.KVCut != 100 {
		t.Errorf("KVCut = %d, want 100", m.KVCut)
	}
}

// A hostile pack can put junk in front of a value that a caller needs. The
// count of the cut values tells the caller that a key that the values do not
// hold can be in the pack.
func TestParseMetaSaysThatTheKeysAreCut(t *testing.T) {
	junk := func(count int) string {
		var b strings.Builder
		for n := range count {
			fmt.Fprintf(&b, `"junk.%d":%d,`, n, n)
		}
		return b.String()
	}
	long := strings.Repeat("x", maxValueBytes+1)
	longKey := strings.Repeat("k", maxKeyBytes+1)
	facts := `"general.architecture":"tern","tern.block_count":24,"tern.context_length":8192`
	tests := []struct {
		name string
		kv   string
		// The facts that the reader gives.
		held    bool
		context int64
		cut     int
	}{
		{"1024 junk keys in front of the keys", `{` + junk(maxValues) + facts + `}`, false, 0, 3},
		{"1021 junk keys in front of the keys", `{` + junk(maxValues-3) + facts + `}`, true, 8192, 0},
		{"1024 junk keys after the keys", `{` + facts + `,` + junk(maxValues) + `"last":0}`, true, 8192, 4},
		// A key of the first 1024 that looks like the context length of the
		// model must not stand for the one that found no room.
		{"a decoy in front of the keys", `{"decoy.context_length":512,` + junk(maxValues-1) + facts + `}`, false, 0, 3},
		{"a decoy and a key without a context length", `{"decoy.context_length":512,` + junk(maxValues-1) + `"general.architecture":"tern","tern.block_count":24}`, false, 512, 2},
		{"what does not count", `{` + junk(maxValues) + `"a":null,"b":[1],"c":{"d":1},"` + longKey + `":1,"tokenizer.chat_template":"{{ messages }}","e":[],"f":{}}`, false, 0, 0},
		{"a key with an escape", `{` + junk(maxValues) + `"tern.block\u005fcount":24}`, false, 0, 1},
		{"a value that is too long", `{` + facts + `,"general.description":"` + long + `"}`, true, 8192, 1},
		{"a value that is too long when the values are full", `{` + junk(maxValues) + `"general.description":"` + long + `"}`, false, 0, 1},
		{"a template that is too long", `{` + facts + `,"tokenizer.chat_template":"` + long + `"}`, true, 8192, 0},
		{"a value that is too long under a key that is too long", `{` + facts + `,"` + longKey + `":"` + long + `"}`, true, 8192, 0},
		{"a key with an escape that is too long", `{` + facts + `,"\u006b` + longKey[1:] + `":1e999,"\u006b` + longKey[1:] + `.context_length":1e999}`, true, 8192, 0},
		// The count is of the values that the reader passed.
		{"a value that is too long, then a short one", `{` + facts + `,"note":"` + long + `","note":"short"}`, true, 8192, 1},
		{"nothing is cut", `{` + facts + `,"note":"` + long[1:] + `","tags":["` + long + `"]}`, true, 8192, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, hasTemplate, err := parseMeta([]byte(`{"gguf_kv":` + tt.kv + `}`))
			if err != nil {
				t.Fatalf("parseMeta: %v", err)
			}
			blocks, held := m.KV.Int("tern.block_count")
			if held != tt.held || (held && (blocks != 24 || m.Architecture != "tern")) {
				t.Errorf("KV holds tern.block_count: %v (%d), Architecture = %q, want held: %v", held, blocks, m.Architecture, tt.held)
			}
			if m.ContextLength != tt.context || m.KVCut != tt.cut {
				t.Errorf("ContextLength = %d, KVCut = %d, want %d and %d", m.ContextLength, m.KVCut, tt.context, tt.cut)
			}
			// A caller that finds no key must look at the count.
			if strings.Contains(tt.kv, `"tern.block`) && !held && m.KVCut == 0 {
				t.Error("the key is not there and nothing says that the values are cut")
			}
			if want := strings.Contains(tt.kv, templateKey); hasTemplate != want {
				t.Errorf("hasTemplate = %v, want %v", hasTemplate, want)
			}
		})
	}

	// The last object of the GGUF keys counts, with its own count.
	m, _, err := parseMeta([]byte(`{"gguf_kv":{"note":"` + long + `"},"gguf_kv":{"note":"short"}}`))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.KVCut != 0 || len(m.KV) != 1 {
		t.Errorf("KV = %v, KVCut = %d, want the one value of the last object and nothing cut", m.KV, m.KVCut)
	}
}

// When a key is there twice, the last one counts, as it does for the usual
// JSON readers.
func TestParseMetaTakesTheLastOfAKey(t *testing.T) {
	raw := `{
		"name": "First", "name": "Last",
		"sources": [{"path": "a.gguf"}, {"path": "b.gguf"}], "sources": [{"path": "c.gguf"}],
		"gguf_kv": {"general.architecture": "heron", "tokenizer.chat_template": "x"},
		"gguf_kv": {"general.architecture": "tern", "general.architecture": "osprey", "tokenizer.chat_template": "y", "tokenizer.chat_template": ""},
		"license": "one", "license": {"name": "two", "name": "three"}
	}`
	m, hasTemplate, err := parseMeta([]byte(raw))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != "Last" || m.Architecture != "osprey" || m.License.Name != "three" || hasTemplate {
		t.Errorf("Name, Architecture, License, hasTemplate = %q, %q, %q, %v", m.Name, m.Architecture, m.License.Name, hasTemplate)
	}
	if want := []Source{{Path: "c.gguf"}}; !slices.Equal(m.Sources, want) {
		t.Errorf("Sources = %+v, want %+v", m.Sources, want)
	}
	if len(m.KV) != 2 {
		t.Errorf("KV = %v, want the two keys of the last object", m.KV)
	}

	// A later value of another kind takes the facts away.
	m, hasTemplate, err = parseMeta([]byte(`{"name":"Tern","name":7,"sources":[{"path":"a"}],"sources":null,"gguf_kv":{"tokenizer.chat_template":"x"},"gguf_kv":[]}`))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != "" || m.Sources != nil || m.KV != nil || hasTemplate {
		t.Errorf("meta = %+v, hasTemplate = %v, want no facts", m, hasTemplate)
	}
}

func TestParseMetaReadsEscapedKeys(t *testing.T) {
	raw := `{"\u006eame": "Tern", "gguf\u005fkv": {"general.\u0061rchitecture": "tern", "tokenizer.chat\u005ftemplate": "{{ m }}", "bad\ud800key": 1, "raw` + "\xff" + `key": 2},
		"s\u006furces": [{"p\u0061th": "a.gguf"}], "licens\u0065": {"n\u0061me": "Apache License 2.0"}}`
	m, hasTemplate, err := parseMeta([]byte(raw))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != "Tern" || m.Architecture != "tern" || !hasTemplate || m.License.Name != "Apache License 2.0" {
		t.Errorf("Name, Architecture, hasTemplate, License = %q, %q, %v, %+v", m.Name, m.Architecture, hasTemplate, m.License)
	}
	if want := []Source{{Path: "a.gguf"}}; !slices.Equal(m.Sources, want) {
		t.Errorf("Sources = %+v, want %+v", m.Sources, want)
	}
	// Bytes that are not UTF-8 become the replacement character, as in
	// encoding/json.
	if m.KV["bad\ufffdkey"] != int64(1) || m.KV["raw\ufffdkey"] != int64(2) {
		t.Errorf("KV = %#v", m.KV)
	}
}

func TestParseMetaTextLimits(t *testing.T) {
	name := strings.Repeat("n", maxNameBytes)
	text := strings.Repeat("line\n", maxLicenseBytes/5) + "x"
	if len(text) != maxLicenseBytes {
		t.Fatalf("the test text has %d bytes, want the limit %d", len(text), maxLicenseBytes)
	}
	m, _, err := parseMeta([]byte(`{"name":"` + name + `","license":{"name":"L","text":` + string(mustJSON(t, text)) + `}}`))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != name || m.License.Text != text {
		t.Errorf("a name of %d bytes and a text of %d bytes at the limits are left out", len(name), len(text))
	}
	m, _, err = parseMeta([]byte(`{"name":"` + name + `n","license":{"name":"L","text":` + string(mustJSON(t, text+"x")) + `}}`))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if m.Name != "" || m.License != (License{Name: "L"}) {
		t.Errorf("Name = %d bytes, License = %d bytes, want both left out above the limits", len(m.Name), len(m.License.Text))
	}

	// An entry of the sources above its limit is left out.
	path := strings.Repeat("p", maxSourceBytes)
	m, _, err = parseMeta([]byte(`{"sources":[{"path":"` + path + `"},{"path":"short.gguf"}]}`))
	if err != nil {
		t.Fatalf("parseMeta: %v", err)
	}
	if want := []Source{{Path: "short.gguf"}}; !slices.Equal(m.Sources, want) {
		t.Errorf("got %d sources, want only the short one", len(m.Sources))
	}
}

// A small section can describe millions of values. The reader must not make
// a value in memory for each of them.
func TestParseMetaDoesNotGrowWithItsLists(t *testing.T) {
	const count = 400000
	lists := map[string]string{
		"empty sources": `{"sources":[` + strings.TrimSuffix(strings.Repeat(`{},`, count), ",") + `]}`,
		"sources":       `{"sources":[` + strings.TrimSuffix(strings.Repeat(`{"path":"a"},`, count), ",") + `]}`,
		"keys": func() string {
			var b strings.Builder
			b.WriteString(`{"gguf_kv":{`)
			for n := range count {
				fmt.Fprintf(&b, `"k%d":1,`, n)
			}
			b.WriteString(`"last":1}}`)
			return b.String()
		}(),
		"one key many times": `{"gguf_kv":{` + strings.Repeat(`"a":[],`, count) + `"a":1}}`,
		"lists in lists":     `{"sources":` + strings.Repeat(`[`, 5000) + strings.Repeat(`]`, 5000) + `}`,
	}
	for name, text := range lists {
		t.Run(name, func(t *testing.T) {
			raw := []byte(text)
			var err error
			got := allocated(func() { _, _, err = parseMeta(raw) })
			if err != nil {
				t.Fatalf("parseMeta: %v", err)
			}
			if limit := uint64(512 << 10); got > limit {
				t.Errorf("parseMeta allocated %d bytes for a section of %d, want at most %d", got, len(raw), limit)
			}
		})
	}
}

// The walk over the text relies on json.Valid. On other text it must still
// end, and never read out of range.
func TestJSONTextEndsOnAnyText(t *testing.T) {
	texts := []string{``, `{`, `{:`, `{,`, `{"a"`, `{"a":`, `{"a":1`, `{"a":1,`, `[`, `[[[`, `]`, `}`, `"`, `"\`, `{"a\`, `{"a":"\`, `,,,`, `:::`, `{"a":{"b":[`, `tru`, `{"sources":[{`, `{"gguf_kv":{"a`, "{\"a\":\x00", `1 2 3`}
	for _, text := range texts {
		walk := jsonText{b: []byte(text)}
		walk.enter('{')
		steps := 0
		for walk.more() {
			key := walk.key()
			value := walk.value()
			if len(key) > len(text) || len(value) > len(text) {
				t.Fatalf("%q: a key or a value is longer than the text", text)
			}
			if steps++; steps > len(text)+1 {
				t.Fatalf("%q: the walk does not end", text)
			}
		}
		if walk.i > len(text) {
			t.Errorf("%q: the walk ended at %d, after the text", text, walk.i)
		}
		// The readers of the lists take any text too.
		for _, read := range []func(*jsonText){
			func(w *jsonText) { parseSources(w) },
			func(w *jsonText) {
				if keys := parseKV(w); keys.cut < 0 || len(keys.kv) > maxValues {
					t.Errorf("%q: the GGUF keys give %d values and %d cut", text, len(keys.kv), keys.cut)
				}
			},
			func(w *jsonText) { parseLicense(w.b) },
		} {
			read(&jsonText{b: []byte(text)})
		}
	}
}

func TestDecodeScalar(t *testing.T) {
	tests := []struct {
		raw  string
		want any
	}{
		{`"text"`, "text"},
		{`""`, ""},
		{`true`, true},
		{`false`, false},
		{`0`, int64(0)},
		{`-0`, int64(0)},
		{`-7`, int64(-7)},
		{`9223372036854775807`, int64(math.MaxInt64)},
		{`9223372036854775808`, uint64(math.MaxInt64) + 1},
		{`-9223372036854775809`, -9223372036854775809.0},
		{`1.5`, 1.5},
		{`2e3`, 2000.0},
		{`4E-1`, 0.4},
		{`null`, nil},
		{`[1]`, nil},
		{`{"a":1}`, nil},
		{`1e400`, nil},
		{`-1e400`, nil},
		{``, nil},
	}
	for _, tt := range tests {
		got, ok := decodeScalar([]byte(tt.raw))
		if got != tt.want || ok != (tt.want != nil) {
			t.Errorf("decodeScalar(%s) = %#v, %v, want %#v", tt.raw, got, ok, tt.want)
		}
	}
}
