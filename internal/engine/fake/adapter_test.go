package fake

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/enginetest"
	"github.com/bambash/spork/internal/version"
)

// testAdapter returns an adapter whose program is a path in a temporary
// folder. No test of this file starts the program.
func testAdapter(t *testing.T) (*Adapter, string) {
	t.Helper()
	program := filepath.Join(t.TempDir(), "spork-program")
	return New(AdapterOptions{Executable: program}), program
}

// wantCapabilities is what a build of the fake engine can do. The list is
// written out here, so a change of the flags shows as a change of this
// test.
func wantCapabilities() engine.Capabilities {
	return engine.Capabilities{
		Options:  []string{"context", "crash-after", "fail", "host", "key-file", "load-time", "max-lifetime", "model", "port", "speed", "thinking", "vision"},
		Features: []string{"failure-injection", "prompt-progress"},
		APIs: []engine.API{
			engine.APIAnthropicCountTokens, engine.APIAnthropicMessages,
			engine.APIOpenAIChat, engine.APIOpenAICompletions,
		},
	}
}

// contractServer returns a fake engine with the key of the contract test,
// at a time after its start.
func contractServer(t *testing.T, elapsed time.Duration, change func(c *Config)) *Server {
	t.Helper()
	srv, clock := newServer(t, func(c *Config) {
		c.Key = engine.NewSecret(enginetest.Key)
		c.ContextLength = 32768
		if change != nil {
			change(c)
		}
	})
	clock.Advance(elapsed)
	return srv
}

// page returns a handler that answers every request with a fixed text.
func page(status int, text string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, text)
	})
}

// The fake adapter passes the contract test that the adapters of the real
// engines reuse. The replies of the fixtures come from the fake engine
// itself.
func TestContract(t *testing.T) {
	adapter, _ := testAdapter(t)

	probeDir := filepath.Join(t.TempDir(), "copy")
	if err := WriteInstall(probeDir, Marker{Version: "1.2.3", Channel: "demo"}); err != nil {
		t.Fatal(err)
	}

	// One request gives the counters of the metrics fixture known values.
	const prompt = "count these four words"
	busy := contractServer(t, testLoad, nil)
	rec := call(t, busy, http.MethodPost, "/v1/chat/completions", chat(prompt, nil), "Authorization", "Bearer "+enginetest.Key)
	if rec.Code != http.StatusOK {
		t.Fatalf("the request for the metrics fixture: status %d", rec.Code)
	}
	promptTokens := int64(messageOverhead + 4)
	generated := int64(len(NewReply(prompt, 0).Tokens))

	enginetest.Run(t, adapter, enginetest.Fixtures{
		Installation: adapter.BuiltIn(),
		Capabilities: wantCapabilities(),
		Model:        DemoModels()[0].Ref,
		Options: engine.Options{
			"load-time": engine.Float(0.5),
			"speed":     engine.Float(80),
			"fail":      engine.String("none"),
		},
		Env:        map[string]string{"FAKE_ENGINE_NOTE": "a plain value"},
		RefusedEnv: refusedEnv(),
		ProbeDir:   probeDir,
		Ready: []enginetest.ReadyCase{
			{
				Name:    "the process has just started",
				Handler: contractServer(t, 0, nil),
				Want:    engine.Readiness{State: engine.StateStarting},
			},
			{
				Name:    "half of the load is done",
				Handler: contractServer(t, testLoad/10+(testLoad-testLoad/10)/2, nil),
				Want:    engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.5)},
			},
			{
				Name:    "the model is loaded",
				Handler: contractServer(t, testLoad, nil),
				Want:    engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0), ContextLength: 32768},
			},
			{
				Name:    "the load failed",
				Handler: contractServer(t, testLoad/2, func(c *Config) { c.Fail = FailLoad }),
				Want:    engine.Readiness{State: engine.StateFailed, Detail: loadFailureText},
			},
			{Name: "a reply that is not JSON", Handler: page(http.StatusOK, "<html>ready</html>"), WantErr: true},
			{Name: "a state that the adapter does not know", Handler: page(http.StatusOK, `{"status":"resting"}`), WantErr: true},
			{Name: "a progress above 1", Handler: page(http.StatusServiceUnavailable, `{"status":"loading","progress":7}`), WantErr: true},
		},
		Metrics: []enginetest.MetricsCase{
			{
				Name:    "an engine that has served one request",
				Handler: busy,
				Want: engine.Metrics{
					RequestsRunning:    engine.Known(int64(0)),
					RequestsWaiting:    engine.Known(int64(0)),
					RequestsTotal:      engine.Known(int64(1)),
					PromptTokens:       engine.Known(promptTokens),
					CachedPromptTokens: engine.Known(int64(0)),
					GeneratedTokens:    engine.Known(generated),
					PromptSeconds:      engine.Known(float64(promptTokens) / DefaultPromptSpeed),
					DecodeSeconds:      engine.Known(float64(generated-1) / 50),
					PromptSpeed:        engine.Known(DefaultPromptSpeed),
					DecodeSpeed:        engine.Known(50.0),
					KVCacheUse:         engine.Known(float64(promptTokens+generated) / 32768),
				},
			},
			{
				Name:    "an engine that has served nothing",
				Handler: contractServer(t, testLoad, nil),
				// The counters are real zeros. The speeds stay unknown,
				// because no timer has run.
				Want: engine.Metrics{
					RequestsRunning:    engine.Known(int64(0)),
					RequestsWaiting:    engine.Known(int64(0)),
					RequestsTotal:      engine.Known(int64(0)),
					PromptTokens:       engine.Known(int64(0)),
					CachedPromptTokens: engine.Known(int64(0)),
					GeneratedTokens:    engine.Known(int64(0)),
					PromptSeconds:      engine.Known(0.0),
					DecodeSeconds:      engine.Known(0.0),
					KVCacheUse:         engine.Known(0.0),
				},
			},
			{
				Name:    "a page with one number",
				Handler: page(http.StatusOK, "# TYPE fake:requests_running gauge\nfake:requests_running{model=\"m\"} 2\n"),
				Want:    engine.Metrics{RequestsRunning: engine.Known(int64(2))},
			},
			{
				// The numbers of the other lines are read. The number of the
				// skipped line stays unknown.
				Name:    "a page with a line that cannot be read",
				Handler: page(http.StatusOK, metricRunning+" 3\n"+metricRequests+" many\n"+metricWaiting+" 1\n"),
				Want: engine.Metrics{
					RequestsRunning: engine.Known(int64(3)),
					RequestsWaiting: engine.Known(int64(1)),
					SkippedLines:    1,
				},
			},
			{Name: "an engine that still loads", Handler: contractServer(t, 0, nil), WantErr: true},
			{
				Name:    "an engine with another key",
				Handler: contractServer(t, testLoad, func(c *Config) { c.Key = engine.NewSecret("another-key-that-is-not-real-0123") }),
				WantErr: true,
			},
			{Name: "a page that is not a metrics page", Handler: page(http.StatusOK, "<html>metrics</html>"), WantErr: true},
		},
		Exits: []enginetest.ExitCase{
			{Name: "a refused setting", Code: ExitRefused, Want: engine.ExitRefusedSetting},
			{Name: "a refused setting with a log that names memory", Code: ExitRefused, LogTail: "out of memory", Want: engine.ExitRefusedSetting},
			{Name: "a command line that cannot be read", Code: ExitUsage, Want: engine.ExitRefusedSetting},
			{Name: "a load that failed", Code: ExitFailed, LogTail: "level=ERROR msg=\"" + loadFailureText + "\"", Want: engine.ExitOutOfMemory},
			{Name: "a load that ran out of RAM", Code: ExitFailed, LogTail: "level=ERROR msg=\"" + ramFailureText + "\"", Want: engine.ExitOutOfMemory},
			{Name: "a crash", Code: ExitCrashed, LogTail: "fatal error: the pretend engine crashed", Want: engine.ExitCrash},
			{Name: "a port that is taken", Code: ExitFailed, LogTail: "listen tcp 127.0.0.1:49152: bind: address already in use", Want: engine.ExitPortInUse},
			{Name: "a failure with no reason", Code: ExitFailed, Want: engine.ExitUnknown},
			{Name: "a maximum lifetime that is over", Code: ExitExpired, Want: engine.ExitUnknown},
		},
	})
}

