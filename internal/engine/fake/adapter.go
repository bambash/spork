package fake

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/bambash/spork/internal/engine"
)

// FeatureFailureInjection is the feature name of the failures that the fake
// engine can inject.
const FeatureFailureInjection = "failure-injection"

// The option names of the fake engine. Each is a flag of the engine process.
const (
	optContext     = "context"
	optCrashAfter  = "crash-after"
	optFail        = "fail"
	optHost        = "host"
	optKeyFile     = "key-file"
	optLoadTime    = "load-time"
	optMaxLifetime = "max-lifetime"
	optModel       = "model"
	optPort        = "port"
	optSpeed       = "speed"
	optThinking    = "thinking"
	optVision      = "vision"
)

// StopFails reports whether the arguments of a fake engine ask for a stop that
// the demo reports as failed. The adapter writes an option as its flag and one
// argument.
func StopFails(args []string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--"+optFail {
			f := Failure(args[i+1])
			return f == FailStop || f == FailLoadStop
		}
	}
	return false
}

// refusedEnv returns the variables that the adapter refuses in a recipe. The
// fake engine reads no variable. The names stand for the variables from
// which a real engine reads its options and its key, so the refusal of a
// recipe can be shown and tested with the fake engine.
func refusedEnv() []string { return []string{"FAKE_ARG_*", "FAKE_API_KEY"} }

// Limits on the replies that the adapter reads from a running engine.
const (
	maxHealthBytes  = 64 << 10
	maxMetricsBytes = 1 << 20
	maxDetailRunes  = 200
)

// The times of a plan.
const (
	// startTime is how long the engine process may take to start and to
	// listen, before its load begins.
	startTime = 10 * time.Second
	// stopGrace is how long the engine may take to end after a stop. It is
	// longer than the time that the engine process gives its own requests,
	// so a healthy engine ends by itself.
	stopGrace = 5 * time.Second
	// askTimeout limits one question to a running engine.
	askTimeout = 5 * time.Second
)

// AdapterOptions are the dependencies of the adapter.
type AdapterOptions struct {
	// Executable is the Spork program, which holds the fake engine. When it
	// is empty, the adapter uses the program that runs.
	Executable string
	// HTTP sends the questions to a running engine. Nil means a client that
	// uses no proxy and follows no redirect.
	HTTP engine.Doer
	// MaxLifetime is the maximum lifetime that every plan gives its engine
	// process, unless the recipe sets its own. 0 means no limit, and a day
	// is the longest. A test that starts the processes of its plans sets
	// it: when the test binary is killed, an engine that it left behind
	// ends by itself.
	MaxLifetime time.Duration
}

// Adapter is the engine adapter of the fake engine. It keeps no state, so
// several goroutines can use one adapter.
type Adapter struct {
	executable  string
	http        engine.Doer
	maxLifetime time.Duration
}

// New returns the adapter of the fake engine.
func New(opts AdapterOptions) *Adapter {
	a := &Adapter{executable: opts.Executable, http: opts.HTTP}
	// The process refuses a time that is longer than maxSeconds.
	a.maxLifetime = min(max(opts.MaxLifetime, 0), maxSeconds*time.Second)
	if a.executable == "" {
		// An adapter with no program still answers every question. Its
		// installations are broken and say why.
		if exe, err := os.Executable(); err == nil {
			a.executable = exe
		}
	}
	if a.http == nil {
		a.http = engine.NewClient(askTimeout)
	}
	return a
}

// ID returns engine.Fake.
func (a *Adapter) ID() engine.ID { return engine.Fake }

// Name returns the name that people read.
func (a *Adapter) Name() string { return "Fake engine" }

// Formats returns the one format of the demo models.
func (a *Adapter) Formats() []engine.Format { return []engine.Format{engine.FormatFake} }

// Capabilities returns what the fake engine can do. The fake engine is part
// of the Spork program, so the adapter reads the flag table of the code that
// the engine process runs.
func (a *Adapter) Capabilities(_ context.Context, inst engine.Installation) (engine.Capabilities, error) {
	if inst.Engine != engine.Fake {
		return engine.Capabilities{}, engine.NewError(engine.CodeRequestInvalid, "installation",
			"the installation belongs to the engine %q, not to the fake engine", inst.Engine)
	}
	flags := flag.NewFlagSet(Command, flag.ContinueOnError)
	new(ProcessConfig).Bind(flags)
	var options []string
	flags.VisitAll(func(f *flag.Flag) { options = append(options, f.Name) })
	return engine.NewCapabilities(options, []string{FeatureFailureInjection, engine.FeaturePromptProgress}, []engine.API{
		engine.APIOpenAIChat, engine.APIOpenAICompletions,
		engine.APIAnthropicMessages, engine.APIAnthropicCountTokens,
	}), nil
}

