package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// benchOperations describes the routes of the benchmark: the start and the
// cancel of a run on the loaded model, the saved runs, and the device report.
var benchOperations = map[string]operation{
	"GET /api/v1/bench": {
		id: "benchList", summary: "List the benchmark that measures, and the saved runs.",
		note:    "The read changes nothing. The saved runs are the newest first.",
		needs:   []string{benchFeature},
		answers: map[int]any{http.StatusOK: apitypes.BenchListResponse{}},
	},
	"POST /api/v1/bench": {
		id: "benchStart", summary: "Start a benchmark of the loaded model.",
		note: "The benchmark runs on the model that is loaded, and loads no model. It sends requests to the " +
			"engine of that model for minutes, and saves the run. The answer comes at once, with the " +
			"run in the state running. A second run cannot start while one measures: that gets 409 bench_busy. " +
			"With no model loaded, the answer is 409 no_model_loaded, and nothing starts. " +
			"A saved run beyond the number in keep of the list is removed when a new run is saved: the " +
			"oldest run goes first.",
		needs:   []string{benchFeature},
		answers: map[int]any{http.StatusAccepted: apitypes.BenchRun{}},
		errors: map[int][]string{
			http.StatusConflict: {apitypes.CodeBenchBusy, apitypes.CodeNoModelLoaded},
		},
	},
	"GET /api/v1/bench/{id}": {
		id: "benchGet", summary: "Read one benchmark run.",
		note:    "The read changes nothing.",
		needs:   []string{benchFeature},
		answers: map[int]any{http.StatusOK: apitypes.BenchRun{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeBenchNotFound}},
	},
	"POST /api/v1/bench/{id}/cancel": {
		id: "benchCancel", summary: "Cancel the benchmark that measures.",
		note: "The answer comes once the run has ended, with the run in the state that it ended with. " +
			"A run that has ended gets 409 bench_not_running.",
		needs:   []string{benchFeature},
		answers: map[int]any{http.StatusOK: apitypes.BenchRun{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeBenchNotFound},
			http.StatusConflict: {apitypes.CodeBenchNotRunning},
		},
	},
	"POST /api/v1/bench/report": {
		id: "benchReport", summary: "Write a device report of saved benchmark runs.",
		note: "The report holds the saved runs that the request names, the profile of this machine, its engines " +
			"and the last report of the doctor. The report runs the doctor checks when no report is saved yet. " +
			"The report changes nothing, and Spork sends it nowhere: the answer holds the text and the address " +
			"of the form. A field that is left out, or an empty list of runs, makes a report of the machine alone.",
		needs:   []string{benchFeature},
		body:    apitypes.BenchReportRequest{},
		answers: map[int]any{http.StatusOK: apitypes.BenchReport{}},
		errors: map[int][]string{
			http.StatusBadRequest: {apitypes.CodeBenchReportTooMany},
			http.StatusNotFound:   {apitypes.CodeBenchNotFound},
			http.StatusConflict:   {apitypes.CodeBenchNotDone},
		},
	},
}
