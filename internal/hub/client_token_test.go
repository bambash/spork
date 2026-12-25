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

// longToken returns an invented token of n bytes that starts with "hf_".
func longToken(n int) string {
	return "hf_" + strings.Repeat("a", n-3)
}

func TestReadTokenAcceptsTheLengthsUpToTheLimit(t *testing.T) {
	home := t.TempDir()
	homeToken := filepath.Join(home, ".cache", "huggingface", "token")
	for _, n := range []int{512, 513, 870, 4096} {
		token := longToken(n)
		if got := ReadToken(fakePlaces(map[string]string{"HF_TOKEN": token}, home, nil)); got != token {
			t.Errorf("HF_TOKEN of %d bytes: ReadToken returned %d bytes, want the token", n, len(got))
		}
		if got := ReadToken(fakePlaces(nil, home, map[string]string{homeToken: token})); got != token {
			t.Errorf("token file of %d bytes: ReadToken returned %d bytes, want the token", n, len(got))
		}
	}
}

func TestReadTokenRefusesATokenOverTheLimit(t *testing.T) {
	home := t.TempDir()
	homeToken := filepath.Join(home, ".cache", "huggingface", "token")
	token := longToken(4097)
	if got := ReadToken(fakePlaces(map[string]string{"HF_TOKEN": token}, home, nil)); got != "" {
		t.Errorf("HF_TOKEN of 4097 bytes: ReadToken = %d bytes, want none", len(got))
	}
	if got := ReadToken(fakePlaces(nil, home, map[string]string{homeToken: token})); got != "" {
		t.Errorf("token file of 4097 bytes: ReadToken = %d bytes, want none", len(got))
	}
}

func TestReadTokenRefusesAnInvalidLongToken(t *testing.T) {
	home := t.TempDir()
	body := strings.Repeat("a", 850)
	tests := []struct {
		name  string
		token string
	}{
		{"a space in the middle", "hf_" + body + " " + body},
		{"a byte 0x7f", "hf_" + body + "\x7f" + body},
		{"a character outside ASCII", "hf_" + body + "é" + body},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ReadToken(fakePlaces(map[string]string{"HF_TOKEN": tt.token}, home, nil)); got != "" {
				t.Errorf("ReadToken = %d bytes, want none", len(got))
			}
		})
	}
}

func TestReadTokenFileOfTheLimitWithANewline(t *testing.T) {
	// readSmallFile refuses a file over maxTokenFileBytes, so a token of
	// 4,096 characters followed by a newline is not read from a file.
	// The newline is part of the file, not of the token.
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	places := func(file string) TokenPlaces {
		return TokenPlaces{
			Getenv: func(name string) string {
				if name == tokenPathEnv {
					return file
				}
				return ""
			},
			UserHomeDir: func() (string, error) { return dir, nil },
			ReadFile:    readSmallFile,
		}
	}
	if err := os.WriteFile(path, []byte(longToken(4096)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadToken(places(path)); got != "" {
		t.Errorf("file of 4096 characters and a newline: ReadToken = %d bytes, want none", len(got))
	}
	if err := os.WriteFile(path, []byte(longToken(4096)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadToken(places(path)); got != longToken(4096) {
		t.Errorf("file of 4096 characters: ReadToken = %d bytes, want the token", len(got))
	}
}

func TestValidTokenLimit(t *testing.T) {
	tests := []struct {
		name  string
		token string
		want  bool
	}{
		{"4096 characters", longToken(4096), true},
		{"4097 characters", longToken(4097), false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validToken(tt.token); got != tt.want {
				t.Errorf("validToken = %v, want %v", got, tt.want)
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
