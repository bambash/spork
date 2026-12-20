package llamacpp

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

const testKey = "plan-test-not-a-real-key-0123456789"

// capsFor reads the capabilities of a recorded build through the adapter.
func capsFor(t *testing.T, dir string) engine.Capabilities {
	t.Helper()
	return capsOf(t, New(Deps{Runner: serving(t, dir)}), dir).Capabilities
}

// request returns a plain launch request on a recorded build.
func request(t *testing.T, dir string) engine.LaunchRequest {
	t.Helper()
	base := root(t)
	return engine.LaunchRequest{
		Installation: testInstallation(filepath.Join(base, "engine", ExecutableName)),
		Capabilities: capsFor(t, dir),
		Model: engine.ModelRef{
			ID: "fixture-model", Name: "Fixture-Model", Format: engine.FormatGGUF,
			Path: filepath.Join(base, "models", "Fixture-Model-Q4.gguf"),
		},
		Options:     engine.Options{},
		BaseEnv:     []string{"PATH=" + base, "SystemRoot=" + base, "TEMP=" + base, "USERPROFILE=" + base},
		Host:        "127.0.0.1",
		Port:        49200,
		Key:         engine.NewSecret(testKey),
		InstanceDir: filepath.Join(base, "instance"),
		Machine:     engine.Machine{GPUShareMiB: 98304},
	}
}

func plan(t *testing.T, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	t.Helper()
	return New(Deps{}).Plan(context.Background(), req)
}

func mustPlan(t *testing.T, req engine.LaunchRequest) engine.LaunchPlan {
	t.Helper()
	p, err := plan(t, req)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	return p
}

// tail is the managed tail that a plan has on a build that prints every
// switch.
func tail(req engine.LaunchRequest) []string {
	return []string{"--alias", req.Model.Name, "--metrics", "--no-ui", "--offline", "--host", req.Host, "--port", "49200"}
}

func TestPlanPlainStart(t *testing.T) {
	req := request(t, upstreamDir)
	p := mustPlan(t, req)
	want := slices.Concat([]string{"--model", req.Model.Path}, tail(req))
	if !slices.Equal(p.Args, want) {
		t.Errorf("args = %q\nwant   %q", p.Args, want)
	}
	if p.ManagedArgs != 9 {
		t.Errorf("managed args = %d, want 9", p.ManagedArgs)
	}
	if p.Executable != req.Installation.Executable || p.Dir != filepath.Dir(req.Installation.Executable) {
		t.Errorf("executable = %q, dir = %q", p.Executable, p.Dir)
	}
	if p.KeyDelivery != engine.KeyByEnv || p.ReadyTimeout <= 0 || p.Stop.Grace <= 0 {
		t.Errorf("key delivery = %q, ready timeout = %v, grace = %v", p.KeyDelivery, p.ReadyTimeout, p.Stop.Grace)
	}
	if len(p.Files) != 0 {
		t.Errorf("files = %v, want none: the key travels in the environment", p.Files)
	}
}

