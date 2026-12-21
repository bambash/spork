package prep

import (
	"os"
	"strings"
	"testing"
)

// hostileNames are the names that must never reach a converter, whatever the source
// of the environment.
var hostileNames = []string{
	"HF_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "SPORK_ADMIN_KEY",
	"LD_PRELOAD", "PYTHONPATH", "PYTHONSTARTUP", "CUDA_INJECTION64_PATH",
}

// envNames returns the names of an environment list, in upper case, with their values.
func envNames(env []string) map[string]string {
	out := map[string]string{}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		out[strings.ToUpper(name)] = value
	}
	return out
}

// TestConverterEnvDropsHostileVariables: the converter gets the system variables and
// the variables that prep sets. A credential, a proxy setting, an import path and a
// loader variable from the caller never reach it. No PYTHON* name reaches it either.
// The values are invented.
func TestConverterEnvDropsHostileVariables(t *testing.T) {
	env, err := converterEnv(hostileEnv, "/work/tmp")
	if err != nil {
		t.Fatal(err)
	}
	names := envNames(env)
	for _, bad := range hostileNames {
		if _, ok := names[bad]; ok {
			t.Errorf("the converter environment holds %s", bad)
		}
	}
	for name := range names {
		if strings.HasPrefix(name, "PYTHON") {
			t.Errorf("the converter environment holds %s; -E makes Python ignore it", name)
		}
	}
	if names["PATH"] != "/bin" {
		t.Errorf("PATH = %q, want the system value", names["PATH"])
	}
	want := map[string]string{
		"NO_COLOR": "1",
		"TMP":      "/work/tmp",
		"TEMP":     "/work/tmp",
		"TMPDIR":   "/work/tmp",
	}
	for name, value := range want {
		if names[name] != value {
			t.Errorf("%s = %q, want %q", name, names[name], value)
		}
	}
}

// TestConverterEnvIgnoresTheProcessEnvironment sets hostile variables in the real
// process environment, with invented values. A converter environment built from
// os.Environ would hold them, so the test fails if one comes back.
func TestConverterEnvIgnoresTheProcessEnvironment(t *testing.T) {
	t.Setenv("HF_TOKEN", "invented-hf-value")
	t.Setenv("hf_token", "invented-hf-value")
	t.Setenv("Pythonpath", "/invented/path")
	t.Setenv("LD_PRELOAD", "/invented/preload.so")
	t.Setenv("PYTHONSTARTUP", "/invented/startup.py")
	env, err := converterEnv(os.Environ(), "/work/tmp")
	if err != nil {
		t.Fatal(err)
	}
	names := envNames(env)
	for _, bad := range append(hostileNames, "HF_TOKEN", "PYTHONPATH") {
		if _, ok := names[bad]; ok {
			t.Errorf("the converter environment holds %s from the process environment", bad)
		}
	}
	for name := range names {
		if strings.HasPrefix(name, "PYTHON") {
			t.Errorf("the converter environment holds %s from the process environment", name)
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
		case "PATH", "NO_COLOR", "TMP", "TEMP", "TMPDIR":
		default:
			t.Errorf("the converter environment holds %s", name)
		}
	}
}
