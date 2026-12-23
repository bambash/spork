package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/models/checkpoint"
)

// writeTestPack writes a version-2, one-file pack and returns its size. With
// meta nil the pack has no section; otherwise it has one meta section.
func writeTestPack(t *testing.T, path string, meta map[string]any) int64 {
	t.Helper()
	var b []byte
	if meta == nil {
		b = make([]byte, 64)
		copy(b[0:8], "BASALTMF")
		binary.LittleEndian.PutUint32(b[8:12], 2)
		binary.LittleEndian.PutUint64(b[16:24], 64)
	} else {
		data, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		total := 64 + 128 + len(data)
		b = make([]byte, total)
		copy(b[0:8], "BASALTMF")
		binary.LittleEndian.PutUint32(b[8:12], 2)
		binary.LittleEndian.PutUint32(b[12:16], 1)
		binary.LittleEndian.PutUint64(b[16:24], uint64(total))
		entry := b[64:192]
		copy(entry[0:64], "meta")
		binary.LittleEndian.PutUint64(entry[64:72], 192)
		binary.LittleEndian.PutUint64(entry[72:80], uint64(len(data)))
		sum := sha256.Sum256(data)
		copy(entry[80:112], sum[:])
		copy(b[192:], data)
	}
	writeFile(t, path, b)
	return int64(len(b))
}

// writeFile writes b to path, and makes the folder of path first.
func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// testMeta returns the meta section of a pack with a name and a context
// length.
func testMeta(name, arch string, contextLength int) map[string]any {
	return map[string]any{
		"name": name,
		"gguf_kv": map[string]any{
			"general.architecture":   arch,
			arch + ".context_length": contextLength,
		},
	}
}

// writeLaterPart writes a pack file that is a later part of a pack.
func writeLaterPart(t *testing.T, path string) {
	t.Helper()
	b := make([]byte, 64)
	copy(b[0:8], "BASALTMF")
	binary.LittleEndian.PutUint32(b[8:12], 3)
	binary.LittleEndian.PutUint64(b[16:24], 64)
	b[24] = 1
	b[25] = 1
	writeFile(t, path, b)
}

// writeIncompletePack writes the first part of a two-part pack whose second
// part is missing. The name must end in "-01.basalt".
func writeIncompletePack(t *testing.T, path string) {
	t.Helper()
	b := make([]byte, 104)
	copy(b[0:8], "BASALTMF")
	binary.LittleEndian.PutUint32(b[8:12], 3)
	binary.LittleEndian.PutUint64(b[16:24], 104)
	b[25] = 1
	for i := 32; i < 64; i++ {
		b[i] = 0x01
	}
	binary.LittleEndian.PutUint64(b[64:72], 100)
	for i := 72; i < 104; i++ {
		b[i] = 0x01
	}
	writeFile(t, path, b)
}

// warnLines returns the lines of the log that are at WARN level.
func warnLines(buf *syncBuffer) []string {
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "level=WARN") {
			out = append(out, line)
		}
	}
	return out
}

func testLogger(buf *syncBuffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// restedLibrary returns a library whose clock is an hour ahead, so every file
// of the test is at rest.
func restedLibrary(dirs []string, log *slog.Logger) *modelLibrary {
	l := newModelLibrary(dirs, log)
	l.now = func() time.Time { return time.Now().Add(time.Hour) }
	return l
}

func TestPackLibraryListsThePacksOfTheModelFolders(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	root := t.TempDir()
	tern := filepath.Join(root, "tern-9b.basalt")
	ternSize := writeTestPack(t, tern, testMeta("Tern 9B", "tern", 32768))
	writeTestPack(t, filepath.Join(root, "plover", "plover-3b-NVFP4.basalt"), nil)
	writeTestPack(t, filepath.Join(root, "plover", "deeper", "deepest", "gull.basalt"), nil)
	writeFile(t, filepath.Join(root, "notes.txt"), []byte("text"))

	l := newModelLibrary([]string{root}, log)
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("List gave %d models, want 2: %+v", len(got), got)
	}
	plover, tern2 := got[0], got[1]
	if plover.Title != "plover-3b-NVFP4" || plover.Ref.Name != "plover-3b-nvfp4" || plover.Ref.ContextLength != 0 {
		t.Errorf("plover = %+v", plover)
	}
	if tern2.Title != "Tern 9B" {
		t.Errorf("tern title = %q, want %q", tern2.Title, "Tern 9B")
	}
	if tern2.Engine != engine.Basalt || tern2.Ref.Format != engine.FormatBasaltPack {
		t.Errorf("tern engine or format = %q, %q", tern2.Engine, tern2.Ref.Format)
	}
	if tern2.Ref.Path != tern || tern2.Ref.Name != "tern-9b" || tern2.Ref.ContextLength != 32768 {
		t.Errorf("tern ref = %+v, path want %q", tern2.Ref, tern)
	}
	if tern2.SizeBytes != ternSize {
		t.Errorf("tern size = %d, want %d", tern2.SizeBytes, ternSize)
	}
	if tern2.Demo {
		t.Error("a pack is marked as a demo model")
	}
	if !strings.HasPrefix(tern2.Ref.ID, "basalt-tern-9b-") {
		t.Errorf("tern ID = %q, want the prefix basalt-tern-9b-", tern2.Ref.ID)
	}
	for _, m := range got {
		if strings.Contains(m.Ref.Path, "deepest") {
			t.Errorf("a model %q is below the subfolder of a subfolder of a subfolder", m.Ref.Path)
		}
	}
}

