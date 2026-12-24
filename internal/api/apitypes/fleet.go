package apitypes

import "time"

// TopicFleetInstance is the topic of the event that the fleet sends when an
// instance changes. Its data is the Instance as it is after the change.
//
// The fleet sends one event for every change of the state. It sends a change
// of the progress or of the detail at most four times a second, and a change
// of the requests in flight at most once a second; the last count always
// goes out.
const TopicFleetInstance = "fleet.instance"

// TopicFleetPolicy is the topic of the event that the fleet sends when its
// policy changes. Its data is the FleetPolicy after the change.
const TopicFleetPolicy = "fleet.policy"

// InstanceState is how far an instance is: one of the Instance constants.
type InstanceState string

// The states of an instance. A start leads from starting through loading to
// ready. A stop leads through stopping to stopped. A load that fails and an
// engine that ends by itself lead to failed. An instance in the state
// stopped or failed has ended, and its state does not change any more.
const (
	// InstanceQueued: the instance waits until the replies of the model that
	// it replaces end. It has no process, port, or log yet.
	InstanceQueued InstanceState = "queued"
	// InstanceStarting: the engine process runs, and its load has not begun.
	InstanceStarting InstanceState = "starting"
	// InstanceLoading: the engine reads the model.
	InstanceLoading InstanceState = "loading"
	// InstanceReady: the engine serves requests.
	InstanceReady InstanceState = "ready"
	// InstanceStopping: Spork asked the engine to stop, and its processes
	// have not all ended.
	InstanceStopping InstanceState = "stopping"
	// InstanceStopped: Spork ended the engine, or found at its own start
	// that the engine had ended.
	InstanceStopped InstanceState = "stopped"
	// InstanceFailed: the load failed, or the engine ended by itself.
	InstanceFailed InstanceState = "failed"
)

// Instance is one engine process that serves one model, as it is now. It is
// the answer of the routes that start and stop an instance, an entry of
// FleetResponse, and the data of the event TopicFleetInstance.
type Instance struct {
	// ID names the instance, such as "i-k3v9x2ab". It is new for every
	// start.
	ID string `json:"id"`
	// Engine is the ID of the engine, such as "fake".
	Engine string `json:"engine"`
	// EngineName is the name of the engine that people read.
	EngineName string `json:"engine_name"`
	// EngineVersion is the version of the engine copy that the instance runs
	// from, as the copy was found at the start. It is empty when it is not
	// known, as for an instance of an earlier version of Spork.
	EngineVersion string `json:"engine_version"`
	// Model is the ID of the model, as Model.ID gives it.
	Model string `json:"model"`
	// ModelName is the name of the model that people read.
	ModelName string `json:"model_name"`
	// ServedName is the name under which the engine serves the model: the
	// "model" value of a request.
	ServedName string `json:"served_name"`
	// State is how far the instance is.
	State InstanceState `json:"state"`
	// Progress is the part of the load that is done, from 0 to 1. It is null
	// when the engine does not say.
	Progress *float64 `json:"progress" tstype:"number | null,required"`
	// Detail is the short text of the engine about its load. It is empty
	// when the engine gives none.
	Detail string `json:"detail"`
	// Port is the TCP port on which the engine listens, on 127.0.0.1.
	Port int `json:"port"`
	// PID is the process ID of the engine process.
	PID int `json:"pid"`
	// StartedAt is when the engine process started. For a queued instance it
	// is when the load was asked for.
	StartedAt time.Time `json:"started_at"`
	// ReadyAt is when the engine became ready. It is null for an instance
	// that never was ready.
	ReadyAt *time.Time `json:"ready_at" tstype:"string /* RFC 3339 */ | null,required"`
	// StoppedAt is when Spork saw that the instance had ended. It is null
	// for an instance that has not ended.
	StoppedAt *time.Time `json:"stopped_at" tstype:"string /* RFC 3339 */ | null,required"`
	// LoadSeconds is the time from StartedAt to ReadyAt, in seconds. It is
	// null for an instance that never was ready.
	LoadSeconds *float64 `json:"load_seconds" tstype:"number | null,required"`
	// ReadyTimeoutSeconds is how long the load may take, in seconds. The
	// engine adapter sets it. Spork ends a load that takes longer.
	ReadyTimeoutSeconds float64 `json:"ready_timeout_seconds"`
	// ContextLength is the context length in tokens: the one that the engine
	// reports, and the one of the model until the engine reports its own.
	ContextLength int `json:"context_length"`
	// ThinkingSwitch is true when the loaded model thinks and a chat request
	// with the reasoning_effort "none" turns that off. It is false until the
	// instance is ready, and when Spork does not know.
	ThinkingSwitch bool `json:"thinking_switch"`
	// ReportsPromptProgress says whether the engine takes
	// ChatRequest.ReturnProgress. It is false for an instance that an earlier
	// version of Spork started.
	ReportsPromptProgress bool `json:"reports_prompt_progress"`
	// Failure says why the instance ended, when it did not end by a stop
	// that somebody asked for. It is always set in the state failed. In the
	// state stopped it is set only with one of the codes
	// FailureDaemonRestarted, FailureEndedWhileAway, FailureStopFailed and
	// FailureLeftRunning. It is null otherwise.
	Failure *InstanceFailure `json:"failure" tstype:"InstanceFailure | null,required"`
	// Settings are the launch settings of the start whose value differs
	// from the default of the engine, by option name. A value is a string,
	// a number or a boolean. The settings that Spork sets itself are not in
	// it. It is empty for a start with the defaults.
	Settings map[string]any `json:"settings" tstype:"{ [key: string]: string | number | boolean },required"`
	// SettingSources says where each launch setting of the start came from,
	// by option name: one of the SettingSource constants. It names every
	// option that the start sent, also one whose value is the default of
	// the engine. It is empty for a start that sent none, and for an
	// instance of an earlier version of Spork.
	SettingSources map[string]string `json:"setting_sources"`
	// LeftOut lists the saved launch settings that the start did not send,
	// because the engine no longer takes their key or their value, each with
	// its key and the reason. It is empty when the start sent every saved
	// setting, and for a start that named its own settings.
	LeftOut []LaunchProblem `json:"left_out"`
	// CommandLine is the program and the arguments that the engine was
	// started with, for people to read. Every secret is masked, and the
	// engine key never travels as an argument. It is empty when it is not
	// known.
	CommandLine string `json:"command_line"`
	// LastUsedAt is when the last gateway request of the instance ended. It
	// is null while no request has ended. Idle unload counts from it, or
	// from ReadyAt before the first request.
	LastUsedAt *time.Time `json:"last_used_at" tstype:"string /* RFC 3339 */ | null,required"`
	// StopReason says why Spork stopped the instance by itself: one of the
	// StopReason constants. It is empty for an instance that has not
	// stopped, and for one that a person, a client or the end of the daemon
	// stopped.
	StopReason string `json:"stop_reason"`
	// StartReason says why the instance started when no person asked for
	// it: one of the StartReason constants. It is empty for a start from the
	// workbench or the command line, and for an instance of an earlier
	// version of Spork.
	StartReason string `json:"start_reason"`
	// InFlight is the number of gateway requests that the instance answers
	// now: requests of clients, of the workbench Chat and of the bench. A
	// request that waits for a load does not count. The state file keeps no
	// count.
	InFlight int `json:"in_flight"`
	// GPUMemoryBytes is the dedicated GPU memory that the processes of the
	// engine use now, as Windows counts it for each process. It is null while the
	// instance is not ready and when there is no reading. It is never estimated.
	GPUMemoryBytes *int64 `json:"gpu_memory_bytes" tstype:"number | null,required"`
	// RAMBytes is the RAM that the processes of the engine have in use now,
	// mapped model files included. It is null like GPUMemoryBytes. It is null
	// on every system for now: on Windows the working set is not an honest
	// number of a model (D1312). Do not add the two: neither says that it is
	// complete.
	RAMBytes *int64 `json:"ram_bytes" tstype:"number | null,required"`
	// Replaces names the instance that this load replaces. It is left out
	// for a load that replaces none.
	Replaces *InstanceReplaces `json:"replaces,omitempty"`
	// StopUnconfirmed is set while Spork cannot confirm that the engine of
	// this instance has ended. The state is then stopped or failed, and Spork
	// starts no model until a stop of this instance works. It is left out for
	// every other instance. It does not depend on the code of Failure: an
	// instance that failed on its own keeps its code.
	StopUnconfirmed *InstanceStopUnconfirmed `json:"stop_unconfirmed,omitempty"`
	// EngineFault is set after the engine failed inside a request while the
	// model was loaded. The state stays ready, because the next request is
	// what starts the engine again. It is left out for an engine that did not
	// fail since its load.
	EngineFault *InstanceEngineFault `json:"engine_fault,omitempty"`
	// Recipe is the name of the recipe that the model was loaded with. It is
	// left out for a start without a recipe, and for an instance of an
	// earlier version of Spork.
	Recipe string `json:"recipe,omitempty"`
}

