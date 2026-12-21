package vllm

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// envClass says what a recipe may do with an environment variable.
type envClass string

const (
	// envAllowed: a recipe may set it, within its value rules.
	envAllowed envClass = "allowed"
	// envManaged: Spork sets it, and a recipe that sets it is refused.
	envManaged envClass = "managed"
	// envRefused: no recipe may set it.
	envRefused envClass = "refused"
	// envUnlisted: a name outside the engine's own names and outside the
	// families that the engine's libraries read. A recipe may not set it
	// either, because the allow-list holds only the names that a rule names.
	envUnlisted envClass = "unlisted"
)

// CodeEnvUnlisted means that a recipe sets a variable that the adapter has
// not listed. It differs from engine.CodeEnvRefused on purpose: that code
// says that the engine reads the variable as an option, a key, a path or
// code. This one says only that nobody has decided yet that the variable is
// safe.
const CodeEnvUnlisted engine.Code = "vllm_env_unlisted"

// envRule sorts one variable, or one family of variables when prefix is set.
type envRule struct {
	pattern string
	prefix  bool
	class   envClass
	reason  string
	// valid checks the value of an allowed variable.
	valid func(value string) bool
}

// envRules sorts the variables of the engine. The first rule that matches
// wins, so exact names come before the families. A name that no rule matches
// is refused as well (classifyEnv), so a variable of a newer build stays
// closed. A test runs every variable of the recorded package source
// (testdata/envs.txt) through the rules and fails for one that only the last
// word of classifyEnv has sorted.
func envRules() []envRule {
	both := func(class envClass, reason string, names ...string) []envRule {
		out := make([]envRule, len(names))
		for i, n := range names {
			out[i] = envRule{pattern: n, class: class, reason: reason}
		}
		return out
	}
	family := func(reason string, prefixes ...string) []envRule {
		out := make([]envRule, len(prefixes))
		for i, p := range prefixes {
			out[i] = envRule{pattern: p, prefix: true, class: envRefused, reason: reason}
		}
		return out
	}
	var rules []envRule
	rules = append(rules,
		envRule{pattern: "VLLM_DISABLED_KERNELS", class: envAllowed, valid: isKernelList,
			reason: "the FP8 kernel of the port needs a module that the wheel lacks, and a recipe turns the kernel off by name"},
		envRule{pattern: "VLLM_ALLOW_LONG_MAX_MODEL_LEN", class: envAllowed, valid: isZeroOrOne,
			reason: "lets a recipe ask for a context longer than the engine derives from the model"},
	)
	rules = append(rules, both(envManaged, "Spork sets it",
		"VLLM_API_KEY", "VLLM_ENGINE_READY_TIMEOUT_S", "VLLM_NO_USAGE_STATS", "HF_HUB_OFFLINE",
		"PYTHONIOENCODING", "PYTHONUNBUFFERED")...)
	rules = append(rules, both(envRefused, "it loads code, a plugin or a library",
		"VLLM_PLUGINS", "VLLM_USE_RUST_FRONTEND", "VLLM_RUST_FRONTEND_PATH", "VLLM_USE_RUST_BENCH",
		"VLLM_NCCL_SO_PATH", "VLLM_CUDART_SO_PATH", "VLLM_NCCL_INCLUDE_PATH", "VLLM_MEDIA_CONNECTOR",
		"VLLM_LORA_RESOLVER_CACHE_DIR", "VLLM_LORA_RESOLVER_HF_REPO_LIST", "VLLM_TEST_FORCE_LOAD_FORMAT",
		"LD_LIBRARY_PATH", "CUDA_HOME", "VLLM_CUDA_COMPATIBILITY_PATH", "VLLM_ENABLE_CUDA_COMPATIBILITY",
		"VLLM_TUNED_CONFIG_FOLDER", "VLLM_USE_FASTOKENS", "VLLM_USE_PRECOMPILED", "VLLM_USE_PRECOMPILED_RUST",
		"VLLM_TARGET_DEVICE")...)
	rules = append(rules, both(envRefused, "it moves a model path, a cache or a log file to another place",
		"VLLM_CACHE_ROOT", "VLLM_CONFIG_ROOT", "VLLM_ASSETS_CACHE", "VLLM_ASSETS_CACHE_MODEL_CLEAN",
		"VLLM_XLA_CACHE_PATH", "VLLM_RPC_BASE_PATH", "VLLM_DEBUG_DUMP_PATH", "VLLM_FLASHINFER_AUTOTUNE_CACHE_DIR",
		"VLLM_MODEL_REDIRECT_PATH", "VLLM_USE_MODELSCOPE", "VLLM_LOGGING_CONFIG_PATH", "VLLM_CONFIGURE_LOGGING",
		"VLLM_OBJECT_STORAGE_SHM_BUFFER_NAME", "VLLM_USAGE_SOURCE", "VLLM_USAGE_STATS_SERVER",
		"VLLM_DO_NOT_TRACK", "VLLM_DOCKER_BUILD_CONTEXT", "VLLM_PROCESS_NAME_PREFIX")...)
	rules = append(rules, both(envRefused, "it turns on a development mode, unsafe serialisation or a debug log of replies",
		"VLLM_SERVER_DEV_MODE", "VLLM_ALLOW_INSECURE_SERIALIZATION", "VLLM_ALLOW_RUNTIME_LORA_UPDATING",
		"VLLM_ENABLE_RESPONSES_API_STORE", "VLLM_ENABLE_COHERE_API", "VLLM_SKIP_MODEL_NAME_VALIDATION",
		"VLLM_KEEP_ALIVE_ON_ENGINE_DEATH", "VLLM_DEBUG_LOG_API_SERVER_RESPONSE", "VLLM_TRACE_FUNCTION",
		"VLLM_LOGGING_LEVEL", "VLLM_LOGGING_STREAM", "VLLM_LOGGING_PREFIX", "VLLM_LOGGING_COLOR",
		"VLLM_GC_DEBUG", "VLLM_DEBUG_WORKSPACE", "VLLM_DEBUG_MFU_METRICS", "VLLM_LOG_MODEL_INSPECTION",
		"VLLM_LOG_BATCHSIZE_INTERVAL", "VLLM_LOG_STATS_INTERVAL", "VLLM_PATTERN_MATCH_DEBUG",
		"VLLM_GPU_SYNC_CHECK", "VLLM_RANDOMIZE_DP_DUMMY_INPUTS", "VLLM_COMPUTE_NANS_IN_LOGITS",
		"VLLM_RAISE_ON_LOGIT_NANS", "VLLM_ELASTIC_EP_SCALE_UP_LAUNCH", "VLLM_ELASTIC_EP_DRAIN_REQUESTS",
		"VLLM_ENABLE_STARTUP_PLAN", "VLLM_USE_EXPERIMENTAL_PARSER_CONTEXT", "VLLM_ENFORCE_STRICT_TOOL_CALLING",
		"VLLM_TOOL_JSON_ERROR_AUTOMATIC_RETRY", "VLLM_ENABLE_V1_MULTIPROCESSING", "VLLM_WORKER_MULTIPROC_METHOD",
		"VLLM_DISABLE_REQUEST_ID_RANDOMIZATION", "VLLM_SYSTEM_START_DATE", "VLLM_DISABLE_LOG_LOGO",
		"VLLM_CUSTOM_SCOPES_FOR_PROFILING", "VLLM_NVTX_SCOPES_FOR_PROFILING", "VLLM_KV_EVENTS_USE_INT_BLOCK_HASHES",
		"VLLM_HAS_FLASHINFER_CUBIN", "VLLM_SKIP_VERSION_SUFFIX", "VLLM_SKIP_PRECOMPILED_VERSION_SUFFIX",
		"VLLM_SKIP_P2P_CHECK")...)
	rules = append(rules, both(envRefused, "it sets the address, the port or the device of the engine, or the number of processes",
		"VLLM_HOST_IP", "VLLM_PORT", "VLLM_LOOPBACK_IP", "VLLM_HTTP_TIMEOUT_KEEP_ALIVE", "CUDA_VISIBLE_DEVICES",
		"LOCAL_RANK", "NO_COLOR", "FORCE_COLOR", "MAX_JOBS", "NVCC_THREADS", "CMAKE_BUILD_TYPE", "VERBOSE")...)
	rules = append(rules, family("it is for a network side channel, a cluster or data parallelism",
		"VLLM_NIXL_", "VLLM_P2P_", "VLLM_EC_", "VLLM_MOONCAKE_", "MOONCAKE_", "VLLM_DP_", "VLLM_DEEPEP_",
		"VLLM_RAY_", "VLLM_USE_RAY_", "VLLM_DBO_", "VLLM_ALLREDUCE_", "VLLM_DISTRIBUTED_", "VLLM_DISABLE_PYNCCL",
		"VLLM_USE_NCCL_", "VLLM_PP_", "VLLM_DCP_", "VLLM_USE_DIRECT_DCP_", "S3_", "VLLM_MQ_", "VLLM_REPLICATE_")...)
	rules = append(rules, family("it is for ROCm, XPU, TPU, CPU or build settings, none of which run on this machine",
		"VLLM_ROCM_", "VLLM_XPU_", "VLLM_XLA_", "VLLM_TPU_", "VLLM_CPU_", "VLLM_ZENTORCH_", "VLLM_BUILD_",
		"VLLM_IMAGE_TAG", "VLLM_MAIN_CUDA_VERSION")...)
	rules = append(rules, family("it tunes a kernel or an engine part that this release does not offer",
		"VLLM_USE_", "VLLM_MOE_", "VLLM_MARLIN_", "VLLM_HUMMING_", "VLLM_FLASHINFER_", "VLLM_B12X_",
		"VLLM_KIMI_", "VLLM_GPT_OSS_", "VLLM_MXFP", "VLLM_ENABLE_", "VLLM_DISABLE_", "VLLM_TRITON_",
		"VLLM_V1_", "VLLM_SSM_", "VLLM_KV_", "VLLM_GDN_", "VLLM_MLA_", "VLLM_ADAPTIVE_", "VLLM_SPARSE_",
		"VLLM_FLOAT32_", "VLLM_BATCH_", "VLLM_BLOCKSCALE_", "VLLM_COMPILE_", "VLLM_DEEP_GEMM_", "VLLM_MULTI_",
		"VLLM_SHARED_", "VLLM_MEMORY_", "VLLM_WEIGHT_", "VLLM_LORA_", "VLLM_FASTSAFETENSORS_",
		"VLLM_MSGPACK_", "VLLM_RINGBUFFER_", "VLLM_REGEX_", "VLLM_XGRAMMAR_", "VLLM_TOOL_", "VLLM_MAX_",
		"VLLM_MEDIA_", "VLLM_IMAGE_", "VLLM_VIDEO_", "VLLM_AUDIO_", "VLLM_WORKER_", "VLLM_EXECUTE_",
		"VLLM_ALLOW_", "VLLM_WSL2_", "VLLM_NIC_", "VLLM_GPU_", "VLLM_CHAT_", "VLLM_ENGINE_", "VLLM_ASSETS_",
		"VLLM_CUDA_", "VLLM_CUSTOM_", "VLLM_NVTX_", "VLLM_SYSTEM_", "VLLM_PROCESS_", "VLLM_ELASTIC_",
		"VLLM_TEST_", "VLLM_SKIP_", "VLLM_LOG", "VLLM_DEBUG_", "VLLM_TRACE_", "VLLM_COMPUTE_", "VLLM_RAISE_",
		"VLLM_RANDOMIZE_", "VLLM_FORCE_", "VLLM_DEEPEPLL_")...)
	return rules
}