func TestPackLibraryIDsAreStableURLSafeAndUnique(t *testing.T) {
	log := testLogger(&syncBuffer{})
	a, b := t.TempDir(), t.TempDir()
	writeTestPack(t, filepath.Join(a, "same.basalt"), nil)
	writeTestPack(t, filepath.Join(b, "same.basalt"), nil)
	ctx := context.Background()

	l := newModelLibrary([]string{a, b}, log)
	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("List gave %d models, want 2", len(got))
	}
	idPattern := regexp.MustCompile(`^basalt-[a-z0-9][a-z0-9.-]*-[0-9a-f]{8}$`)
	if got[0].Ref.ID == got[1].Ref.ID {
		t.Fatalf("two packs of one name have the same ID %q", got[0].Ref.ID)
	}
	for _, m := range got {
		if m.Ref.Name != "same" {
			t.Errorf("served name = %q, want same", m.Ref.Name)
		}
		if !idPattern.MatchString(m.Ref.ID) {
			t.Errorf("ID %q does not match %v", m.Ref.ID, idPattern)
		}
		if url.PathEscape(m.Ref.ID) != m.Ref.ID {
			t.Errorf("ID %q is not URL safe", m.Ref.ID)
		}
	}

	again, err := newModelLibrary([]string{a, b}, log).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if again[i].Ref.ID != got[i].Ref.ID {
			t.Errorf("a new library gives ID %q, want %q", again[i].Ref.ID, got[i].Ref.ID)
		}
	}

	m, err := l.Resolve(ctx, got[1].Ref.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Ref.Path != got[1].Ref.Path {
		t.Errorf("Resolve gave path %q, want %q", m.Ref.Path, got[1].Ref.Path)
	}
	if _, err := l.Resolve(ctx, "basalt-none-00000000"); !errors.Is(err, fleet.ErrModelNotFound) {
		t.Errorf("Resolve of an unknown ID: err = %v, want ErrModelNotFound", err)
	}
}

func TestServedName(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"Tern-9B-NVFP4", "tern-9b-nvfp4"},
		{"  --Odd name__x ", "odd-name-x"},
		{".hidden", "hidden"},
		{"v3.5 mini", "v3.5-mini"},
		{"日本", "pack"},
		{"", "pack"},
	}
	for _, tc := range tests {
		if got := servedName(tc.in); got != tc.want {
			t.Errorf("servedName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	long := servedName(strings.Repeat("ab-", 40))
	if len(long) > maxServedName || strings.HasSuffix(long, "-") || strings.HasSuffix(long, ".") {
		t.Errorf("long served name = %q, want at most %d bytes and no end dash or dot", long, maxServedName)
	}
	shape := regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
	for _, s := range []string{long, servedName("Tern-9B-NVFP4"), servedName("日本")} {
		if !shape.MatchString(s) {
			t.Errorf("served name %q does not match %v", s, shape)
		}
	}
}

func TestPackLibraryLeavesOutWhatItCannotServe(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "good.basalt"), testMeta("Good", "tern", 4096))
	writeFile(t, filepath.Join(root, "junk.basalt"), []byte("hello"))
	writeLaterPart(t, filepath.Join(root, "gull-02.basalt"))
	writeIncompletePack(t, filepath.Join(root, "tern-01.basalt"))

	got, err := restedLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Name != "good" {
		t.Fatalf("List = %+v, want only good", got)
	}
	warns := warnLines(buf)
	for _, name := range []string{"junk.basalt", "tern-01.basalt"} {
		if !anyContains(warns, name) {
			t.Errorf("no WARN line names %s; log:\n%s", name, buf.String())
		}
	}
	if anyContains(warns, "gull-02.basalt") {
		t.Errorf("a WARN line names the later part gull-02.basalt:\n%s", buf.String())
	}
}

