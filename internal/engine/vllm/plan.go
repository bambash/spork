package vllm

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"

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
	if err := structuredValues(values, schema, req.ModelFolders); err != nil {
		return engine.LaunchPlan{}, err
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

// structuredValues prepares the values that the config file holds. A json
// value is written in its canonical form, so the text that the user typed
// never reaches the engine. Each path value must be a folder of a model that
// the library lists. With no folders, every path is refused.
func structuredValues(values engine.Options, schema engine.Schema, folders []string) error {
	for _, key := range values.Keys() {
		st, ok := schema.Lookup(key)
		if !ok {
			continue
		}
		text, _ := values[key].AsString()
		switch st.Type {
		case engine.TypeJSON:
			canonical, err := st.JSON.Canonical(text)
			if err != nil {
				return fmt.Errorf("option %q: %w", key, err)
			}
			if err := checkPathFields(key, *st.JSON, canonical, folders); err != nil {
				return err
			}
			values[key] = engine.String(canonical)
		case engine.TypePath:
			if !engine.PathWithin(text, folders) {
				return modelPathRefused(key, "")
			}
		}
	}
	return nil
}

// checkPathFields checks each path field of a canonical JSON value against
// the model folders. The canonical text is read again, so only the value
// that is written is checked.
func checkPathFields(key string, spec engine.JSONSpec, canonical string, folders []string) error {
	var obj map[string]any
	if err := json.Unmarshal([]byte(canonical), &obj); err != nil {
		return fmt.Errorf("option %q: read the canonical JSON: %w", key, err)
	}
	for _, f := range spec.Fields {
		if f.Type != engine.JSONPath {
			continue
		}
		text, ok := obj[f.Key].(string)
		if !ok {
			continue
		}
		if !engine.PathWithin(text, folders) {
			return modelPathRefused(key, f.Key)
		}
	}
	return nil
}

// modelPathRefused is the refusal of a path that is not a model folder. The
// inner key names the field of a JSON value, and it is empty for a path
// setting.
func modelPathRefused(key, inner string) error {
	if inner == "" {
		return engine.NewError(engine.CodeOptionPathRefused, key, "option %q is not a folder of a model in your library", key)
	}
	return engine.NewError(engine.CodeOptionPathRefused, key, "option %q has the key %q with a path that is not a folder of a model in your library", key, inner)
}
