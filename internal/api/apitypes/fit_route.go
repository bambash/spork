package apitypes

// FitListResponse is the answer of GET /api/v1/models/fit: one label for each
// model of the library, in the order of GET /api/v1/models. It is also the
// answer of GET /api/v1/catalog/fit, in the order of the catalog, with only the
// variants that have a download source and memory facts.
type FitListResponse struct {
	// Models holds one entry for each model, at most 512. It is never null.
	Models []FitListEntry `json:"models"`
	// Truncated says the library holds more models than Models shows.
	Truncated bool `json:"truncated"`
	// Basis says which machine reading the labels use. It is null when no
	// label uses a reading: a prep job runs, or an instance runs and no
	// reading was kept for it.
	Basis *FitBasis `json:"basis" tstype:"FitBasis | null,required"`
}

// FitListEntry is the label of one model in the list. Exactly one of Label
// and Unavailable is set.
type FitListEntry struct {
	// Model is the ID of the model, or of the catalog variant on the catalog
	// route.
	Model string `json:"model"`
	// Label is the verdict of the model. It is null when Unavailable is set.
	Label *FitLabel `json:"label" tstype:"FitLabel | null,required"`
	// Unavailable says why there is no label. It is null when Label is set.
	Unavailable *FitUnavailable `json:"unavailable" tstype:"FitUnavailable | null,required"`
	// Reason is weights_exceed_memory when the model has that reason and may
	// still load. It is left out in every other case. The verdict of the model
	// holds every reason.
	Reason *FitReason `json:"reason,omitempty"`
}

// FitRequest is the body of POST /api/v1/models/{id}/fit. The body changes
// nothing on the daemon.
type FitRequest struct {
	// Options are the launch settings to check. A request without the
	// field, or with an empty object, means the settings that a start with
	// no settings sends.
	Options map[string]any `json:"options" openapi:"optional"`
}

// FitAnswer is the answer of POST /api/v1/models/{id}/fit: the verdict of one
// load with the settings of the request. It is also the answer of
// GET /api/v1/catalog/fit/{id}, with the settings of a start that has none.
type FitAnswer struct {
	// Model is the ID of the model. On the catalog route it is the ID of the
	// catalog variant.
	Model string `json:"model"`
	// Engine is the ID of the engine that the model would run on.
	Engine string `json:"engine"`
	// Basis says which machine reading the verdict uses. It is null when no
	// reading was used.
	Basis *FitBasis `json:"basis" tstype:"FitBasis | null,required"`
	// Verdict is the full verdict. It is null when Unavailable is set.
	Verdict *FitVerdict `json:"verdict" tstype:"FitVerdict | null,required"`
	// Unavailable says why there is no verdict. It is null when Verdict is set.
	Unavailable *FitUnavailable `json:"unavailable" tstype:"FitUnavailable | null,required"`
	// Shown says what the page shows. It is null when Verdict is null.
	Shown *FitShown `json:"shown" tstype:"FitShown | null,required"`
}

// FitShown is the short form of a verdict that the page shows. It holds codes
// and numbers only. The page writes the words.
type FitShown struct {
	// Limit is the binding limit, when its status is over or tight.
	Limit *FitLimitCode `json:"limit" tstype:"FitLimitCode | null,required"`
	// Reason explains the label when no limit explains it by its sum, or it
	// is the rule that made a limit tight. It is null when none applies.
	Reason *FitReason `json:"reason" tstype:"FitReason | null,required"`
	// NextStep is the one next step. It is null for fits, and when no step
	// applies.
	NextStep *FitNextStep `json:"next_step" tstype:"FitNextStep | null,required"`
	// Tokens is the context of the shorter_context step. For the labels fits and
	// streams_from_disk it is the longest conversation that fits beside the
	// model, when that is shorter than the launch context. Otherwise it is null.
	Tokens *int64 `json:"tokens" tstype:"number | null,required"`
	// ContextTokens is the launch context that the verdict checked. It is
	// null when the context is not known.
	ContextTokens *int64 `json:"context_tokens" tstype:"number | null,required"`
}

// FitBasis says which machine reading a label uses.
type FitBasis string

// The values of FitBasis.
const (
	// FitBasisCurrent: no instance has not ended, so the reading is the window
	// of samples since the last instance ended.
	FitBasisCurrent FitBasis = "current"
	// FitBasisBeforeLoad: an instance has not ended, so the reading is the one
	// that the fleet kept when the start of that instance began.
	FitBasisBeforeLoad FitBasis = "before_load"
)

// FitUnavailable says why a label or a verdict is not given.
type FitUnavailable string

// The codes of FitUnavailable.
const (
	// FitUnavailablePrepRunning: a prep job is reserved or runs.
	FitUnavailablePrepRunning FitUnavailable = "prep_running"
	// FitUnavailableEngineNotChecked: no copy of the engine is kept in this run
	// of the daemon. The library list never searches for one. The other fit
	// routes search, so there it means that Spork found no usable copy.
	FitUnavailableEngineNotChecked FitUnavailable = "engine_not_checked"
	// FitUnavailableEngineNotModeled: the engine is not basalt, llamacpp or vllm.
	FitUnavailableEngineNotModeled FitUnavailable = "engine_not_modeled"
	// FitUnavailableNoIdleReading: an instance has not ended, and no reading
	// was kept for it, as after a load that began before the first vitals
	// sample.
	FitUnavailableNoIdleReading FitUnavailable = "no_idle_reading"
	// FitUnavailableMachineSettling: no vitals sample is in the window, or the
	// newest sample is older than 10 seconds.
	FitUnavailableMachineSettling FitUnavailable = "machine_settling"
	// FitUnavailableCheckFailed: the fit model failed. The daemon log has the
	// model ID and the fault type.
	FitUnavailableCheckFailed FitUnavailable = "check_failed"
)

// FitNextStep is the one step that the page suggests for a verdict. Each code
// names an action. The page writes the words.
type FitNextStep string

// The codes of FitNextStep.
const (
	FitNextStepShorterContext     FitNextStep = "shorter_context"
	FitNextStepSmallerModel       FitNextStep = "smaller_model"
	FitNextStepFreeRAM            FitNextStep = "free_ram"
	FitNextStepLowerRAMTier       FitNextStep = "lower_ram_tier"
	FitNextStepLargerPageFile     FitNextStep = "larger_page_file"
	FitNextStepFreeDisk           FitNextStep = "free_disk"
	FitNextStepSetRAMTier         FitNextStep = "set_ram_tier"
	FitNextStepSetExpertCache     FitNextStep = "set_expert_cache"
	FitNextStepSetContext         FitNextStep = "set_context"
	FitNextStepCheckSettings      FitNextStep = "check_settings"
	FitNextStepRemoveSetting      FitNextStep = "remove_setting"
	FitNextStepKeepDefaultContext FitNextStep = "keep_default_context"
	FitNextStepLargerKVCache      FitNextStep = "larger_kv_cache"
	FitNextStepWatchFirstLoad     FitNextStep = "watch_first_load"
	FitNextStepOpenDoctor         FitNextStep = "open_doctor"
	FitNextStepExpectSlower       FitNextStep = "expect_slower"
	FitNextStepChooseModel        FitNextStep = "choose_model"
	FitNextStepExpectSlowReplies  FitNextStep = "expect_slow_replies"
)
