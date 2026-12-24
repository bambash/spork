package cli

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/integrations"
	"github.com/bambash/spork/internal/integrations/hermes"
	"github.com/bambash/spork/internal/integrations/openclaw"
	"github.com/bambash/spork/internal/integrations/pi"
)

// The invented values of the launch tests. None is a real key.
const (
	launchOrigin  = "http://127.0.0.1:7775"
	launchModel   = "example-model-7b"
	launchKeyText = "spork_launchexample0123"
)

// fakeLaunch answers the daemon routes that launch calls. It keeps the
// calls, so that a test can check which routes were used.
type fakeLaunch struct {
	gateway apitypes.GatewaySettings
	models  []apitypes.Model
	// modelsErr, when set, is the answer of the model list in place of the models.
	modelsErr error
	instances []apitypes.Instance
	keys      []apitypes.GatewayKey
	// pending is the ID of an instance that loads. It is ready after the
	// second look at the fleet.
	pending string
	// ends, when set, is what the pending instance becomes at the second read
	// in place of ready.
	ends    *apitypes.Instance
	reads   int
	calls   []string
	started []apitypes.StartInstanceRequest
	created []apitypes.GatewayKeyCreateRequest
	revoked []string
}

func (f *fakeLaunch) Close() {}

func (f *fakeLaunch) GatewaySettings(context.Context) (apitypes.GatewaySettings, error) {
	f.calls = append(f.calls, "GET /api/v1/settings/gateway")
	return f.gateway, nil
}

func (f *fakeLaunch) Models(context.Context) ([]apitypes.Model, error) {
	f.calls = append(f.calls, "GET /api/v1/models")
	if f.modelsErr != nil {
		return nil, f.modelsErr
	}
	return f.models, nil
}

func (f *fakeLaunch) Fleet(context.Context) ([]apitypes.Instance, error) {
	f.calls = append(f.calls, "GET /api/v1/fleet")
	if f.pending != "" {
		f.reads++
		for i := range f.instances {
			if f.instances[i].ID == f.pending && f.reads >= 2 {
				if f.ends != nil {
					f.instances[i] = *f.ends
				} else {
					f.instances[i].State = apitypes.InstanceReady
				}
			}
		}
	}
	return f.instances, nil
}

func (f *fakeLaunch) StartInstance(_ context.Context, req apitypes.StartInstanceRequest) (apitypes.Instance, error) {
	f.calls = append(f.calls, "POST /api/v1/fleet/instances")
	f.started = append(f.started, req)
	inst := apitypes.Instance{ID: "i-example1", Model: req.Model, ServedName: req.Model, State: apitypes.InstanceStarting}
	f.instances = append(f.instances, inst)
	f.pending = inst.ID
	return inst, nil
}

func (f *fakeLaunch) GatewayKeys(context.Context) ([]apitypes.GatewayKey, error) {
	f.calls = append(f.calls, "GET /api/v1/gateway/keys")
	return f.keys, nil
}

func (f *fakeLaunch) CreateGatewayKey(_ context.Context, req apitypes.GatewayKeyCreateRequest) (apitypes.GatewayKeyCreated, error) {
	f.calls = append(f.calls, "POST /api/v1/gateway/keys")
	f.created = append(f.created, req)
	return apitypes.GatewayKeyCreated{
		Key:   apitypes.GatewayKey{ID: "k-example1", Name: req.Name, Scope: req.Scope},
		Value: launchKeyText,
	}, nil
}

func (f *fakeLaunch) RevokeGatewayKey(_ context.Context, id string) error {
	path := "/api/v1/gateway/keys/" + id
	f.calls = append(f.calls, "DELETE "+path)
	f.revoked = append(f.revoked, path)
	return nil
}

// launchRig is a launch with a fake daemon, a temporary home and a run
// that records the command instead of starting it.
type launchRig struct {
	fake   *fakeLaunch
	deps   *launchDeps
	home   string
	cmds   []*exec.Cmd
	stdout bytes.Buffer
	stderr bytes.Buffer
}