func TestPlanModels(t *testing.T) {
	t.Run("split set: the first file only", func(t *testing.T) {
		req := request(t, upstreamDir)
		dir := filepath.Dir(req.Model.Path)
		req.Model.Path = filepath.Join(dir, "Split-00001-of-00003.gguf")
		req.Model.Extra = []engine.ModelFile{
			{Role: engine.RoleSplit, Path: filepath.Join(dir, "Split-00002-of-00003.gguf")},
			{Role: engine.RoleSplit, Path: filepath.Join(dir, "Split-00003-of-00003.gguf")},
		}
		p := mustPlan(t, req)
		if p.Args[0] != "--model" || p.Args[1] != req.Model.Path {
			t.Errorf("args = %q", p.Args)
		}
		for _, arg := range p.Args {
			if strings.Contains(arg, "00002-of") || strings.Contains(arg, "00003-of") {
				t.Errorf("a later file of the set is an argument: %q", arg)
			}
		}
	})
	t.Run("projector follows the model", func(t *testing.T) {
		req := request(t, upstreamDir)
		proj := filepath.Join(filepath.Dir(req.Model.Path), "mmproj-Fixture-F16.gguf")
		req.Model.Extra = []engine.ModelFile{{Role: engine.RoleProjector, Path: proj}}
		req.Model.Vision = true
		p := mustPlan(t, req)
		if !slices.Equal(p.Args[:4], []string{"--model", req.Model.Path, "--mmproj", proj}) {
			t.Errorf("args = %q", p.Args)
		}
	})
	t.Run("a build without a projector option refuses a projector", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Capabilities = engine.NewCapabilities(req.Capabilities.Options, nil, req.Capabilities.APIs)
		req.Model.Extra = []engine.ModelFile{{Role: engine.RoleProjector, Path: filepath.Join(filepath.Dir(req.Model.Path), "p.gguf")}}
		if _, err := plan(t, req); !engine.HasCode(err, engine.CodeRequestInvalid) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("a path with a blank and a non-ASCII letter is one argument", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Model.Path = filepath.Join(root(t), "my models", "Modèle ünï-Q4.gguf")
		p := mustPlan(t, req)
		if p.Args[1] != req.Model.Path {
			t.Errorf("model argument = %q, want %q", p.Args[1], req.Model.Path)
		}
		if n := strings.Count(strings.Join(p.Args, "\x00"), "\x00"); n != len(p.Args)-1 {
			t.Errorf("arguments = %d", len(p.Args))
		}
	})
	t.Run("no file", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Model.Path = ""
		if _, err := plan(t, req); !engine.HasCode(err, engine.CodeRequestInvalid) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("a model of another format", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Model.Format = engine.FormatSafetensors
		if _, err := plan(t, req); !engine.HasCode(err, engine.CodeFormatUnsupported) {
			t.Errorf("error = %v", err)
		}
	})
}

