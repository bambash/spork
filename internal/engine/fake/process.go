package fake

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// Command is the name of the hidden Spork command that runs the fake engine.
const Command = "fake-engine"

// failOrphan is the failure "orphan". The engine process ends as it does with
// FailCrash, and before it ends it starts a worker process that outlives it.
// The engine never offers it as a setting: only a test asks for it, so a
// recipe cannot start a worker by accident.
const failOrphan Failure = "orphan"

// workerArg is the first argument of a worker process. It is not a flag: it
// is left out of the help of the command.
const workerArg = "--worker"

// CrashFileArg is the first argument of an engine whose crash waits for a
// signal. The path of a file follows it, and the options come after the path.
// With the failure "crash" or "orphan", the engine crashes when the file
// exists, and not at a set time. It is not a flag: the adapter offers every
// flag as an option, and only a test asks for this one.
const CrashFileArg = "--crash-file"

// EarlyWorkerArg is the first argument of an engine that starts its worker
// before it is ready. It is not a flag, and only a test asks for it: it comes
// before the arguments of CrashFileArg.
const EarlyWorkerArg = "--early-worker"

// crashFilePoll is the pause between two looks for the crash file.
const crashFilePoll = 10 * time.Millisecond

// workerDefaultLifetime bounds a worker whose first process has no maximum
// lifetime. No worker lives longer than this time after its start.
const workerDefaultLifetime = 2 * time.Minute

// The defaults of the command line. The times are in seconds.
const (
	DefaultLoadSeconds       = 2.0
	DefaultCrashAfterSeconds = 1.0
)

// maxSeconds is the longest time that the command line takes.
const maxSeconds = 86400

// shutdownWait is how long the process waits for its requests to end after
// it was asked to stop.
const shutdownWait = 2 * time.Second

// ProcessConfig is the command line of the fake engine process.
type ProcessConfig struct {
	// Host is the address to listen on: 127.0.0.1 or ::1.
	Host string
	// Port is the port to listen on. With 0 the system chooses one, and the
	// log line "listening" names it.
	Port int
	// Model is the served name.
	Model string
	// KeyFile is the file that holds the engine key.
	KeyFile string
	// LoadTime is how long the pretend load takes, in seconds.
	LoadTime float64
	// Speed is the number of tokens written each second.
	Speed float64
	// Context is the context length in tokens.
	Context int
	// Fail is the failure to inject. The value "orphan" makes the process
	// end as it does with "crash", and start a worker that outlives it.
	Fail string
	// CrashAfter is the time between ready and the crash, in seconds, with
	// the failure "crash".
	CrashAfter float64
	// CrashFile is the path of the file whose existence crashes the engine.
	// With it, CrashAfter has no effect. Empty means a crash at a set time.
	// No flag sets it: see CrashFileArg.
	CrashFile string
	// Vision makes the engine accept images.
	Vision bool
	// Thinking makes the engine think before a chat reply, and take the
	// effort that turns it off.
	Thinking bool
	// MaxLifetime is the time after which the process ends by itself with
	// ExitExpired, in seconds. 0 means no limit. A test that starts an
	// engine process sets it: when the test binary is killed, the process
	// that it left behind does not stay for long.
	MaxLifetime float64
	// EarlyWorker makes the engine start its worker when it listens, before
	// it is ready. No flag sets it: see EarlyWorkerArg.
	EarlyWorker bool
}

// Bind adds the flags of the fake engine to a flag set. The names are the
// option names that the adapter uses.
func (c *ProcessConfig) Bind(fs *flag.FlagSet) {
	fs.StringVar(&c.Host, optHost, "127.0.0.1", "the address to listen on: 127.0.0.1 or ::1")
	fs.IntVar(&c.Port, optPort, 0, "the port to listen on; with 0 the system chooses one")
	fs.StringVar(&c.Model, optModel, DefaultModel, "the served model name")
	fs.StringVar(&c.KeyFile, optKeyFile, "", "the file that holds the engine key")
	fs.Float64Var(&c.LoadTime, optLoadTime, DefaultLoadSeconds, "how long the pretend load takes, in seconds")
	fs.Float64Var(&c.Speed, optSpeed, DefaultSpeed, "the number of tokens written each second")
	fs.IntVar(&c.Context, optContext, DefaultContextLength, "the context length in tokens")
	fs.StringVar(&c.Fail, optFail, string(FailNone), "the failure to inject: none, load, crash, refuse, slow, stop, load-stop, load-ram or request")
	fs.Float64Var(&c.CrashAfter, optCrashAfter, DefaultCrashAfterSeconds, "with --fail crash: the seconds between ready and the crash")
	fs.BoolVar(&c.Vision, optVision, false, "accept images")
	fs.BoolVar(&c.Thinking, optThinking, false, "think before a chat reply")
	fs.Float64Var(&c.MaxLifetime, optMaxLifetime, 0, "end the process by itself after this many seconds; 0 means no limit")
}

