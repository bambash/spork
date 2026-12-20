package enginetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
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
)

// stub is a small and correct adapter. With a defect it breaks one rule, so
// the tests can show that each rule finds the adapter that breaks it.
type stub struct {
	defect string
	// keyByEnv makes the adapter deliver the key in the environment. Both
	// ways of delivery are correct.
	keyByEnv bool
	client   *http.Client
	shared   []string
	counter  atomic.Int64
}

func newStub(defect string) *stub {
	return &stub{
		defect: defect,
		client: &http.Client{Timeout: 5 * time.Second},
		shared: []string{"host", "port", "model", "api-key-file"},
	}
}

func (s *stub) ID() engine.ID {
	if s.defect == "id-with-blank" {
		return "Stub Engine"
	}
	return "stub"
}

func (s *stub) Name() string { return "Stub engine" }

func (s *stub) Formats() []engine.Format { return []engine.Format{engine.FormatGGUF} }

func (s *stub) ManagedKeys() []string {
	switch s.defect {
	case "keys-shared":
		return s.shared
	case "keys-with-dashes":
		return []string{"--host", "--port"}
	}
	return []string{"host", "port", "model", "api-key-file"}
}

func (s *stub) RefusedKeys() []string {
	if s.defect == "keys-overlap" {
		return []string{"api-key", "config", "port"}
	}
	return []string{"api-key", "config"}
}

func (s *stub) Schema(caps engine.Capabilities) engine.Schema {
	all := []engine.Setting{
		{Key: "ctx-size", Type: engine.TypeInt, Group: engine.GroupSimple, Help: "How much text the model reads at once.", Default: engine.Int(4096), Min: engine.Known(256.0), Unit: "tokens"},
		{Key: "threads", Type: engine.TypeInt, Group: engine.GroupAdvanced, Help: "How many processor threads the engine uses.", Min: engine.Known(1.0)},
		// A switch that the engine has off by default.
		{Key: "flash-attn", Type: engine.TypeBool, Group: engine.GroupAdvanced, Help: "Use the faster attention code."},
		// A switch that the engine has on by default, with an option that
		// turns it off.
		{Key: "mmap", Type: engine.TypeBool, Group: engine.GroupAdvanced, Help: "Map the model file into memory.", Default: engine.Bool(true), Off: "no-mmap"},
		// A switch that the engine has on by default and cannot turn off.
		{Key: "warmup", Type: engine.TypeBool, Group: engine.GroupAdvanced, Help: "Run the model once before the first request.", Default: engine.Bool(true)},
	}
	switch s.defect {
	case "schema-offers-managed":
		all = append(all, engine.Setting{Key: "port", Type: engine.TypeInt, Group: engine.GroupAdvanced, Help: "The port."})
	case "schema-bad-default":
		all[0].Default = engine.Int(1)
	case "schema-no-help":
		all[1].Help = ""
	case "schema-ignores-capabilities":
		return engine.Schema{Settings: all}
	case "schema-off-not-accepted":
		all[3].Off = "disable-mmap"
	case "schema-off-managed":
		all[3].Off = "port"
	case "schema-off-refused":
		all[3].Off = "config"
	case "schema-off-with-dashes":
		all[3].Off = "--no-mmap"
	case "schema-off-on-a-number":
		all[1].Off = "no-mmap"
	case "schema-off-is-a-setting":
		all[3].Off = "flash-attn"
	case "schema-off-twice":
		all[2].Off = "no-mmap"
	}
	var out []engine.Setting
	for _, st := range all {
		if caps.HasOption(st.Key) {
			out = append(out, st)
		}
	}
	return engine.Schema{Settings: out}
}

func (s *stub) Probe(_ context.Context, dir string) (engine.Installation, error) {
	exe := filepath.Join(dir, "stub-server")
	if _, err := os.Stat(exe); err != nil && s.defect != "probe-accepts-anything" {
		if s.defect == "probe-no-code" {
			return engine.Installation{}, errors.New("no stub engine here")
		}
		return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "", "the folder holds no stub-server program")
	}
	inst := engine.Installation{Engine: s.ID(), Version: "1.0.0", Root: dir, Executable: exe, Health: engine.HealthOK}
	if s.defect == "probe-broken-without-problem" {
		inst.Health = engine.HealthBroken
	}
	return inst, nil
}

func stubOptions() []string {
	return []string{
		"threads", "ctx-size", "flash-attn", "mmap", "no-mmap", "warmup", "alias",
		"host", "port", "model", "api-key", "api-key-file", "config",
	}
}

func (s *stub) Capabilities(context.Context, engine.Installation) (engine.Capabilities, error) {
	apis := []engine.API{engine.APIOpenAIChat, engine.APIOpenAICompletions}
	if s.defect == "capabilities-unsorted" {
		return engine.Capabilities{Options: stubOptions(), Features: []string{"metrics"}, APIs: apis}, nil
	}
	return engine.NewCapabilities(stubOptions(), []string{"metrics"}, apis), nil
}

