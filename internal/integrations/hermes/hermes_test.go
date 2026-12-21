package hermes

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestFileFor(t *testing.T) {
	cases := []struct {
		goos string
		want []string
	}{
		{"windows", []string{"AppData", "Local", "hermes", "config.yaml"}},
		{"linux", []string{".hermes", "config.yaml"}},
	}
	for _, tc := range cases {
		if got := FileFor(tc.goos); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("FileFor(%q) = %q, want %q", tc.goos, got, tc.want)
		}
	}
}

func TestManualFor(t *testing.T) {
	const home = "example-home"
	env := func(vars map[string]string) func(string) string {
		return func(name string) string { return vars[name] }
	}
	cases := []struct {
		name string
		goos string
		vars map[string]string
		want bool
	}{
		{"no variables", "windows", nil, false},
		{"HERMES_HOME", "windows", map[string]string{HomeVar: "example-dir"}, true},
		{"HERMES_DATA_DIR_SUFFIX", "linux", map[string]string{SuffixVar: "-example"}, true},
		{"LOCALAPPDATA of the default folder", "windows", map[string]string{"LOCALAPPDATA": filepath.Join(home, "AppData", "Local")}, false},
		{"LOCALAPPDATA of another folder", "windows", map[string]string{"LOCALAPPDATA": filepath.Join("example-other", "Local")}, true},
		{"LOCALAPPDATA on another system", "linux", map[string]string{"LOCALAPPDATA": filepath.Join("example-other", "Local")}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ManualFor(tc.goos, home, env(tc.vars))
			if (got != "") != tc.want {
				t.Errorf("ManualFor = %q, want a reason: %t", got, tc.want)
			}
		})
	}
}
