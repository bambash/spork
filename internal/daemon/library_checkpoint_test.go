package daemon

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/checkpoint"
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

func TestModelLibraryListsACheckpointWithItsShardsInASubfolder(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	heron := filepath.Join(root, "heron-2b")
	writeCheckpointConfig(t, heron, 4096)
	writeFile(t, filepath.Join(heron, "model.safetensors.index.json"),
		[]byte(`{"weight_map":{"w":"tensors/model-00001-of-00002.safetensors","v":"tensors/model-00002-of-00002.safetensors"}}`))
	shard := safetensorsBytes(4)
	writeFile(t, filepath.Join(heron, "tensors", "model-00001-of-00002.safetensors"), shard)
	writeFile(t, filepath.Join(heron, "tensors", "model-00002-of-00002.safetensors"), shard)
	writeFile(t, filepath.Join(root, "outside.safetensors"), shard)
	for name, path := range map[string]string{"egret-1b": "../outside.safetensors", "ibis-1b": "/outside.safetensors"} {
		dir := filepath.Join(root, name)
		writeCheckpointConfig(t, dir, 4096)
		writeFile(t, filepath.Join(dir, "model.safetensors.index.json"), []byte(`{"weight_map":{"w":"`+path+`"}}`))
	}

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Path != heron {
		t.Fatalf("List = %+v, want only %s", got, heron)
	}
	if want := int64(2 * len(shard)); got[0].SizeBytes != want {
		t.Errorf("size = %d, want %d", got[0].SizeBytes, want)
	}
	warns := warnLines(buf)
	for _, name := range []string{"egret-1b", "ibis-1b"} {
		if !anyContains(warns, name) {
			t.Errorf("no WARN line names %s, whose index points outside its folder; log:\n%s", name, buf.String())
		}
	}
}

func TestModelLibraryLeavesOutModelsInsideACheckpoint(t *testing.T) {
	buf := &syncBuffer{}
	root := t.TempDir()
	tern := filepath.Join(root, "tern-1b")
	size := writeCheckpoint(t, tern, 4096)
	writeGGUF(t, filepath.Join(tern, "tern-1b-Q4_K_M.gguf"), ggufModel("Tern 1B", "tern", 4096)...)
	writeCheckpoint(t, filepath.Join(tern, "draft"), 2048)
	writeGGUF(t, filepath.Join(tern, "draft", "draft.gguf"), ggufModel("Draft", "tern", 2048)...)

	got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.Path != tern || got[0].SizeBytes != size {
		t.Fatalf("List = %+v, want only the checkpoint %s of %d bytes", got, tern, size)
	}
	if w := warnLines(buf); len(w) != 0 {
		t.Errorf("WARN lines: %q", w)
	}
}

func TestFolderStampSeesAChangeThatKeepsTheTotalSize(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")
	when := time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC)
	set := func(aText, bText string) stamp {
		t.Helper()
		writeFile(t, a, []byte(aText))
		writeFile(t, b, []byte(bText))
		for _, p := range []string{a, b, dir} {
			if err := os.Chtimes(p, when, when); err != nil {
				t.Fatal(err)
			}
		}
		s, ok := folderStamp(dir)
		if !ok {
			t.Fatal("folderStamp says the folder is no folder")
		}
		return s
	}
	first := set(`{"n":1}`, `{"n":22}`)
	if again := set(`{"n":1}`, `{"n":22}`); !again.same(first) {
		t.Error("the stamp changed while nothing changed")
	}
	if moved := set(`{"n":11}`, `{"n":2}`); moved.same(first) {
		t.Error("the stamp did not change when two files changed their sizes in opposite directions")
	}
}

func TestFolderStampSeesANewShardInASubfolder(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "tensors")
	first := filepath.Join(sub, "model-00001-of-00002.safetensors")
	writeFile(t, first, safetensorsBytes(4))
	when := time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC)
	for _, p := range []string{first, sub, dir} {
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
	}
	before, ok := folderStamp(dir)
	if !ok {
		t.Fatal("folderStamp says the folder is no folder")
	}
	writeFile(t, filepath.Join(sub, "model-00002-of-00002.safetensors"), safetensorsBytes(4))
	later := when.Add(time.Minute)
	if err := os.Chtimes(sub, later, later); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, when, when); err != nil {
		t.Fatal(err)
	}
	after, _ := folderStamp(dir)
	if after.same(before) {
		t.Error("the stamp did not change when a shard was added to a subfolder")
	}
}

func TestCheckpointEntryFitFacts(t *testing.T) {
	cases := []struct {
		name   string
		config string
		want   fit.Geometry
		ctx    int64
	}{
		{
			name:   "top level",
			config: `{"architectures":["TernForCausalLM"],"model_type":"tern","max_position_embeddings":4096,"num_hidden_layers":24,"num_key_value_heads":2,"head_dim":128}`,
			want:   fit.Geometry{Layers: 24, KVLayers: 24, KVHeads: 2, KeyDim: 128, ValueDim: 128},
			ctx:    4096,
		},
		{
			name:   "text_config only",
			config: `{"architectures":["TernForCausalLM"],"model_type":"tern","max_position_embeddings":2048,"text_config":{"num_hidden_layers":30,"num_key_value_heads":3,"head_dim":64}}`,
			want:   fit.Geometry{Layers: 30, KVLayers: 30, KVHeads: 3, KeyDim: 64, ValueDim: 64},
			ctx:    2048,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "gull-1b")
			writeFile(t, filepath.Join(dir, "config.json"), []byte(tc.config))
			weights := safetensorsBytes(4)
			writeFile(t, filepath.Join(dir, "model.safetensors"), weights)

			got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("List gave %d models, want 1", len(got))
			}
			want := fit.Model{
				Format:        string(engine.FormatSafetensors),
				SizeBytes:     int64(len(weights)),
				OnDisk:        true,
				ContextTokens: tc.ctx,
				Geometry:      tc.want,
			}
			if got[0].Fit != want {
				t.Errorf("Fit = %+v, want %+v", got[0].Fit, want)
			}
		})
	}
}