func anyContains(lines []string, s string) bool {
	for _, line := range lines {
		if strings.Contains(line, s) {
			return true
		}
	}
	return false
}

func TestPackLibraryLogsAFolderProblemOnce(t *testing.T) {
	buf := &syncBuffer{}
	missing := filepath.Join(t.TempDir(), "absent")
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "one.basalt"), nil)
	l := newModelLibrary([]string{missing, root}, testLogger(buf))
	ctx := context.Background()

	for range 2 {
		got, err := l.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("List gave %d models, want 1", len(got))
		}
	}
	if n := strings.Count(buf.String(), "a model folder cannot be read"); n != 1 {
		t.Errorf("the problem was logged %d times, want once; log:\n%s", n, buf.String())
	}

	if err := os.MkdirAll(missing, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := l.List(ctx); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(buf.String(), "a model folder can be read again"); n != 1 {
		t.Errorf("the recovery was logged %d times, want once; log:\n%s", n, buf.String())
	}
}

func TestPackLibraryReadsAPackAgainOnlyWhenItChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tern.basalt")
	writeTestPack(t, path, testMeta("Tern 9B", "tern", 4096))
	ctx := context.Background()

	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	calls := 0
	l.readPack = func(ctx context.Context, p string) (*basaltpack.Info, error) {
		calls++
		return basaltpack.Read(ctx, p)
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
	writeTestPack(t, path, testMeta("Tern 9B Two", "tern", 4096))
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
	if len(got) != 1 || got[0].Title != "Tern 9B Two" {
		t.Fatalf("List after the change = %+v, want the title Tern 9B Two", got)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got, err = l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List after the removal = %+v, want none", got)
	}
	if len(l.files) != 0 {
		t.Errorf("the cache holds %d files after the removal, want 0", len(l.files))
	}
}

func TestPackLibraryStopsAtTheEntryLimit(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		writeTestPack(t, filepath.Join(root, name+".basalt"), nil)
	}
	l := newModelLibrary([]string{root}, testLogger(buf))
	l.limit = 3

	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > 3 {
		t.Errorf("List gave %d models, want at most 3", len(got))
	}
	if n := strings.Count(buf.String(), "the model folders hold more entries than one scan looks at"); n != 1 {
		t.Errorf("the limit was logged %d times, want once", n)
	}
}

func TestModelFolders(t *testing.T) {
	abs1, abs2 := t.TempDir(), t.TempDir()
	got := modelFolders(config.Models{Dir: abs1, ExtraDirs: []string{"", "relative", abs1, abs2 + string(filepath.Separator)}})
	if want := []string{abs1, abs2}; !slices.Equal(got, want) {
		t.Errorf("modelFolders = %q, want %q", got, want)
	}
	if got := modelFolders(config.Models{ExtraDirs: []string{}}); len(got) != 0 {
		t.Errorf("modelFolders with no folders = %q, want none", got)
	}
}

func TestPackLibrarySkipsLinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeTestPack(t, filepath.Join(outside, "outside.basalt"), nil)
	outsideFolder := t.TempDir()
	writeTestPack(t, filepath.Join(outsideFolder, "inner.basalt"), nil)
	if err := os.Symlink(filepath.Join(outside, "outside.basalt"), filepath.Join(root, "link.basalt")); err != nil {
		t.Skipf("symbolic links are not available: %v", err)
	}
	if err := os.Symlink(outsideFolder, filepath.Join(root, "linked")); err != nil {
		t.Skipf("symbolic links are not available: %v", err)
	}

	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("List through links = %+v, want none", got)
	}
}

func TestModelLibraryGivesOneNameInEachFormatItsOwnID(t *testing.T) {
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "same.basalt"), nil)
	writeGGUF(t, filepath.Join(root, "same.gguf"), ggufModel("Same", "tern", 4096)...)
	writeCheckpoint(t, filepath.Join(root, "same"), 4096)
	wantPrefixes := []string{"basalt-same-", "gguf-same-", "safetensors-same-"}

	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(wantPrefixes) {
		t.Fatalf("List gave %d models, want %d: %+v", len(got), len(wantPrefixes), got)
	}
	// The titles are equal without case, so the IDs give the order.
	for i, m := range got {
		if m.Ref.Name != "same" || !strings.HasPrefix(m.Ref.ID, wantPrefixes[i]) {
			t.Errorf("model %d: name %q, ID %q, want the name same and the prefix %q", i, m.Ref.Name, m.Ref.ID, wantPrefixes[i])
		}
	}
}

