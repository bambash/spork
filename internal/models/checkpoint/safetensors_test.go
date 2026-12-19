package checkpoint

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func parseBytes(data []byte) (*Header, error) {
	return ParseHeader(context.Background(), bytes.NewReader(data), int64(len(data)))
}

// entry returns the text of one tensor entry of a header.
func entry(dtype, shape, offsets string) string {
	return fmt.Sprintf(`{"dtype":%q,"shape":%s,"data_offsets":%s}`, dtype, shape, offsets)
}

func TestParseHeader(t *testing.T) {
	data := weightFile(map[string]string{"format": "pt"}, ternShardOne()...)
	h, err := parseBytes(data)
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	const dataBytes = 64*16*2 + 16*16*2 + 16*4
	if h.DataBytes != dataBytes || h.HeaderBytes != int64(len(data))-lengthBytes-dataBytes || h.HeaderBytes%8 != 0 {
		t.Errorf("HeaderBytes, DataBytes = %d, %d in a file of %d bytes", h.HeaderBytes, h.DataBytes, len(data))
	}
	if h.Tensors != 3 || h.Params != 64*16+16*16+16 {
		t.Errorf("Tensors, Params = %d, %d, want 3, %d", h.Tensors, h.Params, 64*16+16*16+16)
	}
	if want := map[string]int64{"BF16": 64*16 + 16*16, "F32": 16}; !maps.Equal(h.ParamsByDType, want) {
		t.Errorf("ParamsByDType = %v, want %v", h.ParamsByDType, want)
	}
	if want := map[string]string{"format": "pt"}; !maps.Equal(h.Metadata, want) {
		t.Errorf("Metadata = %v, want %v", h.Metadata, want)
	}
}

func TestParseHeaderAccepts(t *testing.T) {
	f32 := entry("F32", "[1]", "[0,4]")
	tests := []struct {
		name       string
		header     string
		dataBytes  int
		wantParams int64
		wantCount  int64
	}{
		{"no tensor", `{}`, 0, 0, 0},
		{"only metadata", `{"__metadata__":{"format":"pt"}}`, 0, 0, 0},
		{"metadata of null", `{"__metadata__":null,"a":` + f32 + `}`, 4, 1, 1},
		{"a single value", `{"a":` + entry("F64", "[]", "[0,8]") + `}`, 8, 1, 1},
		{"a dimension of 0", `{"a":` + entry("F32", "[0,5]", "[0,0]") + `}`, 0, 0, 1},
		{"a dimension of 0 after large ones", `{"a":` + entry("F32", "[4294967296,4294967296,0]", "[0,0]") + `}`, 0, 0, 1},
		{"a dimension of 0 before large ones", `{"a":` + entry("F32", "[0,4294967296,4294967296]", "[4,4]") + `}`, 4, 0, 1},
		{"another member in an entry", `{"a":{"note":{"x":[1,"y",null]},"dtype":"F32","shape":[1],"data_offsets":[0,4]}}`, 4, 1, 1},
		{"members in another order", `{"a":{"data_offsets":[0,4],"shape":[1],"dtype":"F32"}}`, 4, 1, 1},
		{"data after the tensors", `{"a":` + f32 + `}`, 64, 1, 1},
		{"a gap between the tensors", `{"a":` + f32 + `,"b":` + entry("F32", "[1]", "[8,12]") + `}`, 12, 2, 2},
		{"tensors out of order", `{"b":` + entry("F32", "[1]", "[4,8]") + `,"a":` + f32 + `}`, 8, 2, 2},
		{"white space", "{\n\t\"a\" : { \"dtype\" : \"F32\" , \"shape\" : [ 1 ] , \"data_offsets\" : [ 0 , 4 ] }\r\n}  \n", 4, 1, 1},
		{"escaped keys", `{"\u005f_metadata__":{"format":"pt"},"a":{"dt\u0079pe":"F32","shape":[1],"data_offsets":[0,4]}}`, 4, 1, 1},
		{"a long tensor name", `{"` + strings.Repeat("n", 4*maxKeyBytes) + `":` + f32 + `}`, 4, 1, 1},
		{"an empty tensor name", `{"":` + f32 + `}`, 4, 1, 1},
		{"every known dtype", `{` +
			`"a":` + entry("BOOL", "[3]", "[0,3]") + `,"b":` + entry("U8", "[3]", "[3,6]") + `,"c":` + entry("I8", "[2]", "[6,8]") +
			`,"d":` + entry("F8_E5M2", "[4]", "[8,12]") + `,"e":` + entry("F8_E4M3", "[4]", "[12,16]") +
			`,"f":` + entry("I16", "[2]", "[16,20]") + `,"g":` + entry("U16", "[2]", "[20,24]") + `,"h":` + entry("F16", "[2]", "[24,28]") +
			`,"i":` + entry("BF16", "[2]", "[28,32]") + `,"j":` + entry("I32", "[2]", "[32,40]") + `,"k":` + entry("U32", "[2]", "[40,48]") +
			`,"l":` + entry("F32", "[2]", "[48,56]") + `,"m":` + entry("I64", "[2]", "[56,72]") + `,"n":` + entry("U64", "[2]", "[72,88]") +
			`,"o":` + entry("F64", "[2]", "[88,104]") + `}`, 104, 36, 15},
		// A dtype that the reader does not know: an element takes a bit at least.
		{"an unknown dtype of half bytes", `{"a":` + entry("F4", "[16]", "[0,8]") + `}`, 8, 16, 1},
		{"an unknown dtype of bits", `{"a":` + entry("B1", "[8,8]", "[0,8]") + `}`, 8, 64, 1},
		{"an unknown dtype of bits, not a whole byte", `{"a":` + entry("B1", "[57]", "[0,8]") + `}`, 8, 57, 1},
		{"an unknown dtype of many bytes", `{"a":` + entry("C128", "[2]", "[0,32]") + `}`, 32, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, err := parseBytes(rawWeightFile(tt.header, tt.dataBytes))
			if err != nil {
				t.Fatalf("ParseHeader: %v", err)
			}
			if h.Params != tt.wantParams || h.Tensors != tt.wantCount {
				t.Errorf("Params, Tensors = %d, %d, want %d, %d", h.Params, h.Tensors, tt.wantParams, tt.wantCount)
			}
			var sum int64
			for _, params := range h.ParamsByDType {
				sum += params
			}
			if sum != h.Params {
				t.Errorf("ParamsByDType = %v, which does not add up to %d", h.ParamsByDType, h.Params)
			}
			if h.HeaderBytes != int64(len(tt.header)) || h.DataBytes != int64(tt.dataBytes) {
				t.Errorf("HeaderBytes, DataBytes = %d, %d, want %d, %d", h.HeaderBytes, h.DataBytes, len(tt.header), tt.dataBytes)
			}
		})
	}
}

