package basalt

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// Times of a plan.
const (
	// engineLoadLimit is how long the server waits for its engine to report
	// that a load is done. A manager that gives up sooner ends a healthy
	// load.
	engineLoadLimit = 15 * time.Minute
	// startAllowance covers what comes before the load: the checks of the
	// launcher, the start of Python and the checks of the server.
	startAllowance = 2 * time.Minute
	// ReadyTimeout is how long a start may take until Ready says ready.
	ReadyTimeout = engineLoadLimit + startAllowance

	// stopGrace is how long the launcher gets to end after the break event.
	// The server gives its engine 20 seconds to quit, and a little more is
	// needed for Python to end.
	stopGrace = 30 * time.Second
	// stopGraceDisk is the grace time with the disk tier of the conversation
	// cache. The engine writes the conversations that it holds before it
	// ends, and the server waits up to 300 seconds for that.
	stopGraceDisk = 330 * time.Second
)

// Plan turns a launch request into one start of the launcher:
//
//	<root>/bin/basalt serve <pack> <options of the recipe> <managed tail>
//
// Windows uses basalt.exe in the same folder.
//
// The working folder is the install root. The managed tail comes last: the
// served name, the image rule, the health rule, the key file, the host and
// the port. The key travels in a file that only the user can read, and the
// server reads its first line.
//
// The stop rule asks the first process to end, waits the grace time for the
// server and the engine to unload, and then ends the tree. On Windows the
// request is a break event to its process group, and the launcher holds its
// children in a job that ends them when it ends. On Linux no such job exists,
// and the request is a terminate signal to the process group of the first
// process. The stop then ends the tree that still runs.
//
// Basalt keeps the log of each engine process in a folder of the user's
// cache, named by a hash of the pack. The plan has no place for that folder.
func (a *Adapter) Plan(_ context.Context, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	if err := engine.CheckRequest(a, req); err != nil {
		return engine.LaunchPlan{}, err
	}
	if err := a.checkLaunch(req); err != nil {
		return engine.LaunchPlan{}, err
	}
	set, err := a.ownEnv(req.Installation.Root)
	if err != nil {
		return engine.LaunchPlan{}, err
	}
	env, err := engine.BuildEnv(req.BaseEnv, engine.EnvSpec{
		Extra: req.Env, Refuse: refusedEnv(), Set: set,
	})
	if err != nil {
		return engine.LaunchPlan{}, err
	}
	keyFile, err := engine.KeyFile(req.InstanceDir, req.Key)
	if err != nil {
		return engine.LaunchPlan{}, err
	}

	managed := []string{
		"--alias", req.Model.Name,
		"--image-remote-only",
	}
	// A build that has no such option answers a loading server with 200,
	// and Ready reads "loaded" and "loading" as well.
	if req.Capabilities.HasOption("health-loading") {
		managed = append(managed, "--health-loading", "503")
	}
	managed = append(managed,
		"--api-key-file", keyFile.Path,
		"--host", req.Host,
		"--port", strconv.Itoa(req.Port),
	)

	plan := engine.LaunchPlan{
		Executable:   req.Installation.Executable,
		Args:         engine.Args([]string{"serve", req.Model.Path}, req.Options, a.Schema(req.Capabilities), managed),
		ManagedArgs:  len(managed),
		Env:          env,
		Dir:          req.Installation.Root,
		Files:        []engine.PlanFile{keyFile},
		KeyDelivery:  engine.KeyByFile,
		Secrets:      []engine.Secret{req.Key},
		ReadyTimeout: ReadyTimeout,
		Stop:         engine.StopRule{Grace: graceFor(req.Options)},
	}
	if err := engine.CheckPlan(req, plan); err != nil {
		return engine.LaunchPlan{}, err
	}
	return plan, nil
}

// graceFor returns the grace time of the stop rule for a recipe.
func graceFor(options engine.Options) time.Duration {
	if v, ok := options["conversation-cache-disk-mib"]; ok {
		if n, ok := v.AsInt(); ok && n > 0 {
			return stopGraceDisk
		}
		if f, ok := v.AsFloat(); ok && f > 0 {
			return stopGraceDisk
		}
	}
	return stopGrace
}

// checkLaunch applies the rules of Basalt that the shared check does not
// know: the pack, the build and the characters of a value.
func (a *Adapter) checkLaunch(req engine.LaunchRequest) error {
	bad := func(key, format string, args ...any) error {
		return engine.NewError(engine.CodeRequestInvalid, key, format, args...)
	}
	if req.Model.Path == "" || !strings.EqualFold(filepath.Ext(req.Model.Path), ".basalt") {
		return bad("model", "Basalt serves a pack: the model needs the path of a .basalt file")
	}
	if req.Installation.Health == engine.HealthBroken {
		return bad("installation", "this copy of Basalt is broken and cannot start: fix its problems first")
	}
	// The launcher passes the arguments on to Python. A plan that the build
	// cannot keep safe is refused: the tail needs these options.
	for _, name := range []string{"alias", "image-remote-only", "api-key-file", "host", "port"} {
		if !req.Capabilities.HasOption(name) {
			return bad("installation", "this build of Basalt has no option %q, and a start without it would not be safe or would not listen where Spork expects", name)
		}
	}
	return checkValues(req.Options)
}

// checkValues keeps a character out of a text value that the launcher could
// read as more than one argument. The launcher builds a command line for
// Python, so a blank or a quote in a value is not a safe argument. The
// settings that hold text hold a word or a number.
func checkValues(options engine.Options) error {
	for _, key := range options.Keys() {
		text, ok := options[key].AsString()
		if !ok {
			continue
		}
		for i := 0; i < len(text); i++ {
			c := text[i]
			plain := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("._:,+-", c) >= 0
			if !plain {
				return engine.NewError(engine.CodeOptionValueInvalid, key,
					"option %q must hold letters, digits and the marks . _ : , + - only", key)
			}
		}
	}
	return nil
}
