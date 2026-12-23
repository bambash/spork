package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fleet"
)

// fleetFeature is the name of the fleet in Meta.Features.
const fleetFeature = "fleet"

// Fleet is what the API asks of the fleet. *fleet.Manager has these
// methods.
type Fleet interface {
	// Models returns the models that the daemon can serve.
	Models(ctx context.Context) ([]apitypes.Model, error)
	// ModelFolders returns the folders that a path setting of a launch
	// request may lie in, with their links resolved. A folder is listed for
	// a model that is one. The fleet decides at a start. The API uses the
	// same list for its early check. It is nil when the listing fails, so
	// every path setting is refused then.
	ModelFolders(ctx context.Context) []string
	// Settings returns the launch settings of the engine of a model, as the
	// copy of the engine on the machine offers them, with the saved
	// settings of the model and what a start with no settings sends now.
	// It starts nothing.
	Settings(ctx context.Context, modelID string) (fleet.ModelSettings, error)
	// List returns the instances, newest first.
	List() []apitypes.Instance
	// Start starts an engine for a model and returns the new instance in
	// the state starting. It does not wait for the load.
	Start(ctx context.Context, req fleet.StartRequest) (apitypes.Instance, error)
	// RequestStop starts the stop of an instance and returns at once. For
	// an instance that has ended it returns the instance as it is.
	RequestStop(id string) (apitypes.Instance, error)
	// CancelLoad stops a queued instance only while its unload of the replaced
	// model has not started. In any other state it changes nothing and returns
	// the instance as it is.
	CancelLoad(id string) (apitypes.Instance, error)
	// LogTail returns the last lines of the engine log of an instance, with
	// the engine key masked.
	LogTail(id string, lines int) ([]string, error)
	// Policy returns the rules by which the fleet unloads a model by
	// itself: the idle time and the pinned models.
	Policy() apitypes.FleetPolicy
	// SetPolicy checks, applies and saves the rules, and returns them as the
	// fleet keeps them. A value out of range is an error with the code
	// invalid_request and the field at fault as "field".
	SetPolicy(p apitypes.FleetPolicy) (apitypes.FleetPolicy, error)
}

// fleetStatus returns the status of the answer for an error of the fleet
// with the given code. It returns false for a code that is no code of the
// fleet routes.
func fleetStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeInvalidRequest, apitypes.CodeOptionValueInvalid, apitypes.CodeFactInvalid, apitypes.CodeRecipeInvalid:
		return http.StatusBadRequest, true
	case apitypes.CodeModelNotFound, apitypes.CodeInstanceNotFound, apitypes.CodeRecipeNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeBusy, apitypes.CodeModelPinned, apitypes.CodePrepJobRunning, apitypes.CodeModelIsDraft, apitypes.CodeModelNotSupported,
		apitypes.CodeModelWontFit:
		return http.StatusConflict, true
	case apitypes.CodeEngineUnknown, apitypes.CodeLaunchRefused:
		return http.StatusUnprocessableEntity, true
	case apitypes.CodeNoFreePort:
		return http.StatusServiceUnavailable, true
	}
	return 0, false
}

// writeFleetError answers for an error of the fleet. An error with a code
// of the fleet routes goes to the caller with its code, its message and its
// detail. Every other error is a failure of the daemon: the caller gets the
// given message, and the request log gets the cause.
func writeFleetError(w http.ResponseWriter, err error, failure string) {
	var coded *fleet.Error
	if errors.As(err, &coded) {
		if status, ok := fleetStatus(coded.Code); ok {
			WriteErrorDetail(w, status, coded.Code, coded.Message, coded.Detail)
			return
		}
	}
	writeFailure(w, err, failure)
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fleet
	if service == nil {
		writeNotAvailable(w, fleetFeature)
		return
	}
	models, err := service.Models(r.Context())
	if err != nil {
		writeFleetError(w, err, "Spork could not list the models.")
		return
	}
	if models == nil {
		models = []apitypes.Model{}
	}
	WriteJSON(w, http.StatusOK, apitypes.ModelsResponse{Models: models})
}

func (s *Server) handleFleet(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fleet
	if service == nil {
		writeNotAvailable(w, fleetFeature)
		return
	}
	instances := service.List()
	if instances == nil {
		instances = []apitypes.Instance{}
	}
	WriteJSON(w, http.StatusOK, apitypes.FleetResponse{Instances: instances})
}

// handleInstanceStart starts an engine for a model. The answer goes out when
// the engine process runs, with the instance in the state starting. The load
// goes on after it, and every change arrives as an event.
func (s *Server) handleInstanceStart(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fleet
	if service == nil {
		writeNotAvailable(w, fleetFeature)
		return
	}
	var in apitypes.StartInstanceRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	if in.Model == "" {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The body names no model. Put the ID of the model to start in the field \"model\".",
			map[string]any{"field": "model"})
		return
	}
	if in.ReplacePinned && in.Replace == "" {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The field \"replace_pinned\" needs the field \"replace\".",
			map[string]any{"field": "replace_pinned"})
		return
	}
	if !checkStartOptions(w, in.Options) {
		return
	}
	// A recipe and options name two sets of launch settings. The request
	// names one of them.
	if in.Recipe != "" && len(in.Options) > 0 {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The body names a recipe and launch settings. Send one of the two.",
			map[string]any{"field": "recipe"})
		return
	}
	// A value that does not fit its setting is answered here with 400 and
	// the key, before the fleet takes its one place for a start.
	if len(in.Options) > 0 {
		if !checkLaunchValues(r.Context(), w, service, in.Model, in.Options,
			"Spork could not start the engine.", "Nothing was started.") {
			return
		}
	}
	instance, err := service.Start(r.Context(), fleet.StartRequest{
		Model:             in.Model,
		Options:           in.Options,
		IgnoreUnsupported: in.IgnoreUnsupported,
		Replace:           in.Replace,
		ReplacePinned:     in.ReplacePinned,
		Recipe:            in.Recipe,
	})
	if err != nil {
		writeFleetError(w, err, "Spork could not start the engine.")
		return
	}
	// A replacement answers 202 with the queued instance: the load runs later.
	WriteJSON(w, http.StatusAccepted, instance)
}

