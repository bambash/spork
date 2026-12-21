package gguf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func parseBytes(data []byte, name string) (*Info, error) {
	return Parse(context.Background(), bytes.NewReader(data), int64(len(data)), name)
}

func TestParseModel(t *testing.T) {
	for _, version := range []uint32{2, 3} {
		data := modelFile(version).bytes()
		info, err := parseBytes(data, "Tern-9B-Q4_K_M.gguf")
		if err != nil {
			t.Fatalf("version %d: Parse: %v", version, err)
		}
		if info.Version != version || info.TensorCount != 5 {
			t.Errorf("Version, TensorCount = %d, %d, want %d, 5", info.Version, info.TensorCount, version)
		}
		if info.Kind != KindModel || info.KindOrigin != OriginMetadata {
			t.Errorf("Kind = %s (%s), want model (metadata)", info.Kind, info.KindOrigin)
		}
		if info.Architecture != "tern" || info.Name != "Tern 9B" || info.SizeLabel != "9B" {
			t.Errorf("Architecture, Name, SizeLabel = %q, %q, %q", info.Architecture, info.Name, info.SizeLabel)
		}
		if info.ContextLength != 65536 {
			t.Errorf("ContextLength = %d, want 65536", info.ContextLength)
		}
		if !info.HasFileType || info.FileType != 15 {
			t.Errorf("FileType = %d (has %v), want 15", info.FileType, info.HasFileType)
		}
		if info.Quant != "Q4_K_M" || info.QuantOrigin != OriginMetadata || info.NameQuant != "Q4_K_M" {
			t.Errorf("Quant = %q (%s), NameQuant = %q", info.Quant, info.QuantOrigin, info.NameQuant)
		}
		if !info.HasChatTemplate {
			t.Error("HasChatTemplate = false, want true")
		}
		s := info.Sampling
		if s.Temperature == nil || *s.Temperature != 0.7 || s.TopP == nil || *s.TopP != 0.9 ||
			s.TopK == nil || *s.TopK != 40 || s.MinP == nil || *s.MinP != 0.05 {
			t.Errorf("Sampling = %+v, want 0.7, 0.9, 40, 0.05", s)
		}
		if info.SplitNo != 0 || info.SplitCount != 0 {
			t.Errorf("SplitNo, SplitCount = %d, %d, want 0, 0", info.SplitNo, info.SplitCount)
		}
		wantFiles := []File{{Path: "Tern-9B-Q4_K_M.gguf", Present: true, DiskBytes: int64(len(data)), StatedBytes: int64(len(data)), StatedExact: true}}
		if !slices.Equal(info.Files, wantFiles) || info.DiskBytes != int64(len(data)) || !info.Complete() {
			t.Errorf("Files = %+v, DiskBytes = %d, Complete = %v", info.Files, info.DiskBytes, info.Complete())
		}

		wantMetadata := map[string]any{
			"general.tags":          []any{"text-generation", "chat"},
			"tern.block_count":      uint32(24),
			"tokenizer.ggml.model":  "gpt2",
			"tokenizer.ggml.tokens": Skipped{Type: TypeArray, ElemType: TypeString, Len: 3000},
			"tokenizer.ggml.scores": Skipped{Type: TypeArray, ElemType: TypeFloat32, Len: 3000},
		}
		for key, want := range wantMetadata {
			if got := info.Metadata[key]; !reflect.DeepEqual(got, want) {
				t.Errorf("Metadata[%q] = %#v, want %#v", key, got, want)
			}
		}
		if len(info.Metadata) != 17 {
			t.Errorf("Metadata has %d keys, want 17", len(info.Metadata))
		}
	}
}

