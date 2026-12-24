package prep

import (
	"context"
	"errors"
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
		writeFile(t, path, fixtureText(name))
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

// visionMembers is an invented vision_config that the converter takes, as JSON members.
const visionMembers = `"model_type":"qwen3_5_vision","depth":2,"hidden_size":32,"intermediate_size":64,"num_heads":2,"out_hidden_size":64,"patch_size":16,"spatial_merge_size":2,"temporal_patch_size":2,"hidden_act":"gelu_pytorch_tanh"`

// goodPreprocessor is an invented preprocessor_config.json that the converter takes.
const goodPreprocessor = `{"image_mean":[0.5,0.5,0.5],"image_std":[0.5,0.5,0.5]}`

// fixtureText returns the text of an invented file of a checkpoint folder. Each file is
// empty, except the preprocessor file, which the converter takes.
func fixtureText(name string) string {
	if name == "preprocessor_config.json" {
		return goodPreprocessor
	}
	return ""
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
		writeFile(t, path, fixtureText(name))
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

// checkSourceFiles checks the file rule alone against the top folder of the checkpoint at
// dir. The product check is checkSource; this one serves the tests of the file rule.
func checkSourceFiles(dir string, rule FileRule, fold bool) (string, map[string]any, error) {
	f, err := openSourceFolder(dir, fold)
	if err != nil {
		return "", nil, err
	}
	return checkFiles(f, rule)
}

// withVision adds a top-level vision_config object to an invented config. The object holds
// the members that the converter takes.
func withVision(cfg string) string {
	return strings.TrimSuffix(cfg, "}") + `,"vision_config":{` + visionMembers + `}}`
}

// visionCheckpoint returns the config of a Qwen3.5 checkpoint with a vision part that the
// converter takes.
func visionCheckpoint(t *testing.T) checkpointConfig {
	t.Helper()
	cfg, err := parseCheckpointConfig([]byte(withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed))))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// fileBlockerOf returns the detail of the file blocker of the plan, and false when the plan
// has none.
func fileBlockerOf(plan apitypes.PrepPlan) (map[string]any, bool) {
	for _, b := range plan.Blockers {
		if b.Code == apitypes.CodePrepSourceFileMissing {
			return b.Detail, true
		}
	}
	return nil, false
}

// TestPlanRefusesAVisionCheckpointWithoutItsPreprocessor checks that a checkpoint whose
// config has a vision part is refused when its top folder lacks preprocessor_config.json.
func TestPlanRefusesAVisionCheckpointWithoutItsPreprocessor(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)),
		"model-00001-of-00001.safetensors", "tokenizer.json", "tokenizer_config.json")
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceFileMissing)
	want := map[string]any{"file": "preprocessor_config.json", "need": apitypes.PrepNeedFile}
	if !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

// TestStartRefusesAVisionCheckpointWithoutItsPreprocessor checks that the refusal stops the
// start before any converter process runs.
func TestStartRefusesAVisionCheckpointWithoutItsPreprocessor(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)),
		"model-00001-of-00001.safetensors", "tokenizer.json", "tokenizer_config.json")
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

// TestPlanChecksThePreprocessorOnlyWhenTheConfigHasAVisionPart checks that a checkpoint
// without a vision object, or with a null one, is not refused for the file, and that a
// directory with the name is refused, because it is not a file.
func TestPlanChecksThePreprocessorOnlyWhenTheConfigHasAVisionPart(t *testing.T) {
	shards := []string{"model-00001-of-00001.safetensors", "tokenizer.json", "tokenizer_config.json"}
	plain := qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)
	tests := []struct {
		name    string
		config  string
		names   []string
		refuse  bool
		blocker string // the blocker that stops the plan before the file check
	}{
		{name: "a vision part with the file", config: withVision(plain), names: append([]string{"preprocessor_config.json"}, shards...)},
		{name: "no vision part", config: plain, names: shards, blocker: apitypes.CodePrepSourceVisionMissing},
		{name: "a null vision part", config: strings.TrimSuffix(plain, "}") + `,"vision_config":null}`, names: shards, blocker: apitypes.CodePrepSourceVisionMissing},
		{name: "a vision part and a directory with the name", config: withVision(plain), names: append([]string{"preprocessor_config.json/"}, shards...), refuse: true},
		{name: "a vision part and the file in a folder", config: withVision(plain), names: append([]string{"vision/preprocessor_config.json"}, shards...), refuse: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", tt.config, tt.names...)
			plan, err := h.svc.Plan(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if tt.blocker != "" {
				onlyBlocker(t, plan, tt.blocker)
				return
			}
			detail, refused := fileBlockerOf(plan)
			if !tt.refuse {
				if refused {
					t.Errorf("blockers = %+v, want no file refusal (detail %v)", plan.Blockers, detail)
				}
				return
			}
			want := map[string]any{"file": "preprocessor_config.json", "need": apitypes.PrepNeedFile}
			if !refused || !reflect.DeepEqual(detail, want) {
				t.Errorf("blockers = %+v, want a file refusal with %v", plan.Blockers, want)
			}
		})
	}
}