// InstanceReplaces is the loaded model that a load replaces.
type InstanceReplaces struct {
	// Instance is the ID of the replaced instance.
	Instance string `json:"instance"`
	// Model is the ID of the replaced model.
	Model string `json:"model"`
	// ModelName is the name of the replaced model that people read.
	ModelName string `json:"model_name"`
	// Unload is how far the unload of the replaced model is.
	Unload ReplaceUnload `json:"unload"`
}

// InstanceStopUnconfirmed says what is known about an engine whose end Spork
// could not confirm.
type InstanceStopUnconfirmed struct {
	// Retrying says that a stop of the instance runs again now.
	Retrying bool `json:"retrying"`
	// Message names the cause, the processes that may still run, how to check
	// them, and the next step, for people to read.
	Message string `json:"message"`
}

// InstanceEngineFault says that the engine of a loaded model failed inside a
// request, and whether it serves now.
type InstanceEngineFault struct {
	// Phase says whether the engine serves now.
	Phase EngineFaultPhase `json:"phase"`
	// Count is the number of failures that Spork noticed since the load.
	Count int `json:"count"`
	// LastAt is when Spork noticed the last one.
	LastAt time.Time `json:"last_at"`
	// Message is the text of the engine. It is empty when the text could hold
	// a path or a part of a request. The engine log then has the details.
	Message string `json:"message"`
	// Advice is the next step. It is null until the second failure.
	Advice *FailureAdvice `json:"advice"`
}

// EngineFaultPhase is one of the EngineFault constants.
type EngineFaultPhase string

const (
	// EngineFaultStopped is the phase of an engine that does not run. While the
	// instance runs, the next request starts it.
	EngineFaultStopped EngineFaultPhase = "stopped"
	// EngineFaultStarting is the phase of an engine that loads the model again.
	EngineFaultStarting EngineFaultPhase = "starting"
	// EngineFaultServing is the phase of an engine that answers requests again.
	EngineFaultServing EngineFaultPhase = "serving"
)

// BusyReasonStopUnconfirmed is the value of the detail "reason" of CodeBusy
// when a load is refused because Spork could not confirm that the engine of
// the named instance has ended. Every other refusal with CodeBusy has no
// reason.
const BusyReasonStopUnconfirmed = "stop_unconfirmed"

