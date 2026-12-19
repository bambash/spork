package gguf

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"testing"
)

// FuzzParse checks that Parse does not panic on any input, that every error
// has one of the four kinds, and that the facts of an accepted file agree
// with each other and with the limits of the reader.
func FuzzParse(f *testing.F) {
	model := modelFile(3).bytes()
	inner := encArray(TypeUint8, 2, []byte{1, 2})
	seeds := []struct {
		data []byte
		name string
	}{
		{model, "Tern-9B-Q4_K_M.gguf"},
		{modelFile(2).bytes(), "tern.gguf"},
		{model[:len(model)/2], "Tern-9B-Q4_K_M.gguf"},
		{model[:headerSize+3], ""},
		{shardFile(1, 3).bytes(), "Osprey-70B-Q8_0-00002-of-00003.gguf"},
		{modelFile(3).u16("split.no", 0).u16("split.count", 3).bytes(), "Osprey-70B-UD-IQ1_M-00001-of-00003.gguf"},
		{newTestFile(3).text("general.architecture", "clip").text("general.type", "mmproj").bytes(), "mmproj-Tern-9B-f16.gguf"},
		{newTestFile(3).u8("a", 1).i8("b", -1).u16("c", 2).i16("d", -2).u64("e", 3).i64("f", -3).f64("g", 0.5).flag("h", true).bytes(), ""},
		{newTestFile(3).raw("nested", TypeArray, encArray(TypeArray, 2, append(inner, inner...))).u32s("short", 1, 2).bytes(), ""},
		{newTestFile(3).u32("general.file_type", 999).u16("split.count", 2000).bytes(), "Tern-9B-BF16.gguf"},
		{newTestFile(3).f32("nan", float32(math.NaN())).f64("inf", math.Inf(1)).raw("infs", TypeArray, encArray(TypeFloat32, 1, []byte{0, 0, 0x80, 0x7f})).bytes(), ""},
		{rawHeader(3, 0, math.MaxUint64), ""},
		{rawHeader(3, math.MaxUint64, 0), ""},
		{rawHeader(1, 0, 0), ""},
		{rawHeader(0x03000000, 0, 0), ""},
		{append(rawHeader(3, 0, 1), rawPair(TypeString, encString("cut"))[:15]...), ""},
		{append(rawHeader(3, 0, 1), rawPair(TypeArray, encArray(TypeString, math.MaxUint64, make([]byte, 64)))...), ""},
		{append(rawHeader(3, 0, 1), rawPair(TypeArray, encArray(TypeUint64, 1<<61, nil))...), ""},
		{append(rawHeader(3, 0, 1), rawPair(13, nil)...), ""},
		{[]byte("GG"), ""},
		{[]byte("BASALTMF"), "Tern-9B-NVFP4.basalt"},
		{nil, ""},
	}
	for _, seed := range seeds {
		f.Add(seed.data, seed.name)
	}

	f.Fuzz(func(t *testing.T, data []byte, name string) {
		info, err := parseBytes(data, name)
		if err != nil {
			checkError(t, err)
		} else {
			checkInfo(t, info, data, name)
		}

		// An input that is shorter than the size it is given with must
		// fail in the same typed way, and never read out of range.
		if _, err := Parse(t.Context(), bytes.NewReader(data), int64(len(data))+1+int64(len(name)), name); err != nil {
			checkError(t, err)
		}
	})
}

// checkError fails the test when err is not one of the errors of the package.
func checkError(t *testing.T, err error) {
	t.Helper()
	kinds := 0
	for _, kind := range []error{ErrNotGGUF, ErrUnsupportedVersion, ErrTruncated, ErrCorrupt} {
		if errors.Is(err, kind) {
			kinds++
		}
	}
	if kinds != 1 {
		t.Fatalf("the error %q has %d of the kinds of the package, want 1", err, kinds)
	}
}