// TestCheckSourceFollowsThePinnedVersion checks that the pinned rule applies to the Basalt
// version whose converter code was read, and to no other. It also checks that a folder that
// cannot be listed is an error, so the caller does not refuse it.
func TestCheckSourceFollowsThePinnedVersion(t *testing.T) {
	r := mustRecipe(t, "checkpoint-qwen35")
	dir := writeSourceFolder(t, "model-00001-of-00001.safetensors", "tokenizer.json", "tokenizer_config.json")
	vision := visionCheckpoint(t)
	want := map[string]any{"file": "preprocessor_config.json", "need": apitypes.PrepNeedFile}

	code, detail, err := checkSource(context.Background(), dir, r, vision, "0.10.0", false)
	if err != nil || code != apitypes.CodePrepSourceFileMissing || !reflect.DeepEqual(detail, want) {
		t.Errorf("0.10.0: checkSource = (%q, %v, %v), want the preprocessor refusal", code, detail, err)
	}
	if code, detail, err := checkSource(context.Background(), dir, r, vision, "0.11.0", false); err != nil || code != apitypes.CodePrepSourceFileMissing || !reflect.DeepEqual(detail, want) {
		t.Errorf("0.11.0: checkSource = (%q, %v, %v), want the preprocessor refusal", code, detail, err)
	}
	if code, detail, err := checkSource(context.Background(), dir, r, vision, "99.0.0", false); code != "" || detail != nil || err != nil {
		t.Errorf("99.0.0: checkSource = (%q, %v, %v), want a pass: its converter code was not read", code, detail, err)
	}
	if code, detail, err := checkSource(context.Background(), dir, r, checkpointConfig{}, "0.10.0", false); code != apitypes.CodePrepSourceVisionMissing || detail != nil || err != nil {
		t.Errorf("no vision part: checkSource = (%q, %v, %v), want the vision refusal", code, detail, err)
	}
	if code, detail, err := checkSource(context.Background(), dir, r, checkpointConfig{}, "0.11.0", false); code != apitypes.CodePrepSourceVisionMissing || detail != nil || err != nil {
		t.Errorf("no vision part at 0.11.0: checkSource = (%q, %v, %v), want the vision refusal", code, detail, err)
	}
	if code, detail, err := checkSource(context.Background(), dir, r, checkpointConfig{}, "99.0.0", false); code != "" || detail != nil || err != nil {
		t.Errorf("no vision part at 99.0.0: checkSource = (%q, %v, %v), want a pass", code, detail, err)
	}
	if code, _, err := checkSource(context.Background(), filepath.Join(dir, "absent"), r, vision, "0.10.0", false); err == nil || code != "" {
		t.Errorf("a missing folder: checkSource = (%q, %v), want an error and no refusal", code, err)
	}
}

