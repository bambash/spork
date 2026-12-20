package vllm

import (
	"os"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func recordedEnvNames(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/envs.txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

// TestEveryRecordedVariableIsSorted fails for a variable of the engine's
// package source that no rule names. The default of classifyEnv refuses it
// anyway, so the failure is a prompt to read the variable and sort it, not a
// hole.
func TestEveryRecordedVariableIsSorted(t *testing.T) {
	var unsorted []string
	counts := map[envClass]int{}
	for _, name := range recordedEnvNames(t) {
		if !sortedEnv(name) {
			unsorted = append(unsorted, name)
		}
		class, _ := classifyEnv(name)
		counts[class]++
	}
	if len(unsorted) > 0 {
		t.Fatalf("%d variables of testdata/envs.txt are named by no rule: %s", len(unsorted), strings.Join(unsorted, " "))
	}
	t.Logf("recorded variables: allowed %d, managed %d, refused %d, unlisted %d",
		counts[envAllowed], counts[envManaged], counts[envRefused], counts[envUnlisted])
}

// TestRecordedVariablesAreRefusedUnlessAllowed: a recipe can set the two
// allowed variables and no other variable of the engine.
func TestRecordedVariablesAreRefusedUnlessAllowed(t *testing.T) {
	allowed := map[string]string{
		"VLLM_DISABLED_KERNELS":         "B12xTensorFP8ScaledMMLinearKernel",
		"VLLM_ALLOW_LONG_MAX_MODEL_LEN": "1",
	}
	for _, name := range recordedEnvNames(t) {
		value, ok := allowed[name]
		if !ok {
			value = "1"
		}
		got, err := recipeEnv(map[string]string{name: value})
		switch {
		case ok && err != nil:
			t.Errorf("%s is allowed and recipeEnv refused it: %v", name, err)
		case ok && got[name] != value:
			t.Errorf("%s did not come through: %v", name, got)
		case !ok && err == nil:
			t.Errorf("%s is not allowed and recipeEnv accepted it", name)
		case !ok && !engine.HasCode(err, engine.CodeEnvRefused):
			t.Errorf("%s: want the code %q, got %v", name, engine.CodeEnvRefused, err)
		}
	}
}

func TestRuleNamesExist(t *testing.T) {
	recorded := map[string]bool{}
	for _, name := range recordedEnvNames(t) {
		recorded[name] = true
	}
	// The variables of the port that no engine file defines.
	outside := map[string]bool{"HF_HUB_OFFLINE": true, "PYTHONIOENCODING": true, "PYTHONUNBUFFERED": true}
	for _, r := range envRules() {
		if r.prefix || outside[r.pattern] {
			continue
		}
		if !recorded[r.pattern] {
			t.Errorf("a rule names %s, which the recorded source does not define", r.pattern)
		}
	}
}

func TestClassifyEnv(t *testing.T) {
	tests := []struct {
		name string
		want envClass
	}{
		{"VLLM_DISABLED_KERNELS", envAllowed},
		{"vllm_disabled_kernels", envAllowed},
		{"VLLM_API_KEY", envManaged},
		{"vllm_api_key", envManaged},
		{"VLLM_ENGINE_READY_TIMEOUT_S", envManaged},
		{"VLLM_NO_USAGE_STATS", envManaged},
		{"HF_HUB_OFFLINE", envManaged},
		{"PYTHONIOENCODING", envManaged},
		{"VLLM_PLUGINS", envRefused},
		{"VLLM_SERVER_DEV_MODE", envRefused},
		{"VLLM_ALLOW_INSECURE_SERIALIZATION", envRefused},
		{"VLLM_CACHE_ROOT", envRefused},
		{"VLLM_MODEL_REDIRECT_PATH", envRefused},
		{"VLLM_BRAND_NEW_THING", envRefused},
		{"PYTHONPATH", envRefused},
		{"PYTHONSTARTUP", envRefused},
		{"PYTHONHOME", envRefused},
		{"LD_PRELOAD", envRefused},
		{"CUDA_INJECTION64_PATH", envRefused},
		{"HF_ENDPOINT", envRefused},
		{"HF_TOKEN", envRefused},
		{"TRANSFORMERS_CACHE", envRefused},
		{"TORCH_HOME", envRefused},
		{"PATH", envRefused},
		{"SystemRoot", envRefused},
		{"HTTPS_PROXY", envRefused},
		{"SSL_CERT_FILE", envRefused},
		{"MY_OWN_SETTING", envUnlisted},
		{"OSENGINETEST", envUnlisted},
	}
	for _, tt := range tests {
		if got, _ := classifyEnv(tt.name); got != tt.want {
			t.Errorf("classifyEnv(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestRecipeEnvValues(t *testing.T) {
	tests := []struct {
		name  string
		env   map[string]string
		want  map[string]string
		code  engine.Code
		fails bool
	}{
		{"kernel list", map[string]string{"VLLM_DISABLED_KERNELS": "A,B_2"}, map[string]string{"VLLM_DISABLED_KERNELS": "A,B_2"}, "", false},
		{"canonical name", map[string]string{"vllm_disabled_kernels": "A"}, map[string]string{"VLLM_DISABLED_KERNELS": "A"}, "", false},
		{"kernel list with a path", map[string]string{"VLLM_DISABLED_KERNELS": `C:\x`}, nil, engine.CodeEnvInvalid, true},
		{"kernel list empty", map[string]string{"VLLM_DISABLED_KERNELS": ""}, nil, engine.CodeEnvInvalid, true},
		{"long context 1", map[string]string{"VLLM_ALLOW_LONG_MAX_MODEL_LEN": "1"}, map[string]string{"VLLM_ALLOW_LONG_MAX_MODEL_LEN": "1"}, "", false},
		{"long context 2", map[string]string{"VLLM_ALLOW_LONG_MAX_MODEL_LEN": "2"}, nil, engine.CodeEnvInvalid, true},
		{"the key", map[string]string{"VLLM_API_KEY": "x"}, nil, engine.CodeEnvRefused, true},
		{"unlisted", map[string]string{"SOMETHING": "x"}, nil, CodeEnvUnlisted, true},
		{"empty", nil, map[string]string{}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := recipeEnv(tt.env)
			if tt.fails {
				if !engine.HasCode(err, tt.code) {
					t.Fatalf("want the code %q, got %v", tt.code, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Fatalf("got %v, want %v", got, tt.want)
				}
			}
		})
	}
}

// TestRefusedEnvIsNoSystemVariable: no entry of the net matches a system
// variable, which every engine needs.
func TestRefusedEnvIsNoSystemVariable(t *testing.T) {
	for _, sys := range engine.SystemEnv() {
		if matchesNet(sys) {
			t.Errorf("the net of refusedEnv covers the system variable %s", sys)
		}
	}
}

func TestBuildEnvOrderAndKey(t *testing.T) {
	const key = "unit-test-not-a-real-key-0001"
	base := []string{"PATH=p", "SystemRoot=r", "TEMP=t", "USERPROFILE=u", "VLLM_API_KEY=base-key-must-not-pass", "HF_TOKEN=leak", "PYTHONPATH=leak", "VLLM_PLUGINS=leak"}
	env, err := buildEnv(base, map[string]string{"VLLM_DISABLED_KERNELS": "K"}, engine.NewSecret(key))
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(env, "\n")
	for _, bad := range []string{"base-key-must-not-pass", "HF_TOKEN", "PYTHONPATH", "VLLM_PLUGINS", "leak"} {
		if strings.Contains(joined, bad) {
			t.Errorf("the environment holds %q", bad)
		}
	}
	for _, want := range []string{
		"PYTHONIOENCODING=utf-8", "PYTHONUNBUFFERED=1", "VLLM_NO_USAGE_STATS=1", "HF_HUB_OFFLINE=1",
		"VLLM_ENGINE_READY_TIMEOUT_S=3600", "VLLM_DISABLED_KERNELS=K", "VLLM_API_KEY=" + key, "PATH=p",
	} {
		found := false
		for _, e := range env {
			found = found || e == want
		}
		if !found {
			t.Errorf("the environment lacks %q", want)
		}
	}
}