func TestIdentity(t *testing.T) {
	adapter, _ := testAdapter(t)
	if adapter.ID() != engine.Fake || adapter.Name() == "" || !slices.Equal(adapter.Formats(), []engine.Format{engine.FormatFake}) {
		t.Errorf("identity = %q, %q, %v", adapter.ID(), adapter.Name(), adapter.Formats())
	}
	var _ engine.Engine = adapter
}

func TestCapabilitiesAreTheFlagTableOfTheProcess(t *testing.T) {
	adapter, _ := testAdapter(t)
	caps, err := adapter.Capabilities(t.Context(), adapter.BuiltIn())
	if err != nil {
		t.Fatal(err)
	}
	want := wantCapabilities()
	if !slices.Equal(caps.Options, want.Options) || !slices.Equal(caps.Features, want.Features) || !slices.Equal(caps.APIs, want.APIs) {
		t.Errorf("capabilities = %+v\nwant           %+v", caps, want)
	}

	// The process takes every option that the adapter names.
	flags := flag.NewFlagSet(Command, flag.ContinueOnError)
	new(ProcessConfig).Bind(flags)
	for _, option := range caps.Options {
		if flags.Lookup(option) == nil {
			t.Errorf("the adapter names the option %q, and the process has no such flag", option)
		}
	}
	// A recipe can set every option that Spork does not set itself.
	settings := adapter.Schema(caps).Keys()
	for _, option := range caps.Options {
		managed := slices.Contains(adapter.ManagedKeys(), option)
		if managed == slices.Contains(settings, option) {
			t.Errorf("the option %q must be either a setting or a managed key", option)
		}
	}
	// The server speaks every API that the adapter names.
	srv, _ := readyServer(t, nil)
	for _, api := range caps.APIs {
		if _, handler := srv.route(api.Path()); handler == nil {
			t.Errorf("the adapter names the API %q, and the server has no route for it", api)
		}
	}

	if _, err := adapter.Capabilities(t.Context(), engine.Installation{Engine: engine.LlamaCpp}); !engine.HasCode(err, engine.CodeRequestInvalid) {
		t.Errorf("the installation of another engine: error = %v", err)
	}
}