// checkRequest is the shared check. A defect makes it let one kind of
// problem through. A defect for a part of the request matches the code as
// well, so that the option with the same name stays refused.
func (s *stub) checkRequest(req engine.LaunchRequest) error {
	if s.defect == "accepts-a-switch-with-its-off-option" {
		// The adapter checks the two options one at a time, so it does not
		// see that they stand together.
		alone := req
		alone.Options = maps.Clone(req.Options)
		for _, st := range s.Schema(req.Capabilities).Settings {
			if _, set := req.Options[st.Key]; set && st.Off != "" {
				delete(alone.Options, st.Off)
			}
		}
		return engine.CheckRequest(s, alone)
	}
	err := engine.CheckRequest(s, req)
	part := func(key string) func(e *engine.Error) bool {
		return func(e *engine.Error) bool { return e.Code == engine.CodeRequestInvalid && e.Key == key }
	}
	ignore := map[string]func(e *engine.Error) bool{
		"accepts-managed":          func(e *engine.Error) bool { return e.Code == engine.CodeOptionManaged },
		"accepts-refused":          func(e *engine.Error) bool { return e.Code == engine.CodeOptionRefused },
		"accepts-unknown":          func(e *engine.Error) bool { return e.Code == engine.CodeOptionUnknown },
		"accepts-unsafe-key":       func(e *engine.Error) bool { return e.Code == engine.CodeOptionKeyInvalid },
		"accepts-unsafe-value":     func(e *engine.Error) bool { return e.Code == engine.CodeOptionValueInvalid },
		"accepts-any-format":       func(e *engine.Error) bool { return e.Code == engine.CodeFormatUnsupported },
		"accepts-any-env":          func(e *engine.Error) bool { return e.Code == engine.CodeEnvInvalid },
		"accepts-any-host":         part("host"),
		"accepts-any-port":         part("port"),
		"accepts-any-installation": part("installation"),
		"accepts-any-key":          part("key"),
		// The adapter checks the text that the key reveals, and a masked key
		// reveals none.
		"accepts-a-masked-key": func(e *engine.Error) bool { return req.Key.IsMasked() && part("key")(e) },
	}[s.defect]
	if ignore == nil {
		return err
	}
	for _, e := range engine.Errors(err) {
		if !ignore(e) {
			return e
		}
	}
	return nil
}

