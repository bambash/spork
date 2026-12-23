package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/basaltpack"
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

// ggufTensorBytes returns a GGUF file of version 3 that holds the pairs and
// one F32 tensor of 64 values at offset 0. The tensor data starts at the next
// multiple of 32 bytes after the tensor table and takes 256 bytes, so the
// file is whole at its full length and cut short at any shorter length.
func ggufTensorBytes(pairs ...ggufKV) []byte {
	le := binary.LittleEndian
	out := ggufBytes(pairs...)
	le.PutUint64(out[8:16], 1)     // the number of tensors
	out = le.AppendUint64(out, 1)  // the length of the tensor name
	out = append(out, 'w')         // the tensor name
	out = le.AppendUint32(out, 1)  // one dimension
	out = le.AppendUint64(out, 64) // of 64 values
	out = le.AppendUint32(out, 0)  // the type F32: 4 bytes a value
	out = le.AppendUint64(out, 0)  // the offset in the tensor data
	for len(out)%32 != 0 {
		out = append(out, 0)
	}
	return append(out, make([]byte, 256)...)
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

	got, err := restedLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Name != "good" {
		t.Fatalf("List = %+v, want only good", got)
	}
	if all, err := restedLibrary([]string{root}, testLogger(&syncBuffer{})).ListAll(context.Background()); err != nil || len(all) != 1 {
		t.Errorf("ListAll = %+v, %v; want only good, as a projector and an adapter are no entry", all, err)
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
	if all, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).ListAll(context.Background()); err != nil || len(all) != 1 {
		t.Errorf("ListAll = %+v, %v; want only the model, as projectors are no entry", all, err)
	}
	warns := warnLines(buf)
	for name := range projectors {
		if anyContains(warns, name) {
			t.Errorf("a WARN line names %s, which is a projector:\n%s", name, buf.String())
		}
	}
}

func TestModelLibraryWarnsThatASingleGGUFFileIsCutShort(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	whole := ggufTensorBytes(ggufModel("Tern", "tern", 4096)...)
	writeFile(t, filepath.Join(root, "tern.gguf"), whole[:len(whole)-10])

	got, err := restedLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List = %+v, want no model for a cut file", got)
	}
	warns := warnLines(buf)
	if len(warns) != 1 {
		t.Fatalf("WARN lines = %q, want exactly 1; log:\n%s", warns, buf.String())
	}
	for _, want := range []string{ggufCutProblem, fmt.Sprintf("disk_bytes=%d", len(whole)-10), fmt.Sprintf("stated_bytes=%d", len(whole))} {
		if !strings.Contains(warns[0], want) {
			t.Errorf("WARN line %q does not contain %q", warns[0], want)
		}
	}
	if strings.Contains(warns[0], "is missing") {
		t.Errorf("WARN line %q says a file is missing", warns[0])
	}

	// The builder makes a file that the library serves when it is whole.
	whole2 := t.TempDir()
	writeFile(t, filepath.Join(whole2, "tern.gguf"), whole)
	got, err = restedLibrary([]string{whole2}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List of the whole file = %+v, want 1 model", got)
	}
}