// The folders change while lists run. Run with -race on Linux.
func TestModelLibrarySetDirsDuringScans(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeTestPack(t, filepath.Join(a, "tern-9b.basalt"), nil)
	writeTestPack(t, filepath.Join(b, "plover-3b.basalt"), nil)
	l := newModelLibrary([]string{a}, testLogger(&syncBuffer{}))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 20 {
				if _, err := l.List(context.Background()); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	for i := range 20 {
		if i%2 == 0 {
			l.setDirs([]string{b})
		} else {
			l.setDirs([]string{a, b})
		}
	}
	wg.Wait()

	l.setDirs([]string{b, "relative", b})
	got, err := l.List(context.Background())
	if err != nil || len(got) != 1 || got[0].Title != "plover-3b" {
		t.Errorf("List after setDirs = %+v, %v; want the model of the new folder only", got, err)
	}
}

func TestPackLibraryGivesAStampThatChangesWithTheFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tern.basalt")
	writeTestPack(t, path, testMeta("Tern 9B", "tern", 4096))
	ctx := context.Background()
	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	stampNow := func() (id, stamp string) {
		t.Helper()
		got, err := l.List(ctx)
		if err != nil || len(got) != 1 {
			t.Fatalf("List = %+v, %v; want one model", got, err)
		}
		return got[0].Ref.ID, got[0].Stamp
	}

	id, before := stampNow()
	if before == "" {
		t.Fatal("the model has no stamp")
	}
	if _, again := stampNow(); again != before {
		t.Errorf("the stamp changed from %q to %q with no change of the file", before, again)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	later := st.ModTime().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	_, after := stampNow()
	if after == before {
		t.Error("the stamp did not change with the change time of the file")
	}
	resolved, err := l.Resolve(ctx, id)
	if err != nil || resolved.Stamp != after {
		t.Errorf("Resolve = stamp %q, %v; want %q", resolved.Stamp, err, after)
	}
}

// TestLibraryEntriesCarryTheArchitecture checks that a model keeps the
// architecture that its file states, and nothing that the engine package
// refuses.
func TestLibraryEntriesCarryTheArchitecture(t *testing.T) {
	ctx := context.Background()
	t.Run("pack", func(t *testing.T) {
		root := t.TempDir()
		writeTestPack(t, filepath.Join(root, "tern-9b-IQ1_M.basalt"), map[string]any{
			"name":    "Tern 9B",
			"gguf_kv": map[string]any{"general.architecture": "tern"},
		})
		got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(ctx)
		if err != nil || len(got) != 1 || got[0].Architecture != "tern" {
			t.Fatalf("List = %+v, %v; want one pack with the architecture tern", got, err)
		}
	})
	t.Run("gguf", func(t *testing.T) {
		for _, tt := range []struct{ arch, want string }{{"heron", "heron"}, {"bad arch", ""}} {
			root := t.TempDir()
			writeGGUF(t, filepath.Join(root, "heron-Q8_0.gguf"), ggufModel("Heron", tt.arch, 4096)...)
			got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(ctx)
			if err != nil || len(got) != 1 || got[0].Architecture != tt.want {
				t.Errorf("architecture %q: List = %+v, %v; want %q", tt.arch, got, err, tt.want)
			}
		}
	})
	t.Run("checkpoint", func(t *testing.T) {
		tests := []struct {
			name  string
			archs []string
			want  string
		}{
			{"one name", []string{"tern"}, "tern"},
			{"two names", []string{"tern", "heron"}, ""},
			{"an invalid name", []string{"bad name"}, ""},
			{"no name", nil, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				entry := checkpointEntry(t.TempDir(), &checkpoint.Info{Architectures: tt.archs})
				if entry.Architecture != tt.want {
					t.Errorf("Architecture = %q, want %q", entry.Architecture, tt.want)
				}
			})
		}
	})
}

func TestPackEntryFitFacts(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "tern-9b-IQ1_M.basalt")
	meta := map[string]any{
		"name": "Tern 9B",
		"gguf_kv": map[string]any{
			"general.architecture":         "tern",
			"tern.context_length":          4096,
			"tern.block_count":             32,
			"tern.attention.head_count_kv": 8,
			"tern.attention.key_length":    128,
			"tern.attention.value_length":  128,
		},
	}
	size := writeTestPack(t, path, meta)

	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List gave %d models, want 1", len(got))
	}
	want := fit.Model{
		Format:        string(engine.FormatBasaltPack),
		SizeBytes:     size,
		OnDisk:        true,
		Quant:         "IQ1_M",
		ContextTokens: 4096,
		Geometry:      fit.Geometry{Layers: 32, KVLayers: 32, KVHeads: 8, KeyDim: 128, ValueDim: 128},
	}
	if got[0].Fit != want {
		t.Errorf("Fit = %+v, want %+v", got[0].Fit, want)
	}
}

