package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/integrations"
)

// launchAPI is what launch asks of the daemon. *client.Client has these
// methods.
type launchAPI interface {
	Do(ctx context.Context, method, path string, in, out any) error
	Close()
}

// launchDeps are the parts of launch that tests replace.
type launchDeps struct {
	layout   func() (config.Layout, error)
	home     func() (string, error)
	api      func(config.Layout) (launchAPI, error)
	lookPath func(string) (string, error)
	run      func(cmd *exec.Cmd) error
	environ  func() []string
	tools    func() []integrations.Tool
	// poll is the time between two looks at the fleet while a model loads.
	poll time.Duration
	// wait is the longest time that a load may take.
	wait time.Duration
}

// launchExit carries the exit code of the tool. Its message is empty, so
// the root prints nothing more.
type launchExit struct{ code int }

func (e launchExit) Error() string { return "" }

// ExitCode returns the exit code of the tool.
func (e launchExit) ExitCode() int { return e.code }

// launchError is a message for the user. It is not a Go error string, so
// it keeps its capital letter and its full stop.
type launchError string

func (e launchError) Error() string { return string(e) }

// keyRevokeTimeout limits the request that revokes the key of a launch.
const keyRevokeTimeout = 10 * time.Second

// childWaitDelay is the time that a tool has to end after its stop request.
// After it, the tool is killed.
const childWaitDelay = 10 * time.Second

// missingLimit is the number of looks in a row at a fleet without the
// instance that a launch waits for. Then the wait ends with an error.
const missingLimit = 5

// launchNoKey is the key variable of a launch that has no key: the gateway
// on this machine needs none while no key exists.
const launchNoKey = "spork-no-key"

