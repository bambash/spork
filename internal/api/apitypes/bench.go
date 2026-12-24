package apitypes

import "time"

// BenchState is how far a benchmark run is.
type BenchState string

// The states of a benchmark run.
const (
	// BenchRunning: the run measures now. At most one run is in this state.
	BenchRunning BenchState = "running"
	// BenchDone: every request of the run ended, and the results are
	// complete.
	BenchDone BenchState = "done"
	// BenchCancelled: somebody cancelled the run, or the daemon stopped
	// during it. The results hold the requests that ended before.
	BenchCancelled BenchState = "cancelled"
	// BenchFailed: a request failed, or the loaded model changed. Failure
	// says why.
	BenchFailed BenchState = "failed"
)

// BenchCaseKind says what a case of the benchmark suite measures.
type BenchCaseKind string

// The kinds of a case.
const (
	// BenchKindGeneration: a short prompt and a long reply. It measures the
	// time to the first token and the decode speed.
	BenchKindGeneration BenchCaseKind = "generation"
	// BenchKindPrompt: a long prompt of a set length and a short reply. It
	// measures the prompt speed.
	BenchKindPrompt BenchCaseKind = "prompt"
)

// The codes of BenchFailure.
const (
	// BenchFailureCancelled: somebody cancelled the run, or the daemon
	// stopped during it.
	BenchFailureCancelled = "cancelled"
	// BenchFailureModelChanged: before a request, the instance that the run
	// measures was no longer the ready one. A benchmark never loads a model,
	// so it stops.
	BenchFailureModelChanged = "model_changed"
	// BenchFailureRequest: the gateway or the engine answered a request with
	// an error, the reply broke off, or it held no token.
	BenchFailureRequest = "request_failed"
)

// The codes of the errors of the bench routes.
const (
	// CodeBenchBusy: a benchmark runs already. The status is 409.
	CodeBenchBusy = "bench_busy"
	// CodeNoModelLoaded: no instance is ready, so there is nothing to
	// measure. A benchmark never loads a model. The status is 409.
	CodeNoModelLoaded = "no_model_loaded"
	// CodeBenchNotFound: no benchmark run has this ID. The status is 404.
	CodeBenchNotFound = "bench_not_found"
	// CodeBenchNotRunning: the run has ended, so it cannot be cancelled.
	// The status is 409.
	CodeBenchNotRunning = "bench_not_running"
)

// BenchRun is one benchmark run: what it measured, on what, and the
// results. It holds everything needed to repeat it: the suite, the settings
// of the requests, the model and the engine with its version, the launch
// settings of the instance, and the machine. It holds no prompt and no
// reply: the prompts are the fixed texts of the suite that Suite names, and
// of a reply only the counts and the times are kept.
type BenchRun struct {
	// ID names the run, such as "b-20261219-153000-1a2b3c4d". It begins
	// with the start time in UTC, so the IDs sort by time.
	ID string `json:"id"`
	// State is how far the run is.
	State BenchState `json:"state"`
	// StartedAt is when the run started.
	StartedAt time.Time `json:"started_at"`
	// EndedAt is when the run ended. It is null while the run measures.
	EndedAt *time.Time `json:"ended_at" tstype:"string /* RFC 3339 */ | null,required"`
	// Failure says why the run was cancelled or failed. It is null
	// otherwise.
	Failure *BenchFailure `json:"failure" tstype:"BenchFailure | null,required"`
	// Progress says how far the run is.
	Progress BenchProgress `json:"progress"`
	// Suite names the version of the cases and of their fixed texts.
	Suite string `json:"suite"`
	// Settings are the settings of every request of the run.
	Settings BenchSettings `json:"settings"`
	// Target is the model that the run measures, as it was loaded.
	Target BenchTarget `json:"target"`
	// Machine is the machine that the run measures on.
	Machine BenchMachine `json:"machine"`
	// Warmup is the first request, which fills the caches of the engine. It
	// does not count in the medians. It is null until it has ended.
	Warmup *BenchSample `json:"warmup" tstype:"BenchSample | null,required"`
	// Cases holds every case of the run in the order of the suite, with the
	// requests that have ended.
	Cases []BenchCaseResult `json:"cases"`
}

// BenchFailure says why a run did not finish.
type BenchFailure struct {
	// Code is one of the BenchFailure codes.
	Code string `json:"code"`
	// Message is for people.
	Message string `json:"message"`
}

