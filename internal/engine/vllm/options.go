package vllm

import (
	"maps"
	"slices"
)

// class says what a recipe may do with an option.
type class string

const (
	// classSchema: a setting of the form, with a type, a range and a help
	// text.
	classSchema class = "schema"
	// classFree: a recipe may set it, and it is not a setting of the form.
	// Its value is a plain scalar and the engine checks it.
	classFree class = "free"
	// classManaged: Spork sets it, and a recipe that sets it is refused.
	classManaged class = "managed"
	// classRefused: no recipe may set it, for the reason of its group.
	classRefused class = "refused"
	// classClosed: not offered. Nothing says that it is wrong; this release
	// of Spork has not decided to open it. A release can move an option out
	// of this class one by one.
	classClosed class = "closed"
)

// sorted is one group of options with one class and one reason.
type sorted struct {
	class  class
	reason string
	// names are the first long spellings of the options, without dashes. The
	// negated spelling and the short spellings of an option take its class.
	names []string
	// short are short spellings that belong to the options of the group. Only
	// managed and refused options list them, because the lists of ManagedKeys
	// and RefusedKeys must hold every spelling.
	short []string
}

// sorting returns the sort of every option of the engine's table. It is the
// allow-list of the adapter: an option of a build that is in none of the
// groups is closed and counted (Survey.Closed), and the test of the recorded
// help text fails until the option is sorted.
//
// An option is open only through a group of class schema or free. A mistake
// of omission therefore keeps an option closed. A mistake of commission
// opens it, so every name in the two open groups was read in the help text
// and in the source of the package.
func sorting() []sorted {
	return []sorted{
		{class: classManaged, reason: "Spork sets it", names: []string{
			"model", "served-model-name", "host", "port", "api-key", "api-server-count", "shutdown-timeout",
		}, short: []string{"asc"}},

		{class: classRefused, reason: "it opens another listener or a transport, joins a cluster or starts more processes", names: []string{
			"uds", "grpc", "grpc-port", "headless", "root-path",
			"ssl-ca-certs", "ssl-cert-reqs", "ssl-certfile", "ssl-ciphers", "ssl-keyfile", "enable-ssl-refresh",
			"allow-credentials", "allowed-headers", "allowed-methods", "allowed-origins",
			"h11-max-header-count", "h11-max-incomplete-event-size",
			"data-parallel-supervisor-port", "dp-supervisor-probe-failure-threshold",
			"dp-supervisor-probe-interval-s", "dp-supervisor-probe-timeout-s",
			"data-parallel-address", "data-parallel-backend", "data-parallel-external-lb", "data-parallel-hybrid-lb",
			"data-parallel-multi-port-external-lb", "data-parallel-rank", "data-parallel-rpc-port",
			"data-parallel-size", "data-parallel-size-local", "data-parallel-start-rank",
			"master-addr", "master-port", "nnodes", "node-rank", "distributed-executor-backend",
			"enable-scale-out", "tokens-only", "enable-tokenizer-info-endpoint", "tool-server",
		}, short: []string{"dpa", "dpb", "dpe", "dph", "dpm", "dpn", "dpp", "dp", "dpl", "dpr", "n", "r"}},

		{class: classRefused, reason: "it loads Python code or names a module, a class or a plugin", names: []string{
			"middleware", "tool-parser-plugin", "reasoning-parser-plugin", "logits-processors",
			"worker-cls", "worker-extension-cls", "scheduler-cls", "trust-remote-code", "io-processor-plugin",
			"model-class-overrides", "kv-transfer-config", "ec-transfer-config", "ec-manager-config",
			"compilation-config", "speculative-config", "spec-method", "logging-config", "log-config-file",
		}, short: []string{"cc", "sc"}},

		{class: classRefused, reason: "it loads a second config file, starts the local monitor, or only prints help", names: []string{
			"config", "monitor", "help",
		}, short: []string{"h"}},

		{class: classRefused, reason: "it reads a local file or a network address for a caller or for the engine", names: []string{
			"allowed-local-media-path", "allowed-media-domains", "download-dir", "hf-token", "revision",
			"code-revision", "tokenizer-revision", "lora-modules", "otlp-traces-endpoint", "kv-events-config",
			"chat-template", "tokenizer", "hf-config-path", "generation-config", "default-mm-loras",
			"mm-encoder-fp8-scale-path", "mm-encoder-fp8-scale-save-path", "profiler-config",
			"trust-request-chat-template", "trust-request-mm-kwargs",
		}},

		{class: classRefused, reason: "it writes prompts or replies to the log", names: []string{
			"enable-log-requests", "enable-log-outputs", "enable-log-deltas", "max-log-len",
			"enable-logging-iteration-details", "log-level",
		}},

		{class: classSchema, reason: "a setting of the form", names: schemaKeys()},

		{class: classFree, reason: "a plain tuning option of one value, checked by the engine", names: []string{
			"seed", "block-size", "enable-chunked-prefill", "long-prefill-token-threshold",
			"long-prefill-token-threshold-adaptive", "scheduling-policy", "stream-interval", "watermark",
			"performance-mode", "optimization-level", "max-cudagraph-capture-size", "num-gpu-blocks-override",
			"prefix-caching-hash-algo", "prefix-match-unit", "prefix-cache-retention-interval", "use-replayssm",
			"replayssm-buffer-len", "swa-bounded-replay", "enable-mamba-shared-prefix-checkpoint",
			"mamba-cache-dtype", "mamba-ssm-cache-dtype", "mamba-block-size", "mamba-backend", "mamba-ssu-algorithm",
			"mamba-cache-philox-rounds", "enable-mamba-cache-stochastic-rounding", "kda-decode-backend",
			"kda-prefill-backend", "kv-sharing-fast-prefill", "cpu-offload-gb", "safetensors-load-strategy",
			"safetensors-prefetch-block-size", "safetensors-prefetch-num-threads", "use-tqdm-on-load", "load-format",
			"disable-log-stats", "uvicorn-log-level", "max-logprobs", "disable-sliding-window",
			"scheduler-reserve-full-isl", "max-num-scheduled-tokens", "max-num-queued-reqs", "max-num-queued-tokens",
			"max-num-active-seqs", "disable-hybrid-kv-cache-manager",
		}},

		{class: classClosed, reason: "it tunes several GPUs, expert parallelism or a cluster, and the machine has one GPU", names: []string{
			"tensor-parallel-size", "pipeline-parallel-size", "prefill-context-parallel-size",
			"decode-context-parallel-size", "enable-expert-parallel", "enable-eplb", "eplb-config",
			"expert-placement-strategy", "all2all-backend", "enable-elastic-ep", "elastic-ep-max-dp-size",
			"enable-fault-tolerance", "fault-tolerance-config", "cp-kv-cache-interleave-size",
			"dcp-kv-cache-interleave-size", "dcp-comm-backend", "dcp-q-replicate", "disable-custom-all-reduce",
			"disable-nccl-for-dp-synchronization", "dp-sync-interval", "dbo-decode-token-threshold",
			"dbo-prefill-token-threshold", "enable-dbo", "enable-batch-sharded-sampling", "enable-ep-weight-filter",
			"enable-hc-sp", "enable-shm-tensor-arena", "cpu-distributed-timeout-seconds",
			"distributed-timeout-seconds", "numa-bind", "ray-workers-use-nsight", "ubatch-size",
			"aggregate-engine-logging", "device-ids", "max-parallel-loading-workers", "enable-nccl-comm-suspend",
			"weight-transfer-config", "prefill-schedule-interval", "enable-cumem-allocator",
		}, short: nil},

		{class: classClosed, reason: "its value is a list, and a recipe holds one plain value for an option", names: []string{
			"cudagraph-capture-sizes", "kv-cache-dtype-skip-layers", "sleep-preserve-parameter-names",
			"cpu-offload-params", "offload-params", "numa-bind-cpus", "numa-bind-nodes", "lora-target-modules",
			"ignore-patterns", "collect-detailed-traces",
		}},

		{class: classClosed, reason: "its value is a JSON text or a config object, and the per-model rules decide which ones are safe", names: []string{
			"additional-config", "attention-config", "aux-output-config", "diffusion-config", "hf-overrides",
			"kernel-config", "override-generation-config", "pooler-config", "reasoning-config",
			"structured-outputs-config", "quantization-config", "watermark-config", "limit-mm-per-prompt",
			"media-io-kwargs", "mm-processor-kwargs", "default-chat-template-kwargs", "model-loader-extra-config",
			"custom-histogram-buckets", "ir-op-priority", "spec-model", "spec-tokens",
		}},

		{class: classClosed, reason: "it is for a pooling, embedding, speculative or other model that this release does not serve", names: []string{
			"convert", "runner", "skip-tokenizer-init", "enable-prompt-embeds", "config-format", "model-impl",
			"tokenizer-mode", "enable-return-routed-experts", "return-sampling-mask", "return-tokens-as-token-ids",
			"allow-deprecated-quantization", "enable-trace-replay", "logprobs-mode", "use-fp64-gumbel",
			"renderer-num-workers", "disable-cascade-attn", "pt-load-map-location",
		}},

		{class: classClosed, reason: "it is for LoRA adapters, which this release does not serve", names: []string{
			"enable-lora", "enable-mixed-moe-lora-format", "enable-moe-shared-loras", "enable-tower-connector-lora",
			"fully-sharded-loras", "lora-dtype", "max-cpu-loras", "max-lora-cls-labels", "max-lora-rank", "max-loras",
			"specialize-active-lora",
		}},

		{class: classClosed, reason: "it tunes the multimodal path, which a per-model rule decides", names: []string{
			"enable-mm-embeds", "interleave-mm-strings", "mm-device-do-normalize", "mm-encoder-attn-backend",
			"mm-encoder-attn-dtype", "mm-encoder-fp8-scale-save-margin", "mm-encoder-only", "mm-encoder-tp-mode",
			"mm-hasher-algorithm", "mm-ipc-gpu-memory-gb", "mm-processor-cache-gb", "mm-processor-cache-type",
			"mm-processor-device", "mm-shm-cache-max-object-size-mb", "mm-tensor-ipc", "skip-mm-profiling",
			"video-pruning-method", "video-pruning-rate", "disable-chunked-mm-input",
		}},

		{class: classClosed, reason: "it is for tracing, profiling, sleep mode, offloading or debugging, which a normal start does not need", names: []string{
			"cudagraph-metrics", "enable-layerwise-nvtx-tracing", "enable-mfu-metrics", "jit-monitor-mode",
			"jit-monitor-verbose", "kv-cache-metrics", "kv-cache-metrics-sample", "per-request-spec-decode-metrics",
			"show-hidden-metrics-for-version", "enable-sleep-mode", "sleep-mode-offload-cudagraph",
			"kv-offloading-backend", "kv-offloading-size", "offload-backend", "offload-group-size",
			"offload-num-in-group", "offload-prefetch-step", "fail-on-environ-validation",
			"enable-flashinfer-autotune",
		}},

		{class: classClosed, reason: "it changes what the API says or logs, and the gateway already does that", names: []string{
			"anthropic-disabled-thinking-effort", "chat-template-content-format", "cohere-format",
			"cohere-is-reasoning-model", "disable-access-log-for-endpoints", "disable-fastapi-docs",
			"disable-uvicorn-access-log", "enable-flash-late-interaction", "enable-force-include-usage",
			"enable-offline-docs", "enable-per-request-metrics", "enable-request-id-headers",
			"enable-server-load-tracking", "exclude-tools-when-tool-choice-none", "fingerprint-mode",
			"fingerprint-value", "log-error-stack", "response-role", "sse-keep-alive-interval",
			"tool-strict-level",
		}},

		{class: classClosed, reason: "it picks a kernel backend that is not proven on this port", names: []string{
			"linear-backend", "moe-backend", "sparse-indexer-topk-backend",
		}},
	}
}

