package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// prepOperations describes the routes of the conversions: the state of prep,
// the plan of a conversion, its jobs, and the start and the cancel of a job.
var prepOperations = map[string]operation{
	"GET /api/v1/prep": {
		id: "prep", summary: "Read the state of the conversions.",
		note:    "The state holds the engine copy, the recipes, the models and the jobs. The route changes nothing.",
		needs:   []string{prepFeature},
		answers: map[int]any{http.StatusOK: apitypes.PrepOverview{}},
	},
	"POST /api/v1/prep/plan": {
		id: "prepPlan", summary: "Plan a conversion without starting it.",
		note: "The plan holds the command that a start would run, and every blocker that refuses a start. " +
			"The route changes nothing.",
		needs:   []string{prepFeature},
		body:    apitypes.PrepRequest{},
		answers: map[int]any{http.StatusOK: apitypes.PrepPlan{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodePrepRecipeNotFound, apitypes.CodePrepSourceNotFound},
		},
	},
	"GET /api/v1/prep/jobs": {
		id: "prepJobs", summary: "List the conversion jobs, the running one first.",
		needs:   []string{prepFeature},
		answers: map[int]any{http.StatusOK: apitypes.PrepJobList{}},
	},
	"POST /api/v1/prep/jobs": {
		id: "prepStart", summary: "Start a conversion of a model with a recipe.",
		note: "The request names a model and a recipe only. Spork takes the converter, its files and its " +
			"arguments from its own recipes. The answer comes when the job starts, in the state running. " +
			"When the converter of the engine version is not on disk, the job downloads it first, and then runs it. " +
			"The conversion runs for minutes and writes a pack into the models folder. " +
			"A start that a blocker refuses gets 409 with the code of the first blocker, and nothing starts. " +
			"The plan route lists every blocker.",
		needs:   []string{prepFeature},
		body:    apitypes.PrepRequest{},
		answers: map[int]any{http.StatusAccepted: apitypes.PrepJob{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodePrepRecipeNotFound, apitypes.CodePrepSourceNotFound},
			http.StatusConflict: {
				apitypes.CodePrepRecipeNotForSource, apitypes.CodePrepJobRunning, apitypes.CodePrepModelLoaded,
				apitypes.CodePrepRAMLow, apitypes.CodePrepNoSpace, apitypes.CodePrepNoModelsFolder,
				apitypes.CodePrepOutputExists, apitypes.CodePrepNoEngine, apitypes.CodePrepConverterMissing,
				apitypes.CodePrepSourceUnreadable, apitypes.CodePrepNameReserved, apitypes.CodePrepNoHardLink,
				apitypes.CodePrepSourceNotNVFP4, apitypes.CodePrepSourceShapeUnsupported,
				apitypes.CodePrepSourceFileMissing, apitypes.CodePrepSourceDraftHeadUnused,
				apitypes.CodePrepSourceVisionMissing, apitypes.CodePrepSourceVisionUnsupported,
				apitypes.CodePrepSourcePreprocessorInvalid, apitypes.CodePrepSourceVisionTensor,
			},
		},
	},
	"POST /api/v1/prep/jobs/{id}/cancel": {
		id: "prepCancel", summary: "Cancel the running conversion.",
		note:    "A cancel removes the work folder of the job, with the partial files of the conversion. The answer is the job as it ended.",
		needs:   []string{prepFeature},
		answers: map[int]any{http.StatusOK: apitypes.PrepJob{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodePrepJobNotFound},
			http.StatusConflict: {apitypes.CodePrepJobEnded},
		},
	},
}