// defaultLaunchDeps returns the real dependencies.
func defaultLaunchDeps() *launchDeps {
	return &launchDeps{
		layout: func() (config.Layout, error) {
			layout, _, err := loadConfig()
			return layout, err
		},
		home: os.UserHomeDir,
		api: func(layout config.Layout) (launchAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		lookPath: exec.LookPath,
		run:      func(cmd *exec.Cmd) error { return cmd.Run() },
		environ:  os.Environ,
		tools:    integrations.Registry,
		poll:     time.Second,
		wait:     15 * time.Minute,
	}
}

// launchToolIDs lists the tools that spork launch starts, for the help.
func launchToolIDs(tools []integrations.Tool) string {
	var ids []string
	for _, t := range tools {
		if t.LaunchEnv != nil {
			ids = append(ids, t.ID)
		}
	}
	return strings.Join(ids, ", ")
}

func newLaunchCmd(deps *launchDeps) *cobra.Command {
	if deps == nil {
		deps = defaultLaunchDeps()
	}
	var model string
	cmd := &cobra.Command{
		Use:   "launch TOOL [--model MODEL] [-- ARGS...]",
		Short: "Start a coding agent with the model on Spork",
		Long: "Start a coding agent with the model that Spork serves. The tools are: " +
			launchToolIDs(deps.tools()) + ".\n\n" + modelArgHelp + "\n\n" +
			"Spork makes sure that the model is loaded. It makes an API key for this start\n" +
			"and passes it in the environment of the tool only. Nothing is written to the\n" +
			"tool's own files. The key ends when the tool ends. The exit code of the tool\n" +
			"is the exit code of this command. Arguments after -- go to the tool, after the arguments that Spork adds.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			return runLaunch(ctx, deps, args[0], model, args[1:], cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVar(&model, "model", "",
		"the model, by any name that spork load takes; the tool's settings file must already name it")
	return cmd
}

// runLaunch starts the tool with the model. Its steps are in the order of
// the plan: find the tool, reach the daemon, read the gateway address,
// read the settings file where the tool needs it, load the model, make the
// key, start the tool, and revoke the key when the tool ends.
func runLaunch(ctx context.Context, deps *launchDeps, toolID, model string, extraArgs []string, stdout, stderr io.Writer) error {
	t, ok := findLaunchTool(deps.tools(), toolID)
	if !ok {
		return usageError{fmt.Errorf("spork launch knows the tools %s", launchToolIDs(deps.tools()))}
	}

	// A variable that moves the tool's settings folder makes the file this
	// command reads the wrong one. The check reads the environment that the
	// command was given, through the same Manual check that the page uses.
	environ := deps.environ()
	if t.Manual != nil {
		home, err := deps.home()
		if err != nil {
			return fmt.Errorf("find the home folder: %w", err)
		}
		if t.Manual(home, lookupEnv(environ)) != "" {
			return launchError(t.Title + " reads its settings from another folder or file, so spork launch does not start it. Set it up by hand, as the Integrations page shows.")
		}
	}

	// From here on, Ctrl+C, a termination request or a hangup ends the wait,
	// not the process: the key is revoked when the tool has ended.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return launchError("Spork is not running, so it cannot start " + t.Title + ". Start Spork with spork start, then run this command again.")
	}
	defer api.Close()

	var gw apitypes.GatewaySettings
	if err := api.Do(ctx, http.MethodGet, "/api/v1/settings/gateway", nil, &gw); err != nil {
		return fmt.Errorf("read the gateway settings: %w", err)
	}
	if len(gw.ClientURLs) == 0 {
		return launchError("The gateway is not listening.")
	}
	origin := strings.TrimSuffix(gw.ClientURLs[0], "/v1")

	if t.LaunchNeedsFile {
		home, err := deps.home()
		if err != nil {
			return fmt.Errorf("find the home folder: %w", err)
		}
		doc, exists, err := t.ReadFile(home)
		if err != nil {
			return fmt.Errorf("read the settings of %s: %w", t.Title, err)
		}
		target, _ := t.TestTarget(doc)
		if !exists || target.Origin == "" {
			return launchError("Set up " + t.Title + " on the Integrations page first, or copy its settings by hand.")
		}
		if target.Origin != origin {
			return launchError("The gateway address changed since " + t.Title + " was set up. Set it up again on the Integrations page.")
		}
		if model != "" && model != target.Model {
			return launchError(t.Title + " uses the model " + target.Model + " from its settings file. Set it up again to change the model.")
		}
		model = target.Model
	}

	in, err := ensureModel(ctx, deps, api, model, t.LaunchNeedsFile, stderr)
	if err != nil {
		return err
	}
	served := servedNameOf(in)
	// A name that starts with a dash would be read as a flag of the tool.
	// The check comes before the key is made, so no key is left behind.
	if t.LaunchArgs != nil && strings.HasPrefix(served, "-") {
		return launchError("The model name " + served + " starts with a dash, so Spork cannot pass it to " + t.Title + " safely. Give the model another served name, then run this command again.")
	}

	var fleetKeys apitypes.GatewayKeyList
	if err := api.Do(ctx, http.MethodGet, "/api/v1/gateway/keys", nil, &fleetKeys); err != nil {
		return fmt.Errorf("list the API keys: %w", err)
	}
	key := launchNoKey
	if len(fleetKeys.Keys) > 0 || gw.LAN {
		created, err := createLaunchKey(ctx, api, t)
		if err != nil {
			return err
		}
		key = created.Value
		defer revokeLaunchKey(api, created.Key.ID, created.Key.Name, stderr)
	}

	set := integrations.Settings{Origin: origin, Key: key, Model: served, ContextLength: in.ContextLength}
	childEnv := mergeEnv(environ, t.LaunchEnv(set))
	args := extraArgs
	if t.LaunchArgs != nil {
		args = append(t.LaunchArgs(set), extraArgs...)
	}

	path, err := deps.lookPath(t.Program)
	if err != nil {
		return launchError(t.Program + " is not on the search path. Install " + t.Title + " first.")
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Cancel = func() error {
		// Windows cannot send an interrupt to a process; there the kill is
		// the stop.
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = childWaitDelay
	cmd.Env = childEnv
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := deps.run(cmd); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return launchExit{code: exitErr.ExitCode()}
		}
		return fmt.Errorf("run %s: %w", t.Title, err)
	}
	return nil
}