func TestSchemaDefaultsAreTheDefaultsOfTheProcess(t *testing.T) {
	adapter, _ := testAdapter(t)
	schema := adapter.Schema(wantCapabilities())

	// The defaults of the process, read from an empty command line.
	flags := flag.NewFlagSet(Command, flag.ContinueOnError)
	var cfg ProcessConfig
	cfg.Bind(flags)
	if err := flags.Parse(nil); err != nil {
		t.Fatal(err)
	}
	want := engine.Options{
		"load-time":    engine.Float(cfg.LoadTime),
		"speed":        engine.Float(cfg.Speed),
		"fail":         engine.String(cfg.Fail),
		"crash-after":  engine.Float(cfg.CrashAfter),
		"max-lifetime": engine.Float(cfg.MaxLifetime),
		"thinking":     engine.Bool(cfg.Thinking),
	}
	// A process has no maximum lifetime unless it is given one.
	if cfg.MaxLifetime != 0 {
		t.Errorf("the default of the maximum lifetime is %v, want 0 for no limit", cfg.MaxLifetime)
	}
	got := schema.Defaults()
	if len(got) != len(want) {
		t.Errorf("defaults = %v, want %v", got, want)
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("the default of %q is %v in the schema and %v in the process", key, got[key], value)
		}
	}
	fail, _ := schema.Lookup("fail")
	for _, f := range Failures() {
		if !slices.Contains(fail.Choices, string(f)) {
			t.Errorf("the setting fail does not offer %q", f)
		}
	}
	if len(fail.Choices) != len(Failures()) {
		t.Errorf("the setting fail offers %v", fail.Choices)
	}
}

// launchRequest returns a request for the first demo model.
func launchRequest(t *testing.T, a *Adapter) engine.LaunchRequest {
	t.Helper()
	return engine.LaunchRequest{
		Installation: a.BuiltIn(),
		Capabilities: wantCapabilities(),
		Model:        DemoModels()[0].Ref,
		Options:      engine.Options{"load-time": engine.Float(0.5), "speed": engine.Float(80)},
		Env:          map[string]string{"FAKE_ENGINE_NOTE": "a plain value"},
		BaseEnv:      []string{"PATH=test-path", "SystemRoot=test-root", "HF_TOKEN=test-not-a-token"},
		Host:         "127.0.0.1",
		Port:         enginetest.Port,
		Key:          engine.NewSecret(testKey),
		InstanceDir:  filepath.Join(t.TempDir(), "instance"),
	}
}

func TestPlan(t *testing.T) {
	adapter, program := testAdapter(t)
	req := launchRequest(t, adapter)
	plan, err := adapter.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(req.InstanceDir, engine.KeyFileName)
	wantArgs := []string{
		"fake-engine",
		"--context", "32768", "--load-time", "0.5", "--speed", "80",
		"--model", "mirepoix-9b", "--key-file", keyPath, "--host", "127.0.0.1", "--port", "49152",
	}
	if plan.Executable != program || !slices.Equal(plan.Args, wantArgs) || plan.ManagedArgs != 8 {
		t.Errorf("plan = %s %q with %d managed arguments\nwant   %s %q with 8", plan.Executable, plan.Args, plan.ManagedArgs, program, wantArgs)
	}
	wantEnv := []string{"FAKE_ENGINE_NOTE=a plain value", "PATH=test-path", "SystemRoot=test-root"}
	if !slices.Equal(plan.Env, wantEnv) {
		t.Errorf("environment = %q, want %q", plan.Env, wantEnv)
	}
	if plan.Dir != req.InstanceDir || plan.KeyDelivery != engine.KeyByFile {
		t.Errorf("dir = %q, key delivery = %q", plan.Dir, plan.KeyDelivery)
	}
	// The key is the secret content of the file, so the file does not show
	// it when it is printed.
	if len(plan.Files) != 1 || plan.Files[0].Path != keyPath || plan.Files[0].Secret.Reveal() != testKey ||
		plan.Files[0].Content != "" || plan.Files[0].Mode != 0o600 {
		t.Errorf("the plan does not write exactly the key file with the mode 0600")
	}
	if len(plan.Secrets) != 1 || plan.Secrets[0].Reveal() != testKey {
		t.Error("the plan does not list exactly the key as a secret")
	}
	if plan.ReadyTimeout != 11*time.Second || plan.Stop != (engine.StopRule{Grace: 5 * time.Second}) {
		t.Errorf("ready timeout = %v, stop = %+v", plan.ReadyTimeout, plan.Stop)
	}
	shown := []string{
		plan.String(), fmt.Sprintf("%+v", plan), strings.Join(plan.Args, " "),
		fmt.Sprintf("%+v", plan.Files), fmt.Sprintf("%#v", plan.Files[0]), fmt.Sprintf("%v", plan.Secrets),
		strings.Join(plan.Env, " "),
	}
	for _, text := range shown {
		if strings.Contains(text, testKey) {
			t.Errorf("the plan shows the key: %s", text)
		}
	}
	if _, err := os.Stat(req.InstanceDir); !os.IsNotExist(err) {
		t.Error("Plan created the instance folder")
	}
}

