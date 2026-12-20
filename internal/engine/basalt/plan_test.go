package basalt

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

func planOf(t *testing.T, mutate func(req *engine.LaunchRequest)) (engine.LaunchRequest, engine.LaunchPlan, error) {
	t.Helper()
	req := validRequest(t)
	if mutate != nil {
		mutate(&req)
	}
	plan, err := New(Options{}).Plan(context.Background(), req)
	return req, plan, err
}

// tailOf returns the managed arguments that the tests expect.
func tailOf(req engine.LaunchRequest) []string {
	return []string{
		"--alias", req.Model.Name,
		"--image-remote-only",
		"--health-loading", "503",
		"--api-key-file", filepath.Join(req.InstanceDir, engine.KeyFileName),
		"--host", req.Host,
		"--port", strconv.Itoa(req.Port),
	}
}

func TestPlanPlainStart(t *testing.T) {
	req, plan, err := planOf(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Executable != req.Installation.Executable {
		t.Errorf("executable = %q", plan.Executable)
	}
	if plan.Dir != req.Installation.Root {
		t.Errorf("dir = %q, want the install root", plan.Dir)
	}
	want := slices.Concat(
		[]string{"serve", req.Model.Path, "--kv", "int8", "--max-context", "32768"},
		tailOf(req),
	)
	if !slices.Equal(plan.Args, want) {
		t.Errorf("args = %q\nwant   %q", plan.Args, want)
	}
	if plan.ManagedArgs != len(tailOf(req)) {
		t.Errorf("managed args = %d, want %d", plan.ManagedArgs, len(tailOf(req)))
	}
	if err := engine.CheckPlan(req, plan); err != nil {
		t.Errorf("CheckPlan: %v", err)
	}
	if plan.IsMasked() {
		t.Error("the plan is a masked copy")
	}
	if plan.KeyDelivery != engine.KeyByFile || len(plan.Files) != 1 || plan.Files[0].Secret.Reveal() != testKey {
		t.Errorf("the key does not travel in its file: %+v", plan.Files)
	}
	for _, arg := range plan.Args {
		if strings.Contains(arg, testKey) {
			t.Errorf("the key is in an argument")
		}
	}
	if !strings.Contains(plan.String(), "--api-key-file") || strings.Contains(plan.String(), testKey) {
		t.Errorf("the printed plan = %q", plan.String())
	}
}

func TestPlanOptionTypes(t *testing.T) {
	cases := []struct {
		name    string
		options engine.Options
		want    []string
	}{
		{"a switch that is on", engine.Options{"mmap-experts": engine.Bool(true)}, []string{"--mmap-experts"}},
		{"a switch that is off by default and set to false", engine.Options{"mmap-experts": engine.Bool(false)}, nil},
		{"a switch that is on by default and set to true", engine.Options{"grammar": engine.Bool(true)}, []string{"--grammar"}},
		{"a switch that is on by default and set to false", engine.Options{"grammar": engine.Bool(false)}, []string{"--no-grammar"}},
		{"a whole number", engine.Options{"max-running": engine.Int(4)}, []string{"--max-running", "4"}},
		{"a number with a fraction", engine.Options{"prefill-cpu-share": engine.Float(0.25)}, []string{"--prefill-cpu-share", "0.25"}},
		{"a number with no fraction", engine.Options{"temperature": engine.Float(1)}, []string{"--temperature", "1"}},
		{"a choice", engine.Options{"vision": engine.String("dynamic")}, []string{"--vision", "dynamic"}},
		{"a text", engine.Options{"kv-pool": engine.String("300k")}, []string{"--kv-pool", "300k"}},
		{"a text with a colon", engine.Options{"prefill": engine.String("auto:16384")}, []string{"--prefill", "auto:16384"}},
		{"several options in key order", engine.Options{"top-k": engine.Int(40), "kv": engine.String("nvfp4"), "ram-reserve-mib": engine.Int(4096)},
			[]string{"--kv", "nvfp4", "--ram-reserve-mib", "4096", "--top-k", "40"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, plan, err := planOf(t, func(req *engine.LaunchRequest) { req.Options = tc.options })
			if err != nil {
				t.Fatal(err)
			}
			args := plan.Args[2 : len(plan.Args)-plan.ManagedArgs]
			if !slices.Equal(args, tc.want) {
				t.Errorf("option arguments = %q, want %q", args, tc.want)
			}
			if !slices.Equal(plan.Args[len(plan.Args)-plan.ManagedArgs:], tailOf(req)) {
				t.Errorf("the tail changed with the options")
			}
		})
	}
}

// A recipe cannot set a managed option in any spelling that the build prints
// or that a build could print, and the plan holds the managed value once.
func TestPlanManagedKeysInEverySpelling(t *testing.T) {
	spellings := map[string][]string{
		"model":             {"model", "Model", "--model", "model=x", "model "},
		"alias":             {"alias", "ALIAS", "--alias"},
		"host":              {"host", "--host", "host=0.0.0.0"},
		"port":              {"port", "--port", "PORT", "port=1"},
		"api-key-file":      {"api-key-file", "api_key_file", "--api-key-file", "api-key-file "},
		"image-remote-only": {"image-remote-only", "no-image-remote-only", "image_remote_only"},
		"health-loading":    {"health-loading", "health_loading", "--health-loading"},
	}
	managed := New(Options{}).ManagedKeys()
	for key, names := range spellings {
		if !slices.Contains(managed, key) {
			t.Errorf("ManagedKeys lacks %q", key)
		}
		for _, name := range names {
			_, plan, err := planOf(t, func(req *engine.LaunchRequest) { req.Options = engine.Options{name: engine.String("x")} })
			if err == nil {
				t.Errorf("Plan accepted the option %q: %q", name, plan.Args)
				continue
			}
			if !engine.HasCode(err, engine.CodeOptionManaged) && !engine.HasCode(err, engine.CodeOptionKeyInvalid) {
				t.Errorf("option %q: error %v has the wrong code", name, err)
			}
		}
	}
	for _, name := range managed {
		if _, _, err := planOf(t, func(req *engine.LaunchRequest) { req.Options = engine.Options{name: engine.Bool(true)} }); !engine.HasCode(err, engine.CodeOptionManaged) {
			t.Errorf("the managed option %q: %v", name, err)
		}
	}
	// Each managed argument occurs once in a plan.
	_, plan, err := planOf(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--alias", "--image-remote-only", "--health-loading", "--api-key-file", "--host", "--port", "serve"} {
		if n := countOf(plan.Args, flag); n != 1 {
			t.Errorf("%s occurs %d times, want once", flag, n)
		}
	}
}

func countOf(list []string, item string) int {
	n := 0
	for _, s := range list {
		if s == item {
			n++
		}
	}
	return n
}

// A recipe cannot set a refused option in any spelling, and the options that
// no recipe may set do not get into the plan by any other name.
func TestPlanRefusedKeys(t *testing.T) {
	spellings := map[string][]string{
		"config":         {"config", "--config", "CONFIG"},
		"api-key":        {"api-key", "api_key", "--api-key", "api-key=x"},
		"web-port":       {"web-port", "--web-port", "web_port"},
		"web-host":       {"web-host", "--web-host"},
		"mock-engine":    {"mock-engine", "--mock-engine", "mock_engine"},
		"script":         {"script", "--script"},
		"tokenizer":      {"tokenizer"},
		"python":         {"python", "--python"},
		"engine-bin":     {"engine-bin", "--engine-bin"},
		"vision-exe":     {"vision-exe", "--vision-exe"},
		"image-dir":      {"image-dir", "--image-dir", "image_dir"},
		"image-url-host": {"image-url-host", "--image-url-host"},
		"allowed-host":   {"allowed-host", "--allowed-host"},
		"cors-origin":    {"cors-origin"},
		"open":           {"open"},
		"totals-file":    {"totals-file"},
		"help":           {"help", "--help"},
	}
	refused := New(Options{}).RefusedKeys()
	for key, names := range spellings {
		if !slices.Contains(refused, key) {
			t.Errorf("RefusedKeys lacks %q", key)
		}
		for _, name := range names {
			_, plan, err := planOf(t, func(req *engine.LaunchRequest) { req.Options = engine.Options{name: engine.String("x")} })
			if err == nil {
				t.Errorf("Plan accepted the option %q: %q", name, plan.Args)
				continue
			}
			if engine.CodeOf(err) != engine.CodeOptionRefused && engine.CodeOf(err) != engine.CodeOptionKeyInvalid {
				t.Errorf("option %q: error %v has the wrong code", name, err)
			}
		}
	}
	// A refused option is refused whatever the capabilities say, also with
	// the value true.
	for _, name := range refused {
		_, _, err := planOf(t, func(req *engine.LaunchRequest) {
			req.Options = engine.Options{name: engine.Bool(true)}
			req.Capabilities = engine.NewCapabilities(append(slices.Clone(req.Capabilities.Options), name), nil, req.Capabilities.APIs)
		})
		if !engine.HasCode(err, engine.CodeOptionRefused) {
			t.Errorf("the refused option %q: %v", name, err)
		}
	}
}

// The values that a recipe can write never become a second argument and
// never become an option.
func TestPlanHostileValues(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		value engine.Value
		code  engine.Code
	}{
		{"a value that looks like an option", "kv", engine.String("--api-key"), engine.CodeOptionValueInvalid},
		{"a value that looks like the port", "kv-pool", engine.String("--port"), engine.CodeOptionValueInvalid},
		{"a value with a blank", "kv-pool", engine.String("on --web-port 9"), engine.CodeOptionValueInvalid},
		{"a value with a quote", "prefill", engine.String(`auto" --host "0.0.0.0`), engine.CodeOptionValueInvalid},
		{"a value with a caret", "prefill", engine.String("auto^&calc"), engine.CodeOptionValueInvalid},
		{"a value with a percent", "answer-room", engine.String("%PATH%"), engine.CodeOptionValueInvalid},
		{"a value with a line end", "kv-pool", engine.String("on\n--port 1"), engine.CodeOptionValueInvalid},
		{"a choice that is not offered", "kv", engine.String("q4_0"), engine.CodeOptionValueInvalid},
		{"a number below the range", "max-running", engine.Int(0), engine.CodeOptionValueInvalid},
		{"a number above the range", "max-running", engine.Int(65), engine.CodeOptionValueInvalid},
		{"a text for a number", "max-context", engine.String("8k"), engine.CodeOptionValueInvalid},
		{"a fraction for a whole number", "max-context", engine.Float(8192.5), engine.CodeOptionValueInvalid},
		{"a negative seed", "seed", engine.Int(-1), engine.CodeOptionValueInvalid},
		{"a switch with a text", "mmap-experts", engine.String("true"), engine.CodeOptionValueInvalid},
		{"a text for a switch", "fit-max-tokens", engine.String("no"), engine.CodeOptionValueInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, plan, err := planOf(t, func(req *engine.LaunchRequest) { req.Options = engine.Options{tc.key: tc.value} })
			if err == nil {
				t.Fatalf("Plan accepted it: %q", plan.Args)
			}
			if !engine.HasCode(err, tc.code) {
				t.Errorf("error %v has no code %q", err, tc.code)
			}
		})
	}
}