func (s *stub) Plan(_ context.Context, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	if err := s.checkRequest(req); err != nil {
		return engine.LaunchPlan{}, err
	}
	key := req.Key.Reveal()
	// An adapter that delivers the key in the environment makes no key file.
	var keyFile engine.PlanFile
	if !s.keyByEnv {
		var err error
		if keyFile, err = engine.KeyFile(req.InstanceDir, req.Key); err != nil {
			return engine.LaunchPlan{}, err
		}
	}
	// The stub engine reads its options and its key from these variables as
	// well, so a recipe may not set them.
	spec := engine.EnvSpec{Extra: req.Env, Refuse: s.refusedEnv()}
	schema := s.Schema(req.Capabilities)
	head := []string{"serve", "--model", req.Model.Path}
	listener := []string{"--host", req.Host, "--port", strconv.Itoa(req.Port)}
	if s.defect == "plan-listener-glued" {
		listener = []string{"--listen", req.Host + ":" + strconv.Itoa(req.Port)}
	}
	plan := engine.LaunchPlan{
		Executable:   req.Installation.Executable,
		Dir:          req.Installation.Root,
		Files:        []engine.PlanFile{keyFile},
		KeyDelivery:  engine.KeyByFile,
		Secrets:      []engine.Secret{req.Key},
		ReadyTimeout: time.Minute,
		Stop:         engine.StopRule{Grace: 5 * time.Second},
	}
	managed := slices.Concat([]string{"--api-key-file", keyFile.Path}, listener)
	if s.keyByEnv {
		spec.Set = map[string]string{"STUB_API_KEY": key}
		plan.Files, plan.KeyDelivery, managed = nil, engine.KeyByEnv, listener
	}

	switch s.defect {
	case "plan-writes":
		if err := os.MkdirAll(req.InstanceDir, 0o700); err != nil {
			return engine.LaunchPlan{}, err
		}
	case "plan-counter":
		head = append(head, "--run", strconv.FormatInt(s.counter.Add(1), 10))
	case "plan-managed-follows-options":
		if _, ok := req.Options["threads"]; ok {
			managed = append(managed, "--parallel", "1")
		}
	case "plan-key-in-args":
		plan.Files, managed = nil, slices.Concat([]string{"--api-key", key}, listener)
	case "plan-key-twice":
		spec.Set = map[string]string{"STUB_API_KEY": key}
	case "plan-key-file-unused":
		managed = listener
	case "plan-key-printed-in-arguments":
		// The engine takes its key from the argument, and the print of a
		// secret is the mask. The key file is written and not read.
		managed = slices.Concat([]string{"--api-key", req.Key.String()}, managed)
	case "plan-key-file-open":
		plan.Files[0].Mode = 0o644
	case "plan-key-in-plain-content":
		plan.Files[0] = engine.PlanFile{Path: keyFile.Path, Content: key, Mode: 0o600}
	case "plan-key-printed":
		// The print of a secret is the mask and not the key.
		if s.keyByEnv {
			spec.Set = map[string]string{"STUB_API_KEY": req.Key.String()}
		} else {
			plan.Files[0] = engine.PlanFile{Path: keyFile.Path, Content: fmt.Sprint(req.Key), Mode: 0o600}
		}
	case "plan-no-secrets":
		plan.Secrets = nil
	case "plan-file-outside":
		plan.Files = append(plan.Files, engine.PlanFile{Path: filepath.Join(req.InstanceDir, "..", "stub.yaml"), Content: "threads: 1\n", Mode: 0o600})
	case "plan-relative-program":
		plan.Executable = "stub-server"
	case "plan-no-timeout":
		plan.ReadyTimeout = 0
	case "plan-env-drops-recipe", "accepts-any-env":
		spec.Extra = nil
	case "accepts-engine-variables":
		spec.Refuse = nil
	case "refuses-a-prefix-outside-the-fixtures":
		// The list of the adapter is wider than the list that its test gives
		// to the contract test.
		spec.Refuse = append(spec.Refuse, "P*")
	case "plan-negative-grace":
		plan.Stop.Grace = -time.Second
	}

	env, err := engine.BuildEnv(req.BaseEnv, spec)
	if err != nil {
		return engine.LaunchPlan{}, err
	}
	switch s.defect {
	case "plan-env-all":
		for _, entry := range req.BaseEnv {
			if !slices.Contains(env, entry) {
				env = append(env, entry)
			}
		}
	case "plan-env-none":
		env = []string{"STUB_LOG=quiet"}
	case "plan-env-drops-the-temp-folder":
		env = slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, "TEMP=") })
	case "plan-env-in-base-order":
		first, _, _ := strings.Cut(req.BaseEnv[0], "=")
		env = append(env, "STUB_FIRST="+first)
	case "plan-env-inherits-engine-variables":
		for _, entry := range req.BaseEnv {
			if strings.HasPrefix(entry, "STUB_") {
				env = append(env, entry)
			}
		}
		slices.Sort(env)
	case "accepts-any-env":
		for name, value := range req.Env {
			env = append(env, name+"="+value)
		}
	}
	plan.Env = env

	plan.Args, plan.ManagedArgs = engine.Args(head, req.Options, schema, managed), len(managed)
	switch s.defect {
	case "plan-switch-off-ignored":
		plan.Args = engine.Args(head, req.Options, engine.Schema{}, managed)
	case "plan-options-last":
		plan.Args = slices.Concat(head, managed, engine.OptionArgs(req.Options, schema))
	case "plan-changes-request":
		req.Options["threads"] = engine.Int(1)
	case "plan-masked-copy":
		// The adapter masks the plan itself, to keep the key out of a log.
		plan = engine.MaskSecrets(plan)
	case "plan-built-on-a-masked-copy":
		// The adapter keeps a masked copy as a pattern and writes every
		// field of the new plan into it. The fields are right, and the plan
		// is still a masked copy.
		filled := engine.MaskSecrets(plan)
		filled.Executable, filled.Args, filled.Env, filled.Dir = plan.Executable, plan.Args, plan.Env, plan.Dir
		filled.Files, filled.Secrets = plan.Files, plan.Secrets
		plan = filled
	case "plan-read-back":
		// The adapter keeps its plans as JSON and reads one back.
		data, err := json.Marshal(plan)
		if err != nil {
			return engine.LaunchPlan{}, err
		}
		var stored engine.LaunchPlan
		if err := json.Unmarshal(data, &stored); err != nil {
			return engine.LaunchPlan{}, err
		}
		plan = stored
	}

	if s.defect == "" {
		if err := engine.CheckPlan(req, plan); err != nil {
			return engine.LaunchPlan{}, err
		}
	}
	return plan, nil
}