// A plan that was written as JSON and read back holds no key. No engine can
// be started from it: its key file is not written.
func TestAPlanThatWasReadBackCannotBeStarted(t *testing.T) {
	adapter, _ := testAdapter(t)
	req := launchRequest(t, adapter)
	plan, err := adapter.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), testKey) {
		t.Fatal("the JSON of the plan holds the key")
	}
	var back engine.LaunchPlan
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("the JSON of the plan does not read back: %v", err)
	}
	if !slices.Equal(back.Args, plan.Args) || back.Stop != plan.Stop || back.ReadyTimeout != plan.ReadyTimeout {
		t.Error("the plan that was read back lost its arguments, its stop rule or its timeout")
	}
	if len(back.Files) != 1 || !back.Files[0].Secret.IsMasked() || back.Files[0].Secret.Reveal() != "" {
		t.Fatal("the key file of the plan that was read back does not hold a masked secret that reveals nothing")
	}

	// The plan that was read back, the masked copy, and a copy of each by
	// value are masked copies, and none of them starts.
	copied := back
	copies := map[string]engine.LaunchPlan{
		"the plan that was read back":           back,
		"a copy of the plan that was read back": copied,
		"the masked copy":                       engine.MaskSecrets(plan),
		"a list with the masked copy":           []engine.LaunchPlan{engine.MaskSecrets(plan)}[0],
	}
	for name, c := range copies {
		if !c.IsMasked() {
			t.Errorf("%s: IsMasked() = false, want true", name)
		}
		if err := c.WriteFiles(req.InstanceDir); engine.CodeOf(err) != engine.CodePlanInvalid || !strings.Contains(err.Error(), "masked copy") {
			t.Errorf("%s: WriteFiles gave %v, want the code %q and a message that names the masked copy", name, err, engine.CodePlanInvalid)
		}
		if _, err := os.Stat(req.InstanceDir); !os.IsNotExist(err) {
			t.Fatalf("%s: WriteFiles wrote into the instance folder for a masked copy", name)
		}
		if err := engine.CheckPlan(req, c); engine.CodeOf(err) != engine.CodePlanInvalid || !strings.Contains(err.Error(), "masked copy") {
			t.Errorf("%s: CheckPlan gave %v, want the code %q and a message that names the masked copy", name, err, engine.CodePlanInvalid)
		}
	}

	// The plan itself is no masked copy. It passes both checks, and it
	// writes the key file with the key in it.
	if plan.IsMasked() {
		t.Error("the plan of the adapter is a masked copy")
	}
	if err := engine.CheckPlan(req, plan); err != nil {
		t.Errorf("CheckPlan refused the plan itself: %v", err)
	}
	if err := plan.WriteFiles(req.InstanceDir); err != nil {
		t.Fatalf("WriteFiles of the plan itself: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(req.InstanceDir, engine.KeyFileName)); err != nil || string(got) != testKey {
		t.Errorf("the key file does not hold exactly the key (%v)", err)
	}
}