func TestPlanOptionTypes(t *testing.T) {
	tests := []struct {
		name    string
		options engine.Options
		want    []string
	}{
		{"a switch that is on", engine.Options{"cpu-moe": engine.Bool(true)}, []string{"--cpu-moe"}},
		{"a switch that is off and has no default on", engine.Options{"cpu-moe": engine.Bool(false)}, nil},
		{"a switch that is on by default, turned off", engine.Options{"jinja": engine.Bool(false)}, []string{"--no-jinja"}},
		{"a switch that is on by default, kept on", engine.Options{"jinja": engine.Bool(true)}, []string{"--jinja"}},
		{"the negated form of a switch", engine.Options{"no-kv-offload": engine.Bool(true)}, []string{"--no-kv-offload"}},
		{"a whole number", engine.Options{"ctx-size": engine.Int(131072)}, []string{"--ctx-size", "131072"}},
		{"a negative whole number", engine.Options{"parallel": engine.Int(-1)}, []string{"--parallel", "-1"}},
		{"a number with a fraction", engine.Options{"temp": engine.Float(0.6)}, []string{"--temp", "0.6"}},
		{"a number that is whole", engine.Options{"temp": engine.Float(1.0)}, []string{"--temp", "1"}},
		{"a choice", engine.Options{"flash-attn": engine.String("on")}, []string{"--flash-attn", "on"}},
		{"a choice with a plus", engine.Options{"load-mode": engine.String("mmap+mlock")}, []string{"--load-mode", "mmap+mlock"}},
		{"a free option with text", engine.Options{"chat-template-kwargs": engine.String(`{"enable_thinking":false}`)}, []string{"--chat-template-kwargs", `{"enable_thinking":false}`}},
		{"a free switch", engine.Options{"swa-full": engine.Bool(true)}, []string{"--swa-full"}},
		{"a free number", engine.Options{"n-predict": engine.Int(256)}, []string{"--n-predict", "256"}},
		{"options come in key order", engine.Options{"top-k": engine.Int(0), "ctx-size": engine.Int(4096), "temp": engine.Float(1)},
			[]string{"--ctx-size", "4096", "--temp", "1", "--top-k", "0"}},
		{"a value with blanks", engine.Options{"reverse-prompt": engine.String("User: stop here")}, []string{"--reverse-prompt", "User: stop here"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := request(t, upstreamDir)
			req.Options = tt.options
			p := mustPlan(t, req)
			got := p.Args[2 : len(p.Args)-p.ManagedArgs]
			if !slices.Equal(got, tt.want) {
				t.Errorf("option arguments = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPlanRefusesOptions(t *testing.T) {
	a := New(Deps{})
	t.Run("every managed spelling", func(t *testing.T) {
		for _, key := range a.ManagedKeys() {
			req := request(t, upstreamDir)
			req.Options = engine.Options{key: engine.String("x")}
			if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionManaged) {
				t.Errorf("--%s: error = %v, want %q", key, err, engine.CodeOptionManaged)
			}
		}
	})
	t.Run("every refused spelling", func(t *testing.T) {
		for _, key := range a.RefusedKeys() {
			req := request(t, upstreamDir)
			req.Options = engine.Options{key: engine.String("x")}
			if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionRefused) {
				t.Errorf("--%s: error = %v, want %q", key, err, engine.CodeOptionRefused)
			}
			req.Options = engine.Options{key: engine.Bool(true)}
			if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionRefused) {
				t.Errorf("--%s as a switch: error = %v, want %q", key, err, engine.CodeOptionRefused)
			}
		}
	})
	t.Run("every spelling that is not offered is unknown", func(t *testing.T) {
		sorting := NewSorting()
		for _, class := range []Class{ClassClosed, ClassAlias} {
			for _, key := range sorting.Names(class) {
				req := request(t, upstreamDir)
				req.Options = engine.Options{key: engine.String("x")}
				if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionUnknown) {
					t.Errorf("--%s (%s): error = %v, want %q", key, class, err, engine.CodeOptionUnknown)
				}
			}
		}
	})
	t.Run("an option that no build prints", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Options = engine.Options{"invented-option": engine.Int(1)}
		if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionUnknown) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("an option of the other build", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Options = engine.Options{"penalize-prompt": engine.Bool(true)}
		if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionUnknown) {
			t.Errorf("error = %v", err)
		}
		req = request(t, unslothDir)
		req.Options = engine.Options{"penalize-prompt": engine.Bool(true)}
		if p := mustPlan(t, req); !slices.Contains(p.Args, "--penalize-prompt") {
			t.Errorf("args = %q", p.Args)
		}
	})
	t.Run("a value that looks like an option", func(t *testing.T) {
		for _, value := range []string{"--port", "-1", "--host=0.0.0.0", "-m"} {
			req := request(t, upstreamDir)
			req.Options = engine.Options{"chat-template": engine.String(value)}
			if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionValueInvalid) {
				t.Errorf("value %q: error = %v", value, err)
			}
		}
	})
	t.Run("two names for one thing", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Options = engine.Options{"jinja": engine.Bool(true), "no-jinja": engine.Bool(true)}
		if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionValueInvalid) {
			t.Errorf("error = %v", err)
		}
		req.Options = engine.Options{"n-predict": engine.Int(1), "predict": engine.Int(2)}
		if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionUnknown) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("a value outside the schema", func(t *testing.T) {
		for key, v := range map[string]engine.Value{
			"flash-attn": engine.String("maybe"), "ctx-size": engine.Int(-5), "top-p": engine.Float(1.5),
			"temp": engine.String("hot"), "cpu-moe": engine.Int(1),
		} {
			req := request(t, upstreamDir)
			req.Options = engine.Options{key: v}
			if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionValueInvalid) {
				t.Errorf("%s: error = %v", key, err)
			}
		}
	})
}