// config checks the command line and reads the key file.
func (c ProcessConfig) config() (Config, error) {
	if !engine.IsLoopbackHost(c.Host) {
		return Config{}, errors.New("--host must be 127.0.0.1 or ::1: the fake engine never listens on the network")
	}
	if c.Port < 0 || c.Port > 65535 {
		return Config{}, errors.New("--port must be between 0 and 65535")
	}
	if c.Model == "" {
		return Config{}, errors.New("--model must not be empty")
	}
	times := []struct {
		name  string
		value float64
	}{{optLoadTime, c.LoadTime}, {optCrashAfter, c.CrashAfter}, {optMaxLifetime, c.MaxLifetime}}
	for _, tm := range times {
		if math.IsNaN(tm.value) || tm.value < 0 || tm.value > maxSeconds {
			return Config{}, fmt.Errorf("--%s must be between 0 and %d seconds", tm.name, maxSeconds)
		}
	}
	if math.IsNaN(c.Speed) || math.IsInf(c.Speed, 0) || c.Speed <= 0 {
		return Config{}, errors.New("--speed must be more than 0")
	}
	if c.Context < 16 {
		return Config{}, errors.New("--context must be at least 16")
	}
	if c.KeyFile == "" {
		return Config{}, errors.New("--key-file is required: the fake engine does not run without a key")
	}
	data, err := os.ReadFile(c.KeyFile)
	if err != nil {
		return Config{}, fmt.Errorf("read the key file: %w", err)
	}
	key := engine.NewSecret(strings.TrimSpace(string(data)))
	switch {
	case key.IsZero():
		return Config{}, errors.New("the key file is empty")
	case key.IsMasked():
		// The mask is what a plan shows in the place of its key. It is
		// printed in the source code, so it is not a key.
		return Config{}, errors.New("the key file holds the mask in the place of a key")
	}
	fail := Failure(c.Fail)
	if fail == failOrphan {
		fail = FailCrash
	}
	if c.CrashFile != "" {
		if fail != FailCrash {
			return Config{}, errors.New(CrashFileArg + " needs the failure crash")
		}
		// The server ends a crash at a set time. Here Run ends the process, so
		// the server stays healthy until then.
		fail = FailNone
	}
	return Config{
		Model:         c.Model,
		ContextLength: c.Context,
		Vision:        c.Vision,
		Thinking:      c.Thinking,
		Key:           key,
		LoadTime:      seconds(c.LoadTime),
		Speed:         c.Speed,
		Fail:          fail,
		CrashAfter:    seconds(c.CrashAfter),
		Clock:         systemClock{},
		// The adapter declares the feature for every build of the fake engine,
		// so the process always has it. A stream gets reports only when it asks.
		PromptProgress: true,
	}, nil
}

