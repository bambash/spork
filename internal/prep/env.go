package prep

import "github.com/bambash/spork/internal/engine"

// converterEnv returns the environment of a converter run.
//
// It starts from the same allow-list that every engine uses, engine.SystemEnv.
// engine.BuildEnv keeps only those system variables from the base environment and
// drops every other variable: no token, no proxy address, no import path and no
// loader variable comes in. BuildEnv also drops the variables that make a program
// load code (LD_*, PYTHON*, CUDA_INJECTION*), even when they are named in base.
//
// The variables that prep sets come last and win over base. They are set here
// and nowhere else, so the list is short on purpose.
func converterEnv(base []string, tmp string) ([]string, error) {
	return engine.BuildEnv(base, engine.EnvSpec{
		Set: map[string]string{
			"PYTHONUTF8":       "1",
			"PYTHONIOENCODING": "utf-8",
			"PYTHONUNBUFFERED": "1",
			"NO_COLOR":         "1",
			"TMP":              tmp,
			"TEMP":             tmp,
			"TMPDIR":           tmp,
		},
	})
}
