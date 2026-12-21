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
// directory, and a name with "/" inside is a file in a folder. It returns the request
// for the recipe.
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
			if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(strings.TrimSuffix(name, "/"))), 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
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

// writeSourceFolder makes a folder with the names: each name is an empty file, and a name
// that ends in "/" is a directory. It returns the folder.
func writeSourceFolder(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(strings.TrimSuffix(name, "/"))), 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, "")
	}
	return dir
}

// ruleOf returns the file rule of a recipe.
func ruleOf(t *testing.T, recipeID string) FileRule {
	t.Helper()
	r, ok := RecipeByID(recipeID)
	if !ok {
		t.Fatalf("no recipe %s", recipeID)
	}
	return r.Files
}

// TestCheckSourceFilesFollowsTheConverter checks each folder layout against the source. A
// folder that the converter takes passes, and a folder that the converter refuses names the
// first file of the rule that it lacks.
func TestCheckSourceFilesFollowsTheConverter(t *testing.T) {
	const (
		shardFile = apitypes.PrepFileShardPattern
		none      = ""
	)
	tokenizers := []string{"tokenizer.json", "tokenizer_config.json"}
	tests := []struct {
		name   string
		recipe string
		names  []string
		file   string // "" passes the check
		need   string
	}{
		{name: "top shard and top tokenizers", recipe: "checkpoint-qwen35", names: append([]string{"model-00001-of-00001.safetensors"}, tokenizers...)},
		{name: "a shard only in tensors", recipe: "checkpoint-qwen35", names: append([]string{"tensors/model-00001-of-00002.safetensors"}, tokenizers...)},
		{name: "a shard with fewer digits", recipe: "checkpoint-qwen35", names: append([]string{"model-1-of-3.safetensors"}, tokenizers...)},
		{name: "a shard with other digits", recipe: "checkpoint-qwen4moe", names: []string{"config.json", "model-٠٠٠١-of-٠٠٠٣.safetensors", "tiktoken.model", "tokenizer_config.json"}, file: none},
		{name: "a .tmp name is no shard", recipe: "checkpoint-qwen35", names: append([]string{"model-00001-of-00003.safetensors.tmp"}, tokenizers...), file: shardFile, need: apitypes.PrepNeedNumberedShards},
		{name: "a directory with a shard name is no shard", recipe: "checkpoint-qwen35", names: append([]string{"model-00001-of-00003.safetensors/"}, tokenizers...), file: shardFile, need: apitypes.PrepNeedNumberedShards},
		{name: "a directory in tensors is no shard", recipe: "checkpoint-qwen35", names: append([]string{"tensors/model-00001-of-00003.safetensors/"}, tokenizers...), file: shardFile, need: apitypes.PrepNeedNumberedShards},
		{name: "a shard name with a letter before it is no shard", recipe: "checkpoint-qwen35", names: append([]string{"xmodel-00001-of-00003.safetensors"}, tokenizers...), file: shardFile, need: apitypes.PrepNeedNumberedShards},
		{name: "a single model.safetensors is no shard", recipe: "checkpoint-qwen35", names: append([]string{"model.safetensors"}, tokenizers...), file: shardFile, need: apitypes.PrepNeedNumberedShards},
		{name: "tensors is a file, and the shard is on top", recipe: "checkpoint-qwen35", names: append([]string{"tensors", "model-00001-of-00001.safetensors"}, tokenizers...)},
		{name: "tensors is a file and holds no shard", recipe: "checkpoint-qwen35", names: append([]string{"tensors"}, tokenizers...), file: shardFile, need: apitypes.PrepNeedNumberedShards},
		{name: "tokenizer-compat holds both files", recipe: "checkpoint-qwen35", names: []string{"model-00001-of-00001.safetensors", "tokenizer-compat/tokenizer.json", "tokenizer-compat/tokenizer_config.json"}},
		{name: "tokenizer-compat holds tokenizer.json and the top config", recipe: "checkpoint-qwen35", names: []string{"model-00001-of-00001.safetensors", "tokenizer-compat/tokenizer.json", "tokenizer_config.json"}},
		{name: "tokenizer-compat holds the config only", recipe: "checkpoint-qwen35", names: []string{"model-00001-of-00001.safetensors", "tokenizer-compat/tokenizer_config.json"}, file: "tokenizer-compat/tokenizer.json", need: apitypes.PrepNeedFile},
		{name: "tokenizer-compat is a file", recipe: "checkpoint-qwen35", names: append([]string{"model-00001-of-00001.safetensors", "tokenizer-compat"}, tokenizers...)},
		{name: "tokenizer-compat is a file and no top tokenizer", recipe: "checkpoint-qwen35", names: []string{"model-00001-of-00001.safetensors", "tokenizer-compat", "tokenizer_config.json"}, file: "tokenizer.json", need: apitypes.PrepNeedFile},
		{name: "tiktoken.model with the top config", recipe: "checkpoint-qwen4moe", names: []string{"config.json", "model-00001-of-00001.safetensors", "tiktoken.model", "tokenizer_config.json"}},
		{name: "tiktoken.model with the config in tokenizer-compat only", recipe: "checkpoint-qwen4moe", names: []string{"config.json", "model-00001-of-00001.safetensors", "tiktoken.model", "tokenizer-compat/tokenizer_config.json"}, file: "tokenizer_config.json", need: apitypes.PrepNeedFile},
		{name: "tiktoken.model without a config names the config", recipe: "checkpoint-qwen4moe", names: []string{"config.json", "model-00001-of-00001.safetensors", "tiktoken.model"}, file: "tokenizer_config.json", need: apitypes.PrepNeedFile},
		{name: "no tokenizer file", recipe: "checkpoint-qwen35", names: []string{"model-00001-of-00001.safetensors"}, file: "tokenizer.json", need: apitypes.PrepNeedFile},
		{name: "tokenizer.json without a config names the config", recipe: "checkpoint-qwen35", names: []string{"model-00001-of-00001.safetensors", "tokenizer.json"}, file: "tokenizer_config.json", need: apitypes.PrepNeedFile},
		{name: "a qwen4 folder with no config", recipe: "checkpoint-qwen4moe", names: []string{"model-00001-of-00001.safetensors", "tiktoken.model", "tokenizer_config.json"}, file: "config.json", need: apitypes.PrepNeedFile},
		{name: "deepseek with the tokenizer in tokenizer-compat", recipe: "checkpoint-deepseek41", names: []string{"config.json", "model.safetensors.index.json", "tokenizer-compat/tokenizer.json", "tokenizer-compat/tokenizer_config.json"}, file: "tokenizer.json", need: apitypes.PrepNeedFile},
		{name: "deepseek with the files on top", recipe: "checkpoint-deepseek41", names: []string{"config.json", "model.safetensors.index.json", "tokenizer.json", "tokenizer_config.json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeSourceFolder(t, tt.names...)
			code, detail, err := checkSourceFiles(dir, ruleOf(t, tt.recipe), false)
			if err != nil {
				t.Fatal(err)
			}
			if tt.file == "" {
				if code != "" {
					t.Errorf("checkSourceFiles = (%q, %v), want a pass", code, detail)
				}
				return
			}
			if code != apitypes.CodePrepSourceFileMissing || detail["file"] != tt.file || detail["need"] != tt.need {
				t.Errorf("checkSourceFiles = (%q, %v), want %s with file %q and need %q", code, detail, apitypes.CodePrepSourceFileMissing, tt.file, tt.need)
			}
		})
	}
}