func TestPlanPathsWithBlanksAndNonASCII(t *testing.T) {
	for _, name := range []string{"Mirepoix 9B.basalt", "M\u00fcsli \u00e4\u00f6\u00fc.basalt", "\u30e2\u30c7\u30eb.BASALT", "a'b.basalt"} {
		t.Run(name, func(t *testing.T) {
			req, plan, err := planOf(t, func(req *engine.LaunchRequest) {
				req.Model.Path = filepath.Join(filepath.Dir(req.Model.Path), "my models", name)
			})
			if err != nil {
				t.Fatal(err)
			}
			if plan.Args[1] != req.Model.Path || countOf(plan.Args, req.Model.Path) != 1 {
				t.Errorf("the pack is %q, want the one argument %q", plan.Args[1], req.Model.Path)
			}
		})
	}
	// The key file and the instance folder may hold blanks and non-ASCII
	// letters too.
	req, plan, err := planOf(t, func(req *engine.LaunchRequest) {
		req.InstanceDir = filepath.Join(filepath.Dir(req.InstanceDir), "Jane \u00c9lise", "instance")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(plan.Args, filepath.Join(req.InstanceDir, engine.KeyFileName)) {
		t.Errorf("the key file is not an argument as one text: %q", plan.Args)
	}
}

func TestPlanRefusals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(req *engine.LaunchRequest)
		code   engine.Code
	}{
		{"no pack", func(req *engine.LaunchRequest) { req.Model.Path = "" }, engine.CodeRequestInvalid},
		{"a file that is not a pack", func(req *engine.LaunchRequest) {
			req.Model.Path = filepath.Join(filepath.Dir(req.Model.Path), "m.gguf")
		}, engine.CodeRequestInvalid},
		{"a relative pack", func(req *engine.LaunchRequest) { req.Model.Path = "m.basalt" }, engine.CodeRequestInvalid},
		{"a broken copy", func(req *engine.LaunchRequest) { req.Installation.Health = engine.HealthBroken }, engine.CodeRequestInvalid},
		{"a gguf model", func(req *engine.LaunchRequest) { req.Model.Format = engine.FormatGGUF }, engine.CodeFormatUnsupported},
		{"a build without the image rule", func(req *engine.LaunchRequest) {
			req.Capabilities = engine.NewCapabilities(slices.DeleteFunc(slices.Clone(req.Capabilities.Options), func(s string) bool { return s == "image-remote-only" }), nil, req.Capabilities.APIs)
		}, engine.CodeRequestInvalid},
		{"a build without the key file", func(req *engine.LaunchRequest) {
			req.Capabilities = engine.NewCapabilities(slices.DeleteFunc(slices.Clone(req.Capabilities.Options), func(s string) bool { return s == "api-key-file" }), nil, req.Capabilities.APIs)
		}, engine.CodeRequestInvalid},
		{"a build with no capabilities", func(req *engine.LaunchRequest) {
			req.Capabilities, req.Options = engine.Capabilities{}, engine.Options{}
		}, engine.CodeRequestInvalid},
		{"the short flag of the help", func(req *engine.LaunchRequest) { req.Options = engine.Options{"h": engine.Bool(true)} }, engine.CodeOptionUnknown},
		{"a masked key", func(req *engine.LaunchRequest) { req.Key = engine.NewSecret(engine.Mask) }, engine.CodeRequestInvalid},
		{"a listener on all interfaces", func(req *engine.LaunchRequest) { req.Host = "0.0.0.0" }, engine.CodeRequestInvalid},
		{"a recipe variable of the engine", func(req *engine.LaunchRequest) { req.Env = map[string]string{"BASALT_QSA_DUMP": "1"} }, engine.CodeEnvRefused},
		{"a recipe variable for the cards", func(req *engine.LaunchRequest) { req.Env = map[string]string{"cuda_visible_devices": "0"} }, engine.CodeEnvRefused},
		{"a recipe variable for Python", func(req *engine.LaunchRequest) { req.Env = map[string]string{"PYTHONUTF8": "0"} }, engine.CodeEnvRefused},
		{"a recipe variable that Spork sets", func(req *engine.LaunchRequest) { req.Env = map[string]string{"NO_COLOR": "0"} }, engine.CodeEnvRefused},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, plan, err := planOf(t, tc.mutate)
			if err == nil {
				t.Fatalf("Plan accepted it: %q", plan.Args)
			}
			if !engine.HasCode(err, tc.code) {
				t.Errorf("error %v has no code %q", err, tc.code)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Error("the error holds the key")
			}
		})
	}
}