func TestModelLibraryServesASplitSetOnceItsCutFileIsWhole(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	first := filepath.Join(root, "plover", "plover-3b-00001-of-00002.gguf")
	second := filepath.Join(root, "plover", "plover-3b-00002-of-00002.gguf")
	writeGGUF(t, first, append(ggufModel("Plover 3B", "plover", 4096), ggufSplit(0, 2)...)...)
	whole := ggufTensorBytes(ggufSplit(1, 2)...)
	writeFile(t, second, whole[:len(whole)-10])
	ctx := context.Background()

	l := restedLibrary([]string{root}, testLogger(buf))
	firstReads := 0
	readGGUF := l.readGGUF
	l.readGGUF = func(ctx context.Context, p string) (*gguf.Info, error) {
		if p == first {
			firstReads++
		}
		return readGGUF(ctx, p)
	}

	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List = %+v, want no model while the second file is cut", got)
	}
	if w := warnLines(buf); len(w) != 1 || !strings.Contains(w[0], ggufCutProblem) || !strings.Contains(w[0], "file=2") ||
		!strings.Contains(w[0], fmt.Sprintf("stated_bytes=%d", len(whole))) {
		t.Fatalf("WARN lines = %q, want one cut warning for file 2; log:\n%s", w, buf.String())
	}

	st, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, second, whole)
	later := st.ModTime().Add(time.Minute)
	if err := os.Chtimes(second, later, later); err != nil {
		t.Fatal(err)
	}
	got, err = l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Path != first || len(got[0].Ref.Extra) != 1 || got[0].Ref.Extra[0].Path != second {
		t.Fatalf("List after the second file is whole = %+v, want the set at %s", got, first)
	}
	if firstReads != 2 {
		t.Fatalf("reads of the first file = %d, want 2", firstReads)
	}
	if _, err := l.List(ctx); err != nil {
		t.Fatal(err)
	}
	if firstReads != 2 {
		t.Fatalf("reads of the first file after a list with no change = %d, want 2", firstReads)
	}
	after, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) {
		t.Errorf("the first file changed during the test")
	}
}

func TestModelLibraryWarnsThatAFileOfASplitSetIsMissing(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	first := filepath.Join(root, "kite-00001-of-00002.gguf")
	second := filepath.Join(root, "kite-00002-of-00002.gguf")
	writeGGUF(t, first, append(ggufModel("Kite", "kite", 4096), ggufSplit(0, 2)...)...)
	l := restedLibrary([]string{root}, testLogger(buf))

	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List = %+v, want no model with a missing file", got)
	}
	warns := warnLines(buf)
	if !anyContains(warns, ggufMissingProblem) || !anyContains(warns, "file=2") {
		t.Errorf("WARN lines = %q, want the missing warning for file 2", warns)
	}
	if anyContains(warns, ggufCutProblem) {
		t.Errorf("WARN lines = %q, want no cut warning", warns)
	}

	writeGGUF(t, second, ggufSplit(1, 2)...)
	got, err = l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List after the second file = %+v, want 1 model", got)
	}
}

