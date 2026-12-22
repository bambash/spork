package llamacpp

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// Codes of the adapter's own errors. They are stable.
const (
	// CodeHelpUnreadable means that the build did not print a help text that
	// the adapter can read, so what the build can do is not known.
	CodeHelpUnreadable engine.Code = "llamacpp_help_unreadable"
	// CodeGPUShareUnknown means that a recipe asks for an expert cache
	// relative to the GPU share, and the machine layer does not know the
	// share yet. Try again after the machine has been read.
	CodeGPUShareUnknown engine.Code = "llamacpp_gpu_share_unknown"
)

// The features of a build. Each one comes from an option that the build
// prints, and never from the version number or the channel.
const (
	// FeatureExpertCache means that the build keeps hot MoE experts in a GPU
	// cache of a fixed size (moe-cache-mib).
	FeatureExpertCache = "expert-cache"
	// FeatureExpertCacheRelative means that a recipe can size that cache
	// relative to the GPU share (SettingExpertCacheReserve).
	FeatureExpertCacheRelative = "expert-cache-relative"
	// FeatureVision means that the build takes a projector file for images.
	FeatureVision = "vision"
	// FeatureSwitchNoUI, FeatureSwitchNoWebUI and FeatureSwitchOffline mean
	// that the build prints the switch that the managed tail of a plan uses
	// to turn off the built-in chat app, in its newer and in its older
	// spelling, and to turn off the network. A plan uses the switches that its
	// build prints and no others.
	FeatureSwitchNoUI    = "switch-no-ui"
	FeatureSwitchNoWebUI = "switch-no-webui"
	FeatureSwitchOffline = "switch-offline"
)

// SettingExpertCacheReserve is the name of the relative expert cache in a
// recipe. It is a setting of Spork and no option of the engine: a plan turns
// it into moe-cache-mib. It is in Capabilities.Options of a build that prints
// moe-cache-mib, because the contract checks every name of a recipe against
// that list.
const SettingExpertCacheReserve = "spork-moe-cache-reserve-mib"

// Survey is what the adapter learned from the help text of one build.
type Survey struct {
	// Capabilities is what Capabilities returns.
	Capabilities engine.Capabilities
	// Options counts the options of the build by class. An option counts once,
	// under the strictest class of its spellings.
	Options map[Class]int
	// UnsortedOptions is the number of options that have at least one
	// spelling that this release has never sorted. Such an option is closed.
	UnsortedOptions int
	// Unsorted lists those spellings, without the dashes in front.
	Unsorted []string
	// Skipped is the number of lines of the help text that the parser could
	// not place.
	Skipped int
}

// Capabilities reads what a build can do from its help text. The options
// that it lists are the ones that the build prints and that this release has
// sorted as settings or as free options. Another option of the build is
// closed until a release sorts it (Survey counts them).
func (a *Adapter) Capabilities(ctx context.Context, inst engine.Installation) (engine.Capabilities, error) {
	s, err := a.Survey(ctx, inst)
	return s.Capabilities, err
}

// Survey runs the program with --help and nothing else, and reads the table
// of options that it prints.
func (a *Adapter) Survey(ctx context.Context, inst engine.Installation) (Survey, error) {
	if inst.Engine != engine.LlamaCpp {
		return Survey{}, engine.NewError(engine.CodeRequestInvalid, "installation",
			"the installation belongs to the engine %q, not to llama.cpp", inst.Engine)
	}
	// A relative path would be looked up in the search path, and could start
	// another program.
	if !filepath.IsAbs(inst.Executable) {
		return Survey{}, engine.NewError(engine.CodeRequestInvalid, "installation",
			"the installation does not name its program by an absolute path")
	}
	out, err := a.run(ctx, inst.Executable, []string{"--help"}, a.helpTimeout)
	switch {
	case errors.Is(err, ErrTimedOut):
		return Survey{}, engine.NewError(CodeHelpUnreadable, "",
			"llama-server did not print its help text in time: check that the copy runs")
	case err != nil:
		if ctx.Err() != nil {
			return Survey{}, ctx.Err()
		}
		return Survey{}, engine.NewError(CodeHelpUnreadable, "",
			"llama-server did not run to print its help text: check that the copy runs")
	}
	// The text goes to standard output. Some builds could print it to the
	// other stream, so both are read.
	table := ParseHelp(string(out.Stdout))
	if len(table.Options) == 0 {
		table = ParseHelp(string(out.Stderr))
	}
	if len(table.Options) == 0 {
		return Survey{}, engine.NewError(CodeHelpUnreadable, "",
			"llama-server printed no table of options that Spork can read: the copy may be of another program or of a build that Spork does not know")
	}
	s := a.survey(table)
	if s.UnsortedOptions > 0 {
		a.log.Warn("this llama.cpp build has options that this release of Spork has not sorted; they stay closed",
			"unsorted_options", s.UnsortedOptions, "spellings", s.Unsorted)
	}
	return s, nil
}