func newLaunchRig(t *testing.T) *launchRig {
	t.Helper()
	r := &launchRig{home: t.TempDir(), fake: &fakeLaunch{
		gateway: apitypes.GatewaySettings{Host: "127.0.0.1", Port: 7775, ClientURLs: []string{launchOrigin + "/v1"}},
		models: []apitypes.Model{
			{ID: launchModel, Name: "Example 7B", ServedName: launchModel},
			{ID: "other-model-3b", Name: "Other 3B", ServedName: "other-model-3b"},
		},
		instances: []apitypes.Instance{{
			ID: "i-ready", Model: launchModel, ServedName: launchModel, State: apitypes.InstanceReady, ContextLength: 32768,
		}},
	}}
	r.deps = &launchDeps{
		layout: func() (config.Layout, error) { return config.Layout{Home: t.TempDir()}, nil },
		home:   func() (string, error) { return r.home, nil },
		api:    func(config.Layout) (launchAPI, error) { return r.fake, nil },
		lookPath: func(name string) (string, error) {
			return "/example/bin/" + name, nil
		},
		run: func(cmd *exec.Cmd) error {
			r.cmds = append(r.cmds, cmd)
			return nil
		},
		environ: func() []string { return []string{"ANTHROPIC_AUTH_TOKEN=old", "PATH=/example/bin"} },
		tools:   integrations.Registry,
		poll:    time.Millisecond,
		wait:    time.Minute,
	}
	return r
}

// launch runs the command with the rig and returns its error.
func (r *launchRig) launch(tool, model string, extra ...string) error {
	return runLaunch(context.Background(), r.deps, tool, model, extra, &r.stdout, &r.stderr)
}

