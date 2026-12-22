package basalt

import (
	"slices"
	"sort"
)

// Class says what a recipe can do with an option of the build.
type Class string

// The classes of an option.
const (
	// ClassSchema is a setting of the schema. A recipe may set it.
	ClassSchema Class = "schema"
	// ClassOff is the option that turns a switch of the schema off. A recipe
	// sets the switch, and the plan writes this option.
	ClassOff Class = "off"
	// ClassManaged is an option that Spork sets itself.
	ClassManaged Class = "managed"
	// ClassRefused is an option that no recipe may set, because it opens a
	// way in or out of the machine.
	ClassRefused Class = "refused"
	// ClassLeftOut is an option that is known and closed for now. The reason
	// says why.
	ClassLeftOut Class = "left_out"
	// ClassUnsorted is an option that this adapter has never seen. It is
	// closed until a release of Spork sorts it.
	ClassUnsorted Class = "unsorted"
)

// Sorting is the place of one option in the allow-list.
type Sorting struct {
	// Name is the option name without the dashes.
	Name  string
	Class Class
	// Why says why the option is refused or left out. It is empty for the
	// other classes.
	Why string
}

// The names that Spork sets itself. The list holds every spelling that a
// build accepts, the negated form of a switch included. The server reads
// "--no-" for a switch only where the help text prints it, so the negated
// form of the image rule is a name for a build that may add it.
func managedList() []string {
	return []string{
		"model", "alias", "host", "port", "api-key-file",
		"image-remote-only", "no-image-remote-only", "health-loading",
	}
}

// refusedList returns the options that no recipe may set, with the reason.
// An option that the build does not print stays in the list: a later build or
// a fork may print it, and the list must hold it then.
func refusedList() []Sorting {
	var out []Sorting
	add := func(why string, names ...string) {
		for _, n := range names {
			out = append(out, Sorting{Name: n, Class: ClassRefused, Why: why})
		}
	}
	add("it loads a config file that can set every other option", "config")
	add("it puts the key on the command line", "api-key")
	add("it opens a second listener", "web-host", "web-port")
	add("it turns on the mock engine or sets what the mock engine does", "mock-engine", "script", "tokenizer")
	add("it replaces a program of the install", "python", "engine-bin", "vision-exe")
	add("it lets a caller name a file on the disk as an image", "image-dir")
	add("it lets a caller make the server fetch from a host", "image-url-host")
	add("it weakens the Host check or the origin check of the server", "allowed-host", "cors-origin")
	add("it starts a browser on the desktop", "open")
	add("it makes the server write a file at a path of the recipe", "totals-file")
	add("it prints a text and ends the program instead of serving", "help", "version", "list-flags")
	return out
}

