package daemon

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/models/gguf"
)

// ggufKV is one key and value of a test GGUF file. The value is a string, a
// uint16 or a uint32.
type ggufKV struct {
	key   string
	value any
}

// ggufBytes returns a GGUF file of version 3 that holds the pairs and no
// tensor. The reader stops before the tensor table, so the file needs none.
// All numbers are little-endian, as the format says.
func ggufBytes(pairs ...ggufKV) []byte {
	le := binary.LittleEndian
	out := []byte("GGUF")
	out = le.AppendUint32(out, 3) // the format version
	out = le.AppendUint64(out, 0) // the number of tensors
	out = le.AppendUint64(out, uint64(len(pairs)))
	for _, p := range pairs {
		out = le.AppendUint64(out, uint64(len(p.key)))
		out = append(out, p.key...)
		switch v := p.value.(type) {
		case string:
			out = le.AppendUint32(out, 8) // the type number of a string
			out = le.AppendUint64(out, uint64(len(v)))
			out = append(out, v...)
		case uint16:
			out = le.AppendUint32(out, 2) // the type number of a uint16
			out = le.AppendUint16(out, v)
		case uint32:
			out = le.AppendUint32(out, 4) // the type number of a uint32
			out = le.AppendUint32(out, v)
		default:
			panic(fmt.Sprintf("ggufBytes: no encoding for %T", p.value))
		}
	}
	return out
}

// writeGGUF writes a GGUF file with the pairs and returns its size.
func writeGGUF(t *testing.T, path string, pairs ...ggufKV) int64 {
	t.Helper()
	b := ggufBytes(pairs...)
	writeFile(t, path, b)
	return int64(len(b))
}

// ggufModel returns the pairs of a model with a name, an architecture and a
// context length.
func ggufModel(name, arch string, contextLength uint32) []ggufKV {
	return []ggufKV{
		{"general.architecture", arch},
		{"general.type", "model"},
		{"general.name", name},
		{arch + ".context_length", contextLength},
	}
}

// ggufSplit returns the split keys of file no, counted from 0, of a set of
// count files.
func ggufSplit(no, count uint16) []ggufKV {
	return []ggufKV{{"split.no", no}, {"split.count", count}}
}

func TestModelLibraryListsAGGUFModel(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	path := filepath.Join(root, "tern-9b-Q4_K_M.gguf")
	size := writeGGUF(t, path, ggufModel("Tern 9B", "tern", 8192)...)

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List gave %d models, want 1: %+v", len(got), got)
	}
	m := got[0]
	if m.Engine != engine.LlamaCpp || m.Ref.Format != engine.FormatGGUF {
		t.Errorf("engine or format = %q, %q", m.Engine, m.Ref.Format)
	}
	if m.Ref.Path != path || m.Ref.Name != "tern-9b-q4-k-m" || m.Ref.ContextLength != 8192 || len(m.Ref.Extra) != 0 {
		t.Errorf("ref = %+v, path want %q", m.Ref, path)
	}
	if m.Title != "Tern 9B Q4_K_M" {
		t.Errorf("title = %q, want %q", m.Title, "Tern 9B Q4_K_M")
	}
	if m.SizeBytes != size {
		t.Errorf("size = %d, want %d", m.SizeBytes, size)
	}
	if !strings.HasPrefix(m.Ref.ID, "gguf-tern-9b-q4-k-m-") {
		t.Errorf("ID = %q, want the prefix gguf-tern-9b-q4-k-m-", m.Ref.ID)
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines for a model that can be served: %q", w)
	}
}

func TestModelLibraryListsTheFirstFileOfACompleteSplitSet(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	first := filepath.Join(root, "plover", "plover-3b-00001-of-00002.gguf")
	second := filepath.Join(root, "plover", "plover-3b-00002-of-00002.gguf")
	size := writeGGUF(t, first, append(ggufModel("Plover 3B", "plover", 4096), ggufSplit(0, 2)...)...)
	size += writeGGUF(t, second, ggufSplit(1, 2)...)

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List gave %d models, want 1: %+v", len(got), got)
	}
	m := got[0]
	if m.Ref.Path != first || m.Ref.Name != "plover-3b" {
		t.Errorf("ref = %+v, want the first file and the name plover-3b", m.Ref)
	}
	if len(m.Ref.Extra) != 1 || m.Ref.Extra[0] != (engine.ModelFile{Role: engine.RoleSplit, Path: second}) {
		t.Errorf("extra = %+v, want the second file as a split file", m.Ref.Extra)
	}
	if m.SizeBytes != size {
		t.Errorf("size = %d, want %d", m.SizeBytes, size)
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines for a complete set: %q", w)
	}
}