// ReplaceUnload is how far the unload of the replaced model is: one of the
// ReplaceUnload constants.
type ReplaceUnload string

const (
	// ReplaceUnloadNotStarted says that this load did not unload the model.
	ReplaceUnloadNotStarted ReplaceUnload = "not_started"
	// ReplaceUnloadStarted says that the unload runs, and a cancel does not
	// undo it.
	ReplaceUnloadStarted ReplaceUnload = "started"
	// ReplaceUnloadDone says that Spork unloaded the model for this load.
	ReplaceUnloadDone ReplaceUnload = "done"
)

// ReplaceWaitMaxSeconds is how long a queued load waits for the replies of
// the model that it replaces, in seconds.
const ReplaceWaitMaxSeconds = 1800

// InstanceFailure says why an instance ended.
type InstanceFailure struct {
	// Class is why the engine process ended, as the engine adapter reads the
	// exit code and the log: "clean", "refused_setting", "out_of_memory",
	// "missing_library", "port_in_use", "crash" or "unknown". It is
	// "unknown" when no exit code of the engine's own says something: Spork
	// ended the process itself, or nobody saw the process end.
	Class string `json:"class"`
	// Code is stable and for programs: one of the Failure constants.
	Code string `json:"code"`
	// Message is for people. Its words can change from version to version.
	Message string `json:"message"`
	// LogTail holds the last lines of the engine log, oldest first, 40 at
	// most. The engine key is masked in them.
	LogTail []string `json:"log_tail"`
	// Advice says in plain words why the instance failed and what to do
	// next. It is null when no advice applies, such as a stop that Spork
	// could not confirm. The Advice is fixed when the failure is recorded,
	// so every read gives the same advice.
	Advice *FailureAdvice `json:"advice" tstype:"FailureAdvice | null,required"`
}

// FailureAdvice says why a load failed and what to do next. Its texts are
// fixed by the daemon. It holds no log line, no prompt, no reply, no path and
// no secret.
type FailureAdvice struct {
	// Code is the cause, stable and for programs, such as "commit_limit".
	Code string `json:"code"`
	// Certain is false when the cause is inferred. The cause text then says
	// "probably".
	Certain bool `json:"certain"`
	// Cause is one or two sentences in plain words.
	Cause string `json:"cause"`
	// NextStep is one sentence.
	NextStep string `json:"next_step"`
	// Action is the one action that the page offers: one of the AdviceAction
	// constants. It is empty when the advice offers none.
	Action string `json:"action"`
	// FieldNote names the field note that says what the cause says, such as
	// "FN-07". It is empty when no note says it.
	FieldNote string `json:"field_note"`
	// Setting is the launch setting that the log names. It is set only when
	// the start sent that key: a key of the instance's setting sources. It is
	// empty otherwise.
	Setting string `json:"setting"`
	// HarmlessLines holds the indexes into log_tail of the lines that are
	// expected noise at the start of the engine. It is never null: it is an
	// empty list when no line is.
	HarmlessLines []int `json:"harmless_lines"`
	// ReportURL is the address of the new-issue page of the repository. It is
	// set only for the action "report", and it carries no text of the failure.
	ReportURL string `json:"report_url,omitempty"`
}

// The actions of FailureAdvice.Action.
const (
	// AdviceActionLoadAgain loads the same model with its saved settings.
	AdviceActionLoadAgain = "load_again"
	// AdviceActionLaunchSettings opens the launch settings of the model.
	AdviceActionLaunchSettings = "launch_settings"
	// AdviceActionDoctor opens the Doctor page.
	AdviceActionDoctor = "doctor"
	// AdviceActionEngines opens the Engines tab of the Models page.
	AdviceActionEngines = "engines"
	// AdviceActionModels opens the Models page.
	AdviceActionModels = "models"
	// AdviceActionReport opens the bug form on GitHub. The person opens it.
	AdviceActionReport = "report"
)

// The codes of InstanceFailure.Code.
const (
	// FailureEngineExited: the engine process ended by itself, during the
	// load or after it.
	FailureEngineExited = "engine_exited"
	// FailureLoadFailed: the engine reported that the load failed.
	FailureLoadFailed = "load_failed"
	// FailureReadyTimeout: the engine was not ready within
	// Instance.ReadyTimeoutSeconds, and Spork ended it.
	FailureReadyTimeout = "ready_timeout"
	// FailureDaemonRestarted: a new daemon found the engine of the daemon
	// before it and ended it. The state is stopped.
	FailureDaemonRestarted = "daemon_restarted"
	// FailureEndedWhileAway: a new daemon found that the engine had ended
	// while no daemon ran. The state is stopped.
	FailureEndedWhileAway = "ended_while_away"
	// FailureStopFailed: Spork could not confirm that the engine process
	// ended. The process may still run, and no other model starts until a
	// stop of this instance confirms the end. The state is stopped.
	// Instance.StopUnconfirmed says whether that is still so.
	FailureStopFailed = "stop_failed"
	// FailureLeftRunning: a new daemon found a process of the engine that it
	// could not prove to be its own, or that runs another program, and left it
	// running. The process can still hold memory. The state is stopped.
	FailureLeftRunning = "left_running"
	// FailureRepliesRunning: the loaded model still answered at the end of
	// the wait of a queued load. Nothing was unloaded.
	FailureRepliesRunning = "replies_running"
)

// The values of Instance.StopReason.
const (
	// StopReasonIdle: the instance answered no gateway request for the idle
	// time of the fleet policy.
	StopReasonIdle = "idle"
	// StopReasonSwap: a load on demand of another model took its place.
	StopReasonSwap = "swap"
)