// writeToolFile writes a settings file under the rig's home.
func (r *launchRig) writeToolFile(t *testing.T, rel []string, text string) {
	t.Helper()
	path := filepath.Join(append([]string{r.home}, rel...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

const launchCodexConfig = "model = \"example-model-7b\"\nmodel_provider = \"spork\"\n\n[model_providers.spork]\nbase_url = \"http://127.0.0.1:7775/v1\"\n"

const launchOpenCodeConfig = `{"model":"spork/example-model-7b","providers":{"spork":{"settings":{"baseURL":"http://127.0.0.1:7775/v1"}}}}`

const launchPiConfig = `{"providers":{"spork":{"baseUrl":"http://127.0.0.1:7775/v1","api":"openai-completions","apiKey":"$SPORK_API_KEY","models":[{"id":"example-model-7b"}]}}}`

const launchOpenClawConfig = `{"agents":{"defaults":{"model":{"primary":"spork/example-model-7b"}}},"models":{"providers":{"spork":{"baseUrl":"http://127.0.0.1:7775/v1"}}}}`

const launchHermesConfig = "model:\n  provider: \"custom\"\n  base_url: \"http://127.0.0.1:7775/v1\"\n  default: \"example-model-7b\"\n  key_env: \"SPORK_API_KEY\"\n"

// envValue returns the value of a variable in the environment of a command,
// and whether the variable is there.
func envValue(cmd *exec.Cmd, name string) (string, bool) {
	for _, kv := range cmd.Env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

func TestLaunchPassesTheKeyByEnvironmentOnly(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.keys = []apitypes.GatewayKey{{ID: "k-old", Name: "Older"}}
	if err := r.launch("claude-code", "", "--print", "hello"); err != nil {
		t.Fatal(err)
	}
	if len(r.cmds) != 1 {
		t.Fatalf("the tool ran %d times, want once", len(r.cmds))
	}
	cmd := r.cmds[0]
	for _, arg := range cmd.Args {
		if strings.Contains(arg, launchKeyText) {
			t.Errorf("an argument holds the key: %q", arg)
		}
	}
	if got := cmd.Args[1:]; !reflect.DeepEqual(got, []string{"--print", "hello"}) {
		t.Errorf("the arguments after -- are %q", got)
	}
	if v, _ := envValue(cmd, "ANTHROPIC_AUTH_TOKEN"); v != launchKeyText {
		t.Errorf("ANTHROPIC_AUTH_TOKEN is not the new key")
	}
	if v, _ := envValue(cmd, "ANTHROPIC_BASE_URL"); v != launchOrigin {
		t.Errorf("ANTHROPIC_BASE_URL = %q, want %q", v, launchOrigin)
	}
	if n := countEnv(cmd, "ANTHROPIC_AUTH_TOKEN"); n != 1 {
		t.Errorf("the environment has %d ANTHROPIC_AUTH_TOKEN entries, want 1", n)
	}
	if len(r.fake.created) != 1 || r.fake.created[0].Scope != apitypes.GatewayScopeInferenceModels {
		t.Errorf("the key requests = %+v", r.fake.created)
	}
}

func countEnv(cmd *exec.Cmd, name string) int {
	n := 0
	for _, kv := range cmd.Env {
		if k, _, _ := strings.Cut(kv, "="); k == name {
			n++
		}
	}
	return n
}

func TestLaunchRevokesItsKey(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.keys = []apitypes.GatewayKey{{ID: "k-old", Name: "Older"}}
	r.deps.environ = func() []string { return append(os.Environ(), "SPORK_LAUNCH_HELPER=1") }
	r.deps.run = func(cmd *exec.Cmd) error { return cmd.Run() }
	r.deps.lookPath = func(string) (string, error) { return os.Args[0], nil }

	err := r.launch("claude-code", "", "-test.run=^TestLaunchHelperProcess$")
	var exit launchExit
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("launch error = %v, want the exit code 3 of the tool", err)
	}
	if want := []string{"/api/v1/gateway/keys/k-example1"}; !reflect.DeepEqual(r.fake.revoked, want) {
		t.Errorf("revoked = %v, want %v", r.fake.revoked, want)
	}
}

// TestLaunchHelperProcess is the tool of the exit-code test. It is the test
// binary itself, started with SPORK_LAUNCH_HELPER set; it does nothing in a
// normal test run.
func TestLaunchHelperProcess(t *testing.T) {
	switch os.Getenv("SPORK_LAUNCH_HELPER") {
	case "1":
		os.Exit(3)
	case "sleep":
		// A tool that runs until it is stopped.
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

func TestLaunchWithoutKeysOnLoopbackMakesNone(t *testing.T) {
	r := newLaunchRig(t)
	if err := r.launch("claude-code", ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.fake.calls {
		if c == "POST /api/v1/gateway/keys" {
			t.Error("launch made a key while no key exists on loopback")
		}
	}
	if v, _ := envValue(r.cmds[0], "ANTHROPIC_AUTH_TOKEN"); v != "spork-no-key" {
		t.Errorf("ANTHROPIC_AUTH_TOKEN = %q, want spork-no-key", v)
	}
}

func TestLaunchStartsTheModelThroughTheDaemon(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.instances = nil
	if err := r.launch("claude-code", launchModel); err != nil {
		t.Fatal(err)
	}
	if len(r.fake.started) != 1 || r.fake.started[0].Model != launchModel {
		t.Fatalf("starts = %+v, want one start of %s", r.fake.started, launchModel)
	}
	if r.fake.reads < 2 {
		t.Errorf("the fleet was read %d times, want a wait for the load", r.fake.reads)
	}
	if len(r.cmds) != 1 {
		t.Fatalf("the tool ran %d times, want once", len(r.cmds))
	}
}

// TestLaunchSaysHowTheLoadEnded: a load that does not end ready gets the text
// of spork load, and the engine log stays out of it. The tool does not run, and
// the exit code is 1.
func TestLaunchSaysHowTheLoadEnded(t *testing.T) {
	const model = "other-model-3b"
	const logLine = "example engine log line that stays out of the text"
	readyAt := time.Date(2026, 12, 21, 11, 59, 0, 0, time.UTC)
	failure := &apitypes.InstanceFailure{Code: "engine_exited", Message: "the engine exited"}
	end := func(state apitypes.InstanceState, ready *time.Time, f *apitypes.InstanceFailure) *apitypes.Instance {
		return &apitypes.Instance{ID: "i-example1", Model: model, ServedName: model,
			State: state, ReadyAt: ready, Failure: f, Detail: logLine}
	}
	cases := []struct {
		name string
		end  *apitypes.Instance
		want string
	}{
		{"loaded, then stopped", end(apitypes.InstanceStopped, &readyAt, nil),
			model + " loaded, and it was then unloaded. [load_stopped]"},
		{"loaded, then failed", end(apitypes.InstanceFailed, &readyAt, failure),
			model + " loaded, but it is no longer ready. [engine_exited]"},
		{"failed before ready", end(apitypes.InstanceFailed, nil, failure),
			model + " did not load. [engine_exited]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newLaunchRig(t)
			r.fake.instances = nil
			r.fake.ends = tc.end
			err := r.launch("claude-code", model)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("launch error = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), logLine) {
				t.Errorf("launch error = %q: holds the engine log", err)
			}
			if len(r.cmds) != 0 {
				t.Error("the tool ran although the model did not load")
			}
			if code := exitCodeOf(err, &r.stderr); code != ExitError {
				t.Errorf("exit code = %d, want %d", code, ExitError)
			}
		})
	}
}

// cancelAfterStart cancels the context of a launch at the first look at the
// fleet after the start. The look itself answers as the daemon does.
type cancelAfterStart struct {
	launchAPI
	cancel  context.CancelFunc
	started bool
	done    bool
}

func (c *cancelAfterStart) StartInstance(ctx context.Context, req apitypes.StartInstanceRequest) (apitypes.Instance, error) {
	c.started = true
	return c.launchAPI.StartInstance(ctx, req)
}

func (c *cancelAfterStart) Fleet(ctx context.Context) ([]apitypes.Instance, error) {
	instances, err := c.launchAPI.Fleet(ctx)
	if c.started && !c.done {
		c.done = true
		c.cancel()
	}
	return instances, err
}

// TestLaunchInterruptSaysThatTheLoadGoesOn: a Ctrl+C while the model loads
// says that the load goes on, as spork load does. The tool does not run.
// The read after the Ctrl+C answers the state in the table, and the command
// makes exactly one read: the look before the cancel is the last poll, and the
// fleet is read once more for the text.
func TestLaunchInterruptSaysThatTheLoadGoesOn(t *testing.T) {
	const model = "other-model-3b"
	id := "i-example1"
	cases := []struct {
		name string
		read apitypes.Instance
		want string
	}{
		{
			name: "the read finds the load still loading",
			read: apitypes.Instance{ID: id, Model: model, ServedName: model, State: apitypes.InstanceStarting},
			want: "Stopped waiting. Spork goes on loading " + model + ". Stop it with spork unload " + model + ". [interrupted]",
		},
		{
			name: "the read finds the model ready",
			read: apitypes.Instance{ID: id, Model: model, ServedName: model, State: apitypes.InstanceReady},
			want: "Stopped waiting. " + model + " is ready, and it stays loaded. Unload it with spork unload " + model + ". [interrupted]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newLaunchRig(t)
			r.fake.instances = nil
			read := tc.read
			r.fake.ends = &read
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.deps.api = func(config.Layout) (launchAPI, error) {
				return &cancelAfterStart{launchAPI: r.fake, cancel: cancel}, nil
			}
			err := runLaunch(ctx, r.deps, "claude-code", model, nil, &r.stdout, &r.stderr)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("launch error = %v, want %q", err, tc.want)
			}
			if code := exitCodeOf(err, &r.stderr); code != ExitError {
				t.Errorf("exit code = %d, want %d", code, ExitError)
			}
			// The three reads are the look before the start, the look that the
			// cancel follows, and the read after the Ctrl+C.
			if n := countCalls(r.fake.calls, "GET /api/v1/fleet"); n != 3 {
				t.Errorf("the fleet was read %d times, want 3", n)
			}
			if len(r.cmds) != 0 {
				t.Error("the tool ran although the model did not load")
			}
		})
	}
}

// TestLaunchTimeoutUsesTheTextOfLoad: a load that runs out of time gets the
// text of spork load.
func TestLaunchTimeoutUsesTheTextOfLoad(t *testing.T) {
	const model = "other-model-3b"
	r := newLaunchRig(t)
	r.fake.instances = nil
	r.deps.wait = time.Nanosecond
	r.deps.poll = time.Hour
	err := r.launch("claude-code", model)
	want := model + " did not finish loading in time. See spork ps. [load_timeout]"
	if err == nil || err.Error() != want {
		t.Fatalf("launch error = %v, want %q", err, want)
	}
	if len(r.cmds) != 0 {
		t.Error("the tool ran although the model did not load")
	}
}

func TestLaunchWithoutAModelAndWithoutLoadedModelStopsAtOnce(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.instances = nil
	err := r.launch("claude-code", "")
	if err == nil {
		t.Fatal("launch without a model gave no error")
	}
	if len(r.fake.started) != 0 || len(r.cmds) != 0 {
		t.Errorf("launch started %d models and %d tools", len(r.fake.started), len(r.cmds))
	}
}

func TestLaunchWritesNothingToTheToolFiles(t *testing.T) {
	cases := []struct {
		tool  string
		files map[string]string
	}{
		{tool: "claude-code"},
		{tool: "codex", files: map[string]string{".codex/config.toml": launchCodexConfig}},
		{tool: "opencode", files: map[string]string{".config/opencode/opencode.json": launchOpenCodeConfig}},
		{tool: "pi", files: map[string]string{".pi/agent/models.json": launchPiConfig}},
		{tool: "openclaw", files: map[string]string{".openclaw/openclaw.json": launchOpenClawConfig}},
		{tool: "hermes", files: map[string]string{strings.Join(hermes.File(), "/"): launchHermesConfig}},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			r := newLaunchRig(t)
			for rel, text := range tc.files {
				r.writeToolFile(t, strings.Split(rel, "/"), text)
			}
			before := snapshotFiles(t, r.home)
			if err := r.launch(tc.tool, ""); err != nil {
				t.Fatal(err)
			}
			if after := snapshotFiles(t, r.home); !reflect.DeepEqual(before, after) {
				t.Errorf("the tool files changed:\nbefore %v\nafter %v", before, after)
			}
		})
	}
}

// snapshotFiles returns the content of every file under root, by path.
func snapshotFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		out[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLaunchNeedsTheFileForCodex(t *testing.T) {
	t.Run("no file", func(t *testing.T) {
		r := newLaunchRig(t)
		err := r.launch("codex", "")
		if err == nil || !strings.Contains(err.Error(), "Integrations page") {
			t.Fatalf("launch error = %v, want the sentence about the Integrations page", err)
		}
		if len(r.cmds) != 0 {
			t.Error("the tool started without its settings")
		}
	})
	t.Run("another gateway address", func(t *testing.T) {
		r := newLaunchRig(t)
		r.writeToolFile(t, []string{".codex", "config.toml"}, strings.Replace(launchCodexConfig, "7775", "7776", 1))
		if err := r.launch("codex", ""); err == nil || !strings.Contains(err.Error(), "address changed") {
			t.Fatalf("launch error = %v, want the address sentence", err)
		}
	})
}

func TestLaunchUnknownTool(t *testing.T) {
	r := newLaunchRig(t)
	err := r.launch("example-tool", "")
	var usage usageError
	if !errors.As(err, &usage) {
		t.Fatalf("launch error = %v, want a usage error", err)
	}
	if !strings.Contains(err.Error(), "claude-code, codex, opencode, pi, openclaw, hermes") {
		t.Errorf("the message does not list the tools: %v", err)
	}
}

func TestLaunchEnvOfEnvToolsSetsTheKeyVariable(t *testing.T) {
	r := newLaunchRig(t)
	r.writeToolFile(t, []string{".config", "opencode", "opencode.json"}, launchOpenCodeConfig)
	if err := r.launch("opencode", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := envValue(r.cmds[0], "SPORK_API_KEY"); v != "spork-no-key" {
		t.Errorf("SPORK_API_KEY = %q, want spork-no-key", v)
	}
}

func TestLaunchNewTools(t *testing.T) {
	cases := []struct {
		tool, config, keyName, bin string
		file                       []string
		args                       []string
	}{
		{
			tool: "pi", config: launchPiConfig, keyName: "Pi launch", bin: "/example/bin/pi", file: pi.File(),
			args: []string{"--provider", "spork", "--model", "example-model-7b", "--example-flag"},
		},
		{
			tool: "openclaw", config: launchOpenClawConfig, keyName: "OpenClaw launch", bin: "/example/bin/openclaw", file: openclaw.File(),
			args: []string{"chat", "--example-flag"},
		},
		{
			tool: "hermes", config: launchHermesConfig, keyName: "Hermes Agent launch", bin: "/example/bin/hermes", file: hermes.File(),
			args: []string{"--example-flag"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			r := newLaunchRig(t)
			r.fake.keys = []apitypes.GatewayKey{{ID: "k-old", Name: "Older"}}
			r.writeToolFile(t, tc.file, tc.config)
			if err := r.launch(tc.tool, "", "--example-flag"); err != nil {
				t.Fatal(err)
			}
			if len(r.cmds) != 1 {
				t.Fatalf("the tool ran %d times, want once", len(r.cmds))
			}
			cmd := r.cmds[0]
			if got := cmd.Args[1:]; !reflect.DeepEqual(got, tc.args) {
				t.Errorf("the arguments are %q, want %q", got, tc.args)
			}
			for _, arg := range cmd.Args {
				if strings.Contains(arg, launchKeyText) {
					t.Errorf("an argument holds the key: %q", arg)
				}
			}
			if v, _ := envValue(cmd, "SPORK_API_KEY"); v != launchKeyText {
				t.Errorf("SPORK_API_KEY is not the new key")
			}
			if len(r.fake.created) != 1 || r.fake.created[0].Name != tc.keyName {
				t.Errorf("the key requests = %+v, want the name %q", r.fake.created, tc.keyName)
			}
			if want := []string{"/api/v1/gateway/keys/k-example1"}; !reflect.DeepEqual(r.fake.revoked, want) {
				t.Errorf("revoked = %v, want %v", r.fake.revoked, want)
			}
			if cmd.Path != tc.bin {
				t.Errorf("the program is %q, want %q", cmd.Path, tc.bin)
			}
		})
	}
}

func TestLaunchMissingProgramRevokesTheKey(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.keys = []apitypes.GatewayKey{{ID: "k-old", Name: "Older"}}
	r.writeToolFile(t, pi.File(), launchPiConfig)
	r.deps.lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	err := r.launch("pi", "")
	if err == nil || err.Error() != "pi is not on the search path. Install Pi first." {
		t.Fatalf("launch error = %v, want the sentence about the program", err)
	}
	if len(r.cmds) != 0 {
		t.Error("the tool started without its program")
	}
	if want := []string{"/api/v1/gateway/keys/k-example1"}; !reflect.DeepEqual(r.fake.revoked, want) {
		t.Errorf("revoked = %v, want %v", r.fake.revoked, want)
	}
}

func TestLaunchNeedsTheFileOfNewTools(t *testing.T) {
	for _, tool := range []string{"pi", "openclaw", "hermes"} {
		t.Run(tool, func(t *testing.T) {
			r := newLaunchRig(t)
			err := r.launch(tool, "")
			if err == nil || !strings.Contains(err.Error(), "Integrations page") {
				t.Fatalf("launch error = %v, want the sentence about the Integrations page", err)
			}
			if len(r.cmds) != 0 {
				t.Error("the tool started without its settings")
			}
		})
	}
}

// dashModelRig is a launch whose ready model has the served name -x.
func dashModelRig(t *testing.T) *launchRig {
	t.Helper()
	r := newLaunchRig(t)
	r.fake.instances = []apitypes.Instance{{
		ID: "i-ready", Model: "-x", ServedName: "-x", State: apitypes.InstanceReady, ContextLength: 32768,
	}}
	r.fake.keys = []apitypes.GatewayKey{{ID: "k-old", Name: "Older"}}
	return r
}

func TestLaunchRefusesAModelNameThatStartsWithADash(t *testing.T) {
	r := dashModelRig(t)
	r.writeToolFile(t, pi.File(), strings.Replace(launchPiConfig, "example-model-7b", "-x", 1))
	err := r.launch("pi", "")
	if err == nil || !strings.Contains(err.Error(), "starts with a dash") {
		t.Fatalf("launch error = %v, want the sentence about the dash", err)
	}
	var exit launchExit
	if errors.As(err, &exit) {
		t.Errorf("the refusal is a tool exit: %v", err)
	}
	for _, c := range r.fake.calls {
		if c == "POST /api/v1/gateway/keys" {
			t.Error("launch made a key before the refusal")
		}
	}
	if len(r.cmds) != 0 {
		t.Error("the tool started with a model name that starts with a dash")
	}
}

func TestLaunchWithANormalNameStillWorks(t *testing.T) {
	r := dashModelRig(t)
	r.fake.instances[0].ServedName = "example-model-7b"
	r.fake.instances[0].Model = "example-model-7b"
	r.writeToolFile(t, pi.File(), launchPiConfig)
	if err := r.launch("pi", ""); err != nil {
		t.Fatal(err)
	}
	if len(r.cmds) != 1 {
		t.Fatalf("the tool ran %d times, want once", len(r.cmds))
	}
}

func TestLaunchDashCheckIsOnlyForToolsWithLaunchArgs(t *testing.T) {
	r := dashModelRig(t)
	if err := r.launch("claude-code", ""); err != nil {
		t.Fatalf("claude-code with a dash name: %v", err)
	}
	if len(r.cmds) != 1 {
		t.Fatalf("the tool ran %d times, want once", len(r.cmds))
	}
}

// TestLaunchHermesAcceptsADashName checks that Hermes Agent takes a model name
// that starts with a dash from its file. The name never reaches a command
// line, so the dash check of the tools with LaunchArgs does not apply.
func TestLaunchHermesAcceptsADashName(t *testing.T) {
	r := dashModelRig(t)
	r.writeToolFile(t, hermes.File(), strings.Replace(launchHermesConfig, "example-model-7b", "-x", 1))
	if err := r.launch("hermes", ""); err != nil {
		t.Fatalf("launch hermes with a dash name: %v", err)
	}
	if len(r.cmds) != 1 {
		t.Fatalf("the tool ran %d times, want once", len(r.cmds))
	}
}

// servedNameModels is a library of two models that the names of the tests
// name. The ID and the served name of the first differ.
var servedNameModels = []apitypes.Model{
	{ID: "example-org-7b-q4", Name: "Example 7B Q4", ServedName: "example-7b"},
	{ID: "example-org-3b-q8", Name: "Example 3B Q8", ServedName: "example-3b"},
}

// TestLaunchStartsAModelByItsServedName: a served name of a model that no
// instance serves starts the model by its ID. Without the change the request
// would hold the served name.
func TestLaunchStartsAModelByItsServedName(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.models = servedNameModels
	r.fake.instances = nil
	if err := r.launch("claude-code", "example-7b"); err != nil {
		t.Fatal(err)
	}
	if len(r.fake.started) != 1 || r.fake.started[0].Model != "example-org-7b-q4" {
		t.Fatalf("starts = %+v, want one start with the ID example-org-7b-q4", r.fake.started)
	}
	if !strings.Contains(r.stderr.String(), "spork: loading example-7b...") {
		t.Errorf("the progress line = %q, want the name that the person typed", r.stderr.String())
	}
}

// TestLaunchCodexStartsTheServedNameOfItsFile: the settings file of codex names
// a served name, and no model is loaded. The start holds the ID.
func TestLaunchCodexStartsTheServedNameOfItsFile(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.models = servedNameModels
	r.fake.instances = nil
	r.writeToolFile(t, []string{".codex", "config.toml"}, strings.Replace(launchCodexConfig, "example-model-7b", "example-7b", 1))
	if err := r.launch("codex", ""); err != nil {
		t.Fatal(err)
	}
	if len(r.fake.started) != 1 || r.fake.started[0].Model != "example-org-7b-q4" {
		t.Fatalf("starts = %+v, want one start with the ID example-org-7b-q4", r.fake.started)
	}
}

// TestLaunchRefusesAnUnknownModelName: a name that fits no model stops the
// launch before a start, a key and the tool.
func TestLaunchRefusesAnUnknownModelName(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.models = servedNameModels
	r.fake.instances = nil
	err := r.launch("claude-code", "example-9b")
	if err == nil || !strings.Contains(err.Error(), "["+apitypes.CodeModelNotFound+"]") {
		t.Fatalf("launch error = %v, want the code %s", err, apitypes.CodeModelNotFound)
	}
	if code := exitCodeOf(err, &r.stderr); code != ExitError {
		t.Errorf("exit code = %d, want %d", code, ExitError)
	}
	if len(r.fake.started) != 0 || len(r.fake.created) != 0 || len(r.cmds) != 0 {
		t.Errorf("launch started %d models, made %d keys and ran %d tools", len(r.fake.started), len(r.fake.created), len(r.cmds))
	}
}

// TestLaunchRefusesANameOfTwoModels: a served name that two models share, and
// none loaded, stops the launch before a start.
func TestLaunchRefusesANameOfTwoModels(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.models = []apitypes.Model{
		{ID: "example-org-7b-q4", Name: "Example 7B Q4", ServedName: "example-7b"},
		{ID: "example-org-7b-q8", Name: "Example 7B Q8", ServedName: "example-7b"},
	}
	r.fake.instances = nil
	err := r.launch("claude-code", "example-7b")
	if err == nil || !strings.Contains(err.Error(), "["+codeModelAmbiguous+"]") {
		t.Fatalf("launch error = %v, want the code %s", err, codeModelAmbiguous)
	}
	if !strings.Contains(err.Error(), "example-org-7b-q4") || !strings.Contains(err.Error(), "example-org-7b-q8") {
		t.Errorf("launch error = %v, want both IDs", err)
	}
	if code := exitCodeOf(err, &r.stderr); code != ExitError {
		t.Errorf("exit code = %d, want %d", code, ExitError)
	}
	if len(r.fake.started) != 0 || len(r.cmds) != 0 {
		t.Errorf("launch started %d models and ran %d tools", len(r.fake.started), len(r.cmds))
	}
}

// TestLaunchFileNameTakesNoStartOfAName: the settings file of codex names a
// served name that no model has now. A model whose ID only starts with it
// does not fit, because the tool would then ask for a name that the gateway
// does not know. Nothing starts.
func TestLaunchFileNameTakesNoStartOfAName(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.models = []apitypes.Model{
		{ID: "example-7b-instruct-q4", Name: "Example 7B Instruct", ServedName: "example-7b-instruct"},
	}
	r.fake.instances = nil
	r.writeToolFile(t, []string{".codex", "config.toml"}, strings.Replace(launchCodexConfig, "example-model-7b", "example-7b", 1))
	err := r.launch("codex", "")
	if err == nil || !strings.Contains(err.Error(), "["+apitypes.CodeModelNotFound+"]") {
		t.Fatalf("launch error = %v, want the code %s", err, apitypes.CodeModelNotFound)
	}
	if len(r.fake.started) != 0 || len(r.fake.created) != 0 || len(r.cmds) != 0 {
		t.Errorf("launch started %d models, made %d keys and ran %d tools", len(r.fake.started), len(r.fake.created), len(r.cmds))
	}
}

// TestLaunchTypedNameStillTakesAStartOfAName: a name that a person types with
// --model still fits by the start of the ID when one model fits.
func TestLaunchTypedNameStillTakesAStartOfAName(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.models = servedNameModels
	r.fake.instances = nil
	if err := r.launch("claude-code", "example-org-7"); err != nil {
		t.Fatal(err)
	}
	if len(r.fake.started) != 1 || r.fake.started[0].Model != "example-org-7b-q4" {
		t.Fatalf("starts = %+v, want one start with the ID example-org-7b-q4", r.fake.started)
	}
}

// TestLaunchUsesAReadyInstanceByAnyExactName: the short name and the display
// name of a ready model reach that instance, and start nothing.
func TestLaunchUsesAReadyInstanceByAnyExactName(t *testing.T) {
	for _, name := range []string{"coder", "example 7b"} {
		t.Run(name, func(t *testing.T) {
			r := newLaunchRig(t)
			r.fake.models[0].Alias = "coder"
			if err := r.launch("claude-code", name); err != nil {
				t.Fatal(err)
			}
			if len(r.fake.started) != 0 {
				t.Errorf("starts = %+v, want none: the model is ready", r.fake.started)
			}
			if len(r.cmds) != 1 {
				t.Fatalf("the tool ran %d times, want once", len(r.cmds))
			}
		})
	}
}

// TestLaunchStopsWhenTheModelListFails: a model list that cannot be read stops
// the launch before a start, a key and the tool.
func TestLaunchStopsWhenTheModelListFails(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.modelsErr = errors.New("example list failure")
	r.fake.instances = nil
	err := r.launch("claude-code", launchModel)
	if err == nil || !strings.Contains(err.Error(), "list the models") {
		t.Fatalf("launch error = %v, want the sentence about the list", err)
	}
	if code := exitCodeOf(err, &r.stderr); code != ExitError {
		t.Errorf("exit code = %d, want %d", code, ExitError)
	}
	if len(r.fake.started) != 0 || len(r.fake.created) != 0 || len(r.cmds) != 0 {
		t.Errorf("launch started %d models, made %d keys and ran %d tools", len(r.fake.started), len(r.fake.created), len(r.cmds))
	}
}
