package basalt

import "github.com/bambash/spork/internal/engine"

// Schema returns the settings that a build with these capabilities accepts.
// It holds the settings of allSettings that the build prints, and a switch
// only when the build also prints the option that turns it off.
func (a *Adapter) Schema(caps engine.Capabilities) engine.Schema {
	var out engine.Schema
	for _, st := range allSettings() {
		if !caps.HasOption(st.Key) {
			continue
		}
		if st.Off != "" && !caps.HasOption(st.Off) {
			continue
		}
		out.Settings = append(out.Settings, st)
	}
	// The cache of Basalt grows only as far as a conversation does (the help
	// of max-context, and field note FN-39), so the full context of a model
	// costs no memory at the start.
	if _, ok := out.Lookup("max-context"); ok {
		out.ContextKey = "max-context"
		out.ContextGrows = true
	}
	return out
}

// The limits below are wide on purpose. The engine and the model know their
// own limits and refuse a value that is too large, and the settings check
// before a start says so. The schema only keeps out values that are never
// right: a negative count, a share above 1.
const (
	maxMiB    = 1 << 24 // 16 TiB
	maxTokens = 1 << 22
	maxCount  = 1 << 31
	maxSecond = 1 << 31
	maxSeed   = 1<<53 - 1
)

func known(f float64) engine.Opt[float64] { return engine.Known(f) }

// whole is a whole-number setting.
func whole(key string, group engine.Group, unit string, lo, hi float64, help string) engine.Setting {
	return engine.Setting{Key: key, Type: engine.TypeInt, Group: group, Unit: unit, Min: known(lo), Max: known(hi), Help: help}
}

// number is an advanced setting with a fraction.
func number(key string, unit string, lo, hi float64, help string) engine.Setting {
	return engine.Setting{Key: key, Type: engine.TypeFloat, Group: engine.GroupAdvanced, Unit: unit, Min: known(lo), Max: known(hi), Help: help}
}

// choice is a setting with a fixed list of values.
func choice(key string, group engine.Group, help string, values ...string) engine.Setting {
	return engine.Setting{Key: key, Type: engine.TypeChoice, Group: group, Choices: values, Help: help}
}

// text is an advanced setting that holds a short word or number that the engine reads
// itself, such as "auto" or "300k". The plan lets only plain characters
// through (checkValues).
func text(key string, help string) engine.Setting {
	return engine.Setting{Key: key, Type: engine.TypeString, Group: engine.GroupAdvanced, Help: help}
}

// toggle is an advanced switch that is off unless the recipe sets it.
func toggle(key string, help string) engine.Setting {
	return engine.Setting{Key: key, Type: engine.TypeBool, Group: engine.GroupAdvanced, Help: help}
}

func withDefault(st engine.Setting, v engine.Value) engine.Setting {
	st.Default = v
	return st
}