// Schema returns the settings of the fake engine that a recipe can set.
func (a *Adapter) Schema(caps engine.Capabilities) engine.Schema {
	choices := make([]string, 0, len(Failures()))
	for _, f := range Failures() {
		choices = append(choices, string(f))
	}
	all := []engine.Setting{
		{
			Key: optContext, Type: engine.TypeInt, Group: engine.GroupSimple, Unit: "tokens",
			Help: "The context length. Without it the engine uses the context length of the model.",
			Min:  engine.Known(256.0), Max: engine.Known(1048576.0),
		},
		{
			Key: optLoadTime, Type: engine.TypeFloat, Group: engine.GroupSimple, Unit: "s",
			Help:    "How long the pretend load takes.",
			Default: engine.Float(DefaultLoadSeconds), Min: engine.Known(0.0), Max: engine.Known(3600.0),
		},
		{
			Key: optSpeed, Type: engine.TypeFloat, Group: engine.GroupSimple, Unit: "tokens/s",
			Help:    "How fast the engine writes its reply.",
			Default: engine.Float(DefaultSpeed), Min: engine.Known(0.1), Max: engine.Known(10000.0),
		},
		{
			Key: optFail, Type: engine.TypeChoice, Group: engine.GroupAdvanced, Choices: choices,
			Help: "The failure to inject. load: the load fails. load-ram: the load fails because the free RAM ran out. " +
				"crash: the engine crashes after it became ready. " +
				"refuse: the engine refuses its settings and does not start. " +
				"slow: the load takes ten times as long and the engine writes ten times as slowly. " +
				"stop: the model loads, and its unload is not confirmed until the third try. " +
				"load-stop: the load fails, and its stop is not confirmed until the third try. " +
				"request: every second request fails, the first one included, and the next request loads the model again.",
			Default: engine.String(string(FailNone)),
		},
		{
			Key: optCrashAfter, Type: engine.TypeFloat, Group: engine.GroupAdvanced, Unit: "s",
			Help:    "With the failure crash: the time between ready and the crash.",
			Default: engine.Float(DefaultCrashAfterSeconds), Min: engine.Known(0.0), Max: engine.Known(3600.0),
		},
		{
			Key: optMaxLifetime, Type: engine.TypeFloat, Group: engine.GroupAdvanced, Unit: "s",
			Help:    "The time after which the engine process ends by itself. 0 means no limit.",
			Default: engine.Float(0), Min: engine.Known(0.0), Max: engine.Known(float64(maxSeconds)),
		},
		{
			Key: optThinking, Type: engine.TypeBool, Group: engine.GroupAdvanced,
			Help:    "Think before a reply. The Chat page then shows the Thinking switch.",
			Default: engine.Bool(false),
		},
	}
	out := engine.Schema{Settings: make([]engine.Setting, 0, len(all))}
	for _, st := range all {
		if caps.HasOption(st.Key) {
			out.Settings = append(out.Settings, st)
		}
	}
	// Without the option the fake engine uses the context length of the
	// model, as vLLM does, so ContextGrows stays false.
	if _, ok := out.Lookup(optContext); ok {
		out.ContextKey = optContext
	}
	return out
}

// ManagedKeys returns the options that Spork sets itself: the listener, the
// key file, and what the model decides.
func (a *Adapter) ManagedKeys() []string {
	return []string{optHost, optPort, optModel, optKeyFile, optVision}
}

// RefusedKeys returns the options that no recipe may set. The fake engine
// has no such option. The names stand for the options of a real engine that
// put a key on the command line, load a config file or load a script, so the
// refusal of a recipe can be shown and tested with the fake engine.
func (a *Adapter) RefusedKeys() []string {
	return []string{"api-key", "config", "script"}
}

