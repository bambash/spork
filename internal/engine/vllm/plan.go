package vllm

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// configName is the name of the config file in the instance folder. The
// server accepts a file that ends in ".yaml" or ".yml" only.
const configName = "config.yaml"

// ManagedKeys returns the options that Spork sets itself: the model, the
// served name, the listener, the key, the number of API server processes and
// the shutdown timeout. The list holds every spelling that the build of the
// recorded help text accepts for them, the short and the negated forms
// included.
func (a *Adapter) ManagedKeys() []string { return slices.Clone(a.classes.managed) }

// RefusedKeys returns the options that no recipe may set. The list holds
// every spelling that the build of the recorded help text accepts for them,
// the short and the negated forms included. An option that the adapter has
// not sorted is not in this list and is closed anyway: only the options in
// Capabilities.Options reach a plan.
func (a *Adapter) RefusedKeys() []string { return slices.Clone(a.classes.refused) }

// jsonOptions are the options of the schema whose value is a JSON object.
// The key is the option and the value says which keys it may hold.
func jsonOptions() map[string]map[string]bool {
	return map[string]map[string]bool{
		// The keys of the engine's EngramConfig that need no more than a
		// switch. A value is true or false.
		"engram-config": {"cpu_offload": true, "embedding_across_dp": true, "dp_shared_memory": true, "use_thp": true},
	}
}

// checkJSONOptions checks the options whose value is JSON: a text that is one
// JSON object with the allowed keys and a true or false for each.
func checkJSONOptions(options engine.Options) error {
	for key, allowed := range jsonOptions() {
		v, ok := options[key]
		if !ok {
			continue
		}
		text, _ := v.AsString()
		var obj map[string]any
		if err := json.Unmarshal([]byte(text), &obj); err != nil || obj == nil {
			return engine.NewError(CodeJSONOption, key, "option %q must be one JSON object on one line, such as {\"cpu_offload\": false}", key)
		}
		for name, val := range obj {
			if _, isBool := val.(bool); !isBool || !allowed[name] {
				return engine.NewError(CodeJSONOption, key, "option %q may hold only these keys, each true or false: %s", key, joinKeys(allowed))
			}
		}
	}
	return nil
}

// Plan returns the start of one vLLM process:
//
//	<root>\.venv\Scripts\vllm.exe serve <checkpoint> --config <file> [switches] <managed arguments>
//
// The options of the recipe that take a value go to the config file. A switch
// is written as its flag, because the engine reads a false switch in a file
// in a way that depends on the build. The managed arguments come last. The
// server puts the arguments of the file right after the checkpoint, ahead of
// the rest of the command line, and argparse keeps the last occurrence of a
// repeated option, so the managed arguments win over every line of the file
// (FlexibleArgumentParser._pull_args_from_config).
//
// The key travels in the environment (VLLM_API_KEY). The working folder is
// the root of the installation.
//
// A recipe that names no attention backend gets the default of the schema,
// TRITON_ATTN, when the build offers the option: the engine's own choice
// refuses most models on this port (field note FN-61). The instance does not
// show it as a changed setting, because it is the default.
func (a *Adapter) Plan(_ context.Context, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	if err := engine.CheckRequest(a, req); err != nil {
		return engine.LaunchPlan{}, err
	}
	if req.Model.Path == "" {
		return engine.LaunchPlan{}, engine.NewError(engine.CodeRequestInvalid, "model", "the model has no path: vLLM serves a checkpoint folder")
	}
	if !filepath.IsAbs(req.Installation.Root) {
		return engine.LaunchPlan{}, engine.NewError(engine.CodeRequestInvalid, "installation", "the installation has no root folder")
	}
	if err := checkNumbers(req.Options); err != nil {
		return engine.LaunchPlan{}, err
	}
	if err := checkJSONOptions(req.Options); err != nil {
		return engine.LaunchPlan{}, err
	}
	recipe, err := recipeEnv(req.Env)
	if err != nil {
		return engine.LaunchPlan{}, err
	}
	env, err := buildEnv(req.BaseEnv, recipe, req.Key)
	if err != nil {
		return engine.LaunchPlan{}, err
	}

	schema := a.Schema(req.Capabilities)
	switches, values := engine.Options{}, engine.Options{}
	for key, v := range req.Options {
		if _, isSwitch := v.AsBool(); isSwitch {
			switches[key] = v
		} else {
			values[key] = v
		}
	}
	withAdapterDefaults(values, schema)
	file := engine.PlanFile{
		Path:    filepath.Join(req.InstanceDir, configName),
		Content: renderConfig(values),
		Mode:    0o600,
	}
	tail := managedTail(req)
	plan := engine.LaunchPlan{
		Executable:   req.Installation.Executable,
		Args:         engine.Args([]string{"serve", req.Model.Path, "--config", file.Path}, switches, schema, tail),
		ManagedArgs:  len(tail),
		Env:          env,
		Dir:          req.Installation.Root,
		Files:        []engine.PlanFile{file},
		KeyDelivery:  engine.KeyByEnv,
		Secrets:      []engine.Secret{req.Key},
		ReadyTimeout: EngineReadyTimeout + ReadyMargin,
		Stop:         stopRule(),
	}
	if err := engine.CheckPlan(req, plan); err != nil {
		return engine.LaunchPlan{}, err
	}
	return plan, nil
}

// managedTail returns the arguments that Spork owns. One API server process
// is the only count that works with the port's start. The shutdown timeout 0
// aborts the requests that are in flight, which is right because the fleet
// stops a model only when nothing waits for it.
func managedTail(req engine.LaunchRequest) []string {
	return []string{
		"--" + optAPIServerCount, "1",
		"--" + optShutdownTimeout, "0",
		"--" + optServedModelName, req.Model.Name,
		"--host", req.Host,
		"--port", strconv.Itoa(req.Port),
	}
}

// withAdapterDefaults adds to values the settings whose default the adapter
// sets itself, because the engine's own choice does not work on this port:
// the attention backend (field note FN-61). It adds the default of the
// schema only when the recipe names no value and the build offers the
// option, so the default of the schema is what the engine gets.
func withAdapterDefaults(values engine.Options, schema engine.Schema) {
	if _, named := values[optAttentionBackend]; named {
		return
	}
	if st, ok := schema.Lookup(optAttentionBackend); ok && !st.Default.IsZero() {
		values[optAttentionBackend] = st.Default
	}
}

func joinKeys(set map[string]bool) string {
	return strings.Join(slices.Sorted(maps.Keys(set)), ", ")
}
