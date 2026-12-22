package proc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests read invented boot ID files in a temporary folder.
func TestReadBootID(t *testing.T) {
	const valid = "0f7e9c1a-2b3d-4e5f-8a9b-0c1d2e3f4a5b"
	cases := map[string]struct {
		content string
		want    string
		ok      bool
	}{
		"a valid ID with a newline":           {valid + "\n", valid, true},
		"upper case comes back in lower case": {strings.ToUpper(valid), valid, true},
		"an empty file":                       {"", "", false},
		"a short text":                        {valid[:20], "", false},
		"36 characters without dashes":        {strings.Repeat("a", 36), "", false},
		"a non-hex character":                 {"g" + valid[1:], "", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, bootIDFile)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := readBootID(root)
			if tc.ok {
				if err != nil || got != tc.want {
					t.Fatalf("readBootID = %q, %v; want %q", got, err, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("readBootID = %q; want an error", got)
			}
			if c := strings.TrimSpace(tc.content); c != "" && strings.Contains(err.Error(), c) {
				t.Errorf("the error %q holds the content of the file", err)
			}
		})
	}
}

func TestReadBootIDOfAMissingFile(t *testing.T) {
	if _, err := readBootID(t.TempDir()); err == nil {
		t.Fatal("readBootID of a folder without the file succeeded, want an error")
	}
}
