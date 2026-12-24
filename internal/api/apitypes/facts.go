package apitypes

// ModelFacts is the answer of GET, PUT and DELETE
// /api/v1/models/{id}/facts: what the model list of the gateway
// (GET /v1/models) states about the model now, with where each fact comes
// from, and the facts that the owner set. The facts never change how an
// engine starts.
type ModelFacts struct {
	// Model is the ID of the model.
	Model string `json:"model"`
	// ContextLength is the context length in tokens that the model list
	// states: the context that a request gets. It is 0 when Spork does not
	// know it, and the list then states none.
	ContextLength int `json:"context_length"`
	// ContextSource is where ContextLength comes from: one of the
	// ContextSource constants.
	ContextSource string `json:"context_source"`
	// MaxOutputTokens is the longest reply in tokens that the model list
	// states, or 0 when it states none. It is the owner's value when that is
	// below the known context; else the default of the rule (see
	// MaxOutputDefault), or 0 when that is 0.
	MaxOutputTokens int `json:"max_output_tokens"`
	// MaxOutputSource is where MaxOutputTokens comes from: FactSourceOwner,
	// FactSourceDefault or FactSourceNone.
	MaxOutputSource string `json:"max_output_source"`
	// MaxOutputDefault is the longest reply that the list states when the
	// owner sets none: a quarter of the context, at most
	// MaxOutputDefaultMost tokens. It is 0 when the context is not known.
	MaxOutputDefault int `json:"max_output_default"`
	// Vision says whether the list states that the model takes images.
	Vision bool `json:"vision"`
	// VisionSource is where Vision comes from: FactSourceOwner or
	// FactSourceDetected.
	VisionSource string `json:"vision_source"`
	// VisionDetected says that the files of the model hold an image part.
	VisionDetected bool `json:"vision_detected"`
	// Reasoning says whether the list states that the model reasons. It is
	// null when Spork does not know, and the list then says nothing about
	// reasoning.
	Reasoning *bool `json:"reasoning" tstype:"boolean | null,required"`
	// ReasoningSource is FactSourceOwner, or FactSourceNone when Reasoning
	// is null.
	ReasoningSource string `json:"reasoning_source"`
	// ReasoningLevels are the reasoning levels that the owner set, in the
	// order of the ReasoningLevel constants. The list states them only when
	// Reasoning is true.
	ReasoningLevels []string `json:"reasoning_levels"`
	// Owner holds the facts that the owner set. A null field is not set.
	Owner ModelFactsRequest `json:"owner"`
	// RequestName is the name that a request sends for the model: the short
	// name when the owner set one, else the served name, else the model ID.
	// A request that sends it names this model alone.
	RequestName string `json:"request_name,omitempty"`
}

// ModelFactsRequest is the body of PUT /api/v1/models/{id}/facts: the facts
// that the owner sets for the model. It replaces every fact that the owner
// set before: a null field, or an empty list, sets nothing. A value that
// breaks a rule gets CodeFactInvalid with the field, and nothing changes.
// The saved launch settings of the model do not change. The answer is the
// ModelFacts after the save.
type ModelFactsRequest struct {
	// Alias is the short name that a request can send for the model. It is
	// 1 to 64 lower case letters, digits, dots or dashes, and it starts and
	// ends with a letter or a digit. An empty text sets no short name. No
	// other model can have the name, and a draft takes none.
	Alias string `json:"alias,omitempty"`
	// MaxOutputTokens is the longest reply in tokens: a whole number from 1
	// to the context that the model list states, or to MaxOutputMost when
	// that context is not known.
	MaxOutputTokens *int `json:"max_output_tokens" tstype:"number | null,required" openapi:"optional"`
	// Vision says whether the model takes images.
	Vision *bool `json:"vision" tstype:"boolean | null,required" openapi:"optional"`
	// Reasoning says whether the model reasons.
	Reasoning *bool `json:"reasoning" tstype:"boolean | null,required" openapi:"optional"`
	// ReasoningLevels are the reasoning levels that the model takes: at most
	// ReasoningLevelsMax of the ReasoningLevel constants, each once.
	ReasoningLevels []string `json:"reasoning_levels" openapi:"optional"`
}

// The values of ModelFacts.ContextSource.
const (
	// ContextSourceInstance: the context of the instance of the model that
	// is loaded or loading.
	ContextSourceInstance = "instance"
	// ContextSourceSaved: the saved context setting of the model, which a
	// start with no settings sends.
	ContextSourceSaved = "saved"
	// ContextSourceModel: the context that the model files state. A start
	// with no settings gets it: on an engine whose cache grows with the
	// conversation Spork sends it, and llama.cpp and vLLM use it when the
	// setting is left out.
	ContextSourceModel = "model"
	// ContextSourceNone: Spork does not know the context.
	ContextSourceNone = "none"
)

// The values of the other sources of ModelFacts.
const (
	// FactSourceOwner: the owner set the fact.
	FactSourceOwner = "owner"
	// FactSourceDetected: Spork read the fact from the model files.
	FactSourceDetected = "detected"
	// FactSourceDefault: the rule of Spork, such as a quarter of the context
	// for the longest reply.
	FactSourceDefault = "default"
	// FactSourceNone: Spork does not know the fact, and the list leaves it
	// out.
	FactSourceNone = "none"
)

// The reasoning levels that ModelFactsRequest.ReasoningLevels takes, in
// their order.
const (
	ReasoningLevelNone    = "none"
	ReasoningLevelMinimal = "minimal"
	ReasoningLevelLow     = "low"
	ReasoningLevelMedium  = "medium"
	ReasoningLevelHigh    = "high"
	ReasoningLevelXHigh   = "xhigh"
	ReasoningLevelMax     = "max"
)

// The limits of the facts.
const (
	// ReasoningLevelsMax is the largest number of reasoning levels.
	ReasoningLevelsMax = 8
	// MaxOutputMost is the longest reply that the owner can set for a model
	// whose context Spork does not know, in tokens.
	MaxOutputMost = 4194304
	// MaxOutputDefaultMost is the longest reply that the default rule
	// states, in tokens.
	MaxOutputDefaultMost = 32768
)

// The code of the facts routes.
const (
	// CodeFactInvalid: a fact of PUT /api/v1/models/{id}/facts breaks a rule.
	// The detail names the field as "field": one of the FactField constants.
	// Nothing was saved. The status is 400.
	CodeFactInvalid = "fact_invalid"
)

// The fields that an error with the code CodeFactInvalid names.
const (
	FactFieldAlias           = "alias"
	FactFieldMaxOutputTokens = "max_output_tokens"
	FactFieldReasoningLevels = "reasoning_levels"
)