// BenchProgress says how far a run is.
type BenchProgress struct {
	// Step is the number of the request that runs now, from 1. After the
	// end it is the number of the last request that started.
	Step int `json:"step"`
	// Steps is the number of requests of the run, the warm-up included.
	Steps int `json:"steps"`
	// Case is the ID of the case of the request that runs now. It is empty
	// after the end.
	Case string `json:"case"`
	// Run is the number of the measured request of the case, from 1. It is
	// 0 for the warm-up.
	Run int `json:"run"`
	// Runs is the number of measured requests of each case.
	Runs int `json:"runs"`
}

// BenchSettings are the settings of every request of a run.
type BenchSettings struct {
	// Temperature is the temperature of every request.
	Temperature float64 `json:"temperature"`
	// Runs is the number of measured requests of each case.
	Runs int `json:"runs"`
	// WarmupRuns is the number of warm-up requests before the measured
	// ones.
	WarmupRuns int `json:"warmup_runs"`
}

// BenchTarget is the instance that a run measures.
type BenchTarget struct {
	// InstanceID is the ID of the instance.
	InstanceID string `json:"instance_id"`
	// Model is the ID of the model.
	Model string `json:"model"`
	// ModelName is the name of the model that people read.
	ModelName string `json:"model_name"`
	// ServedName is the "model" value of the requests.
	ServedName string `json:"served_name"`
	// Engine is the ID of the engine.
	Engine string `json:"engine"`
	// EngineName is the name of the engine that people read.
	EngineName string `json:"engine_name"`
	// EngineVersion is the version of the engine copy that the instance
	// runs. It is empty when Spork does not know it.
	EngineVersion string `json:"engine_version"`
	// ContextLength is the context length of the instance in tokens.
	ContextLength int `json:"context_length"`
	// LaunchSettings are the launch settings of the instance whose value
	// differs from the default of the engine, as Instance.Settings gives
	// them. It is empty for a start with the defaults.
	LaunchSettings map[string]any `json:"launch_settings" tstype:"{ [key: string]: string | number | boolean },required"`
	// LoadSeconds is the load time of the instance in seconds, as the fleet
	// gave it when the run started. It is null for a run saved before Spork
	// stored the load time.
	LoadSeconds *float64 `json:"load_seconds" tstype:"number | null"`
}

// BenchMachine is the machine that a run measures on. It holds no host
// name, no user name and no serial number. A text is empty and a size is 0
// when Spork could not read it.
//
// A run file that has none of the last five fields was not recorded with
// them, so an absent field means "not recorded". A new run leaves out only a
// field that Spork could not read. An absent field and a zero value differ:
// MemoryKind "unknown" means that Spork looked and could not tell.
type BenchMachine struct {
	// Maker is the company that made the machine.
	Maker string `json:"maker"`
	// Product is the product name of the machine, as its firmware gives it.
	Product string `json:"product"`
	// GPU is the name of the GPU that Spork uses.
	GPU string `json:"gpu"`
	// DriverVersion is the version of the NVIDIA driver.
	DriverVersion string `json:"driver_version"`
	// GPUMemoryShareBytes is the memory of the GPU in bytes, as the driver
	// reports it.
	GPUMemoryShareBytes int64 `json:"gpu_memory_share_bytes"`
	// OS is the system of the run: MachineOSWindows or MachineOSLinux, or
	// another name that runtime.GOOS gives.
	OS string `json:"os,omitempty"`
	// Arch is the processor architecture of the system, such as "arm64" or
	// "amd64". On Windows it is the architecture that Windows runs on.
	Arch string `json:"arch,omitempty"`
	// WSL2 is true when the run is on Linux under WSL2, and false on every
	// other system. It is left out when the system could not say, such as a
	// Linux kernel that was not read.
	WSL2 *bool `json:"wsl2,omitempty"`
	// RAMBytes is the RAM that the system sees, in bytes. On an RTX Spark it
	// does not include the share of the GPU. Under WSL2 it is the RAM of the
	// virtual machine, not of the computer.
	RAMBytes int64 `json:"ram_bytes,omitempty"`
	// MemoryKind says whether the GPU shares the memory of the CPU. It is a
	// copy of MachineProfile.MemoryKind at the start of the run.
	MemoryKind MachineMemoryKind `json:"memory_kind,omitempty"`
}

