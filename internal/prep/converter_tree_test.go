package prep

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// writeTreeFile writes a file and its folders for a test.
func writeTreeFile(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestAFolderThatDiffersFromThePinIsReplaced changes a ready version folder in one
// way. The folder is then not ready: State says download, and Ensure downloads the
// pinned files again and replaces the folder.
func TestAFolderThatDiffersFromThePinIsReplaced(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, root string)
	}{
		{"nested folder with a bytecode file", func(t *testing.T, root string) {
			writeTreeFile(t, filepath.Join(root, "tools", "convert", "__pycache__", "convert.cpython-313.pyc"), "x")
		}},
		{"extra folder with an init file", func(t *testing.T, root string) {
			writeTreeFile(t, filepath.Join(root, "tools", "convert", "json", "__init__.py"), "raise SystemExit(1)\n")
		}},
		{"extra path file", func(t *testing.T, root string) {
			writeTreeFile(t, filepath.Join(root, "tools", "convert", "example.pth"), "import os\n")
		}},
		{"sitecustomize file", func(t *testing.T, root string) {
			writeTreeFile(t, filepath.Join(root, "tools", "convert", "sitecustomize.py"), "import os\n")
		}},
		{"pinned file deleted", func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, "tools", "model_file.py")); err != nil {
				t.Fatal(err)
			}
		}},
		{"name differs by case", func(t *testing.T, root string) {
			from := filepath.Join(root, "tools", "convert", "convert.py")
			to := filepath.Join(root, "tools", "convert", "Convert.py")
			if err := os.Rename(from, to); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(filepath.Dir(to))
			if err != nil {
				t.Fatal(err)
			}
			for _, en := range entries {
				if en.Name() == "Convert.py" {
					return
				}
			}
			t.Skip("the file system does not keep the case of a name")
		}},
		{"pinned file replaced by a link", func(t *testing.T, root string) {
			model := filepath.Join(root, "tools", "model_file.py")
			copied := filepath.Join(root, "tools", "model_copy.txt")
			writeTreeFile(t, copied, testFiles["tools/model_file.py"])
			if err := os.Remove(model); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(copied, model); err != nil {
				t.Skipf("the system does not make links here: %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			repo := newFakeRepo(t)
			pc := repo.convertersWith(t, PinnedOptions{Dir: dir})
			if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
				t.Fatalf("first Ensure: %v", err)
			}
			tc.mutate(t, filepath.Join(dir, "0.10.0"))
			if state := pc.State("0.10.0", defaultEngine); state != apitypes.PrepConverterDownload {
				t.Fatalf("State = %s, want download", state)
			}
			before := repo.requests.Load()
			if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
				t.Fatalf("Ensure: %v", err)
			}
			if got := repo.requests.Load() - before; got != 2 {
				t.Errorf("requests = %d, want 2", got)
			}
			if state := pc.State("0.10.0", defaultEngine); state != apitypes.PrepConverterReady {
				t.Errorf("State after Ensure = %s, want ready", state)
			}
			noStaging(t, dir)
		})
	}
}

// TestEnsureRefusesADownloadOfAWrongSize: a file that the server sends with another
// size than the pin fails with converter_verify_failed, and nothing is kept.
func TestEnsureRefusesADownloadOfAWrongSize(t *testing.T) {
	body := testFiles["tools/model_file.py"]
	cases := map[string]string{
		"longer":  body + "x",
		"shorter": body[:len(body)-1],
	}
	for name, served := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			repo := newFakeRepo(t)
			repo.files["tools/model_file.py"] = served
			pc := repo.convertersWith(t, PinnedOptions{Dir: dir})
			_, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil)
			wantCode(t, err, apitypes.PrepFailureConverterVerify)
			noStaging(t, dir)
			if strings.TrimSpace(err.Error()) == "" {
				t.Error("the error has no message")
			}
		})
	}
}
