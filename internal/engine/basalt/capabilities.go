package basalt

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/bambash/spork/internal/engine"
)

// The features that a catalog rule can ask for. Each one is true when the
// build prints the option that it stands for, and never because of a version.
const (
	// FeatureVision means that the build takes image input.
	FeatureVision = "vision"
	// FeatureDrafter means that the build has speculative decoding.
	FeatureDrafter = "drafter"
	// FeatureReasoning means that the build takes a default reasoning effort.
	FeatureReasoning = "reasoning"
	// FeatureGrammar means that the build holds tool calls and JSON formats
	// to a grammar.
	FeatureGrammar = "grammar"
	// FeatureKVStreaming means that the build can keep a part of the
	// conversation cache in locked RAM.
	FeatureKVStreaming = "kv-streaming"
	// FeatureConversationCache means that the build can park conversations in
	// RAM and on the disk.
	FeatureConversationCache = "conversation-cache"
	// FeatureConfigCheck means that the build can check a settings file
	// without a start (CheckSettings).
	FeatureConfigCheck = "config-check"
)

// Build is what Inspect reads from one build of Basalt.
type Build struct {
	// Capabilities is what a recipe may use: the options of the build that
	// this adapter has sorted as open, its features and its APIs.
	Capabilities engine.Capabilities
	// Printed counts the options that the build prints, the same option once.
	Printed int
	// Unsorted are the options that the build prints and this adapter has
	// never sorted, in order. They are closed. A new version or a fork shows
	// up here.
	Unsorted []string
	// Skipped counts the lines of the two help texts that start like an
	// option and that ParseHelp could not read.
	Skipped int
}

// Capabilities reads what a build can do from its own help texts: the engine
// flags of "basalt --help" and the server options of "basalt serve --help".
// It offers an option only when the build prints it and this adapter has
// sorted it as open (Sortings). An option that is not sorted is closed: see
// Inspect for the count.
func (a *Adapter) Capabilities(ctx context.Context, inst engine.Installation) (engine.Capabilities, error) {
	b, err := a.Inspect(ctx, inst)
	if err != nil {
		return engine.Capabilities{}, err
	}
	return b.Capabilities, nil
}

// Inspect is Capabilities with the facts about the options that stay
// closed. It logs the count of the options that are not sorted.
func (a *Adapter) Inspect(ctx context.Context, inst engine.Installation) (Build, error) {
	if inst.Engine != engine.Basalt {
		return Build{}, engine.NewError(engine.CodeRequestInvalid, "installation",
			"the installation belongs to the engine %q, not to Basalt", inst.Engine)
	}
	if !filepath.IsAbs(inst.Executable) || !filepath.IsAbs(inst.Root) {
		return Build{}, engine.NewError(engine.CodeRequestInvalid, "installation",
			"the installation does not name its program and its folder by absolute paths")
	}
	// Without its own Python environment the launcher falls back to the
	// Python of the system, which Spork never runs.
	if slices.ContainsFunc(inst.Problems, func(p engine.Problem) bool { return p.Code == ProblemPythonMissing }) {
		return Build{}, engine.NewError(engine.CodeRequestInvalid, "installation",
			"the server options of Basalt need the Python environment of the install, and it is missing")
	}
	env, err := a.scrubbedEnv()
	if err != nil {
		return Build{}, err
	}
	mainHelp, err := a.help(ctx, inst, env, nil)
	if err != nil {
		return Build{}, fmt.Errorf("read the engine flags of Basalt: %w", err)
	}
	serveHelp, err := a.help(ctx, inst, env, []string{"serve"})
	if err != nil {
		return Build{}, fmt.Errorf("read the server options of Basalt: %w", err)
	}
	engineTable, serverTable := ParseHelp(mainHelp), ParseHelp(serveHelp)
	if len(engineTable.Options) == 0 || len(serverTable.Options) == 0 {
		return Build{}, engine.NewError(engine.CodeEngineReply, "",
			"the help text of Basalt holds no options that this adapter can read")
	}

	printed := slices.Concat(engineTable.Options, serverTable.Options)
	slices.Sort(printed)
	printed = slices.Compact(printed)
	index := sortingIndex(a.goos)
	var open, unsorted []string
	for _, name := range printed {
		class := index[name].Class
		switch {
		case class == "":
			unsorted = append(unsorted, name)
		case class.open():
			open = append(open, name)
		}
	}
	b := Build{
		Capabilities: engine.NewCapabilities(open, features(printed, hasConfigCheck(mainHelp)), apis()),
		Printed:      len(printed),
		Unsorted:     unsorted,
		Skipped:      engineTable.Skipped + serverTable.Skipped,
	}
	a.log.Info("read the options of a Basalt build",
		"printed", b.Printed, "open", len(open), "unsorted", len(unsorted), "skipped_lines", b.Skipped, "unsorted_names", unsorted)
	return b, nil
}

// help runs the launcher for one help text.
func (a *Adapter) help(ctx context.Context, inst engine.Installation, env, prefix []string) (string, error) {
	program := filepath.Base(inst.Executable)
	res, err := a.runner.Run(ctx, Command{
		Path: inst.Executable, Args: append(slices.Clone(prefix), "--help"), Dir: inst.Root, Env: env,
		Timeout: helpTimeout, MaxOutput: maxOutput,
	})
	switch {
	case errors.Is(err, ErrTimeout):
		return "", fmt.Errorf("%s did not print its help in time", program)
	case err != nil:
		return "", err
	case res.ExitCode != 0:
		return "", fmt.Errorf("%s ended with the exit code %d when asked for its help", program, res.ExitCode)
	}
	// The server prints its help to the standard output and the engine to the
	// standard error, so a text is read from both.
	return string(res.Stdout) + "\n" + string(res.Stderr), nil
}

// features returns the features of a build from the options it prints.
func features(printed []string, configCheck bool) []string {
	has := func(name string) bool { return slices.Contains(printed, name) }
	var out []string
	add := func(on bool, name string) {
		if on {
			out = append(out, name)
		}
	}
	add(has("vision"), FeatureVision)
	add(has("spec"), FeatureDrafter)
	add(has("reasoning-effort"), FeatureReasoning)
	add(has("grammar"), FeatureGrammar)
	add(has("kv-resident"), FeatureKVStreaming)
	add(has("conversation-cache-mib"), FeatureConversationCache)
	// No option names the request field. health-loading is newer than the
	// field, so a build that prints it takes the field.
	add(has("health-loading"), engine.FeaturePromptProgress)
	add(configCheck, FeatureConfigCheck)
	return out
}

// ArchitectureTable says where the copy keeps the architecture names that it
// knows: in the program itself. The anchors are names that every release of
// Basalt knows.
func (a *Adapter) ArchitectureTable(inst engine.Installation) engine.ArchitectureTable {
	return engine.ArchitectureTable{
		Files:   []string{inst.Executable},
		Anchors: []string{"qwen4exp", "deepseek41", "gemma4"},
	}
}

// apis returns the APIs that the server speaks. The server has no embeddings
// route (FN-43). The routes do not depend on an option, so the list is the
// same for every build.
func apis() []engine.API {
	return []engine.API{
		engine.APIOpenAIChat, engine.APIOpenAICompletions, engine.APIOpenAIResponses,
		engine.APIAnthropicMessages, engine.APIAnthropicCountTokens,
	}
}