func TestPlanManagedTail(t *testing.T) {
	t.Run("the newer spelling of the chat app switch", func(t *testing.T) {
		req := request(t, upstreamDir)
		p := mustPlan(t, req)
		if !slices.Contains(p.Args, "--no-ui") || slices.Contains(p.Args, "--no-webui") {
			t.Errorf("args = %q", p.Args)
		}
	})
	t.Run("only the older spelling", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Capabilities = engine.NewCapabilities(req.Capabilities.Options,
			slices.DeleteFunc(slices.Clone(req.Capabilities.Features), func(f string) bool { return f == FeatureSwitchNoUI }), req.Capabilities.APIs)
		p := mustPlan(t, req)
		if !slices.Contains(p.Args, "--no-webui") || slices.Contains(p.Args, "--no-ui") {
			t.Errorf("args = %q", p.Args)
		}
	})
	t.Run("a build that prints neither switch", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Capabilities = engine.NewCapabilities(req.Capabilities.Options, []string{FeatureExpertCache}, req.Capabilities.APIs)
		p := mustPlan(t, req)
		got := p.Args[len(p.Args)-p.ManagedArgs:]
		want := []string{"--alias", req.Model.Name, "--metrics", "--host", req.Host, "--port", "49200"}
		if !slices.Equal(got, want) {
			t.Errorf("tail = %q, want %q", got, want)
		}
	})
	t.Run("the tail is the same for every recipe, and the options come before it", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Options = engine.Options{"ctx-size": engine.Int(8192), "cpu-moe": engine.Bool(true)}
		p := mustPlan(t, req)
		got := p.Args[len(p.Args)-p.ManagedArgs:]
		if !slices.Equal(got, tail(req)) {
			t.Errorf("tail = %q", got)
		}
		if !slices.Equal(p.Args[2:len(p.Args)-p.ManagedArgs], []string{"--cpu-moe", "--ctx-size", "8192"}) {
			t.Errorf("args = %q", p.Args)
		}
	})
	t.Run("the address of version six", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Host = "::1"
		p := mustPlan(t, req)
		got := p.Args[len(p.Args)-4:]
		if !slices.Equal(got, []string{"--host", "::1", "--port", "49200"}) {
			t.Errorf("tail = %q", got)
		}
	})
}

func TestPlanKeyAndEnvironment(t *testing.T) {
	req := request(t, upstreamDir)
	req.BaseEnv = append(req.BaseEnv,
		"LLAMA_API_KEY=from-the-spork-process", "LLAMA_ARG_HOST=0.0.0.0", "LLAMA_ARG_MODELS_DIR=elsewhere",
		"LLAMA_ARG_TOOLS=all", "HF_TOKEN=from-the-spork-process", "MTMD_BACKEND_DEVICE=x", "GGML_BACKEND_PATH=x",
		"LLAMA_MOE_CACHE_DEVICE=7", "CUDA_VISIBLE_DEVICES=9", "OPENAI_API_KEY=from-the-spork-process")
	req.Env = map[string]string{"CUDA_VISIBLE_DEVICES": "0"}
	p := mustPlan(t, req)

	if p.KeyDelivery != engine.KeyByEnv {
		t.Fatalf("key delivery = %q", p.KeyDelivery)
	}
	for i, arg := range p.Args {
		if strings.Contains(arg, testKey) {
			t.Errorf("argument %d holds the key", i)
		}
	}
	env := map[string]string{}
	for _, e := range p.Env {
		name, value, _ := strings.Cut(e, "=")
		env[strings.ToUpper(name)] = value
	}
	if env["LLAMA_API_KEY"] != testKey {
		t.Errorf("the key is not in LLAMA_API_KEY")
	}
	for name, value := range env {
		if strings.Contains(value, "from-the-spork-process") || strings.Contains(value, "0.0.0.0") || strings.Contains(value, "elsewhere") {
			t.Errorf("%s carries a value from the Spork process", name)
		}
		if strings.HasPrefix(name, "LLAMA_ARG_") || strings.HasPrefix(name, "HF_") || strings.HasPrefix(name, "GGML_") || strings.HasPrefix(name, "MTMD_") {
			t.Errorf("the environment of the plan holds %s", name)
		}
	}
	if env["CUDA_VISIBLE_DEVICES"] != "0" {
		t.Errorf("the variable of the recipe did not win: %q", env["CUDA_VISIBLE_DEVICES"])
	}
	if _, ok := env["LLAMA_MOE_CACHE_DEVICE"]; ok {
		t.Errorf("LLAMA_MOE_CACHE_DEVICE came in without an expert cache")
	}
	if env["PATH"] == "" || env["SYSTEMROOT"] == "" {
		t.Errorf("the system variables are missing: %v", p.Env)
	}
	// Whatever way a plan is shown, the key is not.
	for _, text := range []string{p.String(), engine.CommandLine(p)} {
		if strings.Contains(text, testKey) {
			t.Errorf("a printed plan shows the key")
		}
	}
}