func TestPackEntryFitFactsWithoutMeta(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tern-9b.basalt")
	size := writeTestPack(t, path, nil)

	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List gave %d models, want 1", len(got))
	}
	want := fit.Model{Format: string(engine.FormatBasaltPack), SizeBytes: size, OnDisk: true}
	if got[0].Fit != want {
		t.Errorf("Fit = %+v, want %+v: no geometry and no context without meta", got[0].Fit, want)
	}
}

// writeFirstPartOfTwo writes the first part of a two-part pack. The second part
// states 64 bytes and shares the pack ID of this part, as writeSecondPart does.
func writeFirstPartOfTwo(t *testing.T, path string) {
	t.Helper()
	b := make([]byte, 104)
	copy(b[0:8], "BASALTMF")
	binary.LittleEndian.PutUint32(b[8:12], 3)
	binary.LittleEndian.PutUint64(b[16:24], 104)
	b[25] = 1
	for i := 32; i < 64; i++ {
		b[i] = 0x01
	}
	binary.LittleEndian.PutUint64(b[64:72], 64)
	for i := 72; i < 104; i++ {
		b[i] = 0x01
	}
	writeFile(t, path, b)
}

// writeSecondPart writes the whole second part of the pair that
// writeFirstPartOfTwo starts.
func writeSecondPart(t *testing.T, path string) {
	t.Helper()
	b := make([]byte, 64)
	copy(b[0:8], "BASALTMF")
	binary.LittleEndian.PutUint32(b[8:12], 3)
	binary.LittleEndian.PutUint64(b[16:24], 64)
	b[24] = 1
	b[25] = 1
	for i := 32; i < 64; i++ {
		b[i] = 0x01
	}
	writeFile(t, path, b)
}

// fixedWriter returns a probe that answers held for the path and nothing for
// any other, and counts its calls in calls.
func fixedWriter(held bool, calls *int) func(string) (bool, error) {
	return func(string) (bool, error) {
		*calls++
		return held, nil
	}
}

func TestLibraryLeavesOutAPackThatIsStillWritten(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	path := filepath.Join(root, "tern-9b.basalt")
	writeTestPack(t, path, testMeta("Tern 9B", "tern", 32768))
	st, ok := fileStamp(path)
	if !ok {
		t.Fatal("the test pack is not a regular file")
	}

	l := newModelLibrary([]string{root}, testLogger(buf))
	writing := true
	l.held = func(string) (bool, error) { return writing, nil }
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List while a program writes the pack = %d models, want 0", len(got))
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines for a pack that is still written: %q", w)
	}

	writing = false
	got, err = l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List after the writer closed the pack = %d models, want 1", len(got))
	}
	if got[0].Stamp != st.text() {
		t.Errorf("stamp = %q, want the stamp of the file %q: the list must not change the file", got[0].Stamp, st.text())
	}
}

func TestLibraryWritesAPackInSteps(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	full := filepath.Join(t.TempDir(), "full.basalt")
	writeTestPack(t, full, testMeta("Tern 9B", "tern", 32768))
	whole, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "tern-9b.basalt")
	l := newModelLibrary([]string{root}, testLogger(buf))
	l.held = func(string) (bool, error) { return false, errors.New("no answer") }

	steps := map[string][]byte{
		"header only": whole[:64],
		"half":        whole[:len(whole)/2],
		"whole":       whole,
	}
	for _, name := range []string{"header only", "half", "whole"} {
		writeFile(t, path, steps[name])
		got, err := l.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if name != "whole" && len(got) != 0 {
			t.Errorf("%s: listed %d models, want none", name, len(got))
		}
		if w := warnLines(buf); len(w) != 0 {
			t.Errorf("%s: WARN lines while the pack is written: %q", name, w)
		}
		if name == "whole" && len(got) != 1 {
			t.Errorf("whole: listed %d models, want 1", len(got))
		}
	}
}

