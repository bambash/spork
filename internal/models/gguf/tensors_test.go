package gguf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStatedBytesOfAWholeFile(t *testing.T) {
	data := modelFile(3).bytes()
	info, err := parseBytes(data, "Tern-9B-Q4_K_M.gguf")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f := info.Files[0]; f.StatedBytes != int64(len(data)) || !f.StatedExact || f.Problem != "" {
		t.Errorf("Files[0] = %+v, want %d bytes, exact, no problem", f, len(data))
	}
	if info.StatedBytes != int64(len(data)) || !info.StatedExact || !info.Complete() {
		t.Errorf("StatedBytes = %d (exact: %v), Complete = %v, want %d, true, true", info.StatedBytes, info.StatedExact, info.Complete(), len(data))
	}

	empty := newTestFile(3).bytes()
	info, err = parseBytes(empty, "")
	if err != nil {
		t.Fatalf("Parse of a file with no tensor: %v", err)
	}
	if info.Files[0].StatedBytes != headerSize || !info.Files[0].StatedExact || !info.StatedExact || !info.Complete() {
		t.Errorf("file with no tensor: Files[0] = %+v, StatedExact = %v, Complete = %v", info.Files[0], info.StatedExact, info.Complete())
	}
}

func TestTensorTypeSizes(t *testing.T) {
	// The rows of the type table of the design: the block size in values and
	// the bytes that one block takes, from the ggml block structures.
	tests := []struct {
		typ         uint32
		block, size uint64
	}{
		{0, 1, 4}, {1, 1, 2}, {2, 32, 18}, {3, 32, 20}, {6, 32, 22}, {7, 32, 24},
		{8, 32, 34}, {9, 32, 36}, {10, 256, 84}, {11, 256, 110}, {12, 256, 144},
		{13, 256, 176}, {14, 256, 210}, {15, 256, 292}, {16, 256, 66}, {17, 256, 74},
		{18, 256, 98}, {19, 256, 50}, {20, 32, 18}, {21, 256, 110}, {22, 256, 82},
		{23, 256, 136}, {24, 1, 1}, {25, 1, 2}, {26, 1, 4}, {27, 1, 8}, {28, 1, 8},
		{29, 256, 56}, {30, 1, 2}, {34, 256, 54}, {35, 256, 66}, {39, 32, 17},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.typ), func(t *testing.T) {
			f := newTestFile(3)
			f.table = []testTensor{{name: "w", dims: []uint64{2 * tt.block, 3}, typ: tt.typ}}
			f.data = 6 * tt.size
			data := f.bytes()
			info, err := parseBytes(data, "")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info.Files[0].StatedBytes != int64(len(data)) || !info.Files[0].StatedExact {
				t.Errorf("StatedBytes = %d (exact: %v), want %d and exact", info.Files[0].StatedBytes, info.Files[0].StatedExact, len(data))
			}
			if !info.Complete() {
				t.Error("Complete() = false for a whole file")
			}
			if cut, err := parseBytes(data[:len(data)-1], ""); err != nil || cut.Complete() {
				t.Errorf("a file cut by one byte: error = %v, Complete = %v", err, err == nil && cut.Complete())
			}
		})
	}
}

func TestEveryCutOfTheTensorDataIsIncomplete(t *testing.T) {
	f := mixedFile()
	data := f.bytes()
	if int64(len(data)) != int64(f.dataStart())+800 {
		t.Fatalf("the file has %d bytes, want the data start %d and 800 bytes of data", len(data), f.dataStart())
	}
	whole, err := parseBytes(data, "")
	if err != nil {
		t.Fatalf("Parse of the whole file: %v", err)
	}
	if !whole.Complete() || !whole.StatedExact {
		t.Fatalf("the whole file: Complete = %v, exact = %v", whole.Complete(), whole.StatedExact)
	}
	for n := f.tableEnd(); n < len(data); n++ {
		info, err := parseBytes(data[:n], "")
		if err != nil {
			t.Fatalf("cut at %d of %d: Parse: %v", n, len(data), err)
		}
		if info.Complete() {
			t.Errorf("cut at %d of %d: Complete() = true", n, len(data))
		}
		if info.Files[0].StatedBytes != int64(len(data)) || info.Files[0].DiskBytes != int64(n) {
			t.Errorf("cut at %d of %d: StatedBytes = %d, DiskBytes = %d, want %d and %d", n, len(data), info.Files[0].StatedBytes, info.Files[0].DiskBytes, len(data), n)
		}
		if n == len(data)-1 && info.Complete() {
			t.Error("cut by one byte: Complete() = true")
		}
	}
}

