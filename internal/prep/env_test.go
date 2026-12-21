package prep

import (
	"strings"
	"testing"
)

// TestConverterEnvDropsHostileVariables: the converter gets the system variables and
// the variables that prep sets. A credential, a proxy setting, an import path and a
// loader variable from the caller never reach it. The values are invented.
func TestConverterEnvDropsHostileVariables(t *testing.T) {
	env, err := converterEnv(hostileEnv, "/work/tmp")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		names[strings.ToUpper(name)] = value
	}
	for _, bad := range []string{
		"HF_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "SPORK_ADMIN_KEY",
		"LD_PRELOAD", "PYTHONPATH", "PYTHONSTARTUP", "CUDA_INJECTION64_PATH",
	} {
		if _, ok := names[bad]; ok {
			t.Errorf("the converter environment holds %s", bad)
		}
	}
	if names["PATH"] != "/bin" {
		t.Errorf("PATH = %q, want the system value", names["PATH"])
	}
	want := map[string]string{
		"PYTHONUTF8":       "1",
		"PYTHONIOENCODING": "utf-8",
		"PYTHONUNBUFFERED": "1",
		"NO_COLOR":         "1",
		"TMP":              "/work/tmp",
		"TEMP":             "/work/tmp",
		"TMPDIR":           "/work/tmp",
	}
	for name, value := range want {
		if names[name] != value {
			t.Errorf("%s = %q, want %q", name, names[name], value)
		}
	}
}

// TestConverterEnvHoldsOnlyTheAllowList: a name that is not on the system list
// and not set by prep is dropped, even when it is a plain name.
func TestConverterEnvHoldsOnlyTheAllowList(t *testing.T) {
	env, err := converterEnv([]string{"PATH=/bin", "INVENTED_SETTING=1", "OPENAI_API_KEY=invented"}, "/work/tmp")
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "PATH", "PYTHONUTF8", "PYTHONIOENCODING", "PYTHONUNBUFFERED", "NO_COLOR", "TMP", "TEMP", "TMPDIR":
		default:
			t.Errorf("the converter environment holds %s", name)
		}
	}
}
