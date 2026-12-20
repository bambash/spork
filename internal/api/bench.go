package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/bench"
)

// benchFeature is the name of the bench in Meta.Features.
const benchFeature = "bench"

// Bench is what the API asks of the bench. *bench.Service has these
// methods.
type Bench interface {
	// Start begins a run on the loaded model and returns it in the state
	// running.
	Start(ctx context.Context) (apitypes.BenchRun, error)
	// List returns the run that measures, if any, and the saved runs,
	// newest first.
	List(ctx context.Context) (apitypes.BenchListResponse, error)
	// Get returns the run with the ID.
	Get(ctx context.Context, id string) (apitypes.BenchRun, error)
	// Cancel stops the run with the ID and returns it once it has ended.
	Cancel(ctx context.Context, id string) (apitypes.BenchRun, error)
}

// benchStatus returns the status of the answer for a code of the bench. It
// returns false for a code that is no code of the bench routes.
func benchStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeBenchBusy, apitypes.CodeNoModelLoaded, apitypes.CodeBenchNotRunning:
		return http.StatusConflict, true
	case apitypes.CodeBenchNotFound:
		return http.StatusNotFound, true
	}
	return 0, false
}

// writeBenchError answers for an error of the bench. An error with a code
// of the bench routes goes to the caller with its code and its message.
// Every other error is a failure of the daemon.
func writeBenchError(w http.ResponseWriter, err error, failure string) {
	var coded *bench.Error
	if errors.As(err, &coded) {
		if status, ok := benchStatus(coded.Code); ok {
			WriteError(w, status, coded.Code, coded.Message)
			return
		}
	}
	writeFailure(w, err, failure)
}

// handleBenchStart starts a run on the loaded model. The answer is 202 with
// the run in the state running: the run measures in the background.
func (s *Server) handleBenchStart(w http.ResponseWriter, r *http.Request) {
	service := s.services.Bench
	if service == nil {
		writeNotAvailable(w, benchFeature)
		return
	}
	run, err := service.Start(r.Context())
	if err != nil {
		writeBenchError(w, err, "Spork could not start the benchmark.")
		return
	}
	WriteJSON(w, http.StatusAccepted, run)
}

// handleBenchList answers with the run that measures and the saved runs.
func (s *Server) handleBenchList(w http.ResponseWriter, r *http.Request) {
	service := s.services.Bench
	if service == nil {
		writeNotAvailable(w, benchFeature)
		return
	}
	list, err := service.List(r.Context())
	if err != nil {
		writeBenchError(w, err, "Spork could not list the benchmarks.")
		return
	}
	WriteJSON(w, http.StatusOK, list)
}

// handleBenchGet answers with one run.
func (s *Server) handleBenchGet(w http.ResponseWriter, r *http.Request) {
	service := s.services.Bench
	if service == nil {
		writeNotAvailable(w, benchFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	run, err := service.Get(r.Context(), id)
	if err != nil {
		writeBenchError(w, err, "Spork could not read the benchmark.")
		return
	}
	WriteJSON(w, http.StatusOK, run)
}

// handleBenchCancel stops a run and answers with it once it has ended.
func (s *Server) handleBenchCancel(w http.ResponseWriter, r *http.Request) {
	service := s.services.Bench
	if service == nil {
		writeNotAvailable(w, benchFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	run, err := service.Cancel(r.Context(), id)
	if err != nil {
		writeBenchError(w, err, "Spork could not cancel the benchmark.")
		return
	}
	WriteJSON(w, http.StatusOK, run)
}