func TestCutInsideTheTensorTable(t *testing.T) {
	f := mixedFile()
	data := f.bytes()
	for n := len(f.head()); n < f.tableEnd(); n++ {
		_, err := parseBytes(data[:n], "")
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("cut at %d of %d inside the tensor table: error = %v, want ErrTruncated", n, len(data), err)
		}
		checkError(t, err)
	}
}

func TestPaddingAfterTheLastTensor(t *testing.T) {
	data := append(modelFile(3).bytes(), make([]byte, 100)...)
	info, err := parseBytes(data, "Tern-9B-Q4_K_M.gguf")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !info.Complete() {
		t.Error("Complete() = false for a file with padding after the tensor data")
	}
	if f := info.Files[0]; f.StatedBytes != int64(len(data)-100) || f.DiskBytes != int64(len(data)) {
		t.Errorf("StatedBytes, DiskBytes = %d, %d, want %d and %d", f.StatedBytes, f.DiskBytes, len(data)-100, len(data))
	}
}

func TestAlignment(t *testing.T) {
	tests := []struct {
		name     string
		key      func(f *testFile) *testFile // nil leaves the key out
		align    uint64                      // the alignment that the test builds the bytes with
		wantErr  error
		complete bool
		// stated is the size that the file states; 0 means the length of the file.
		stated int64
	}{
		{name: "no key", align: 0, complete: true},
		{name: "64 as u32", key: func(f *testFile) *testFile { return f.u32("general.alignment", 64) }, align: 64, complete: true},
		{name: "4096 as u64", key: func(f *testFile) *testFile { return f.u64("general.alignment", 4096) }, align: 4096, complete: true},
		{name: "key larger than the layout", key: func(f *testFile) *testFile { return f.u32("general.alignment", 4096) }, align: 0, complete: false, stated: 4096 + 32},
		{name: "zero", key: func(f *testFile) *testFile { return f.u32("general.alignment", 0) }, wantErr: ErrCorrupt},
		{name: "not a power of two", key: func(f *testFile) *testFile { return f.u32("general.alignment", 48) }, wantErr: ErrCorrupt},
		{name: "above the limit", key: func(f *testFile) *testFile { return f.u32("general.alignment", maxAlignment*2) }, wantErr: ErrCorrupt},
		{name: "text", key: func(f *testFile) *testFile { return f.text("general.alignment", "32") }, wantErr: ErrCorrupt},
		{name: "negative", key: func(f *testFile) *testFile { return f.i32("general.alignment", -32) }, wantErr: ErrCorrupt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile(3)
			if tt.key != nil {
				tt.key(f)
			}
			f.align = tt.align
			f.table = []testTensor{{name: "w", dims: []uint64{8}}}
			f.data = 32
			data := f.bytes()
			info, err := parseBytes(data, "")
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
				checkError(t, err)
				return
			}
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info.Complete() != tt.complete {
				t.Errorf("Complete() = %v, want %v", info.Complete(), tt.complete)
			}
			want := tt.stated
			if want == 0 {
				want = int64(len(data))
			}
			if got := info.Files[0].StatedBytes; got != want {
				t.Errorf("StatedBytes = %d, want %d", got, want)
			}
			if tt.align == 64 {
				if f.dataStart()%64 != 0 {
					t.Errorf("the tensor data starts at %d, not on a multiple of 64", f.dataStart())
				}
				if short, err := parseBytes(data[:len(data)-1], ""); err != nil || short.Complete() {
					t.Errorf("a file cut by one byte: error = %v, Complete = %v", err, err == nil && short.Complete())
				}
			}
		})
	}
}

