// Package enginetest holds the contract test for engine adapters. The test of
// an adapter calls Run with fixtures for its engine. Run checks the rules
// that hold for every engine: what a plan may hold, what a recipe may not
// set, how readiness and metrics read, how an exit is classified.
//
// The test starts no engine. A plan is checked and never run. Readiness and
// metrics are read from HTTP servers that the test starts on loopback, with
// the replies that the fixtures give.
package enginetest

import (
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// Key is the engine key of the contract test. It is not a real key.
const Key = "enginetest-not-a-real-key-0123456789"

// Port is the port of the launch requests of the contract test. No plan is
// run, so nothing listens on it and nothing connects to it.
const Port = 49152

// Fixtures describe one engine to the contract test.
type Fixtures struct {
	// Installation is a healthy copy of the engine. Its paths are absolute
	// and need not exist, because no plan is run.
	Installation engine.Installation
	// Capabilities is what the adapter reads from Installation. The adapter
	// under test is built so that it can read them with no real engine.
	Capabilities engine.Capabilities
	// Model is a model that the engine can serve.
	Model engine.ModelRef
	// Options are the options of a recipe that the engine accepts. There is
	// at least one.
	Options engine.Options
	// Env is the environment of a recipe that the engine accepts. It can be
	// empty.
	Env map[string]string
	// RefusedEnv names the variables that the engine reads as an option or
	// as its key, and that the adapter therefore refuses in a recipe
	// (engine.EnvSpec.Refuse). An entry is a name, or a prefix that ends
	// with "*". No entry matches a system variable (engine.SystemEnv): an
	// engine needs those, and the rule "schema" refuses such an entry.
	//
	// Give the list that the adapter gives to engine.BuildEnv, from the one
	// function that builds it. The test cannot read the list of the adapter.
	// It sees only what Plan refuses.
	//
	// It must not be empty: with an empty list the rule for these variables
	// would check nothing, and an adapter that forgot them would pass. An
	// adapter whose engine reads no such variable refuses a prefix with the
	// name of its engine.
	RefusedEnv []string
	// Machine holds the machine facts of the launch requests.
	Machine engine.Machine
	// ProbeDir is a folder that holds a copy of the engine, for Probe. When
	// it is empty, the test only checks that Probe refuses a folder with no
	// copy.
	ProbeDir string
	// Ready holds replies of a running engine and the readiness that the
	// adapter reads from each. There is at least one case that is ready and
	// one that is not.
	Ready []ReadyCase
	// Metrics holds replies of a running engine and the metrics that the
	// adapter reads from each. There is at least one case.
	Metrics []MetricsCase
	// Exits holds exits of the engine and their classes.
	Exits []ExitCase
}

// ReadyCase is one state of a running engine.
type ReadyCase struct {
	Name string
	// Handler answers the requests of the adapter as the engine does in
	// this state.
	Handler http.Handler
	// Want is the readiness that the adapter must report. The detail is
	// compared only when it is set here.
	Want engine.Readiness
	// WantErr is true when the reply cannot be read, so the adapter must
	// give an error and no readiness.
	WantErr bool
}

// MetricsCase is one metrics reply of a running engine.
type MetricsCase struct {
	Name string
	// Handler answers the requests of the adapter as the engine does.
	Handler http.Handler
	// Want is what the adapter must report. A number that the reply does
	// not hold must stay unknown. A reply with a line that the adapter
	// cannot read gives the other numbers, and the count of such lines in
	// SkippedLines.
	Want engine.Metrics
	// WantErr is true when the reply cannot be read, so the adapter must
	// give an error and no metrics.
	WantErr bool
}

// ExitCase is one way the engine process can end.
type ExitCase struct {
	Name    string
	Code    int
	LogTail string
	Want    engine.ExitClass
}

// RequireKey wraps a handler of a fixture. It refuses a request that does
// not carry Key as a bearer token, as an engine does that protects the
// route.
func RequireKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+Key {
			http.Error(w, "the request does not carry the engine key", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Run checks an adapter against the contract. Every rule is a subtest, so
// a failure names the rule that the adapter breaks.
func Run(t *testing.T, e engine.Engine, fx Fixtures) {
	t.Helper()
	if e == nil {
		t.Fatal("enginetest: the adapter is nil")
	}
	h := &harness{e: e, fx: fx, dir: t.TempDir()}
	if problems := h.checkFixtures(); len(problems) > 0 {
		for _, p := range problems {
			t.Error("enginetest: the fixtures are not usable: " + p)
		}
		t.FailNow()
	}
	for _, rl := range rules() {
		t.Run(rl.name, func(t *testing.T) {
			var r report
			rl.check(h, &r)
			for _, failure := range r.failures {
				t.Error(failure)
			}
		})
	}
}

// Rules returns the names of the rules, in the order in which Run checks
// them.
func Rules() []string {
	all := rules()
	names := make([]string, len(all))
	for i, rl := range all {
		names[i] = rl.name
	}
	return names
}

// rule is one rule of the contract. A rule reports what it finds and never
// stops the test, so the tests of this package can run a rule against an
// adapter that breaks it.
type rule struct {
	name  string
	check func(h *harness, r *report)
}

func rules() []rule {
	return []rule{
		{"identity", checkIdentity},
		{"keys", checkKeys},
		{"schema", checkSchema},
		{"probe", checkProbe},
		{"capabilities", checkCapabilities},
		{"plan", checkPlan},
		{"plan-deterministic", checkPlanDeterministic},
		{"plan-leaves-request-alone", checkPlanLeavesRequestAlone},
		{"plan-managed-last", checkPlanManagedLast},
		{"plan-switches", checkPlanSwitches},
		{"plan-no-secret-in-arguments", checkPlanNoSecretInArguments},
		{"plan-key-delivery", checkPlanKeyDelivery},
		{"plan-masked", checkPlanMasked},
		{"plan-environment", checkPlanEnvironment},
		{"plan-files", checkPlanFiles},
		{"refuses-managed-keys", checkRefusesManagedKeys},
		{"refuses-refused-keys", checkRefusesRefusedKeys},
		{"refuses-unknown-key", checkRefusesUnknownKey},
		{"refuses-unsafe-keys", checkRefusesUnsafeKeys},
		{"refuses-unsafe-values", checkRefusesUnsafeValues},
		{"refuses-host", checkRefusesHost},
		{"refuses-port", checkRefusesPort},
		{"refuses-format", checkRefusesFormat},
		{"refuses-installation", checkRefusesInstallation},
		{"refuses-key", checkRefusesKey},
		{"refuses-environment", checkRefusesEnvironment},
		{"refuses-engine-variables", checkRefusesEngineVariables},
		{"ready", checkReady},
		{"metrics", checkMetrics},
		{"exit", checkExit},
		{"concurrent-use", checkConcurrentUse},
	}
}

// report collects what one rule finds.
type report struct {
	failures []string
}

func (r *report) failf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

// harness holds what the rules share.
type harness struct {
	e  engine.Engine
	fx Fixtures
	// dir is a temporary folder of the test.
	dir string
}

// The base environment of the launch requests. It is like the environment
// of a developer's shell: the system variables, which an engine needs, and
// variables of other tools, which an engine must never see. The value of
// every variable that must not pass holds leakMarker.
const (
	leakMarker     = "enginetest-leak"
	basePath       = "enginetest-path"
	baseSystemRoot = "enginetest-system-root"
	baseTemp       = "enginetest-temp"
	baseProfile    = "enginetest-profile"
)

func (h *harness) hostileEnv() []string {
	env := []string{
		"PATH=" + basePath,
		"SystemRoot=" + baseSystemRoot,
		"TEMP=" + baseTemp,
		"USERPROFILE=" + baseProfile,
		"HF_TOKEN=" + leakMarker + "-1",
		"HUGGING_FACE_HUB_TOKEN=" + leakMarker + "-2",
		"OPENAI_API_KEY=" + leakMarker + "-3",
		"ANTHROPIC_API_KEY=" + leakMarker + "-4",
		"GITHUB_TOKEN=" + leakMarker + "-5",
		"AWS_SECRET_ACCESS_KEY=" + leakMarker + "-6",
		"SPORK_ADMIN_TOKEN=" + leakMarker + "-7",
		"SPORK_GATEWAY_KEY=" + leakMarker + "-8",
		"HTTPS_PROXY=http://user:" + leakMarker + "@proxy.invalid:3128",
		"LLAMA_API_KEY=" + leakMarker + "-9",
		"VLLM_API_KEY=" + leakMarker + "-10",
		"LLAMA_ARG_HOST=" + leakMarker + "-11",
		"PYTHONSTARTUP=" + leakMarker + "-12",
		"LD_PRELOAD=" + leakMarker + "-13",
		"SSH_AUTH_SOCK=" + leakMarker + "-14",
		"CUDA_INJECTION64_PATH=" + leakMarker + "-15",
	}
	// A variable that the engine reads must not come in from the shell that
	// started Spork.
	for i, name := range h.engineVariables() {
		env = append(env, name+"="+leakMarker+"-engine-"+strconv.Itoa(i+1))
	}
	return env
}

// engineVariables returns one variable name for every entry of the fixtures'
// RefusedEnv: the name itself, or for a prefix a name with that start.
func (h *harness) engineVariables() []string {
	names := make([]string, 0, len(h.fx.RefusedEnv))
	for _, entry := range h.fx.RefusedEnv {
		prefix, isPrefix := strings.CutSuffix(entry, "*")
		if isPrefix {
			entry = prefix + "ENGINETEST"
		}
		// A system variable is not a variable of the engine. The rule
		// "schema" reports the entry, and the other rules leave it out.
		if slices.Contains(engine.SystemEnv(), strings.ToUpper(entry)) {
			continue
		}
		names = append(names, entry)
	}
	return names
}

// request returns the launch request of the fixtures. Every call returns a
// request that shares no map and no list with another one.
func (h *harness) request() engine.LaunchRequest {
	req := engine.LaunchRequest{
		Installation: h.fx.Installation,
		Capabilities: h.fx.Capabilities,
		Model:        h.fx.Model,
		Options:      h.fx.Options.Clone(),
		Env:          maps.Clone(h.fx.Env),
		BaseEnv:      h.hostileEnv(),
		Host:         "127.0.0.1",
		Port:         Port,
		Key:          engine.NewSecret(Key),
		// Plan writes nothing, so the folder is never created.
		InstanceDir: filepath.Join(h.dir, "instance"),
		Machine:     h.fx.Machine,
	}
	if req.Env == nil {
		req.Env = map[string]string{}
	}
	req.Installation.Problems = slices.Clone(req.Installation.Problems)
	req.Capabilities.Options = slices.Clone(req.Capabilities.Options)
	req.Capabilities.Features = slices.Clone(req.Capabilities.Features)
	req.Capabilities.APIs = slices.Clone(req.Capabilities.APIs)
	req.Model.Extra = slices.Clone(req.Model.Extra)
	return req
}

// checkFixtures finds fixtures that would make a rule pass for the wrong
// reason.
func (h *harness) checkFixtures() []string {
	var problems []string
	bad := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	fx := h.fx
	if fx.Installation.Engine != h.e.ID() {
		bad("Installation belongs to the engine %q, not to %q", fx.Installation.Engine, h.e.ID())
	}
	if !filepath.IsAbs(fx.Installation.Executable) {
		bad("Installation.Executable is not an absolute path")
	}
	if !slices.Contains(h.e.Formats(), fx.Model.Format) {
		bad("Model has the format %q, which the engine does not serve", fx.Model.Format)
	}
	if len(fx.Options) == 0 {
		bad("Options is empty: give the options of a typical recipe")
	}
	if len(fx.RefusedEnv) == 0 {
		bad("RefusedEnv is empty: name the variables that the engine reads as an option or as its key")
	}
	for _, entry := range fx.RefusedEnv {
		// The test puts the name in an environment, so it must be a plain
		// name. A prefix holds at least one character: a lone "*" would
		// refuse every variable.
		if engine.CheckEnvName(strings.TrimSuffix(entry, "*")) != nil {
			bad("RefusedEnv holds %q, which is not the name of a variable or a prefix that ends with \"*\"", entry)
		}
	}
	// The rule "plan-masked" looks for the mask in a plan. With the mask in
	// a text that the test gives to Plan, a correct adapter would fail it.
	texts := []string{
		h.dir, fx.Installation.Root, fx.Installation.Executable, fx.Installation.Version, fx.Installation.Channel,
		fx.Model.ID, fx.Model.Name, fx.Model.Path,
	}
	for _, f := range fx.Model.Extra {
		texts = append(texts, f.Path)
	}
	for key, v := range fx.Options {
		texts = append(texts, key)
		if text, ok := v.AsString(); ok {
			texts = append(texts, text)
		}
	}
	for name, value := range fx.Env {
		texts = append(texts, name, value)
	}
	if slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, engine.Mask) }) {
		bad("a text of the fixtures, or the temporary folder of the test, holds the mask %q: the test looks for the mask in a plan, so choose another text", engine.Mask)
	}
	ready, notReady := false, false
	for _, c := range fx.Ready {
		if c.Handler == nil {
			bad("the readiness case %q has no handler", c.Name)
		}
		if !c.WantErr && c.Want.State == engine.StateReady {
			ready = true
		}
		if !c.WantErr && c.Want.State != engine.StateReady {
			notReady = true
		}
	}
	if !ready || !notReady {
		bad("Ready needs one case that is ready and one that is not")
	}
	if len(fx.Metrics) == 0 {
		bad("Metrics is empty: give one metrics reply of the engine")
	}
	for _, c := range fx.Metrics {
		if c.Handler == nil {
			bad("the metrics case %q has no handler", c.Name)
		}
	}
	return problems
}
