package llamacpp

import (
	"path/filepath"
	"strings"
)

// Candidates returns the folders that Spork may offer to adopt: the folders of
// PATH that hold llama-server.exe, as absolute paths in the order of PATH and
// without repeats. env returns the value of an environment variable.
//
// It looks at no fixed folder. A relative entry of PATH is left out, because
// it names another folder after a change of the working directory. The
// folders are not probed: Probe says whether a copy is healthy.
func (a *Adapter) Candidates(env func(string) string) []string {
	var out []string
	for _, dir := range filepath.SplitList(pathValue(env)) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		if info, err := a.files.Stat(filepath.Join(dir, ExecutableName)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		seen := false
		for _, have := range out {
			// Windows keeps the case of a name and compares without it.
			if strings.EqualFold(have, dir) {
				seen = true
				break
			}
		}
		if !seen {
			out = append(out, dir)
		}
	}
	return out
}

// pathValue returns PATH. Windows spells the name "Path", and a caller's env
// may compare the name with case.
func pathValue(env func(string) string) string {
	for _, name := range []string{"PATH", "Path", "path"} {
		if v := env(name); v != "" {
			return v
		}
	}
	return ""
}