// TestPreprocessorLinkCountsOnlyWhenItLeadsToAFile checks the three kinds of link that can
// hold the name of preprocessor_config.json: a link to a regular file counts, and a broken
// link or a link to a folder does not. The test is skipped where the system does not allow a
// symbolic link.
func TestPreprocessorLinkCountsOnlyWhenItLeadsToAFile(t *testing.T) {
	shards := []string{"model-00001-of-00001.safetensors", "tokenizer.json", "tokenizer_config.json"}
	tests := []struct {
		name   string
		target func(t *testing.T) string
		refuse bool
	}{
		{name: "a link to a regular file counts", target: func(t *testing.T) string {
			file := filepath.Join(t.TempDir(), "preprocessor.bin")
			writeFile(t, file, goodPreprocessor)
			return file
		}},
		{name: "a broken link is refused", target: func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "missing.bin")
		}, refuse: true},
		{name: "a link to a folder is refused", target: func(t *testing.T) string {
			return t.TempDir()
		}, refuse: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeSourceFolder(t, shards...)
			link := filepath.Join(dir, "preprocessor_config.json")
			if err := os.Symlink(tt.target(t), link); err != nil {
				t.Skipf("the system does not allow a symbolic link: %v", err)
			}
			code, detail, err := checkSource(context.Background(), dir, mustRecipe(t, "checkpoint-qwen35"), visionCheckpoint(t), "0.10.0", false)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"file": "preprocessor_config.json", "need": apitypes.PrepNeedFile}
			if !tt.refuse {
				if code != "" {
					t.Errorf("checkSource = (%q, %v), want a pass", code, detail)
				}
				return
			}
			if code != apitypes.CodePrepSourceFileMissing || !reflect.DeepEqual(detail, want) {
				t.Errorf("checkSource = (%q, %v), want the preprocessor refusal", code, detail)
			}
		})
	}
}

// draftHeadFolder makes the checkpoint of the harness with the weights files that the header
// texts give, and returns the request for the Qwen3.5 recipe. The shard that every case
// names is the first file of the folder.
func draftHeadFolder(t *testing.T, h *harness, config string, headers map[string]string) apitypes.PrepRequest {
	t.Helper()
	names := []string{"tokenizer.json", "tokenizer_config.json", "preprocessor_config.json"}
	for name := range headers {
		names = append(names, name)
	}
	req := folderHarness(t, h, "qwen3_5", "checkpoint-qwen35", config, names...)
	writeWeights(t, h.src.Path, headers)
	return req
}

// TestPlanRefusesADraftHeadInAnotherFile checks that a draft head held only in a weights file
// that the converter does not read is refused, with the name of that file.
func TestPlanRefusesADraftHeadInAnotherFile(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := draftHeadFolder(t, h, withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)), map[string]string{
		"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
		"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
	})
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceDraftHeadUnused)
	if want := map[string]any{"file": "model-auxiliary.safetensors"}; !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

// TestStartRefusesADraftHeadInAnotherFile checks that the refusal stops the start before any
// converter process runs.
func TestStartRefusesADraftHeadInAnotherFile(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := draftHeadFolder(t, h, withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)), map[string]string{
		"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
		"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
	})
	_, err := h.svc.Start(context.Background(), req)
	if got := errorCode(err); got != apitypes.CodePrepSourceDraftHeadUnused {
		t.Fatalf("Start code = %q, want %s (err %v)", got, apitypes.CodePrepSourceDraftHeadUnused, err)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("%d converter processes started, want none", n)
	}
}

// TestPlanRefusesADraftHeadInTheTensorsFolder checks that a weights file in tensors/ is named
// with its folder.
func TestPlanRefusesADraftHeadInTheTensorsFolder(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := draftHeadFolder(t, h, withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)), map[string]string{
		"model-00001-of-00001.safetensors":    tensorHeader("lm_head.weight"),
		"tensors/model-auxiliary.safetensors": tensorHeader("mtp.norm.weight"),
	})
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceDraftHeadUnused)
	if want := map[string]any{"file": "tensors/model-auxiliary.safetensors"}; !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

