package prep

import "strings"

// dropEnv lists the variables that a converter must not inherit. They make the
// converter import modules from outside its own environment.
var dropEnv = []string{"PYTHONPATH", "PYTHONHOME", "PYTHONSTARTUP", "PYTHONUSERBASE", "VIRTUAL_ENV"}

// setEnv lists the variables that prep sets itself, whatever the caller had.
var setEnv = []string{"PYTHONUTF8", "PYTHONIOENCODING", "PYTHONUNBUFFERED", "NO_COLOR", "TMP", "TEMP", "TMPDIR"}

// converterEnv returns the environment of a converter. It is base without the
// variables that change the import path, plus the variables that prep sets. The
// temporary folders are tmp. Names compare without case, as Windows does.
func converterEnv(base []string, tmp string) []string {
	skip := map[string]bool{}
	for _, k := range dropEnv {
		skip[k] = true
	}
	for _, k := range setEnv {
		skip[k] = true
	}
	out := make([]string, 0, len(base)+len(setEnv))
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if skip[strings.ToUpper(name)] {
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"PYTHONUTF8=1",
		"PYTHONIOENCODING=utf-8",
		"PYTHONUNBUFFERED=1",
		"NO_COLOR=1",
		"TMP="+tmp,
		"TEMP="+tmp,
		"TMPDIR="+tmp,
	)
}