// The values of Instance.StartReason.
const (
	// StartReasonOnDemand: a request of the gateway named the model, and
	// Spork loaded it on demand.
	StartReasonOnDemand = "on_demand"
	// StartReasonSwapFailed: Spork had unloaded this model for a load on
	// demand of another model, that load failed before its model was ready,
	// and Spork loaded this model again with the launch settings that it ran
	// with.
	StartReasonSwapFailed = "swap_failed"
)

// FleetPolicy is when the fleet unloads a model by itself. It is the answer
// of GET and PUT /api/v1/fleet/policy, the body of the PUT, and the data of
// the event TopicFleetPolicy. The PUT replaces the whole policy.
type FleetPolicy struct {
	// IdleUnloadMinutes is how long a loaded model may go without a gateway
	// request before Spork unloads it, in minutes, from 0 to
	// IdleUnloadMinutesMax. 0 turns idle unload off, and is the value until
	// the user sets one. A request in flight counts as a use.
	IdleUnloadMinutes int `json:"idle_unload_minutes" openapi:"optional"`
	// Pinned holds the IDs of the models that Spork keeps loaded: it never
	// unloads them for idleness, and never to load another model on demand.
	// A person can still unload them. The answer holds the list sorted, each
	// ID once. A body without the field, or with an empty list, pins none.
	Pinned []string `json:"pinned" openapi:"optional"`
}

// The limits of FleetPolicy. A body over a limit gets the code
// CodeInvalidRequest, with the field at fault as "field" in the detail.
const (
	// IdleUnloadMinutesMax is the largest idle time: one day.
	IdleUnloadMinutesMax = 1440
	// PinnedMax is the largest number of pinned models.
	PinnedMax = 64
	// PinnedIDMaxBytes is the longest model ID in the list of pinned
	// models, in bytes.
	PinnedIDMaxBytes = 512
)

// Model is one model that this daemon can serve, or a file of the kind
// ModelKindOther that no engine serves.
type Model struct {
	// ID names the model in StartInstanceRequest.Model.
	ID string `json:"id"`
	// Name is the name that people read.
	Name string `json:"name"`
	// ServedName is the name under which an engine serves the model: the
	// "model" value of a request. Two models can share it. It is absent for
	// the kind ModelKindOther.
	ServedName string `json:"served_name,omitempty"`
	// Alias is the short name that the owner set for the model. It is absent
	// when there is none, for a draft (which takes no short name), and while
	// the file with the short names cannot be read.
	Alias string `json:"alias,omitempty"`
	// Engine is the ID of the engine that serves the model. It is empty for
	// the kind ModelKindOther.
	Engine string `json:"engine"`
	// Format is the file format of the model, such as "gguf".
	Format string `json:"format"`
	// SizeBytes is the size of the model on the disk.
	SizeBytes int64 `json:"size_bytes"`
	// ContextLength is the context length of the model in tokens, or 0 when
	// it is not known.
	ContextLength int `json:"context_length"`
	// Vision says that the model takes images.
	Vision bool `json:"vision"`
	// Demo says that the model is a pretend model of the fake engine. It
	// has no files.
	Demo bool `json:"demo"`
	// Path is where the model is on this machine: its file, the first file
	// of a set, or the folder of a checkpoint. It is empty for a demo model.
	Path string `json:"path"`
	// Kind says what the model is for: ModelKindModel, ModelKindDraft or
	// ModelKindOther. The daemon always fills it. The tag allows an empty
	// value only so that a value built by hand in the workbench tests stays
	// valid.
	Kind ModelKind `json:"kind,omitempty"`
	// GeneralType is the general.type that a file of the kind ModelKindOther
	// states. It is absent for every other kind, and when the file states an
	// empty type.
	GeneralType string `json:"general_type,omitempty"`
	// Architecture is the architecture that the model file states, or empty
	// when it states none or one that Spork refuses.
	Architecture string `json:"architecture,omitempty"`
	// Unsupported says that the engine copy cannot load the model. It is
	// absent when the copy knows the architecture, and when Spork cannot
	// tell.
	Unsupported *ModelUnsupported `json:"unsupported,omitempty"`
}

// ModelUnsupported says that the engine copy does not know the architecture
// of a model, so a load of the model fails before it starts.
type ModelUnsupported struct {
	// Code is CodeModelNotSupported.
	Code string `json:"code"`
	// Message is one sentence for people, with the next step.
	Message string `json:"message"`
	// EngineVersion is the version of the engine copy. It is empty when the
	// version is not known.
	EngineVersion string `json:"engine_version"`
}

// ModelKind says what a model of the library is for.
type ModelKind string

const (
	// ModelKindModel is a model that Spork can load and serve.
	ModelKindModel ModelKind = "model"
	// ModelKindDraft is a draft model for speculative decoding. It runs only
	// beside another model, so Spork does not load it alone. A start of a
	// draft gets CodeModelIsDraft.
	ModelKindDraft ModelKind = "draft"
	// ModelKindOther is a GGUF file whose general.type Spork does not know.
	// Spork never loads it and leaves it out of the model list of the
	// gateway. It is in the library so that it can be deleted. A start of it
	// gets CodeModelNotFound.
	ModelKindOther ModelKind = "other"
)

// ModelsResponse is the answer of GET /api/v1/models.
type ModelsResponse struct {
	// Models are the models of the library, drafts and files of the kind
	// ModelKindOther included. A draft has the kind ModelKindDraft.
	Models []Model `json:"models"`
}

