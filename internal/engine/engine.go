package engine

import (
	"context"
	"slices"
)

// ID names an engine.
type ID string

// The engines that Spork knows.
const (
	Basalt   ID = "basalt"
	LlamaCpp ID = "llamacpp"
	VLLM     ID = "vllm"
	// Fake is the pretend engine for tests, demos and screenshots.
	Fake ID = "fake"
)

// Format is the form of a model on disk.
type Format string

// The model formats.
const (
	// FormatBasaltPack is one .basalt pack file.
	FormatBasaltPack Format = "basalt_pack"
	// FormatGGUF is one GGUF file or a complete split set.
	FormatGGUF Format = "gguf"
	// FormatSafetensors is a checkpoint folder with config.json and weight
	// shards.
	FormatSafetensors Format = "safetensors"
	// FormatFake is a demo model. It has no files.
	FormatFake Format = "fake"
)

// Engine is what an adapter knows about one engine. An adapter answers the
// questions below and does nothing else: it starts no process and keeps no
// state. Every method is safe for use by several goroutines.
type Engine interface {
	// ID returns the stable name of the engine.
	ID() ID

	// Name returns the name that people read, for example "llama.cpp".
	Name() string

	// Formats returns the model formats that the engine can serve.
	Formats() []Format

	// Probe looks at one folder and describes the copy of the engine in it.
	// A copy with problems comes back with its health and its problems, and
	// no error. A folder that holds no copy of this engine gives an error
	// with the code CodeNotAnInstall and the reason.
	Probe(ctx context.Context, dir string) (Installation, error)

	// Capabilities reads what a build can do from the build itself: its
	// flag table or its help text, never from a version number alone.
	Capabilities(ctx context.Context, inst Installation) (Capabilities, error)

	// Schema returns the settings that a build with these capabilities
	// accepts. It never holds a managed key or a refused key, as a setting
	// or as the option that turns a switch off.
	Schema(caps Capabilities) Schema

	// ManagedKeys returns the option names that Spork sets itself: the
	// listener, the key, the model. A recipe that sets one is refused.
	//
	// The list is flat. A name is refused only when the list holds exactly
	// that name, so the list holds every long spelling that the engine
	// accepts for such an option, each alias and each negated form
	// included.
	//
	// Where an engine takes the first occurrence of an option, this list
	// and RefusedKeys are the only guard. The managed arguments at the end
	// of a plan protect only where the last occurrence wins.
	ManagedKeys() []string

	// RefusedKeys returns the option names that no recipe may set, because
	// they would open another listener, load a script or a config file, put
	// a key on the command line, or turn on a mock mode.
	//
	// The list is flat, as the list of ManagedKeys is: it holds every long
	// spelling that the engine accepts for such an option, each alias and
	// each negated form included.
	RefusedKeys() []string

	// Plan turns a launch request into the exact start of one engine
	// process for one model. It is pure: the same request gives the same
	// plan, and the request is not changed. The plan passes CheckPlan.
	Plan(ctx context.Context, req LaunchRequest) (LaunchPlan, error)

	// Ready asks a running engine how far its load is. An engine that does
	// not answer yet is "starting", not an error. The error is not nil only
	// when ctx ended, when the endpoint cannot be used, or when the engine
	// gave an answer that cannot be read.
	Ready(ctx context.Context, ep Endpoint) (Readiness, error)

	// Metrics reads the counters of a running engine in the one schema that
	// all engines share. A number the engine does not report stays unknown.
	// A line of the reply that cannot be read is skipped and counted, and
	// does not cost the other numbers.
	Metrics(ctx context.Context, ep Endpoint) (Metrics, error)

	// ClassifyExit says why an engine process ended, from its exit code and
	// the last lines of its log.
	ClassifyExit(code int, logTail string) ExitClass
}

// Health is the state of an installation.
type Health string

// The states of an installation.
const (
	// HealthOK means that the copy can run.
	HealthOK Health = "ok"
	// HealthDegraded means that the copy can run and has a problem worth
	// showing.
	HealthDegraded Health = "degraded"
	// HealthBroken means that the copy cannot run until a problem is fixed.
	HealthBroken Health = "broken"
)

// Problem is one thing that is wrong with an installation.
type Problem struct {
	// Code is stable and machine readable, for example "library_missing".
	Code string `json:"code"`
	// Message says what is wrong and what to do, in plain words.
	Message string `json:"message"`
}

// Installation is one copy of one engine version on the disk.
type Installation struct {
	Engine  ID     `json:"engine"`
	Version string `json:"version"`
	// Root is the folder of the copy.
	Root string `json:"root"`
	// Executable is the program that a plan starts.
	Executable string `json:"executable"`
	// Managed is true when Spork downloaded the copy and may update or
	// remove it. Spork never changes a copy that it adopted.
	Managed bool `json:"managed"`
	// Channel names the source of the copy, for example "upstream".
	Channel  string    `json:"channel,omitempty"`
	Health   Health    `json:"health"`
	Problems []Problem `json:"problems,omitempty"`
}