// classes maps every long spelling of the groups' options to its class, and
// every spelling of a managed or refused option, short and negated forms
// included.
type classes struct {
	byName  map[string]class
	managed []string
	refused []string
}

// newClasses builds the lookup from sorting. Options of the schema are
// passed in because the schema is code.
func newClasses() classes {
	c := classes{byName: map[string]class{}}
	for _, g := range sorting() {
		for _, name := range g.names {
			c.byName[name] = g.class
		}
		if g.class != classManaged && g.class != classRefused {
			continue
		}
		var spellings []string
		for _, name := range g.names {
			// The negated spelling is listed whether or not a build prints
			// it: a name that no build accepts is refused all the same.
			spellings = append(spellings, name, "no-"+name)
		}
		spellings = append(spellings, g.short...)
		if g.class == classManaged {
			c.managed = append(c.managed, spellings...)
		} else {
			c.refused = append(c.refused, spellings...)
		}
	}
	slices.Sort(c.managed)
	slices.Sort(c.refused)
	c.managed = slices.Compact(c.managed)
	c.refused = slices.Compact(c.refused)
	return c
}

// classOf returns the class of one option of a help table. An option that no
// group names is closed and unsorted.
func (c classes) classOf(o HelpOption) (cl class, sortedOption bool) {
	for _, name := range o.Long {
		if got, ok := c.byName[name]; ok {
			return got, true
		}
	}
	return classClosed, false
}

// names returns the names of one class, sorted.
func (c classes) names(cl class) []string {
	var out []string
	for name, got := range c.byName {
		if got == cl {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// all returns every sorted name.
func (c classes) all() []string {
	return slices.Sorted(maps.Keys(c.byName))
}
