package prep

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestCheckSourceFilesComparesNamesAsTheFileSystemDoes runs with the fold rule passed as a
// value, so each case holds on every system. With the fold, the named files count in any
// case. Without it, they do not. A shard never counts in any case, because the converter
// matches the shard pattern on the name as it is.
func TestCheckSourceFilesComparesNamesAsTheFileSystemDoes(t *testing.T) {
	const shardFile = apitypes.PrepFileShardPattern
	tests := []struct {
		name   string
		recipe string
		names  []string
		fold   bool
		file   string // "" passes the check
		need   string
	}{
		{
			name:   "folded: Tokenizer.json and TOKENIZER_CONFIG.JSON count",
			recipe: "checkpoint-qwen35",
			names:  []string{"model-00001-of-00001.safetensors", "Tokenizer.json", "TOKENIZER_CONFIG.JSON"},
			fold:   true,
		},
		{
			name:   "not folded: Tokenizer.json does not count",
			recipe: "checkpoint-qwen35",
			names:  []string{"model-00001-of-00001.safetensors", "Tokenizer.json", "TOKENIZER_CONFIG.JSON"},
			fold:   false,
			file:   "tokenizer.json",
			need:   apitypes.PrepNeedFile,
		},
		{
			name:   "folded: Config.json counts for DeepSeek",
			recipe: "checkpoint-deepseek41",
			names:  []string{"Config.json", "model.safetensors.index.json", "tokenizer.json", "tokenizer_config.json"},
			fold:   true,
		},
		{
			name:   "not folded: Config.json does not count",
			recipe: "checkpoint-deepseek41",
			names:  []string{"Config.json", "model.safetensors.index.json", "tokenizer.json", "tokenizer_config.json"},
			fold:   false,
			file:   "config.json",
			need:   apitypes.PrepNeedFile,
		},
		{
			name:   "folded: Tiktoken.Model counts as tiktoken.model",
			recipe: "checkpoint-qwen4moe",
			names:  []string{"config.json", "model-00001-of-00001.safetensors", "Tiktoken.Model", "tokenizer_config.json"},
			fold:   true,
		},
		{
			name:   "not folded: Tiktoken.Model does not count",
			recipe: "checkpoint-qwen4moe",
			names:  []string{"config.json", "model-00001-of-00001.safetensors", "Tiktoken.Model", "tokenizer_config.json"},
			fold:   false,
			file:   "tokenizer.json",
			need:   apitypes.PrepNeedFile,
		},
		{
			name:   "folded: a shard in capitals never counts",
			recipe: "checkpoint-qwen35",
			names:  []string{"Model-00001-of-00002.safetensors", "tokenizer.json", "tokenizer_config.json"},
			fold:   true,
			file:   shardFile,
			need:   apitypes.PrepNeedNumberedShards,
		},
		{
			name:   "not folded: a shard in capitals never counts",
			recipe: "checkpoint-qwen35",
			names:  []string{"Model-00001-of-00002.safetensors", "tokenizer.json", "tokenizer_config.json"},
			fold:   false,
			file:   shardFile,
			need:   apitypes.PrepNeedNumberedShards,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeSourceFolder(t, tt.names...)
			code, detail, err := checkSourceFiles(dir, ruleOf(t, tt.recipe), tt.fold)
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
				t.Errorf("checkSourceFiles = (%q, %v), want file %q and need %q", code, detail, tt.file, tt.need)
			}
		})
	}
}

// TestCheckSourceFilesCountsSymbolicLinks checks that a link to a shard and a link to
// tokenizer.json count as files. The test is skipped where the system does not allow a
// symbolic link.
func TestCheckSourceFilesCountsSymbolicLinks(t *testing.T) {
	target := t.TempDir()
	shard := filepath.Join(target, "weights.bin")
	tokenizer := filepath.Join(target, "tokenizer.bin")
	writeFile(t, shard, "")
	writeFile(t, tokenizer, "")

	dir := t.TempDir()
	if err := os.Symlink(shard, filepath.Join(dir, "model-00001-of-00001.safetensors")); err != nil {
		t.Skipf("the system does not allow a symbolic link: %v", err)
	}
	if err := os.Symlink(tokenizer, filepath.Join(dir, "tokenizer.json")); err != nil {
		t.Skipf("the system does not allow a symbolic link: %v", err)
	}
	writeFile(t, filepath.Join(dir, "tokenizer_config.json"), "")

	code, detail, err := checkSourceFiles(dir, ruleOf(t, "checkpoint-qwen35"), false)
	if err != nil {
		t.Fatal(err)
	}
	if code != "" {
		t.Errorf("checkSourceFiles = (%q, %v), want a pass with the linked files", code, detail)
	}
}