// lookupEnv returns a function that reads a variable from a list of
// NAME=value entries. It is the environment of the command, not the
// environment of the process.
func lookupEnv(environ []string) func(string) string {
	return func(name string) string {
		for _, kv := range environ {
			k, v, ok := strings.Cut(kv, "=")
			if ok && strings.EqualFold(k, name) {
				return v
			}
		}
		return ""
	}
}

// findLaunchTool returns the tool with the ID, when it has a launch.
func findLaunchTool(tools []integrations.Tool, id string) (integrations.Tool, bool) {
	for _, t := range tools {
		if t.ID == id && t.LaunchEnv != nil {
			return t, true
		}
	}
	return integrations.Tool{}, false
}

// ensureModel returns a ready instance that serves model, or the first
// ready instance when model is "". It starts the model through the daemon
// when no ready instance serves it, and waits for the load.
//
// When fromFile is set, model is the name in the tool's settings file. Such a
// name must name a model exactly. A start of a name would load another model
// than the one the tool asks for.
func ensureModel(ctx context.Context, deps *launchDeps, api launchAPI, model string, fromFile bool, stderr io.Writer) (apitypes.Instance, error) {
	var fleet apitypes.FleetResponse
	if err := api.Do(ctx, http.MethodGet, "/api/v1/fleet", nil, &fleet); err != nil {
		return apitypes.Instance{}, fmt.Errorf("read the fleet: %w", err)
	}
	for _, in := range fleet.Instances {
		if in.State == apitypes.InstanceReady && (model == "" || in.ServedName == model || in.Model == model) {
			return in, nil
		}
	}
	if model == "" {
		return apitypes.Instance{}, launchError("No model is loaded. Pass --model, or load a model on the Models page.")
	}

	// The name is matched as spork load matches it. The start route takes
	// only IDs, so the request holds the ID of the model that the name fits.
	var list apitypes.ModelsResponse
	if err := api.Do(ctx, http.MethodGet, "/api/v1/models", nil, &list); err != nil {
		return apitypes.Instance{}, fmt.Errorf("list the models: %w", err)
	}
	refs := modelRefs(list.Models, fleet.Instances)
	ref, err := matchModel(refs, model)
	if err != nil {
		// The exit code of this command is the one of the tool, or 1.
		return apitypes.Instance{}, launchError(err.Error())
	}
	if fromFile && !namesExactly(ref, model) {
		return apitypes.Instance{}, launchError(unknownModel(model, servable(refs)).Error())
	}
	for _, in := range fleet.Instances {
		if in.State == apitypes.InstanceReady && in.Model == ref.ID {
			return in, nil
		}
	}

	fmt.Fprintf(stderr, "spork: loading %s...\n", model)
	var started apitypes.Instance
	req := apitypes.StartInstanceRequest{Model: ref.ID}
	if err := api.Do(ctx, http.MethodPost, "/api/v1/fleet/instances", req, &started); err != nil {
		return apitypes.Instance{}, fmt.Errorf("start the model %s: %w", model, err)
	}
	return waitForInstance(ctx, deps, api, started)
}

// namesExactly reports whether text is one of the names of ref: its ID, its
// served name, its short name, or its display name without regard to case.
func namesExactly(ref modelRef, text string) bool {
	return text == ref.ID || text == ref.ServedName || text == ref.Alias || strings.EqualFold(text, ref.Name)
}