// classifyEnv returns the class of a variable and the reason. Names compare
// without case, as Windows compares them.
//
// A name that a rule names has the class of the rule. A system variable, a
// name that the net of refusedEnv covers, and a name in the engine's own
// namespace (VLLM_) that no rule names are refused. Every other name is
// unlisted, and a recipe may not set it.
func classifyEnv(name string) (envClass, string) {
	upper := strings.ToUpper(name)
	for _, r := range envRules() {
		if r.prefix && strings.HasPrefix(upper, r.pattern) || !r.prefix && upper == r.pattern {
			return r.class, r.reason
		}
	}
	switch {
	case slices.Contains(engine.SystemEnv(), upper):
		return envRefused, "it is a system variable"
	case strings.HasPrefix(upper, "VLLM_"):
		return envRefused, "it is a variable of the engine that this release has not sorted"
	case matchesNet(upper):
		return envRefused, "the engine or one of its libraries reads it as a setting, a path or code"
	}
	return envUnlisted, "it is not on the list of variables that a recipe may set"
}

// matchesNet reports whether the name is covered by refusedEnv.
func matchesNet(upper string) bool {
	for _, p := range refusedEnv() {
		if prefix, ok := strings.CutSuffix(strings.ToUpper(p), "*"); ok {
			if strings.HasPrefix(upper, prefix) {
				return true
			}
		} else if strings.ToUpper(p) == upper {
			return true
		}
	}
	return false
}

