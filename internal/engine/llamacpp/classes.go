package llamacpp

import (
	"slices"
	"strings"
)

// Class says how the adapter treats one long spelling of an option.
type Class string

// The classes of a spelling. A spelling that is in none of them is unsorted,
// and the adapter treats it as closed.
const (
	// ClassSchema is a setting of the form (Schema). A recipe may set it.
	ClassSchema Class = "schema"
	// ClassFree is an option that a recipe may set and that the form does not
	// show, together with the negated forms that turn a setting off.
	ClassFree Class = "free"
	// ClassManaged is an option that Spork sets itself. A recipe may not.
	ClassManaged Class = "managed"
	// ClassRefused is an option that no recipe may set, because it opens a
	// listener, downloads, runs tools, names a file of this machine, puts a
	// secret on the command line, writes prompts, or prints and ends.
	ClassRefused Class = "refused"
	// ClassClosed is an option that the adapter does not offer. It is not
	// dangerous, or the adapter cannot say whether it is, and Spork has no use
	// for it yet. The reason is in the table.
	ClassClosed Class = "closed"
	// ClassAlias is a second name of an option that the adapter offers under
	// its first name. A recipe has one way to say a thing.
	ClassAlias Class = "alias"
)

// Classes returns every class, in the order of a report.
func Classes() []Class {
	return []Class{ClassSchema, ClassFree, ClassManaged, ClassRefused, ClassClosed, ClassAlias}
}

// offered reports whether a recipe may set a spelling of this class.
func (c Class) offered() bool { return c == ClassSchema || c == ClassFree }

// Group is a set of long spellings that share a class and a reason.
type Group struct {
	Class Class
	// Names are long spellings without the dashes in front.
	Names []string
	// Reason says why the group is refused or closed. It is empty for the
	// other classes.
	Reason string
}

// Sorting holds the class of every long spelling that this release of the
// adapter knows. It is data: a build that prints a spelling which is not in
// it gets that spelling closed.
type Sorting struct {
	groups []Group
	byName map[string]Class
}

// NewSorting returns the sorting of this release.
func NewSorting() Sorting {
	s := Sorting{groups: sortingGroups(), byName: make(map[string]Class)}
	for _, g := range s.groups {
		for _, name := range g.Names {
			s.byName[name] = g.Class
		}
	}
	return s
}

// Of returns the class of a long spelling. The second result is false when
// the spelling is unsorted.
func (s Sorting) Of(long string) (Class, bool) {
	c, ok := s.byName[long]
	return c, ok
}

// Groups returns the groups of the table, in order. Callers must not change
// them.
func (s Sorting) Groups() []Group { return slices.Clone(s.groups) }

