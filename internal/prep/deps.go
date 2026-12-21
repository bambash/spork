package prep

import (
	"context"
	"log/slog"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

// Engine describes the Basalt copy that a job uses.
type Engine struct {
	// Version is the version of the copy. It is empty when there is no copy. Prep
	// accepts the version with or without a leading v.
	Version string
	// Root is the folder of the copy.
	Root string
	// Python is the absolute path of the Python of the copy's environment.
	Python string
	// Healthy is false when the copy is broken.
	Healthy bool
	// Default is true when the copy follows the default repository of the engine.
	Default bool
}

// Engines reports the Basalt copy that a job uses.
type Engines interface {
	// Basalt returns the default copy. It returns an Engine with an empty
	// Version when there is none.
	Basalt(ctx context.Context) (Engine, error)
}

// Converter is a converter script that is ready to run.
type Converter struct {
	// Script is the absolute path of tools/convert/convert.py.
	Script string
	// Version is the Basalt version that the converter belongs to.
	Version string
	// Commit is the commit that the converter was taken from.
	Commit string
}

// Converters says whether a converter for a Basalt version is ready.
type Converters interface {
	// State says whether a converter for the version is ready, needs a download,
	// or is not supported. It sends no request. It returns one of the
	// apitypes.PrepConverter values.
	State(version string, engine Engine) string
	// Ensure returns a ready converter. It downloads the converter first when
	// State said so. onBytes receives the download progress. A refusal is an
	// *Error.
	Ensure(ctx context.Context, version string, engine Engine, onBytes func(done, total int64)) (Converter, error)
}

// NoConverters reports every version as not supported. The daemon uses it until a
// converter source is wired.
type NoConverters struct{}

// State returns apitypes.PrepConverterNotSupported for every version.
func (NoConverters) State(string, Engine) string { return apitypes.PrepConverterNotSupported }

// Ensure always refuses with converter_missing.
func (NoConverters) Ensure(_ context.Context, version string, _ Engine, _ func(done, total int64)) (Converter, error) {
	return Converter{}, &Error{
		Code:    apitypes.PrepFailureConverterMissing,
		Message: "Spork has no converter for this version of Basalt.",
		Detail:  map[string]any{"version": version},
	}
}

// Procs starts, waits for and stops the converter processes.
// *proc.Manager satisfies it.
type Procs interface {
	Start(ctx context.Context, spec proc.Spec) (proc.Identity, error)
	Wait(ctx context.Context, id proc.Identity) (exitCode int, known bool, err error)
	Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error
	Alive(id proc.Identity) bool
}

// Fleet reports the engine instances that may run.
type Fleet interface {
	// Busy returns the number of instances that may run, plus one while a start
	// under way has no instance yet.
	Busy() int
}

// Memory reports the free RAM.
type Memory interface {
	// AvailableRAM returns the free RAM in bytes. The bool is false when the
	// value is not known.
	AvailableRAM() (int64, bool)
}

// Guard keeps the system awake while a job runs.
type Guard interface {
	// Hold keeps the system awake for the reason. The caller calls the returned
	// function to release it.
	Hold(reason string) (release func())
}

// NoGuard holds nothing. Its Hold returns a function that does nothing.
type NoGuard struct{}

// Hold returns a function that does nothing.
func (NoGuard) Hold(string) func() { return func() {} }

// logger returns l, or a logger that drops every message when l is nil.
func logger(l *slog.Logger) *slog.Logger {
	if l != nil {
		return l
	}
	return slog.New(slog.DiscardHandler)
}