func TestPlanRefusesTheEnvironmentOfARecipe(t *testing.T) {
	for _, name := range []string{
		"LLAMA_API_KEY", "llama_api_key", "Llama_Api_Key", "LLAMA_API_KEY_FILE", "LLAMA_ARG_HOST", "llama_arg_port", "LLAMA_ARG_ANYTHING_NEW",
		"LLAMA_ARG_MODELS_DIR", "LLAMA_ARG_TOOLS", "LLAMA_MOE_CACHE_DEVICE", "LLAMA_DFLASH2_ADAPT", "LLAMA_CACHE",
		"HF_TOKEN", "HF_ENDPOINT", "HF_HOME", "HUGGING_FACE_HUB_TOKEN", "HUGGINGFACE_HUB_CACHE", "MTMD_BACKEND_DEVICE",
		"GGML_BACKEND_PATH", "GGML_CUDA_ENABLE_UNIFIED_MEMORY", "OPENSSL_CONF", "OPENSSL_MODULES",
		"LD_PRELOAD", "PYTHONPATH", "CUDA_INJECTION64_PATH", "PATH", "SystemRoot",
	} {
		req := request(t, upstreamDir)
		req.Env = map[string]string{name: "x"}
		_, err := plan(t, req)
		if !engine.HasCode(err, engine.CodeEnvRefused) {
			t.Errorf("%s: error = %v, want %q", name, err, engine.CodeEnvRefused)
		}
		if err != nil && strings.Contains(err.Error(), testKey) {
			t.Errorf("%s: the error holds the key", name)
		}
	}
	for _, name := range []string{"CUDA_VISIBLE_DEVICES", "OMP_NUM_THREADS", "NO_COLOR", "LLAMAX"} {
		req := request(t, upstreamDir)
		req.Env = map[string]string{name: "1"}
		if _, err := plan(t, req); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPlanRelativeExpertCache(t *testing.T) {
	reserve := func(n int64) engine.Options { return engine.Options{SettingExpertCacheReserve: engine.Int(n)} }
	tests := []struct {
		name    string
		share   int64
		options engine.Options
		want    string // the value after --moe-cache-mib, or empty
		code    engine.Code
	}{
		{"the share minus the reserve", 98304, reserve(15000), "83304", ""},
		{"the second reserve of the notes", 98304, reserve(18000), "80304", ""},
		{"no reserve at all: the whole share", 98304, reserve(0), "98304", ""},
		{"the floor is allowed", 16024, reserve(15000), "1024", ""},
		{"one under the floor", 16023, reserve(15000), "", engine.CodeOptionValueInvalid},
		{"the reserve is larger than the share", 8192, reserve(15000), "", engine.CodeOptionValueInvalid},
		{"the reserve is the share", 15000, reserve(15000), "", engine.CodeOptionValueInvalid},
		{"the share is not known", 0, reserve(15000), "", CodeGPUShareUnknown},
		{"the share is negative", -5, reserve(15000), "", CodeGPUShareUnknown},
		{"a negative reserve", 98304, reserve(-1), "", engine.CodeOptionValueInvalid},
		{"a reserve with a fraction", 98304, engine.Options{SettingExpertCacheReserve: engine.Float(1.5)}, "", engine.CodeOptionValueInvalid},
		{"a reserve that is text", 98304, engine.Options{SettingExpertCacheReserve: engine.String("lots")}, "", engine.CodeOptionValueInvalid},
		{"a reserve that is a switch", 98304, engine.Options{SettingExpertCacheReserve: engine.Bool(true)}, "", engine.CodeOptionValueInvalid},
		{"a fixed size beside a reserve", 98304,
			engine.Options{SettingExpertCacheReserve: engine.Int(15000), "moe-cache-mib": engine.Int(46000)}, "", engine.CodeOptionValueInvalid},
		{"a fixed size alone", 0, engine.Options{"moe-cache-mib": engine.Int(46000)}, "46000", ""},
		{"a fixed size of zero beside a reserve", 98304,
			engine.Options{SettingExpertCacheReserve: engine.Int(15000), "moe-cache-mib": engine.Int(0)}, "", engine.CodeOptionValueInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := request(t, upstreamDir)
			req.Machine.GPUShareMiB = tt.share
			req.Options = tt.options
			p, err := plan(t, req)
			if tt.code != "" {
				if !engine.HasCode(err, tt.code) {
					t.Fatalf("error = %v, want the code %q", err, tt.code)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			i := slices.Index(p.Args, "--moe-cache-mib")
			if i < 0 || p.Args[i+1] != tt.want || slices.Index(p.Args[i+1:], "--moe-cache-mib") >= 0 {
				t.Errorf("args = %q, want --moe-cache-mib %s once", p.Args, tt.want)
			}
			for _, arg := range p.Args {
				if strings.Contains(arg, "spork-") {
					t.Errorf("a setting of Spork reached the engine: %q", arg)
				}
			}
			if !slices.Contains(p.Env, "LLAMA_MOE_CACHE_DEVICE=0") {
				t.Errorf("a plan with an expert cache does not set LLAMA_MOE_CACHE_DEVICE: %v", variableNames(p.Env))
			}
		})
	}
	t.Run("a build without the option does not offer the setting", func(t *testing.T) {
		help := strings.Replace(recordedHelp(t, upstreamDir), "--moe-cache-mib N", "--moe-cache-other N", 1)
		a := New(Deps{Runner: &fakeRunner{answer: func(Command) (Output, error) { return Output{Stdout: []byte(help)}, nil }}})
		req := request(t, upstreamDir)
		req.Capabilities = capsOf(t, a, "x").Capabilities
		req.Options = reserve(15000)
		if _, err := a.Plan(context.Background(), req); !engine.HasCode(err, engine.CodeOptionUnknown) {
			t.Errorf("error = %v", err)
		}
		if _, ok := a.Schema(req.Capabilities).Lookup(SettingExpertCacheReserve); ok {
			t.Errorf("the schema holds the setting")
		}
	})
	t.Run("the plan leaves the request alone", func(t *testing.T) {
		req := request(t, upstreamDir)
		req.Options = reserve(15000)
		mustPlan(t, req)
		if _, ok := req.Options[SettingExpertCacheReserve]; !ok || len(req.Options) != 1 {
			t.Errorf("options changed: %v", req.Options)
		}
	})
}

func variableNames(env []string) []string {
	var out []string
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		out = append(out, name)
	}
	return out
}

func TestPlanRefusesARequestThatBreaksTheContract(t *testing.T) {
	tests := map[string]func(*engine.LaunchRequest){
		"a host that is not loopback": func(r *engine.LaunchRequest) { r.Host = "0.0.0.0" },
		"no key":                      func(r *engine.LaunchRequest) { r.Key = engine.Secret{} },
		"a masked key":                func(r *engine.LaunchRequest) { r.Key = engine.NewSecret(engine.Mask) },
		"a port out of range":         func(r *engine.LaunchRequest) { r.Port = 70000 },
		"a served name with a blank":  func(r *engine.LaunchRequest) { r.Model.Name = "two words" },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			req := request(t, upstreamDir)
			change(&req)
			if _, err := plan(t, req); err == nil {
				t.Error("Plan accepted the request")
			}
		})
	}
}

