package vllm

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// roleRunner runs the test binary again with a role. The real runner runs
// it, so the tests cover the runner as well.
type roleRunner struct {
	role string
	file string
	// seen records the specs of the calls.
	seen *[]RunSpec
}

func (r roleRunner) Run(ctx context.Context, spec RunSpec) (RunResult, error) {
	if r.seen != nil {
		*r.seen = append(*r.seen, spec)
	}
	spec.Path = testBinary()
	spec.Env = append(append([]string(nil), spec.Env...), roleEnv+"="+r.role, fileEnv+"="+r.file)
	return execRunner{}.Run(ctx, spec)
}

func testBinary() string {
	exe, err := osExecutable()
	if err != nil {
		panic(err)
	}
	return exe
}

func abs(t *testing.T, rel string) string {
	t.Helper()
	p, err := filepath.Abs(rel)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCapabilitiesRunsTheProgramWithAGuardedEnvironment(t *testing.T) {
	var seen []RunSpec
	base := []string{"PATH=p", "SystemRoot=r", "TEMP=t", "USERPROFILE=u", "HF_TOKEN=leak-token", "VLLM_API_KEY=leak-key", "PYTHONPATH=leak"}
	a := New(Options{
		Runner:  roleRunner{role: "help", file: abs(t, "testdata/serve-help-all.txt"), seen: &seen},
		BaseEnv: func() []string { return base },
	})
	root := t.TempDir()
	caps, err := a.Capabilities(t.Context(), testInstallation(root))
	if err != nil {
		t.Fatal(err)
	}
	if !caps.HasOption("max-model-len") || caps.HasOption("host") {
		t.Fatalf("capabilities %v", caps.Options)
	}
	if len(seen) != 1 {
		t.Fatalf("the program ran %d times, want 1", len(seen))
	}
	spec := seen[0]
	if strings.Join(spec.Args, " ") != "serve --help=all" {
		t.Errorf("arguments %v", spec.Args)
	}
	if spec.Dir != root || spec.Timeout != helpTimeout {
		t.Errorf("dir %q timeout %v", spec.Dir, spec.Timeout)
	}
	env := strings.Join(spec.Env, "\n")
	for _, want := range []string{"VLLM_NO_USAGE_STATS=1", "HF_HUB_OFFLINE=1", "PYTHONIOENCODING=utf-8"} {
		if !strings.Contains(env, want) {
			t.Errorf("the environment lacks %s", want)
		}
	}
	for _, bad := range []string{"leak", "HF_TOKEN", "PYTHONPATH", "VLLM_API_KEY"} {
		if strings.Contains(env, bad) {
			t.Errorf("the environment holds %q", bad)
		}
	}
}

func TestCapabilitiesFallsBackToThePlainHelp(t *testing.T) {
	a := New(Options{Runner: roleRunner{role: "help-plain-only", file: abs(t, "testdata/serve-help.txt")}})
	s, err := a.Survey(t.Context(), testInstallation(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Plain || s.Printed != 0 || len(s.Capabilities.Options) != 0 {
		t.Fatalf("got %+v", s)
	}
	if len(s.Capabilities.APIs) == 0 {
		t.Fatal("the capabilities name no API")
	}
}

// TestPlainHelpOfAnOlderBuildHoldsTheTable: an older build prints the whole
// table for the plain form, and the fallback reads it.
func TestPlainHelpOfAnOlderBuildHoldsTheTable(t *testing.T) {
	a := New(Options{Runner: roleRunner{role: "help-plain-only", file: abs(t, "testdata/serve-help-all.txt")}})
	s, err := a.Survey(t.Context(), testInstallation(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Plain || s.Printed != 318 || !s.Capabilities.HasOption("max-model-len") {
		t.Fatalf("plain %v printed %d", s.Plain, s.Printed)
	}
}

func TestCapabilitiesFailures(t *testing.T) {
	tests := []struct {
		name    string
		role    string
		timeout time.Duration
	}{
		{"the program fails", "fail", 0},
		{"no answer in time", "sleep", 300 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := New(Options{Runner: roleRunner{role: tt.role}, HelpTimeout: tt.timeout})
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			_, err := a.Capabilities(ctx, testInstallation(t.TempDir()))
			if !engine.HasCode(err, CodeCapabilitiesFailed) {
				t.Fatalf("want the code %q, got %v", CodeCapabilitiesFailed, err)
			}
		})
	}
}

// TestCapabilitiesNonsense: a program that runs and prints something else
// gives capabilities with no option, as a build with no table does.
func TestCapabilitiesNonsense(t *testing.T) {
	a := New(Options{Runner: roleRunner{role: "nonsense"}})
	s, err := a.Survey(t.Context(), testInstallation(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if s.Printed != 0 || len(s.Capabilities.Options) != 0 || !s.Plain {
		t.Fatalf("got %+v", s)
	}
}

func TestCapabilitiesRefusesAnotherEngine(t *testing.T) {
	a := New(Options{Runner: failRunner(t)})
	inst := testInstallation(t.TempDir())
	inst.Engine = engine.LlamaCpp
	if _, err := a.Capabilities(t.Context(), inst); !engine.HasCode(err, engine.CodeRequestInvalid) {
		t.Fatalf("got %v", err)
	}
}

// inventedHelp is a help text of an invented build: it has one option less
// than the recorded one (no seed) and two options more: a harmless one and a
// dangerous one that loads code.
func inventedHelp() string {
	return `usage: vllm serve [model_tag] [options]

options:
  --api-server-count, -asc API_SERVER_COUNT
                        How many API server processes to run. (default: None)

ModelConfig:
  Configuration for the model.

  --max-model-len MAX_MODEL_LEN
                        Model context length. (default: None)
  --model MODEL         Name or path of the model. (default: x)
  --warm-start-plugin WARM_START_PLUGIN
                        A module that the engine imports and runs at the start. (default: None)
  --enable-warm-cache, --no-enable-warm-cache
                        Keep a warm cache. (default: False)

Frontend:
  --host HOST           Host name. (default: None)
  --port PORT           Port number. (default: 8000)
  --api-key API_KEY [API_KEY ...]
                        The key. (default: None)
`
}

func TestAnOptionOfANewBuildStaysClosed(t *testing.T) {
	a := New(Options{})
	s := a.survey(ParseHelp(inventedHelp()), false)
	if s.Printed != 8 {
		t.Fatalf("printed %d", s.Printed)
	}
	for _, name := range []string{"warm-start-plugin", "enable-warm-cache", "no-enable-warm-cache"} {
		if s.Capabilities.HasOption(name) {
			t.Errorf("the capabilities offer the option of a new build %q", name)
		}
	}
	if got := strings.Join(s.Unsorted, " "); got != "warm-start-plugin enable-warm-cache" {
		t.Errorf("unsorted %q", got)
	}
	if !s.Capabilities.HasOption("max-model-len") {
		t.Error("max-model-len is not offered")
	}
	if s.Capabilities.HasOption("seed") {
		t.Error("seed is offered, and this build does not print it")
	}
	if got := a.Schema(s.Capabilities); len(got.Settings) != 1 || got.Settings[0].Key != "max-model-len" {
		t.Errorf("the schema of the invented build holds %v", got.Keys())
	}
	if s.Closed != 7 || s.Offered != 1 {
		t.Errorf("offered %d closed %d", s.Offered, s.Closed)
	}
}

func TestSchemaFollowsTheBuild(t *testing.T) {
	a := New(Options{})
	// A build that prints the switch and not its negation: no Off.
	caps := engine.NewCapabilities([]string{"enable-prefix-caching"}, nil, apis())
	got := a.Schema(caps)
	if len(got.Settings) != 1 || got.Settings[0].Off != "" {
		t.Fatalf("got %+v", got.Settings)
	}
	caps = engine.NewCapabilities([]string{"enable-prefix-caching", "no-enable-prefix-caching"}, nil, apis())
	if got := a.Schema(caps); got.Settings[0].Off != "no-enable-prefix-caching" {
		t.Fatalf("got %+v", got.Settings)
	}
	if got := a.Schema(engine.Capabilities{}); len(got.Settings) != 0 {
		t.Fatal("a build with no option has a schema")
	}
}

// TestSchemaHoldsNoManagedOrRefusedKey, for the full recorded build.
func TestSchemaHoldsNoManagedOrRefusedKey(t *testing.T) {
	a := New(Options{})
	caps := a.survey(recordedTable(t), false).Capabilities
	schema := a.Schema(caps)
	if len(schema.Settings) != len(settings()) {
		t.Fatalf("the schema holds %d settings, want %d", len(schema.Settings), len(settings()))
	}
	for _, key := range append(a.ManagedKeys(), a.RefusedKeys()...) {
		if _, ok := schema.Lookup(key); ok {
			t.Errorf("the schema holds %q", key)
		}
		for _, st := range schema.Settings {
			if st.Off == key {
				t.Errorf("the switch %q turns off with %q, which is managed or refused", st.Key, key)
			}
		}
	}
	for _, st := range schema.Settings {
		if err := engine.CheckKey(st.Key); err != nil {
			t.Error(err)
		}
		if st.Type == engine.TypeBool && st.Off == "" {
			t.Errorf("the switch %q has no way to turn it off on the recorded build", st.Key)
		}
	}
}

func TestToolParserChoicesAreInTheRecordedBuild(t *testing.T) {
	table := recordedTable(t)
	opt, ok := table.Lookup("tool-call-parser")
	if !ok {
		t.Fatal("no tool-call-parser")
	}
	if strings.Join(opt.Choices, ",") != strings.Join(toolParsers(), ",") {
		t.Fatalf("the choices of the schema differ from the recorded build:\n%v\n%v", opt.Choices, toolParsers())
	}
}

func TestCapabilityFilesNamesTheFilesOfAWholeCopy(t *testing.T) {
	root := buildCopy(t, t.TempDir(), copyShape{})
	a := New(Options{})
	got := a.CapabilityFiles(testInstallation(root))
	record := filepath.Join(root, ".venv", "Lib", "site-packages", "vllm-"+testVersion+".dist-info")
	want := []string{
		filepath.Join(root, ".venv", "Scripts", "vllm.exe"),
		filepath.Join(root, ".venv", "pyvenv.cfg"),
		filepath.Join(record, "METADATA"),
		filepath.Join(record, "RECORD"),
	}
	if len(got) != len(want) {
		t.Fatalf("CapabilityFiles = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("file %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCapabilityFilesIsNilWithoutExactlyOneRecord(t *testing.T) {
	a := New(Options{})
	for name, shape := range map[string]copyShape{
		"no record":   {noRecord: true},
		"two records": {twoRecords: true},
	} {
		t.Run(name, func(t *testing.T) {
			root := buildCopy(t, t.TempDir(), shape)
			if got := a.CapabilityFiles(testInstallation(root)); got != nil {
				t.Errorf("CapabilityFiles = %q, want nil", got)
			}
		})
	}
	if got := a.CapabilityFiles(testInstallation(t.TempDir())); got != nil {
		t.Errorf("CapabilityFiles of a folder with no site-packages = %q, want nil", got)
	}
}
