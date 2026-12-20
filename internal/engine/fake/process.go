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
	"strconv"
	"strings"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// Command is the name of the hidden Spork command that runs the fake engine.
const Command = "fake-engine"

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
	// Fail is the failure to inject.
	Fail string
	// CrashAfter is the time between ready and the crash, in seconds, with
	// the failure "crash".
	CrashAfter float64
	// Vision makes the engine accept images.
	Vision bool
	// MaxLifetime is the time after which the process ends by itself with
	// ExitExpired, in seconds. 0 means no limit. A test that starts an
	// engine process sets it: when the test binary is killed, the process
	// that it left behind does not stay for long.
	MaxLifetime float64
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
	fs.StringVar(&c.Fail, optFail, string(FailNone), "the failure to inject: none, load, crash, refuse or slow")
	fs.Float64Var(&c.CrashAfter, optCrashAfter, DefaultCrashAfterSeconds, "with --fail crash: the seconds between ready and the crash")
	fs.BoolVar(&c.Vision, optVision, false, "accept images")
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
	return Config{
		Model:         c.Model,
		ContextLength: c.Context,
		Vision:        c.Vision,
		Key:           key,
		LoadTime:      seconds(c.LoadTime),
		Speed:         c.Speed,
		Fail:          Failure(c.Fail),
		CrashAfter:    seconds(c.CrashAfter),
		Clock:         systemClock{},
	}, nil
}

// Main reads a command line and runs the fake engine. It returns the exit
// code of the process. A test binary calls it to start itself again as a
// fake engine.
func Main(ctx context.Context, args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet(Command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var cfg ProcessConfig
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
	conf, err := cfg.config()
	var srv *Server
	if err == nil {
		conf.Logger = log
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

	httpServer := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(ln) }()

	// The injected failures end the process at a set time.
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
			log.ErrorContext(ctx, loadFailureText)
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
