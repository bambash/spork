package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/prep"
)

// prepFeature is the name of the prep service in Meta.Features.
const prepFeature = "prep"

// Prep is what the API asks of the conversion jobs. *prep.Service implements
// it. A refusal is a *prep.Error with a code of package apitypes.
type Prep interface {
	// Overview returns the state of prep that the workbench shows.
	Overview(ctx context.Context) (apitypes.PrepOverview, error)
	// Plan returns what a start would do and what blocks it. It changes nothing.
	Plan(ctx context.Context, req apitypes.PrepRequest) (apitypes.PrepPlan, error)
	// Start starts a job and returns it as it starts.
	Start(ctx context.Context, req apitypes.PrepRequest) (apitypes.PrepJob, error)
	// Jobs returns the running job first, then the ended jobs, newest first.
	Jobs(ctx context.Context) (apitypes.PrepJobList, error)
	// Cancel ends a running job and returns it as it ended.
	Cancel(ctx context.Context, id string) (apitypes.PrepJob, error)
}

// prepStatus returns the status of the answer for a code of prep, and false
// for any other code. A code that is not listed here is a failure of the
// daemon.
func prepStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodePrepRecipeNotFound, apitypes.CodePrepSourceNotFound, apitypes.CodePrepJobNotFound:
		return http.StatusNotFound, true
	case apitypes.CodePrepRecipeNotForSource,
		apitypes.CodePrepJobRunning,
		apitypes.CodePrepJobEnded,
		apitypes.CodePrepModelLoaded,
		apitypes.CodePrepRAMLow,
		apitypes.CodePrepNoSpace,
		apitypes.CodePrepNoModelsFolder,
		apitypes.CodePrepOutputExists,
		apitypes.CodePrepNoEngine,
		apitypes.CodePrepConverterMissing,
		apitypes.CodePrepSourceUnreadable,
		apitypes.CodePrepNameReserved,
		apitypes.CodePrepNoHardLink,
		apitypes.CodePrepSourceNotNVFP4,
		apitypes.CodePrepSourceShapeUnsupported,
		apitypes.CodePrepSourceFileMissing,
		apitypes.CodePrepSourceDraftHeadUnused,
		apitypes.CodePrepSourceVisionMissing,
		apitypes.CodePrepSourceVisionUnsupported,
		apitypes.CodePrepSourcePreprocessorInvalid,
		apitypes.CodePrepSourceVisionTensor:
		return http.StatusConflict, true
	}
	return 0, false
}

// writePrepError answers for an error of prep. A refusal goes to the caller
// with its code, its message and its detail. Every other error is a failure
// of the daemon, and its text stays out of the answer.
func writePrepError(w http.ResponseWriter, err error, failure string) {
	var coded *prep.Error
	if errors.As(err, &coded) {
		if status, ok := prepStatus(coded.Code); ok {
			if coded.Detail != nil {
				WriteErrorDetail(w, status, coded.Code, coded.Message, coded.Detail)
			} else {
				WriteError(w, status, coded.Code, coded.Message)
			}
			return
		}
	}
	writeFailure(w, err, failure)
}

// normalPrepJob makes every list of a job a list in JSON, never null.
func normalPrepJob(j *apitypes.PrepJob) {
	if j.LogTail == nil {
		j.LogTail = []string{}
	}
	if j.Warnings == nil {
		j.Warnings = []string{}
	}
}

// normalPrepPlan makes every list and every detail of a plan a value in JSON,
// never null.
func normalPrepPlan(p *apitypes.PrepPlan) {
	if p.Command == nil {
		p.Command = []string{}
	}
	if p.Notices == nil {
		p.Notices = []string{}
	}
	if p.Blockers == nil {
		p.Blockers = []apitypes.PrepBlocker{}
	}
	for i := range p.Blockers {
		if p.Blockers[i].Detail == nil {
			p.Blockers[i].Detail = map[string]any{}
		}
	}
}

