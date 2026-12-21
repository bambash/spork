package gguf

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// testFile builds the bytes of a small GGUF file. The tests build every
// input from it, so no test needs a real model file.
type testFile struct {
	version uint32
	tensors uint64
	pairs   uint64
	body    []byte // the key-value block
	// table, when set, is the tensor table, and data is the number of bytes
	// of tensor data after it. When table is nil, the file has tensors
	// tensors of 8 float32 values each, one after the other.
	table []testTensor
	data  uint64
	// align is the alignment of the tensor data in the bytes that the test
	// builds; 0 means 32. A test that sets it also adds the key
	// general.alignment, or leaves the key out on purpose.
	align uint64
}

// testTensor is one entry of a tensor table.
type testTensor struct {
	name   string
	dims   []uint64
	typ    uint32
	offset uint64 // from the start of the tensor data
}

// encode returns the entry as the tensor table holds it.
func (t testTensor) encode() []byte {
	le := binary.LittleEndian
	out := encString(t.name)
	out = le.AppendUint32(out, uint32(len(t.dims)))
	for _, d := range t.dims {
		out = le.AppendUint64(out, d)
	}
	out = le.AppendUint32(out, t.typ)
	return le.AppendUint64(out, t.offset)
}

func newTestFile(version uint32) *testFile {
	return &testFile{version: version}
}

// bytes returns the whole file: the header, the key-value block, the
// tensor table, zero bytes up to the alignment, and zero bytes in place of
// the tensor data. A file with no tensor ends with its key-value block.
func (f *testFile) bytes() []byte {
	out := append(f.head(), f.tableBytes()...)
	if f.count() == 0 {
		return out
	}
	align := f.align
	if align == 0 {
		align = 32
	}
	pad := (align - uint64(len(out))%align) % align
	return append(out, make([]byte, pad+f.dataBytes())...)
}

// count returns the number of tensors that the header states.
func (f *testFile) count() uint64 {
	if f.table != nil {
		return uint64(len(f.table))
	}
	return f.tensors
}

// tableBytes returns the tensor table.
func (f *testFile) tableBytes() []byte {
	var out []byte
	if f.table != nil {
		for _, t := range f.table {
			out = append(out, t.encode()...)
		}
		return out
	}
	for n := range f.tensors {
		t := testTensor{name: fmt.Sprintf("blk.%d.weight", n), dims: []uint64{8}, offset: n * 32}
		out = append(out, t.encode()...)
	}
	return out
}

// dataBytes returns the number of bytes of tensor data.
func (f *testFile) dataBytes() uint64 {
	if f.table != nil {
		return f.data
	}
	return f.tensors * 32
}

// tableEnd returns the offset where the tensor table ends.
func (f *testFile) tableEnd() int {
	return len(f.head()) + len(f.tableBytes())
}

// dataStart returns the offset where the tensor data starts in bytes().
func (f *testFile) dataStart() int {
	return len(f.bytes()) - int(f.dataBytes())
}

// head returns the file up to the end of the key-value block.
func (f *testFile) head() []byte {
	le := binary.LittleEndian
	out := make([]byte, headerSize, headerSize+len(f.body))
	copy(out, magic)
	le.PutUint32(out[4:], f.version)
	le.PutUint64(out[8:], f.count())
	le.PutUint64(out[16:], f.pairs)
	return append(out, f.body...)
}

// raw adds a pair with the given type number and value bytes.
func (f *testFile) raw(key string, typ ValueType, value []byte) *testFile {
	f.body = append(f.body, encString(key)...)
	f.body = binary.LittleEndian.AppendUint32(f.body, uint32(typ))
	f.body = append(f.body, value...)
	f.pairs++
	return f
}

func (f *testFile) text(key, value string) *testFile {
	return f.raw(key, TypeString, encString(value))
}

func (f *testFile) u8(key string, v uint8) *testFile { return f.raw(key, TypeUint8, []byte{v}) }
func (f *testFile) i8(key string, v int8) *testFile  { return f.raw(key, TypeInt8, []byte{byte(v)}) }
func (f *testFile) flag(key string, v bool) *testFile {
	b := byte(0)
	if v {
		b = 1
	}
	return f.raw(key, TypeBool, []byte{b})
}

func (f *testFile) u16(key string, v uint16) *testFile {
	return f.raw(key, TypeUint16, binary.LittleEndian.AppendUint16(nil, v))
}

func (f *testFile) i16(key string, v int16) *testFile {
	return f.raw(key, TypeInt16, binary.LittleEndian.AppendUint16(nil, uint16(v)))
}

func (f *testFile) u32(key string, v uint32) *testFile {
	return f.raw(key, TypeUint32, binary.LittleEndian.AppendUint32(nil, v))
}

func (f *testFile) i32(key string, v int32) *testFile {
	return f.raw(key, TypeInt32, binary.LittleEndian.AppendUint32(nil, uint32(v)))
}