func TestParseHeaderErrors(t *testing.T) {
	f32 := entry("F32", "[1]", "[0,4]")
	one := func(text string) []byte { return rawWeightFile(`{"a":`+text+`}`, 4) }
	var manyDTypes []string
	for n := range maxDTypes + 1 {
		manyDTypes = append(manyDTypes, fmt.Sprintf(`"t%d":%s`, n, entry(fmt.Sprintf("X%d", n), "[0]", "[0,0]")))
	}
	valid := weightFile(nil, ternShardOne()...)

	tests := []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, ErrTruncated},
		{"cut inside the length", valid[:5], ErrTruncated},
		{"the length and nothing more", valid[:lengthBytes], ErrTruncated},
		{"cut inside the header", valid[:lengthBytes+20], ErrTruncated},
		{"cut inside the data", valid[:len(valid)-1], ErrTruncated},
		{"a length of 0", withLength(0, ""), ErrCorrupt},
		{"a length of 0 before an object", withLength(0, "{}"), ErrCorrupt},
		{"a file of zero bytes", make([]byte, 4096), ErrCorrupt},
		{"a text file", []byte("version https://example.invalid/spec/v1\nsize 123\n"), ErrNotSafetensors},
		{"a file of another format", append([]byte("GGUF\x03\x00\x00\x00"), make([]byte, 64)...), ErrNotSafetensors},
		{"a header that is an array", rawWeightFile(`[1,2]`, 0), ErrNotSafetensors},
		{"a header that starts with white space", rawWeightFile(` {}`, 0), ErrNotSafetensors},
		{"a huge length", withLength(1<<40, "{}"), ErrCorrupt},
		{"the largest length", withLength(math.MaxUint64, "{}"), ErrCorrupt},
		{"a length above the limit", withLength(maxHeaderBytes+1, "{}"), ErrCorrupt},
		{"a length at the limit in a short file", withLength(maxHeaderBytes, "{}"), ErrTruncated},
		{"a length that is one too long", withLength(3, "{}"), ErrTruncated},
		{"an object that does not end", rawWeightFile(`{"a":`+f32, 4), ErrCorrupt},
		{"text after the object", rawWeightFile(`{"a":`+f32+`} x`, 4), ErrCorrupt},
		{"a comma after the last entry", rawWeightFile(`{"a":`+f32+`,}`, 4), ErrCorrupt},
		{"an entry that is a number", one(`7`), ErrCorrupt},
		{"an entry that is an array", one(`["F32",[1],[0,4]]`), ErrCorrupt},
		{"an entry of null", one(`null`), ErrCorrupt},
		{"an entry without dtype", one(`{"shape":[1],"data_offsets":[0,4]}`), ErrCorrupt},
		{"an entry without shape", one(`{"dtype":"F32","data_offsets":[0,4]}`), ErrCorrupt},
		{"an entry without data_offsets", one(`{"dtype":"F32","shape":[1]}`), ErrCorrupt},
		{"an empty entry", one(`{}`), ErrCorrupt},
		{"dtype twice", one(`{"dtype":"F32","dtype":"F32","shape":[1],"data_offsets":[0,4]}`), ErrCorrupt},
		{"shape twice", one(`{"dtype":"F32","shape":[1],"shape":[1],"data_offsets":[0,4]}`), ErrCorrupt},
		{"data_offsets twice", one(`{"dtype":"F32","shape":[1],"data_offsets":[0,4],"data_offsets":[0,4]}`), ErrCorrupt},
		{"a dtype that is a number", one(`{"dtype":32,"shape":[1],"data_offsets":[0,4]}`), ErrCorrupt},
		{"an empty dtype", one(entry("", "[1]", "[0,4]")), ErrCorrupt},
		{"a long dtype", one(entry(strings.Repeat("F", maxDTypeBytes+1), "[1]", "[0,4]")), ErrCorrupt},
		{"more dtypes than the limit", rawWeightFile(`{`+strings.Join(manyDTypes, ",")+`}`, 0), ErrCorrupt},
		{"a shape that is a number", one(entry("F32", "1", "[0,4]")), ErrCorrupt},
		{"a negative dimension", one(entry("F32", "[-1]", "[0,4]")), ErrCorrupt},
		{"a dimension with a fraction", one(entry("F32", "[1.0]", "[0,4]")), ErrCorrupt},
		{"a dimension with an exponent", one(entry("F32", "[1e0]", "[0,4]")), ErrCorrupt},
		{"a dimension that is a string", one(entry("F32", `["1"]`, "[0,4]")), ErrCorrupt},
		{"a dimension of null", one(entry("F32", "[null]", "[0,4]")), ErrCorrupt},
		{"a dimension above 64 bits", one(entry("F32", "[18446744073709551616]", "[0,4]")), ErrCorrupt},
		{"a shape above 64 bits", one(entry("F32", "[4294967296,4294967296,16]", "[0,4]")), ErrCorrupt},
		{"a shape above 64 bits of an unknown dtype", one(entry("X", "[4294967296,4294967296,16]", "[0,4]")), ErrCorrupt},
		{"data_offsets that is a number", one(entry("F32", "[1]", "4")), ErrCorrupt},
		{"no data offset", one(entry("F32", "[1]", "[]")), ErrCorrupt},
		{"one data offset", one(entry("F32", "[1]", "[4]")), ErrCorrupt},
		{"three data offsets", one(entry("F32", "[1]", "[0,4,8]")), ErrCorrupt},
		{"a negative data offset", one(entry("F32", "[1]", "[-4,0]")), ErrCorrupt},
		{"data offsets that run back", one(entry("F32", "[0]", "[4,0]")), ErrCorrupt},
		{"data after the end of the file", one(entry("F32", "[2]", "[0,8]")), ErrTruncated},
		{"data far after the end of the file", one(entry("U8", "[4611686018427387904]", "[0,4611686018427387904]")), ErrTruncated},
		{"a start far after the end of the file", one(entry("F32", "[0]", "[4611686018427387904,4611686018427387904]")), ErrTruncated},
		// The walk goes on after a tensor whose data is not there, so a
		// header with such a tensor and with damage is reported as damaged.
		{"data after the end of the file, with a wrong shape", one(entry("F32", "[1]", "[0,18446744073709551615]")), ErrCorrupt},
		{"data after the end of the file, before a tensor with a wrong shape", rawWeightFile(`{"a":`+entry("F32", "[2]", "[0,8]")+`,"b":`+entry("F32", "[3]", "[8,12]")+`}`, 4), ErrCorrupt},
		{"data after the end of the file, before text that is not JSON", rawWeightFile(`{"a":`+entry("F32", "[2]", "[0,8]")+`,"b":}`, 4), ErrCorrupt},
		{"data after the end of the file, in tensors that overlap", rawWeightFile(`{"a":`+entry("F32", "[2]", "[0,8]")+`,"b":`+entry("F32", "[2]", "[0,8]")+`}`, 4), ErrCorrupt},
		{"a size that 63 bits do not count", one(entry("F32", "[0]", "[18446744073709551615,18446744073709551615]")), ErrCorrupt},
		{"a size that 63 bits do not count, by the header", one(entry("F32", "[0]", "[9223372036854775800,9223372036854775800]")), ErrCorrupt},
		{"more parameters than 63 bits count", one(entry("U8", "[18446744073709551615]", "[0,18446744073709551615]")), ErrCorrupt},
		{"two tensors of 2^63 bytes in the same place", rawWeightFile(`{"a":`+entry("F64", "[1152921504606846976]", "[0,9223372036854775808]")+`,"b":`+entry("F64", "[1152921504606846976]", "[0,9223372036854775808]")+`}`, 4), ErrCorrupt},
		{"more elements than the data holds", one(entry("F32", "[2]", "[0,4]")), ErrCorrupt},
		{"fewer elements than the data holds", one(entry("F16", "[1]", "[0,4]")), ErrCorrupt},
		{"data that is no whole element", one(entry("F32", "[1]", "[0,3]")), ErrCorrupt},
		{"a huge shape for a small tensor", one(entry("F32", "[1000000,1000000]", "[0,4]")), ErrCorrupt},
		{"more bits than the data holds", one(entry("B1", "[33]", "[0,4]")), ErrCorrupt},
		{"a huge shape of an unknown dtype", one(entry("B1", "[18446744073709551615]", "[0,4]")), ErrCorrupt},
		{"two tensors in the same bytes", rawWeightFile(`{"a":`+f32+`,"b":`+f32+`}`, 4), ErrCorrupt},
		{"two tensors that share four bytes", rawWeightFile(`{"a":`+entry("U8", "[6]", "[0,6]")+`,"b":`+entry("U8", "[6]", "[2,8]")+`}`, 8), ErrCorrupt},
		{"metadata that is a number", rawWeightFile(`{"__metadata__":7}`, 0), ErrCorrupt},
		{"metadata that is a string", rawWeightFile(`{"__metadata__":"pt"}`, 0), ErrCorrupt},
		{"metadata that is an array", rawWeightFile(`{"__metadata__":[]}`, 0), ErrCorrupt},
		{"a value that nests too deep", one(`{"note":` + strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth) + `,"dtype":"F32","shape":[1],"data_offsets":[0,4]}`), ErrCorrupt},
		{"a control character in a name", rawWeightFile("{\"a\x01\":"+f32+"}", 4), ErrCorrupt},
		{"a wrong escape in a name", rawWeightFile(`{"a\x":`+f32+`}`, 4), ErrCorrupt},
		{"a key without quotes", rawWeightFile(`{a:`+f32+`}`, 4), ErrCorrupt},
		{"a wrong word in a skipped value", one(`{"note":nil,"dtype":"F32","shape":[1],"data_offsets":[0,4]}`), ErrCorrupt},
	}
	kinds := []error{ErrNotCheckpoint, ErrNotSafetensors, ErrTruncated, ErrCorrupt}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, err := parseBytes(tt.data)
			if err == nil {
				t.Fatalf("ParseHeader returned %+v, want an error", h)
			}
			for _, kind := range kinds {
				if got, want := errors.Is(err, kind), errors.Is(kind, tt.want); got != want {
					t.Errorf("errors.Is(%q, %q) = %v, want %v", err, kind, got, want)
				}
			}
		})
	}
}