// Main reads a command line and runs the fake engine. It returns the exit
// code of the process. A test binary calls it to start itself again as a
// fake engine.
func Main(ctx context.Context, args []string, stderr io.Writer) int {
	if len(args) > 0 && args[0] == workerArg {
		return runWorker(ctx, args[1:], stderr)
	}
	fs := flag.NewFlagSet(Command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var cfg ProcessConfig
	if len(args) > 0 && args[0] == EarlyWorkerArg {
		cfg.EarlyWorker = true
		args = args[1:]
	}
	if len(args) > 0 && args[0] == CrashFileArg {
		if len(args) < 2 || args[1] == "" {
			fmt.Fprintf(stderr, "%s needs a path\n", CrashFileArg)
			return ExitUsage
		}
		cfg.CrashFile = args[1]
		args = args[2:]
	}
	cfg.Bind(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s takes options only\n", Command)
		return ExitUsage
	}
	return Run(ctx, cfg, stderr)
}

// Run is the fake engine process. It listens, serves until ctx ends or an
// injected failure ends it, and returns the exit code of the process:
// ExitOK after a stop, ExitRefused for settings it refuses, ExitFailed when
// it cannot listen or the injected load failure strikes, ExitCrashed for
// the injected crash, and ExitExpired when its maximum lifetime is over.
// Its log goes to stderr and holds no key, no prompt and no reply.
func Run(ctx context.Context, cfg ProcessConfig, stderr io.Writer) int {
	log := slog.New(slog.NewTextHandler(stderr, nil))
	orphan := cfg.Fail == string(failOrphan)
	conf, err := cfg.config()
	var srv *Server
	if err == nil {
		conf.Logger = log
		// One write holds one whole line, so the lines of concurrent requests do not mix.
		conf.Print = func(line string) { _, _ = stderr.Write([]byte(line + "\n")) }
		srv, err = NewServer(conf)
	}
	if err != nil {
		log.ErrorContext(ctx, "refused setting", "reason", err.Error())
		return ExitRefused
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	if err != nil {
		log.ErrorContext(ctx, "cannot listen", "error", err.Error())
		return ExitFailed
	}
	log.InfoContext(ctx, "listening", "addr", ln.Addr().String(), "model", conf.Model,
		"context", conf.ContextLength, "load_time", conf.LoadTime.String(), "fail", string(srv.cfg.Fail),
		"max_lifetime", seconds(cfg.MaxLifetime).String())

	if cfg.EarlyWorker {
		if err := startWorker(ctx, cfg, log); err != nil {
			log.ErrorContext(ctx, "the worker did not start", "error", err.Error())
		}
	}

	httpServer := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(ln) }()

	// The injected failures end the process at a set time, or at a signal.
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	failed := make(chan int, 1)
	if at, code, ok := srv.Exit(); ok {
		go func() {
			if conf.Clock.Sleep(run, at.Sub(conf.Clock.Now())) == nil {
				failed <- code
			}
		}()
	}
	if cfg.CrashFile != "" {
		go func() {
			if awaitFile(run, conf.Clock, cfg.CrashFile) == nil {
				failed <- ExitCrashed
			}
		}()
	}
	// The maximum lifetime ends the process as well. It counts from the
	// moment the engine listens.
	expired := make(chan struct{})
	if cfg.MaxLifetime > 0 {
		go func() {
			if conf.Clock.Sleep(run, seconds(cfg.MaxLifetime)) == nil {
				close(expired)
			}
		}()
	}

	select {
	case <-ctx.Done():
		srv.Close()
		grace, stop := context.WithTimeout(context.WithoutCancel(ctx), shutdownWait)
		defer stop()
		if err := httpServer.Shutdown(grace); err != nil {
			_ = httpServer.Close()
		}
		log.InfoContext(grace, "stopped")
		return ExitOK
	case code := <-failed:
		if code == ExitCrashed {
			log.ErrorContext(ctx, "fatal error: the pretend engine crashed, as it was told to")
		} else {
			log.ErrorContext(ctx, srv.loadError)
		}
		if orphan {
			if err := startWorker(ctx, cfg, log); err != nil {
				log.ErrorContext(ctx, "the worker did not start", "error", err.Error())
			}
		}
		// A process that dies closes its connections with no goodbye.
		_ = httpServer.Close()
		return code
	case <-expired:
		log.WarnContext(ctx, "the maximum lifetime is over: the engine ends by itself")
		srv.Close()
		_ = httpServer.Close()
		return ExitExpired
	case err := <-served:
		log.ErrorContext(ctx, "the listener failed", "error", err.Error())
		return ExitFailed
	}
}

// awaitFile waits until a file exists at path, or until ctx ends. It returns
// the error of ctx when ctx ended first. It opens no file, so it holds no
// handle that keeps a test from removing the folder.
func awaitFile(ctx context.Context, clock Clock, path string) error {
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		if err := clock.Sleep(ctx, crashFilePoll); err != nil {
			return err
		}
	}
}

// startWorker starts a worker process and logs its PID as "worker pid=<n>".
// The worker is not bound to ctx: it must outlive this process. It gets no
// standard stream, so it holds no pipe of this process, and a reader of the
// log does not wait for the worker to end.
func startWorker(ctx context.Context, cfg ProcessConfig, log *slog.Logger) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the program: %w", err)
	}
	life := workerLifetime(cfg.MaxLifetime)
	// The context of the worker can never end, so ending the first process
	// does not end the worker.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), self, Command, workerArg, "--"+optMaxLifetime,
		strconv.FormatFloat(life.Seconds(), 'f', -1, 64))
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the worker: %w", err)
	}
	log.InfoContext(ctx, "worker", "pid", cmd.Process.Pid)
	return cmd.Process.Release()
}

// workerLifetime returns how long a worker lives: the maximum lifetime of its
// first process, or workerDefaultLifetime when that has none.
func workerLifetime(maxLifetime float64) time.Duration {
	if maxLifetime > 0 {
		return seconds(maxLifetime)
	}
	return workerDefaultLifetime
}

// runWorker is the worker process. It listens on no port and writes nothing.
// It returns ExitExpired when its lifetime is over, and ExitOK when ctx ends
// first. A bad lifetime is a usage error.
func runWorker(ctx context.Context, args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet(Command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var cfg ProcessConfig
	cfg.Bind(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return ExitUsage
	}
	if math.IsNaN(cfg.MaxLifetime) || cfg.MaxLifetime < 0 || cfg.MaxLifetime > maxSeconds {
		return ExitUsage
	}
	if err := (systemClock{}).Sleep(ctx, workerLifetime(cfg.MaxLifetime)); err != nil {
		return ExitOK
	}
	return ExitExpired
}
