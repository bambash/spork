package catalog

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/hub"
	"github.com/bambash/spork/internal/models/basaltpack"
)

// The package is internal so that the test can reach packFactsDiffer, which
// compares the facts of the catalog with a pack.

// Limits of the walk over the model folders. They match the walk of the reader's
// own test.
const (
	packsMaxDepth   = 8
	packsMaxEntries = 100000
)

// packFactsDiffer returns the names of the memory facts of the catalog that differ
// from the pack. The names are field names only. A pack with no meta section
// differs in meta_section, because the facts of the cache come from the meta
// section.
func packFactsDiffer(m apitypes.CatalogMemory, info *basaltpack.Info) []string {
	if info == nil || info.Meta == nil {
		return []string{"meta_section"}
	}
	var out []string
	if info.Meta.ContextLength != m.ContextTokens {
		out = append(out, "context_tokens")
	}
	g := fit.GeometryFromGGUF(info.Meta.Architecture, info.Meta.KV)
	for _, f := range []struct {
		name      string
		got, want int64
	}{
		{"layers", g.Layers, m.Layers},
		{"kv_layers", g.KVLayers, m.KVLayers},
		{"kv_heads", g.KVHeads, m.KVHeads},
		{"key_dim", g.KeyDim, m.KeyDim},
		{"value_dim", g.ValueDim, m.ValueDim},
		{"latent_dim", g.LatentDim, m.LatentDim},
	} {
		if f.got != f.want {
			out = append(out, f.name)
		}
	}
	return out
}

// findPackFiles returns the path of the first file of each name under the roots.
// It keeps to the depth and the entry limits, and it never reports a path.
func findPackFiles(roots []string, names map[string]bool) map[string]string {
	found := make(map[string]string)
	entries := 0
	for _, root := range roots {
		// An unreadable folder has no files to find. It is skipped, and the walk
		// goes on past it.
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return fs.SkipDir
			}
			if entries++; entries > packsMaxEntries {
				return fs.SkipAll
			}
			if d.IsDir() {
				rel, _ := filepath.Rel(root, path)
				if rel != "." && strings.Count(rel, string(filepath.Separator)) >= packsMaxDepth {
					return fs.SkipDir
				}
				return nil
			}
			if _, ok := found[d.Name()]; !ok && names[d.Name()] {
				found[d.Name()] = path
			}
			return nil
		})
	}
	return found
}

// packVariant is a catalog variant of a Basalt pack that names its file.
type packVariant struct {
	id     string
	base   string
	size   int64
	memory apitypes.CatalogMemory
}

// TestPackFactsDiffer checks the comparison of the catalog facts with a pack. The
// pack is invented, so the test runs everywhere.
func TestPackFactsDiffer(t *testing.T) {
	memory := apitypes.CatalogMemory{
		ContextTokens: 1048576, Layers: 40, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256,
	}
	info := func(ctx int64, kvHeads int64) *basaltpack.Info {
		return &basaltpack.Info{Meta: &basaltpack.Meta{
			ContextLength: ctx,
			Architecture:  "demo",
			KV: basaltpack.Values{
				"demo.block_count":             int64(40),
				"demo.full_attention_interval": int64(4),
				"demo.attention.head_count_kv": kvHeads,
				"demo.attention.key_length":    int64(256),
				"demo.attention.value_length":  int64(256),
			},
		}}
	}
	tests := []struct {
		name string
		info *basaltpack.Info
		want []string
	}{
		{"equal", info(1048576, 2), nil},
		{"another head count", info(1048576, 4), []string{"kv_heads"}},
		{"another context", info(262144, 2), []string{"context_tokens"}},
		{"no meta section", nil, []string{"meta_section"}},
		{"meta section with no facts", &basaltpack.Info{Meta: &basaltpack.Meta{}}, []string{"context_tokens", "layers", "kv_layers", "kv_heads", "key_dim", "value_dim"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := packFactsDiffer(memory, tt.info)
			if !slices.Equal(got, tt.want) {
				t.Errorf("differ = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCatalogFactsMatchThePacksOnDisk checks the memory facts of the catalog
// against the packs in the model folders of the real machine. It reads headers
// only, and it prints the variant IDs and the field names, never a path. It runs
// when SPORK_TEST_HARDWARE is 1 and SPORK_TEST_MODEL_DIRS names the folders, which
// tools/preflight.ps1 does not set.
func TestCatalogFactsMatchThePacksOnDisk(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the packs of the real machine: set SPORK_TEST_HARDWARE=1 and SPORK_TEST_MODEL_DIRS")
	}
	roots := filepath.SplitList(os.Getenv("SPORK_TEST_MODEL_DIRS"))
	if len(roots) == 0 {
		t.Skip("SPORK_TEST_MODEL_DIRS is not set")
	}
	cat, err := Embedded(Names{RepoID: hub.ValidRepoID, FilePath: hub.ValidFilePath})
	if err != nil {
		t.Fatalf("the embedded catalog: %v", err)
	}
	var packs []packVariant
	names := make(map[string]bool)
	for _, family := range cat.Read(t.Context()).Families {
		for _, v := range family.Variants {
			if v.Format != "basalt_pack" || v.Download == nil || v.Memory == nil || !strings.HasPrefix(v.Download.Choice, "pack:") {
				continue
			}
			base := strings.TrimPrefix(v.Download.Choice, "pack:")
			packs = append(packs, packVariant{id: v.ID, base: base, size: v.Download.SizeBytes, memory: *v.Memory})
			names[base] = true
		}
	}
	files := findPackFiles(roots, names)
	compared := 0
	for _, p := range packs {
		path, ok := files[p.base]
		if !ok {
			t.Logf("%s: no file of the pack in the model folders", p.id)
			continue
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Errorf("%s: stat the pack file", p.id)
			continue
		}
		if st.Size() != p.size {
			t.Logf("%s: the file has another size, so it is another revision: nothing compared", p.id)
			continue
		}
		info, err := basaltpack.Read(t.Context(), path)
		if err != nil {
			// The error can hold the path, so only the variant is named.
			t.Errorf("%s: read the pack header", p.id)
			continue
		}
		compared++
		if diff := packFactsDiffer(p.memory, info); len(diff) > 0 {
			t.Errorf("%s: the catalog differs from the pack in %s", p.id, strings.Join(diff, ", "))
		}
	}
	if compared == 0 {
		t.Skip("no pack of the catalog is on disk in the model folders, or none has the size of the catalog")
	}
}
