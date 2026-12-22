package daemon

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/store"
)

// The stable codes of the errors of Run. They reach the user, so they never
// change.
const (
	// CodeAlreadyRunning: another daemon holds the home. Detail holds
	// "control_addr" when the run file of that daemon names its address.
	CodeAlreadyRunning = "already_running"
	// CodePortInUse: another program holds a port that the daemon must bind.
	// Detail holds "port" and "setting", and "holders" when the system names
	// the programs that hold the port: a list of objects with "pid" and,
	// when it is known, "image".
	CodePortInUse = "port_in_use"
	// CodeInvalidConfig: the settings, with the port overrides, have
	// problems. Detail holds "problems", the list of their messages.
	CodeInvalidConfig = "invalid_config"
	// CodeStateUnreadable: the state file of the fleet, or the admin token
	// file, exists and cannot be read. Nothing was removed. Detail holds
	// "file", its name in the home. The code is the one that the API uses for
	// every file that cannot be read.
	CodeStateUnreadable = apitypes.CodeStateUnreadable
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

// stateUnreadable is the error for a state file of the fleet that cannot be
// read. The message names the file by its place in the home folder.
func stateUnreadable(cause error) *Error {
	file := filepath.Join("state", "fleet.json")
	return &Error{
		Code: CodeStateUnreadable,
		Message: fmt.Sprintf("Spork did not start, because it cannot read the file %s in its home folder. "+
			"The file names the loaded model. Another program may hold it, or your account may not have the right to read it. "+
			"Spork removed nothing, and a loaded model keeps running. Wait a minute and run 'spork start' again. "+
			"If this error comes back, close the program that holds the file, or check its access rights. Do not delete the file.", file),
		Detail: map[string]any{"file": file},
		Err:    cause,
	}
}

// adminTokenFile is the admin token file, by its place in the home folder.
var adminTokenFile = filepath.Join("run", "admin.token")

// startError returns the error of Run for the cause of a failed start. A
// token file that cannot be read gets the code of a state file that cannot be
// read. Every other error is returned as it is.
func startError(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return err
	}
	var unread *store.NotReadError
	if errors.As(err, &unread) && unread.File == adminTokenFile {
		return tokenUnreadable(err)
	}
	return err
}

// tokenUnreadable is the error for an admin token file that cannot be read.
// Spork writes no new token: a new token would end every session.
func tokenUnreadable(cause error) *Error {
	return &Error{
		Code: CodeStateUnreadable,
		Message: fmt.Sprintf("Spork did not start, because it cannot read the file %s in its home folder. "+
			"The file holds the admin token. Another program may hold it, or your account may not have the right to read it. "+
			"Spork did not change the file. Wait a minute and run 'spork start' again. "+
			"If this error comes back, close the program that holds the file, or check its access rights.", adminTokenFile),
		Detail: map[string]any{"file": adminTokenFile},
		Err:    cause,
	}
}

// portInUse is the error for a port that another program holds. When the
// cause holds a *gateway.PortHeld, the message and the detail name each
// holder by its image name and process ID, and by nothing else.
func portInUse(port int, setting string, cause error) *Error {
	detail := map[string]any{"port": port, "setting": setting}
	var held *gateway.PortHeld
	if !errors.As(cause, &held) || len(held.Holders) == 0 {
		return &Error{
			Code: CodePortInUse,
			Message: fmt.Sprintf("Port %d is in use by another program, or Windows keeps it for itself. "+
				"Stop the program that holds it, or set %s to another port.", port, setting),
			Detail: detail,
			Err:    cause,
		}
	}
	who, todo := gateway.HolderWords(held.Holders, setting)
	holders := make([]map[string]any, 0, len(held.Holders))
	for _, h := range held.Holders {
		entry := map[string]any{"pid": int(h.PID)}
		if h.Image != "" {
			entry["image"] = h.Image
		}
		holders = append(holders, entry)
	}
	detail["holders"] = holders
	return &Error{
		Code:    CodePortInUse,
		Message: fmt.Sprintf("Port %d %s %s. %s", port, gateway.HolderUse(held.Holders), who, todo),
		Detail:  detail,
		Err:     cause,
	}
}