func TestLibraryReportsADamagedPackAtRest(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	writeIncompletePack(t, filepath.Join(root, "tern-01.basalt"))
	l := newModelLibrary([]string{root}, testLogger(buf))
	l.now = func() time.Time { return time.Now().Add(31 * time.Second) }
	l.held = func(string) (bool, error) { return false, nil }
	for range 2 {
		if _, err := l.List(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if w := warnLines(buf); len(w) != 1 {
		t.Errorf("WARN lines for a damaged pack at rest = %d, want 1: %q", len(w), w)
	}
}

func TestLibraryListsAFreshCompletePack(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "tern-9b.basalt"), testMeta("Tern 9B", "tern", 32768))
	l := newModelLibrary([]string{root}, testLogger(buf))
	l.held = func(string) (bool, error) { return false, nil }
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("a fresh complete pack: listed %d models, want 1", len(got))
	}
}

func TestLibraryLaterPartStillWritten(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	first := filepath.Join(root, "gull-01.basalt")
	second := filepath.Join(root, "gull-02.basalt")
	writeFirstPartOfTwo(t, first)
	writeSecondPart(t, second)
	l := newModelLibrary([]string{root}, testLogger(buf))
	writing := true
	l.held = func(p string) (bool, error) { return writing && p == second, nil }

	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("a pack whose later part is written: listed %d models, want 0", len(got))
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines for a later part that is written: %q", w)
	}

	writing = false
	got, err = l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("after the later part is closed: listed %d models, want 1", len(got))
	}
}

func TestLibraryUnknownWriterListsTheModel(t *testing.T) {
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "tern-9b.basalt"), testMeta("Tern 9B", "tern", 32768))
	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	l.held = func(string) (bool, error) { return false, errors.New("the file system gives no answer") }
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("with no answer about the writer: listed %d models, want 1", len(got))
	}
}

func TestLibraryAsksOnlyWhenAFileChanges(t *testing.T) {
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "tern-9b.basalt"), testMeta("Tern 9B", "tern", 32768))
	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	var calls int
	l.held = fixedWriter(false, &calls)
	for range 2 {
		if _, err := l.List(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Errorf("the writer was asked %d times for a file at rest across two lists, want 1", calls)
	}
}

func TestLibraryWithARealWriter(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("this system cannot tell whether a program writes a file")
	}
	root := t.TempDir()
	path := filepath.Join(root, "tern-9b.basalt")
	writeTestPack(t, path, testMeta("Tern 9B", "tern", 32768))
	w, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("with a real writer open: listed %d models, want 0", len(got))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Errorf("after the writer closed: listed %d models, want 1", len(got))
	}
}

// makeLink makes a symbolic link at link to target, or skips the test when the
// system does not let the test make one.
func makeLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this system does not let the test make a symbolic link: %v", err)
	}
}

// unlistedByName maps the names of the unlisted items of the library to their
// reasons, with the folder of each item left out.
func unlistedByName(t *testing.T, l *modelLibrary, root string) map[string]apitypes.UnlistedReason {
	t.Helper()
	items, dirs, err := l.Unlisted(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]apitypes.UnlistedReason{}
	for _, it := range items {
		i := folderIndex(it.path, dirs)
		if i < 0 {
			t.Fatalf("an unlisted item %q is in no model folder", it.path)
		}
		rel, err := filepath.Rel(dirs[i], it.path)
		if err != nil {
			t.Fatal(err)
		}
		got[filepath.ToSlash(rel)] = it.reason
	}
	return got
}

// TestUnlistedNamesLinks checks that each link of a model folder is named with
// its reason, and that no model of the links is listed.
func TestUnlistedNamesLinks(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	outside := t.TempDir()
	writeTestPack(t, filepath.Join(outside, "outside.basalt"), testMeta("Outside", "tern", 4096))
	writeFile(t, filepath.Join(outside, "outside.gguf"), []byte("not read"))
	outsideFolder := t.TempDir()
	writeTestPack(t, filepath.Join(outsideFolder, "inner.basalt"), nil)
	makeLink(t, filepath.Join(outside, "outside.basalt"), filepath.Join(root, "link.basalt"))
	makeLink(t, filepath.Join(outside, "outside.gguf"), filepath.Join(root, "linked.gguf"))
	makeLink(t, outsideFolder, filepath.Join(root, "linked-repo"))
	makeLink(t, filepath.Join(outside, "missing.basalt"), filepath.Join(root, "broken.basalt"))

	l := newModelLibrary([]string{root}, testLogger(buf))
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("List with only links = %d models, want none", len(got))
	}
	want := map[string]apitypes.UnlistedReason{
		"link.basalt":   apitypes.UnlistedLink,
		"linked.gguf":   apitypes.UnlistedLink,
		"linked-repo":   apitypes.UnlistedLink,
		"broken.basalt": apitypes.UnlistedLink,
	}
	if gotNames := unlistedByName(t, l, root); !maps.Equal(gotNames, want) {
		t.Errorf("unlisted = %v, want %v", gotNames, want)
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines for links: %q", w)
	}
	if strings.Contains(buf.String(), "level=INFO") {
		t.Errorf("INFO lines for links: %q", buf.String())
	}
}