// The arguments of a plan are a command line that the engine process reads
// back to the values of the request.
func TestThePlanIsACommandLineOfTheProcess(t *testing.T) {
	adapter, _ := testAdapter(t)
	for _, model := range DemoModels() {
		req := launchRequest(t, adapter)
		req.Model = model.Ref
		req.Options["fail"] = engine.String("slow")
		req.Options["crash-after"] = engine.Float(2.5)
		req.Options["thinking"] = engine.Bool(true)
		plan, err := adapter.Plan(t.Context(), req)
		if err != nil {
			t.Fatalf("%s: %v", model.Title, err)
		}
		if err := engine.CheckPlan(req, plan); err != nil {
			t.Errorf("%s: %v", model.Title, err)
		}
		if plan.Args[0] != Command {
			t.Fatalf("%s: the first argument is %q, want the hidden command", model.Title, plan.Args[0])
		}
		flags := flag.NewFlagSet(Command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		var cfg ProcessConfig
		cfg.Bind(flags)
		if err := flags.Parse(plan.Args[1:]); err != nil || flags.NArg() != 0 {
			t.Fatalf("%s: the process cannot read the arguments of the plan: %v", model.Title, err)
		}
		want := ProcessConfig{
			Host: "127.0.0.1", Port: enginetest.Port, Model: model.Ref.Name,
			KeyFile:  filepath.Join(req.InstanceDir, engine.KeyFileName),
			LoadTime: 0.5, Speed: 80, Context: model.Ref.ContextLength,
			Fail: "slow", CrashAfter: 2.5, Vision: model.Ref.Vision, Thinking: true,
		}
		if cfg != want {
			t.Errorf("%s: the process reads %+v\nwant %+v", model.Title, cfg, want)
		}
	}
}

func TestPlanMaximumLifetime(t *testing.T) {
	program := filepath.Join(t.TempDir(), "spork-program")
	lifetimeOf := func(a *Adapter, change func(req *engine.LaunchRequest)) string {
		t.Helper()
		req := launchRequest(t, a)
		change(&req)
		plan, err := a.Plan(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.Index(plan.Args, "--max-lifetime")
		if i < 0 {
			return ""
		}
		if i >= len(plan.Args)-plan.ManagedArgs {
			t.Errorf("the maximum lifetime is among the managed arguments: %q", plan.Args)
		}
		// The process reads the argument back.
		flags := flag.NewFlagSet(Command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		var cfg ProcessConfig
		cfg.Bind(flags)
		if err := flags.Parse(plan.Args[1:]); err != nil {
			t.Fatalf("the process cannot read the arguments of the plan: %v", err)
		}
		if got := strconv.FormatFloat(cfg.MaxLifetime, 'f', -1, 64); got != plan.Args[i+1] {
			t.Errorf("the process reads the maximum lifetime %s from the argument %s", got, plan.Args[i+1])
		}
		return plan.Args[i+1]
	}
	plain := New(AdapterOptions{Executable: program})
	bounded := New(AdapterOptions{Executable: program, MaxLifetime: 90 * time.Second})
	none := func(*engine.LaunchRequest) {}
	ownLifetime := func(req *engine.LaunchRequest) { req.Options["max-lifetime"] = engine.Float(7.5) }

	// An engine has no maximum lifetime unless something asks for one.
	if got := lifetimeOf(plain, none); got != "" {
		t.Errorf("max-lifetime = %q, want no such argument", got)
	}
	if got := lifetimeOf(plain, ownLifetime); got != "7.5" {
		t.Errorf("max-lifetime = %q, want the one of the recipe", got)
	}
	// An adapter with a maximum lifetime gives it to every plan, and the
	// recipe still wins.
	if got := lifetimeOf(bounded, none); got != "90" {
		t.Errorf("max-lifetime = %q, want the one of the adapter", got)
	}
	if got := lifetimeOf(bounded, ownLifetime); got != "7.5" {
		t.Errorf("max-lifetime = %q, want the one of the recipe", got)
	}
	// The process takes a day at most, so the adapter gives no more.
	long := New(AdapterOptions{Executable: program, MaxLifetime: 72 * time.Hour})
	if got := lifetimeOf(long, none); got != strconv.Itoa(maxSeconds) {
		t.Errorf("max-lifetime = %q, want the longest time that the process takes", got)
	}
	// A build that does not have the option does not get it.
	old := func(req *engine.LaunchRequest) {
		req.Capabilities.Options = slices.DeleteFunc(slices.Clone(req.Capabilities.Options), func(o string) bool { return o == "max-lifetime" })
	}
	if got := lifetimeOf(bounded, old); got != "" {
		t.Errorf("max-lifetime = %q for a build without the option, want no such argument", got)
	}
}

func TestPlanContextLength(t *testing.T) {
	adapter, _ := testAdapter(t)
	contextOf := func(change func(req *engine.LaunchRequest)) string {
		t.Helper()
		req := launchRequest(t, adapter)
		change(&req)
		plan, err := adapter.Plan(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.Index(plan.Args, "--context")
		if i < 0 {
			return ""
		}
		if slices.Index(plan.Args[i+1:], "--context") >= 0 {
			t.Errorf("the plan sets the context twice: %q", plan.Args)
		}
		if i >= len(plan.Args)-plan.ManagedArgs {
			t.Errorf("the context is among the managed arguments: %q", plan.Args)
		}
		return plan.Args[i+1]
	}

	if got := contextOf(func(*engine.LaunchRequest) {}); got != "32768" {
		t.Errorf("context = %q, want the context length of the model", got)
	}
	if got := contextOf(func(req *engine.LaunchRequest) { req.Options["context"] = engine.Int(2048) }); got != "2048" {
		t.Errorf("context = %q, want the context length of the recipe", got)
	}
	// The engine uses its own default for a model with no known length.
	if got := contextOf(func(req *engine.LaunchRequest) { req.Model.ContextLength = 0 }); got != "" {
		t.Errorf("context = %q, want no context argument", got)
	}
}

func TestPlanRefusals(t *testing.T) {
	adapter, _ := testAdapter(t)
	tests := map[string]struct {
		change func(req *engine.LaunchRequest)
		code   engine.Code
	}{
		"a context below the limit": {func(req *engine.LaunchRequest) { req.Options["context"] = engine.Int(8) }, engine.CodeOptionValueInvalid},
		"a speed that is text":      {func(req *engine.LaunchRequest) { req.Options["speed"] = engine.String("fast") }, engine.CodeOptionValueInvalid},
		"an unknown failure":        {func(req *engine.LaunchRequest) { req.Options["fail"] = engine.String("explode") }, engine.CodeOptionValueInvalid},
		"a key on the command line": {func(req *engine.LaunchRequest) { req.Options["api-key"] = engine.String("a-key-on-the-command-line") }, engine.CodeOptionRefused},
		"a config file":             {func(req *engine.LaunchRequest) { req.Options["config"] = engine.String("engine.yaml") }, engine.CodeOptionRefused},
		"the vision switch":         {func(req *engine.LaunchRequest) { req.Options["vision"] = engine.Bool(true) }, engine.CodeOptionManaged},
		"the port":                  {func(req *engine.LaunchRequest) { req.Options["port"] = engine.Int(8080) }, engine.CodeOptionManaged},
		"a model with files of another engine": {func(req *engine.LaunchRequest) {
			req.Model.Format = engine.FormatGGUF
		}, engine.CodeFormatUnsupported},
		"a host on the network":               {func(req *engine.LaunchRequest) { req.Host = "192.0.2.7" }, engine.CodeRequestInvalid},
		"no key":                              {func(req *engine.LaunchRequest) { req.Key = engine.Secret{} }, engine.CodeRequestInvalid},
		"a masked key":                        {func(req *engine.LaunchRequest) { req.Key = engine.NewSecret(engine.Mask) }, engine.CodeRequestInvalid},
		"another spelling of a loopback host": {func(req *engine.LaunchRequest) { req.Host = "::ffff:127.0.0.1" }, engine.CodeRequestInvalid},
		"a negative maximum lifetime":         {func(req *engine.LaunchRequest) { req.Options["max-lifetime"] = engine.Float(-1) }, engine.CodeOptionValueInvalid},
		"a variable that stands for an option": {func(req *engine.LaunchRequest) {
			req.Env["FAKE_ARG_PORT"] = "9"
		}, engine.CodeEnvRefused},
		"a variable that stands for the key": {func(req *engine.LaunchRequest) {
			req.Env["fake_api_key"] = "another-key-that-is-not-real-0123"
		}, engine.CodeEnvRefused},
	}
	for name, tc := range tests {
		req := launchRequest(t, adapter)
		tc.change(&req)
		plan, err := adapter.Plan(t.Context(), req)
		if !engine.HasCode(err, tc.code) {
			t.Errorf("%s: error = %v, want the code %q", name, err, tc.code)
		}
		if plan.Executable != "" || len(plan.Args) != 0 || len(plan.Files) != 0 {
			t.Errorf("%s: the refusal came with a plan", name)
		}
	}
}

func TestReadyTimeoutFollowsTheLoadTime(t *testing.T) {
	tests := []struct {
		options engine.Options
		want    time.Duration
	}{
		{engine.Options{}, startTime + 4*time.Second},
		{engine.Options{"load-time": engine.Float(0)}, startTime},
		{engine.Options{"load-time": engine.Float(30)}, startTime + time.Minute},
		{engine.Options{"load-time": engine.Int(7)}, startTime + 14*time.Second},
		// A slow engine is a failure, so the timeout does not wait for it.
		{engine.Options{"load-time": engine.Float(30), "fail": engine.String("slow")}, startTime + time.Minute},
	}
	for _, tc := range tests {
		if got := readyTimeout(tc.options); got != tc.want {
			t.Errorf("readyTimeout(%v) = %v, want %v", tc.options, got, tc.want)
		}
	}
}

func TestDemoModels(t *testing.T) {
	want := []struct {
		title   string
		name    string
		context int
		vision  bool
	}{
		{"Mirepoix 9B", "mirepoix-9b", 32768, false},
		{"Brioche 27B", "brioche-27b", 131072, false},
		{"Garnish 2B Vision", "garnish-2b-vision", 16384, true},
	}
	models := DemoModels()
	if len(models) != len(want) {
		t.Fatalf("there are %d demo models, want %d", len(models), len(want))
	}
	ids := make(map[string]bool)
	for i, m := range models {
		w := want[i]
		if m.Title != w.title || m.Ref.Name != w.name || m.Ref.ContextLength != w.context || m.Ref.Vision != w.vision {
			t.Errorf("demo model %d = %+v, want %+v", i, m, w)
		}
		if m.Ref.Format != engine.FormatFake || m.Ref.Path != "" || len(m.Ref.Extra) != 0 {
			t.Errorf("%s has files or another format: %+v", m.Title, m.Ref)
		}
		if m.Ref.ID == "" || ids[m.Ref.ID] {
			t.Errorf("%s has the ID %q, which is empty or used twice", m.Title, m.Ref.ID)
		}
		ids[m.Ref.ID] = true
		if m.SizeBytes < 1<<30 {
			t.Errorf("%s has the size %d, want a size that looks like a model", m.Title, m.SizeBytes)
		}
	}
	if models[0].Ref.Name != DefaultModel {
		t.Errorf("the default model of the process is %q, and the first demo model is %q", DefaultModel, models[0].Ref.Name)
	}
	// A caller that changes its list does not change the next one.
	models[0].Ref.Name = "changed"
	if DemoModels()[0].Ref.Name != DefaultModel {
		t.Error("DemoModels returns a list that it shares with its callers")
	}
}

func TestBuiltIn(t *testing.T) {
	adapter, program := testAdapter(t)
	want := engine.Installation{
		Engine: engine.Fake, Version: version.Version, Root: filepath.Dir(program), Executable: program,
		Channel: ChannelBuiltIn, Health: engine.HealthOK,
	}
	if got := adapter.BuiltIn(); !sameInstallation(got, want) {
		t.Errorf("BuiltIn() = %+v\nwant        %+v", got, want)
	}

	// An adapter that is given no program uses the program that runs.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got := New(AdapterOptions{}).BuiltIn(); got.Executable != self || got.Health != engine.HealthOK {
		t.Errorf("BuiltIn() of an adapter with no program = %+v, want the program of the test", got)
	}
	// An adapter that cannot find a program says so.
	if got := (&Adapter{}).BuiltIn(); got.Health != engine.HealthBroken || len(got.Problems) != 1 || got.Problems[0].Code != problemProgramUnknown {
		t.Errorf("BuiltIn() with no program = %+v, want a broken installation that says why", got)
	}
}

func sameInstallation(a, b engine.Installation) bool {
	return a.Engine == b.Engine && a.Version == b.Version && a.Root == b.Root && a.Executable == b.Executable &&
		a.Managed == b.Managed && a.Channel == b.Channel && a.Health == b.Health && slices.Equal(a.Problems, b.Problems)
}

func TestProbe(t *testing.T) {
	adapter, program := testAdapter(t)
	problem := engine.Problem{Code: "library_missing", Message: "A library is missing. Install it again."}
	tests := []struct {
		name string
		// marker is the content of the marker file. A Marker is written as
		// JSON and a string as it is.
		marker       any
		wantVersion  string
		wantChannel  string
		wantHealth   engine.Health
		wantProblems []string
	}{
		{name: "a healthy copy", marker: Marker{Version: "1.2.3", Channel: "demo"}, wantVersion: "1.2.3", wantChannel: "demo", wantHealth: engine.HealthOK},
		{name: "a copy that says it is healthy", marker: Marker{Version: "1.2.3", Health: engine.HealthOK}, wantVersion: "1.2.3", wantHealth: engine.HealthOK},
		{
			name:   "a copy with a problem and no health",
			marker: Marker{Version: "1.2.3", Problems: []engine.Problem{problem}}, wantVersion: "1.2.3",
			wantHealth: engine.HealthDegraded, wantProblems: []string{"library_missing"},
		},
		{
			name:   "a healthy copy with a problem",
			marker: Marker{Version: "1.2.3", Health: engine.HealthOK, Problems: []engine.Problem{problem}}, wantVersion: "1.2.3",
			wantHealth: engine.HealthDegraded, wantProblems: []string{"library_missing"},
		},
		{
			name:   "a broken copy",
			marker: Marker{Version: "1.2.3", Health: engine.HealthBroken, Problems: []engine.Problem{problem}}, wantVersion: "1.2.3",
			wantHealth: engine.HealthBroken, wantProblems: []string{"library_missing"},
		},
		{
			name:   "a broken copy that names no problem",
			marker: Marker{Version: "1.2.3", Health: engine.HealthBroken}, wantVersion: "1.2.3",
			wantHealth: engine.HealthBroken, wantProblems: []string{problemUnnamed},
		},
		{
			name:   "a problem with no code and no message",
			marker: Marker{Version: "1.2.3", Problems: []engine.Problem{{}}}, wantVersion: "1.2.3",
			wantHealth: engine.HealthDegraded, wantProblems: []string{problemUnnamed},
		},
		{
			name:   "a health that Spork does not know",
			marker: `{"version":"1.2.3","health":"sleepy"}`, wantVersion: "1.2.3",
			wantHealth: engine.HealthBroken, wantProblems: []string{problemMarkerInvalid},
		},
		{name: "no version", marker: Marker{Channel: "demo"}, wantChannel: "demo", wantHealth: engine.HealthBroken, wantProblems: []string{problemVersionMissing}},
		{name: "a marker that is not JSON", marker: "not json", wantHealth: engine.HealthBroken, wantProblems: []string{problemMarkerInvalid}},
		{name: "an empty marker", marker: "", wantHealth: engine.HealthBroken, wantProblems: []string{problemMarkerInvalid}},
		{
			name:       "a marker that is too long",
			marker:     `{"version":"` + strings.Repeat("9", maxMarkerBytes) + `"}`,
			wantHealth: engine.HealthBroken, wantProblems: []string{problemMarkerUnreadable},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "copy")
			switch m := tc.marker.(type) {
			case Marker:
				if err := WriteInstall(dir, m); err != nil {
					t.Fatal(err)
				}
			case string:
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, MarkerName), []byte(m), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			inst, err := adapter.Probe(t.Context(), dir)
			if err != nil {
				t.Fatalf("Probe: %v", err)
			}
			codes := make([]string, len(inst.Problems))
			for i, p := range inst.Problems {
				codes[i] = p.Code
				if strings.TrimSpace(p.Message) == "" {
					t.Errorf("the problem %q has no message", p.Code)
				}
			}
			if inst.Engine != engine.Fake || inst.Root != dir || inst.Executable != program || inst.Managed {
				t.Errorf("installation = %+v", inst)
			}
			if inst.Version != tc.wantVersion || inst.Channel != tc.wantChannel || inst.Health != tc.wantHealth || !slices.Equal(codes, tc.wantProblems) {
				t.Errorf("version %q, channel %q, health %q, problems %v\nwant version %q, channel %q, health %q, problems %v",
					inst.Version, inst.Channel, inst.Health, codes, tc.wantVersion, tc.wantChannel, tc.wantHealth, tc.wantProblems)
			}
		})
	}
}

func TestProbeRefusesAFolderWithNoCopy(t *testing.T) {
	adapter, _ := testAdapter(t)
	empty := t.TempDir()
	// A folder is not a marker file.
	odd := t.TempDir()
	if err := os.Mkdir(filepath.Join(odd, MarkerName), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"an empty folder":              empty,
		"a folder that does not exist": filepath.Join(empty, "missing"),
		"a file":                       writeKeyFile(t, "not a folder"),
	} {
		inst, err := adapter.Probe(t.Context(), dir)
		if !engine.HasCode(err, engine.CodeNotAnInstall) {
			t.Errorf("%s: error = %v, want the code %q", name, err, engine.CodeNotAnInstall)
		}
		if inst.Engine != "" || inst.Root != "" {
			t.Errorf("%s: the refusal came with an installation", name)
		}
	}
	// The marker is there and cannot be read as a file: the copy is broken.
	inst, err := adapter.Probe(t.Context(), odd)
	if err != nil || inst.Health != engine.HealthBroken {
		t.Errorf("a marker that is a folder: %+v, %v; want a broken copy", inst, err)
	}
}

func TestWriteInstall(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deep", "copy")
	marker := Marker{Version: "2.0.0", Channel: "demo", Health: engine.HealthDegraded,
		Problems: []engine.Problem{{Code: "old_build", Message: "This build is old. Update it."}}}
	if err := WriteInstall(dir, marker); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, MarkerName))
	if err != nil || info.IsDir() || info.Mode()&fs.ModeType != 0 {
		t.Fatalf("the marker file: %v, %v", info, err)
	}
	adapter, _ := testAdapter(t)
	inst, err := adapter.Probe(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Version != "2.0.0" || inst.Health != engine.HealthDegraded || len(inst.Problems) != 1 || inst.Problems[0] != marker.Problems[0] {
		t.Errorf("Probe reads %+v back from the marker %+v", inst, marker)
	}
}