// waitForInstance looks at the fleet until the started instance is ready. It
// returns an error when the load fails, stops or takes longer than deps.wait.
// The texts are those of spork load. The seed is the instance that the start
// answered, and it names the load when the first look fails.
func waitForInstance(ctx context.Context, deps *launchDeps, api launchAPI, seed apitypes.Instance) (apitypes.Instance, error) {
	wctx, cancel := context.WithTimeout(ctx, deps.wait)
	defer cancel()
	last := seed
	missing := 0
	for {
		var fleet apitypes.FleetResponse
		if err := api.Do(wctx, http.MethodGet, "/api/v1/fleet", nil, &fleet); err != nil {
			if wctx.Err() != nil {
				return apitypes.Instance{}, launchWaitEnd(ctx, api, last)
			}
			return apitypes.Instance{}, fmt.Errorf("read the fleet: %w", err)
		}
		inst, found := instanceByID(fleet.Instances, seed.ID)
		if found {
			missing = 0
			last = inst
			switch inst.State {
			case apitypes.InstanceReady:
				return inst, nil
			case apitypes.InstanceFailed, apitypes.InstanceStopped:
				return apitypes.Instance{}, launchError(loadFailure(inst).Error())
			}
		} else if missing++; missing >= missingLimit {
			return apitypes.Instance{}, launchError(loadMissing(last).Error())
		}
		select {
		case <-wctx.Done():
			return apitypes.Instance{}, launchWaitEnd(ctx, api, last)
		case <-time.After(deps.poll):
		}
	}
}

// launchWaitEnd is the error of a wait that ended before the load did. A
// Ctrl+C on ctx is told apart from the time limit: after a Ctrl+C the command
// reads the load once, the way spork load does, and says how it ended.
func launchWaitEnd(ctx context.Context, api launchAPI, last apitypes.Instance) error {
	if ctx.Err() == nil {
		return launchError(loadTimeout(last).Error())
	}
	read := func(c context.Context) ([]apitypes.Instance, error) {
		var fleet apitypes.FleetResponse
		err := api.Do(c, http.MethodGet, "/api/v1/fleet", nil, &fleet)
		return fleet.Instances, err
	}
	_, err := interruptedRead(read, 0, last, false)
	return launchError(err.Error())
}

// createLaunchKey makes the key of one start. Its value is returned once
// and is never printed.
func createLaunchKey(ctx context.Context, api launchAPI, t integrations.Tool) (apitypes.GatewayKeyCreated, error) {
	var created apitypes.GatewayKeyCreated
	req := apitypes.GatewayKeyCreateRequest{Name: t.Title + " launch", Scope: apitypes.GatewayScopeInferenceModels}
	if err := api.Do(ctx, http.MethodPost, "/api/v1/gateway/keys", req, &created); err != nil {
		return apitypes.GatewayKeyCreated{}, fmt.Errorf("create the API key of %s: %w", t.Title, err)
	}
	return created, nil
}

// revokeLaunchKey revokes the key of a start. A failure is a sentence for
// the user, because the key stays until someone revokes it.
func revokeLaunchKey(api launchAPI, id, name string, stderr io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), keyRevokeTimeout)
	defer cancel()
	if err := api.Do(ctx, http.MethodDelete, "/api/v1/gateway/keys/"+id, nil, nil); err != nil {
		fmt.Fprintf(stderr, "spork: revoke the API key %s on the Settings page.\n", name)
	}
}

// mergeEnv returns the parent environment without the variables that set
// sets, followed by the variables of set.
func mergeEnv(parent []string, set [][2]string) []string {
	out := make([]string, 0, len(parent)+len(set))
	for _, kv := range parent {
		name, _, _ := strings.Cut(kv, "=")
		if overridden(name, set) {
			continue
		}
		out = append(out, kv)
	}
	for _, kv := range set {
		out = append(out, kv[0]+"="+kv[1])
	}
	return out
}

// overridden reports whether name is one of the variables of set. Windows
// names are not case sensitive.
func overridden(name string, set [][2]string) bool {
	for _, kv := range set {
		if kv[0] == name || (runtime.GOOS == "windows" && strings.EqualFold(kv[0], name)) {
			return true
		}
	}
	return false
}

// servedNameOf is the name under which the daemon serves an instance.
func servedNameOf(in apitypes.Instance) string {
	if in.ServedName != "" {
		return in.ServedName
	}
	return in.Model
}