// FleetResponse is the answer of GET /api/v1/fleet.
type FleetResponse struct {
	// Instances are the instances, newest first: the one that runs, and the
	// last ones that ended.
	Instances []Instance `json:"instances"`
}

// StartInstanceRequest is the body of POST /api/v1/fleet/instances. The
// answer is the Instance in the state starting, with the status 202. With
// Replace the answer is the Instance in the state queued.
type StartInstanceRequest struct {
	// Model is the ID of the model to serve.
	Model string `json:"model"`
	// Options are the launch settings: the option names of the engine and
	// their values. A value is a string, a number or a boolean. The field
	// can be left out. Each option whose key the settings route lists is
	// checked against its setting before anything starts. A value that does
	// not fit gets the code CodeOptionValueInvalid.
	//
	// A start with no options uses the saved settings of the model
	// (PUT /api/v1/models/{id}/settings). A start with options uses those
	// alone. In both cases, on an engine whose cache grows with the
	// conversation, a start whose settings hold no context length gets the
	// full context length of the model.
	Options map[string]any `json:"options" openapi:"optional"`
	// IgnoreUnsupported starts the model even when the engine copy does not
	// know its architecture. The check is skipped, so the load may fail
	// after the running model has stopped. The field can be left out.
	IgnoreUnsupported bool `json:"ignore_unsupported,omitempty"`
	// Replace is the ID of the loaded instance that this load replaces. The
	// answer is then an Instance in the state queued: Spork waits until the
	// replies of that instance end, unloads it, and loads this model. Another
	// loaded instance than the named one gives the code CodeBusy. The field
	// can be left out. With no loaded model it changes nothing.
	Replace string `json:"replace,omitempty"`
	// ReplacePinned lets Replace unload a pinned model. Without it such a
	// request gets the code CodeModelPinned.
	ReplacePinned bool `json:"replace_pinned,omitempty"`
	// Recipe is the name of a recipe of the model. The start then uses the
	// launch settings of that recipe, and nothing of the saved settings or of
	// the proposal. Do not send it with options: the request gets the code
	// CodeInvalidRequest. An unknown name gets CodeRecipeNotFound and nothing
	// starts. The field can be left out.
	Recipe string `json:"recipe,omitempty"`
}

// The limits of the launch settings of StartInstanceRequest. A request
// over a limit gets the code CodeInvalidRequest.
const (
	// StartOptionsMax is the largest number of launch settings.
	StartOptionsMax = 64
	// StartOptionTextMaxBytes is the longest text value of a launch
	// setting, in bytes.
	StartOptionTextMaxBytes = 4096
)

// InstanceLogResponse is the answer of
// GET /api/v1/fleet/instances/{id}/log.
type InstanceLogResponse struct {
	// Lines are the last lines of the engine log, oldest first. The engine
	// key is masked in them.
	Lines []string `json:"lines"`
}

// InstanceLogLinesParameter is the name of the query parameter of the log
// route that says how many lines to send: a whole number from 1 to
// InstanceLogMaxLines. Without it the route sends InstanceLogDefaultLines.
const InstanceLogLinesParameter = "lines"

// InstanceStopWhileParameter is the name of the query parameter of the stop
// route that limits the stop to a load that is still queued and whose unload
// of the replaced model has not started. Its one value is the state queued. In
// any other state, and for a queued load past its unload, the route stops
// nothing and answers with the instance as it is.
const InstanceStopWhileParameter = "while"

// The limits of the log route.
const (
	// InstanceLogDefaultLines is the number of lines that the log route
	// sends when the request names none.
	InstanceLogDefaultLines = 200
	// InstanceLogMaxLines is the largest number of lines that the log route
	// sends.
	InstanceLogMaxLines = 2000
)

// LaunchProblem is one entry of the list "problems" in the detail of an
// error with the code CodeLaunchRefused.
type LaunchProblem struct {
	// Code is the engine adapter's own code, such as "option_refused".
	Code string `json:"code"`
	// Key names the option at fault. It is empty when no single option is at
	// fault.
	Key string `json:"key"`
	// Message is for people.
	Message string `json:"message"`
}

// Setting is one launch setting of an engine, as the answer of
// GET /api/v1/models/{id}/settings gives it.
type Setting struct {
	// Key is the option name, as the engine spells it without the dashes in
	// front. It is the key in StartInstanceRequest.Options.
	Key string `json:"key"`
	// Label is the name of the setting that people read.
	Label string `json:"label"`
	// Help says what the setting does, in the words of the engine adapter.
	Help string `json:"help"`
	// Type is the type of the value: one of the Setting constants.
	Type string `json:"type"`
	// Group is SettingGroupSimple or SettingGroupAdvanced.
	Group string `json:"group"`
	// Unit is the unit of a number, such as "tokens". It is empty when the
	// number has none.
	Unit string `json:"unit"`
	// Min and Max limit a number. Both ends are allowed values. Each is
	// null when the number has no such limit.
	Min *float64 `json:"min" tstype:"number | null,required"`
	Max *float64 `json:"max" tstype:"number | null,required"`
	// Choices are the allowed values of a choice. The list is empty for
	// every other type.
	Choices []string `json:"choices"`
	// Default is the value that the engine uses when the start sets none.
	// It is null when the engine has no fixed default. A switch with no
	// default is off.
	Default any `json:"default" tstype:"string | number | boolean | null,required"`
	// JSON bounds a value of type SettingJSON. It is absent for every other
	// type. The value is text that holds one JSON object within these
	// bounds.
	JSON *SettingJSONBounds `json:"json,omitempty"`
}

