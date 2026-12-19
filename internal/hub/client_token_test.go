package hub

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakePlaces returns TokenPlaces that read the environment env, the home
// folder home and the files in files, keyed by path. No real place is read.
func fakePlaces(env map[string]string, home string, files map[string]string) TokenPlaces {
	return TokenPlaces{
		Getenv:      func(name string) string { return env[name] },
		UserHomeDir: func() (string, error) { return home, nil },
		ReadFile: func(path string, limit int64) ([]byte, error) {
			content, ok := files[path]
			if !ok {
				return nil, os.ErrNotExist
			}
			if int64(len(content)) > limit {
				return nil, errors.New("too large")
			}
			return []byte(content), nil
		},
	}
}

func TestReadToken(t *testing.T) {
	home := t.TempDir()
	homeToken := filepath.Join(home, ".cache", "huggingface", "token")
	tests := []struct {
		name  string
		env   map[string]string
		files map[string]string
		want  string
	}{
		{"HF_TOKEN wins over the file", map[string]string{"HF_TOKEN": "hf_env0001"},
			map[string]string{homeToken: "hf_file0001"}, "hf_env0001"},
		{"the legacy variable when HF_TOKEN is unset", map[string]string{"HUGGING_FACE_HUB_TOKEN": "hf_legacy01"},
			map[string]string{homeToken: "hf_file0001"}, "hf_legacy01"},
		{"HF_TOKEN_PATH is read first", map[string]string{"HF_TOKEN_PATH": "/invented/path/token", "HF_HOME": "/invented/home", "XDG_CACHE_HOME": "/invented/cache"},
			map[string]string{"/invented/path/token": "hf_path0001", filepath.Join("/invented/home", "token"): "hf_home0001"}, "hf_path0001"},
		{"HF_HOME/token", map[string]string{"HF_HOME": "/invented/home", "XDG_CACHE_HOME": "/invented/cache"},
			map[string]string{filepath.Join("/invented/home", "token"): "hf_home0001", filepath.Join("/invented/cache", "huggingface", "token"): "hf_cache001"}, "hf_home0001"},
		{"XDG_CACHE_HOME/huggingface/token", map[string]string{"XDG_CACHE_HOME": "/invented/cache"},
			map[string]string{filepath.Join("/invented/cache", "huggingface", "token"): "hf_cache001", homeToken: "hf_home001"}, "hf_cache001"},
		{"home/.cache/huggingface/token", nil, map[string]string{homeToken: "hf_home001"}, "hf_home001"},
		{"a file with a trailing newline is trimmed", nil, map[string]string{homeToken: "hf_trail001\n"}, "hf_trail001"},
		{"an invalid env value falls through to the file", map[string]string{"HF_TOKEN": "a b"},
			map[string]string{homeToken: "hf_file0001"}, "hf_file0001"},
		{"a file of 5 KiB gives none", nil, map[string]string{homeToken: strings.Repeat("a", 5<<10)}, ""},
		{"no place holds a token", nil, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ReadToken(fakePlaces(tt.env, home, tt.files)); got != tt.want {
				t.Errorf("ReadToken = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReadSmallFileRefusesAFolder(t *testing.T) {
	if _, err := readSmallFile(t.TempDir(), maxTokenFileBytes); err == nil {
		t.Error("readSmallFile of a folder succeeded, want an error")
	}
}

func TestReadSmallFileReadsARegularFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("hf_small001\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readSmallFile(path, maxTokenFileBytes)
	if err != nil || string(got) != "hf_small001\n" {
		t.Errorf("readSmallFile = %q, %v; want the content", got, err)
	}
}