// survey sorts the table of a build.
func (a *Adapter) survey(t Table) Survey {
	s := Survey{Options: make(map[Class]int), Skipped: t.Skipped}
	var offered []string
	// withheld holds the spellings of options that are not offered. A build
	// that printed one of them for another option as well would otherwise
	// open it.
	withheld := make(map[string]bool)
	has := make(map[string]bool)
	for _, o := range t.Options {
		long := o.Long()
		for _, name := range long {
			has[name] = true
		}
		class, unsorted := a.sorting.optionClass(long)
		if len(unsorted) > 0 {
			s.UnsortedOptions++
			s.Unsorted = append(s.Unsorted, unsorted...)
			for _, name := range long {
				withheld[name] = true
			}
			continue
		}
		s.Options[class]++
		if !class.offered() {
			for _, name := range long {
				withheld[name] = true
			}
			continue
		}
		for _, name := range long {
			if c, _ := a.sorting.Of(name); c.offered() {
				offered = append(offered, name)
			}
		}
	}
	slices.Sort(s.Unsorted)
	s.Unsorted = slices.Compact(s.Unsorted)
	offered = slices.DeleteFunc(offered, func(name string) bool { return withheld[name] })

	var features []string
	if slices.Contains(offered, "moe-cache-mib") {
		features = append(features, FeatureExpertCache, FeatureExpertCacheRelative)
		offered = append(offered, SettingExpertCacheReserve)
	}
	if has["mmproj"] {
		features = append(features, FeatureVision)
	}
	// No option names the request field. cache-ram is newer than the field,
	// so a build that prints it takes the field.
	if has["cache-ram"] {
		features = append(features, engine.FeaturePromptProgress)
	}
	for _, sw := range []struct{ name, feature string }{
		{"no-ui", FeatureSwitchNoUI}, {"no-webui", FeatureSwitchNoWebUI}, {"offline", FeatureSwitchOffline},
	} {
		if has[sw.name] {
			features = append(features, sw.feature)
		}
	}
	s.Capabilities = engine.NewCapabilities(offered, features, apis())
	return s
}

// optionClass returns the class of a whole option from the class of each of
// its long spellings, and the spellings that are unsorted. The strictest
// class wins, so a spelling that was added to an option cannot open it.
func (s Sorting) optionClass(long []string) (Class, []string) {
	var unsorted []string
	var classes []Class
	for _, name := range long {
		c, ok := s.Of(name)
		if !ok {
			unsorted = append(unsorted, name)
			continue
		}
		classes = append(classes, c)
	}
	if len(unsorted) > 0 {
		return ClassClosed, unsorted
	}
	for _, c := range []Class{ClassRefused, ClassManaged, ClassClosed} {
		if slices.Contains(classes, c) {
			return c, nil
		}
	}
	switch {
	case slices.Contains(classes, ClassSchema):
		return ClassSchema, nil
	case slices.Contains(classes, ClassFree):
		return ClassFree, nil
	}
	// No long spelling, or only aliases.
	return ClassAlias, nil
}

// ArchitectureTable says where the copy keeps the architecture names that it
// knows. The server loads its code from its library, and a static build keeps
// the names in the executable, so all three files are read. The anchors are
// names that every release of llama.cpp knows. In the tokenizer and chat-template
// sources of b13595, which were read, they do not occur, while many other
// architecture names do. A name that a linker can store as the end of a longer
// one, such as qwen2, is no anchor.
func (a *Adapter) ArchitectureTable(inst engine.Installation) engine.ArchitectureTable {
	dir := filepath.Dir(inst.Executable)
	return engine.ArchitectureTable{
		Files:   []string{filepath.Join(dir, "llama.dll"), filepath.Join(dir, serverLibrary), inst.Executable},
		Anchors: []string{"gemma2", "qwen2moe", "mamba", "starcoder2", "nomic-bert", "gptneox"},
	}
}

// apis returns the routes that every build of this age has. The embeddings
// route works only in a server that was started for embeddings, and a build
// cannot say that per start, so it is not listed.
func apis() []engine.API {
	return []engine.API{
		engine.APIOpenAIChat, engine.APIOpenAICompletions, engine.APIOpenAIResponses,
		engine.APIAnthropicMessages, engine.APIAnthropicCountTokens,
	}
}

// helpTimeout and versionTimeout bound the two questions to the program. The
// program loads its libraries first, and a cold disk makes that slow.
const (
	defaultHelpTimeout    = 20 * time.Second
	defaultVersionTimeout = 10 * time.Second
)