func TestParseEmptyFile(t *testing.T) {
	// A file with no pairs and no tensors is valid. Nothing is known.
	info, err := parseBytes(newTestFile(3).bytes(), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Kind != KindModel || info.KindOrigin != OriginUnknown {
		t.Errorf("Kind = %s (%s), want model (unknown)", info.Kind, info.KindOrigin)
	}
	if info.Quant != "" || info.QuantOrigin != OriginUnknown || info.HasFileType {
		t.Errorf("Quant = %q (%s), HasFileType = %v", info.Quant, info.QuantOrigin, info.HasFileType)
	}
	if info.Architecture != "" || info.ContextLength != 0 || info.HasChatTemplate || info.Sampling != (Sampling{}) {
		t.Errorf("info = %+v, want no facts", info)
	}
	if len(info.Metadata) != 0 || !info.Complete() {
		t.Errorf("Metadata = %v, Complete = %v", info.Metadata, info.Complete())
	}
}

func TestMetadataValueTypes(t *testing.T) {
	f := newTestFile(3)
	f.u8("a.u8", 200).i8("a.i8", -100).u16("a.u16", 60000).i16("a.i16", -30000)
	f.u32("a.u32", 4_000_000_000).i32("a.i32", -2_000_000_000)
	f.u64("a.u64", math.MaxUint64).i64("a.i64", math.MinInt64)
	f.f32("a.f32", 0.8).f64("a.f64", 1.5e300)
	f.flag("a.yes", true).flag("a.no", false).text("a.text", "words")
	f.raw("a.odd_bool", TypeBool, []byte{7}).i16("a.small", 5)
	info, err := parseBytes(f.bytes(), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	md := info.Metadata
	want := Metadata{
		"a.u8": uint8(200), "a.i8": int8(-100), "a.u16": uint16(60000), "a.i16": int16(-30000),
		"a.u32": uint32(4_000_000_000), "a.i32": int32(-2_000_000_000),
		"a.u64": uint64(math.MaxUint64), "a.i64": int64(math.MinInt64),
		"a.f32": float32(0.8), "a.f64": 1.5e300,
		"a.yes": true, "a.no": false, "a.text": "words", "a.odd_bool": true, "a.small": int16(5),
	}
	if !reflect.DeepEqual(md, want) {
		t.Errorf("Metadata = %#v, want %#v", md, want)
	}

	uints := map[string]uint64{"a.u8": 200, "a.u16": 60000, "a.u32": 4_000_000_000, "a.u64": math.MaxUint64, "a.small": 5}
	for key, want := range uints {
		if got, ok := md.Uint(key); !ok || got != want {
			t.Errorf("Uint(%q) = %d, %v, want %d", key, got, ok, want)
		}
	}
	for _, key := range []string{"a.i8", "a.i16", "a.i32", "a.i64", "a.f32", "a.text", "a.yes", "a.none"} {
		if got, ok := md.Uint(key); ok {
			t.Errorf("Uint(%q) = %d, want no value", key, got)
		}
	}
	ints := map[string]int64{"a.u8": 200, "a.i8": -100, "a.i16": -30000, "a.u32": 4_000_000_000, "a.i32": -2_000_000_000, "a.i64": math.MinInt64}
	for key, want := range ints {
		if got, ok := md.Int(key); !ok || got != want {
			t.Errorf("Int(%q) = %d, %v, want %d", key, got, ok, want)
		}
	}
	for _, key := range []string{"a.u64", "a.f64", "a.text", "a.none"} {
		if got, ok := md.Int(key); ok {
			t.Errorf("Int(%q) = %d, want no value", key, got)
		}
	}
	floats := map[string]float64{"a.f32": 0.8, "a.f64": 1.5e300, "a.i8": -100, "a.u32": 4_000_000_000, "a.u64": math.MaxUint64}
	for key, want := range floats {
		if got, ok := md.Float(key); !ok || got != want {
			t.Errorf("Float(%q) = %v, %v, want %v", key, got, ok, want)
		}
	}
	if got, ok := md.Float("a.text"); ok {
		t.Errorf("Float(a.text) = %v, want no value", got)
	}
	if got, ok := md.Text("a.text"); !ok || got != "words" {
		t.Errorf("Text(a.text) = %q, %v", got, ok)
	}
	if got, ok := md.Text("a.u8"); ok {
		t.Errorf("Text(a.u8) = %q, want no value", got)
	}
}

func TestValueTypeString(t *testing.T) {
	tests := map[ValueType]string{TypeUint8: "uint8", TypeBool: "bool", TypeString: "string", TypeArray: "array", TypeFloat64: "float64", 13: "type 13", math.MaxUint32: "type 4294967295"}
	for typ, want := range tests {
		if got := typ.String(); got != want {
			t.Errorf("ValueType(%d).String() = %q, want %q", uint32(typ), got, want)
		}
	}
}

func TestArraysAreStoredOnlyWhenShort(t *testing.T) {
	f := newTestFile(3)
	f.u32s("tern.rope.sections", 16, 24, 24)
	f.texts("general.languages", "en", "nl")
	f.texts("empty.list")
	f.f32s("at.the.limit", maxStoredArrayLen)
	f.f32s("over.the.limit", maxStoredArrayLen+1)
	f.texts("texts.at.the.limit", vocabulary(maxStoredArrayLen)...)
	f.texts("texts.over.the.limit", vocabulary(maxStoredArrayLen+1)...)
	f.texts("one.long.text", "short", strings.Repeat("x", maxStoredStringBytes+1), "short")
	inner := encArray(TypeUint8, 2, []byte{1, 2})
	f.raw("nested", TypeArray, encArray(TypeArray, 2, slices.Concat(inner, inner)))
	f.text("after", "still read")
	info, err := parseBytes(f.bytes(), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	md := info.Metadata

	want := map[string]any{
		"tern.rope.sections":   []any{uint32(16), uint32(24), uint32(24)},
		"general.languages":    []any{"en", "nl"},
		"empty.list":           []any{},
		"over.the.limit":       Skipped{Type: TypeArray, ElemType: TypeFloat32, Len: maxStoredArrayLen + 1},
		"texts.over.the.limit": Skipped{Type: TypeArray, ElemType: TypeString, Len: maxStoredArrayLen + 1},
		"one.long.text":        Skipped{Type: TypeArray, ElemType: TypeString, Len: 3},
		"nested":               Skipped{Type: TypeArray, ElemType: TypeArray, Len: 2},
		"after":                "still read",
	}
	for key, w := range want {
		if got := md[key]; !reflect.DeepEqual(got, w) {
			t.Errorf("Metadata[%q] = %#v, want %#v", key, got, w)
		}
	}
	if got, ok := md["at.the.limit"].([]any); !ok || len(got) != maxStoredArrayLen || got[3] != float32(3) {
		t.Errorf("Metadata[at.the.limit] = %#v, want %d floats", md["at.the.limit"], maxStoredArrayLen)
	}
	if got, ok := md["texts.at.the.limit"].([]any); !ok || len(got) != maxStoredArrayLen || got[3] != "tok3" {
		t.Errorf("Metadata[texts.at.the.limit] = %#v, want %d strings", md["texts.at.the.limit"], maxStoredArrayLen)
	}
}

func TestStringsAndKeysAreStoredOnlyWhenShort(t *testing.T) {
	longKey := strings.Repeat("k", maxStoredKeyBytes+1)
	f := newTestFile(3)
	f.text("text.at.the.limit", strings.Repeat("a", maxStoredStringBytes))
	f.text("text.over.the.limit", strings.Repeat("b", maxStoredStringBytes+1))
	f.text(strings.Repeat("k", maxStoredKeyBytes), "the key is at the limit")
	f.text(longKey, "the key is over the limit")
	f.texts(longKey+"2", "walked", "past")
	f.u32(longKey+"3", 7)
	f.text("tokenizer.chat_template", strings.Repeat("t", maxStoredStringBytes+1))
	f.text("general.architecture", "tern")
	info, err := parseBytes(f.bytes(), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	md := info.Metadata
	if got, ok := md.Text("text.at.the.limit"); !ok || len(got) != maxStoredStringBytes {
		t.Errorf("the string at the limit was not stored: %d bytes, %v", len(got), ok)
	}
	if got, want := md["text.over.the.limit"], (Skipped{Type: TypeString, Len: maxStoredStringBytes + 1}); got != want {
		t.Errorf("the string over the limit = %#v, want %#v", got, want)
	}
	if _, ok := md[strings.Repeat("k", maxStoredKeyBytes)]; !ok {
		t.Error("the key at the limit was not stored")
	}
	if len(md) != 5 {
		t.Errorf("Metadata has %d keys, want 5: the long keys must not be stored", len(md))
	}
	// A template that is too long to store is still a template.
	if !info.HasChatTemplate {
		t.Error("HasChatTemplate = false for a long template")
	}
	if info.Architecture != "tern" {
		t.Errorf("Architecture = %q: the pairs after the long ones were not read", info.Architecture)
	}
}

func TestStoredValuesHaveABudget(t *testing.T) {
	// More strings at the size limit than the reader stores in total.
	const count = maxStoredBytes/maxStoredStringBytes + 6
	text := strings.Repeat("s", maxStoredStringBytes)
	f := newTestFile(3)
	for n := range count {
		f.text("text."+string(rune('a'+n/26))+string(rune('a'+n%26)), text)
	}
	f.u32s("numbers.after", 1, 2, 3)
	f.texts("texts.after", "a", "b")
	f.text("general.architecture", "tern")
	f.u32("tern.context_length", 4096)
	data := f.bytes()

	var info *Info
	var err error
	got := allocated(func() { info, err = parseBytes(data, "") })
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	stored, skipped := 0, 0
	for key, v := range info.Metadata {
		if !strings.HasPrefix(key, "text.") {
			continue
		}
		switch v.(type) {
		case string:
			stored++
		case Skipped:
			skipped++
		}
	}
	if want := maxStoredBytes / maxStoredStringBytes; stored != want || skipped != count-want {
		t.Errorf("stored %d and skipped %d strings, want %d and %d", stored, skipped, want, count-want)
	}
	for _, key := range []string{"numbers.after", "texts.after", "general.architecture"} {
		if _, ok := info.Metadata[key].(Skipped); !ok {
			t.Errorf("Metadata[%q] = %#v, want it skipped when the space is used up", key, info.Metadata[key])
		}
	}
	// A scalar takes no space, so the facts that are numbers stay known.
	if n, ok := info.Metadata.Uint("tern.context_length"); !ok || n != 4096 {
		t.Errorf("tern.context_length = %d, %v, want 4096", n, ok)
	}
	if limit := uint64(maxStoredBytes + 1<<20); got > limit {
		t.Errorf("Parse allocated %d bytes for a file of %d, want at most %d", got, len(data), limit)
	}
}

// countingReader records how much of the input the reader asked for.
type countingReader struct {
	r     io.ReaderAt
	bytes int64
}

func (c *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.bytes += int64(n)
	return n, err
}

func TestLongArraysAreNotStored(t *testing.T) {
	// A vocabulary of the size that real models have, then the keys that
	// converters write after it.
	f := newTestFile(3)
	f.text("general.architecture", "tern")
	f.texts("tokenizer.ggml.tokens", vocabulary(200_000)...)
	f.f32s("tokenizer.ggml.scores", 500_000)
	f.raw("tokenizer.ggml.token_type", TypeArray, encArray(TypeInt32, 500_000, make([]byte, 2_000_000)))
	f.text("tokenizer.chat_template", "{{ messages }}")
	f.u32("tern.context_length", 32768)
	f.tensors = 2
	data := f.bytes()

	counter := &countingReader{r: bytes.NewReader(data)}
	var info *Info
	var err error
	got := allocated(func() { info, err = Parse(t.Context(), counter, int64(len(data)), "") })
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.ContextLength != 32768 || !info.HasChatTemplate {
		t.Errorf("ContextLength = %d, HasChatTemplate = %v: the keys after the arrays were not read", info.ContextLength, info.HasChatTemplate)
	}
	if want := (Skipped{Type: TypeArray, ElemType: TypeString, Len: 200_000}); info.Metadata["tokenizer.ggml.tokens"] != want {
		t.Errorf("tokens = %#v, want %#v", info.Metadata["tokenizer.ggml.tokens"], want)
	}
	if limit := uint64(4 * windowSize); got > limit {
		t.Errorf("Parse allocated %d bytes for a file of %d, want at most %d", got, len(data), limit)
	}
	// The arrays of numbers are 4 MB. The reader steps over them.
	if limit := int64(len(data)) - 3_500_000; counter.bytes > limit {
		t.Errorf("Parse read %d bytes of %d, want at most %d", counter.bytes, len(data), limit)
	}
}

func TestParseReadsNoTensorData(t *testing.T) {
	f := modelFile(3)
	f.table = nil
	for n := range 4 {
		f.table = append(f.table, testTensor{name: fmt.Sprintf("blk.%d.ffn.weight", n), dims: []uint64{1 << 20}, typ: 0, offset: uint64(n) << 22})
	}
	f.data = 16 << 20
	data := f.bytes()
	counter := &countingReader{r: bytes.NewReader(data)}
	info, err := Parse(t.Context(), counter, int64(len(data)), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !info.Complete() {
		t.Error("Complete() = false for a whole file")
	}
	if limit := int64(f.tableEnd()) + 2*windowSize; counter.bytes > limit {
		t.Errorf("Parse read %d bytes, the tensor table ends at %d", counter.bytes, f.tableEnd())
	}
	if len(data) <= f.tableEnd()+15<<20 {
		t.Fatalf("the file has %d bytes, too few after the tensor table for the test to mean anything", len(data))
	}
}

func TestQuantAndFileType(t *testing.T) {
	tests := []struct {
		name       string
		fileType   int64 // -1 leaves the key out
		file       string
		wantQuant  string
		wantOrigin Origin
		wantName   string
	}{
		{"file type and name agree", 15, "Tern-9B-Q4_K_M.gguf", "Q4_K_M", OriginMetadata, "Q4_K_M"},
		{"the name says more", 15, "Tern-9B-UD-Q4_K_XL.gguf", "Q4_K_M", OriginMetadata, "UD-Q4_K_XL"},
		{"file type only", 31, "tern.gguf", "IQ1_M", OriginMetadata, ""},
		{"unknown file type, name known", 999, "Tern-9B-Q5_K_M.gguf", "Q5_K_M", OriginFileName, "Q5_K_M"},
		{"guessed file type", 1024, "Tern-9B-IQ3_XXS.gguf", "IQ3_XXS", OriginFileName, "IQ3_XXS"},
		{"no file type", -1, "Tern-9B-BF16.gguf", "BF16", OriginFileName, "BF16"},
		{"unknown file type, no name", 999, "tern.gguf", "", OriginUnknown, ""},
		{"nothing", -1, "", "", OriginUnknown, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile(3).text("general.architecture", "tern")
			if tt.fileType >= 0 {
				f.u32("general.file_type", uint32(tt.fileType))
			}
			info, err := parseBytes(f.bytes(), tt.file)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info.Quant != tt.wantQuant || info.QuantOrigin != tt.wantOrigin || info.NameQuant != tt.wantName {
				t.Errorf("Quant = %q (%s), NameQuant = %q, want %q (%s), %q", info.Quant, info.QuantOrigin, info.NameQuant, tt.wantQuant, tt.wantOrigin, tt.wantName)
			}
			if info.HasFileType != (tt.fileType >= 0) {
				t.Errorf("HasFileType = %v", info.HasFileType)
			}
		})
	}
}

func TestFileTypeNames(t *testing.T) {
	want := map[uint32]string{
		0: "F32", 1: "F16", 2: "Q4_0", 3: "Q4_1", 7: "Q8_0", 8: "Q5_0", 9: "Q5_1", 10: "Q2_K",
		11: "Q3_K_S", 12: "Q3_K_M", 13: "Q3_K_L", 14: "Q4_K_S", 15: "Q4_K_M", 16: "Q5_K_S", 17: "Q5_K_M",
		18: "Q6_K", 19: "IQ2_XXS", 20: "IQ2_XS", 21: "Q2_K_S", 22: "IQ3_XS", 23: "IQ3_XXS", 24: "IQ1_S",
		25: "IQ4_NL", 26: "IQ3_S", 27: "IQ3_M", 28: "IQ2_S", 29: "IQ2_M", 30: "IQ4_XS", 31: "IQ1_M",
		32: "BF16", 36: "TQ1_0", 37: "TQ2_0", 38: "MXFP4_MOE",
	}
	for n := range uint32(64) {
		if got := fileTypeName(n); got != want[n] {
			t.Errorf("fileTypeName(%d) = %q, want %q", n, got, want[n])
		}
	}
	if got := fileTypeName(1024); got != "" {
		t.Errorf("fileTypeName(1024) = %q, want no name for a guessed type", got)
	}
	// Every name of the table is also a name that the file-name reader
	// knows, so the two sources can be compared.
	for n, name := range want {
		if got := quantFromName("Tern-" + name + ".gguf"); got != name {
			t.Errorf("file type %d: quantFromName does not read %q back, got %q", n, name, got)
		}
	}
}

func TestKind(t *testing.T) {
	tests := []struct {
		name       string
		typ        string // general.type; "-" leaves the key out
		arch       string
		file       string
		wantKind   Kind
		wantOrigin Origin
	}{
		{"model by type", "model", "tern", "Tern-9B-Q4_K_M.gguf", KindModel, OriginMetadata},
		{"projector by type mmproj", "mmproj", "clip", "mmproj-Tern-9B-F16.gguf", KindProjector, OriginMetadata},
		{"projector by type projector", "projector", "clip", "tern-vision.gguf", KindProjector, OriginMetadata},
		{"projector by architecture", "-", "clip", "tern-vision.gguf", KindProjector, OriginMetadata},
		{"projector by architecture with the type model", "model", "clip", "tern-vision.gguf", KindProjector, OriginMetadata},
		{"projector by name", "-", "tern", "Tern-9B-MMPROJ-f16.gguf", KindProjector, OriginFileName},
		{"the type wins over the name", "model", "tern", "mmproj-Tern-9B.gguf", KindModel, OriginMetadata},
		{"adapter", "adapter", "tern", "tern-lora.gguf", KindAdapter, OriginMetadata},
		{"another type", "imatrix", "", "tern.imatrix.gguf", KindOther, OriginMetadata},
		{"nothing says", "-", "tern", "Tern-9B.gguf", KindModel, OriginUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile(3)
			if tt.arch != "" {
				f.text("general.architecture", tt.arch)
			}
			if tt.typ != "-" {
				f.text("general.type", tt.typ)
			}
			info, err := parseBytes(f.bytes(), tt.file)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info.Kind != tt.wantKind || info.KindOrigin != tt.wantOrigin {
				t.Errorf("Kind = %s (%s), want %s (%s)", info.Kind, info.KindOrigin, tt.wantKind, tt.wantOrigin)
			}
		})
	}
}

func TestFactsNeedTheRightTypes(t *testing.T) {
	f := newTestFile(3)
	f.u32("general.architecture", 3)
	f.text("general.file_type", "Q4_K_M")
	f.i32("split.count", -3)
	f.text("general.sampling.temp", "hot")
	f.f32("general.sampling.top_p", float32(math.NaN()))
	f.f64("general.sampling.min_p", math.Inf(1))
	f.f32("general.sampling.top_k", 40)
	f.text("tokenizer.chat_template", "")
	info, err := parseBytes(f.bytes(), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Architecture != "" || info.HasFileType || info.SplitCount != 0 || info.HasChatTemplate {
		t.Errorf("Architecture = %q, HasFileType = %v, SplitCount = %d, HasChatTemplate = %v, want none", info.Architecture, info.HasFileType, info.SplitCount, info.HasChatTemplate)
	}
	if info.Sampling != (Sampling{}) {
		t.Errorf("Sampling = %+v, want nothing set", info.Sampling)
	}
}

func TestContextLengthTypes(t *testing.T) {
	tests := []struct {
		name string
		add  func(f *testFile)
		want int64
	}{
		{"uint32", func(f *testFile) { f.u32("tern.context_length", 131072) }, 131072},
		{"uint64", func(f *testFile) { f.u64("tern.context_length", 1<<40) }, 1 << 40},
		{"int32", func(f *testFile) { f.i32("tern.context_length", 8192) }, 8192},
		{"negative", func(f *testFile) { f.i32("tern.context_length", -1) }, 0},
		{"zero", func(f *testFile) { f.u32("tern.context_length", 0) }, 0},
		{"above int64", func(f *testFile) { f.u64("tern.context_length", math.MaxUint64) }, 0},
		{"text", func(f *testFile) { f.text("tern.context_length", "long") }, 0},
		{"another architecture", func(f *testFile) { f.u32("heron.context_length", 8192) }, 0},
		{"absent", func(f *testFile) {}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile(3).text("general.architecture", "tern")
			tt.add(f)
			info, err := parseBytes(f.bytes(), "")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info.ContextLength != tt.want {
				t.Errorf("ContextLength = %d, want %d", info.ContextLength, tt.want)
			}
		})
	}
}

func TestParseSplitSet(t *testing.T) {
	first := modelFile(3).u16("split.no", 0).u16("split.count", 3).i32("split.tensors.count", 12).bytes()
	info, err := parseBytes(first, "Osprey-70B-Q4_K_M-00001-of-00003.gguf")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.SplitNo != 0 || info.SplitCount != 3 {
		t.Errorf("SplitNo, SplitCount = %d, %d, want 0, 3", info.SplitNo, info.SplitCount)
	}
	want := []File{
		{Path: "Osprey-70B-Q4_K_M-00001-of-00003.gguf", Present: true, DiskBytes: int64(len(first)), StatedBytes: int64(len(first)), StatedExact: true},
		{Path: "Osprey-70B-Q4_K_M-00002-of-00003.gguf"},
		{Path: "Osprey-70B-Q4_K_M-00003-of-00003.gguf"},
	}
	if !slices.Equal(info.Files, want) {
		t.Errorf("Files = %+v, want %+v", info.Files, want)
	}
	if info.Complete() {
		t.Error("Complete() = true for one file of three")
	}
	if info.Quant != "Q4_K_M" || info.NameQuant != "Q4_K_M" {
		t.Errorf("Quant, NameQuant = %q, %q, want Q4_K_M for both", info.Quant, info.NameQuant)
	}

	// A later file of the set holds the split keys and nothing about the model.
	second := shardFile(1, 3).bytes()
	info, err = parseBytes(second, "Osprey-70B-Q4_K_M-00002-of-00003.GGUF")
	if err != nil {
		t.Fatalf("Parse of the second file: %v", err)
	}
	if info.SplitNo != 1 || info.SplitCount != 3 || info.Architecture != "" {
		t.Errorf("SplitNo, SplitCount, Architecture = %d, %d, %q", info.SplitNo, info.SplitCount, info.Architecture)
	}
	if len(info.Files) != 3 || info.Files[0].Path != "Osprey-70B-Q4_K_M-00001-of-00003.GGUF" || !info.Files[1].Present {
		t.Errorf("Files = %+v, want the set in order with the second present", info.Files)
	}
	if f := info.Files[1]; f.StatedBytes != int64(len(second)) || !f.StatedExact {
		t.Errorf("Files[1] states %d bytes (exact: %v), want %d and exact", f.StatedBytes, f.StatedExact, len(second))
	}
}

func TestSplitSetNeedsTheNameOfTheSet(t *testing.T) {
	first := modelFile(3).u16("split.no", 0).u16("split.count", 3).bytes()
	names := []string{
		"Osprey-70B.gguf",                    // renamed
		"Osprey-70B-00002-of-00003.gguf",     // the number of another file
		"Osprey-70B-00001-of-00004.gguf",     // the count of another set
		"Osprey-70B-1-of-3.gguf",             // not five digits
		"Osprey-70B-00001-of-00003",          // no extension
		"Osprey-70B-00001-of-00003.gguf.bak", // another extension
		"",
	}
	for _, name := range names {
		info, err := parseBytes(first, name)
		if err != nil {
			t.Fatalf("Parse(%q): %v", name, err)
		}
		if len(info.Files) != 1 || info.Files[0].Path != name || info.Complete() {
			t.Errorf("name %q: Files = %+v, Complete = %v, want only this file and an incomplete set", name, info.Files, info.Complete())
		}
	}

	// Without the split keys, a name of that form is the name of one file.
	info, err := parseBytes(modelFile(3).bytes(), "Osprey-70B-00001-of-00003.gguf")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(info.Files) != 1 || !info.Complete() {
		t.Errorf("Files = %+v, Complete = %v, want one complete file", info.Files, info.Complete())
	}
}

func TestSplitKeysAreChecked(t *testing.T) {
	tests := []struct {
		name string
		file *testFile
		want error
	}{
		{"count of one", newTestFile(3).u16("split.no", 0).u16("split.count", 1), nil},
		{"count of zero", newTestFile(3).u16("split.no", 0).u16("split.count", 0), nil},
		{"count at the limit", newTestFile(3).u16("split.no", 5).u16("split.count", maxSplitFiles), nil},
		{"count above the limit", newTestFile(3).u16("split.no", 0).u16("split.count", maxSplitFiles+1), ErrCorrupt},
		{"huge count", newTestFile(3).u64("split.count", math.MaxUint64), ErrCorrupt},
		{"number equal to the count", newTestFile(3).u16("split.no", 3).u16("split.count", 3), ErrCorrupt},
		{"number without a count", newTestFile(3).u16("split.no", 2), ErrCorrupt},
		{"huge number", newTestFile(3).u64("split.no", math.MaxUint64).u16("split.count", 3), ErrCorrupt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseBytes(tt.file.bytes(), "Osprey-00001-of-00003.gguf")
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestReadSplitSet(t *testing.T) {
	first := modelFile(3).u16("split.no", 0).u16("split.count", 3).bytes()
	second := shardFile(1, 3).bytes()
	third := shardFile(2, 3).bytes()
	names := []string{"Osprey-70B-IQ1_M-00001-of-00003.gguf", "Osprey-70B-IQ1_M-00002-of-00003.gguf", "Osprey-70B-IQ1_M-00003-of-00003.gguf"}
	set := map[string][]byte{names[0]: first, names[1]: second, names[2]: third}

	t.Run("complete", func(t *testing.T) {
		dir := writeFiles(t, set)
		info, err := Read(t.Context(), filepath.Join(dir, names[0]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		want := []File{
			{Path: filepath.Join(dir, names[0]), Present: true, DiskBytes: int64(len(first)), StatedBytes: int64(len(first)), StatedExact: true},
			{Path: filepath.Join(dir, names[1]), Present: true, DiskBytes: int64(len(second)), StatedBytes: int64(len(second)), StatedExact: true},
			{Path: filepath.Join(dir, names[2]), Present: true, DiskBytes: int64(len(third)), StatedBytes: int64(len(third)), StatedExact: true},
		}
		// The other files carry the time of the stat that Read made.
		for i := 1; i < len(want); i++ {
			if info.Files[i].ModTime.IsZero() {
				t.Errorf("file %d has no modification time", i+1)
			}
			want[i].ModTime = info.Files[i].ModTime
		}
		if !slices.Equal(info.Files, want) {
			t.Errorf("Files = %+v, want %+v", info.Files, want)
		}
		if total := int64(len(first) + len(second) + len(third)); info.DiskBytes != total || !info.Complete() {
			t.Errorf("DiskBytes = %d, Complete = %v, want %d, true", info.DiskBytes, info.Complete(), total)
		}
		if total := int64(len(first) + len(second) + len(third)); info.StatedBytes != total || !info.StatedExact {
			t.Errorf("StatedBytes = %d (exact: %v), want %d and exact", info.StatedBytes, info.StatedExact, total)
		}
		if info.Name != "Tern 9B" || info.NameQuant != "IQ1_M" {
			t.Errorf("Name = %q, NameQuant = %q", info.Name, info.NameQuant)
		}
	})

	t.Run("a file is missing", func(t *testing.T) {
		dir := writeFiles(t, map[string][]byte{names[0]: first, names[2]: third})
		info, err := Read(t.Context(), filepath.Join(dir, names[0]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if f := info.Files[1]; f.Present || f.DiskBytes != 0 || f.Path != filepath.Join(dir, names[1]) {
			t.Errorf("Files[1] = %+v, want not present", f)
		}
		if total := int64(len(first) + len(third)); info.DiskBytes != total || info.Complete() {
			t.Errorf("DiskBytes = %d, Complete = %v, want %d, false", info.DiskBytes, info.Complete(), total)
		}
	})

	t.Run("a later file is read", func(t *testing.T) {
		dir := writeFiles(t, set)
		info, err := Read(t.Context(), filepath.Join(dir, names[2]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if info.SplitNo != 2 || !info.Complete() || info.Files[0].Path != filepath.Join(dir, names[0]) {
			t.Errorf("SplitNo = %d, Complete = %v, Files = %+v", info.SplitNo, info.Complete(), info.Files)
		}
	})

	t.Run("a file of the set is a folder", func(t *testing.T) {
		dir := writeFiles(t, map[string][]byte{names[0]: first, names[2]: third})
		if err := os.Mkdir(filepath.Join(dir, names[1]), 0o700); err != nil {
			t.Fatal(err)
		}
		info, err := Read(t.Context(), filepath.Join(dir, names[0]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if info.Files[1].Present || info.Complete() {
			t.Errorf("Files[1] = %+v, want not present", info.Files[1])
		}
	})
}

func TestReadOneFile(t *testing.T) {
	data := modelFile(3).bytes()
	dir := writeFiles(t, map[string][]byte{"Tern-9B-Q4_K_M.gguf": data})
	path := filepath.Join(dir, "Tern-9B-Q4_K_M.gguf")
	info, err := Read(t.Context(), path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := []File{{Path: path, Present: true, DiskBytes: int64(len(data)), StatedBytes: int64(len(data)), StatedExact: true}}
	if !slices.Equal(info.Files, want) || !info.Complete() || info.DiskBytes != int64(len(data)) {
		t.Errorf("Files = %+v, Complete = %v, DiskBytes = %d", info.Files, info.Complete(), info.DiskBytes)
	}
	if info.Architecture != "tern" {
		t.Errorf("Architecture = %q, want tern", info.Architecture)
	}

	if _, err := Read(t.Context(), dir); !errors.Is(err, ErrNotGGUF) {
		t.Errorf("Read(folder): error = %v, want ErrNotGGUF", err)
	}
	other := writeFiles(t, map[string][]byte{"notes.gguf": []byte("These are notes, not a model.")})
	if _, err := Read(t.Context(), filepath.Join(other, "notes.gguf")); !errors.Is(err, ErrNotGGUF) {
		t.Errorf("Read(text file): error = %v, want ErrNotGGUF", err)
	}
	if _, err := Read(t.Context(), filepath.Join(dir, "none.gguf")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Read(missing file): error = %v, want fs.ErrNotExist", err)
	}
}

// rawHeader returns a file header with the given counts, and nothing after it.
func rawHeader(version uint32, tensors, pairs uint64) []byte {
	le := binary.LittleEndian
	out := make([]byte, headerSize)
	copy(out, magic)
	le.PutUint32(out[4:], version)
	le.PutUint64(out[8:], tensors)
	le.PutUint64(out[16:], pairs)
	return out
}

// rawPair returns the bytes of one pair with the key "k".
func rawPair(typ ValueType, value []byte) []byte {
	out := encString("k")
	out = binary.LittleEndian.AppendUint32(out, uint32(typ))
	return append(out, value...)
}

func TestParseErrors(t *testing.T) {
	le := binary.LittleEndian
	u64 := func(v uint64) []byte { return le.AppendUint64(nil, v) }
	one := func(body []byte) []byte { return append(rawHeader(3, 0, 1), body...) }
	// nest returns an array of arrays that is depth levels deep.
	nest := func(depth int) []byte {
		value := encArray(TypeUint8, 0, nil)
		for range depth - 1 {
			value = encArray(TypeArray, 1, value)
		}
		return value
	}
	// An array of strings that states more elements than any file holds.
	// The file after it repeats one word: the length of a string that ends
	// 1 MiB after it starts. So every element is 1 MiB, and the walk
	// reaches the limit of the reader after 256 elements.
	endless := one(rawPair(TypeArray, encArray(TypeString, 1<<40, nil)))
	megabyte := [8]byte(u64(1<<20 - 8))

	tests := []struct {
		name string
		data []byte
		size int64 // when set, the file repeats megabyte after data, up to this size
		want error
	}{
		{"empty", nil, 0, ErrTruncated},
		{"cut inside the magic", []byte("GG"), 0, ErrTruncated},
		{"short and not GGUF", []byte("BAS"), 0, ErrNotGGUF},
		{"another magic", append([]byte("BASALTMF"), make([]byte, 64)...), 0, ErrNotGGUF},
		{"magic in another case", append([]byte("gguf"), rawHeader(3, 0, 0)[4:]...), 0, ErrNotGGUF},
		{"old magic", append([]byte("GGML"), rawHeader(3, 0, 0)[4:]...), 0, ErrNotGGUF},
		{"cut inside the version", rawHeader(3, 0, 0)[:6], 0, ErrTruncated},
		{"cut inside the header", rawHeader(3, 0, 0)[:headerSize-1], 0, ErrTruncated},
		{"version 0", rawHeader(0, 0, 0), 0, ErrUnsupportedVersion},
		{"version 1", rawHeader(1, 0, 0), 0, ErrUnsupportedVersion},
		{"version 4", rawHeader(4, 0, 0), 0, ErrUnsupportedVersion},
		{"version 3 in big-endian", rawHeader(0x03000000, 0, 0), 0, ErrUnsupportedVersion},
		{"an unsupported version in a short file", rawHeader(9, 0, 0)[:8], 0, ErrUnsupportedVersion},
		{"one pair too many", rawHeader(3, 0, maxKVCount+1), 0, ErrCorrupt},
		{"huge pair count", rawHeader(3, 0, math.MaxUint64), 0, ErrCorrupt},
		{"more pairs than the file holds", rawHeader(3, 0, maxKVCount), 0, ErrTruncated},
		{"more tensors than the file holds", rawHeader(3, 1, 0), 0, ErrTruncated},
		{"huge tensor count", rawHeader(3, math.MaxUint64, 0), 0, ErrTruncated},
		{"key above the limit of the format", one(u64(maxKeyBytes + 1)), 0, ErrCorrupt},
		{"huge key", one(u64(math.MaxUint64)), 0, ErrCorrupt},
		{"key past the end of the file", one(u64(maxKeyBytes)), 0, ErrTruncated},
		{"long key past the end of the file", one(u64(maxStoredKeyBytes + 1)), 0, ErrTruncated},
		{"unknown value type", one(rawPair(13, nil)), 0, ErrCorrupt},
		{"huge value type", one(rawPair(math.MaxUint32, nil)), 0, ErrCorrupt},
		{"string past the end of the file", one(rawPair(TypeString, u64(10))), 0, ErrTruncated},
		{"long string past the end of the file", one(rawPair(TypeString, u64(maxKVBytes))), 0, ErrTruncated},
		{"string above the limit", one(rawPair(TypeString, u64(maxKVBytes+1))), 0, ErrCorrupt},
		{"huge string", one(rawPair(TypeString, u64(math.MaxUint64))), 0, ErrCorrupt},
		{"array of numbers past the end of the file", one(rawPair(TypeArray, encArray(TypeUint32, 1000, nil))), 0, ErrTruncated},
		{"short array of numbers past the end of the file", one(rawPair(TypeArray, encArray(TypeUint64, 3, make([]byte, 20)))), 0, ErrTruncated},
		{"array of numbers above the limit", one(rawPair(TypeArray, encArray(TypeUint64, maxKVBytes/8+1, nil))), 0, ErrCorrupt},
		{"huge array of numbers", one(rawPair(TypeArray, encArray(TypeUint8, math.MaxUint64, nil))), 0, ErrCorrupt},
		{"array count that overflows the size", one(rawPair(TypeArray, encArray(TypeUint64, 1<<61, nil))), 0, ErrCorrupt},
		{"huge array of strings", one(rawPair(TypeArray, encArray(TypeString, math.MaxUint64, make([]byte, 64)))), 0, ErrTruncated},
		{"short array of strings past the end of the file", one(rawPair(TypeArray, encArray(TypeString, 3, encString("only one")))), 0, ErrTruncated},
		{"long string in a short array past the end of the file", one(rawPair(TypeArray, encArray(TypeString, 2, u64(maxStoredStringBytes+1)))), 0, ErrTruncated},
		{"huge array of arrays", one(rawPair(TypeArray, encArray(TypeArray, math.MaxUint64, nest(1)))), 0, ErrTruncated},
		{"arrays nested to the limit", one(rawPair(TypeArray, nest(maxArrayDepth))), 0, nil},
		{"arrays nested too deep", one(rawPair(TypeArray, nest(maxArrayDepth+1))), 0, ErrCorrupt},
		{"unknown element type", one(rawPair(TypeArray, encArray(13, 1, make([]byte, 8)))), 0, ErrCorrupt},
		{"the same key twice", newTestFile(3).u32("tern.block_count", 1).u32("tern.block_count", 2).bytes(), 0, ErrCorrupt},
		{"block above the limit", endless, headerSize + maxKVBytes + 1<<20, ErrCorrupt},
		{"file ends inside a block under the limit", endless, 100 << 20, ErrTruncated},
	}
	kinds := []error{ErrNotGGUF, ErrUnsupportedVersion, ErrTruncated, ErrCorrupt}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			size := tt.size
			var r io.ReaderAt = bytes.NewReader(tt.data)
			if size == 0 {
				size = int64(len(tt.data))
			} else {
				r = repeating{head: tt.data, word: megabyte, size: size}
			}
			info, err := Parse(t.Context(), r, size, "Tern-9B-Q4_K_M.gguf")
			if tt.want == nil {
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Parse returned %+v, want an error", info)
			}
			for _, kind := range kinds {
				if got, want := errors.Is(err, kind), errors.Is(kind, tt.want); got != want {
					t.Errorf("errors.Is(%q, %q) = %v, want %v", err, kind, got, want)
				}
			}
		})
	}
}

// repeating is a file of size bytes that starts with head and then repeats
// word, so a test can state a large file without holding it.
type repeating struct {
	head []byte
	word [8]byte
	size int64
}

func (r repeating) ReadAt(p []byte, off int64) (int, error) {
	if off >= r.size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), r.size-off))
	for i := range n {
		at := off + int64(i)
		if at < int64(len(r.head)) {
			p[i] = r.head[at]
		} else {
			p[i] = r.word[(at-int64(len(r.head)))%8]
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// Every cut of a valid file is found: a cut before the end of the tensor
// table is an error, and a cut in the padding or the tensor data leaves the
// file incomplete.
func TestParseEveryTruncation(t *testing.T) {
	f := newTestFile(3)
	f.text("general.architecture", "tern").u32("tern.context_length", 4096)
	f.texts("general.tags", "a", "b").u32s("tern.rope.sections", 1, 2, 3)
	f.raw("nested", TypeArray, encArray(TypeArray, 1, encArray(TypeUint16, 2, make([]byte, 4))))
	f.texts("tokenizer.ggml.tokens", vocabulary(maxStoredArrayLen+5)...)
	f.f32s("tokenizer.ggml.scores", maxStoredArrayLen+5)
	f.text("tokenizer.chat_template", "{{ messages }}")
	f.tensors = 2
	data := f.bytes()
	whole, err := parseBytes(data, "")
	if err != nil {
		t.Fatalf("Parse of the whole file: %v", err)
	}
	if !whole.Complete() {
		t.Fatal("Complete() = false for the whole file")
	}
	end := f.tableEnd()
	for n := range len(data) {
		info, err := parseBytes(data[:n], "")
		if n < end {
			if !errors.Is(err, ErrTruncated) {
				t.Fatalf("cut at %d of %d: error = %v, want ErrTruncated", n, len(data), err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("cut at %d of %d: Parse: %v", n, len(data), err)
		}
		if info.Complete() || info.Files[0].StatedBytes != int64(len(data)) {
			t.Fatalf("cut at %d of %d: Complete() = %v, StatedBytes = %d", n, len(data), info.Complete(), info.Files[0].StatedBytes)
		}
	}
}

func TestParseInputShorterThanItsSize(t *testing.T) {
	data := modelFile(3).bytes()
	for _, have := range []int{0, 10, headerSize, headerSize + 50, len(data) / 2} {
		_, err := Parse(t.Context(), bytes.NewReader(data[:have]), int64(len(data)), "")
		if !errors.Is(err, ErrTruncated) {
			t.Errorf("input of %d bytes with a stated size of %d: error = %v, want ErrTruncated", have, len(data), err)
		}
	}
	if _, err := Parse(t.Context(), bytes.NewReader(data), -1, ""); !errors.Is(err, ErrTruncated) {
		t.Errorf("negative size: error = %v, want ErrTruncated", err)
	}
}

// failingReader fails every read that goes past limit.
type failingReader struct {
	data  []byte
	limit int64
	err   error
}

func (r failingReader) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > r.limit {
		return 0, r.err
	}
	return copy(p, r.data[off:]), nil
}

func TestParseReturnsTheReadError(t *testing.T) {
	data := modelFile(3).bytes()
	failure := errors.New("the disk went away")
	for _, limit := range []int64{0, headerSize} {
		_, err := Parse(t.Context(), failingReader{data: data, limit: limit, err: failure}, int64(len(data)), "")
		if !errors.Is(err, failure) {
			t.Errorf("reads fail after %d bytes: error = %v, want the read error", limit, err)
		}
		for _, kind := range []error{ErrNotGGUF, ErrUnsupportedVersion, ErrTruncated, ErrCorrupt} {
			if errors.Is(err, kind) {
				t.Errorf("reads fail after %d bytes: the read error is reported as %q", limit, kind)
			}
		}
	}
}

func TestHostileCountsDoNotAllocate(t *testing.T) {
	le := binary.LittleEndian
	u64 := func(v uint64) []byte { return le.AppendUint64(nil, v) }
	one := func(body []byte) []byte { return append(rawHeader(3, 0, 1), body...) }
	inputs := map[string][]byte{
		"huge pair count":       rawHeader(3, 0, math.MaxUint64),
		"most pairs allowed":    rawHeader(3, 0, maxKVCount),
		"huge tensor count":     rawHeader(3, math.MaxUint64, 0),
		"huge key":              one(u64(math.MaxUint64)),
		"huge string":           one(rawPair(TypeString, u64(1<<40))),
		"string under limit":    one(rawPair(TypeString, u64(maxKVBytes))),
		"huge array of numbers": one(rawPair(TypeArray, encArray(TypeUint64, 1<<40, nil))),
		"huge array of strings": one(rawPair(TypeArray, encArray(TypeString, 1<<40, make([]byte, 4096)))),
		"huge array of arrays":  one(rawPair(TypeArray, encArray(TypeArray, 1<<40, make([]byte, 4096)))),
	}
	const limit = 4 * windowSize
	for name, data := range inputs {
		t.Run(name, func(t *testing.T) {
			var err error
			got := allocated(func() { _, err = parseBytes(data, "") })
			if err == nil {
				t.Fatal("Parse accepted the input")
			}
			if got > limit {
				t.Errorf("Parse allocated %d bytes, want at most %d", got, limit)
			}
		})
	}
}

// A short array takes more memory than its bytes: every element has a slot.
// The space for stored values counts the slots, so a file of many short
// arrays cannot make the reader hold several times its size.
func TestManyShortArraysDoNotMultiplyMemory(t *testing.T) {
	const count = 60_000
	f := newTestFile(3)
	elems := make([]byte, maxStoredArrayLen)
	for n := range count {
		key := string([]byte{'a' + byte(n%26), 'a' + byte(n/26%26), 'a' + byte(n/676%26), 'a' + byte(n/17576)})
		f.raw(key, TypeArray, encArray(TypeUint8, maxStoredArrayLen, elems))
	}
	f.u32("tern.context_length", 4096)
	data := f.bytes()

	var info *Info
	var err error
	got := allocated(func() { info, err = parseBytes(data, "") })
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(info.Metadata) != count+1 {
		t.Fatalf("Metadata has %d keys, want %d", len(info.Metadata), count+1)
	}
	stored := 0
	for _, v := range info.Metadata {
		if _, ok := v.([]any); ok {
			stored++
		}
	}
	if want := maxStoredBytes / (maxStoredArrayLen * (1 + slotBytes)); stored != want {
		t.Errorf("stored %d arrays, want %d", stored, want)
	}
	// Without the count of the slots, the arrays alone take 61 MiB.
	if limit := uint64(24 << 20); got > limit {
		t.Errorf("Parse allocated %d bytes for a file of %d, want at most %d", got, len(data), limit)
	}
}

func TestErrorNamesTheKey(t *testing.T) {
	short := newTestFile(3).raw("tern.block_count", 13, nil).bytes()
	_, err := parseBytes(short, "")
	if err == nil || !strings.Contains(err.Error(), `key "tern.block_count"`) || !strings.Contains(err.Error(), "pair 1 of 1") {
		t.Errorf("error = %v, want it to name the pair and the key", err)
	}

	// A key that is too long to store is named by its length.
	long := newTestFile(3).raw(strings.Repeat("k", maxStoredKeyBytes+1), 13, nil).bytes()
	_, err = parseBytes(long, "")
	if err == nil || !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "a key of 257 bytes") || strings.Contains(err.Error(), "kkkk") {
		t.Errorf("error = %v, want it to name the key by its length", err)
	}
}