func (s *stub) Ready(ctx context.Context, ep engine.Endpoint) (engine.Readiness, error) {
	if s.defect == "ready-always" {
		return engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0)}, nil
	}
	status, body, err := engine.Get(ctx, s.client, ep, "/health", 1<<16)
	if err != nil {
		if ctx.Err() != nil && s.defect != "ready-ignores-context" {
			return engine.Readiness{}, fmt.Errorf("ask the stub engine for its health: %w", ctx.Err())
		}
		if s.defect == "ready-error-when-down" {
			return engine.Readiness{}, err
		}
		return engine.Readiness{State: engine.StateStarting}, nil
	}
	switch status {
	case http.StatusOK:
		var reply struct {
			Context int `json:"context"`
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			return engine.Readiness{}, engine.NewError(engine.CodeEngineReply, "", "the health reply of the stub engine is not JSON")
		}
		progress := 1.0
		if s.defect == "ready-progress-out-of-range" {
			progress = 100
		}
		return engine.Readiness{State: engine.StateReady, Progress: engine.Known(progress), ContextLength: reply.Context}, nil
	case http.StatusServiceUnavailable:
		return engine.Readiness{State: engine.StateLoading}, nil
	default:
		return engine.Readiness{State: engine.StateFailed, Detail: "the stub engine says that the load failed"}, nil
	}
}

func (s *stub) Metrics(ctx context.Context, ep engine.Endpoint) (engine.Metrics, error) {
	if s.defect == "metrics-without-key" {
		ep.Key = engine.Secret{}
	}
	status, body, err := engine.Get(ctx, s.client, ep, "/metrics", 1<<20)
	if err != nil {
		if s.defect == "metrics-no-error" {
			return engine.Metrics{}, nil
		}
		return engine.Metrics{}, err
	}
	if status != http.StatusOK {
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "", "the stub engine answered the metrics request with the status %d", status)
	}
	samples, skipped, err := engine.ParsePrometheus(body)
	if err != nil {
		return engine.Metrics{}, err
	}
	if skipped > 0 && s.defect == "metrics-fails-on-a-bad-line" {
		return engine.Metrics{}, errors.New("the metrics page of the stub engine holds a line that is not a sample")
	}
	count := func(name string) engine.Opt[int64] {
		if v, ok := samples.Value(name); ok {
			return engine.Known(int64(v))
		}
		if s.defect == "metrics-zero-for-unknown" {
			return engine.Known(int64(0))
		}
		return engine.Opt[int64]{}
	}
	m := engine.Metrics{SkippedLines: skipped}
	m.RequestsRunning = count("stub:requests_running")
	m.RequestsTotal = count("stub:requests_total")
	m.GeneratedTokens = count("stub:generated_tokens_total")
	if v, ok := samples.Value("stub:decode_seconds_total"); ok {
		m.DecodeSeconds = engine.Known(v)
	}
	if tokens, ok := m.GeneratedTokens.Get(); ok {
		m.DecodeSpeed = engine.TokensPerSecond(tokens, m.RequestsTotal.Or(0), m.DecodeSeconds.Or(0))
	}
	return m, nil
}

func (s *stub) ClassifyExit(code int, logTail string) engine.ExitClass {
	switch {
	case s.defect == "exit-always-crash":
		return engine.ExitCrash
	case s.defect == "exit-own-class" && code == 78:
		return "config_error"
	case code == 78:
		return engine.ExitRefusedSetting
	}
	return engine.ClassifyExit(code, logTail)
}

// refusedEnv returns the variables that the adapter refuses in a recipe: the
// ones that the stub engine reads as options and as its key. The fixtures of
// the adapter name the same list.
func (s *stub) refusedEnv() []string {
	names := []string{"STUB_ARG_*", "STUB_API_KEY"}
	switch s.defect {
	case "refuses-a-system-variable":
		names = append(names, "temp")
	case "refuses-a-prefix-of-system-variables":
		names = append(names, "P*")
	}
	return names
}

func reply(status int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
}