// Names returns the long spellings of one class, in order and without
// repeats.
func (s Sorting) Names(c Class) []string {
	var out []string
	for _, g := range s.groups {
		if g.Class == c {
			out = append(out, g.Names...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func group(class Class, reason, names string) Group {
	return Group{Class: class, Reason: reason, Names: strings.Fields(names)}
}

// sortingGroups is the table. Every long spelling of the help texts of the
// two recorded builds (testdata) is in it once. When a new build is recorded,
// a test names each spelling that is missing: sort it here, with a reason if
// it is refused or closed. An option that is not sure to be harmless is
// refused or closed, never free.
//
// All long spellings of one option have the class of the option, except that
// the negated form of a free option is free, the second names of an offered
// option are aliases, and the negated form of a managed option is managed.
func sortingGroups() []Group {
	return []Group{
		// Schema: the settings that Schema offers.
		group(ClassSchema, "", `
			threads ctx-size batch-size ubatch-size flash-attn kv-offload
			cache-type-k cache-type-v load-mode lazy-mode cpu-moe n-cpu-moe
			moe-cache-mib n-gpu-layers temp top-k top-p min-p repeat-penalty
			cache-ram cache-prompt cache-reuse parallel jinja reasoning
			reasoning-budget`),

		// Free: a recipe may set them, and the form does not show them.
		group(ClassFree, "", `
			no-kv-offload no-cache-prompt no-jinja
			threads-batch cpu-mask cpu-range cpu-strict poll
			cpu-mask-batch cpu-range-batch cpu-strict-batch poll-batch
			n-predict keep swa-full perf no-perf escape no-escape
			rope-scaling rope-scale rope-freq-base rope-freq-scale
			yarn-orig-ctx yarn-ext-factor yarn-attn-factor yarn-beta-slow yarn-beta-fast
			repack no-repack no-host numa device override-tensor n-cpu-ffn
			split-mode tensor-split main-gpu fit fit-target fit-ctx fit-ubatch
			moe-cache-cpu-share moe-cache-fit check-tensors override-kv
			op-offload no-op-offload
			samplers seed sampler-seq ignore-eos top-nsigma xtc-probability xtc-threshold
			typical repeat-last-n presence-penalty frequency-penalty
			dry-multiplier dry-base dry-allowed-length dry-penalty-last-n dry-sequence-breaker
			adaptive-target adaptive-decay dynatemp-range dynatemp-exp
			mirostat mirostat-lr mirostat-ent logit-bias grammar json-schema
			backend-sampling penalize-prompt no-penalize-prompt
			spec-type spec-draft-n-max spec-draft-n-min
			spec-ngram-mod-n-min spec-ngram-mod-n-max spec-ngram-mod-n-match
			spec-ngram-simple-size-n spec-ngram-simple-size-m spec-ngram-simple-min-hits
			spec-ngram-map-k-size-n spec-ngram-map-k-size-m spec-ngram-map-k-min-hits
			spec-ngram-map-k4v-size-n spec-ngram-map-k4v-size-m spec-ngram-map-k4v-min-hits
			kv-unified-per-slot ctx-checkpoints checkpoint-min-step
			kv-unified no-kv-unified cache-idle-slots no-cache-idle-slots
			kv-unified-preempt no-kv-unified-preempt context-shift no-context-shift
			reverse-prompt special warmup no-warmup spm-infill cont-batching no-cont-batching
			mmproj-offload no-mmproj-offload mmproj-device
			image-min-tokens image-max-tokens mtmd-batch-max-tokens video-fps video-timestamp-interval
			chat-template-kwargs timeout sse-ping-interval threads-http slots no-slots
			reasoning-format reasoning-effort reasoning-budget-message
			reasoning-preserve no-reasoning-preserve chat-template
			skip-chat-parsing no-skip-chat-parsing prefill-assistant no-prefill-assistant
			chat-input-special no-chat-input-special slot-prompt-similarity`),

		// Alias: the first name is offered, as a setting or as a free option.
		group(ClassAlias, "a second name of an option that is offered under another name", `
			predict gpu-layers temperature sampling-seq top-n-sigma typical-p swa-checkpoints`),

		// Managed: Spork sets them in every plan.
		group(ClassManaged, "Spork sets the model, the projector, the served name, the listener, the key, the path prefix, the metrics switch, the chat app and the network switch itself", `
			model mmproj mmproj-auto no-mmproj no-mmproj-auto alias host port
			api-key api-key-file api-prefix metrics
			ui webui no-ui no-webui offline`),

		// Refused: dangerous or private, whoever sets them.
		group(ClassRefused, "prints something and ends, so the server never starts", `
			help usage version cache-list completion-bash list-devices`),
		group(ClassRefused, "opens a second listener, a tunnel or a route to another machine, or serves files", `
			service-sock reuse-port path connect connect-code rpc`),
		group(ClassRefused, "starts the router mode, which loads and serves several models from folders or a preset file", `
			models-dir models-preset models-max models-memory-margin models-autoload no-models-autoload`),
		group(ClassRefused, "downloads a file", `
			model-url docker-repo hf-repo hf-repo-draft spec-draft-hf hf-file mmproj-url
			embd-gemma-default fim-qwen-1.5b-default fim-qwen-3b-default fim-qwen-7b-default
			fim-qwen-7b-spec fim-qwen-14b-spec fim-qwen-30b-default
			gpt-oss-20b-default gpt-oss-120b-default
			vision-gemma-4b-default vision-gemma-12b-default`),
		group(ClassRefused, "puts a secret on the command line, where every user of the machine can read it", `
			hf-token mcp-servers-json`),
		group(ClassRefused, "turns on built-in tools or agents, which run programs and read files for a caller", `
			tools tools-runtime allow-unauthenticated-tools mcp-servers-config
			ui-mcp-proxy webui-mcp-proxy no-ui-mcp-proxy no-webui-mcp-proxy
			ui-mcp-proxy-allow-private-urls agent no-agent ui-agent`),
		group(ClassRefused, "lets a request read a local file, reach a private address, or change the server", `
			media-path media-allow-private-urls slot-save-path props`),
		group(ClassRefused, "writes a log file or logs prompts, so a prompt would leave the memory of the server", `
			log-file log-prompts-dir verbose log-verbose verbosity log-verbosity`),
		group(ClassRefused, "names a TLS file, and the adapter speaks plain HTTP on loopback", `
			ssl-key-file ssl-cert-file`),
		group(ClassRefused, "names a file or a folder of this machine, and a recipe must not hold one", `
			lora lora-scaled control-vector control-vector-scaled grammar-file json-schema-file
			chat-template-file ui-config-file webui-config-file shard ple lookup-cache-static lookup-cache-dynamic
			cache-disk cache-disk-max-size cache-disk-min-tokens video-ffmpeg-dir
			spec-draft-model model-draft`),

		// Closed: not offered.
		group(ClassClosed, "a high priority can starve the machine, and the throttle guard owns priority", `
			prio prio-batch`),
		group(ClassClosed, "takes two values, which a recipe cannot spell", `
			control-vector-layer-range`),
		group(ClassClosed, "Spork reads the log to explain a failure, and these change its format", `
			log-disable log-jsonl no-log-jsonl log-colors log-prefix no-log-prefix log-timestamps no-log-timestamps`),
		group(ClassClosed, "needs a draft model, which a recipe cannot name", `
			spec-draft-type-k cache-type-k-draft spec-draft-type-v cache-type-v-draft
			spec-draft-threads threads-draft spec-draft-threads-batch threads-batch-draft
			spec-draft-cpu-mask cpu-mask-draft spec-draft-cpu-range cpu-range-draft
			spec-draft-cpu-strict cpu-strict-draft spec-draft-prio prio-draft
			spec-draft-poll poll-draft spec-draft-cpu-mask-batch cpu-mask-batch-draft
			spec-draft-cpu-strict-batch cpu-strict-batch-draft spec-draft-prio-batch prio-batch-draft
			spec-draft-poll-batch poll-batch-draft spec-draft-override-tensor override-tensor-draft
			spec-draft-cpu-moe cpu-moe-draft spec-draft-n-cpu-moe spec-draft-ncmoe n-cpu-moe-draft
			spec-draft-n-ubatch spec-draft-p-split draft-p-split spec-draft-p-min draft-p-min
			spec-draft-backend-sampling no-spec-draft-backend-sampling spec-draft-sampling
			spec-draft-device device-draft spec-draft-ngl gpu-layers-draft n-gpu-layers-draft
			spec-draft-adaptive`),
		group(ClassClosed, "a benchmark aid or a preset whose effect the adapter does not know", `
			spec-synth-len spec-synth-rates spec-default`),
		group(ClassClosed, "removed from the build, which names the new spelling", `
			draft draft-n draft-max draft-min draft-n-min
			spec-ngram-size-n spec-ngram-size-m spec-ngram-min-hits`),
		group(ClassClosed, "turns the server into an embedding server, and a plan cannot tell the gateway which routes then work", `
			embedding embeddings rerank reranking pooling embd-normalize`),
		group(ClassClosed, "the policy for browsers belongs to the gateway", `
			cors-origins cors-methods cors-headers cors-credentials no-cors-credentials
			ui-config webui-config tags`),
		group(ClassClosed, "the fleet owns idle unload, and adapters change nothing after the start", `
			sleep-idle-seconds lora-init-without-apply`),
		group(ClassClosed, "speech output is not served by Spork", `
			tts-lang tts-voice`),
	}
}