// normalPrepOverview makes every list of the overview a list in JSON, never
// null.
func normalPrepOverview(o *apitypes.PrepOverview) {
	if o.Recipes == nil {
		o.Recipes = []apitypes.PrepRecipe{}
	}
	for i := range o.Recipes {
		r := &o.Recipes[i]
		if r.Architectures == nil {
			r.Architectures = []string{}
		}
		if r.EngineVersions == nil {
			r.EngineVersions = []string{}
		}
		if r.FieldNotes == nil {
			r.FieldNotes = []string{}
		}
	}
	if o.Sources == nil {
		o.Sources = []apitypes.PrepSource{}
	}
	for i := range o.Sources {
		if o.Sources[i].Recipes == nil {
			o.Sources[i].Recipes = []string{}
		}
	}
	if o.Jobs == nil {
		o.Jobs = []apitypes.PrepJob{}
	}
	for i := range o.Jobs {
		normalPrepJob(&o.Jobs[i])
	}
}

// handlePrep answers with the state of prep: the engine copy, the recipes,
// the models, and the jobs. It changes nothing.
func (s *Server) handlePrep(w http.ResponseWriter, r *http.Request) {
	service := s.services.Prep
	if service == nil {
		writeNotAvailable(w, prepFeature)
		return
	}
	out, err := service.Overview(r.Context())
	if err != nil {
		writePrepError(w, err, "Spork could not read the conversions.")
		return
	}
	normalPrepOverview(&out)
	WriteJSON(w, http.StatusOK, out)
}

// handlePrepPlan answers with what a start of a conversion would do. It
// changes nothing, so it needs no more than a session.
func (s *Server) handlePrepPlan(w http.ResponseWriter, r *http.Request) {
	service := s.services.Prep
	if service == nil {
		writeNotAvailable(w, prepFeature)
		return
	}
	var in apitypes.PrepRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.Plan(r.Context(), in)
	if err != nil {
		writePrepError(w, err, "Spork could not plan the conversion.")
		return
	}
	normalPrepPlan(&out)
	WriteJSON(w, http.StatusOK, out)
}

// handlePrepJobs answers with the jobs of prep, the running one first.
func (s *Server) handlePrepJobs(w http.ResponseWriter, r *http.Request) {
	service := s.services.Prep
	if service == nil {
		writeNotAvailable(w, prepFeature)
		return
	}
	out, err := service.Jobs(r.Context())
	if err != nil {
		writePrepError(w, err, "Spork could not list the conversions.")
		return
	}
	if out.Jobs == nil {
		out.Jobs = []apitypes.PrepJob{}
	}
	for i := range out.Jobs {
		normalPrepJob(&out.Jobs[i])
	}
	WriteJSON(w, http.StatusOK, out)
}

// handlePrepStart starts a conversion. The request names a model and a recipe
// only: the converter, its files and its arguments come from Spork.
func (s *Server) handlePrepStart(w http.ResponseWriter, r *http.Request) {
	service := s.services.Prep
	if service == nil {
		writeNotAvailable(w, prepFeature)
		return
	}
	var in apitypes.PrepRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	job, err := service.Start(r.Context(), in)
	if err != nil {
		writePrepError(w, err, "Spork could not start the conversion.")
		return
	}
	normalPrepJob(&job)
	WriteJSON(w, http.StatusAccepted, job)
}

// handlePrepCancel cancels a running conversion and answers with the job as
// it ended.
func (s *Server) handlePrepCancel(w http.ResponseWriter, r *http.Request) {
	service := s.services.Prep
	if service == nil {
		writeNotAvailable(w, prepFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	job, err := service.Cancel(r.Context(), id)
	if err != nil {
		writePrepError(w, err, "Spork could not cancel the conversion.")
		return
	}
	normalPrepJob(&job)
	WriteJSON(w, http.StatusOK, job)
}