func fixtures(t *testing.T) Fixtures {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "stub-engine")
	exe := filepath.Join(root, "stub-server")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	const fullPage = "stub:requests_running 1\nstub:requests_total 5\nstub:generated_tokens_total 405\nstub:decode_seconds_total 10\n"
	return Fixtures{
		Installation: engine.Installation{Engine: "stub", Version: "1.0.0", Root: root, Executable: exe, Health: engine.HealthOK},
		Capabilities: engine.NewCapabilities(stubOptions(), []string{"metrics"}, []engine.API{engine.APIOpenAIChat, engine.APIOpenAICompletions}),
		Model: engine.ModelRef{
			ID: "demo-mirepoix-9b", Name: "mirepoix-9b", Format: engine.FormatGGUF,
			Path: filepath.Join(dir, "models", "mirepoix-9b.gguf"), ContextLength: 32768,
		},
		Options:    engine.Options{"ctx-size": engine.Int(8192), "threads": engine.Int(4), "flash-attn": engine.Bool(true)},
		Env:        map[string]string{"STUB_LOG": "quiet"},
		RefusedEnv: newStub("").refusedEnv(),
		ProbeDir:   root,
		Ready: []ReadyCase{
			{Name: "ready", Handler: reply(http.StatusOK, `{"context":8192}`), Want: engine.Readiness{State: engine.StateReady, Progress: engine.Known(1.0), ContextLength: 8192}},
			{Name: "loading", Handler: reply(http.StatusServiceUnavailable, ""), Want: engine.Readiness{State: engine.StateLoading}},
			{Name: "failed", Handler: reply(http.StatusInternalServerError, ""), Want: engine.Readiness{State: engine.StateFailed}},
			{Name: "a reply that is not JSON", Handler: reply(http.StatusOK, "<html>"), WantErr: true},
		},
		Metrics: []MetricsCase{
			{Name: "every counter", Handler: RequireKey(reply(http.StatusOK, fullPage)), Want: engine.Metrics{
				RequestsRunning: engine.Known(int64(1)),
				RequestsTotal:   engine.Known(int64(5)),
				GeneratedTokens: engine.Known(int64(405)),
				DecodeSeconds:   engine.Known(10.0),
				DecodeSpeed:     engine.Known(40.0),
			}},
			{Name: "one counter", Handler: RequireKey(reply(http.StatusOK, "stub:requests_running 0\n")), Want: engine.Metrics{
				RequestsRunning: engine.Known(int64(0)),
			}},
			{Name: "a line that cannot be read", Handler: RequireKey(reply(http.StatusOK, "stub:requests_running 2\nstub:requests_total many\n")), Want: engine.Metrics{
				RequestsRunning: engine.Known(int64(2)),
				SkippedLines:    1,
			}},
			{Name: "a reply that is not a metrics page", Handler: reply(http.StatusOK, "<html>"), WantErr: true},
			{Name: "a refused request", Handler: reply(http.StatusUnauthorized, ""), WantErr: true},
		},
		Exits: []ExitCase{
			{Name: "refused setting", Code: 78, Want: engine.ExitRefusedSetting},
			{Name: "out of memory", Code: 1, LogTail: "CUDA error: out of memory", Want: engine.ExitOutOfMemory},
		},
	}
}

func TestRunPassesACorrectAdapter(t *testing.T) {
	Run(t, newStub(""), fixtures(t))
}

func TestRunPassesAnAdapterWithTheKeyInTheEnvironment(t *testing.T) {
	s := newStub("")
	s.keyByEnv = true
	Run(t, s, fixtures(t))
}

// broken returns the names of the rules that an adapter breaks, in the order
// of the contract. It logs what each rule found.
func broken(t *testing.T, e engine.Engine, fx Fixtures) []string {
	t.Helper()
	h := &harness{e: e, fx: fx, dir: t.TempDir()}
	var names []string
	for _, rl := range rules() {
		var r report
		rl.check(h, &r)
		if len(r.failures) > 0 {
			names = append(names, rl.name)
		}
		for _, failure := range r.failures {
			t.Logf("%s: %s", rl.name, failure)
		}
	}
	return names
}