func (f *testFile) f32(key string, v float32) *testFile {
	return f.raw(key, TypeFloat32, binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)))
}

func (f *testFile) u64(key string, v uint64) *testFile {
	return f.raw(key, TypeUint64, binary.LittleEndian.AppendUint64(nil, v))
}

func (f *testFile) i64(key string, v int64) *testFile {
	return f.raw(key, TypeInt64, binary.LittleEndian.AppendUint64(nil, uint64(v)))
}

func (f *testFile) f64(key string, v float64) *testFile {
	return f.raw(key, TypeFloat64, binary.LittleEndian.AppendUint64(nil, math.Float64bits(v)))
}

// texts adds an array of strings.
func (f *testFile) texts(key string, values ...string) *testFile {
	var elems []byte
	for _, v := range values {
		elems = append(elems, encString(v)...)
	}
	return f.raw(key, TypeArray, encArray(TypeString, uint64(len(values)), elems))
}

// u32s adds an array of uint32.
func (f *testFile) u32s(key string, values ...uint32) *testFile {
	var elems []byte
	for _, v := range values {
		elems = binary.LittleEndian.AppendUint32(elems, v)
	}
	return f.raw(key, TypeArray, encArray(TypeUint32, uint64(len(values)), elems))
}

// f32s adds an array of count float32 values.
func (f *testFile) f32s(key string, count int) *testFile {
	elems := make([]byte, 0, count*4)
	for n := range count {
		elems = binary.LittleEndian.AppendUint32(elems, math.Float32bits(float32(n)))
	}
	return f.raw(key, TypeArray, encArray(TypeFloat32, uint64(count), elems))
}

// encString encodes a GGUF string: the length and the bytes.
func encString(s string) []byte {
	return append(binary.LittleEndian.AppendUint64(nil, uint64(len(s))), s...)
}

// encArray encodes the value of an array: the element type, the count and
// the elements. The count is not checked against the elements, so a test
// can state a count that the file does not hold.
func encArray(elem ValueType, count uint64, elems []byte) []byte {
	out := binary.LittleEndian.AppendUint32(nil, uint32(elem))
	out = binary.LittleEndian.AppendUint64(out, count)
	return append(out, elems...)
}

// vocabulary returns count invented tokens.
func vocabulary(count int) []string {
	tokens := make([]string, count)
	for n := range tokens {
		tokens[n] = fmt.Sprintf("tok%d", n)
	}
	return tokens
}

// modelFile is the test model "Tern 9B": the keys of a model in the order
// that converters write them, with a vocabulary that is too long to store.
func modelFile(version uint32) *testFile {
	f := newTestFile(version)
	f.text("general.architecture", "tern")
	f.text("general.type", "model")
	f.text("general.name", "Tern 9B")
	f.text("general.size_label", "9B")
	f.texts("general.tags", "text-generation", "chat")
	f.u32("general.file_type", 15)
	f.u32("tern.context_length", 65536)
	f.u32("tern.block_count", 24)
	f.f32("general.sampling.temp", 0.7)
	f.f32("general.sampling.top_p", 0.9)
	f.i32("general.sampling.top_k", 40)
	f.f32("general.sampling.min_p", 0.05)
	f.text("tokenizer.ggml.model", "gpt2")
	f.texts("tokenizer.ggml.tokens", vocabulary(3000)...)
	f.f32s("tokenizer.ggml.scores", 3000)
	f.text("tokenizer.chat_template", "{{ messages }}")
	f.u32("general.quantization_version", 2)
	f.tensors = 5
	return f
}

// shardFile is a later file of a split set: it holds only the split keys.
func shardFile(no, count uint16) *testFile {
	f := newTestFile(3)
	f.u16("split.no", no)
	f.u16("split.count", count)
	f.i32("split.tensors.count", 12)
	f.tensors = 4
	return f
}

// mixedFile is a test model whose tensors have three types with different
// block sizes, at offsets aligned to 32 bytes.
func mixedFile() *testFile {
	f := newTestFile(3)
	f.text("general.architecture", "tern")
	f.table = []testTensor{
		{name: "token_embd.weight", dims: []uint64{256, 4}, typ: 12, offset: 0},   // Q4_K: 4 blocks of 144 bytes
		{name: "blk.0.attn_q.weight", dims: []uint64{64, 2}, typ: 8, offset: 576}, // Q8_0: 4 blocks of 34 bytes
		{name: "output_norm.weight", dims: []uint64{16}, typ: 0, offset: 736},     // F32: 16 values of 4 bytes
	}
	f.data = 800
	return f
}

// writeFiles writes named files into a new temporary folder and returns the
// folder.
func writeFiles(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatalf("write the test file: %v", err)
		}
	}
	return dir
}

// allocated returns the number of heap bytes that f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
