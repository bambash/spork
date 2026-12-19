package basaltpack

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// testSection is one section of a pack that a test builds.
type testSection struct {
	name string
	data []byte
	part int
}

// testPack describes a small pack. The tests build every input from it, so
// no test needs a real model file.
type testPack struct {
	version  uint32
	parts    int // number of files; 0 means one
	sections []testSection
}

// testPackID is the pack ID of every test pack that has more than one part.
var testPackID = sha256.Sum256([]byte("the section table of a test pack"))

// build returns the bytes of each part. The first part holds the header, the
// section table and the part table. A later part starts with a short header.
// Section data follows with no alignment, so the files stay small.
func (p testPack) build() [][]byte {
	parts := max(p.parts, 1)
	extra := parts - 1
	var packID [32]byte
	if extra > 0 {
		packID = testPackID
	}

	files := make([][]byte, parts)
	files[0] = make([]byte, headerSize+len(p.sections)*sectionEntrySize+extra*partEntrySize)
	for n := 1; n < parts; n++ {
		files[n] = make([]byte, headerSize)
	}
	for i, s := range p.sections {
		offset := len(files[s.part])
		files[s.part] = append(files[s.part], s.data...)
		putSection(files[0], i, s.name, uint64(offset), uint64(len(s.data)), sha256.Sum256(s.data), byte(s.part))
	}
	for n, f := range files {
		sections := 0
		if n == 0 {
			sections = len(p.sections)
		}
		putHeader(f, p.version, uint32(sections), uint64(len(f)), byte(n), byte(extra), packID)
	}
	for n := 1; n < parts; n++ {
		putPart(files[0], len(p.sections), n, uint64(len(files[n])), packID)
	}
	return files
}

// putHeader writes a file header at the start of buf.
func putHeader(buf []byte, version, sections uint32, fileBytes uint64, part, extra byte, packID [32]byte) {
	le := binary.LittleEndian
	copy(buf, magic)
	le.PutUint32(buf[8:], version)
	le.PutUint32(buf[12:], sections)
	le.PutUint64(buf[16:], fileBytes)
	buf[24], buf[25] = part, extra
	copy(buf[32:headerSize], packID[:])
}

// putSection writes section entry number index.
func putSection(buf []byte, index int, name string, offset, size uint64, sum [32]byte, part byte) {
	le := binary.LittleEndian
	entry := buf[headerSize+index*sectionEntrySize:][:sectionEntrySize]
	clear(entry)
	copy(entry[:sectionNameSize], name)
	le.PutUint64(entry[64:], offset)
	le.PutUint64(entry[72:], size)
	copy(entry[80:112], sum[:])
	entry[112] = part
}

// putPart writes the part entry of the part with the given index (1 or more).
// sections is the size of the section table before it.
func putPart(buf []byte, sections, index int, size uint64, packID [32]byte) {
	entry := buf[headerSize+sections*sectionEntrySize+(index-1)*partEntrySize:][:partEntrySize]
	binary.LittleEndian.PutUint64(entry, size)
	copy(entry[8:], packID[:])
}

// sectionEntry returns section entry number index of the first part, so a
// test can damage one field.
func sectionEntry(buf []byte, index int) []byte {
	return buf[headerSize+index*sectionEntrySize:][:sectionEntrySize]
}

// testMeta is the meta section of the test model "Tern 9B".
func testMeta(t testing.TB) []byte {
	t.Helper()
	return mustJSON(t, map[string]any{
		"format":    "basalt",
		"version":   2,
		"name":      "Tern-9B",
		"converter": map[string]any{"tool": "tools/convert/convert.py"},
		"sources": []any{
			map[string]any{"path": "tern-9b-bf16.gguf", "size": int64(18_500_000_000), "fingerprint_sha256_first_last_64mib_and_size": "5f1e"},
			map[string]any{"path": "hf/config.json", "size": 812, "sha256": "c0de"},
		},
		"gguf_kv": map[string]any{
			"general.architecture":    "tern",
			"general.name":            "Tern 9B",
			"tern.context_length":     65536,
			"general.sampling.temp":   0.7,
			"general.sampling.top_p":  0.9,
			"general.sampling.top_k":  40,
			"general.sampling.min_p":  0.05,
			"tokenizer.chat_template": "{{ messages }}",
		},
		"tensors": map[string]any{
			"blk.0.attn.weight": map[string]any{"type": "NVFP4", "type_id": 40, "shape": []int{8, 8}, "bytes": 32, "offset": 0},
		},
		"license": map[string]any{"name": "Apache License 2.0", "text": "Apache License\nVersion 2.0"},
		"mtp":     nil,
		"vision":  nil,
	})
}

// onePartPack is a pack in one file with a meta section and the sections
// that the derived facts look for.
func onePartPack(t testing.TB) testPack {
	t.Helper()
	return testPack{version: 3, sections: []testSection{
		{name: "meta", data: testMeta(t)},
		{name: "tokenizer/tokenizer.json", data: []byte(`{"version":"1.0"}`)},
		{name: "tokenizer/chat_template.jinja", data: []byte("{{ messages }}")},
		{name: "dense", data: make([]byte, 96)},
		{name: "vision/mmproj", data: make([]byte, 40)},
		{name: "mtp/dense", data: make([]byte, 24)},
		{name: "dflash2", data: make([]byte, 16)},
	}}
}

// threePartPack is a pack in three files. The meta section is in the first.
func threePartPack(t testing.TB) testPack {
	t.Helper()
	return testPack{version: 3, parts: 3, sections: []testSection{
		{name: "meta", data: testMeta(t)},
		{name: "dense", data: make([]byte, 64), part: 0},
		{name: "experts", data: make([]byte, 200), part: 1},
		{name: "dspark/gguf", data: make([]byte, 120), part: 2},
	}}
}

func mustJSON(t testing.TB, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal the test JSON: %v", err)
	}
	return b
}

// writeParts writes the parts of a pack into a new temporary folder under
// the names that the engine uses, and returns the paths.
func writeParts(t *testing.T, name string, files [][]byte) []string {
	t.Helper()
	dir := t.TempDir()
	paths := make([]string, len(files))
	for n, data := range files {
		file := name + packExt
		if len(files) > 1 {
			file = partName(name+"-", n, packExt)
		}
		paths[n] = filepath.Join(dir, file)
		if err := os.WriteFile(paths[n], data, 0o600); err != nil {
			t.Fatalf("write the test pack: %v", err)
		}
	}
	return paths
}

// allocated returns the number of heap bytes that f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
