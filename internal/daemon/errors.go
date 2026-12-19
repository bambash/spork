package daemon

import "fmt"

// The stable codes of the errors of Run. They reach the user, so they never
// change.
const (
	// CodeAlreadyRunning: another daemon holds the home. Detail holds
	// "control_addr" when the run file of that daemon names its address.
	CodeAlreadyRunning = "already_running"
	// CodePortInUse: another program holds a port that the daemon must bind.
	// Detail holds "port" and "setting".
	CodePortInUse = "port_in_use"
	// CodeInvalidConfig: the settings, with the port overrides, have
	// problems. Detail holds "problems", the list of their messages.
	CodeInvalidConfig = "invalid_config"
)

// Error is an error of Run that reaches the user. It has a stable code.
type Error struct {
	// Code is one of the Code constants.
	Code string
	// Message is for people: what happened and what to do.
	Message string
	// Detail holds the values that belong to the code. It can be nil.
	Detail map[string]any
	// Err is the cause, or nil.
	Err error
}

// Error returns the message.
func (e *Error) Error() string { return e.Message }

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// alreadyRunning is the error for a home that another daemon holds. addr is
// the control address of that daemon, or empty when it is not known.
func alreadyRunning(addr string) *Error {
	if addr == "" {
		return &Error{
			Code:    CodeAlreadyRunning,
			Message: "Another Spork daemon holds this home folder. It is starting or stopping. Try again in a moment.",
		}
	}
	return &Error{
		Code:    CodeAlreadyRunning,
		Message: fmt.Sprintf("Spork is already running for this home folder, at http://%s.", addr),
		Detail:  map[string]any{"control_addr": addr},
	}
}

// portInUse is the error for a port that another program holds.
func portInUse(port int, setting string, cause error) *Error {
	return &Error{
		Code: CodePortInUse,
		Message: fmt.Sprintf("Port %d is in use by another program, or Windows keeps it for itself. "+
			"Stop the program that holds it, or set %s to another port.", port, setting),
		Detail: map[string]any{"port": port, "setting": setting},
		Err:    cause,
	}
}