func TestUnknownTensorType(t *testing.T) {
	t.Run("last tensor unknown", func(t *testing.T) {
		f := newTestFile(3)
		f.table = []testTensor{
			{name: "a", dims: []uint64{8}, typ: 0, offset: 0},
			{name: "b", dims: []uint64{1000}, typ: 40, offset: 64},
		}
		f.data = 164
		data := f.bytes()
		info, err := parseBytes(data, "")
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got, want := info.Files[0].StatedBytes, int64(f.dataStart()+64); got != want {
			t.Errorf("StatedBytes = %d, want %d", got, want)
		}
		if info.Files[0].StatedExact || info.StatedExact || !info.Complete() {
			t.Errorf("StatedExact = %v, file exact = %v, Complete = %v, want false, false, true", info.StatedExact, info.Files[0].StatedExact, info.Complete())
		}
		short, err := parseBytes(data[:f.dataStart()+63], "")
		if err != nil || short.Complete() {
			t.Errorf("a file cut below the lower limit: error = %v, Complete = %v", err, err == nil && short.Complete())
		}
	})

	t.Run("unknown first, known last", func(t *testing.T) {
		f := newTestFile(3)
		f.table = []testTensor{
			{name: "a", dims: []uint64{5}, typ: 1000, offset: 0},
			{name: "b", dims: []uint64{8}, typ: 0, offset: 32},
		}
		f.data = 64
		data := f.bytes()
		info, err := parseBytes(data, "")
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if info.Files[0].StatedBytes != int64(len(data)) || info.Files[0].StatedExact {
			t.Errorf("StatedBytes = %d (exact: %v), want %d and not exact", info.Files[0].StatedBytes, info.Files[0].StatedExact, len(data))
		}
	})

	for _, typ := range []uint32{4, 5, 31, 32, 33, 36, 37, 38, 40, 1 << 31, math.MaxUint32} {
		t.Run(fmt.Sprint("type ", typ), func(t *testing.T) {
			f := newTestFile(3)
			f.table = []testTensor{{name: "w", dims: []uint64{7}, typ: typ}}
			f.data = 16
			data := f.bytes()
			info, err := parseBytes(data, "")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info.Files[0].StatedExact || info.Files[0].StatedBytes != int64(f.dataStart()) {
				t.Errorf("StatedBytes = %d (exact: %v), want %d and not exact", info.Files[0].StatedBytes, info.Files[0].StatedExact, f.dataStart())
			}
		})
	}
}

func TestZeroSizedTensors(t *testing.T) {
	f := newTestFile(3)
	f.table = []testTensor{{name: "w", dims: []uint64{0, 8}, typ: 0, offset: 32}}
	f.data = 32
	data := f.bytes()
	info, err := parseBytes(data, "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got, want := info.Files[0].StatedBytes, int64(f.dataStart()+32); got != want || !info.Files[0].StatedExact {
		t.Errorf("StatedBytes = %d (exact: %v), want %d and exact", got, info.Files[0].StatedExact, want)
	}

	g := newTestFile(3)
	g.table = []testTensor{{name: "s", dims: nil, typ: 0}}
	g.data = 4
	data = g.bytes()
	info, err = parseBytes(data, "")
	if err != nil {
		t.Fatalf("Parse of a scalar: %v", err)
	}
	if info.Files[0].StatedBytes != int64(len(data)) || !info.Files[0].StatedExact {
		t.Errorf("scalar: StatedBytes = %d (exact: %v), want %d and exact", info.Files[0].StatedBytes, info.Files[0].StatedExact, len(data))
	}
}