// checkInfo fails the test when the facts of info do not agree with each
// other, with the input, or with the limits of the reader.
func checkInfo(t *testing.T, info *Info, data []byte, name string) {
	t.Helper()
	size := int64(len(data))
	if info.Version != 2 && info.Version != 3 {
		t.Fatalf("Version = %d", info.Version)
	}
	if info.TensorCount < 0 || info.TensorCount > size/minTensorInfoBytes {
		t.Fatalf("TensorCount = %d in a file of %d bytes", info.TensorCount, size)
	}
	if info.ContextLength < 0 {
		t.Fatalf("ContextLength = %d", info.ContextLength)
	}

	switch info.Kind {
	case KindModel, KindProjector, KindAdapter, KindOther:
	default:
		t.Fatalf("Kind = %q", info.Kind)
	}
	switch info.KindOrigin {
	case OriginMetadata, OriginFileName:
	case OriginUnknown:
		if info.Kind != KindModel {
			t.Fatalf("Kind = %q with an unknown origin", info.Kind)
		}
	default:
		t.Fatalf("KindOrigin = %q", info.KindOrigin)
	}

	switch info.QuantOrigin {
	case OriginMetadata:
		if !info.HasFileType || info.Quant == "" || info.Quant != fileTypeName(info.FileType) {
			t.Fatalf("Quant = %q from the file type %d (has %v)", info.Quant, info.FileType, info.HasFileType)
		}
	case OriginFileName:
		if info.Quant == "" || info.Quant != info.NameQuant {
			t.Fatalf("Quant = %q from the file name, NameQuant = %q", info.Quant, info.NameQuant)
		}
	case OriginUnknown:
		if info.Quant != "" || info.NameQuant != "" {
			t.Fatalf("Quant = %q, NameQuant = %q with an unknown origin", info.Quant, info.NameQuant)
		}
	default:
		t.Fatalf("QuantOrigin = %q", info.QuantOrigin)
	}

	if info.SplitCount < 0 || info.SplitCount > maxSplitFiles || info.SplitNo < 0 || info.SplitNo >= max(1, info.SplitCount) {
		t.Fatalf("SplitNo = %d, SplitCount = %d", info.SplitNo, info.SplitCount)
	}
	if len(info.Files) != 1 && len(info.Files) != info.SplitCount {
		t.Fatalf("%d files in a set of %d", len(info.Files), info.SplitCount)
	}
	this := info.Files[0]
	if len(info.Files) > 1 {
		this = info.Files[info.SplitNo]
	}
	if want := (File{Path: name, Present: true, DiskBytes: size}); this != want {
		t.Fatalf("the entry of the input is %+v, want %+v", this, want)
	}
	present := 0
	for _, file := range info.Files {
		if file.Present {
			present++
		}
	}
	if present != 1 || info.DiskBytes != size || info.StatedBytes != 0 {
		t.Fatalf("%d files present, DiskBytes = %d, StatedBytes = %d, want 1, %d and 0", present, info.DiskBytes, info.StatedBytes, size)
	}
	if info.Complete() != (info.SplitCount <= 1) {
		t.Fatalf("Complete() = %v for a set of %d files", info.Complete(), info.SplitCount)
	}

	for _, v := range []*float64{info.Sampling.Temperature, info.Sampling.TopP, info.Sampling.MinP} {
		if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
			t.Fatalf("a sampling default is %v", *v)
		}
	}

	if len(info.Metadata) > maxKVCount {
		t.Fatalf("Metadata has %d keys", len(info.Metadata))
	}
	var stored int
	for key, v := range info.Metadata {
		if len(key) > maxStoredKeyBytes {
			t.Fatalf("a stored key has %d bytes", len(key))
		}
		stored += checkValue(t, key, v, true)
	}
	if stored > maxStoredBytes {
		t.Fatalf("the stored values take %d bytes, the limit is %d", stored, maxStoredBytes)
	}
	if _, err := json.Marshal(info); err != nil {
		t.Fatalf("the Info does not encode as JSON: %v", err)
	}
}

// checkValue fails the test when v is not a value that Metadata can hold. It
// returns the bytes of the strings in v.
func checkValue(t *testing.T, key string, v any, top bool) int {
	t.Helper()
	switch v := v.(type) {
	case uint8, int8, uint16, int16, uint32, int32, bool, uint64, int64:
		return 0
	case float32, float64:
		if !isFinite(v) {
			t.Fatalf("key %q: a stored number is %v", key, v)
		}
		return 0
	case string:
		if len(v) > maxStoredStringBytes {
			t.Fatalf("key %q: a stored string has %d bytes", key, len(v))
		}
		return len(v)
	case []any:
		if !top || len(v) > maxStoredArrayLen {
			t.Fatalf("key %q: a stored array has %d elements (top level: %v)", key, len(v), top)
		}
		total := 0
		for _, elem := range v {
			total += checkValue(t, key, elem, false)
		}
		return total
	case Skipped:
		number := v.Type == TypeFloat32 || v.Type == TypeFloat64
		if !top || (v.Type != TypeString && v.Type != TypeArray && !number) || (number && (v.Len != 0 || v.ElemType != 0)) {
			t.Fatalf("key %q: the skipped value %+v (top level: %v)", key, v, top)
		}
		return 0
	}
	t.Fatalf("key %q: a value of the Go type %T", key, v)
	return 0
}
