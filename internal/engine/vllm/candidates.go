package vllm

import (
	"path/filepath"
	"strings"
)

// Candidates returns the roots of copies of the port that Spork may offer to
// adopt. It looks at the folders of PATH that hold vllm.exe inside a Python
// environment: a "Scripts" folder of a ".venv" folder that holds pyvenv.cfg.
// It starts no program, and it names no fixed folder.
//
// env returns a variable of the environment, as os.Getenv does. The roots come
// in the order of PATH, each one once.
func (a *Adapter) Candidates(env func(string) string) []string {
	if env == nil {
		return nil
	}
	list := env("PATH")
	if list == "" {
		list = env("Path")
	}
	var out []string
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(list) {
		dir = strings.Trim(dir, `"`)
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		venv := filepath.Dir(dir)
		if !strings.EqualFold(filepath.Base(dir), scriptsDir) || !strings.EqualFold(filepath.Base(venv), venvDir) {
			continue
		}
		if info, err := a.files.Stat(filepath.Join(dir, executable)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info, err := a.files.Stat(filepath.Join(venv, venvConfig)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		root := filepath.Dir(venv)
		key := strings.ToLower(root)
		if !seen[key] {
			seen[key] = true
			out = append(out, root)
		}
	}
	return out
}
