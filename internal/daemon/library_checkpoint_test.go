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

	"spork/internal/engine"
	"spork/internal/models/checkpoint"
)

// safetensorsBytes returns a safetensors file whose header names one tensor
// of two F16 values, which take four bytes, followed by dataBytes zero bytes.
// With dataBytes below 4 the file is cut short.
func safetensorsBytes(dataBytes int) []byte {
	header := `{"w":{"dtype":"F16","shape":[2],"data_offsets":[0,4]}}`
	out := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
	out = append(out, header...)
	return append(out, make([]byte, dataBytes)...)
}

// writeCheckpointConfig writes the config.json of a checkpoint with a
// context length.
func writeCheckpointConfig(t *testing.T, dir string, contextLength int) {
	t.Helper()
	cfg := fmt.Sprintf(`{"architectures":["TernForCausalLM"],"model_type":"tern","max_position_embeddings":%d}`, contextLength)
	writeFile(t, filepath.Join(dir, "config.json"), []byte(cfg))
}

// writeCheckpoint writes a whole checkpoint in dir, a config.json and one
// weight file, and returns the size of the weight file.
func writeCheckpoint(t *testing.T, dir string, contextLength int) int64 {
	t.Helper()
	writeCheckpointConfig(t, dir, contextLength)
	b := safetensorsBytes(4)
	writeFile(t, filepath.Join(dir, "model.safetensors"), b)
	return int64(len(b))
}

func TestModelLibraryListsACheckpoint(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	gull := filepath.Join(root, "gull-1b")
	size := writeCheckpoint(t, gull, 4096)
	plover := filepath.Join(root, "org", "plover-2b")
	writeCheckpoint(t, plover, 2048)
	writeCheckpoint(t, filepath.Join(root, "a", "b", "kite-1b"), 2048)

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("List gave %d models, want 2: %+v", len(got), got)
	}
	g, p := got[0], got[1]
	if g.Engine != engine.VLLM || g.Ref.Format != engine.FormatSafetensors {
		t.Errorf("engine or format = %q, %q", g.Engine, g.Ref.Format)
	}
	if g.Ref.Path != gull || g.Ref.Name != "gull-1b" || g.Title != "gull-1b" || g.Ref.ContextLength != 4096 {
		t.Errorf("gull = %+v, path want %q", g, gull)
	}
	if g.SizeBytes != size {
		t.Errorf("size = %d, want %d", g.SizeBytes, size)
	}
	if !strings.HasPrefix(g.Ref.ID, "safetensors-gull-1b-") {
		t.Errorf("ID = %q, want the prefix safetensors-gull-1b-", g.Ref.ID)
	}
	if p.Ref.Path != plover || p.Ref.Name != "plover-2b" {
		t.Errorf("plover = %+v, path want %q", p, plover)
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines for checkpoints that can be served: %q", w)
	}
}

func TestModelLibraryLeavesOutCheckpointsWithoutWholeWeights(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	writeCheckpoint(t, filepath.Join(root, "good"), 4096)
	writeCheckpointConfig(t, filepath.Join(root, "tern-noweights"), 4096)
	cut := filepath.Join(root, "tern-cut")
	writeCheckpointConfig(t, cut, 4096)
	writeFile(t, filepath.Join(cut, "model.safetensors"), safetensorsBytes(1))
	missing := filepath.Join(root, "tern-missing")
	writeCheckpointConfig(t, missing, 4096)
	writeFile(t, filepath.Join(missing, "model-00001-of-00002.safetensors"), safetensorsBytes(4))

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Name != "good" {
		t.Fatalf("List = %+v, want only good", got)
	}
	warns := warnLines(buf)
	for _, name := range []string{"tern-cut", "tern-missing"} {
		if !anyContains(warns, name) {
			t.Errorf("no WARN line names %s; log:\n%s", name, buf.String())
		}
	}
	if anyContains(warns, "tern-noweights") {
		t.Errorf("a WARN line names a folder that is no checkpoint:\n%s", buf.String())
	}
}

func TestModelLibraryReadsACheckpointAgainOnlyWhenItChanges(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "tern-1b")
	writeCheckpoint(t, dir, 4096)
	ctx := context.Background()

	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	calls := 0
	l.readCheckpoint = func(ctx context.Context, d string) (*checkpoint.Info, error) {
		calls++
		return checkpoint.Read(ctx, d)
	}
	for range 2 {
		if _, err := l.List(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("reads after two lists = %d, want 1", calls)
	}

	config := filepath.Join(dir, "config.json")
	st, err := os.Stat(config)
	if err != nil {
		t.Fatal(err)
	}
	writeCheckpointConfig(t, dir, 8192)
	later := st.ModTime().Add(time.Minute)
	if err := os.Chtimes(config, later, later); err != nil {
		t.Fatal(err)
	}
	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("reads after a change = %d, want 2", calls)
	}
	if len(got) != 1 || got[0].Ref.ContextLength != 8192 {
		t.Fatalf("List after the change = %+v, want the context length 8192", got)
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	got, err = l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 || len(l.files) != 0 {
		t.Fatalf("after the removal: List = %+v, cache = %d entries, want none", got, len(l.files))
	}
}

func TestModelLibraryLogsABrokenCheckpointOnce(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	dir := filepath.Join(root, "tern-cut")
	writeCheckpointConfig(t, dir, 4096)
	weights := filepath.Join(dir, "model.safetensors")
	writeFile(t, weights, safetensorsBytes(1))
	ctx := context.Background()

	l := newModelLibrary([]string{root}, testLogger(buf))
	calls := 0
	l.readCheckpoint = func(ctx context.Context, d string) (*checkpoint.Info, error) {
		calls++
		return checkpoint.Read(ctx, d)
	}
	if _, err := l.List(ctx); err != nil {
		t.Fatal(err)
	}
	// Still cut short, but larger: the scan reads it again and finds the
	// same problem.
	writeFile(t, weights, safetensorsBytes(2))
	got, err := l.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("List = %+v, want none", got)
	}
	if calls != 2 {
		t.Fatalf("reads = %d, want 2: a change of the size must cause a read", calls)
	}
	n := 0
	for _, line := range warnLines(buf) {
		if strings.Contains(line, "tern-cut") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the problem was logged %d times, want once; log:\n%s", n, buf.String())
	}
}
