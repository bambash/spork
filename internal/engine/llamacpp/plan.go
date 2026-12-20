package llamacpp

import (
	"context"
	"path/filepath"
	"strconv"

	"github.com/bambash/spork/internal/engine"
)

// optMoECacheMiB is the option that sizes the GPU cache of experts.
const optMoECacheMiB = "moe-cache-mib"

// Plan turns a launch request into the start of one llama-server process:
//
//	<executable> --model <first file> [--mmproj <file>] <options> <managed tail>
//
// The tail is the served name, the metrics switch, the switches that turn off
// the built-in chat app and the network where the build prints them, then the
// host and the port. The key travels in LLAMA_API_KEY.
//
// The server takes the last occurrence of an option that holds one value (the
// handler of an option runs again for each occurrence), so the tail beats the
// rest of the line. The adapter does not depend on that: a recipe cannot name
// any spelling of an option in the tail, because ManagedKeys lists them all.
// The server reads an environment variable for an option too, and the
// command line wins over it. The plan's environment holds no such variable
// from the Spork process in any case.
func (a *Adapter) Plan(_ context.Context, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	if err := engine.CheckRequest(a, req); err != nil {
		return engine.LaunchPlan{}, err
	}
	// The capabilities of a request may come from a record that an older
	// release of Spork wrote, or from a caller that made them up. The table of
	// this release is the allow-list, whatever they say.
	for _, key := range req.Options.Keys() {
		if class, sorted := a.sorting.Of(key); key != SettingExpertCacheReserve && (!sorted || !class.offered()) {
			return engine.LaunchPlan{}, engine.NewError(engine.CodeOptionUnknown, key,
				"option %q is not an option that this release of Spork offers for llama.cpp", key)
		}
	}
	if req.Model.Path == "" {
		return engine.LaunchPlan{}, engine.NewError(engine.CodeRequestInvalid, "model", "the model has no file to load")
	}
	options := req.Options.Clone()
	if err := resolveExpertCache(options, req.Machine); err != nil {
		return engine.LaunchPlan{}, err
	}

	head := []string{"--model", req.Model.Path}
	if projector := req.Model.Projector(); projector != "" {
		if !req.Capabilities.HasFeature(FeatureVision) {
			return engine.LaunchPlan{}, engine.NewError(engine.CodeRequestInvalid, "model",
				"the model needs a projector, and this build of llama.cpp prints no option for one")
		}
		head = append(head, "--mmproj", projector)
	}

	managed := []string{"--alias", req.Model.Name, "--metrics"}
	// The newer spelling comes first. A build prints one or both.
	switch {
	case req.Capabilities.HasFeature(FeatureSwitchNoUI):
		managed = append(managed, "--no-ui")
	case req.Capabilities.HasFeature(FeatureSwitchNoWebUI):
		managed = append(managed, "--no-webui")
	}
	if req.Capabilities.HasFeature(FeatureSwitchOffline) {
		managed = append(managed, "--offline")
	}
	managed = append(managed, "--host", req.Host, "--port", strconv.Itoa(req.Port))

	set := map[string]string{envKey: req.Key.Reveal()}
	// Without it, a load with a large expert cache ran out of memory.
	if size, ok := options[optMoECacheMiB].AsInt(); ok && size > 0 {
		set[envMoECacheDevice] = "0"
	}
	env, err := engine.BuildEnv(req.BaseEnv, engine.EnvSpec{Extra: req.Env, Refuse: refusedEnv(), Set: set})
	if err != nil {
		return engine.LaunchPlan{}, err
	}

	plan := engine.LaunchPlan{
		Executable:   req.Installation.Executable,
		Args:         engine.Args(head, options, a.Schema(req.Capabilities), managed),
		ManagedArgs:  len(managed),
		Env:          env,
		Dir:          filepath.Dir(req.Installation.Executable),
		KeyDelivery:  engine.KeyByEnv,
		Secrets:      []engine.Secret{req.Key},
		ReadyTimeout: defaultReadyBudget,
		Stop:         engine.StopRule{Grace: defaultStopGrace},
	}
	if err := engine.CheckPlan(req, plan); err != nil {
		return engine.LaunchPlan{}, err
	}
	return plan, nil
}

// resolveExpertCache turns the relative expert cache of a recipe into the
// option of the engine. It changes options in place.
//
// The cache gets the GPU share minus the reserve. The result is at least
// reserveFloor MiB. A recipe that also holds a fixed size is refused: the
// reserve exists so that a recipe survives a change of the share, and a fixed
// size left in beside it would silently defeat that. A share of 0 means that
// the machine layer does not know the share yet.
func resolveExpertCache(options engine.Options, m engine.Machine) error {
	v, ok := options[SettingExpertCacheReserve]
	if !ok {
		return nil
	}
	reserve, _ := v.AsInt()
	if _, fixed := options[optMoECacheMiB]; fixed {
		return engine.NewError(engine.CodeOptionValueInvalid, SettingExpertCacheReserve,
			"option %q and option %q both size the expert cache: keep one of the two", SettingExpertCacheReserve, optMoECacheMiB)
	}
	if m.GPUShareMiB <= 0 {
		return engine.NewError(CodeGPUShareUnknown, SettingExpertCacheReserve,
			"the GPU memory share is not known yet, so the expert cache cannot be sized from it. Try again after the machine has been read")
	}
	size := m.GPUShareMiB - reserve
	if size < reserveFloor {
		return engine.NewError(engine.CodeOptionValueInvalid, SettingExpertCacheReserve,
			"a reserve of %d MiB leaves an expert cache of %d MiB on a GPU share of %d MiB: the cache needs at least %d MiB",
			reserve, size, m.GPUShareMiB, reserveFloor)
	}
	delete(options, SettingExpertCacheReserve)
	options[optMoECacheMiB] = engine.Int(size)
	return nil
}