// Each defect names every rule that it breaks, and the test compares the
// whole set. A rule that also failed for a defect of another kind would send
// the author of an adapter to the wrong place.
func TestEveryDefectBreaksItsRulesAndNoOther(t *testing.T) {
	defects := []struct {
		defect string
		// keyByEnv runs the defect in the adapter that delivers the key in
		// the environment.
		keyByEnv bool
		rules    []string
	}{
		{"id-with-blank", false, []string{"identity"}},

		// A rule that walks the keys of the adapter fails with the keys.
		{"keys-shared", false, []string{"keys"}},
		{"keys-with-dashes", false, []string{"keys", "refuses-managed-keys"}},
		{"keys-overlap", false, []string{"keys", "refuses-refused-keys"}},

		{"schema-offers-managed", false, []string{"schema"}},
		{"schema-bad-default", false, []string{"schema"}},
		{"schema-no-help", false, []string{"schema"}},
		{"schema-ignores-capabilities", false, []string{"schema"}},
		{"schema-off-not-accepted", false, []string{"schema"}},
		{"schema-off-managed", false, []string{"schema"}},
		{"schema-off-refused", false, []string{"schema"}},
		{"schema-off-with-dashes", false, []string{"schema"}},
		{"schema-off-on-a-number", false, []string{"schema"}},
		{"schema-off-is-a-setting", false, []string{"schema"}},
		{"schema-off-twice", false, []string{"schema"}},
		// BuildEnv lets no entry take a system variable away, so the plans of
		// such an adapter are sound. Only its list is too wide.
		{"refuses-a-system-variable", false, []string{"schema"}},
		{"refuses-a-prefix-of-system-variables", false, []string{"schema"}},
		{"refuses-a-prefix-of-system-variables", true, []string{"schema"}},
		// The fixtures do not name the prefix. Only what Plan refuses shows
		// it.
		{"refuses-a-prefix-outside-the-fixtures", false, []string{"schema"}},

		{"probe-accepts-anything", false, []string{"probe"}},
		{"probe-no-code", false, []string{"probe"}},
		{"probe-broken-without-problem", false, []string{"probe"}},
		{"capabilities-unsorted", false, []string{"capabilities"}},

		{"plan-writes", false, []string{"plan"}},
		{"plan-relative-program", false, []string{"plan"}},
		{"plan-no-timeout", false, []string{"plan"}},
		{"plan-negative-grace", false, []string{"plan"}},
		{"plan-listener-glued", false, []string{"plan"}},
		// The options stand where the managed arguments belong, so the rule
		// for the switches does not find them among the options either.
		{"plan-options-last", false, []string{"plan", "plan-managed-last", "plan-switches"}},
		{"plan-counter", false, []string{"plan-deterministic", "concurrent-use"}},
		{"plan-env-in-base-order", false, []string{"plan-deterministic"}},
		{"plan-changes-request", false, []string{"plan-leaves-request-alone"}},
		{"plan-managed-follows-options", false, []string{"plan-managed-last"}},
		{"plan-switch-off-ignored", false, []string{"plan-switches"}},
		{"accepts-a-switch-with-its-off-option", false, []string{"plan-switches"}},

		{"plan-key-in-args", false, []string{"plan", "plan-no-secret-in-arguments", "plan-key-delivery"}},
		{"plan-key-twice", false, []string{"plan", "plan-key-delivery"}},
		{"plan-key-file-unused", false, []string{"plan-key-delivery"}},
		{"plan-key-file-open", false, []string{"plan", "plan-key-delivery"}},
		// The key as the plain content of a file shows when the files are
		// taken out of the plan. Only that part of the rule finds it.
		{"plan-key-in-plain-content", false, []string{"plan", "plan-key-delivery", "plan-masked"}},
		// A key in a file is masked by its type. A key in the environment is
		// masked only when the plan lists it.
		{"plan-no-secrets", false, []string{"plan", "plan-key-delivery"}},
		{"plan-no-secrets", true, []string{"plan", "plan-key-delivery", "plan-masked"}},
		// A masked copy holds the mask in the place of the key. An engine
		// that was started from it would have a key that anyone can read in
		// the source code, or no key. WriteFiles refuses the copy, also the
		// one with the key in the environment, which has no file.
		{"plan-masked-copy", false, []string{"plan", "plan-key-delivery", "plan-masked", "plan-files"}},
		{"plan-masked-copy", true, []string{"plan", "plan-key-delivery", "plan-masked", "plan-files"}},
		{"plan-read-back", false, []string{"plan", "plan-key-delivery", "plan-masked", "plan-files"}},
		{"plan-read-back", true, []string{"plan", "plan-key-delivery", "plan-masked", "plan-files"}},
		// Every field of the plan is right, so only the mark of the masked
		// copy shows the defect: no rule about a field of the plan fails.
		{"plan-built-on-a-masked-copy", false, []string{"plan", "plan-masked", "plan-files"}},
		{"plan-built-on-a-masked-copy", true, []string{"plan", "plan-masked", "plan-files"}},
		// The print of a secret is the mask, so an adapter that writes the
		// print in the place of the key delivers the mask.
		{"plan-key-printed", false, []string{"plan", "plan-key-delivery", "plan-masked", "plan-files"}},
		{"plan-key-printed", true, []string{"plan", "plan-key-delivery", "plan-masked"}},
		// The key itself is in no argument and is in its file, so only the
		// search for the mask finds this plan.
		{"plan-key-printed-in-arguments", false, []string{"plan-masked"}},

		// The base environment comes in its own order, so the plan changes
		// with that order as well.
		{"plan-env-all", false, []string{"plan-deterministic", "plan-environment"}},
		{"plan-env-none", false, []string{"plan-environment"}},
		{"plan-env-drops-the-temp-folder", false, []string{"plan-environment"}},
		// An adapter that drops the variables of the recipe refuses none.
		{"plan-env-drops-recipe", false, []string{"plan-environment", "refuses-environment", "refuses-engine-variables"}},
		{"plan-env-inherits-engine-variables", false, []string{"plan-environment"}},
		{"plan-file-outside", false, []string{"plan", "plan-files"}},

		{"accepts-managed", false, []string{"refuses-managed-keys"}},
		{"accepts-refused", false, []string{"refuses-refused-keys"}},
		{"accepts-unknown", false, []string{"refuses-unknown-key"}},
		{"accepts-unsafe-key", false, []string{"refuses-unsafe-keys"}},
		// A "false" that cannot be written is a refused value as well.
		{"accepts-unsafe-value", false, []string{"plan-switches", "refuses-unsafe-values"}},
		{"accepts-any-host", false, []string{"refuses-host"}},
		{"accepts-any-port", false, []string{"refuses-port"}},
		{"accepts-any-format", false, []string{"refuses-format"}},
		{"accepts-any-installation", false, []string{"refuses-installation"}},
		// KeyFile applies the test of CheckRequest to the key. Only an
		// adapter that makes no key file can accept a bad key.
		{"accepts-any-key", true, []string{"refuses-key"}},
		// The adapter refuses a request with no key and every bad key, and
		// takes a masked key.
		{"accepts-a-masked-key", true, []string{"refuses-key"}},
		{"accepts-any-env", false, []string{"refuses-environment", "refuses-engine-variables"}},
		{"accepts-engine-variables", false, []string{"refuses-engine-variables"}},
		{"accepts-engine-variables", true, []string{"refuses-engine-variables"}},

		{"ready-always", false, []string{"ready"}},
		{"ready-error-when-down", false, []string{"ready"}},
		{"ready-ignores-context", false, []string{"ready"}},
		{"ready-progress-out-of-range", false, []string{"ready"}},
		{"metrics-zero-for-unknown", false, []string{"metrics"}},
		{"metrics-no-error", false, []string{"metrics"}},
		{"metrics-without-key", false, []string{"metrics"}},
		{"metrics-fails-on-a-bad-line", false, []string{"metrics"}},
		{"exit-always-crash", false, []string{"exit"}},
		{"exit-own-class", false, []string{"exit"}},
	}
	covered := make(map[string]bool)
	seen := make(map[string]bool)
	for _, d := range defects {
		name := d.defect
		if d.keyByEnv {
			name += "/key-in-the-environment"
		}
		if seen[name] {
			t.Errorf("the defect %q is in the table twice", name)
		}
		seen[name] = true
		if len(d.rules) == 0 {
			t.Errorf("the defect %q names no rule", name)
		}
		for _, rl := range d.rules {
			covered[rl] = true
		}
		t.Run(name, func(t *testing.T) {
			s := newStub(d.defect)
			s.keyByEnv = d.keyByEnv
			fx := fixtures(t)
			// The installation belongs to the adapter, whatever the defect
			// does to its ID. The fixtures name what the adapter refuses.
			fx.Installation.Engine = s.ID()
			fx.RefusedEnv = s.refusedEnv()
			if got := broken(t, s, fx); !slices.Equal(got, d.rules) {
				t.Errorf("the defect breaks the rules %q, want exactly %q", got, d.rules)
			}
		})
	}
	for _, name := range Rules() {
		if !covered[name] {
			t.Errorf("no defect shows that the rule %q can fail", name)
		}
	}
}