// The acceptance of the fake engine: readiness moves from not ready to
// ready, read by the adapter over HTTP.
func TestReadinessMovesFromNotReadyToReady(t *testing.T) {
	srv, clock := newServer(t, nil)
	ts := listen(t, srv)
	adapter := New(AdapterOptions{Executable: t.TempDir(), HTTP: ts.Client()})
	ep := engine.Endpoint{BaseURL: ts.URL, Key: engine.NewSecret(testKey)}

	steps := []struct {
		advance time.Duration
		want    engine.Readiness
	}{
		{0, engine.Readiness{State: engine.StateStarting}},
		{testLoad / 10, engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.0)}},
		{(testLoad - testLoad/10) / 2, engine.Readiness{State: engine.StateLoading, Progress: engine.Known(0.5)}},
		{(testLoad - testLoad/10) / 2, engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0), ContextLength: 4096}},
	}
	for i, step := range steps {
		clock.Advance(step.advance)
		got, err := adapter.Ready(t.Context(), ep)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got != step.want {
			t.Errorf("step %d: readiness = %+v, want %+v", i, got, step.want)
		}
	}

	// A caller with no key can still ask: the health route needs none.
	ep.Key = engine.Secret{}
	if got, err := adapter.Ready(t.Context(), ep); err != nil || got.State != engine.StateReady {
		t.Errorf("Ready with no key = %+v, %v", got, err)
	}
}

