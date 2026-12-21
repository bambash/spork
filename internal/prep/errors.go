package prep

// Error is an error that reaches a user. It has a stable code.
type Error struct {
	// Code is one of the apitypes.CodePrep values.
	Code string
	// Message is for people. It holds no path.
	Message string
	// Detail holds the detail of the code, or nil.
	Detail map[string]any
}

// Error returns the message.
func (e *Error) Error() string { return e.Message }