func TestPlanBuildWithoutHealthRule(t *testing.T) {
	req, plan, err := planOf(t, func(req *engine.LaunchRequest) {
		req.Capabilities = engine.NewCapabilities(slices.DeleteFunc(slices.Clone(req.Capabilities.Options), func(s string) bool { return s == "health-loading" }), nil, req.Capabilities.APIs)
	})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(plan.Args, "--health-loading") {
		t.Error("the plan asks for a health rule that the build lacks")
	}
	if want := []string{"--alias", req.Model.Name, "--image-remote-only", "--api-key-file", filepath.Join(req.InstanceDir, engine.KeyFileName), "--host", req.Host, "--port", strconv.Itoa(req.Port)}; !slices.Equal(plan.Args[len(plan.Args)-plan.ManagedArgs:], want) {
		t.Errorf("tail = %q", plan.Args[len(plan.Args)-plan.ManagedArgs:])
	}
}

func TestPlanLoopbackAddresses(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		req, plan, err := planOf(t, func(req *engine.LaunchRequest) { req.Host = host })
		if err != nil {
			t.Fatal(err)
		}
		i := slices.Index(plan.Args, "--host")
		if plan.Args[i+1] != host || plan.Args[i+3] != strconv.Itoa(req.Port) {
			t.Errorf("host %q: tail %q", host, plan.Args[len(plan.Args)-plan.ManagedArgs:])
		}
	}
}