// TestUnlistedReadsNothingBehindALink checks that the readers are never called
// for a link, and that no name of an item is a path outside the model folder.
func TestUnlistedReadsNothingBehindALink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeTestPack(t, filepath.Join(outside, "outside.basalt"), testMeta("Outside", "tern", 4096))
	makeLink(t, filepath.Join(outside, "outside.basalt"), filepath.Join(root, "link.basalt"))

	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	calls := 0
	count := func(string) (bool, error) { calls++; return false, nil }
	l.held = count
	l.readPack = func(ctx context.Context, path string) (*basaltpack.Info, error) {
		calls++
		return basaltpack.Read(ctx, path)
	}
	items, dirs, err := l.Unlisted(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Errorf("readers and the writer probe were called %d times for a link, want none", calls)
	}
	for _, it := range items {
		if strings.HasPrefix(it.path, outside) {
			t.Errorf("an unlisted item %q lies behind the link", it.path)
		}
	}
	if len(items) != 1 || folderIndex(items[0].path, dirs) != 0 {
		t.Errorf("unlisted items = %v, want the one link in the model folder", items)
	}
}

// TestUnlistedLeavesOutCompanionLinks checks that the links that sit beside a
// model are not named, and that a link with another name is.
func TestUnlistedLeavesOutCompanionLinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "file.txt"), []byte("text"))
	outsideFolder := t.TempDir()
	makeLink(t, filepath.Join(outside, "file.txt"), filepath.Join(root, "README.md"))
	makeLink(t, filepath.Join(outside, "file.txt"), filepath.Join(root, "config.json"))
	makeLink(t, filepath.Join(outside, "file.txt"), filepath.Join(root, ".hidden"))
	makeLink(t, outsideFolder, filepath.Join(root, "linked-repo"))

	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	want := map[string]apitypes.UnlistedReason{"linked-repo": apitypes.UnlistedLink}
	if got := unlistedByName(t, l, root); !maps.Equal(got, want) {
		t.Errorf("unlisted = %v, want %v", got, want)
	}
}

// TestUnlistedLinkedLaterPart checks that a pack whose second part is a link is
// listed, and that the link is not named: the reader follows it.
func TestUnlistedLinkedLaterPart(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	first := filepath.Join(root, "gull-01.basalt")
	writeFirstPartOfTwo(t, first)
	secondOutside := filepath.Join(outside, "gull-02.basalt")
	writeSecondPart(t, secondOutside)
	makeLink(t, secondOutside, filepath.Join(root, "gull-02.basalt"))

	l := restedLibrary([]string{root}, testLogger(&syncBuffer{}))
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("a pack with a linked later part: listed %d models, want 1", len(got))
	}
	if names := unlistedByName(t, l, root); len(names) != 0 {
		t.Errorf("unlisted = %v, want none: the reader follows the linked part", names)
	}
}

// TestUnlistedCheckpointWithLinkedShards checks that a checkpoint that holds a
// link stays listed, and that the link is not named.
func TestUnlistedCheckpointWithLinkedShards(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	dir := filepath.Join(root, "tern-chat")
	writeCheckpoint(t, dir, 4096)
	shard := filepath.Join(outside, "extra.safetensors")
	writeFile(t, shard, safetensorsBytes(4))
	makeLink(t, shard, filepath.Join(dir, "extra-link.safetensors"))

	l := restedLibrary([]string{root}, testLogger(&syncBuffer{}))
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("a checkpoint with a linked shard: listed %d models, want 1", len(got))
	}
	if names := unlistedByName(t, l, root); len(names) != 0 {
		t.Errorf("unlisted = %v, want none inside a listed checkpoint", names)
	}
}