// The capabilities of a request are not trusted: an option that this release
// has not sorted as offered is refused, whatever the capabilities say.
func TestPlanDoesNotTrustTheCapabilities(t *testing.T) {
	for _, name := range []string{"run-hook", "prio", "predict", "embedding", "invented-option"} {
		req := request(t, upstreamDir)
		req.Capabilities = engine.NewCapabilities(append(slices.Clone(req.Capabilities.Options), name), req.Capabilities.Features, req.Capabilities.APIs)
		req.Options = engine.Options{name: engine.Int(1)}
		if _, err := plan(t, req); !engine.HasCode(err, engine.CodeOptionUnknown) {
			t.Errorf("--%s: error = %v, want %q", name, err, engine.CodeOptionUnknown)
		}
	}
	// A managed or a refused key is refused with its own code.
	req := request(t, upstreamDir)
	req.Capabilities = engine.NewCapabilities(append(slices.Clone(req.Capabilities.Options), "tools", "host"), req.Capabilities.Features, req.Capabilities.APIs)
	for key, code := range map[string]engine.Code{"tools": engine.CodeOptionRefused, "host": engine.CodeOptionManaged} {
		req.Options = engine.Options{key: engine.String("x")}
		if _, err := plan(t, req); !engine.HasCode(err, code) {
			t.Errorf("--%s: error = %v, want %q", key, err, code)
		}
	}
}