// checkStartOptions answers 400 for launch settings over the limits of the
// API, before the fleet and the engine adapter see them. It reports whether
// the settings are within the limits.
func checkStartOptions(w http.ResponseWriter, options map[string]any) bool {
	if len(options) > apitypes.StartOptionsMax {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The body holds "+strconv.Itoa(len(options))+" launch settings, and a start takes "+
				strconv.Itoa(apitypes.StartOptionsMax)+" at most.",
			map[string]any{"field": "options"})
		return false
	}
	for key, value := range options {
		if text, ok := value.(string); ok && len(text) > apitypes.StartOptionTextMaxBytes {
			WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
				"The launch setting \""+key+"\" holds a text that is longer than "+
					strconv.Itoa(apitypes.StartOptionTextMaxBytes)+" bytes.",
				map[string]any{"field": "options", "key": key})
			return false
		}
	}
	return true
}

// handleInstanceStop starts the stop of an instance and does not wait for
// it: the answer is 202 with the instance in the state stopping, and the end
// arrives as an event. For an instance that has ended already, the answer is
// 200 with the instance as it is. With the parameter "while" set to "queued",
// the stop starts only for a queued load whose unload has not started. Any
// other state is left alone, and so is a queued load past its unload: the
// answer is 200 with that instance.
func (s *Server) handleInstanceStop(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fleet
	if service == nil {
		writeNotAvailable(w, fleetFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// A query that cannot be parsed is refused, so that it cannot turn into a
	// plain stop. url.Query would drop the pair and hide the error.
	query, perr := url.ParseQuery(r.URL.RawQuery)
	if perr != nil {
		WriteError(w, http.StatusBadRequest, apitypes.CodeInvalidRequest, "The query of the request cannot be read.")
		return
	}
	var instance apitypes.Instance
	var err error
	asked, given := query[apitypes.InstanceStopWhileParameter]
	if given {
		if len(asked) != 1 || asked[0] != string(apitypes.InstanceQueued) {
			WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
				"The parameter \"while\" must be \"queued\".",
				map[string]any{"parameter": apitypes.InstanceStopWhileParameter})
			return
		}
		instance, err = service.CancelLoad(id)
	} else {
		instance, err = service.RequestStop(id)
	}
	if err != nil {
		writeFleetError(w, err, "Spork could not stop the instance.")
		return
	}
	status := http.StatusOK
	if instance.State == apitypes.InstanceStopping {
		status = http.StatusAccepted
	}
	WriteJSON(w, status, instance)
}

// handleInstanceLog sends the last lines of the engine log of an instance.
func (s *Server) handleInstanceLog(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fleet
	if service == nil {
		writeNotAvailable(w, fleetFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	count := apitypes.InstanceLogDefaultLines
	if asked, given := r.URL.Query()[apitypes.InstanceLogLinesParameter]; given {
		n, err := strconv.Atoi(asked[0])
		if err != nil || n < 1 || n > apitypes.InstanceLogMaxLines {
			WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
				"The parameter \"lines\" must be a whole number from 1 to "+strconv.Itoa(apitypes.InstanceLogMaxLines)+".",
				map[string]any{"parameter": apitypes.InstanceLogLinesParameter})
			return
		}
		count = n
	}
	lines, err := service.LogTail(id, count)
	if err != nil {
		writeFleetError(w, err, "Spork could not read the log of the engine.")
		return
	}
	if lines == nil {
		lines = []string{}
	}
	WriteJSON(w, http.StatusOK, apitypes.InstanceLogResponse{Lines: lines})
}

// handleFleetPolicy sends the rules by which the fleet unloads a model by
// itself.
func (s *Server) handleFleetPolicy(w http.ResponseWriter, _ *http.Request) {
	service := s.services.Fleet
	if service == nil {
		writeNotAvailable(w, fleetFeature)
		return
	}
	WriteJSON(w, http.StatusOK, listedPolicy(service.Policy()))
}

// handleFleetPolicyPut replaces the rules. The answer is the policy as the
// fleet keeps it; the change also arrives as an event.
func (s *Server) handleFleetPolicyPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.Fleet
	if service == nil {
		writeNotAvailable(w, fleetFeature)
		return
	}
	var in apitypes.FleetPolicy
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.SetPolicy(in)
	if err != nil {
		writeFleetError(w, err, "Spork could not change the unload rules of the fleet.")
		return
	}
	WriteJSON(w, http.StatusOK, listedPolicy(out))
}

// listedPolicy gives the list of pinned models a value: a list is never
// null on the wire.
func listedPolicy(p apitypes.FleetPolicy) apitypes.FleetPolicy {
	if p.Pinned == nil {
		p.Pinned = []string{}
	}
	return p
}