func TestModelLibraryLeavesOutGGUFFilesThatAreNoModel(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	writeGGUF(t, filepath.Join(root, "good.gguf"), ggufModel("Good", "tern", 4096)...)
	writeGGUF(t, filepath.Join(root, "gull-00001-of-00003.gguf"), append(ggufModel("Gull", "gull", 4096), ggufSplit(0, 3)...)...)
	writeGGUF(t, filepath.Join(root, "kite-00002-of-00002.gguf"), ggufSplit(1, 2)...)
	writeGGUF(t, filepath.Join(root, "mmproj-tern.gguf"), ggufKV{"general.architecture", "clip"}, ggufKV{"general.type", "mmproj"})
	writeGGUF(t, filepath.Join(root, "tern-lora.gguf"), ggufKV{"general.architecture", "tern"}, ggufKV{"general.type", "adapter"})
	writeFile(t, filepath.Join(root, "junk.gguf"), []byte("hello"))

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Name != "good" {
		t.Fatalf("List = %+v, want only good", got)
	}
	warns := warnLines(buf)
	for _, name := range []string{"gull-00001-of-00003.gguf", "junk.gguf"} {
		if !anyContains(warns, name) {
			t.Errorf("no WARN line names %s; log:\n%s", name, buf.String())
		}
	}
	for _, name := range []string{"kite-00002-of-00002.gguf", "mmproj-tern.gguf", "tern-lora.gguf"} {
		if anyContains(warns, name) {
			t.Errorf("a WARN line names %s, which is no model of its own:\n%s", name, buf.String())
		}
	}
}

func TestModelLibraryReadsAGGUFFileAgainOnlyWhenItChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tern.gguf")
	writeGGUF(t, path, ggufModel("Tern", "tern", 4096)...)
	ctx := context.Background()

	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	calls := 0
	l.readGGUF = func(ctx context.Context, p string) (*gguf.Info, error) {
		calls++
		return gguf.Read(ctx, p)
	}
	for range 2 {
		if _, err := l.List(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("reads after two lists = %d, want 1", calls)
	}

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	writeGGUF(t, path, ggufModel("Tern Two", "tern", 4096)...)
	later := st.ModTime().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("reads after a change = %d, want 2", calls)
	}
	if len(got) != 1 || got[0].Title != "Tern Two" {
		t.Fatalf("List after the change = %+v, want the title Tern Two", got)
	}
}

func TestModelLibraryListsModelFilesTwoFoldersDown(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	deep := filepath.Join(root, "kestrel-labs", "tern-9b-GGUF", "tern-9b-Q4_K_M.gguf")
	writeGGUF(t, deep, ggufModel("Tern 9B", "tern", 8192)...)
	pack := filepath.Join(root, "kestrel-labs", "plover-packs", "plover-3b.basalt")
	writeTestPack(t, pack, nil)
	writeGGUF(t, filepath.Join(root, "kestrel-labs", "tern-9b-GGUF", "too-deep", "gull.gguf"), ggufModel("Gull", "gull", 4096)...)

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, m := range got {
		paths[m.Ref.Path] = true
	}
	if len(got) != 2 || !paths[deep] || !paths[pack] {
		t.Fatalf("List = %+v, want %s and %s", got, deep, pack)
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines: %q", w)
	}
}

func TestModelLibraryCountsTheDeepestLevelInTheEntryLimit(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		writeGGUF(t, filepath.Join(root, "pub", "repo", name+".gguf"), ggufModel(name, "tern", 4096)...)
	}
	l := newModelLibrary([]string{root}, testLogger(buf))
	// The root and pub hold one entry each, so repo gets two of the four.
	l.limit = 4

	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > 2 {
		t.Errorf("List gave %d models, want at most 2", len(got))
	}
	if n := strings.Count(buf.String(), "the model folders hold more entries than one scan looks at"); n != 1 {
		t.Errorf("the limit was logged %d times, want once", n)
	}
}

func TestModelLibraryLeavesOutProjectors(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	repo := filepath.Join(root, "kestrel-labs", "tern-vl-GGUF")
	model := filepath.Join(repo, "tern-vl-Q4_K_M.gguf")
	writeGGUF(t, model, ggufModel("Tern VL", "tern", 4096)...)
	projectors := map[string][]ggufKV{
		"tern-vl-vision.gguf":   {{"general.architecture", "clip"}},
		"tern-vl-clip.gguf":     {{"general.architecture", "clip"}, {"general.type", "model"}},
		"tern-vl-f16-proj.gguf": {{"general.architecture", "tern"}, {"general.type", "mmproj"}},
		"mmproj-tern-vl.gguf":   {{"general.architecture", "tern"}},
	}
	for name, pairs := range projectors {
		writeGGUF(t, filepath.Join(repo, name), pairs...)
	}

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Path != model {
		t.Fatalf("List = %+v, want only %s", got, model)
	}
	warns := warnLines(buf)
	for name := range projectors {
		if anyContains(warns, name) {
			t.Errorf("a WARN line names %s, which is a projector:\n%s", name, buf.String())
		}
	}
}