// BenchSample is what one request measured.
type BenchSample struct {
	// PromptTokens is the number of prompt tokens that the reply's usage
	// block gives. It is 0 when the reply has no usage block.
	PromptTokens int `json:"prompt_tokens"`
	// CachedTokens is the number of those tokens that the engine had in
	// its cache.
	CachedTokens int `json:"cached_tokens"`
	// OutputTokens is the number of tokens of the reply.
	OutputTokens int `json:"output_tokens"`
	// TTFTSeconds is the time from the request to the first token.
	TTFTSeconds float64 `json:"ttft_seconds"`
	// DecodeTokensPerSecond is the output tokens less one, over the time
	// from the first token to the last. It is null for a reply of fewer
	// than two tokens.
	DecodeTokensPerSecond *float64 `json:"decode_tokens_per_second" tstype:"number | null,required"`
	// PromptTokensPerSecond is the prompt tokens that were not cached, over
	// the time to the first token. It is null when the reply has no usage
	// block.
	PromptTokensPerSecond *float64 `json:"prompt_tokens_per_second" tstype:"number | null,required"`
}

// BenchMedians are the medians of the measured requests of one case. A
// value is null when no request gave it.
type BenchMedians struct {
	TTFTSeconds           *float64 `json:"ttft_seconds" tstype:"number | null,required"`
	DecodeTokensPerSecond *float64 `json:"decode_tokens_per_second" tstype:"number | null,required"`
	PromptTokensPerSecond *float64 `json:"prompt_tokens_per_second" tstype:"number | null,required"`
}

// BenchCaseResult is one case of a run with its measured requests.
type BenchCaseResult struct {
	// ID names the case, such as "conversation" or "prompt-500".
	ID string `json:"id"`
	// Kind says what the case measures.
	Kind BenchCaseKind `json:"kind"`
	// PromptWords is the length of the text of a prompt case, in words. It
	// is 0 for a generation case.
	PromptWords int `json:"prompt_words"`
	// MaxTokens is the max_tokens value of the requests of the case.
	MaxTokens int `json:"max_tokens"`
	// Samples are the measured requests that have ended, in order.
	Samples []BenchSample `json:"samples"`
	// Median holds the medians of Samples.
	Median BenchMedians `json:"median"`
}

// BenchSummary is one saved run in the list.
type BenchSummary struct {
	ID        string       `json:"id"`
	State     BenchState   `json:"state"`
	StartedAt time.Time    `json:"started_at"`
	Target    BenchTarget  `json:"target"`
	Machine   BenchMachine `json:"machine"`
	// DecodeTokensPerSecond is the median decode speed over every measured
	// request of the generation cases. It is null when there is none.
	DecodeTokensPerSecond *float64 `json:"decode_tokens_per_second" tstype:"number | null,required"`
}

// BenchListResponse is the answer of GET /api/v1/bench.
type BenchListResponse struct {
	// Running is the run that the bench holds, or null. It measures now, or
	// it has just ended and is being saved. A saved run is never listed in
	// Results while it is held.
	Running *BenchRun `json:"running" tstype:"BenchRun | null,required"`
	// Results are the saved runs, newest first.
	Results []BenchSummary `json:"results"`
	// Keep is the number of runs that Spork keeps. A new run removes the
	// oldest beyond it.
	Keep int `json:"keep"`
}

// The codes of the device report route.
const (
	// CodeBenchNotDone: a run that the request names has not ended in the
	// state done. A report holds finished runs only. The status is 409.
	CodeBenchNotDone = "bench_not_done"
	// CodeBenchReportTooMany: the request names more runs than one report
	// holds. The status is 400.
	CodeBenchReportTooMany = "bench_report_too_many"
)

// BenchReportRequest is the body of POST /api/v1/bench/report.
type BenchReportRequest struct {
	// Runs are the IDs of the saved runs that the report holds, at most 10.
	// Each run must be in the state done. An empty list makes a report of
	// the machine alone.
	Runs []string `json:"runs" openapi:"optional"`
}

// BenchReport is the answer of POST /api/v1/bench/report. Spork sends the
// report nowhere: the owner reads it, copies it, or opens FormURL.
type BenchReport struct {
	// Markdown is the whole report. It holds no user name, host name,
	// serial number, MAC address or path.
	Markdown string `json:"markdown"`
	// FormURL is the address of the device report form on GitHub, with the
	// fields of the report in its query. It is at most 6,000 bytes long.
	FormURL string `json:"form_url"`
	// FormComplete says that FormURL fills the benchmark results and the
	// Doctor findings too. When it is false, the address fills only the
	// short fields, because the long ones do not fit.
	FormComplete bool `json:"form_complete"`
}