func TestPlanEnvironment(t *testing.T) {
	_, plan, err := planOf(t, func(req *engine.LaunchRequest) {
		req.BaseEnv = append(req.BaseEnv, "HF_TOKEN=leak", "PYTHONPATH=leak", "BASALT_QSA_DUMP=leak", "CUDA_VISIBLE_DEVICES=1", "NO_COLOR=0", "PYTHONUTF8=0", "OPENAI_API_KEY=leak")
		req.Env = map[string]string{"ENGINE_NOTE": "a plain value"}
	})
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, entry := range plan.Env {
		name, value, _ := strings.Cut(entry, "=")
		env[strings.ToUpper(name)] = value
		if strings.Contains(value, "leak") {
			t.Errorf("the variable %s of the Spork process reached the engine", name)
		}
	}
	for name, want := range map[string]string{"PYTHONUTF8": "1", "PYTHONIOENCODING": "utf-8", "NO_COLOR": "1", "ENGINE_NOTE": "a plain value"} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	for _, name := range []string{"BASALT_QSA_DUMP", "CUDA_VISIBLE_DEVICES", "PYTHONPATH", "HF_TOKEN"} {
		if _, ok := env[name]; ok {
			t.Errorf("the engine gets %s", name)
		}
	}
	if env["PATH"] == "" || env["SYSTEMROOT"] == "" {
		t.Error("the engine lacks a system variable")
	}
}