// leftOutList returns the options that are known and closed for now, with
// the reason.
func leftOutList() []Sorting {
	var out []Sorting
	add := func(why string, names ...string) {
		for _, n := range names {
			out = append(out, Sorting{Name: n, Class: ClassLeftOut, Why: why})
		}
	}
	add("it parks a model that the engine switches away from, and one instance serves one model", "model-cache-mib")
	add("a start with it never reports ready, and the fleet has no on-demand rule yet", "lazy", "idle-unload")
	add("one instance serves one model", "max-loaded-models")
	add("Spork starts Basalt on one GPU, and a list of cards needs rules that the schema cannot say", "gpu", "gpu-mode", "gpu-share", "peer-exclusive", "peer-reserve-mib", "peer-adapt-swaps")
	add("it prints a plan and ends instead of serving", "gpu-plan", "plan-reclaim-mib")
	add("it writes the raw text of prompts and replies to the output that Spork keeps", "debug")
	add("it adds log volume that the gateway log already covers", "request-lines")
	add("it names a path on the disk, and Spork has no path rule yet",
		"expert-profile", "expert-profile-save", "draft-vocab", "control-vector-scaled", "conversation-cache-dir",
		"trace-dir", "draft-log", "image", "shared-expert-arena")
	add("it works only with --more-samplers on, which the schema cannot say",
		"tfs", "typical", "top-a", "xtc-threshold", "xtc-probability", "dynatemp-min", "dynatemp-max",
		"dynatemp-exponent", "smoothing-factor", "smoothing-curve")
	add("it changes the output of the model, and the form cannot label that yet", "relaxed-drafting", "route-tail-skip", "route-prior")
	add("it belongs to the one-shot mode of the engine",
		"tokens", "tokens-file", "max-new", "greedy", "stop-eos", "eos-ids", "image-at", "prefill-until")
	add("it is a test, a measurement or a diagnostic",
		"exp", "ple-delay-us", "dump-residual", "dump-routing", "dump-mixed", "dump-final-r", "no-capture",
		"force-zero-doorbell", "stage-timing", "graph-only", "gpu-only-full", "gpu-stages", "stats", "profile",
		"wait-stats", "gap-warnings", "decode-timing", "reproducible", "trace-ring", "trace-gap-ms",
		"spec-corrupt", "spec-oracle", "ppl-base", "ppl-out")
	add("the server adds it", "serve", "vision-external")
	add("the pack decides it, or it is an internal tuning knob that has no use case yet",
		"adapt-every", "adapt-decay", "adapt-swaps", "mtp-max-t", "dmtp-weights", "draft-experts", "turn-token",
		"tail-role-token", "image-pad-id", "no-prompt-skip", "resident-experts", "resident-cpu-experts",
		"vram-elastic", "cvec-mode", "cvec-dir", "control-vector-layer-range", "short-read",
		"rope-freq-base", "rope-freq-scale", "yarn-ext-factor", "yarn-attn-factor", "yarn-beta-fast", "yarn-beta-slow")
	add("it changes how the gateway finds the session of a request, and the gateway decides that", "session-headers")
	add("it only feeds the console of Basalt, and Spork keeps its own usage", "cost-in", "cost-out", "cost-cache-write", "cost-cache-hit", "totals-reset")
	return out
}

// linuxOnly returns the settings that Basalt offers on Linux only, with the
// reason that closes them on another system.
func linuxOnly() map[string]string {
	return map[string]string{"idle-sleep": "it works on Linux only"}
}

// Sortings returns the place of every option that this adapter knows, in
// name order: the settings of the schema and the switches that turn them
// off, the managed options, the refused options and the options that are
// left out. The list is the allow-list of Capabilities.
//
// goos is a value of runtime.GOOS. Only "linux" counts as Linux: an empty
// value, or any other system, closes the settings of linuxOnly.
func Sortings(goos string) []Sorting {
	var out []Sorting
	for _, st := range allSettings() {
		if why, ok := linuxOnly()[st.Key]; ok && goos != "linux" {
			out = append(out, Sorting{Name: st.Key, Class: ClassLeftOut, Why: why})
			continue
		}
		out = append(out, Sorting{Name: st.Key, Class: ClassSchema})
		if st.Off != "" {
			out = append(out, Sorting{Name: st.Off, Class: ClassOff})
		}
	}
	for _, name := range managedList() {
		out = append(out, Sorting{Name: name, Class: ClassManaged})
	}
	out = append(out, refusedList()...)
	out = append(out, leftOutList()...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// sortingIndex returns Sortings by name, for a system of goos.
func sortingIndex(goos string) map[string]Sorting {
	all := Sortings(goos)
	index := make(map[string]Sorting, len(all))
	for _, s := range all {
		index[s.Name] = s
	}
	return index
}

// open reports whether an option of the build reaches Capabilities.Options:
// a setting of the schema, the switch that turns one off, or an option that
// Spork sets and that a plan needs the build to have. A refused option stays
// out, so a refusal list that lost a name still leaves the option closed.
func (c Class) open() bool {
	return c == ClassSchema || c == ClassOff || c == ClassManaged
}

// refusedKeys and managedKeys return fresh lists.
func refusedNames() []string {
	var names []string
	for _, s := range refusedList() {
		names = append(names, s.Name)
	}
	slices.Sort(names)
	return names
}