// TestDraftHeadPassesWhenNoRefusalIsRight checks the cases where a checkpoint converts, or
// where the check cannot judge it, so no refusal is made.
func TestDraftHeadPassesWhenNoRefusalIsRight(t *testing.T) {
	plain := withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed))
	tests := []struct {
		name    string
		config  string
		headers map[string]string
	}{
		{name: "a shard holds a draft-head tensor too", config: plain, headers: map[string]string{
			"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight", "mtp.norm.weight"),
			"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
		}},
		{name: "the other file holds only the visual part", config: plain, headers: map[string]string{
			"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
			"model-auxiliary.safetensors":      tensorHeader("model.visual.x"),
		}},
		{name: "no other weights file", config: plain, headers: map[string]string{
			"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
		}},
		{name: "a shard with a damaged header and no other file", config: plain, headers: map[string]string{
			"model-00001-of-00001.safetensors": `{"lm_head.weight":`,
		}},
		{name: "a shard with a damaged header and an other file that holds the draft head", config: plain, headers: map[string]string{
			"model-00001-of-00001.safetensors": `{"lm_head.weight":`,
			"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
		}},
		{name: "an other file with a damaged header", config: plain, headers: map[string]string{
			"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
			"model-auxiliary.safetensors":      `{"mtp.norm.weight":`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			req := draftHeadFolder(t, h, tt.config, tt.headers)
			plan, err := h.svc.Plan(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range plan.Blockers {
				if b.Code == apitypes.CodePrepSourceDraftHeadUnused {
					t.Errorf("blockers = %+v, want no draft-head refusal", plan.Blockers)
				}
			}
		})
	}
}

// TestDraftHeadRefusalIgnoresTheMtpLayersOfTheConfig checks that the refusal does not depend on
// the mtp_num_hidden_layers of config.json: the converter needs the tensors in any case.
func TestDraftHeadRefusalIgnoresTheMtpLayersOfTheConfig(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := draftHeadFolder(t, h, withVision(qwen35Config(48, "qwen3_5_text", `,"mtp_num_hidden_layers":0`, quantModelOptMixed)), map[string]string{
		"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
		"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
	})
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	onlyBlocker(t, plan, apitypes.CodePrepSourceDraftHeadUnused)
}

// TestDraftHeadRulePassesAtTheVersionOfItsCode checks that the draft-head part follows the
// Basalt version of the pinned rule, as the vision part does.
func TestDraftHeadRulePassesAtTheVersionOfItsCode(t *testing.T) {
	r := mustRecipe(t, "checkpoint-qwen35")
	dir := writeSourceFolder(t, "model-00001-of-00001.safetensors", "model-auxiliary.safetensors", "tokenizer.json", "tokenizer_config.json", "preprocessor_config.json")
	writeWeights(t, dir, map[string]string{
		"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
		"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
	})
	if code, detail, err := checkSource(context.Background(), dir, r, visionCheckpoint(t), "0.10.0", false); code != apitypes.CodePrepSourceDraftHeadUnused || err != nil {
		t.Errorf("0.10.0: checkSource = (%q, %v, %v), want the draft-head refusal", code, detail, err)
	}
	if code, detail, err := checkSource(context.Background(), dir, r, visionCheckpoint(t), "0.11.0", false); code != apitypes.CodePrepSourceDraftHeadUnused || err != nil {
		t.Errorf("0.11.0: checkSource = (%q, %v, %v), want the draft-head refusal", code, detail, err)
	}
	if code, detail, err := checkSource(context.Background(), dir, r, visionCheckpoint(t), "99.0.0", false); code != "" || detail != nil || err != nil {
		t.Errorf("99.0.0: checkSource = (%q, %v, %v), want a pass: its converter code was not read", code, detail, err)
	}
}

// visionTensorFolder makes the checkpoint of the harness for the Qwen3.5 recipe, with the
// header texts of its weights files. The header of the shard is the vision header that edit
// gives.
func visionTensorFolder(t *testing.T, h *harness, edit func(tensors map[string]map[string]any)) apitypes.PrepRequest {
	t.Helper()
	return draftHeadFolder(t, h, withVision(qwen35Config(48, "qwen3_5_text", "", quantModelOptMixed)), map[string]string{
		"model-00001-of-00001.safetensors": visionHeader(t, edit),
	})
}

