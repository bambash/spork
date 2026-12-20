package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/enginemgr"
)

// enginesFeature is the name of the engine list in Meta.Features.
const enginesFeature = "engines"

// Engines is what the API asks of the engine list. The daemon implements
// it.
type Engines interface {
	// Engines returns the engines that this daemon knows, in its order,
	// each with the copies that Spork knows. It probes a folder of the
	// engine folders that has no record of an engine yet, so it can take
	// some seconds. Its error is a failure of the daemon or the end of ctx.
	Engines(ctx context.Context) (apitypes.EnginesResponse, error)
}

// handleEngines answers with the engines and their copies. The route is a
// GET: a probe changes nothing of the copy, and the record that a first
// probe fills is the same for a second read. Every list of the answer is a
// list in JSON, never null.
func (s *Server) handleEngines(w http.ResponseWriter, r *http.Request) {
	service := s.services.Engines
	if service == nil {
		writeNotAvailable(w, enginesFeature)
		return
	}
	out, err := service.Engines(r.Context())
	if err != nil {
		writeFailure(w, err, "Spork could not list the engines.")
		return
	}
	for i := range out.Engines {
		if out.Engines[i].Installations == nil {
			out.Engines[i].Installations = []apitypes.EngineInstallation{}
		}
		for j := range out.Engines[i].Installations {
			if out.Engines[i].Installations[j].Problems == nil {
				out.Engines[i].Installations[j].Problems = []apitypes.EngineProblem{}
			}
		}
	}
	WriteJSON(w, http.StatusOK, out)
}

// engineCopiesFeature is the name of the engine copies in Meta.Features.
const engineCopiesFeature = "engine_copies"

// EngineCopies is what the API asks of the copies of the engines that Spork
// knows. The daemon implements it. A refusal is an *enginemgr.Error with a
// code of package apitypes. No route takes a path: a copy is named by its
// engine and its ID.
type EngineCopies interface {
	// SetDefault makes the copy the default copy of the engine: the next
	// start of a model of the engine tries it first. A copy that cannot run
	// is refused.
	SetDefault(ctx context.Context, engineID, id string) error
	// Check probes the copy again, records the result and returns it. It
	// ends within the time limit of a check.
	Check(ctx context.Context, engineID, id string) (apitypes.EngineInstallation, error)
	// Remove takes the copy out of Spork: its folder leaves engines.dirs,
	// with the record of every copy in it. It deletes nothing of an adopted
	// copy. It deletes the folder of a copy that Spork installed, and
	// refuses such a copy while it is the default. A copy that an instance
	// uses is refused.
	Remove(ctx context.Context, engineID, id string) error
}

// engineCopyStatus returns the status of the answer for a code of the
// routes of the engine copies, and false for any other code.
func engineCopyStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeEngineCopyNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeEngineCopyBroken, apitypes.CodeEngineCopyInUse, apitypes.CodeEngineCopyDefault:
		return http.StatusConflict, true
	}
	return 0, false
}

// writeEngineCopyError answers for an error of the engine copies. A refusal
// goes to the caller with its code and its message. Every other error is a
// failure of the daemon.
func writeEngineCopyError(w http.ResponseWriter, err error, failure string) {
	var coded *enginemgr.Error
	if errors.As(err, &coded) {
		if status, ok := engineCopyStatus(coded.Code); ok {
			WriteError(w, status, coded.Code, coded.Message)
			return
		}
	}
	writeFailure(w, err, failure)
}

// copyOf reads the engine and the copy ID from the address.
func copyOf(w http.ResponseWriter, r *http.Request) (engineID, id string, ok bool) {
	if engineID, ok = PathValue(w, r, "engine"); !ok {
		return "", "", false
	}
	if id, ok = PathValue(w, r, "id"); !ok {
		return "", "", false
	}
	return engineID, id, true
}

// handleEngineDefault makes a copy the default copy of its engine.
func (s *Server) handleEngineDefault(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineCopies
	if service == nil {
		writeNotAvailable(w, engineCopiesFeature)
		return
	}
	engineID, ok := PathValue(w, r, "engine")
	if !ok {
		return
	}
	var in apitypes.EngineDefaultRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	if err := service.SetDefault(r.Context(), engineID, in.ID); err != nil {
		writeEngineCopyError(w, err, "Spork could not change the default copy.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleEngineCheck probes one copy again. The answer comes when the probe
// ends, within the time limit of a check.
func (s *Server) handleEngineCheck(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineCopies
	if service == nil {
		writeNotAvailable(w, engineCopiesFeature)
		return
	}
	engineID, id, ok := copyOf(w, r)
	if !ok {
		return
	}
	out, err := service.Check(r.Context(), engineID, id)
	if err != nil {
		writeEngineCopyError(w, err, "Spork could not check the copy.")
		return
	}
	if out.Problems == nil {
		out.Problems = []apitypes.EngineProblem{}
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleEngineRemove takes one copy out of Spork. It deletes the folder of a
// copy that Spork installed, and no file of an adopted copy.
func (s *Server) handleEngineRemove(w http.ResponseWriter, r *http.Request) {
	service := s.services.EngineCopies
	if service == nil {
		writeNotAvailable(w, engineCopiesFeature)
		return
	}
	engineID, id, ok := copyOf(w, r)
	if !ok {
		return
	}
	// The remove of a copy that Spork installed deletes its folder, so it
	// needs a session of this machine. The remove of a copy that the owner
	// registered only forgets it.
	if !s.copyKnownAdopted(r, engineID, id) && !requireLocal(w, r, "remove a copy that Spork installed") {
		return
	}
	if err := service.Remove(r.Context(), engineID, id); err != nil {
		writeEngineCopyError(w, err, "Spork could not remove the copy.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// copyKnownAdopted reports whether the list of the engines names the copy as
// one that the owner registered. Any doubt, such as no list, a failed list or
// no such copy, returns false: the remove then needs a session of this
// machine.
func (s *Server) copyKnownAdopted(r *http.Request, engineID, id string) bool {
	if s.services.Engines == nil {
		return false
	}
	out, err := s.services.Engines.Engines(r.Context())
	if err != nil {
		return false
	}
	for _, e := range out.Engines {
		if e.ID != engineID {
			continue
		}
		for _, c := range e.Installations {
			if c.ID == id {
				return c.Adopted
			}
		}
	}
	return false
}
