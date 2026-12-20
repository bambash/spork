// Package vllm is the engine adapter for the Windows Arm64 port of vLLM. It
// serves safetensors checkpoints.
//
// The adapter knows how a copy of the port looks on disk (a Python
// environment in ".venv"), what a build can do (read from its own help
// text), how one start is spelled, when the engine is ready, what its
// counters mean and why it ended. It starts no process that serves and keeps
// no state.
//
// Three rules shape the adapter. First, an option is closed unless the
// adapter has sorted it: the engine has options that load Python code, open
// other listeners, start a monitor or write prompts to the log, and a recipe
// from another person must not reach one by a name that the adapter has never
// seen. Second, the recipe is written to a config file, and the command line
// after it wins, so the listener, the served name and the number of server
// processes are the ones that Spork chose. Third, the key travels in the
// environment and nowhere else.
package vllm

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// The names of the adapter's own error codes. They are stable.
const (
	// CodeCapabilitiesFailed means that the help text of a build could not
	// be read.
	CodeCapabilitiesFailed engine.Code = "vllm_capabilities_failed"
	// CodeSelfCheckFailed means that the check of the port could not run or
	// gave no answer.
	CodeSelfCheckFailed engine.Code = "vllm_self_check_failed"
	// CodeJSONOption means that an option whose value is JSON holds a text
	// that is not a JSON object.
	CodeJSONOption engine.Code = "vllm_json_option_invalid"
)

// The times of the adapter.
const (
	// EngineReadyTimeout is the load timeout that Spork sets in the
	// environment of the engine (VLLM_ENGINE_READY_TIMEOUT_S). The engine
	// gives up a load after it. A recipe cannot change it, so the readiness
	// timeout of a plan can follow it.
	EngineReadyTimeout = 3600 * time.Second
	// ReadyMargin is added to EngineReadyTimeout for the readiness timeout of
	// a plan. The timer of the engine starts when its API server has
	// imported the engine library and read the config, which takes a minute
	// or more, and it stops before the API server has started to listen.
	ReadyMargin = 10 * time.Minute
	// StopGrace is the grace time of the stop rule. See stopRule.
	StopGrace = 60 * time.Second

	// helpTimeout limits the call that reads the help text. The program
	// loads the whole engine library, which took about half a minute on the
	// reference machine.
	helpTimeout = 5 * time.Minute
	// selfCheckTimeout limits the port's own check. It imports the engine and
	// can touch the GPU.
	selfCheckTimeout = 10 * time.Minute
	// askTimeout limits one question to a running engine.
	askTimeout = 5 * time.Second
	// maxHelpBytes limits the help text that the adapter reads.
	maxHelpBytes = 8 << 20
)

// RunSpec is one run of a program to its end.
type RunSpec struct {
	// Path is the program.
	Path string
	// Args are its arguments.
	Args []string
	// Dir is the working folder.
	Dir string
	// Env is the complete environment, as "NAME=value" entries.
	Env []string
	// Timeout is how long the program may run. The run ends the program
	// when it is over.
	Timeout time.Duration
}

// RunResult is what a finished run left.
type RunResult struct {
	// ExitCode is the exit code of the program.
	ExitCode int
	// Stdout and Stderr are what the program wrote, cut to a limit.
	Stdout, Stderr []byte
}

// Runner runs a program with a time limit and no console. The adapter calls
// it for the help text and for the port's own check only. Both are slow, so
// no call is part of Probe, Plan, Ready or Metrics.
type Runner interface {
	// Run returns an error when the program could not start, when the time
	// ran out, or when ctx ended. A program that ended with a non-zero code
	// is not an error: the code is in the result.
	Run(ctx context.Context, spec RunSpec) (RunResult, error)
}

// Files is how the adapter looks at files. It reads and lists; it writes
// nothing.
type Files interface {
	ReadFile(name string) ([]byte, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	Stat(name string) (fs.FileInfo, error)
	// ReadHead returns at most n bytes from the start of the file.
	ReadHead(name string, n int) ([]byte, error)
}

// osFiles is Files on the real disk.
type osFiles struct{}

// ReadFile reads a whole file.
func (osFiles) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }

// ReadDir lists a folder.
func (osFiles) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }

// Stat describes a file or a folder.
func (osFiles) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }

// ReadHead reads the first n bytes of a file, or fewer for a short file.
func (osFiles) ReadHead(name string, n int) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	got, err := io.ReadFull(f, buf)
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		err = nil
	}
	return buf[:got], err
}

// Options are the dependencies of the adapter. Every field is optional.
type Options struct {
	// Runner runs the help text and the port's own check. Nil means
	// programs on this machine, with no console window.
	Runner Runner
	// Files looks at files. Nil means the disk.
	Files Files
	// HTTP sends the questions to a running engine. Nil means a client that
	// uses no proxy and follows no redirect.
	HTTP engine.Doer
	// Logger receives what the adapter says. It never receives a key, a
	// prompt or a reply. Nil means no log.
	Logger *slog.Logger
	// BaseEnv returns the environment of the Spork process, as os.Environ
	// does. The calls that run the program use it for the system variables.
	// Nil means os.Environ.
	BaseEnv func() []string
	// CheckModule is the Python module of the port's own check. Empty means
	// the module of the installed port.
	CheckModule string
	// HelpTimeout and SelfCheckTimeout limit the two slow calls. Zero means
	// the default: five and ten minutes.
	HelpTimeout, SelfCheckTimeout time.Duration
}

// Adapter is the engine adapter of the Windows Arm64 port of vLLM. It keeps
// no state that changes, so several goroutines can use one adapter.
type Adapter struct {
	runner      Runner
	files       Files
	http        engine.Doer
	log         *slog.Logger
	baseEnv     func() []string
	checkModule string
	helpTimeout time.Duration
	checkTime   time.Duration
	classes     classes
}

// New returns the adapter.
func New(opts Options) *Adapter {
	a := &Adapter{
		runner:      opts.Runner,
		files:       opts.Files,
		http:        opts.HTTP,
		log:         opts.Logger,
		baseEnv:     opts.BaseEnv,
		checkModule: opts.CheckModule,
		helpTimeout: opts.HelpTimeout,
		checkTime:   opts.SelfCheckTimeout,
		classes:     newClasses(),
	}
	if a.runner == nil {
		a.runner = execRunner{}
	}
	if a.files == nil {
		a.files = osFiles{}
	}
	if a.http == nil {
		a.http = engine.NewClient(askTimeout)
	}
	if a.log == nil {
		a.log = slog.New(slog.DiscardHandler)
	}
	if a.baseEnv == nil {
		a.baseEnv = os.Environ
	}
	if a.checkModule == "" {
		a.checkModule = defaultCheckModule
	}
	if a.helpTimeout <= 0 {
		a.helpTimeout = helpTimeout
	}
	if a.checkTime <= 0 {
		a.checkTime = selfCheckTimeout
	}
	return a
}

// ID returns engine.VLLM.
func (a *Adapter) ID() engine.ID { return engine.VLLM }

// Name returns the name that people read.
func (a *Adapter) Name() string { return "vLLM" }

// Formats returns the one format that the port serves.
func (a *Adapter) Formats() []engine.Format { return []engine.Format{engine.FormatSafetensors} }

// apis returns the HTTP APIs that the server has for a text model. It has no
// embeddings route: the server registers that one for pooling models only.
func apis() []engine.API {
	return []engine.API{
		engine.APIOpenAIChat, engine.APIOpenAICompletions, engine.APIOpenAIResponses,
		engine.APIAnthropicMessages, engine.APIAnthropicCountTokens,
	}
}

// stopRule is the stop rule of every plan.
//
// The request that Spork sends is a console break event. The server handles
// SIGINT and SIGTERM and installs no handler for SIGBREAK, so Python's
// default ends the process at once. The port's own cooperative cleanup waits
// 30 seconds for the engine core processes when "shutdown-timeout" is 0, and
// the plan sets it to 0. The grace time is twice that wait, so a build that
// does clean up cooperatively has the time, and a process that does not end
// is ended by the tree kill after a minute.
//
// What the source cannot show: whether the break event ever reaches the
// cooperative path on Windows, and what an abrupt end leaves behind (page
// locked memory, a half-written cache). That needs a running engine.
func stopRule() engine.StopRule { return engine.StopRule{Grace: StopGrace} }