// Every cut of a valid file must be reported as truncated: the length names
// the header, and the header names the data.
func TestParseHeaderEveryTruncation(t *testing.T) {
	data := weightFile(map[string]string{"format": "pt"}, ternShardTwo()...)
	if _, err := parseBytes(data); err != nil {
		t.Fatalf("ParseHeader of the whole file: %v", err)
	}
	for n := range len(data) {
		if _, err := parseBytes(data[:n]); !errors.Is(err, ErrTruncated) {
			t.Fatalf("cut at %d of %d: error = %v, want ErrTruncated", n, len(data), err)
		}
	}
}

func TestParseHeaderInputShorterThanItsSize(t *testing.T) {
	data := weightFile(nil, ternShardOne()...)
	for _, have := range []int{0, 4, lengthBytes, lengthBytes + 1, lengthBytes + 30} {
		_, err := ParseHeader(t.Context(), bytes.NewReader(data[:have]), int64(len(data)))
		if !errors.Is(err, ErrTruncated) {
			t.Errorf("input of %d bytes with a stated size of %d: error = %v, want ErrTruncated", have, len(data), err)
		}
	}
	if _, err := ParseHeader(t.Context(), bytes.NewReader(data), -1); !errors.Is(err, ErrTruncated) {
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

func TestParseHeaderReturnsTheReadError(t *testing.T) {
	data := weightFile(nil, ternShardOne()...)
	failure := errors.New("the disk went away")
	for _, limit := range []int64{0, lengthBytes + 1} {
		_, err := ParseHeader(t.Context(), failingReader{data: data, limit: limit, err: failure}, int64(len(data)))
		if !errors.Is(err, failure) {
			t.Errorf("reads fail after %d bytes: error = %v, want the read error", limit, err)
		}
		for _, kind := range []error{ErrNotSafetensors, ErrTruncated, ErrCorrupt} {
			if errors.Is(err, kind) {
				t.Errorf("reads fail after %d bytes: the read error is reported as %q", limit, kind)
			}
		}
	}
}

func TestParseHeaderErrorNamesTheTensor(t *testing.T) {
	header := `{"model.embed.weight":` + entry("F32", "[1]", "[0,4]") + `,"model.norm.weight":` + entry("F32", "[9]", "[4,8]") + `}`
	_, err := parseBytes(rawWeightFile(header, 8))
	if err == nil || !strings.Contains(err.Error(), `tensor 2 ("model.norm.weight")`) {
		t.Errorf("error = %v, want it to name the second tensor", err)
	}
	// A hostile name is cut and quoted.
	header = `{"` + strings.Repeat("n", 300) + `\n":` + entry("F32", "[9]", "[0,4]") + `}`
	_, err = parseBytes(rawWeightFile(header, 4))
	if err == nil || len(err.Error()) > 400 || strings.Contains(err.Error(), "\n") {
		t.Errorf("error = %v, want a short text on one line", err)
	}
}

func TestParseHeaderMetadataLimits(t *testing.T) {
	var entries []string
	add := func(key, value string) { entries = append(entries, mustJSON(key)+":"+value) }
	add("format", `"pt"`)
	add("a number", `7`)
	add("a list", `["a"]`)
	add("null", `null`)
	add(strings.Repeat("k", maxMetadataKeyBytes), `"the key is at the limit"`)
	add(strings.Repeat("k", maxMetadataKeyBytes+1), `"the key is over the limit"`)
	add("at the limit", mustJSON(strings.Repeat("v", maxMetadataValueBytes)))
	add("over the limit", mustJSON(strings.Repeat("v", maxMetadataValueBytes+1)))
	add("format", `"mlx"`)
	h, err := parseBytes(rawWeightFile(`{"__metadata__":{`+strings.Join(entries, ",")+`}}`, 0))
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	if len(h.Metadata) != 3 || h.Metadata["format"] != "mlx" || len(h.Metadata["at the limit"]) != maxMetadataValueBytes ||
		h.Metadata[strings.Repeat("k", maxMetadataKeyBytes)] == "" {
		t.Errorf("Metadata has the keys %v, want format, the key at the limit and the value at the limit", keysOf(h.Metadata))
	}

	// More entries than the reader stores.
	entries = nil
	for n := range maxMetadataEntries + 50 {
		add(fmt.Sprintf("key %d", n), `"value"`)
	}
	h, err = parseBytes(rawWeightFile(`{"__metadata__":{`+strings.Join(entries, ",")+`},"a":`+entry("F32", "[1]", "[0,4]")+`}`, 4))
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	if len(h.Metadata) != maxMetadataEntries || h.Tensors != 1 {
		t.Errorf("Metadata has %d entries, want %d; Tensors = %d", len(h.Metadata), maxMetadataEntries, h.Tensors)
	}

	// More bytes than the reader stores.
	entries = nil
	value := mustJSON(strings.Repeat("v", maxMetadataValueBytes))
	for n := range 40 {
		add(fmt.Sprintf("key %d", n), value)
	}
	data := rawWeightFile(`{"__metadata__":{`+strings.Join(entries, ",")+`}}`, 0)
	got := allocated(func() { h, err = parseBytes(data) })
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	stored := 0
	for key, value := range h.Metadata {
		stored += len(key) + len(value)
	}
	if stored > maxMetadataBytes || len(h.Metadata) != 15 {
		t.Errorf("Metadata holds %d entries and %d bytes, want 15 entries and at most %d bytes", len(h.Metadata), stored, maxMetadataBytes)
	}
	if limit := uint64(2*maxMetadataBytes + 512<<10); got > limit {
		t.Errorf("ParseHeader allocated %d bytes for a header of %d, want at most %d", got, len(data), limit)
	}
}

func keysOf(m map[string]string) []string {
	var keys []string
	for key := range m {
		if len(key) > 20 {
			key = key[:20] + "..."
		}
		keys = append(keys, key)
	}
	return keys
}

// The memory that ParseHeader takes must not grow with the number of tensors
// when the header is in the order of the data, as the usual writers make it.
func TestParseHeaderDoesNotGrowWithTheHeader(t *testing.T) {
	const count = 50_000
	var header strings.Builder
	header.WriteString(`{"__metadata__":{"format":"pt"}`)
	offset := 0
	for n := range count {
		dtype := []string{"F16", "BF16", "F32"}[n%3]
		size := 4 * int(dtypeBytes(dtype))
		fmt.Fprintf(&header, `,"model.layers.%d.attention.projection.weight":{"dtype":%q,"shape":[2,2],"data_offsets":[%d,%d]}`,
			n, dtype, offset, offset+size)
		offset += size
	}
	header.WriteString("}")
	// The data is not read, so the test does not need it: the reader is told
	// the size that the file would have.
	data := rawWeightFile(header.String(), 0)
	size := int64(len(data) + offset)

	var h *Header
	var err error
	got := allocated(func() { h, err = ParseHeader(t.Context(), bytes.NewReader(data), size) })
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	if h.Tensors != count || h.Params != 4*count || len(h.ParamsByDType) != 3 || h.StatedBytes != size {
		t.Errorf("Tensors, Params = %d, %d with %d dtypes, StatedBytes = %d, want %d, %d with 3, and %d",
			h.Tensors, h.Params, len(h.ParamsByDType), h.StatedBytes, count, 4*count, size)
	}
	// The read buffer is 64 KiB.
	if limit := uint64(256 << 10); got > limit {
		t.Errorf("ParseHeader allocated %d bytes for a header of %d, want at most %d", got, len(data), limit)
	}
}

// manyTensors builds a safetensors file without its data. The header holds
// count tensors of 8 bytes each: place gives the number of the 8 bytes that
// the tensor n takes. It returns the file and the size that the file would
// have with its data.
func manyTensors(count int, place func(n int) int) (data []byte, size int64) {
	var file bytes.Buffer
	file.Grow(lengthBytes + 72*count)
	file.Write(make([]byte, lengthBytes))
	for n := range count {
		open := byte(',')
		if n == 0 {
			open = '{'
		}
		begin := 8 * place(n)
		fmt.Fprintf(&file, `%c"t%d":{"dtype":"U8","shape":[8],"data_offsets":[%d,%d]}`, open, n, begin, begin+8)
	}
	file.WriteByte('}')
	data = file.Bytes()
	binary.LittleEndian.PutUint64(data, uint64(len(data)-lengthBytes))
	return data, int64(len(data) + 8*count)
}

// A header that is not in the order of its data takes 16 bytes for a tensor.
func TestParseHeaderKeepsSixteenBytesForATensor(t *testing.T) {
	const count = 50_000
	// The last tensor of the header is the first of the data.
	data, size := manyTensors(count, func(n int) int { return count - 1 - n })

	var h *Header
	var err error
	got := allocated(func() { h, err = ParseHeader(t.Context(), bytes.NewReader(data), size) })
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	if h.Tensors != count || h.Params != 8*count || h.StatedBytes != size {
		t.Errorf("Tensors, Params, StatedBytes = %d, %d, %d, want %d, %d, %d", h.Tensors, h.Params, h.StatedBytes, count, 8*count, size)
	}
	// The read buffer is 64 KiB. The list of the runs is copied as it grows,
	// so all its copies together take some times the 16 bytes of a run.
	if limit := uint64(256<<10 + 8*16*count); got > limit {
		t.Errorf("ParseHeader allocated %d bytes for %d tensors, want at most %d", got, count, limit)
	}
}

// u8Header returns the text of a header with one U8 tensor for each pair of
// data offsets.
func u8Header(spans [][2]uint64) string {
	entries := make([]string, len(spans))
	for n, s := range spans {
		entries[n] = fmt.Sprintf(`"t%d":%s`, n, entry("U8", fmt.Sprintf("[%d]", s[1]-s[0]), fmt.Sprintf("[%d,%d]", s[0], s[1])))
	}
	return "{" + strings.Join(entries, ",") + "}"
}

// orders returns every order of the spans.
func orders(spans [][2]uint64) [][][2]uint64 {
	if len(spans) <= 1 {
		return [][][2]uint64{slices.Clone(spans)}
	}
	var out [][][2]uint64
	for n := range spans {
		rest := slices.Delete(slices.Clone(spans), n, n+1)
		for _, order := range orders(rest) {
			out = append(out, append([][2]uint64{spans[n]}, order...))
		}
	}
	return out
}

// No two tensors share a byte of the data. The check does not depend on the
// order of the tensors in the header.
func TestParseHeaderOverlap(t *testing.T) {
	tests := []struct {
		name    string
		spans   [][2]uint64
		overlap bool
	}{
		{"tensors that touch", [][2]uint64{{0, 8}, {8, 12}, {12, 16}}, false},
		{"a gap between the tensors", [][2]uint64{{0, 8}, {12, 16}, {100, 104}}, false},
		{"one tensor", [][2]uint64{{4, 8}}, false},
		// The sizes add up to 20 bytes, far below the end of the data.
		{"an overlap before a gap", [][2]uint64{{0, 8}, {4, 12}, {100, 104}}, true},
		{"an overlap after a gap", [][2]uint64{{0, 4}, {100, 104}, {103, 112}}, true},
		{"one byte shared", [][2]uint64{{0, 5}, {4, 8}}, true},
		{"one tensor inside another", [][2]uint64{{0, 16}, {4, 8}}, true},
		{"one tensor inside two that touch", [][2]uint64{{0, 8}, {8, 16}, {6, 10}}, true},
		{"the same bytes twice", [][2]uint64{{0, 4}, {0, 4}}, true},
		{"the same first byte", [][2]uint64{{0, 4}, {0, 8}, {8, 12}}, true},
		{"the same last byte", [][2]uint64{{0, 8}, {4, 8}, {8, 12}}, true},
		{"a tensor without data inside another", [][2]uint64{{0, 8}, {4, 4}}, false},
		{"tensors without data at the ends of another", [][2]uint64{{0, 0}, {0, 8}, {8, 8}}, false},
		{"tensors without data in one place", [][2]uint64{{4, 4}, {4, 4}, {0, 8}}, false},
		{"only tensors without data", [][2]uint64{{0, 0}, {16, 16}, {16, 16}}, false},
		{"a tensor without data between two that touch", [][2]uint64{{0, 8}, {8, 8}, {8, 16}}, false},
		{"a tensor without data inside two that overlap", [][2]uint64{{0, 8}, {6, 6}, {4, 12}}, true},
		{"tensors at the end of 64 bits", [][2]uint64{{0, 8}, {math.MaxUint64 - 8, math.MaxUint64 - 4}, {math.MaxUint64 - 6, math.MaxUint64 - 2}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var params, last uint64
			for _, s := range tt.spans {
				params, last = params+s[1]-s[0], max(last, s[1])
			}
			for _, order := range orders(tt.spans) {
				header := u8Header(order)
				// The data is not read: the reader is told the size of the file.
				size := uint64(lengthBytes + len(header))
				if last < math.MaxInt64-size {
					size += last
				}
				h, err := ParseHeader(t.Context(), bytes.NewReader(rawWeightFile(header, 0)), int64(size))
				switch {
				case tt.overlap:
					if !errors.Is(err, errOverlap) || !errors.Is(err, ErrCorrupt) {
						t.Errorf("the tensors %v: error = %v, want ErrCorrupt for tensors that share bytes", order, err)
					}
				case err != nil:
					t.Errorf("the tensors %v: ParseHeader: %v", order, err)
				case h.Tensors != int64(len(order)) || h.Params != int64(params) || h.StatedBytes != int64(size):
					t.Errorf("the tensors %v: Tensors, Params, StatedBytes = %d, %d, %d, want %d, %d, %d",
						order, h.Tensors, h.Params, h.StatedBytes, len(order), params, size)
				}
			}
		})
	}
}

// The check for shared bytes sorts the tensors, so a header of many tensors
// in no order takes little time. A check of every pair would take minutes.
func TestParseHeaderOverlapOfManyTensors(t *testing.T) {
	const (
		count = 200_000
		// step and count have no common factor, so the places are all different.
		step  = 7919
		limit = 30 * time.Second
	)
	place := func(n int) int { return n * step % count }
	data, size := manyTensors(count, place)

	start := time.Now()
	h, err := ParseHeader(t.Context(), bytes.NewReader(data), size)
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	if took := time.Since(start); took > limit {
		t.Errorf("ParseHeader took %v for %d tensors, want at most %v", took, count, limit)
	}
	if h.Tensors != count || h.Params != 8*count || h.StatedBytes != size {
		t.Errorf("Tensors, Params, StatedBytes = %d, %d, %d, want %d, %d, %d", h.Tensors, h.Params, h.StatedBytes, count, 8*count, size)
	}

	// One tensor that takes a byte of the tensor before it in the data.
	shared, size := manyTensors(count, place)
	text := fmt.Sprintf(`"data_offsets":[%d,%d]`, 8*place(1), 8*place(1)+8)
	moved := fmt.Sprintf(`"data_offsets":[%d,%d]`, 8*place(1)-1, 8*place(1)+7)
	at := bytes.Index(shared, []byte(text))
	if len(text) != len(moved) || at < 0 || bytes.Count(shared, []byte(text)) != 1 {
		t.Fatalf("the test cannot move the tensor: %s to %s", text, moved)
	}
	copy(shared[at:], moved)
	start = time.Now()
	_, err = ParseHeader(t.Context(), bytes.NewReader(shared), size)
	if !errors.Is(err, errOverlap) {
		t.Errorf("one shared byte among %d tensors: error = %v, want the error for tensors that share bytes", count, err)
	}
	if took := time.Since(start); took > limit {
		t.Errorf("ParseHeader took %v to find a shared byte among %d tensors, want at most %v", took, count, limit)
	}
}

func TestHostileHeadersDoNotAllocate(t *testing.T) {
	inputs := map[string][]byte{
		"huge length":        withLength(1<<40, "{}"),
		"largest length":     withLength(math.MaxUint64, "{}"),
		"length at limit":    withLength(maxHeaderBytes, "{}"),
		"huge shape":         rawWeightFile(`{"a":`+entry("F32", "[4294967295,4294967295]", "[0,4]")+`}`, 4),
		"huge offsets":       rawWeightFile(`{"a":`+entry("F32", "[1]", "[0,18446744073709551615]")+`}`, 4),
		"many dimensions":    rawWeightFile(`{"a":`+entry("F32", "["+strings.Repeat("1,", 500_000)+"1]", "[0,4]")+`}`, 4),
		"many offsets":       rawWeightFile(`{"a":`+entry("F32", "[1]", "["+strings.Repeat("0,", 500_000)+"4]")+`}`, 4),
		"long dtype":         rawWeightFile(`{"a":`+entry(strings.Repeat("F", 1<<20), "[1]", "[0,4]")+`}`, 4),
		"long name":          rawWeightFile(`{"`+strings.Repeat("n", 1<<20)+`":7}`, 4),
		"long metadata key":  rawWeightFile(`{"__metadata__":{"`+strings.Repeat("k", 1<<20)+`":"v"}}`, 0),
		"long metadata text": rawWeightFile(`{"__metadata__":{"k":"`+strings.Repeat("v", 1<<20)+`"}}`, 0),
		"deep value":         rawWeightFile(`{"a":`+strings.Repeat("[", 1<<20), 0),
	}
	// The read buffer is 64 KiB, and so is the longest value that is stored.
	const limit = 512 << 10
	for name, data := range inputs {
		t.Run(name, func(t *testing.T) {
			got := allocated(func() { _, _ = parseBytes(data) })
			if got > limit {
				t.Errorf("ParseHeader allocated %d bytes, want at most %d", got, limit)
			}
		})
	}
}

// The counts stay inside 63 bits also when the caller states a size that no
// file has.
func TestParseHeaderParamsDoNotOverflow(t *testing.T) {
	const huge = 1 << 62
	header := `{"a":` + entry("B1", "[4611686018427387904]", "[0,576460752303423488]") +
		`,"b":` + entry("B1", "[4611686018427387904]", "[576460752303423488,1152921504606846976]") + `}`
	data := rawWeightFile(header, 0)
	if _, err := ParseHeader(t.Context(), bytes.NewReader(data), huge); !errors.Is(err, ErrCorrupt) {
		t.Errorf("two tensors of 2^62 elements: error = %v, want ErrCorrupt", err)
	}
	one := `{"a":` + entry("B1", "[4611686018427387904]", "[0,576460752303423488]") + `}`
	h, err := ParseHeader(t.Context(), bytes.NewReader(rawWeightFile(one, 0)), huge)
	if err != nil || h.Params != 1<<62 {
		t.Errorf("one tensor of 2^62 elements: %+v, %v", h, err)
	}
}

func TestRegionReader(t *testing.T) {
	data := []byte("0123456789")
	got, err := io.ReadAll(&region{ctx: t.Context(), r: bytes.NewReader(data), off: 2, end: 7})
	if err != nil || string(got) != "23456" {
		t.Errorf("region 2 to 7 = %q, %v, want 23456", got, err)
	}
	got, err = io.ReadAll(&region{ctx: t.Context(), r: bytes.NewReader(data), off: 7, end: 7})
	if err != nil || len(got) != 0 {
		t.Errorf("empty region = %q, %v", got, err)
	}
	// The input ends before the region does.
	got, err = io.ReadAll(&region{ctx: t.Context(), r: bytes.NewReader(data), off: 6, end: 20})
	if !errors.Is(err, ErrTruncated) || string(got) != "6789" {
		t.Errorf("region past the input = %q, %v, want 6789 and ErrTruncated", got, err)
	}
}

// A header whose JSON text is cut at any byte must be reported as corrupt:
// the length says that the text is whole.
func TestParseHeaderEveryCutOfTheText(t *testing.T) {
	text := `{"__metadata__":{"format":"pt","note":"t\u00e9xt"},` +
		`"model.embed.weight":{"dtype":"BF16","note":[1,-2.5e3,true,null,{"a":"b"}],"shape":[4,2],"data_offsets":[0,16]},` +
		`"model.scale":` + entry("F32", "[]", "[16,20]") + `}`
	if _, err := parseBytes(rawWeightFile(text, 20)); err != nil {
		t.Fatalf("ParseHeader of the whole text: %v", err)
	}
	for n := 1; n < len(text); n++ {
		if _, err := parseBytes(rawWeightFile(text[:n], 20)); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("text cut at %d (%q): error = %v, want ErrCorrupt", n, text[max(0, n-12):n], err)
		}
	}
}

func TestTorchName(t *testing.T) {
	names := map[string]string{
		"F64": "float64", "F32": "float32", "F16": "float16", "BF16": "bfloat16",
		"I64": "int64", "I32": "int32", "I16": "int16", "I8": "int8", "U8": "uint8", "BOOL": "bool",
		"U16": "U16", "F8_E4M3": "F8_E4M3", "": "",
	}
	for dtype, want := range names {
		if got := torchName(dtype); got != want {
			t.Errorf("torchName(%q) = %q, want %q", dtype, got, want)
		}
	}
}
