package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/doctor"
)

// doctorFeature is the name of the doctor in Meta.Features.
const doctorFeature = "doctor"

// Doctor is what the API asks of the doctor. *doctor.Doctor has these
// methods.
type Doctor interface {
	// Report returns the last report, and runs the checks when there is
	// none or when fresh is true.
	Report(ctx context.Context, fresh bool) (apitypes.DoctorReport, error)
	// Preview reads what a fix would change and returns a token for Apply.
	Preview(ctx context.Context, fixID string) (apitypes.DoctorFixPreview, error)
	// Apply applies a fix with the token of its last preview.
	Apply(ctx context.Context, fixID, token string) (apitypes.DoctorFixResult, error)
	// Undo puts back the value that the journal recorded for a fix.
	Undo(ctx context.Context, fixID string) (apitypes.DoctorFixResult, error)
}

// doctorStatus returns the status of the answer for a code of the doctor.
// It returns false for a code that is no code of the doctor routes.
func doctorStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeCheckNotFound, apitypes.CodeFixNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeFixTokenInvalid:
		return http.StatusBadRequest, true
	case apitypes.CodeFixNotApplied, apitypes.CodeFixRefused:
		return http.StatusConflict, true
	}
	return 0, false
}

// writeDoctorError answers for an error of the doctor. An error with a code
// of the doctor routes goes to the caller with its code and its message.
// Every other error is a failure of the daemon.
func writeDoctorError(w http.ResponseWriter, err error, failure string) {
	var coded *doctor.Error
	if errors.As(err, &coded) {
		if status, ok := doctorStatus(coded.Code); ok {
			WriteError(w, status, coded.Code, coded.Message)
			return
		}
	}
	writeFailure(w, err, failure)
}

// handleDoctor answers with the last report of the doctor. With the query
// fresh=true it runs the checks again first. The checks change nothing, so
// the route is a GET.
func (s *Server) handleDoctor(w http.ResponseWriter, r *http.Request) {
	service := s.services.Doctor
	if service == nil {
		writeNotAvailable(w, doctorFeature)
		return
	}
	fresh := false
	if value := r.URL.Query().Get("fresh"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
				"The parameter \"fresh\" takes true or false.", map[string]any{"parameter": "fresh"})
			return
		}
		fresh = parsed
	}
	report, err := service.Report(r.Context(), fresh)
	if err != nil {
		writeDoctorError(w, err, "Spork could not run the doctor.")
		return
	}
	WriteJSON(w, http.StatusOK, report)
}

// handleDoctorPreview previews a fix. It changes nothing on the machine. It
// is a POST because it makes a token.
func (s *Server) handleDoctorPreview(w http.ResponseWriter, r *http.Request) {
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// A fix of Doctor changes a setting of Windows, so it needs this machine.
	if !requireLocal(w, r, "preview a fix of Doctor") {
		return
	}
	service := s.services.Doctor
	if service == nil {
		writeNotAvailable(w, doctorFeature)
		return
	}
	preview, err := service.Preview(r.Context(), id)
	if err != nil {
		writeDoctorError(w, err, "Spork could not preview the fix.")
		return
	}
	WriteJSON(w, http.StatusOK, preview)
}

// handleDoctorApply applies a fix with the token of its last preview.
func (s *Server) handleDoctorApply(w http.ResponseWriter, r *http.Request) {
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// A fix of Doctor changes a setting of Windows, so it needs this machine.
	if !requireLocal(w, r, "change a setting of Windows") {
		return
	}
	service := s.services.Doctor
	if service == nil {
		writeNotAvailable(w, doctorFeature)
		return
	}
	var in apitypes.DoctorFixApplyRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	result, err := service.Apply(r.Context(), id, in.Token)
	if err != nil {
		writeDoctorError(w, err, "Spork could not apply the fix.")
		return
	}
	WriteJSON(w, http.StatusOK, result)
}

// handleDoctorUndo undoes an applied fix.
func (s *Server) handleDoctorUndo(w http.ResponseWriter, r *http.Request) {
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// Undo changes a setting of Windows again, so it needs this machine.
	if !requireLocal(w, r, "change a setting of Windows") {
		return
	}
	service := s.services.Doctor
	if service == nil {
		writeNotAvailable(w, doctorFeature)
		return
	}
	result, err := service.Undo(r.Context(), id)
	if err != nil {
		writeDoctorError(w, err, "Spork could not undo the fix.")
		return
	}
	WriteJSON(w, http.StatusOK, result)
}
