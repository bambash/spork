package llamacpp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// ExecutableName is the program that serves. The name is the same on every
// system, so the layout of a copy is read the same way everywhere.
const ExecutableName = "llama-server.exe"

// ErrTimedOut is the error of Runner.Run when the program did not end within
// its time limit. The caller's own context ending gives another error.
var ErrTimedOut = errors.New("the program did not end within its time limit")

// Command is one run of a program that answers a question and ends.
type Command struct {
	// Executable is the absolute path of the program.
	Executable string
	Args       []string
	// Dir is the working directory.
	Dir string
	// Env is the complete environment.
	Env []string
	// Limit is how long the program may run.
	Limit time.Duration
}

// Output is what a program wrote and how it ended.
type Output struct {
	Stdout, Stderr []byte
	ExitCode       int
}

// Runner runs a program that answers a question and ends. The real one has
// no console window and no console input. A test passes a fake.
type Runner interface {
	// Run returns ErrTimedOut when the limit ended the run. A program that
	// ends with a code other than 0 is no error: the code is in Output.
	Run(ctx context.Context, cmd Command) (Output, error)
}

// Files is how the adapter looks at the disk.
type Files interface {
	Stat(name string) (fs.FileInfo, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	ReadFile(name string) ([]byte, error)
}

// osFiles looks at the real disk.
type osFiles struct{}

// Stat describes a file.
func (osFiles) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }

// ReadDir lists a folder.
func (osFiles) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }

// ReadFile reads a file.
func (osFiles) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }

// Deps are the dependencies of the adapter. Every field may be left out.
type Deps struct {
	// Runner runs the program for --version and --help. Nil means the real
	// one.
	Runner Runner
	// Files looks at the disk. Nil means the real disk.
	Files Files
	// HTTP sends the questions to a running server. Nil means a client that
	// uses no proxy and follows no redirect.
	HTTP engine.Doer
	// Logger gets the adapter's log lines. Nil means no log. The adapter
	// never logs a key, a prompt or a reply.
	Logger *slog.Logger
	// Environ returns the environment of the Spork process, as os.Environ
	// does. Nil means os.Environ.
	Environ func() []string
	// VersionTimeout and HelpTimeout limit the two questions. Zero means 10
	// and 20 seconds.
	VersionTimeout time.Duration
	HelpTimeout    time.Duration
}

// Adapter is the engine adapter of llama.cpp. It keeps no state, so several
// goroutines can use one adapter.
type Adapter struct {
	runner         Runner
	files          Files
	http           engine.Doer
	log            *slog.Logger
	environ        func() []string
	versionTimeout time.Duration
	helpTimeout    time.Duration
	sorting        Sorting
}

// New returns the adapter of llama.cpp.
func New(d Deps) *Adapter {
	a := &Adapter{
		runner: d.Runner, files: d.Files, http: d.HTTP, log: d.Logger, environ: d.Environ,
		versionTimeout: d.VersionTimeout, helpTimeout: d.HelpTimeout,
		sorting: NewSorting(),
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
		a.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if a.environ == nil {
		a.environ = os.Environ
	}
	if a.versionTimeout <= 0 {
		a.versionTimeout = defaultVersionTimeout
	}
	if a.helpTimeout <= 0 {
		a.helpTimeout = defaultHelpTimeout
	}
	return a
}

// ID returns engine.LlamaCpp.
func (a *Adapter) ID() engine.ID { return engine.LlamaCpp }

// Name returns the name that people read.
func (a *Adapter) Name() string { return "llama.cpp" }

// Formats returns the one format of llama.cpp: GGUF.
func (a *Adapter) Formats() []engine.Format { return []engine.Format{engine.FormatGGUF} }

// refusedEnv returns the variables that a recipe may not set. llama-server
// reads a variable for nearly every option (LLAMA_ARG_*), and the key
// (LLAMA_API_KEY). It reads further ones that its help text does not list.
// The prefixes cover those, and the variables that decide what it downloads,
// which library it loads, and how it talks over TLS. The adapter sets the one
// variable that a start needs (LLAMA_MOE_CACHE_DEVICE) itself.
//
// BuildEnv and the contract test take this one list.
func refusedEnv() []string {
	return []string{"LLAMA_*", "GGML_*", "MTMD_*", "HF_*", "HUGGING_FACE_*", "HUGGINGFACE_*", "OPENSSL_*"}
}

// Names of variables that the adapter sets.
const (
	envKey             = "LLAMA_API_KEY"
	envMoECacheDevice  = "LLAMA_MOE_CACHE_DEVICE"
	askTimeout         = 5 * time.Second
	maxHealthBytes     = 64 << 10
	maxModelsBytes     = 1 << 20
	maxMetricsBytes    = 1 << 20
	pathHealth         = "/health"
	pathModels         = "/v1/models"
	pathMetrics        = "/metrics"
	defaultStopGrace   = 10 * time.Second
	defaultReadyBudget = 45 * time.Minute
)

// systemEnv returns the environment that a question to the program gets: the
// system variables and nothing else of the Spork process.
func (a *Adapter) systemEnv() ([]string, error) {
	env, err := engine.BuildEnv(a.environ(), engine.EnvSpec{Refuse: refusedEnv()})
	if err != nil {
		return nil, fmt.Errorf("build the environment of the program: %w", err)
	}
	return env, nil
}

// run asks the program one question in the folder of the program.
func (a *Adapter) run(ctx context.Context, exe string, args []string, limit time.Duration) (Output, error) {
	env, err := a.systemEnv()
	if err != nil {
		return Output{}, err
	}
	return a.runner.Run(ctx, Command{
		Executable: exe, Args: args, Dir: filepath.Dir(exe), Env: env, Limit: limit,
	})
}

// ManagedKeys returns the options that Spork sets itself, with every long
// spelling and negated form that either recorded build accepts.
func (a *Adapter) ManagedKeys() []string { return a.plainNames(ClassManaged) }

// RefusedKeys returns the options that no recipe may set, with every long
// spelling that either recorded build accepts. A spelling that is not a plain
// name, such as one with a dot, is left out: no recipe can write it, because
// the contract refuses every name that is not plain before it looks at the
// lists.
func (a *Adapter) RefusedKeys() []string { return a.plainNames(ClassRefused) }

func (a *Adapter) plainNames(c Class) []string {
	return slices.DeleteFunc(a.sorting.Names(c), func(name string) bool { return engine.CheckKey(name) != nil })
}