// allSettings returns every setting that a recipe may set, for a build that
// has all of them. The server reads one option of this list as a server
// option and every other as an option of the model entry: see configBlock.
//
// The defaults are the ones that the help text of the build prints. A
// setting with no default has none that is the same for every model.
func allSettings() []engine.Setting {
	const (
		simple   = engine.GroupSimple
		advanced = engine.GroupAdvanced
	)
	return []engine.Setting{
		// Simple.
		withDefault(whole("max-context", simple, "tokens", 256, maxTokens,
			"The longest conversation that the engine keeps, in tokens. The cache grows only as far as a conversation does."), engine.Int(8192)),
		choice("kv", simple,
			"How the engine stores the conversation cache. int8 takes half the memory of fp16. Each model takes its own values and refuses the others.",
			"fp16", "int8", "nvfp4", "k8v4", "k8v5", "fp8", "f32"),
		withDefault(whole("max-running", simple, "requests", 1, 64,
			"The most requests that run at once. More costs memory at the start. A model with one slot refuses a value above 1."), engine.Int(1)),
		withDefault(choice("vision", simple,
			"Image input. dynamic reads images inside the engine and keeps no memory when idle. cpu is slow and takes no video memory. The pack needs a vision part.",
			"off", "dynamic", "cpu"), engine.String("off")),
		choice("reasoning-effort", simple,
			"The default reasoning effort for requests that name none. Without it the template of the model decides.",
			"none", "low", "medium", "high", "xhigh", "max"),
		choice("drafter", simple,
			"The drafter for speculative decoding, for a pack that has two. dmtp and dflash2 do not work with a layer split. Without it the pack decides.",
			"dmtp", "dflash2", "mtp"),

		// Advanced: memory.
		whole("vram-reserve-mib", advanced, "MiB", 0, maxMiB,
			"Video memory that the engine leaves free for graphs and scratch space. Without it each model leaves its own. The engine raises a value below the floor that it needs."),
		withDefault(whole("ram-reserve-mib", advanced, "MiB", 0, maxMiB,
			"RAM that the engine leaves free for the system. 0 turns the guard off."), engine.Int(2048)),
		whole("resident-budget-gib", advanced, "GiB", 0, 1<<20,
			"At most this much of the experts is held in RAM. Without it the engine takes what fits. The engine refuses a value that leaves less than the RAM floor free."),
		text("expert-cache",
			"How many expert blobs the engine holds in video memory: a number or auto. A number that does not fit is refused."),
		withDefault(choice("ple-io", advanced,
			"How the engine reads the n-gram table of a pack that has one. direct reads from the disk. ram locks the whole table in RAM.",
			"direct", "ram"), engine.String("direct")),
		withDefault(whole("ple-row-cache", advanced, "rows", 0, maxCount,
			"The cache of fetched n-gram rows. 0 turns it off."), engine.Int(1048576)),
		withDefault(whole("ple-inflight", advanced, "reads", 1, maxCount,
			"The number of disk reads of the n-gram table that run at once."), engine.Int(256)),
		whole("kv-resident", advanced, "cells", 0, maxTokens,
			"Keep this many cells of the cache in video memory and the rest in locked RAM. 0 keeps all in video memory. Some models take a minimum, and k8v4 does not work with it."),
		withDefault(text("kv-pool",
			"How the conversation cache is backed: on grows with the conversations, full holds the whole size from the start, or a number of tokens is a floor that is held."), engine.String("on")),
		toggle("mmap-experts",
			"Map the experts from the file instead of copying them into RAM. Speed then depends on the file cache of the system."),
		toggle("no-pool",
			"Skip the pool of CPU workers for the experts. The engine then uses the GPU only."),
		whole("pool-workers", advanced, "workers", 0, 1024,
			"The number of CPU workers for the experts. 0 lets the engine choose."),
		withDefault(choice("pool-affinity", advanced,
			"Which cores size the pool of workers. auto uses the performance cores minus one plus the efficiency cores.",
			"all", "auto", "p-cores"), engine.String("auto")),

		// Advanced: speed.
		text("prefill",
			"The size of the chunks that prompts are read in: a number, auto, or auto: with a ceiling. The default is auto."),
		withDefault(number("prefill-cpu-share", "", 0, 1,
			"The share of the streamed prompt experts that the CPU computes. 0 lets the GPU stream them all."), engine.Float(0.6)),
		whole("spec", advanced, "tokens", 0, 1024,
			"The longest window of speculative decoding. 0 or 1 turns it off. Without it the drafter of the pack decides."),
		withDefault(whole("suffix-draft", advanced, "tokens", 0, 1024,
			"Draft from an earlier repeat of the last tokens of the context. 0 uses the drafter only."), engine.Int(3)),
		withDefault(whole("mtp-window", advanced, "cells", 0, maxTokens,
			"The window that the drafter attends to. 0 means every cell."), engine.Int(32768)),
		withDefault(whole("stall-seconds", advanced, "s", 0, maxSecond,
			"End and restart the engine when a request makes no progress for this long. 0 never does. Raise it when prompts read experts from the disk."), engine.Int(60)),
		// Linux only: see linuxOnly.
		withDefault(whole("idle-sleep", advanced, "s", 0, maxSecond,
			"After this many seconds without a request, Basalt frees the GPU memory of the model. Its copy in RAM and the conversations stay. The next request wakes the model and takes longer. 0 turns it off. The model stays awake when the driver cannot do this, or when less than 8 GiB of RAM would stay free."), engine.Int(0)),
		choice("rope-scaling", advanced,
			"How to extend the context past the trained length. The setting is fixed at the start.",
			"none", "linear", "yarn"),
		number("rope-scale", "", 0, 1024, "The extension factor for linear and yarn scaling."),
		whole("yarn-orig-ctx", advanced, "tokens", 0, maxTokens, "The trained context that yarn scaling aims at. 0 uses the one of the model."),

		// Advanced: caches.
		withDefault(whole("prompt-cache", advanced, "checkpoints", 0, 1024,
			"The conversation checkpoints that the engine keeps between requests. Each takes about 118 MB of RAM. 0 reads every prompt from the start."), engine.Int(6)),
		withDefault(whole("prompt-cache-every", advanced, "tokens", 0, maxTokens,
			"Also take a checkpoint every this many new prompt tokens. 0 turns it off."), engine.Int(16384)),
		withDefault(whole("prompt-cache-root", advanced, "tokens", 0, maxTokens,
			"Take a checkpoint at the first turn of a prompt of at least this many tokens. 0 never does."), engine.Int(2048)),
		withDefault(whole("checkpoint-pool-mib", advanced, "MiB", 0, maxMiB,
			"Locked RAM that the checkpoints share, held from the start."), engine.Int(4096)),
		withDefault(whole("conversation-cache-mib", advanced, "MiB", 0, maxMiB,
			"RAM budget for parked conversations, held locked while they stay parked. 0 turns it off."), engine.Int(0)),
		withDefault(whole("conversation-cache-prefault-mib", advanced, "MiB", 0, maxMiB,
			"Background RAM buffers for parking."), engine.Int(0)),
		withDefault(whole("conversation-cache-slots", advanced, "conversations", 0, maxCount,
			"The most conversations that stay parked."), engine.Int(4)),
		withDefault(whole("conversation-cache-min-free-mib", advanced, "MiB", 0, maxMiB,
			"The RAM floor that parking leaves free."), engine.Int(2560)),
		withDefault(whole("conversation-cache-min-tokens", advanced, "tokens", 0, maxCount,
			"Park only conversations of at least this many tokens."), engine.Int(0)),
		withDefault(whole("conversation-cache-disk-mib", advanced, "MiB", 0, maxMiB,
			"Park conversations on the disk, up to this much. They survive a restart. 0 turns it off. The engine writes them when it ends, so a stop takes longer."), engine.Int(0)),
		whole("conversation-cache-disk-min-tokens", advanced, "tokens", 0, maxCount,
			"The disk tier stores only conversations of at least this many tokens. Without it the model decides."),
		withDefault(whole("conversation-cache-disk-queue-mib", advanced, "MiB", 0, maxMiB,
			"The RAM that conversations on their way to the disk may hold at one time."), engine.Int(4096)),
		withDefault(choice("conversation-cache-eviction", advanced,
			"Which parked conversation leaves the RAM cache first. lru drops the oldest. value drops the one that saves the least prefill for its RAM.",
			"lru", "value"), engine.String("lru")),

		// Advanced: the server.
		withDefault(toggle("fit-max-tokens",
			"Clamp max_tokens to the room left in the context. Without it a request that asks for too much gets an error."), engine.Bool(false)),
		withDefault(engine.Setting{
			Key: "grammar", Type: engine.TypeBool, Group: advanced, Off: "no-grammar",
			Help: "Hold every tool call and JSON response format to a grammar in the engine.",
		}, engine.Bool(true)),
		withDefault(choice("more-samplers", advanced,
			"on lets a request set tfs, typical, top_a, xtc, dynatemp and smoothing. off refuses such a request.",
			"on", "off"), engine.String("off")),
		withDefault(choice("gbnf-grammar", advanced,
			"on lets a request bring its own grammar or JSON schema. off refuses such a request.",
			"on", "off"), engine.String("off")),
		withDefault(choice("script-filter", advanced,
			"Suppress text in another script than the prompt's. ban-cjk bans Chinese, Korean and Japanese text. ban-latin keeps Latin text in code only.",
			"off", "auto", "ban-cjk", "ban-latin"), engine.String("off")),
		toggle("media-cache", "Reuse image embeddings with vision dynamic."),
		whole("reasoning-budget-tokens", advanced, "tokens", 0, maxTokens,
			"The default thinking budget for requests that name none. At the budget the thinking closes and the answer starts. 0 means none."),
		withDefault(whole("thinking-loop-tokens", advanced, "tokens", 0, maxCount,
			"End the thinking when the model repeats one token this many times in a row. 0 never does."), engine.Int(256)),
		whole("thinking-max-codeblocks", advanced, "blocks", 0, maxCount,
			"End the thinking once it holds this many fenced code blocks. 0 turns it off."),
		toggle("force-call-on-reopen",
			"When tools are offered and the model opens a second thinking block before it says anything, close it and force a tool call."),
		text("answer-room",
			"The tokens kept for closing the thinking and the answer: a number or auto."),
		whole("video-max-tokens", advanced, "tokens", 64, 262144,
			"The most image tokens that one video may take over all its frames. Without it the model decides."),
		withDefault(whole("max-queue", advanced, "requests", 0, maxCount,
			"The most requests that wait for their turn. One more gets a 429. 0 means no limit."), engine.Int(0)),
		withDefault(number("queue-timeout", "s", 0, maxSecond,
			"The longest that a request waits for its turn. Then it gets a 503. 0 means no limit."), engine.Float(0)),
		whole("min-free-vram-mib", advanced, "MiB", 0, maxMiB,
			"Load an unloaded model only when this much video memory is free. Otherwise the answer is a 503."),
		withDefault(whole("max-payload-mib", advanced, "MiB", 1, maxMiB,
			"The largest request body that the server reads. A larger one gets a 413."), engine.Int(256)),

		// Advanced: the sampling defaults of requests that leave a value out.
		number("temperature", "", 0, 10,
			"The default temperature. 0 is greedy. A higher value is more random."),
		number("top-p", "", 0, 1, "The default top_p cutoff. 1 turns it off."),
		whole("top-k", advanced, "tokens", 0, 1<<20, "The default top_k. 0 turns it off."),
		number("min-p", "", 0, 1, "The default min_p. 0 turns it off."),
		number("presence-penalty", "", -2, 2, "The default presence penalty."),
		number("frequency-penalty", "", -2, 2, "The default frequency penalty."),
		number("repetition-penalty", "", 0, 10, "The default repetition penalty. 1 turns it off."),
		whole("penalty-last-n", advanced, "tokens", 0, 4096, "The window that the penalties look back over."),
		whole("seed", advanced, "", 0, maxSeed, "A fixed seed for the random draw of requests that name none."),
		number("thinking-temperature", "", 0, 10,
			"The temperature inside the thinking block. The temperature applies after it."),
	}
}

// serverBlock lists the settings that the config file takes in its "server"
// block. Every other setting belongs to a model entry.
func serverBlock() map[string]bool {
	return map[string]bool{
		"more-samplers": true, "gbnf-grammar": true, "thinking-temperature": true, "max-queue": true,
		"queue-timeout": true, "max-payload-mib": true, "force-call-on-reopen": true,
	}
}

// AllSettings returns every setting that the engine can print, whatever the
// build prints and whatever the system is. Schema keeps only the settings of
// the build's options, and the capabilities keep only the settings of the
// system. A test
// uses AllSettings to check that every key has a fit classification.
func AllSettings() []engine.Setting { return allSettings() }