func TestACorrectAdapterBreaksNoRule(t *testing.T) {
	// Run reports through the test. This test reads the reports, so a rule
	// that fails for a correct adapter shows with its text.
	for _, byEnv := range []bool{false, true} {
		s := newStub("")
		s.keyByEnv = byEnv
		h := &harness{e: s, fx: fixtures(t), dir: t.TempDir()}
		if problems := h.checkFixtures(); len(problems) > 0 {
			t.Fatalf("the fixtures are not usable: %v", problems)
		}
		for _, rl := range rules() {
			var r report
			rl.check(h, &r)
			for _, failure := range r.failures {
				t.Errorf("key in the environment %v, rule %q: %s", byEnv, rl.name, failure)
			}
		}
	}
}

func TestRulesHaveUniqueNames(t *testing.T) {
	seen := make(map[string]bool)
	for _, name := range Rules() {
		if seen[name] {
			t.Errorf("the rule name %q is used twice", name)
		}
		seen[name] = true
	}
	if len(seen) == 0 {
		t.Error("there are no rules")
	}
}

func TestFixturesAreChecked(t *testing.T) {
	tests := map[string]func(fx *Fixtures){
		"installation of another engine": func(fx *Fixtures) { fx.Installation.Engine = "other" },
		"program by a relative path":     func(fx *Fixtures) { fx.Installation.Executable = "stub-server" },
		"format that is not served":      func(fx *Fixtures) { fx.Model.Format = engine.FormatSafetensors },
		"no options":                     func(fx *Fixtures) { fx.Options = nil },
		"no readiness case":              func(fx *Fixtures) { fx.Ready = nil },
		"no case that is not ready":      func(fx *Fixtures) { fx.Ready = fx.Ready[:1] },
		"no case that is ready":          func(fx *Fixtures) { fx.Ready = fx.Ready[1:] },
		"readiness case with no handler": func(fx *Fixtures) { fx.Ready[0].Handler = nil },
		"no metrics case":                func(fx *Fixtures) { fx.Metrics = nil },
		"metrics case with no handler":   func(fx *Fixtures) { fx.Metrics[0].Handler = nil },
		"no refused variable":            func(fx *Fixtures) { fx.RefusedEnv = nil },
		"refused variable with a blank":  func(fx *Fixtures) { fx.RefusedEnv = []string{"STUB ARG"} },
		"refused variable with no name":  func(fx *Fixtures) { fx.RefusedEnv = []string{""} },
		"prefix with no character":       func(fx *Fixtures) { fx.RefusedEnv = []string{"*"} },
		"pattern with a star inside":     func(fx *Fixtures) { fx.RefusedEnv = []string{"STUB_*_KEY"} },
		"option value with the mask":     func(fx *Fixtures) { fx.Options["alias"] = engine.String("a " + engine.Mask + " b") },
		"variable with the mask":         func(fx *Fixtures) { fx.Env["STUB_LOG"] = engine.Mask },
		"model path with the mask":       func(fx *Fixtures) { fx.Model.Path = filepath.Join(filepath.Dir(fx.Model.Path), engine.Mask+".gguf") },
		"model ID with the mask":         func(fx *Fixtures) { fx.Model.ID = "demo-" + engine.Mask },
		"channel with the mask":          func(fx *Fixtures) { fx.Installation.Channel = engine.Mask },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			fx := fixtures(t)
			change(&fx)
			h := &harness{e: newStub(""), fx: fx, dir: t.TempDir()}
			if len(h.checkFixtures()) == 0 {
				t.Error("the fixtures were accepted")
			}
		})
	}
	h := &harness{e: newStub(""), fx: fixtures(t), dir: t.TempDir()}
	if problems := h.checkFixtures(); len(problems) != 0 {
		t.Errorf("good fixtures were refused: %v", problems)
	}
}