// Plan returns the start of one fake engine: the Spork program with the
// hidden command, the options of the recipe, and the managed arguments
// last. The key travels in a file.
func (a *Adapter) Plan(_ context.Context, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	if err := engine.CheckRequest(a, req); err != nil {
		return engine.LaunchPlan{}, err
	}
	options := req.Options.Clone()
	// The engine serves the context length of the model, unless the recipe
	// asks for another one.
	if _, set := options[optContext]; !set && req.Model.ContextLength > 0 && req.Capabilities.HasOption(optContext) {
		options[optContext] = engine.Int(int64(req.Model.ContextLength))
	}
	// The engine of a test ends by itself after the maximum lifetime of the
	// adapter, unless the recipe asks for another one.
	if _, set := options[optMaxLifetime]; !set && a.maxLifetime > 0 && req.Capabilities.HasOption(optMaxLifetime) {
		options[optMaxLifetime] = engine.Float(a.maxLifetime.Seconds())
	}
	env, err := engine.BuildEnv(req.BaseEnv, engine.EnvSpec{Extra: req.Env, Refuse: refusedEnv()})
	if err != nil {
		return engine.LaunchPlan{}, err
	}

	keyFile, err := engine.KeyFile(req.InstanceDir, req.Key)
	if err != nil {
		return engine.LaunchPlan{}, err
	}
	managed := []string{"--" + optModel, req.Model.Name}
	if req.Model.Vision {
		managed = append(managed, "--"+optVision)
	}
	managed = append(managed,
		"--"+optKeyFile, keyFile.Path,
		"--"+optHost, req.Host,
		"--"+optPort, strconv.Itoa(req.Port),
	)
	plan := engine.LaunchPlan{
		Executable:   req.Installation.Executable,
		Args:         engine.Args([]string{Command}, options, a.Schema(req.Capabilities), managed),
		ManagedArgs:  len(managed),
		Env:          env,
		Dir:          req.InstanceDir,
		Files:        []engine.PlanFile{keyFile},
		KeyDelivery:  engine.KeyByFile,
		Secrets:      []engine.Secret{req.Key},
		ReadyTimeout: readyTimeout(options),
		Stop:         engine.StopRule{Grace: stopGrace},
	}
	if err := engine.CheckPlan(req, plan); err != nil {
		return engine.LaunchPlan{}, err
	}
	return plan, nil
}

// readyTimeout returns how long a healthy load may take: the start of the
// process and twice the load time that the recipe asks for. It does not
// follow the failure "slow". A recipe with that failure and a long load
// time is therefore the way to make a load run into the timeout.
func readyTimeout(options engine.Options) time.Duration {
	load := DefaultLoadSeconds
	if v, ok := options[optLoadTime]; ok {
		if f, ok := v.AsFloat(); ok {
			load = f
		}
	}
	return startTime + seconds(2*load)
}

// Ready reads how far the load of a running fake engine is.
func (a *Adapter) Ready(ctx context.Context, ep engine.Endpoint) (engine.Readiness, error) {
	_, body, err := engine.Get(ctx, a.http, ep, pathHealth, maxHealthBytes)
	switch {
	case errors.Is(err, engine.ErrNoAnswer):
		return engine.Readiness{State: engine.StateStarting}, nil
	case err != nil:
		return engine.Readiness{}, fmt.Errorf("ask the fake engine for its health: %w", err)
	}
	// The status code says the same as the body, with less detail.
	var reply healthReply
	if err := json.Unmarshal(body, &reply); err != nil {
		return engine.Readiness{}, engine.NewError(engine.CodeEngineReply, "",
			"the health reply of the fake engine is not the JSON that the adapter expects")
	}
	out := engine.Readiness{ContextLength: reply.ContextLength}
	if reply.Progress != nil {
		if *reply.Progress < 0 || *reply.Progress > 1 {
			return engine.Readiness{}, engine.NewError(engine.CodeEngineReply, "",
				"the fake engine reports a progress that is not between 0 and 1")
		}
		out.Progress = engine.Known(*reply.Progress)
	}
	switch reply.Status {
	case healthStarting:
		out.State = engine.StateStarting
	case healthLoading:
		out.State = engine.StateLoading
	case healthOK:
		out.State = engine.StateReady
		out.ThinkingOff = engine.TakesThinkingOff(ctx, a.http, ep)
	case healthFailed:
		out.State = engine.StateFailed
		out.Detail = plainText(reply.Error)
	case healthStopped:
		out.State = engine.StateStarting
	default:
		return engine.Readiness{}, engine.NewError(engine.CodeEngineReply, "",
			"the fake engine reports a state that the adapter does not know")
	}
	return out, nil
}

var _ engine.FaultReader = (*Adapter)(nil)

// ReadFault reads one line of the log of a fake engine. It knows the four
// lines that tell of a failure inside a request, and no other.
func (a *Adapter) ReadFault(line string) engine.FaultSign {
	switch line {
	case faultLine:
		return engine.FaultSign{Kind: engine.FaultSuspected, Reason: faultText}
	case endedLine:
		return engine.FaultSign{Kind: engine.FaultEnded, Reason: faultText}
	case restartLine:
		return engine.FaultSign{Kind: engine.FaultRestarting}
	case runningLine:
		return engine.FaultSign{Kind: engine.FaultOver}
	}
	return engine.FaultSign{}
}