func TestHostileTensorTables(t *testing.T) {
	u64 := func(v uint64) []byte {
		return binary.LittleEndian.AppendUint64(nil, v)
	}
	u32 := func(v uint32) []byte {
		return binary.LittleEndian.AppendUint32(nil, v)
	}
	entry := func(dims []uint64, typ uint32, offset uint64) []byte {
		return testTensor{name: "w", dims: dims, typ: typ, offset: offset}.encode()
	}
	zeros := make([]byte, 64)
	cut := entry([]uint64{8}, 0, 0)

	tests := []struct {
		name  string
		entry []byte
		want  error
	}{
		{"name above the limit", append(u64(maxTensorNameBytes+1), zeros...), ErrCorrupt},
		{"huge name", append(u64(math.MaxUint64), zeros...), ErrCorrupt},
		{"name past the end of the file", append(u64(100), make([]byte, 20)...), ErrTruncated},
		{"five dimensions", entry([]uint64{1, 1, 1, 1, 1}, 0, 0), ErrCorrupt},
		{"huge dimension count", append(append(encString("w"), u32(math.MaxUint32)...), zeros...), ErrCorrupt},
		{"dimension above int64", entry([]uint64{1 << 63}, 0, 0), ErrCorrupt},
		{"values overflow", entry([]uint64{1 << 32, 1 << 32}, 0, 0), ErrCorrupt},
		{"values above int64", entry([]uint64{1 << 62, 2}, 0, 0), ErrCorrupt},
		{"bytes overflow", entry([]uint64{1 << 62}, 0, 0), ErrCorrupt},
		{"bytes above the limit", entry([]uint64{1 << 50}, 0, 0), ErrCorrupt},
		{"huge offset", entry([]uint64{8}, 0, math.MaxUint64), ErrCorrupt},
		{"offset and size past the limit", entry([]uint64{8}, 0, maxStatedBytes-8), ErrCorrupt},
		{"data start and end past the limit", entry([]uint64{8}, 0, maxStatedBytes-32), ErrCorrupt},
		{"row not a whole block", entry([]uint64{33}, 2, 0), ErrCorrupt},
		{"block type with no dimension", entry(nil, 12, 0), ErrCorrupt},
		{"unknown type with overflowing dimensions", entry([]uint64{1 << 62, 4}, 40, 0), ErrCorrupt},
		{"cut inside the entry", cut[:len(cut)-3], ErrTruncated},
		{"huge offset of an unknown type", entry([]uint64{8}, 40, math.MaxUint64), ErrCorrupt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := append(rawHeader(3, 1, 0), tt.entry...)
			var err error
			got := allocated(func() { _, err = parseBytes(data, "") })
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			checkError(t, err)
			if got > 4*windowSize {
				t.Errorf("allocated %d bytes, want at most %d", got, 4*windowSize)
			}
		})
	}
}

func TestManyTensorsDoNotAllocate(t *testing.T) {
	// Each zero entry is a valid tensor with no name, no dimension, type F32
	// and offset 0. It has 4 bytes of data.
	const count = 200_000
	data := append(rawHeader(3, count, 0), make([]byte, count*minTensorInfoBytes)...)
	var info *Info
	var err error
	got := allocated(func() { info, err = parseBytes(data, "") })
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.TensorCount != count {
		t.Errorf("TensorCount = %d, want %d", info.TensorCount, count)
	}
	if info.Complete() {
		t.Error("Complete() = true for a file without its 4 bytes of data")
	}
	if want := int64((len(data)+31)/32*32 + 4); info.Files[0].StatedBytes != want {
		t.Errorf("StatedBytes = %d, want %d", info.Files[0].StatedBytes, want)
	}
	if got > 4*windowSize {
		t.Errorf("allocated %d bytes, want at most %d", got, 4*windowSize)
	}
}

func TestTensorTableAboveTheLimit(t *testing.T) {
	size := int64(headerSize + maxTensorTableBytes + 1<<20)
	count := uint64(size-headerSize) / minTensorInfoBytes
	// The zero word repeats, so every entry is a valid 24-byte entry.
	r := repeating{head: rawHeader(3, count, 0), size: size}
	var err error
	got := allocated(func() { _, err = Parse(t.Context(), r, size, "") })
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("error = %v, want ErrCorrupt", err)
	}
	if !strings.Contains(err.Error(), "the tensor table is larger than") {
		t.Errorf("error = %q, want it to name the tensor table", err)
	}
	if got > 4*windowSize {
		t.Errorf("allocated %d bytes, want at most %d", got, 4*windowSize)
	}
}

