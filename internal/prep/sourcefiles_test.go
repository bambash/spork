package prep

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// folderHarness makes the model of the harness a checkpoint folder. Its config.json
// holds the given text, and each name is an empty file. A name that ends in "/" is a
// directory. It returns the request for the recipe.
func folderHarness(t *testing.T, h *harness, architecture, recipeID, config string, names ...string) apitypes.PrepRequest {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "checkpoint")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.json")
	writeFile(t, cfg, config)
	files := []string{cfg}
	for _, name := range names {
		if strings.HasSuffix(name, "/") {
			if err := os.Mkdir(filepath.Join(dir, strings.TrimSuffix(name, "/")), 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		path := filepath.Join(dir, name)
		writeFile(t, path, "")
		files = append(files, path)
	}
	src := Source{
		ModelID:      "invented-" + architecture,
		Title:        "Invented model",
		Kind:         SourceCheckpoint,
		Path:         dir,
		Files:        files,
		Bytes:        int64(len(config)),
		Architecture: architecture,
	}
	h.src = src
	h.sources.list = []Source{src}
	return apitypes.PrepRequest{ModelID: src.ModelID, RecipeID: recipeID}
}

func TestPlanRefusesOneModelSafetensorsWhereShardsAreNeeded(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed),
		"model.safetensors", "tokenizer.json", "tokenizer_config.json")
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceFileMissing)
	want := map[string]any{"file": apitypes.PrepFileShardPattern, "need": apitypes.PrepNeedNumberedShards}
	if !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

func TestStartRefusesOneModelSafetensorsWithoutAJob(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed),
		"model.safetensors", "tokenizer.json", "tokenizer_config.json")
	_, err := h.svc.Start(context.Background(), req)
	if got := errorCode(err); got != apitypes.CodePrepSourceFileMissing {
		t.Fatalf("Start code = %q, want %s (err %v)", got, apitypes.CodePrepSourceFileMissing, err)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("%d converter processes started, want none", n)
	}
	if h.svc.cur != nil {
		t.Errorf("a job exists after the refusal")
	}
}

func TestPlanNamesTheMissingTokenizerFile(t *testing.T) {
	tests := []struct {
		name  string
		names []string
	}{
		{name: "no tokenizer.json", names: []string{"model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors", "tokenizer_config.json"}},
		{name: "tokenizer.json as a directory", names: []string{"model-00001-of-00001.safetensors", "tokenizer.json/", "tokenizer_config.json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed), tt.names...)
			plan, err := h.svc.Plan(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			detail := onlyBlocker(t, plan, apitypes.CodePrepSourceFileMissing)
			want := map[string]any{"file": "tokenizer.json", "need": apitypes.PrepNeedFile}
			if !reflect.DeepEqual(detail, want) {
				t.Errorf("detail = %v, want %v", detail, want)
			}
		})
	}
}

// TestPlanCountsOnlyNamesOfNumberedShards checks that a name that only looks like a shard
// does not satisfy the shard rule, and that the exact pattern does.
func TestPlanCountsOnlyNamesOfNumberedShards(t *testing.T) {
	tokenizers := []string{"tokenizer.json", "tokenizer_config.json"}
	refused := []string{
		"model-1-of-3.safetensors",
		"model-0001-of-0003.safetensors",
		"model-00001-of-00003.safetensors.tmp",
		"model-00001-of-00003.safetensors/",
		"Model-00001-of-00003.safetensors",
		"xmodel-00001-of-00003.safetensors",
	}
	for _, name := range refused {
		t.Run("refuses "+name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed),
				append([]string{name}, tokenizers...)...)
			plan, err := h.svc.Plan(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			detail := onlyBlocker(t, plan, apitypes.CodePrepSourceFileMissing)
			if detail["need"] != apitypes.PrepNeedNumberedShards {
				t.Errorf("need = %v, want %s", detail["need"], apitypes.PrepNeedNumberedShards)
			}
		})
	}
	t.Run("accepts a numbered shard", func(t *testing.T) {
		h := newHarness(t, nil, nil)
		req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed),
			append([]string{"model-00001-of-00003.safetensors"}, tokenizers...)...)
		plan, err := h.svc.Plan(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Blockers) != 0 {
			t.Errorf("blockers = %+v, want none", plan.Blockers)
		}
	})
}

