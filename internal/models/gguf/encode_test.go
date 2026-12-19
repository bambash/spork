package gguf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"testing"
)

// A number that is not finite does not encode as JSON. The reader keeps its
// key and its type, and not its value.
func TestNumbersThatAreNotFiniteAreSkipped(t *testing.T) {
	nan32 := math.Float32bits(float32(math.NaN()))
	inf64 := math.Float64bits(math.Inf(-1))
	le := func(v uint64, size int) []byte {
		b := make([]byte, size)
		for n := range b {
			b[n] = byte(v >> (8 * n))
		}
		return b
	}
	f := newTestFile(3)
	f.f32("a.nan", float32(math.NaN()))
	f.f64("a.inf", math.Inf(1))
	f.f32("a.finite", 0.5)
	f.raw("b.floats", TypeArray, encArray(TypeFloat32, 3, bytes.Join([][]byte{
		le(uint64(math.Float32bits(1)), 4), le(uint64(nan32), 4), le(uint64(math.Float32bits(2)), 4),
	}, nil)))
	f.raw("b.doubles", TypeArray, encArray(TypeFloat64, 2, bytes.Join([][]byte{le(inf64, 8), le(math.Float64bits(3), 8)}, nil)))
	f.raw("b.finite", TypeArray, encArray(TypeFloat64, 1, le(math.Float64bits(3), 8)))
	f.u32("c.after", 7)

	info, err := parseBytes(f.bytes(), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := Metadata{
		"a.nan":     Skipped{Type: TypeFloat32},
		"a.inf":     Skipped{Type: TypeFloat64},
		"a.finite":  float32(0.5),
		"b.floats":  Skipped{Type: TypeArray, ElemType: TypeFloat32, Len: 3},
		"b.doubles": Skipped{Type: TypeArray, ElemType: TypeFloat64, Len: 2},
		"b.finite":  []any{float64(3)},
		"c.after":   uint32(7),
	}
	if !reflect.DeepEqual(info.Metadata, want) {
		t.Errorf("Metadata = %#v, want %#v", info.Metadata, want)
	}
	if _, ok := info.Metadata.Float("a.nan"); ok {
		t.Error("Float returned a number that is not finite")
	}
	if _, err := json.Marshal(info); err != nil {
		t.Errorf("the Info does not encode as JSON: %v", err)
	}
}

func TestInfoEncodesAsJSON(t *testing.T) {
	// A string of a GGUF file need not be UTF-8.
	model := modelFile(3).text("general.description", "caf\xe9").f32s("tern.scales", 4)
	inputs := map[string][]byte{
		"Tern-9B-Q4_K_M.gguf":                   model.bytes(),
		"Osprey-70B-Q4_K_M-00002-of-00003.gguf": shardFile(1, 3).bytes(),
		"empty.gguf":                            newTestFile(2).bytes(),
	}
	for name, data := range inputs {
		info, err := parseBytes(data, name)
		if err != nil {
			t.Fatalf("%s: Parse: %v", name, err)
		}
		text, err := json.Marshal(info)
		if err != nil {
			t.Fatalf("%s: the Info does not encode as JSON: %v", name, err)
		}
		var back struct {
			Kind      Kind
			DiskBytes int64
			Files     []File
		}
		if err := json.Unmarshal(text, &back); err != nil {
			t.Fatalf("%s: the JSON of the Info does not decode: %v", name, err)
		}
		if back.Kind != info.Kind || back.DiskBytes != int64(len(data)) || len(back.Files) != len(info.Files) {
			t.Errorf("%s: the JSON of the Info gives %+v", name, back)
		}
	}
}

func TestStatedBytesIsNotKnown(t *testing.T) {
	data := modelFile(3).bytes()
	info, err := parseBytes(data, "Tern-9B-Q4_K_M.gguf")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.StatedBytes != 0 || info.DiskBytes != int64(len(data)) {
		t.Errorf("StatedBytes, DiskBytes = %d, %d, want 0 and %d", info.StatedBytes, info.DiskBytes, len(data))
	}
}

// cancelAfter is a reader that ends a context after a number of reads.
type cancelAfter struct {
	r      *bytes.Reader
	reads  int
	cancel context.CancelFunc
}

func (c *cancelAfter) ReadAt(p []byte, off int64) (int, error) {
	if c.reads--; c.reads < 0 {
		c.cancel()
	}
	return c.r.ReadAt(p, off)
}

func TestParseStopsWhenTheContextEnds(t *testing.T) {
	// A vocabulary of several windows, so the walk fills the window often.
	f := newTestFile(3)
	f.texts("tokenizer.ggml.tokens", vocabulary(40000)...)
	f.text("general.name", "Tern 9B")
	data := f.bytes()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Parse(ctx, bytes.NewReader(data), int64(len(data)), ""); !errors.Is(err, context.Canceled) {
		t.Errorf("Parse with a context that ended: error = %v, want context.Canceled", err)
	}

	// The context ends while the walk is inside the long array.
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	reader := &cancelAfter{r: bytes.NewReader(data), reads: 3, cancel: cancel}
	_, err := Parse(ctx, reader, int64(len(data)), "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Parse with a context that ends in the walk: error = %v, want context.Canceled", err)
	}
	for _, kind := range []error{ErrNotGGUF, ErrUnsupportedVersion, ErrTruncated, ErrCorrupt} {
		if errors.Is(err, kind) {
			t.Errorf("the error %q of a context has the kind %q", err, kind)
		}
	}
	if windows := len(data) / windowSize; windows < 5 {
		t.Fatalf("the test file has %d windows, want more than the reads before the end", windows)
	}
}

func TestReadStopsWhenTheContextEnds(t *testing.T) {
	names := []string{"Osprey-70B-Q4_K_M-00001-of-00002.gguf", "Osprey-70B-Q4_K_M-00002-of-00002.gguf"}
	first := modelFile(3)
	first.u16("split.no", 0).u16("split.count", 2)
	dir := writeFiles(t, map[string][]byte{names[0]: first.bytes(), names[1]: shardFile(1, 2).bytes()})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, filepath.Join(dir, names[0])); !errors.Is(err, context.Canceled) {
		t.Errorf("Read with a context that ended: error = %v, want context.Canceled", err)
	}
	if info, err := Read(t.Context(), filepath.Join(dir, names[0])); err != nil || !info.Complete() {
		t.Errorf("Read: %v, %v, want a complete set", info, err)
	}
}