func TestModelLibraryKeepsFileProblemsOutOfTheModelList(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	writeGGUF(t, filepath.Join(root, "tern.gguf"), ggufModel("Tern", "tern", 4096)...)
	cut := ggufTensorBytes(ggufModel("Gull", "gull", 4096)...)
	writeFile(t, filepath.Join(root, "gull.gguf"), cut[:len(cut)-10])
	kiteCut := ggufTensorBytes(ggufSplit(1, 2)...)
	writeGGUF(t, filepath.Join(root, "kite-00001-of-00002.gguf"), append(ggufModel("Kite", "kite", 4096), ggufSplit(0, 2)...)...)
	writeFile(t, filepath.Join(root, "kite-00002-of-00002.gguf"), kiteCut[:len(kiteCut)-10])
	writeGGUF(t, filepath.Join(root, "plover-00001-of-00002.gguf"), append(ggufModel("Plover", "plover", 4096), ggufSplit(0, 2)...)...)
	writeFile(t, filepath.Join(root, "plover-00002-of-00002.gguf"), []byte("hello"))
	ctx := context.Background()

	l := restedLibrary([]string{root}, testLogger(buf))
	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Name != "tern" {
		t.Fatalf("List = %+v, want only tern", got)
	}
	if warns := warnLines(buf); !anyContains(warns, ggufUnreadableProblem) || !anyContains(warns, "error=") {
		t.Errorf("WARN lines = %q, want an unreadable-file warning with its error", warns)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"gull", "kite", "plover", "left out", "cut short", "error"} {
		if strings.Contains(string(b), banned) {
			t.Errorf("the model list holds %q: %s", banned, b)
		}
	}

	if err := os.Remove(filepath.Join(root, "tern.gguf")); err != nil {
		t.Fatal(err)
	}
	got, err = l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List after the removal = %+v, want no model", got)
	}
	empty, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	esc, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(esc[1 : len(esc)-1]); strings.Contains(string(empty), s) || strings.ContainsAny(string(empty), `/\`) {
		t.Errorf("the empty model list holds a path: %s", empty)
	}

	for _, p := range []string{ggufMissingProblem, ggufUnreadableProblem, ggufCutProblem} {
		if strings.ContainsAny(p, `/\`) {
			t.Errorf("problem %q holds a path separator", p)
		}
	}
}

func TestModelLibraryServesASetAgainOnlyWhenEveryLaterFileIsWhole(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	first := filepath.Join(root, "heron", "heron-7b-00001-of-00002.gguf")
	second := filepath.Join(root, "heron", "heron-7b-00002-of-00002.gguf")
	writeGGUF(t, first, append(ggufModel("Heron 7B", "heron", 4096), ggufSplit(0, 2)...)...)
	whole := ggufTensorBytes(ggufSplit(1, 2)...)
	writeFile(t, second, whole)
	ctx := context.Background()

	l := restedLibrary([]string{root}, testLogger(buf))
	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Path != first {
		t.Fatalf("List of the whole set = %+v, want the set at %s", got, first)
	}

	st, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, second, whole[:len(whole)-10])
	got, err = l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List after the second file is cut = %+v, want no model", got)
	}
	if w := warnLines(buf); !anyContains(w, ggufCutProblem) || !anyContains(w, "file=2") {
		t.Errorf("WARN lines = %q, want the cut warning for file 2; log:\n%s", w, buf.String())
	}
	after, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) {
		t.Errorf("the first file changed during the test")
	}
}

func TestModelLibraryBoundsTheLaterFilesOfASetByTheBudget(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	for _, name := range []string{"aspen", "birch", "cedar"} {
		writeGGUF(t, filepath.Join(root, name+"-00001-of-01024.gguf"), append(ggufModel(name, "aspen", 4096), ggufSplit(0, 1024)...)...)
	}
	// A later file of a set also makes the reader stat the names of its set.
	writeGGUF(t, filepath.Join(root, "delta-00002-of-01024.gguf"), ggufSplit(1, 1024)...)
	ctx := context.Background()
	l := newModelLibrary([]string{root}, testLogger(buf))
	l.limit = 100
	reads := 0
	readGGUF := l.readGGUF
	l.readGGUF = func(ctx context.Context, p string) (*gguf.Info, error) {
		reads++
		return readGGUF(ctx, p)
	}

	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List = %+v, want no model: the budget ran out", got)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1: the reads after the budget ran out must wait", reads)
	}
	const setWarn = "the GGUF split sets in the model folders name more than 100 other files, and one scan checks 100"
	if !strings.Contains(buf.String(), setWarn) {
		t.Errorf("no allowance warning; log:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "the model folders hold more entries than one scan looks at") {
		t.Errorf("the entry-limit warning is logged for a later-file allowance; log:\n%s", buf.String())
	}
	for path, rec := range l.files {
		if len(rec.set) > l.limit {
			t.Errorf("record %s holds %d later files, more than the budget %d", path, len(rec.set), l.limit)
		}
	}

	if _, err := l.List(ctx); err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Errorf("reads after the second list = %d, want 2: a partial model is read again at each list", reads)
	}
}

func TestModelLibraryKeepsASingleFileModelAtTheBudgetLimit(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	writeGGUF(t, filepath.Join(root, "tern.gguf"), ggufModel("Tern", "tern", 4096)...)
	l := newModelLibrary([]string{root}, testLogger(buf))
	l.limit = 1 // the one folder entry uses the whole budget

	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List = %+v, want the single-file model", got)
	}
	if strings.Contains(buf.String(), "the model folders hold more than") {
		t.Errorf("a single file caused the limit warning; log:\n%s", buf.String())
	}
}

func TestModelLibraryServesSetsInAFolderAtTheEntryLimit(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	first := filepath.Join(root, "ibis-00001-of-00002.gguf")
	writeGGUF(t, first, append(ggufModel("Ibis", "ibis", 4096), ggufSplit(0, 2)...)...)
	writeFile(t, filepath.Join(root, "ibis-00002-of-00002.gguf"), ggufTensorBytes(ggufSplit(1, 2)...))
	tern := filepath.Join(root, "tern.gguf")
	writeGGUF(t, tern, ggufModel("Tern", "tern", 4096)...)
	writeFile(t, filepath.Join(root, "notes.txt"), []byte("notes"))
	l := newModelLibrary([]string{root}, testLogger(buf))
	l.limit = 4 // the folder holds exactly the limit, so the walk uses all of it

	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, m := range got {
		paths[m.Ref.Path] = true
	}
	if len(got) != 2 || !paths[first] || !paths[tern] {
		t.Fatalf("List = %+v, want the set at %s and %s", got, first, tern)
	}
	if !strings.Contains(buf.String(), "the model folders hold more entries than one scan looks at") {
		t.Errorf("no entry-limit warning for a full folder; log:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "the GGUF split sets in the model folders") {
		t.Errorf("an allowance warning for a set that fits; log:\n%s", buf.String())
	}
}

func TestGGUFSetKeepsTheStampsOfTheRead(t *testing.T) {
	first := "/models/heron-00001-of-00003.gguf"
	info := &gguf.Info{Files: []gguf.File{
		{Path: first, Present: true},
		{Path: "/models/heron-00002-of-00003.gguf", Present: true, DiskBytes: 40, ModTime: time.Unix(100, 0)},
		{Path: "/models/heron-00003-of-00003.gguf", Present: false},
	}}
	if got := laterFiles(first, info); len(got) != 2 {
		t.Fatalf("laterFiles = %d files, want 2", len(got))
	}
	set, ok := ggufSet(first, info, 0)
	if !ok || len(set) != 2 {
		t.Fatalf("ggufSet = %+v, %v; want two later files and ok", set, ok)
	}
	if set[0].stamp != (stamp{size: 40, modTime: time.Unix(100, 0)}) || set[1].present {
		t.Errorf("set = %+v, want the stamp of the read and an absent third file", set)
	}
	if set, ok := ggufSet(first, info, -1); ok || set != nil {
		t.Errorf("ggufSet with a negative budget = %+v, %v; want nil, not ok", set, ok)
	}
}

func TestCheckSetStopsAtTheBudget(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.gguf")
	writeFile(t, a, []byte("one"))
	st, ok := setFileStamp(a)
	if !ok {
		t.Fatal("setFileStamp: no stamp for a regular file")
	}
	set := []setFile{{path: a, stamp: st, present: true}, {path: a, stamp: st, present: true}}

	budget := 1
	if changed, complete := checkSet(set, &budget); changed || complete || budget != 0 {
		t.Errorf("checkSet with budget 1 = %v, %v, budget %d; want not changed, not complete, budget 0", changed, complete, budget)
	}
	budget = 2
	if changed, complete := checkSet(set, &budget); changed || !complete || budget != 0 {
		t.Errorf("checkSet with budget 2 = %v, %v, budget %d; want not changed, complete, budget 0", changed, complete, budget)
	}
	writeFile(t, a, []byte("three"))
	budget = 2
	if changed, _ := checkSet(set, &budget); !changed {
		t.Error("checkSet did not see a changed file")
	}
}

// ggufFitModel returns the pairs of a model of the llama architecture with
// the keys that the fit facts read.
func ggufFitModel() []ggufKV {
	return append(ggufModel("Tern 9B", "llama", 8192),
		ggufKV{"general.file_type", uint32(15)},
		ggufKV{"llama.block_count", uint32(16)},
		ggufKV{"llama.attention.head_count_kv", uint32(4)},
		ggufKV{"llama.attention.key_length", uint32(64)},
		ggufKV{"llama.attention.value_length", uint32(64)},
	)
}

func TestGGUFEntryFitFacts(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tern-9b.gguf")
	size := writeGGUF(t, path, ggufFitModel()...)

	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List gave %d models, want 1", len(got))
	}
	want := fit.Model{
		Format:        string(engine.FormatGGUF),
		SizeBytes:     size,
		OnDisk:        true,
		Quant:         "Q4_K_M",
		ContextTokens: 8192,
		Geometry:      fit.Geometry{Layers: 16, KVLayers: 16, KVHeads: 4, KeyDim: 64, ValueDim: 64},
	}
	if got[0].Fit != want {
		t.Errorf("Fit = %+v, want %+v", got[0].Fit, want)
	}
}

func TestGGUFFitSkippedValueIsUnknown(t *testing.T) {
	info := &gguf.Info{
		Architecture:  "llama",
		ContextLength: 4096,
		DiskBytes:     100,
		Metadata: gguf.Metadata{
			"llama.block_count":             gguf.Skipped{Len: 64},
			"llama.attention.head_count_kv": uint32(4),
		},
	}
	got := ggufFit(info)
	if got.Geometry.Layers != 0 || got.Geometry.KVLayers != 0 {
		t.Errorf("layers = %d, KV layers = %d for a skipped block count, want 0 and 0", got.Geometry.Layers, got.Geometry.KVLayers)
	}
	if got.Geometry.KVHeads != 4 {
		t.Errorf("KV heads = %d, want 4", got.Geometry.KVHeads)
	}
}

func TestScanKeepsFitFactsWithoutReading(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeGGUF(t, filepath.Join(root, "tern-9b.gguf"), ggufFitModel()...)

	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	calls := 0
	read := l.readGGUF
	l.readGGUF = func(ctx context.Context, p string) (*gguf.Info, error) {
		calls++
		return read(ctx, p)
	}
	first, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("reads after two scans = %d, want 1", calls)
	}
	if len(second) != 1 || len(first) != 1 {
		t.Fatalf("scans gave %d and %d models, want 1 each", len(first), len(second))
	}
	if second[0].Fit.ContextTokens != 8192 || second[0].Fit.Geometry.Layers != 16 {
		t.Errorf("Fit after the second scan = %+v, want the facts of the first read", second[0].Fit)
	}
	if second[0].Fit != first[0].Fit {
		t.Errorf("Fit changed between scans: %+v, then %+v", first[0].Fit, second[0].Fit)
	}
}

func TestGGUFSplitSetFitFactsSumTheShards(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "plover", "plover-3b-00001-of-00002.gguf")
	second := filepath.Join(root, "plover", "plover-3b-00002-of-00002.gguf")
	size := writeGGUF(t, first, append(ggufModel("Plover 3B", "llama", 4096),
		append(ggufSplit(0, 2),
			ggufKV{"llama.block_count", uint32(16)},
			ggufKV{"llama.attention.head_count_kv", uint32(4)},
			ggufKV{"llama.attention.key_length", uint32(64)},
			ggufKV{"llama.attention.value_length", uint32(64)},
		)...)...)
	size += writeGGUF(t, second, ggufSplit(1, 2)...)

	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List gave %d models, want 1", len(got))
	}
	want := fit.Model{
		Format:        string(engine.FormatGGUF),
		SizeBytes:     size,
		OnDisk:        true,
		ContextTokens: 4096,
		Geometry:      fit.Geometry{Layers: 16, KVLayers: 16, KVHeads: 4, KeyDim: 64, ValueDim: 64},
	}
	if got[0].Fit != want {
		t.Errorf("Fit = %+v, want %+v", got[0].Fit, want)
	}
}

func TestModelLibraryMarksADraftGGUF(t *testing.T) {
	for _, arch := range []string{"eagle3", "dflash"} {
		t.Run(arch, func(t *testing.T) {
			buf := &syncBuffer{}
			root := t.TempDir()
			path := filepath.Join(root, "heron-Q8_0.gguf")
			size := writeGGUF(t, path, ggufModel("Heron", arch, 4096)...)

			got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("List gave %d models, want the draft alone: %+v", len(got), got)
			}
			m := got[0]
			if m.Kind != fleet.KindDraft || !m.Kind.IsDraft() {
				t.Errorf("kind = %q, want %q", m.Kind, fleet.KindDraft)
			}
			if m.Ref.Path != path || m.SizeBytes != size {
				t.Errorf("path, size = %q, %d; want %q, %d", m.Ref.Path, m.SizeBytes, path, size)
			}
			if w := warnLines(buf); len(w) != 0 {
				t.Errorf("WARN lines for a draft: %q", w)
			}
		})
	}
}

func TestModelLibraryMarksAnOrdinaryGGUFAModel(t *testing.T) {
	for _, arch := range []string{"tern", "llama"} {
		t.Run(arch, func(t *testing.T) {
			root := t.TempDir()
			writeGGUF(t, filepath.Join(root, "tern-9b-Q4_K_M.gguf"), ggufModel("Tern 9B", arch, 8192)...)

			got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("List gave %d models, want 1: %+v", len(got), got)
			}
			if got[0].Kind != fleet.KindModel || got[0].Kind.IsDraft() {
				t.Errorf("kind = %q, want %q", got[0].Kind, fleet.KindModel)
			}
		})
	}
}

func TestModelLibraryDraftKeepsItsPlaceInTheList(t *testing.T) {
	// The same three files are scanned twice: once with the middle file as an
	// ordinary model and once as a draft. The order and the size of the draft
	// must match the scan of the ordinary model and the file on the disk.
	scan := func(middle string) ([]fleet.ModelEntry, string) {
		root := t.TempDir()
		writeGGUF(t, filepath.Join(root, "a-tern.gguf"), ggufModel("A", "tern", 4096)...)
		middlePath := filepath.Join(root, "b-heron.gguf")
		writeGGUF(t, middlePath, ggufModel("B", middle, 4096)...)
		writeGGUF(t, filepath.Join(root, "c-tern.gguf"), ggufModel("C", "tern", 4096)...)
		got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return got, middlePath
	}
	plain, _ := scan("tern")
	draft, middlePath := scan("eagle3")
	if len(draft) != 3 || len(plain) != 3 {
		t.Fatalf("List gave %d and %d models, want 3 and 3", len(plain), len(draft))
	}
	for i := range plain {
		// The two scans use two folders, so the files are compared by name.
		if filepath.Base(plain[i].Ref.Path) != filepath.Base(draft[i].Ref.Path) {
			t.Errorf("position %d: file %q, want %q of the ordinary scan",
				i, filepath.Base(draft[i].Ref.Path), filepath.Base(plain[i].Ref.Path))
		}
	}
	if draft[1].Kind != fleet.KindDraft || draft[0].Kind.IsDraft() || draft[2].Kind.IsDraft() {
		t.Errorf("kinds = %q, %q, %q; want model, draft, model", draft[0].Kind, draft[1].Kind, draft[2].Kind)
	}
	st, err := os.Stat(middlePath)
	if err != nil {
		t.Fatal(err)
	}
	if draft[1].SizeBytes != st.Size() {
		t.Errorf("draft size = %d, want the file size %d", draft[1].SizeBytes, st.Size())
	}
}

func TestModelLibraryKeepsAModelNamedLikeADraftAModel(t *testing.T) {
	root := t.TempDir()
	writeGGUF(t, filepath.Join(root, "heron-0.5b-draft-Q8_0.gguf"), ggufModel("Heron Draft", "heron", 4096)...)
	writeGGUF(t, filepath.Join(root, "eagle-mtp-tiny.gguf"), ggufModel("Eagle MTP Tiny", "tern", 4096)...)
	writeGGUF(t, filepath.Join(root, "draft", "tiny.gguf"), ggufModel("Tiny", "tern", 4096)...)

	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("List gave %d models, want 3: %+v", len(got), got)
	}
	for _, m := range got {
		if m.Kind != fleet.KindModel {
			t.Errorf("%s: kind = %q, want %q: a name or a folder marks nothing", m.Ref.Path, m.Kind, fleet.KindModel)
		}
	}
}

// writePackWithDrafter writes a version-2 pack with a meta section and an mtp
// drafter section, and returns its size.
func writePackWithDrafter(t *testing.T, path string, meta map[string]any) int64 {
	t.Helper()
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	sections := []struct {
		name string
		data []byte
	}{{"meta", data}, {"mtp/head", []byte("drafter")}}
	total := 64 + 128*len(sections)
	for _, s := range sections {
		total += len(s.data)
	}
	b := make([]byte, total)
	copy(b[0:8], "BASALTMF")
	binary.LittleEndian.PutUint32(b[8:12], 2)
	binary.LittleEndian.PutUint32(b[12:16], uint32(len(sections)))
	binary.LittleEndian.PutUint64(b[16:24], uint64(total))
	off := 64 + 128*len(sections)
	for i, s := range sections {
		entry := b[64+128*i : 64+128*(i+1)]
		copy(entry[0:64], s.name)
		binary.LittleEndian.PutUint64(entry[64:72], uint64(off))
		binary.LittleEndian.PutUint64(entry[72:80], uint64(len(s.data)))
		sum := sha256.Sum256(s.data)
		copy(entry[80:112], sum[:])
		copy(b[off:], s.data)
		off += len(s.data)
	}
	writeFile(t, path, b)
	return int64(total)
}

func TestModelLibraryPackWithDraftersIsNeverADraft(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tern-9b.basalt")
	size := writePackWithDrafter(t, path, testMeta("Tern 9B", "tern", 4096))

	info, err := basaltpack.Read(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Drafters) == 0 {
		t.Fatal("the fixture pack has no drafter, so the test proves nothing")
	}
	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List gave %d models, want the pack: %+v", len(got), got)
	}
	if got[0].Kind.IsDraft() || got[0].Kind != "" {
		t.Errorf("kind = %q, want the zero kind of an ordinary model", got[0].Kind)
	}
	if got[0].SizeBytes != size {
		t.Errorf("size = %d, want %d", got[0].SizeBytes, size)
	}
}

// ggufOther returns the pairs of a model file whose general.type is typ.
func ggufOther(typ string) []ggufKV {
	return []ggufKV{
		{"general.architecture", "tern"},
		{"general.type", typ},
		{"general.name", "Tern 9B"},
	}
}

// infoLines returns the log lines at the info level that hold text.
func infoLines(buf *syncBuffer, text string) []string {
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "level=INFO") && strings.Contains(line, text) {
			out = append(out, line)
		}
	}
	return out
}

func TestModelLibraryListsAGGUFFileOfAnUnknownType(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	model := filepath.Join(root, "tern-9b-Q4_K_M.gguf")
	writeGGUF(t, model, ggufModel("Tern 9B", "tern", 8192)...)
	path := filepath.Join(root, "tern-stats.gguf")
	size := writeGGUF(t, path, ggufOther("seasoning")...)
	ctx := context.Background()

	l := newModelLibrary([]string{root}, testLogger(buf))
	all, err := l.ListAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("ListAll gave %d entries, want 2: %+v", len(all), all)
	}
	var other fleet.ModelEntry
	for _, e := range all {
		if e.Kind.IsOther() {
			other = e
		}
	}
	if other.Ref.Path != path {
		t.Fatalf("ListAll holds no file of the kind other at %s: %+v", path, all)
	}
	if other.GeneralType != "seasoning" || other.Title != "tern-stats.gguf" {
		t.Errorf("general type, title = %q, %q; want seasoning, tern-stats.gguf", other.GeneralType, other.Title)
	}
	if other.SizeBytes != size || other.Engine != "" {
		t.Errorf("size, engine = %d, %q; want %d, empty", other.SizeBytes, other.Engine, size)
	}
	if !reflect.ValueOf(other.Fit).IsZero() {
		t.Errorf("fit = %+v, want no fit facts", other.Fit)
	}
	if !strings.HasPrefix(other.Ref.ID, "gguf-tern-stats-") {
		t.Errorf("ID = %q, want the prefix gguf-tern-stats-", other.Ref.ID)
	}

	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Path != model {
		t.Errorf("List = %+v, want only the model", got)
	}
	if _, err := l.ResolveAny(ctx, other.Ref.ID); err != nil {
		t.Errorf("ResolveAny of the file: %v", err)
	}
	if _, err := l.Resolve(ctx, other.Ref.ID); !errors.Is(err, fleet.ErrModelNotFound) {
		t.Errorf("Resolve of the file = %v, want fleet.ErrModelNotFound", err)
	}
}

func TestModelLibraryLogsAnUnknownTypeOnceForEachRead(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	path := filepath.Join(root, "tern-stats.gguf")
	writeGGUF(t, path, ggufOther("seasoning")...)
	ctx := context.Background()

	l := newModelLibrary([]string{root}, testLogger(buf))
	all, err := l.ListAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.ListAll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Resolve(ctx, all[0].Ref.ID); !errors.Is(err, fleet.ErrModelNotFound) {
		t.Fatalf("Resolve = %v, want fleet.ErrModelNotFound", err)
	}
	lines := infoLines(buf, "general_type=seasoning")
	if len(lines) != 1 {
		t.Fatalf("info lines after two scans = %d, want 1; log:\n%s", len(lines), buf.String())
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines for a file of an unknown type: %q", w)
	}

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	writeGGUF(t, path, ggufOther("seasoning")...)
	later := st.ModTime().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ListAll(ctx); err != nil {
		t.Fatal(err)
	}
	if lines := infoLines(buf, "general_type=seasoning"); len(lines) != 2 {
		t.Errorf("info lines after a change = %d, want 2", len(lines))
	}
}

func TestModelLibraryListsASplitSetOfAnUnknownType(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	first := filepath.Join(root, "tern-stats-00001-of-00002.gguf")
	second := filepath.Join(root, "tern-stats-00002-of-00002.gguf")
	size := writeGGUF(t, first, append(ggufOther("seasoning"), ggufSplit(0, 2)...)...)
	size += writeGGUF(t, second, ggufSplit(1, 2)...)

	got, err := restedLibrary([]string{root}, testLogger(buf)).ListAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("ListAll gave %d entries, want 1: %+v", len(got), got)
	}
	e := got[0]
	if !e.Kind.IsOther() || e.Ref.Path != first || e.Ref.Name != "tern-stats" {
		t.Errorf("kind, path, name = %q, %q, %q", e.Kind, e.Ref.Path, e.Ref.Name)
	}
	if len(e.Ref.Extra) != 1 || e.Ref.Extra[0] != (engine.ModelFile{Role: engine.RoleSplit, Path: second}) {
		t.Errorf("extra = %+v, want the second file as a split file", e.Ref.Extra)
	}
	if e.SizeBytes != size {
		t.Errorf("size = %d, want %d", e.SizeBytes, size)
	}

	// Without the second file, the set is incomplete: it is left out with a warning.
	partial := t.TempDir()
	writeGGUF(t, filepath.Join(partial, "tern-stats-00001-of-00002.gguf"), append(ggufOther("seasoning"), ggufSplit(0, 2)...)...)
	buf = &syncBuffer{}
	got, err = restedLibrary([]string{partial}, testLogger(buf)).ListAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("ListAll of an incomplete set = %+v, want none", got)
	}
	if w := warnLines(buf); len(w) != 1 {
		t.Errorf("WARN lines = %q, want exactly 1", w)
	}
}

func TestModelLibraryCleansTheUnknownType(t *testing.T) {
	root := t.TempDir()
	writeGGUF(t, filepath.Join(root, "tern-stats.gguf"), ggufOther("seasoning\n"+strings.Repeat("x", 300))...)
	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).ListAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("ListAll = %+v, want 1 entry", got)
	}
	g := got[0].GeneralType
	if n := len([]rune(g)); n == 0 || n > 120 {
		t.Errorf("general type has %d characters, want 1 to 120", n)
	}
	if strings.IndexFunc(g, unicode.IsControl) >= 0 {
		t.Errorf("general type %q holds a control character", g)
	}

	empty := t.TempDir()
	writeGGUF(t, filepath.Join(empty, "tern-stats.gguf"), ggufOther("")...)
	got, err = newModelLibrary([]string{empty}, testLogger(&syncBuffer{})).ListAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Kind.IsOther() || got[0].GeneralType != "" {
		t.Errorf("empty type: ListAll = %+v, want one file of the kind other with no type", got)
	}
}

func TestModelLibraryLeavesOutAGGUFFileStillWritten(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tern-9b-Q4_K_M.gguf")
	writeGGUF(t, path, ggufModel("Tern 9B", "tern", 8192)...)
	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	writing := true
	l.held = func(string) (bool, error) { return writing, nil }
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("a GGUF file that a program writes: listed %d models, want 0", len(got))
	}
	writing = false
	got, err = l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("after the writer closed the GGUF file: listed %d models, want 1", len(got))
	}
}