// TestPlanAcceptsACheckpointWithItsVisionTensors checks that a checkpoint whose vision tensors
// the converter reads has no source refusal, with each type that it reads.
func TestPlanAcceptsACheckpointWithItsVisionTensors(t *testing.T) {
	tests := []struct {
		name  string
		dtype string
	}{
		{name: "BF16", dtype: "BF16"},
		{name: "F32", dtype: "F32"},
		{name: "I64", dtype: "I64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, nil, nil)
			plan, err := h.svc.Plan(context.Background(), visionTensorFolder(t, h, setDType(tt.dtype)))
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range plan.Blockers {
				if strings.HasPrefix(b.Code, "prep_source_") {
					t.Errorf("blockers = %+v, want no source refusal", plan.Blockers)
				}
			}
		})
	}
}

// TestPlanRefusesAMissingVisionTensor checks that a checkpoint without one vision tensor is
// refused by the plan, with the name of the tensor and no file.
func TestPlanRefusesAMissingVisionTensor(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := visionTensorFolder(t, h, func(tensors map[string]map[string]any) {
		delete(tensors, "model.visual.blocks.1.mlp.linear_fc2.bias")
	})
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceVisionTensor)
	want := map[string]any{"tensor": "model.visual.blocks.1.mlp.linear_fc2.bias", "problem": apitypes.PrepTensorMissing, "file": ""}
	if !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

// TestPlanRefusesAVisionTensorOfAnotherType checks that the plan names the tensor, its type and
// its file, when the converter does not read the type of a vision tensor.
func TestPlanRefusesAVisionTensorOfAnotherType(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := visionTensorFolder(t, h, func(tensors map[string]map[string]any) {
		tensors["model.visual.patch_embed.proj.weight"]["dtype"] = "F16"
	})
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceVisionTensor)
	want := map[string]any{"tensor": "model.visual.patch_embed.proj.weight", "problem": apitypes.PrepTensorType, "file": "model-00001-of-00001.safetensors"}
	if !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

// TestPlanRefusesAPatchTensorOfAnotherShape checks that the plan refuses a patch tensor whose
// shape the converter does not take, and names the tensor and its file.
func TestPlanRefusesAPatchTensorOfAnotherShape(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := visionTensorFolder(t, h, func(tensors map[string]map[string]any) {
		tensors["model.visual.patch_embed.proj.weight"]["shape"] = []int{32, 3, 1, 16, 16}
	})
	plan, err := h.svc.Plan(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	detail := onlyBlocker(t, plan, apitypes.CodePrepSourceVisionTensor)
	want := map[string]any{"tensor": "model.visual.patch_embed.proj.weight", "problem": apitypes.PrepTensorShape, "file": "model-00001-of-00001.safetensors"}
	if !reflect.DeepEqual(detail, want) {
		t.Errorf("detail = %v, want %v", detail, want)
	}
}

// TestStartRefusesAMissingVisionTensor checks that the refusal stops the start before any
// converter process runs.
func TestStartRefusesAMissingVisionTensor(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := visionTensorFolder(t, h, func(tensors map[string]map[string]any) {
		delete(tensors, "model.visual.merger.norm.weight")
	})
	_, err := h.svc.Start(context.Background(), req)
	if got := errorCode(err); got != apitypes.CodePrepSourceVisionTensor {
		t.Fatalf("Start code = %q, want %s (err %v)", got, apitypes.CodePrepSourceVisionTensor, err)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("%d converter processes started, want none", n)
	}
}

// TestPlanAndStartStopWhenTheRequestIsCanceled checks that a canceled request during the source
// check is an error for Plan and for Start, and that Start starts no job. The checkpoint is a
// good one, so only the cancellation can stop the check.
func TestPlanAndStartStopWhenTheRequestIsCanceled(t *testing.T) {
	h := newHarness(t, nil, nil)
	req := visionTensorFolder(t, h, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := h.svc.Plan(ctx, req); !errors.Is(err, context.Canceled) {
		t.Errorf("Plan err = %v, want context.Canceled", err)
	}
	if _, err := h.svc.Start(ctx, req); !errors.Is(err, context.Canceled) {
		t.Errorf("Start err = %v, want context.Canceled", err)
	}
	if n := len(h.procs.startedSpecs()); n != 0 {
		t.Errorf("%d converter processes started, want none", n)
	}
	if h.svc.cur != nil {
		t.Errorf("a job exists after the canceled start")
	}
}