func TestCheckpointContextUnderPositionScaling(t *testing.T) {
	const base = `"architectures":["TernForCausalLM"],"model_type":"tern","max_position_embeddings":32768,"num_hidden_layers":24,"num_key_value_heads":2,"head_dim":128`
	cases := []struct {
		name   string
		config string
		want   int64
	}{
		{"yarn factor 4 at the top level", `{` + base + `,"rope_scaling":{"rope_type":"yarn","factor":4}}`, 0},
		{"yarn factor 4 under text_config", `{` + base + `,"text_config":{"rope_scaling":{"rope_type":"yarn","factor":4}}}`, 0},
		{"factor 1 keeps the context", `{` + base + `,"rope_scaling":{"rope_type":"linear","factor":1}}`, 32768},
		{"no scaling keeps the context", `{` + base + `}`, 32768},
		{"a factor that is a string keeps the context", `{` + base + `,"rope_scaling":{"rope_type":"yarn","factor":"4"}}`, 32768},
		{"a factor below 1 keeps the context", `{` + base + `,"rope_scaling":{"rope_type":"linear","factor":0.5}}`, 32768},
		{"rope_parameters factor 2 at the top level", `{` + base + `,"rope_parameters":{"rope_type":"yarn","factor":2}}`, 0},
		{"rope_parameters factor 2 under text_config", `{` + base + `,"text_config":{"rope_parameters":{"rope_type":"yarn","factor":2}}}`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "gull-1b")
			writeFile(t, filepath.Join(dir, "config.json"), []byte(tc.config))
			writeFile(t, filepath.Join(dir, "model.safetensors"), safetensorsBytes(4))

			got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("List gave %d models, want 1", len(got))
			}
			if got[0].Fit.ContextTokens != tc.want {
				t.Errorf("ContextTokens = %d, want %d", got[0].Fit.ContextTokens, tc.want)
			}
		})
	}
}

// writeCheckpointWithArchitectures writes a whole checkpoint in dir whose
// config.json names the architectures, and returns the size of its weight
// file.
func writeCheckpointWithArchitectures(t *testing.T, dir string, archs []string) int64 {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"architectures":           archs,
		"model_type":              "heron",
		"max_position_embeddings": 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "config.json"), cfg)
	b := safetensorsBytes(4)
	writeFile(t, filepath.Join(dir, "model.safetensors"), b)
	return int64(len(b))
}

func TestModelLibraryKindOfACheckpointFollowsItsArchitectures(t *testing.T) {
	tests := []struct {
		name   string
		folder string
		archs  []string
		want   fleet.ModelKind
	}{
		{"one draft class", "heron-1b", []string{"EagleLlamaForCausalLM"}, fleet.KindDraft},
		{"every name a draft class", "heron-2b", []string{"Eagle3LlamaForCausalLM", "DFlashDraftModel"}, fleet.KindDraft},
		{"a mixed list is a model", "heron-3b", []string{"EagleLlamaForCausalLM", "TernForCausalLM"}, fleet.KindModel},
		{"an ordinary class", "heron-4b", []string{"TernForCausalLM"}, fleet.KindModel},
		{"a draft name in another case", "heron-5b", []string{"eaglellamaforcausallm"}, fleet.KindModel},
		{"a folder named like a draft", "draft-heron-6b", []string{"TernForCausalLM"}, fleet.KindModel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := &syncBuffer{}
			root := t.TempDir()
			dir := filepath.Join(root, tt.folder)
			size := writeCheckpointWithArchitectures(t, dir, tt.archs)

			got, err := newModelLibrary([]string{root}, testLogger(buf)).List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("List gave %d models, want 1: %+v", len(got), got)
			}
			m := got[0]
			if m.Kind != tt.want {
				t.Errorf("kind = %q, want %q", m.Kind, tt.want)
			}
			if m.Ref.Path != dir || m.SizeBytes != size {
				t.Errorf("path, size = %q, %d; want %q, %d", m.Ref.Path, m.SizeBytes, dir, size)
			}
			if w := warnLines(buf); len(w) != 0 {
				t.Errorf("WARN lines: %q", w)
			}
		})
	}
}

func TestModelLibraryDraftCheckpointKeepsItsPlaceInTheList(t *testing.T) {
	root := t.TempDir()
	writeCheckpoint(t, filepath.Join(root, "a-tern-1b"), 4096)
	heron := filepath.Join(root, "b-heron-1b")
	size := writeCheckpointWithArchitectures(t, heron, []string{"EagleLlamaForCausalLM"})
	writeCheckpoint(t, filepath.Join(root, "c-tern-1b"), 4096)

	got, err := newModelLibrary([]string{root}, testLogger(&syncBuffer{})).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("List gave %d models, want 3: %+v", len(got), got)
	}
	if got[1].Ref.Path != heron || got[1].Kind != fleet.KindDraft || got[1].SizeBytes != size {
		t.Errorf("middle entry = path %q, kind %q, size %d; want the draft %q of %d bytes",
			got[1].Ref.Path, got[1].Kind, got[1].SizeBytes, heron, size)
	}
	if got[0].Kind.IsDraft() || got[2].Kind.IsDraft() {
		t.Errorf("an ordinary checkpoint is a draft: kinds %q, %q", got[0].Kind, got[2].Kind)
	}
}