// The types of a Setting.
const (
	SettingBool   = "bool"
	SettingInt    = "int"
	SettingFloat  = "float"
	SettingString = "string"
	SettingChoice = "choice"
	// SettingJSON is text that holds one JSON object. Setting.JSON gives its
	// bounds.
	SettingJSON = "json"
	// SettingPath is the absolute path of a folder of a model in the
	// library. The value is text.
	SettingPath = "path"
)

// SettingJSONBounds states the bounds of a SettingJSON value. The bounds
// are for display: the daemon checks every value again when it is saved and
// when a start is planned.
type SettingJSONBounds struct {
	// MaxBytes is the largest size of the text, in bytes.
	MaxBytes int `json:"max_bytes"`
	// MaxDepth is the number of objects that the value may nest, the top
	// object included. 1 means a flat object.
	MaxDepth int `json:"max_depth"`
	// MaxKeys is the largest number of keys in one object.
	MaxKeys int `json:"max_keys"`
	// Open says that the object takes any key that fits KeyPattern. An open
	// object has no Fields. A closed object takes only the keys of Fields.
	Open bool `json:"open"`
	// KeyPattern is the regular expression that every key must match, in an
	// open object. It is empty for a closed object.
	KeyPattern string `json:"key_pattern"`
	// Denied are the keys that no object of an open value may hold, at any
	// depth. The list is empty for a closed object.
	Denied []string `json:"denied"`
	// Scalars says that every value of an open object is true or false, a
	// number or text. A nested object or a list is then refused.
	Scalars bool `json:"scalars"`
	// ValuePattern is the regular expression that every text value of an
	// open object must match in full. It is empty for no rule.
	ValuePattern string `json:"value_pattern"`
	// ValueNoDoubleDot says that no text value of an open object holds two
	// dots in a row.
	ValueNoDoubleDot bool `json:"value_no_double_dot"`
	// Fields are the keys of a closed object, each with its own bounds. The
	// list is empty for an open object.
	Fields []SettingJSONField `json:"fields"`
}

// SettingJSONField is one key of a closed SettingJSONBounds object.
type SettingJSONField struct {
	// Key is the key, as the JSON text spells it.
	Key string `json:"key"`
	// Type is the type of the value: "bool", "int", "float", "string",
	// "choice", "path" or "int_list".
	Type string `json:"type"`
	// Min and Max limit a number, or each item of an int_list. Each is null
	// when the limit is unknown.
	Min *float64 `json:"min" tstype:"number | null,required"`
	Max *float64 `json:"max" tstype:"number | null,required"`
	// Choices are the allowed values of a choice. The list is empty for
	// every other type.
	Choices []string `json:"choices"`
	// MaxLen is the longest text in bytes, or the longest list in items. It
	// is 0 when the type has no such limit.
	MaxLen int `json:"max_len"`
	// Pattern is the regular expression that the whole text must match. It
	// is empty for no rule.
	Pattern string `json:"pattern"`
}

// The groups of a Setting.
const (
	// SettingGroupSimple holds the settings that most users change.
	SettingGroupSimple = "simple"
	// SettingGroupAdvanced holds the settings that stay one step away.
	SettingGroupAdvanced = "advanced"
)

// Where a launch setting of a start comes from: the values of
// Instance.SettingSources and EffectiveSetting.Source.
const (
	// SettingSourceRequest: the request of the start named the value.
	SettingSourceRequest = "request"
	// SettingSourceSaved: the value is a saved launch setting of the model.
	SettingSourceSaved = "saved"
	// SettingSourceDefaultContext: neither the request nor the saved
	// settings named the context length, and Spork set it to the full
	// context length of the model. Spork does so only on an engine whose
	// cache grows with the conversation, so the full context costs no memory
	// at the start.
	SettingSourceDefaultContext = "default_context"
	// SettingSourceProposal: the start named no settings, the model has no
	// saved settings, and a rule of Spork proposed the value for this
	// machine and this model (LaunchProposal).
	SettingSourceProposal = "proposal"
	// SettingSourceRecipe: the start named a recipe of the model, and the
	// recipe holds the value.
	SettingSourceRecipe = "recipe"
)

// ModelSettingsResponse is the answer of GET, PUT and DELETE
// /api/v1/models/{id}/settings: the launch settings of the engine of the
// model, as the copy of the engine on this machine offers them, with the
// saved settings of the model and what a start with no settings sends now.
type ModelSettingsResponse struct {
	// Model is the ID of the model.
	Model string `json:"model"`
	// Engine is the ID of the engine that serves the model.
	Engine string `json:"engine"`
	// EngineName is the name of the engine that people read.
	EngineName string `json:"engine_name"`
	// ContextLength is the context length that the model states, in tokens,
	// or 0 when it is not known.
	ContextLength int `json:"context_length"`
	// ContextKey is the key of the setting that sets the context size, or
	// empty when the engine has none.
	ContextKey string `json:"context_key"`
	// ContextDefault is the context length, in tokens, that a start gets
	// when its settings name none, or 0 when the engine decides.
	ContextDefault int `json:"context_default"`
	// Settings are the settings, in the order of the engine adapter.
	Settings []Setting `json:"settings"`
	// Saved are the launch settings that were saved for the model, by
	// option name, as they were saved. A saved setting that the engine no
	// longer takes is here too, and SavedProblems names it. It is empty
	// when none are saved.
	Saved map[string]any `json:"saved" tstype:"{ [key: string]: string | number | boolean },required"`
	// SavedProblems lists the saved settings that a start leaves out,
	// because the engine no longer takes their key or their value.
	SavedProblems []LaunchProblem `json:"saved_problems"`
	// Effective lists what a start that names no settings sends now, in the
	// order of the option names, each with where it comes from.
	Effective []EffectiveSetting `json:"effective"`
	// Proposal is what Spork proposes for the launch settings of the model
	// on this machine, with the choice of the owner about it.
	Proposal LaunchProposal `json:"proposal"`
	// Recipes are the named sets of launch settings that were saved for the
	// model, sorted by name. It is absent when the model has none.
	Recipes []LaunchRecipe `json:"recipes,omitempty"`
}

