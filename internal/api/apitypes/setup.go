package apitypes

// SetupStep names one step of the first-run setup. The steps come in this
// order, and a list of skipped steps is kept in this order too.
type SetupStep string

// The steps of the first-run setup.
const (
	// SetupStepEngine: an engine is installed or adopted.
	SetupStepEngine SetupStep = "engine"
	// SetupStepFolder: the models folder is set.
	SetupStepFolder SetupStep = "folder"
	// SetupStepModel: a model is downloaded.
	SetupStepModel SetupStep = "model"
	// SetupStepLoad: a model is loaded.
	SetupStepLoad SetupStep = "load"
	// SetupStepReply: the person got a first reply in setup.
	SetupStepReply SetupStep = "reply"
	// SetupStepConnect: a coding tool is connected.
	SetupStepConnect SetupStep = "connect"
)

// SetupState is the answer of GET and PUT /api/v1/setup: the choices that
// the person made in setup. It holds no fact about the machine. The
// workbench works out what is done from the other routes.
type SetupState struct {
	// Dismissed says that the person chose Not now. The invite of Home then
	// stays away on every device.
	Dismissed bool `json:"dismissed"`
	// Finished says that the person selected Finish.
	Finished bool `json:"finished"`
	// Replied says that the person got a first reply in setup.
	Replied bool `json:"replied"`
	// Skipped are the steps that the person skipped, in the order of the
	// SetupStep constants. It is never null.
	Skipped []SetupStep `json:"skipped"`
	// UpdatedAt is the time of the last save in RFC 3339 form, or null when
	// no state was saved.
	UpdatedAt *string `json:"updated_at" tstype:"string | null,required"`
}

// SetupRequest is the body of PUT /api/v1/setup. It replaces the whole
// state. A step that is not known, or that is named twice, gets
// CodeInvalidRequest with the step in the detail. A list of more than six
// steps is refused the same way. The answer is the SetupState after the
// save.
type SetupRequest struct {
	// Dismissed is the new value of SetupState.Dismissed.
	Dismissed bool `json:"dismissed" openapi:"optional"`
	// Finished is the new value of SetupState.Finished.
	Finished bool `json:"finished" openapi:"optional"`
	// Replied is the new value of SetupState.Replied.
	Replied bool `json:"replied" openapi:"optional"`
	// Skipped is the new list of skipped steps. A body without the field,
	// or with an empty list, skips no step.
	Skipped []SetupStep `json:"skipped" openapi:"optional"`
}
