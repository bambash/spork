package fleet

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/advisor"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// Error is an error of the fleet that the caller can act on. The admin API
// passes its code, its message and its detail to the client.
type Error struct {
	// Code is stable and for programs: one of the codes that package
	// apitypes defines for the fleet routes.
	Code string
	// Message is for people. It is one sentence or more, and it never holds
	// a secret.
	Message string
	// Detail holds the values that belong to the code. It can be nil.
	Detail map[string]any
	// Err is the cause, or nil.
	Err error
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// ErrClosed is the error of a call that needs a running Manager, after
// Close.
var ErrClosed = errors.New("the fleet is closed")

// ErrModelNotFound is the error of ModelSource.Resolve for an ID that the
// source does not know. A source wraps it.
var ErrModelNotFound = errors.New("no model has this ID")

// ErrNotInstalled is the error of Installs.Installation for an engine that
// has no copy to start. An implementation wraps it.
var ErrNotInstalled = errors.New("no copy of the engine is installed")

// CodeOf returns the code of the fleet error in err, or an empty text when
// err holds none.
func CodeOf(err error) string {
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

// errBusy is the error of a start while another instance has not ended.
// active is the ID of that instance. It is empty while the other start has
// no instance yet.
func errBusy(active string) *Error {
	busy := &Error{
		Code: apitypes.CodeBusy,
		Message: "Spork runs one model at a time, and another one is in use now. " +
			"Stop it, wait until it has stopped, and start this model again.",
	}
	if active != "" {
		busy.Detail = map[string]any{"instance": active}
	}
	return busy
}

// prepRunningMessage is what a user reads when a model load waits for a prep
// job. It is the same text for a start and for a load on demand.
const prepRunningMessage = "A model conversion is running. Start the model when it has finished, or cancel the conversion."

// errPrepRunning is the error of a start while a prep job is reserved or runs.
// job is the ID of that job, or "" when the check names none.
func errPrepRunning(job string) *Error {
	e := &Error{Code: apitypes.CodePrepJobRunning, Message: prepRunningMessage}
	if job != "" {
		e.Detail = map[string]any{"job": job}
	}
	return e
}

// errUnconfirmed is the error of a start while the end of the engine of an
// instance is not confirmed. That engine may still hold its memory.
func errUnconfirmed(id string) *Error {
	return &Error{
		Code: apitypes.CodeBusy,
		Message: "Spork could not confirm that the engine of an earlier model has ended, and it may still use the memory. " +
			"Spork starts no model until an unload of that instance works. Unload it again, then start this model again.",
		Detail: map[string]any{"instance": id, "reason": apitypes.BusyReasonStopUnconfirmed},
	}
}

func errModelNotFound(id string, cause error) *Error {
	return &Error{
		Code:    apitypes.CodeModelNotFound,
		Message: "Spork knows no model with this ID. The list of models names the IDs that it can serve.",
		Detail:  map[string]any{"model": id},
		Err:     cause,
	}
}

// errModelIsDraft is the error of a start of a draft model. A draft runs
// only beside another model, and an engine fails to load it alone.
func errModelIsDraft(id string) *Error {
	return &Error{
		Code: apitypes.CodeModelIsDraft,
		Message: "This model is a draft model for speculative decoding. " +
			"It runs only beside another model, so Spork does not load it alone.",
		Detail: map[string]any{"model": id},
	}
}

func errInstanceNotFound(id string) *Error {
	return &Error{
		Code: apitypes.CodeInstanceNotFound,
		Message: "Spork knows no instance with this ID. " +
			"It keeps the instance that runs and the last ones that ended.",
		Detail: map[string]any{"instance": id},
	}
}

func errEngineUnknown(id engine.ID, cause error) *Error {
	return &Error{
		Code: apitypes.CodeEngineUnknown,
		Message: fmt.Sprintf("This model needs the engine %q, and this Spork cannot start that engine: "+
			"it has no adapter for it or no copy of it.", string(id)),
		Detail: map[string]any{"engine": string(id)},
		Err:    cause,
	}
}

func errNoFreePort(first, last int) *Error {
	e := &Error{
		Code: apitypes.CodeNoFreePort,
		Message: fmt.Sprintf("Every port from %d to %d is in use, so the engine has no port to listen on. "+
			"Close the program that holds these ports, or give Spork another port range in its settings.", first, last),
		Detail: map[string]any{"port_min": first, "port_max": last},
	}
	if a, ok := advisor.AdviseRefusal(apitypes.CodeNoFreePort, ""); ok {
		e.Detail["advice"] = adviceOf(a)
	}
	return e
}

// errLaunchRefused turns the refusal of an engine adapter into the error of
// the fleet. It returns nil when err holds no coded error of the engine
// contract: such an error is a failure of Spork and not a refusal.
//
// The key is masked in every message, because nothing but the rules of the
// engine package keeps an adapter from quoting it.
func errLaunchRefused(err error, key engine.Secret) *Error {
	found := engine.Errors(err)
	if len(found) == 0 {
		return nil
	}
	problems := make([]apitypes.LaunchProblem, 0, len(found))
	texts := make([]string, 0, len(found))
	for _, e := range found {
		text := maskText(key, e.Message)
		problems = append(problems, apitypes.LaunchProblem{Code: string(e.Code), Key: e.Key, Message: text})
		texts = append(texts, text)
	}
	detail := map[string]any{
		"engine_code": problems[0].Code,
		"key":         problems[0].Key,
		"problems":    problems,
	}
	if a, ok := advisor.AdviseRefusal(apitypes.CodeLaunchRefused, problems[0].Key); ok {
		detail["advice"] = adviceOf(a)
	}
	return &Error{
		Code:    apitypes.CodeLaunchRefused,
		Message: "The engine cannot start with these launch settings: " + strings.Join(texts, "; ") + ".",
		Detail:  detail,
		Err:     err,
	}
}

// errPinned is the error of a swap whose instance to replace serves a
// pinned model.
func errPinned(instanceID, modelID string) *Error {
	return &Error{
		Code: apitypes.CodeModelPinned,
		Message: "The loaded model is pinned, so Spork keeps it loaded and does not load another model in its place. " +
			"Unpin it or unload it on the Models page, and ask again.",
		Detail: map[string]any{"instance": instanceID, "model": modelID},
	}
}

// errReplacePinned is the error of a replacement of a pinned model that the
// request does not confirm. Nothing is unloaded.
func errReplacePinned(instanceID, modelID string) *Error {
	return &Error{
		Code:    apitypes.CodeModelPinned,
		Message: "The loaded model is pinned, so Spork does not replace it unless you confirm it. Nothing was unloaded.",
		Detail:  map[string]any{"instance": instanceID, "model": modelID},
	}
}

// errWontFit is the error of a replacement whose model does not fit with the
// launch settings. The message gives the reason of the verdict and the step
// that helps. Nothing is unloaded.
func errWontFit(modelID string, v apitypes.FitVerdict, shown *apitypes.FitShown) *Error {
	e := &Error{
		Code: apitypes.CodeModelWontFit,
		Message: "This model does not fit on this machine with these launch settings, so Spork did not unload the loaded model. " +
			wontFitReason(v, shown),
		Detail: map[string]any{"model": modelID},
	}
	if v.Binding != nil {
		e.Detail["limit"] = string(*v.Binding)
	}
	return e
}

// reloadStep ends the step of a limit that depends on the state of the
// machine. The fit uses the reading from before the load of the loaded model,
// so a change of the machine counts only after an unload.
const reloadStep = "then unload the loaded model and load this model."

// wontFitReason says why a model does not fit and what helps, for a verdict
// that is will_not_fit. A client of the gateway may read it: it holds no
// path, no name and no number of the machine. It names a shorter context only
// when the verdict holds a context that is not will_not_fit.
func wontFitReason(v apitypes.FitVerdict, shown *apitypes.FitShown) string {
	if slices.Contains(v.Reasons, apitypes.FitReasonWeightsGPUOnly) {
		return "The weights that the engine must keep in the GPU memory are larger than the GPU memory. " +
			"A shorter context does not help. Choose another model."
	}
	var limit apitypes.FitLimitCode
	if v.Binding != nil {
		limit = *v.Binding
	}
	cause, step := "", "Choose a smaller model."
	switch limit {
	case apitypes.FitLimitGPUMemory:
		cause = "The GPU memory is too small for this load. "
		if slices.Contains(v.Reasons, apitypes.FitReasonKVCacheTooSmall) {
			cause = "The room for the cache is smaller than the context needs. "
		}
	case apitypes.FitLimitWindowsRAM:
		cause = "The machine does not have enough free RAM for this load. "
		step = "Close programs that use a lot of memory, " + reloadStep
	case apitypes.FitLimitLockedRAM:
		cause = "The driver cannot lock as much RAM as this load needs. "
		step = "Set a smaller resident budget in the launch settings, or choose a smaller model."
	case apitypes.FitLimitCommit:
		cause = "The system cannot commit as much memory as this load needs. "
		step = "Close programs that use a lot of memory, " + reloadStep
		if shown != nil && shown.NextStep != nil && *shown.NextStep == apitypes.FitNextStepLargerPageFile {
			step = "Make the Windows page file larger, " + reloadStep
		}
	case apitypes.FitLimitDisk:
		cause = "The disk does not have enough free space for this load. "
		step = "Free space on the disk that holds your models, " + reloadStep
	}
	if shorterContextFits(v, shown) {
		step = "Lower the context length, or choose a smaller model."
	}
	return cause + step
}

// shorterContextFits reports whether the verdict holds a context below the one
// of the load whose label is not will_not_fit.
func shorterContextFits(v apitypes.FitVerdict, shown *apitypes.FitShown) bool {
	for _, c := range v.LargestContext {
		if c.Tokens == nil {
			continue
		}
		if shown == nil || shown.ContextTokens == nil || *c.Tokens < *shown.ContextTokens {
			return true
		}
	}
	return false
}

// errRepliesRunning is the failure of a queued load whose loaded model still
// answered at the end of the wait. Its code is the failure code of the wire.
// Nothing was unloaded.
func errRepliesRunning(n int) *Error {
	requests := "requests"
	if n == 1 {
		requests = "request"
	}
	return &Error{
		Code: apitypes.FailureRepliesRunning,
		Message: fmt.Sprintf("The loaded model still answered %d %s after 30 minutes. "+
			"Spork unloaded nothing. Load the model again, or unload the loaded model first.", n, requests),
	}
}

// errInvalidPolicy is the error of a policy with a value out of range.
// field names the field of the policy at fault.
func errInvalidPolicy(field, message string) *Error {
	return &Error{Code: apitypes.CodeInvalidRequest, Message: message, Detail: map[string]any{"field": field}}
}

// errSettingsInvalid is the error of a save of launch settings that the
// engine does not take. err holds the problems of the engine contract: a
// key that the engine does not take has the code option_unknown, and a
// value that does not fit its setting the code option_value_invalid. An
// error without such problems is a failure of Spork.
func errSettingsInvalid(err error) error {
	found := engine.Errors(err)
	if len(found) == 0 {
		return fmt.Errorf("check the launch settings: %w", err)
	}
	problems := make([]apitypes.LaunchProblem, 0, len(found))
	texts := make([]string, 0, len(found))
	for _, e := range found {
		problems = append(problems, apitypes.LaunchProblem{Code: string(e.Code), Key: e.Key, Message: e.Message})
		texts = append(texts, e.Message)
	}
	return &Error{
		Code:    apitypes.CodeOptionValueInvalid,
		Message: "Spork cannot save these launch settings: " + strings.Join(texts, "; ") + ". Nothing was saved.",
		Detail:  map[string]any{"key": problems[0].Key, "problems": problems},
		Err:     err,
	}
}

// errRecipeName is the error of a save of a recipe whose name is not a
// recipe name. The name is in no message: it is a text that a client sent.
func errRecipeName() *Error {
	return &Error{
		Code: apitypes.CodeRecipeInvalid,
		Message: "The name of a recipe must have 1 to 32 lower case letters, digits, dots or dashes, " +
			"and must start and end with a letter or a digit.",
		Detail: map[string]any{"field": "name"},
	}
}

// errRecipeNoOptions is the error of a save of a recipe with no launch
// settings.
func errRecipeNoOptions() *Error {
	return &Error{
		Code:    apitypes.CodeRecipeInvalid,
		Message: "A recipe needs at least one launch setting.",
		Detail:  map[string]any{"field": "options"},
	}
}

// errRecipesFull is the error of a save of a new recipe to a model that has
// the most recipes already.
func errRecipesFull() *Error {
	return &Error{
		Code:    apitypes.CodeRecipeInvalid,
		Message: fmt.Sprintf("A model has %d recipes at most. Delete one first.", apitypes.RecipesMax),
		Detail:  map[string]any{"field": "name"},
	}
}

// errRecipeNotFound is the error of a use or a delete of a recipe that the
// model does not have.
func errRecipeNotFound(modelID, name string) *Error {
	return &Error{
		Code:    apitypes.CodeRecipeNotFound,
		Message: "The model has no recipe with this name.",
		Detail:  map[string]any{"model": modelID, "recipe": name},
	}
}

// errSettingsOverLimits is the error of a save of launch settings over the
// limits of a start.
func errSettingsOverLimits(err error) *Error {
	return &Error{
		Code:    apitypes.CodeInvalidRequest,
		Message: "Spork cannot save these launch settings: " + err.Error() + ". Nothing was saved.",
		Detail:  map[string]any{"field": "options"},
		Err:     err,
	}
}