// sortedEnv reports whether a rule names the variable, as opposed to the
// defaults of classifyEnv.
func sortedEnv(name string) bool {
	upper := strings.ToUpper(name)
	for _, r := range envRules() {
		if r.prefix && strings.HasPrefix(upper, r.pattern) || !r.prefix && upper == r.pattern {
			return true
		}
	}
	return false
}

// isKernelList reports whether value is a list of kernel class names.
func isKernelList(value string) bool {
	if value == "" || len(value) > 512 {
		return false
	}
	for _, name := range strings.Split(value, ",") {
		if name == "" {
			return false
		}
		for i := 0; i < len(name); i++ {
			c := name[i]
			if !isNameByte(c) {
				return false
			}
		}
	}
	return true
}

// isNameByte reports whether c can be part of the name of a kernel class.
func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func isZeroOrOne(value string) bool { return value == "0" || value == "1" }

// refusedEnv returns the variables and prefixes that a recipe may not set
// and that the engine must not inherit from the shell that started Spork.
// None matches a system variable (engine.SystemEnv).
//
// The list is a net under classifyEnv, which refuses every other name as
// well. It is the list that BuildEnv drops from the base environment. A
// variable that a recipe may set (VLLM_DISABLED_KERNELS) is inside one of its
// prefixes, so recipeEnv checks the recipe by the rules above and hands the
// allowed variables to BuildEnv as the adapter's own.
func refusedEnv() []string {
	return []string{
		"VLLM_*", "HF_*", "HUGGING_FACE_*", "TRANSFORMERS_*", "TORCH*", "CUDA_*", "TRITON_*", "NCCL_*",
		"FLASHINFER_*", "XDG_*", "MODELSCOPE_*", "S3_*", "AWS_*", "RAY_*", "MOONCAKE_*", "OMP_*", "MKL_*",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_*", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE",
		"VIRTUAL_ENV", "PYTHON*", "PYTORCH_*", "LD_*", "DYLD_*", "UVICORN_*", "TIKTOKEN_*", "HUGGINGFACE_*",
		"GLOO_*", "NVIDIA_*", "NUMBA_*", "MASTER_ADDR", "MASTER_PORT", "RANK", "WORLD_SIZE", "LOCAL_RANK",
	}
}