// API is one HTTP API that an engine can speak.
type API string

// The APIs of the data plane.
const (
	APIOpenAIChat           API = "openai.chat"
	APIOpenAICompletions    API = "openai.completions"
	APIOpenAIResponses      API = "openai.responses"
	APIOpenAIEmbeddings     API = "openai.embeddings"
	APIAnthropicMessages    API = "anthropic.messages"
	APIAnthropicCountTokens API = "anthropic.count_tokens"
)

// Path returns the request path of the API, or an empty string for an API
// that this package does not know.
func (a API) Path() string {
	switch a {
	case APIOpenAIChat:
		return "/v1/chat/completions"
	case APIOpenAICompletions:
		return "/v1/completions"
	case APIOpenAIResponses:
		return "/v1/responses"
	case APIOpenAIEmbeddings:
		return "/v1/embeddings"
	case APIAnthropicMessages:
		return "/v1/messages"
	case APIAnthropicCountTokens:
		return "/v1/messages/count_tokens"
	default:
		return ""
	}
}

// APIs returns every API of the data plane.
func APIs() []API {
	return []API{
		APIOpenAIChat, APIOpenAICompletions, APIOpenAIResponses, APIOpenAIEmbeddings,
		APIAnthropicMessages, APIAnthropicCountTokens,
	}
}

// APIForPath returns the API that a request path belongs to.
func APIForPath(path string) (API, bool) {
	for _, a := range APIs() {
		if a.Path() == path {
			return a, true
		}
	}
	return "", false
}

// FeaturePromptProgress means that a streamed chat request can carry
// "return_progress": true, and that the engine then reports how much of the
// prompt it has read. An adapter sets it only when the build is known to
// take the field.
const FeaturePromptProgress = "prompt-progress"

// Capabilities is what one build of an engine can do.
type Capabilities struct {
	// Options are the option names that the build accepts, without the
	// dashes in front. An option that is not in the list is refused.
	Options []string `json:"options"`
	// Features are the named abilities of the build that a catalog rule can
	// ask for.
	Features []string `json:"features,omitempty"`
	// APIs are the HTTP APIs that the build speaks.
	APIs []API `json:"apis"`
}

// NewCapabilities returns capabilities with each list in order and without
// repeats, so two reads of one build give equal values.
func NewCapabilities(options, features []string, apis []API) Capabilities {
	return Capabilities{
		Options:  sortedSet(options),
		Features: sortedSet(features),
		APIs:     sortedSet(apis),
	}
}

func sortedSet[T ~string](in []T) []T {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// HasOption reports whether the build accepts the option.
func (c Capabilities) HasOption(name string) bool { return slices.Contains(c.Options, name) }

// HasFeature reports whether the build has the feature.
func (c Capabilities) HasFeature(name string) bool { return slices.Contains(c.Features, name) }

// Speaks reports whether the build speaks the API.
func (c Capabilities) Speaks(api API) bool { return slices.Contains(c.APIs, api) }

// FileRole says what a further file of a model is for.
type FileRole string

// The roles of a further file.
const (
	// RoleSplit is a later file of a split set. The model path is the
	// first file.
	RoleSplit FileRole = "split"
	// RoleProjector is the projector that a vision model needs.
	RoleProjector FileRole = "projector"
)

// ModelFile is one file of a model besides its path.
type ModelFile struct {
	Role FileRole `json:"role"`
	Path string   `json:"path"`
}

// ModelRef names one model and holds the facts that a plan needs.
type ModelRef struct {
	// ID is the stable ID of the model in the library.
	ID string `json:"id"`
	// Name is the served name: what a client sends in the "model" field.
	Name   string `json:"name"`
	Format Format `json:"format"`
	// Path is the pack file, the first file of a GGUF set, or the checkpoint
	// folder. A demo model has none.
	Path string `json:"path,omitempty"`
	// Extra holds the further files: the rest of a split set, a projector.
	Extra []ModelFile `json:"extra,omitempty"`
	// ContextLength is the context length of the model in tokens, or 0 when
	// it is not known.
	ContextLength int `json:"context_length,omitempty"`
	// Vision is true when the model takes images.
	Vision bool `json:"vision,omitempty"`
}

// Projector returns the path of the projector file, or an empty string.
func (m ModelRef) Projector() string {
	for _, f := range m.Extra {
		if f.Role == RoleProjector {
			return f.Path
		}
	}
	return ""
}

// SplitFiles returns the later files of a split set, in order.
func (m ModelRef) SplitFiles() []string {
	var out []string
	for _, f := range m.Extra {
		if f.Role == RoleSplit {
			out = append(out, f.Path)
		}
	}
	return out
}