func TestReadChecksEveryFileOfASplitSet(t *testing.T) {
	names := []string{
		"Osprey-70B-Q4_K_M-00001-of-00003.gguf",
		"Osprey-70B-Q4_K_M-00002-of-00003.gguf",
		"Osprey-70B-Q4_K_M-00003-of-00003.gguf",
	}
	first := modelFile(3).u16("split.no", 0).u16("split.count", 3).bytes()
	second := shardFile(1, 3).bytes()
	third := shardFile(2, 3).bytes()

	t.Run("a later file is cut by one byte", func(t *testing.T) {
		dir := writeFiles(t, map[string][]byte{names[0]: first, names[1]: second[:len(second)-1], names[2]: third})
		info, err := Read(t.Context(), filepath.Join(dir, names[0]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if f := info.Files[1]; !f.Present || f.DiskBytes != int64(len(second)-1) || f.StatedBytes != int64(len(second)) || f.Problem != "" {
			t.Errorf("Files[1] = %+v, want present, %d bytes, stated %d, no problem", f, len(second)-1, len(second))
		}
		if info.Complete() {
			t.Error("Complete() = true for a cut file")
		}
		if want := int64(len(first) + len(second) + len(third)); info.StatedBytes != want || !info.StatedExact {
			t.Errorf("StatedBytes = %d (exact: %v), want %d and exact", info.StatedBytes, info.StatedExact, want)
		}
	})

	t.Run("the first file is cut and a later file is read", func(t *testing.T) {
		dir := writeFiles(t, map[string][]byte{names[0]: first[:len(first)-1], names[1]: second, names[2]: third})
		info, err := Read(t.Context(), filepath.Join(dir, names[2]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if info.Complete() {
			t.Error("Complete() = true for a cut first file")
		}
		if info.Files[0].StatedBytes != int64(len(first)) {
			t.Errorf("Files[0].StatedBytes = %d, want %d", info.Files[0].StatedBytes, len(first))
		}
	})

	t.Run("a later file is cut inside its tensor table", func(t *testing.T) {
		cut := second[:shardFile(1, 3).tableEnd()-5]
		dir := writeFiles(t, map[string][]byte{names[0]: first, names[1]: cut, names[2]: third})
		info, err := Read(t.Context(), filepath.Join(dir, names[0]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if f := info.Files[1]; !strings.Contains(f.Problem, ErrTruncated.Error()) || f.StatedBytes != 0 {
			t.Errorf("Files[1] = %+v, want a truncated problem and no stated size", f)
		}
		if info.Complete() || info.StatedExact {
			t.Errorf("Complete = %v, StatedExact = %v, want false and false", info.Complete(), info.StatedExact)
		}
	})

	t.Run("a later file is not GGUF", func(t *testing.T) {
		dir := writeFiles(t, map[string][]byte{names[0]: first, names[1]: []byte("These are notes, not a model."), names[2]: third})
		info, err := Read(t.Context(), filepath.Join(dir, names[0]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if f := info.Files[1]; !strings.Contains(f.Problem, ErrNotGGUF.Error()) {
			t.Errorf("Files[1].Problem = %q, want the error that it is not GGUF", f.Problem)
		}
		if info.Complete() {
			t.Error("Complete() = true for a set with a file that is not GGUF")
		}
	})

	t.Run("padding after a later file", func(t *testing.T) {
		padded := append(slices.Clone(second), make([]byte, 10)...)
		dir := writeFiles(t, map[string][]byte{names[0]: first, names[1]: padded, names[2]: third})
		info, err := Read(t.Context(), filepath.Join(dir, names[0]))
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if !info.Complete() {
			t.Errorf("Complete() = false for a set with padding, Files = %+v", info.Files)
		}
	})
}

func TestParseOfALaterFile(t *testing.T) {
	data := shardFile(1, 3).bytes()
	info, err := parseBytes(data, "Osprey-70B-Q4_K_M-00002-of-00003.gguf")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Files[1].StatedBytes != int64(len(data)) {
		t.Errorf("Files[1].StatedBytes = %d, want %d", info.Files[1].StatedBytes, len(data))
	}
	if info.Files[0].StatedBytes != 0 {
		t.Errorf("Files[0].StatedBytes = %d, want 0: the first file is not read", info.Files[0].StatedBytes)
	}
	if info.StatedExact || info.Complete() {
		t.Errorf("StatedExact = %v, Complete = %v, want false and false", info.StatedExact, info.Complete())
	}
}
