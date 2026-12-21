package engine

import (
	"errors"
	"fmt"
	"strings"
)

// Code is the stable, machine-readable part of an error. The API passes it
// to clients, so a code never changes its meaning.
type Code string

// The codes of this package.
const (
	// CodeOptionKeyInvalid means that an option name is not a plain name.
	CodeOptionKeyInvalid Code = "option_key_invalid"
	// CodeOptionValueInvalid means that an option value is not a plain
	// scalar or does not fit the setting, or that a switch is set together
	// with the option that turns it off.
	CodeOptionValueInvalid Code = "option_value_invalid"
	// CodeOptionManaged means that the option is one that Spork sets itself.
	CodeOptionManaged Code = "option_managed"
	// CodeOptionRefused means that no recipe may set the option.
	CodeOptionRefused Code = "option_refused"
	// CodeOptionUnknown means that the build does not accept the option.
	CodeOptionUnknown Code = "option_unknown"
	// CodeOptionJSONInvalid means that a JSON option value is not one JSON
	// object of the allowed shape: it does not parse, it repeats a key, it
	// holds data after the object, or a value has the wrong type or range.
	CodeOptionJSONInvalid Code = "option_json_invalid"
	// CodeOptionJSONTooLarge means that a JSON option value is over one of
	// its limits: its bytes, its depth, its count of keys or items, or the
	// length of a text.
	CodeOptionJSONTooLarge Code = "option_json_too_large"
	// CodeOptionJSONKeyRefused means that a JSON option value holds a key
	// that its setting does not allow.
	CodeOptionJSONKeyRefused Code = "option_json_key_refused"
	// CodeOptionPathRefused means that a path option value is not a plain
	// absolute folder path, or is not a folder of a model.
	CodeOptionPathRefused Code = "option_path_refused"
	// CodeEnvInvalid means that an environment variable has a name or a
	// value that is not plain.
	CodeEnvInvalid Code = "env_invalid"
	// CodeEnvRefused means that no recipe may set the environment variable.
	CodeEnvRefused Code = "env_refused"
	// CodeRequestInvalid means that a launch request breaks a rule that
	// holds for every engine.
	CodeRequestInvalid Code = "launch_request_invalid"
	// CodePlanInvalid means that a launch plan breaks a rule that holds for
	// every engine. It points at a defect in an adapter, or at a caller that
	// starts from a masked copy of a plan.
	CodePlanInvalid Code = "launch_plan_invalid"
	// CodeFormatUnsupported means that the engine cannot serve the format of
	// the model.
	CodeFormatUnsupported Code = "model_format_unsupported"
	// CodeNotAnInstall means that a folder holds no copy of the engine.
	CodeNotAnInstall Code = "not_an_engine_install"
	// CodeEngineUnknown means that no adapter is registered for an engine
	// ID.
	CodeEngineUnknown Code = "engine_unknown"
	// CodeEngineReply means that a running engine gave an answer that the
	// adapter cannot read.
	CodeEngineReply Code = "engine_reply_invalid"
)

// Error is an error with a stable code. Key names the option, the variable
// or the field at fault, when there is one.
type Error struct {
	Code    Code
	Key     string
	Message string
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

// NewError returns an error with a stable code. Adapters use it for their
// own refusals, so that every refusal reaches the user in one shape.
func NewError(code Code, key, format string, args ...any) *Error {
	return &Error{Code: code, Key: key, Message: fmt.Sprintf(format, args...)}
}

// errorList is several coded errors found in one pass. The checks report
// every problem at once, so that a form can mark every field.
type errorList []*Error

func (l errorList) Error() string {
	parts := make([]string, len(l))
	for i, e := range l {
		parts[i] = e.Message
	}
	return strings.Join(parts, "; ")
}

// Unwrap lets errors.Is and errors.As reach each error of the list.
func (l errorList) Unwrap() []error {
	out := make([]error, len(l))
	for i, e := range l {
		out[i] = e
	}
	return out
}

// problems collects the errors of one check.
type problems struct {
	list errorList
}

// add records err. A list is flattened, so the result never nests. An error
// without a code keeps its text and gets the fallback code.
func (p *problems) add(fallback Code, err error) {
	if err == nil {
		return
	}
	var list errorList
	if errors.As(err, &list) {
		p.list = append(p.list, list...)
		return
	}
	var one *Error
	if errors.As(err, &one) {
		p.list = append(p.list, one)
		return
	}
	p.list = append(p.list, &Error{Code: fallback, Message: err.Error()})
}

// err returns nil, the one error, or the list.
func (p *problems) err() error {
	switch len(p.list) {
	case 0:
		return nil
	case 1:
		return p.list[0]
	default:
		return p.list
	}
}

// Errors returns every coded error in err, in the order the check found
// them. It returns nil when err holds none.
func Errors(err error) []*Error {
	var list errorList
	if errors.As(err, &list) {
		return list
	}
	var one *Error
	if errors.As(err, &one) {
		return []*Error{one}
	}
	return nil
}

// CodeOf returns the code of the first coded error in err, or an empty code.
func CodeOf(err error) Code {
	if all := Errors(err); len(all) > 0 {
		return all[0].Code
	}
	return ""
}

// HasCode reports whether err holds an error with the code.
func HasCode(err error, code Code) bool {
	for _, e := range Errors(err) {
		if e.Code == code {
			return true
		}
	}
	return false
}