// portEnv returns the variables that the port needs and that a recipe may not
// change: Python's output in UTF-8 and without buffering, no usage
// statistics, no Hub access, and the load timeout of the engine.
func portEnv() map[string]string {
	return map[string]string{
		"PYTHONIOENCODING":            "utf-8",
		"PYTHONUNBUFFERED":            "1",
		"VLLM_NO_USAGE_STATS":         "1",
		"HF_HUB_OFFLINE":              "1",
		"VLLM_ENGINE_READY_TIMEOUT_S": strconv.Itoa(int(EngineReadyTimeout.Seconds())),
	}
}

// recipeEnv checks the environment of a recipe against the allow-list and
// returns the variables to set, under their canonical names. It reports
// every refused variable. A name or a value that is not plain was refused
// already by engine.CheckRequest.
func recipeEnv(env map[string]string) (map[string]string, error) {
	out := map[string]string{}
	var problems []*engine.Error
	for _, name := range slices.Sorted(maps.Keys(env)) {
		class, reason := classifyEnv(name)
		value := env[name]
		switch {
		case class == envManaged:
			problems = append(problems, engine.NewError(engine.CodeEnvRefused, name,
				"environment variable %q is set by Spork and cannot be changed in a recipe", name))
		case class == envUnlisted:
			problems = append(problems, engine.NewError(CodeEnvUnlisted, name,
				"environment variable %q is not allowed in a recipe: %s", name, reason))
		case class != envAllowed:
			problems = append(problems, engine.NewError(engine.CodeEnvRefused, name,
				"environment variable %q is not allowed in a recipe: %s", name, reason))
		default:
			canonical := strings.ToUpper(name)
			for _, r := range envRules() {
				if r.class == envAllowed && r.pattern == canonical && !r.valid(value) {
					problems = append(problems, engine.NewError(engine.CodeEnvInvalid, name,
						"the value of environment variable %q is not valid for it", name))
					canonical = ""
				}
			}
			if canonical != "" {
				out[canonical] = value
			}
		}
	}
	if len(problems) == 0 {
		return out, nil
	}
	// Report the first refusal with its code. The others follow in the
	// message, so a user sees every variable at once.
	first := problems[0]
	if len(problems) == 1 {
		return nil, first
	}
	var rest []string
	for _, p := range problems[1:] {
		rest = append(rest, p.Error())
	}
	return nil, engine.NewError(first.Code, first.Key, "%s; also: %s", first.Message, strings.Join(rest, "; "))
}

// buildEnv returns the complete environment of a start or of a run of the
// program: the system variables of the base environment, the port's own
// variables, the allowed variables of the recipe, and the key last.
func buildEnv(base []string, recipe map[string]string, key engine.Secret) ([]string, error) {
	set := portEnv()
	maps.Copy(set, recipe)
	if !key.IsZero() {
		set["VLLM_API_KEY"] = key.Reveal()
	}
	env, err := engine.BuildEnv(base, engine.EnvSpec{Refuse: refusedEnv(), Set: set})
	if err != nil {
		return nil, fmt.Errorf("build the environment: %w", err)
	}
	return env, nil
}

// programEnv is the environment for a run of the program that is not a
// start: no recipe and no key.
func (a *Adapter) programEnv() ([]string, error) {
	return buildEnv(a.baseEnv(), nil, engine.Secret{})
}

// ProgramEnv returns the environment of a run of the program from base, the
// same one that the adapter gives its own runs. The install of an engine uses
// it for the port's check, because the install has no adapter of its runs.
func ProgramEnv(base []string) ([]string, error) {
	return buildEnv(base, nil, engine.Secret{})
}