// TestPlanReadsNoFolderForARecipeWithoutARule checks that a recipe with no file rule gets
// no check of the folder. The folder here holds no shard, so a rule would refuse it.
func TestPlanReadsNoFolderForARecipeWithoutARule(t *testing.T) {
	h := newHarness(t, nil, nil)
	file := filepath.Join(t.TempDir(), "example.gguf")
	writeFile(t, file, "")
	h.src = Source{ModelID: "gguf-invented", Title: "Invented model", Kind: SourceGGUF, Path: t.TempDir(),
		Files: []string{file}, Bytes: 1, Architecture: "deepseek41"}
	h.sources.list = []Source{h.src}
	plan, err := h.svc.Plan(context.Background(), apitypes.PrepRequest{ModelID: h.src.ModelID, RecipeID: "gguf-deepseek41"})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range plan.Blockers {
		if b.Code == apitypes.CodePrepSourceFileMissing {
			t.Errorf("blockers = %+v, want no file check for a GGUF recipe", plan.Blockers)
		}
	}
}

// TestPlanRefusesTheConfigBeforeTheFiles checks that a wrong config is the only blocker
// when the folder also lacks its files.
func TestPlanRefusesTheConfigBeforeTheFiles(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", qwen35Config(48, "qwen3_5_text", "", ""))
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	onlyBlocker(t, plan, apitypes.CodePrepSourceNotNVFP4)
}

func TestPlanChecksTheIndexOfADeepSeekCheckpoint(t *testing.T) {
	t.Run("a missing index file", func(t *testing.T) {
		h := newHarness(t, nil, nil)
		req := folderHarness(t, h, "deepseek_v41", "checkpoint-deepseek41", "{}", "tokenizer.json", "tokenizer_config.json")
		plan, err := h.svc.Plan(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		detail := onlyBlocker(t, plan, apitypes.CodePrepSourceFileMissing)
		want := map[string]any{"file": "model.safetensors.index.json", "need": apitypes.PrepNeedFile}
		if !reflect.DeepEqual(detail, want) {
			t.Errorf("detail = %v, want %v", detail, want)
		}
	})
	t.Run("an index file and both tokenizer files", func(t *testing.T) {
		h := newHarness(t, nil, nil)
		req := folderHarness(t, h, "deepseek_v41", "checkpoint-deepseek41", "{}",
			"model.safetensors.index.json", "tokenizer.json", "tokenizer_config.json")
		plan, err := h.svc.Plan(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range plan.Blockers {
			if b.Code == apitypes.CodePrepSourceFileMissing {
				t.Errorf("blockers = %+v, want no file refusal", plan.Blockers)
			}
		}
	})
}

func TestCheckFilesNamesTheFirstMissingFile(t *testing.T) {
	rule := FileRule{Shards: ShardsNumbered, Required: []string{"tokenizer.json", "tokenizer_config.json"}}
	tests := []struct {
		name   string
		names  folderNames
		code   string
		detail map[string]any
	}{
		{
			name:  "everything present",
			names: folderNames{"model-00001-of-00001.safetensors": true, "tokenizer.json": true, "tokenizer_config.json": true},
		},
		{
			name:   "no shard",
			names:  folderNames{"model.safetensors": true, "tokenizer.json": true, "tokenizer_config.json": true},
			code:   apitypes.CodePrepSourceFileMissing,
			detail: map[string]any{"file": apitypes.PrepFileShardPattern, "need": apitypes.PrepNeedNumberedShards},
		},
		{
			name:   "the shard is checked before the tokenizer",
			names:  folderNames{"model.safetensors": true},
			code:   apitypes.CodePrepSourceFileMissing,
			detail: map[string]any{"file": apitypes.PrepFileShardPattern, "need": apitypes.PrepNeedNumberedShards},
		},
		{
			name:   "the second file missing",
			names:  folderNames{"model-00001-of-00001.safetensors": true, "tokenizer.json": true},
			code:   apitypes.CodePrepSourceFileMissing,
			detail: map[string]any{"file": "tokenizer_config.json", "need": apitypes.PrepNeedFile},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, detail := checkFiles(tt.names, rule)
			if code != tt.code || !reflect.DeepEqual(detail, tt.detail) {
				t.Errorf("checkFiles = (%q, %v), want (%q, %v)", code, detail, tt.code, tt.detail)
			}
		})
	}
}