// Health asks a running fake engine for its state with GET /health and no
// key. An engine that gives no answer is an error that wraps
// engine.ErrNoAnswer.
func (a *Adapter) Health(ctx context.Context, ep engine.Endpoint) (engine.State, error) {
	ep.Key = engine.Secret{}
	_, body, err := engine.Get(ctx, a.http, ep, pathHealth, maxHealthBytes)
	if err != nil {
		return "", fmt.Errorf("ask the fake engine for its health: %w", err)
	}
	var reply healthReply
	if err := json.Unmarshal(body, &reply); err != nil {
		return "", engine.NewError(engine.CodeEngineReply, "",
			"the health reply of the fake engine is not the JSON that the adapter expects")
	}
	switch reply.Status {
	case healthStarting, healthStopped:
		return engine.StateStarting, nil
	case healthLoading:
		return engine.StateLoading, nil
	case healthOK:
		return engine.StateReady, nil
	case healthFailed:
		return engine.StateFailed, nil
	}
	return "", engine.NewError(engine.CodeEngineReply, "",
		"the fake engine reports a state that the adapter does not know")
}

// plainText makes a text from an engine safe to show: one line of limited
// length with no control character.
func plainText(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > maxDetailRunes {
		runes = runes[:maxDetailRunes]
	}
	for i, r := range runes {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			runes[i] = ' '
		}
	}
	return string(runes)
}

// Metrics reads the counters of a running fake engine.
func (a *Adapter) Metrics(ctx context.Context, ep engine.Endpoint) (engine.Metrics, error) {
	status, body, err := engine.Get(ctx, a.http, ep, pathMetrics, maxMetricsBytes)
	if err != nil {
		return engine.Metrics{}, fmt.Errorf("ask the fake engine for its metrics: %w", err)
	}
	if status != http.StatusOK {
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"the fake engine answered the question for its metrics with the status %d", status)
	}
	samples, skipped, err := engine.ParsePrometheus(body)
	if err != nil {
		return engine.Metrics{}, engine.NewError(engine.CodeEngineReply, "",
			"the metrics of the fake engine cannot be read: %v", err)
	}

	m := engine.Metrics{
		SkippedLines:       skipped,
		RequestsRunning:    samples.Count(metricRunning),
		RequestsWaiting:    samples.Count(metricWaiting),
		RequestsTotal:      samples.Count(metricRequests),
		PromptTokens:       samples.Count(metricPromptTokens),
		CachedPromptTokens: samples.Count(metricCachedTokens),
		GeneratedTokens:    samples.Count(metricGeneratedTokens),
		PromptSeconds:      samples.Number(metricPromptSeconds),
		DecodeSeconds:      samples.Number(metricDecodeSeconds),
		KVCacheUse:         samples.Number(metricKVCacheUse),
	}
	// The speeds are tokens over the engine's own timers. A speed stays
	// unknown when the engine did not report a number that it needs.
	if tokens, ok := m.PromptTokens.Get(); ok && m.CachedPromptTokens.IsKnown() && m.PromptSeconds.IsKnown() {
		m.PromptSpeed = engine.TokensPerSecond(tokens-m.CachedPromptTokens.Or(0), 0, m.PromptSeconds.Or(0))
	}
	if tokens, ok := m.GeneratedTokens.Get(); ok && m.RequestsTotal.IsKnown() && m.DecodeSeconds.IsKnown() {
		m.DecodeSpeed = engine.TokensPerSecond(tokens, m.RequestsTotal.Or(0), m.DecodeSeconds.Or(0))
	}
	return m, nil
}

// ClassifyExit says why a fake engine process ended. The engine ends with
// ExitRefused for a setting it refuses and with ExitUsage for a command
// line it cannot read. The same start fails again in both cases.
//
// A process that ended with ExitExpired, because its maximum lifetime was
// over, has the class "unknown". Nobody asked it to stop, so the exit is not
// clean, and no other class of the contract fits an engine that ends on a
// timer of its own.
func (a *Adapter) ClassifyExit(code int, logTail string) engine.ExitClass {
	if code == ExitRefused || code == ExitUsage {
		return engine.ExitRefusedSetting
	}
	class := engine.ClassifyExit(code, logTail)
	// The shared rules do not know this line, because it belongs to Basalt.
	if class == engine.ExitUnknown && strings.Contains(logTail, ramFailureMark) {
		return engine.ExitOutOfMemory
	}
	return class
}