// TestUnlistedHiddenFolderIsNotNamed checks that nothing below a folder whose
// name starts with "." is named, even a link to a model.
func TestUnlistedHiddenFolderIsNotNamed(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeTestPack(t, filepath.Join(outside, "outside.basalt"), nil)
	hidden := filepath.Join(root, ".spork-prep")
	if err := os.MkdirAll(hidden, 0o700); err != nil {
		t.Fatal(err)
	}
	makeLink(t, filepath.Join(outside, "outside.basalt"), filepath.Join(hidden, "work.basalt"))
	makeLink(t, filepath.Join(outside, "outside.basalt"), filepath.Join(root, "shown.basalt"))

	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	want := map[string]apitypes.UnlistedReason{"shown.basalt": apitypes.UnlistedLink}
	if got := unlistedByName(t, l, root); !maps.Equal(got, want) {
		t.Errorf("unlisted = %v, want %v", got, want)
	}
}

// TestUnlistedReasons checks the reason of each kind of model that the list
// leaves out: a file that a program writes, an incomplete pack, and a damaged
// file.
func TestUnlistedReasons(t *testing.T) {
	root := t.TempDir()
	writing := filepath.Join(root, "writing.basalt")
	writeTestPack(t, writing, testMeta("Writing", "tern", 4096))
	writeIncompletePack(t, filepath.Join(root, "short-01.basalt"))
	writeFile(t, filepath.Join(root, "damaged.basalt"), []byte("not a pack at all, not even a header"))

	l := restedLibrary([]string{root}, testLogger(&syncBuffer{}))
	l.held = func(p string) (bool, error) { return p == writing, nil }
	want := map[string]apitypes.UnlistedReason{
		"writing.basalt":  apitypes.UnlistedChanging,
		"short-01.basalt": apitypes.UnlistedIncomplete,
		"damaged.basalt":  apitypes.UnlistedUnreadable,
	}
	if got := unlistedByName(t, l, root); !maps.Equal(got, want) {
		t.Errorf("unlisted = %v, want %v", got, want)
	}
}

// TestUnlistedFollowsTheFolder checks that each call reads the folder again: a
// link that is replaced by a model is no longer named at the next call.
func TestUnlistedFollowsTheFolder(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "tern.basalt")
	writeTestPack(t, target, testMeta("Tern", "tern", 4096))
	link := filepath.Join(root, "tern.basalt")
	makeLink(t, target, link)
	l := restedLibrary([]string{root}, testLogger(&syncBuffer{}))

	want := map[string]apitypes.UnlistedReason{"tern.basalt": apitypes.UnlistedLink}
	if got := unlistedByName(t, l, root); !maps.Equal(got, want) {
		t.Fatalf("with the link: unlisted = %v, want %v", got, want)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	writeTestPack(t, link, testMeta("Tern", "tern", 4096))
	if got := unlistedByName(t, l, root); len(got) != 0 {
		t.Errorf("after the model replaced the link: unlisted = %v, want none", got)
	}
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Errorf("after the model replaced the link: listed %d models, want 1", len(got))
	}
}

// TestUnlistedStillWrittenClearsWhenTheWriterCloses checks that an item that
// a program still writes is named at one call and gone at the next call after
// the writer closed the file.
func TestUnlistedStillWrittenClearsWhenTheWriterCloses(t *testing.T) {
	root := t.TempDir()
	writing := filepath.Join(root, "writing.basalt")
	writeTestPack(t, writing, testMeta("Writing", "tern", 4096))
	l := restedLibrary([]string{root}, testLogger(&syncBuffer{}))
	held := true
	l.held = func(p string) (bool, error) { return held && p == writing, nil }

	want := map[string]apitypes.UnlistedReason{"writing.basalt": apitypes.UnlistedChanging}
	if got := unlistedByName(t, l, root); !maps.Equal(got, want) {
		t.Fatalf("while written: unlisted = %v, want %v", got, want)
	}
	held = false
	if got := unlistedByName(t, l, root); len(got) != 0 {
		t.Errorf("after the writer closed the file: unlisted = %v, want none", got)
	}
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Errorf("after the writer closed the file: listed %d models, want 1", len(got))
	}
}

// TestUnlistedNamesALaterPartOnce checks that a later part that a program
// writes is named once, by the first part that holds it, and not as a second
// item.
func TestUnlistedNamesALaterPartOnce(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "gull-01.basalt")
	second := filepath.Join(root, "gull-02.basalt")
	writeFirstPartOfTwo(t, first)
	writeSecondPart(t, second)
	l := restedLibrary([]string{root}, testLogger(&syncBuffer{}))
	l.held = func(p string) (bool, error) { return p == second, nil }
	want := map[string]apitypes.UnlistedReason{"gull-01.basalt": apitypes.UnlistedChanging}
	if got := unlistedByName(t, l, root); !maps.Equal(got, want) {
		t.Errorf("unlisted = %v, want %v", got, want)
	}
}