// EffectiveSetting is one launch setting that a start with no settings
// sends.
type EffectiveSetting struct {
	// Key is the option name.
	Key string `json:"key"`
	// Value is the value: a string, a number or a boolean.
	Value any `json:"value" tstype:"string | number | boolean,required"`
	// Source is where the value comes from: SettingSourceSaved,
	// SettingSourceProposal or SettingSourceDefaultContext.
	Source string `json:"source"`
}

// LaunchProposal is what Spork proposes for the launch settings of a model
// on this machine. Each value comes from a rule that names its field note
// (docs/field-notes.md). A start that names no settings sends the values
// only while Applies is true.
type LaunchProposal struct {
	// Status is ProposalProposed when Values holds a value. Otherwise it
	// says why Spork proposes nothing: one of the Proposal constants.
	Status string `json:"status"`
	// Reason says why Spork proposes nothing, in English, for people who
	// read the API. It is empty for ProposalProposed. The workbench writes
	// its own words from Status.
	Reason string `json:"reason"`
	// Ignored says that the owner ignores the proposal for this model
	// (PUT /api/v1/models/{id}/settings/proposal). A clear of the saved
	// settings of the model forgets it.
	Ignored bool `json:"ignored"`
	// Applies says that a start that names no settings sends the values
	// now: Spork proposes values, the owner does not ignore them, and no
	// settings are saved for the model.
	Applies bool `json:"applies"`
	// Values are the proposed values, in the order of the rules. It is
	// empty unless Status is ProposalProposed.
	Values []ProposedSetting `json:"values"`
}

// ProposedSetting is one value that a rule proposes.
type ProposedSetting struct {
	// Key is the option name.
	Key string `json:"key"`
	// Value is the proposed value: a string, a number or a boolean.
	Value any `json:"value" tstype:"string | number | boolean,required"`
	// Rule names the rule: one of the ProposalRule constants.
	Rule string `json:"rule"`
	// Note is the ID of the field note that proves the value, such as
	// "FN-46".
	Note string `json:"note"`
	// Verified says that the value was measured on the reference machine of
	// the field notes.
	Verified bool `json:"verified"`
	// Reason says why, in English, for people who read the API. The
	// workbench writes its own words from Rule.
	Reason string `json:"reason"`
	// Replaces is the value that the setting has without the proposal: the
	// saved value, else the default of the engine. It is null when the
	// engine decides.
	Replaces any `json:"replaces" tstype:"string | number | boolean | null,required"`
	// ReplacesSource says what Replaces is: one of the Replaces constants.
	ReplacesSource string `json:"replaces_source"`
}

// ProposalRequest is the body of PUT /api/v1/models/{id}/settings/proposal:
// the choice of the owner about the proposed launch settings of the model.
// The answer is the ModelSettingsResponse after the change.
type ProposalRequest struct {
	// Ignored true ignores the proposal: a start that names no settings
	// sends no proposed value. False takes the choice back.
	Ignored bool `json:"ignored" openapi:"optional"`
}

// The values of LaunchProposal.Status.
const (
	// ProposalProposed: Spork proposes at least one value.
	ProposalProposed = "proposed"
	// ProposalNoRule: no rule of Spork applies to this engine, this model
	// and this machine.
	ProposalNoRule = "no_rule"
	// ProposalNotSpark: this machine is not an RTX Spark.
	ProposalNotSpark = "not_spark"
	// ProposalMachineUnknown: Spork could not tell whether this machine is
	// an RTX Spark.
	ProposalMachineUnknown = "machine_unknown"
	// ProposalModelUnreadable: Spork could not read what the rules need to
	// know about the model files.
	ProposalModelUnreadable = "model_unreadable"
)

// The values of ProposedSetting.ReplacesSource.
const (
	// ReplacesSaved: Replaces is the saved value of the model.
	ReplacesSaved = "saved"
	// ReplacesDefault: Replaces is the default of the engine.
	ReplacesDefault = "default"
	// ReplacesNone: the engine decides, and Replaces is null.
	ReplacesNone = "none"
)

// The rules that propose launch settings: the values of
// ProposedSetting.Rule.
const (
	// ProposalRuleResidentBudget30 caps the experts that Basalt holds in
	// RAM at 8 GiB while Windows sees from 29 to 32 GiB (field note FN-46).
	ProposalRuleResidentBudget30 = "basalt-resident-budget-ram30"
	// ProposalRuleResidentBudget46 caps the experts that Basalt holds in
	// RAM at 16 GiB while Windows sees from 45 to 48 GiB, for a pack larger
	// than the GPU share (field note FN-46).
	ProposalRuleResidentBudget46 = "basalt-resident-budget-ram46"
)

// RecipesMax is the most recipes that a model has.
const RecipesMax = 16

// LaunchRecipe is one named set of launch settings of a model. The name is
// the key of the recipe; a request names it after a colon, as in coder:long.
type LaunchRecipe struct {
	// Name is the name of the recipe: 1 to 32 lower case letters, digits,
	// dots and dashes.
	Name string `json:"name"`
	// Options are the launch settings of the recipe, by option name.
	Options map[string]any `json:"options" tstype:"{ [key: string]: string | number | boolean },required"`
}

