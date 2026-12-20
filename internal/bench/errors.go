package bench

import "github.com/bambash/spork/internal/api/apitypes"

// Error is an error of the bench that the caller can act on. The admin API
// passes its code and its message to the client.
type Error struct {
	// Code is one of the codes that package apitypes defines for the bench
	// routes.
	Code string
	// Message is for people.
	Message string
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

func errBusy() *Error {
	return &Error{Code: apitypes.CodeBenchBusy,
		Message: "A benchmark runs already. Wait until it ends, or cancel it, and start again."}
}

func errNoModel() *Error {
	return &Error{Code: apitypes.CodeNoModelLoaded,
		Message: "No model is loaded, so there is nothing to measure. A benchmark measures the loaded model and never loads one. Load a model, then start the benchmark."}
}

func errNotFound() *Error {
	return &Error{Code: apitypes.CodeBenchNotFound, Message: "No benchmark has this ID."}
}

func errNotRunning() *Error {
	return &Error{Code: apitypes.CodeBenchNotRunning, Message: "This benchmark has ended, so it cannot be cancelled."}
}

// runFailure ends a run with a code of BenchFailure.
type runFailure struct {
	code    string
	message string
}

func (f *runFailure) Error() string { return f.message }

func requestFailed(message string) *runFailure {
	return &runFailure{code: apitypes.BenchFailureRequest, message: message}
}