func TestPlanTimesAndStopRule(t *testing.T) {
	_, plan, err := planOf(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The server waits 900 seconds for an engine to report ready. A manager
	// that gives up sooner ends a healthy load.
	if plan.ReadyTimeout < 15*time.Minute {
		t.Errorf("ready timeout = %v, want the engine's own 15 minutes at least", plan.ReadyTimeout)
	}
	if plan.Stop.Grace < 20*time.Second || plan.Stop.Grace > time.Minute {
		t.Errorf("grace = %v", plan.Stop.Grace)
	}
	// Nothing in the recipe shortens the timeout.
	for _, options := range []engine.Options{{"stall-seconds": engine.Int(1)}, {"queue-timeout": engine.Int(1)}, {"max-queue": engine.Int(1)}} {
		_, other, err := planOf(t, func(req *engine.LaunchRequest) { req.Options = options })
		if err != nil {
			t.Fatal(err)
		}
		if other.ReadyTimeout != plan.ReadyTimeout {
			t.Errorf("options %v change the ready timeout to %v", options.Keys(), other.ReadyTimeout)
		}
	}
	// The disk tier of the conversation cache writes when the engine ends, and
	// the server waits up to 300 seconds for it.
	for _, tc := range []struct {
		value engine.Value
		want  time.Duration
	}{{engine.Int(0), plan.Stop.Grace}, {engine.Int(4096), 330 * time.Second}} {
		_, disk, err := planOf(t, func(req *engine.LaunchRequest) {
			req.Options = engine.Options{"conversation-cache-disk-mib": tc.value}
		})
		if err != nil {
			t.Fatal(err)
		}
		if disk.Stop.Grace != tc.want {
			t.Errorf("disk tier %v: grace = %v, want %v", tc.value, disk.Stop.Grace, tc.want)
		}
	}
}

func TestPlanLeavesTheRequestAndTheDiskAlone(t *testing.T) {
	req := validRequest(t)
	before := req.Options.Clone()
	if _, err := New(Options{}).Plan(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(req.Options) != len(before) {
		t.Error("Plan changed the options")
	}
	if _, err := New(Options{Files: fakeFiles{}}).Plan(context.Background(), req); err != nil {
		t.Errorf("Plan looks at the disk: %v", err)
	}
}