func TestReadyKeepsTheReasonOfAFailureShort(t *testing.T) {
	long := strings.Repeat("x", 5000)
	handler := page(http.StatusInternalServerError, `{"status":"failed","error":"line one\nline two\t`+long+`"}`)
	ts := httptest.NewServer(handler)
	defer ts.Close()
	adapter := New(AdapterOptions{Executable: t.TempDir(), HTTP: ts.Client()})

	got, err := adapter.Ready(t.Context(), engine.Endpoint{BaseURL: ts.URL, Key: engine.NewSecret(testKey)})
	if err != nil || got.State != engine.StateFailed {
		t.Fatalf("Ready = %+v, %v", got, err)
	}
	if len([]rune(got.Detail)) != maxDetailRunes || strings.ContainsAny(got.Detail, "\n\t") || !strings.HasPrefix(got.Detail, "line one line two") {
		t.Errorf("detail = %q", got.Detail)
	}
}

func TestClassifyExit(t *testing.T) {
	adapter, _ := testAdapter(t)
	tests := []struct {
		code int
		log  string
		want engine.ExitClass
	}{
		{ExitOK, "", engine.ExitClean},
		{ExitOK, "out of memory", engine.ExitClean},
		{ExitRefused, "", engine.ExitRefusedSetting},
		{ExitUsage, "flag provided but not defined", engine.ExitRefusedSetting},
		{ExitFailed, loadFailureText, engine.ExitOutOfMemory},
		{ExitFailed, ramFailureText, engine.ExitOutOfMemory},
		{ExitOK, ramFailureText, engine.ExitClean},
		{ExitFailed, "bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.", engine.ExitPortInUse},
		{ExitFailed, "", engine.ExitUnknown},
		{ExitCrashed, "", engine.ExitCrash},
		{ExitExpired, "level=WARN msg=\"the maximum lifetime is over: the engine ends by itself\"", engine.ExitUnknown},
	}
	for _, tc := range tests {
		if got := adapter.ClassifyExit(tc.code, tc.log); got != tc.want {
			t.Errorf("ClassifyExit(%s, %q) = %q, want %q", strconv.Itoa(tc.code), tc.log, got, tc.want)
		}
	}
}