// RecipeRequest is the body of PUT /api/v1/models/{id}/recipes/{name}. The
// options are the launch settings of the recipe. A recipe needs at least one.
// The answer is the ModelSettingsResponse after the change.
type RecipeRequest struct {
	// Options are the launch settings by option name. A value is a string,
	// a number or a boolean.
	Options map[string]any `json:"options" tstype:"{ [key: string]: string | number | boolean },required"`
}

// ModelSettingsRequest is the body of PUT /api/v1/models/{id}/settings. The
// options replace the saved launch settings of the model after the checks
// of a start: the limits of StartInstanceRequest give CodeInvalidRequest,
// and a key or a value that the engine does not take gives
// CodeOptionValueInvalid with the key. No options clear them, as DELETE
// does. The answer is the ModelSettingsResponse after the change.
type ModelSettingsRequest struct {
	// Options are the launch settings by option name. A value is a string,
	// a number or a boolean.
	Options map[string]any `json:"options" tstype:"{ [key: string]: string | number | boolean },required" openapi:"optional"`
}

// The codes of the fleet routes.
const (
	// CodeBusy: another instance starts, loads, serves or stops, and this
	// daemon runs one instance at a time. It is also the code while Spork
	// could not confirm the end of the engine of an instance: that engine
	// may still use the memory, and a stop of that instance tries again.
	// The detail names the instance as "instance", unless its start is so
	// new that it has no ID yet. The detail "reason" is then
	// BusyReasonStopUnconfirmed. The status is 409.
	CodeBusy = "busy"
	// CodeModelNotFound: the daemon knows no model with this ID. The status
	// is 404.
	CodeModelNotFound = "model_not_found"
	// CodeModelIsDraft: the model is a draft model for speculative
	// decoding, which runs only beside another model. Spork refuses the
	// start before it reserves the place, so nothing stops. The detail
	// names the model as "model". The status is 409.
	CodeModelIsDraft = "model_is_draft"
	// CodeModelNotSupported: the engine copy does not know the architecture
	// of the model, so it cannot load the model. Spork refuses the start
	// before it reserves the place, so nothing stops. The detail names the
	// model, the engine, its version and the architecture, and it carries
	// the advice. A start with ignore_unsupported skips the check. The
	// status is 409.
	CodeModelNotSupported = "model_not_supported"
	// CodeInstanceNotFound: the daemon knows no instance with this ID. The
	// status is 404.
	CodeInstanceNotFound = "instance_not_found"
	// CodeEngineUnknown: the model needs an engine that this daemon cannot
	// start. It has no adapter for the engine, or no copy of it. The detail
	// names the engine as "engine". The status is 422.
	CodeEngineUnknown = "engine_unknown"
	// CodeLaunchRefused: the engine adapter refused the launch settings. The
	// detail holds the adapter's own code as "engine_code", the option at
	// fault as "key", and every problem as a LaunchProblem in the list
	// "problems". The status is 422.
	CodeLaunchRefused = "launch_refused"
	// CodeNoFreePort: every port of the engine port range is in use. The
	// status is 503.
	CodeNoFreePort = "no_free_port"
	// CodeOptionValueInvalid: a launch setting of a start, or of a save of
	// the settings of a model, has a key or a value that the engine does not
	// take. It is the code of the engine contract for this case. The detail
	// names the setting as "key" and holds every problem as a LaunchProblem
	// in the list "problems". Each problem has its own code: a value that
	// does not fit its setting has CodeOptionValueInvalid, and a JSON or a
	// path value has one of the codes below. Nothing was started or saved.
	// The status is 400.
	CodeOptionValueInvalid = "option_value_invalid"
	// CodeOptionJSONInvalid: a JSON launch setting is not text that holds
	// one JSON object, or a value in it does not fit its field. It is the
	// code of a problem in the list "problems".
	CodeOptionJSONInvalid = "option_json_invalid"
	// CodeOptionJSONTooLarge: a JSON launch setting is over its size, its
	// depth, its key count or the length of a text. It is the code of a
	// problem in the list "problems".
	CodeOptionJSONTooLarge = "option_json_too_large"
	// CodeOptionJSONKeyRefused: a JSON launch setting holds a key that its
	// object does not allow. It is the code of a problem in the list
	// "problems".
	CodeOptionJSONKeyRefused = "option_json_key_refused"
	// CodeOptionPathRefused: a path launch setting, or a path inside a JSON
	// launch setting, is not an absolute folder path, does not exist, or is
	// not a folder of a model in the library. It is the code of a problem in
	// the list "problems".
	CodeOptionPathRefused = "option_path_refused"
	// CodeModelPinned: the loaded model is pinned, so Spork does not stop it
	// to load another model on demand, and a start with replace and without
	// replace_pinned does not stop it either. The detail names the instance
	// as "instance" and its model as "model". The status is 409.
	CodeModelPinned = "model_pinned"
	// CodeRecipeInvalid: a recipe that is saved has a name that is not a
	// recipe name, has no launch settings, or the model has the most recipes
	// already. The detail "field" names the part at fault: "name" or
	// "options". The status is 400.
	CodeRecipeInvalid = "recipe_invalid"
	// CodeRecipeNotFound: the model has no recipe with the name. The detail
	// names the model as "model" and the recipe as "recipe". Nothing loads or
	// stops. The status is 404.
	CodeRecipeNotFound = "recipe_not_found"
	// CodeModelWontFit: the fit verdict of the model with these launch
	// settings is will_not_fit, so Spork does not unload the loaded model for
	// it. The detail holds "model", and "limit" when the verdict names one.
	// The status is 409.
	CodeModelWontFit = "model_wont_fit"
)
