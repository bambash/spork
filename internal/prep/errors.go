package prep

// Error is an error that reaches a user. It has a stable code.
type Error struct {
	// Code is one of the apitypes.CodePrep values.
	Code string
	// Message is for people. It can hold the last error line of the converter.
	Message string
	// Detail holds the detail of the code, or nil.
	Detail map[string]any
}

// Error returns the message.
func (e *Error) Error() string { return e.Message }