// The fake engine reports the thinking switch of a ready model, and nothing
// while the model loads. The check goes over the network here, so the test
// uses a real listener on loopback.
func TestReadyReportsTheThinkingSwitch(t *testing.T) {
	tests := []struct {
		name     string
		thinking bool
		ready    bool
		want     bool
	}{
		{"a model that thinks has the switch", true, true, true},
		{"a model that does not think has no switch", false, true, false},
		{"a loading model is not checked", true, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, clock := newServer(t, func(c *Config) { c.Thinking = tc.thinking })
			if tc.ready {
				clock.Advance(srv.load)
			}
			// The listener counts the requests to the template route. A model
			// that loads must get none.
			var templates atomic.Int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == pathTemplate {
					templates.Add(1)
				}
				srv.ServeHTTP(w, r)
			}))
			t.Cleanup(ts.Close)
			ep := engine.NewEndpoint("127.0.0.1", portOf(t, ts), engine.NewSecret(testKey))
			got, err := New(AdapterOptions{}).Ready(t.Context(), ep)
			if err != nil {
				t.Fatal(err)
			}
			wantState := engine.StateStarting
			if tc.ready {
				wantState = engine.StateReady
			}
			if got.State != wantState || got.ThinkingOff != tc.want {
				t.Errorf("readiness = %+v, want state %s and ThinkingOff %v", got, wantState, tc.want)
			}
			if !tc.ready && templates.Load() != 0 {
				t.Errorf("the check sent %d requests to the template route while the model loads, want none", templates.Load())
			}
		})
	}
}

// portOf returns the port of a test server.
func portOf(t *testing.T, ts *httptest.Server) int {
	t.Helper()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestStopFails: only the failures that the demo reports as a failed stop
// make StopFails true.
func TestStopFails(t *testing.T) {
	for _, f := range Failures() {
		want := f == FailStop || f == FailLoadStop
		if got := StopFails([]string{Command, "--" + optFail, string(f)}); got != want {
			t.Errorf("StopFails with --fail %q = %v, want %v", f, got, want)
		}
	}
	if StopFails([]string{Command, "--" + optModel, "demo"}) {
		t.Error("StopFails with no failure = true, want false")
	}
	if StopFails([]string{Command, "--" + optFail}) {
		t.Error("StopFails with the flag as the last argument = true, want false")
	}
}