func TestSystemVariable(t *testing.T) {
	tests := []struct {
		entry string
		want  bool
	}{
		{"TEMP", true},
		{"temp", true},
		{"Path", true},
		{"P*", true},
		{"p*", true},
		{"PATH*", true},
		{"SYSTEM*", true},
		{"LC_*", true},
		{"HOME*", true},

		{"STUB_ARG_*", false},
		{"STUB_API_KEY", false},
		{"LLAMA_ARG_*", false},
		{"LLAMA_API_KEY", false},
		{"VLLM_API_KEY", false},
		{"HF_*", false},
		// A name that only starts like a system variable is another variable.
		{"PATHS", false},
		{"TEMPLATE", false},
		{"TEMPLATE_*", false},
	}
	for _, tt := range tests {
		name, ok := systemVariable(tt.entry)
		if ok != tt.want {
			t.Errorf("systemVariable(%q) = %q, %v, want %v", tt.entry, name, ok, tt.want)
			continue
		}
		if !ok {
			continue
		}
		// The name it returns is a system variable that the entry matches.
		upper := strings.ToUpper(tt.entry)
		prefix, isPrefix := strings.CutSuffix(upper, "*")
		if !slices.Contains(engine.SystemEnv(), name) || (name != upper && (!isPrefix || !strings.HasPrefix(name, prefix))) {
			t.Errorf("systemVariable(%q) names %q, which the entry does not match", tt.entry, name)
		}
	}
}

func TestRequireKey(t *testing.T) {
	srv := httptest.NewServer(RequireKey(reply(http.StatusOK, "ok")))
	defer srv.Close()
	tests := []struct {
		name   string
		header string
		want   int
	}{
		{"the key", "Bearer " + Key, http.StatusOK},
		{"no key", "", http.StatusUnauthorized},
		{"another key", "Bearer another-key-0123456789", http.StatusUnauthorized},
		{"the key with no scheme", Key, http.StatusUnauthorized},
	}
	for _, tt := range tests {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		if tt.header != "" {
			req.Header.Set("Authorization", tt.header)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tt.want {
			t.Errorf("%s: status = %d, want %d", tt.name, resp.StatusCode, tt.want)
		}
	}
}

func TestRequestsShareNothing(t *testing.T) {
	h := &harness{e: newStub(""), fx: fixtures(t), dir: t.TempDir()}
	a, b := h.request(), h.request()
	a.Options["threads"] = engine.Int(64)
	a.Env["STUB_LOG"] = "loud"
	a.BaseEnv[0] = "PATH=changed"
	a.Capabilities.Options[0] = "changed"
	if v, _ := b.Options["threads"].AsInt(); v != 4 {
		t.Error("two requests share their options")
	}
	if b.Env["STUB_LOG"] != "quiet" || b.BaseEnv[0] == "PATH=changed" || b.Capabilities.Options[0] == "changed" {
		t.Error("two requests share a map or a list")
	}
	if h.fx.Options["threads"] != engine.Int(4) || h.fx.Capabilities.Options[0] == "changed" {
		t.Error("a request shares a map or a list with the fixtures")
	}
}
