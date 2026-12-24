package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fleetOperations describes the routes that load, stop and watch the instances
// of the fleet and its unload policy, and the chat route that sends a message
// to a loaded model.
var fleetOperations = map[string]operation{
	"GET /api/v1/fleet": {
		id: "fleet", summary: "List the instances, newest first.",
		note:    "The list holds the instance that runs, and the last ones that ended.",
		needs:   []string{fleetFeature},
		answers: map[int]any{http.StatusOK: apitypes.FleetResponse{}},
	},
	"POST /api/v1/fleet/instances": {
		id: "instanceStart", summary: "Start an engine for a model.",
		note: "The answer comes when the engine process runs, with the instance in the state starting. " +
			"The load goes on after that, and each change arrives as an event. Without options, the start " +
			"uses the saved settings of the model. With replace and a loaded model, the answer has the state " +
			"queued: Spork waits for the replies of the loaded model to end, unloads it, and then loads this one. " +
			"With replace and no loaded model, replace changes nothing and the answer has the state starting. " +
			"A 409 answer names the code: busy when another instance starts, loads, serves or stops; " +
			"model_pinned when the loaded model is pinned and would have to stop; prep_job_running when a " +
			"preparation job runs; model_wont_fit when the model does not fit, so the loaded model stays. " +
			"A 422 answer names the code: engine_unknown when this Spork has no engine for the model, " +
			"and launch_refused when the engine refuses the launch.",
		needs:   []string{fleetFeature},
		body:    apitypes.StartInstanceRequest{},
		answers: map[int]any{http.StatusAccepted: apitypes.Instance{}},
		errors: map[int][]string{
			http.StatusBadRequest: {apitypes.CodeInvalidRequest, apitypes.CodeOptionValueInvalid},
			http.StatusNotFound:   {apitypes.CodeModelNotFound, apitypes.CodeRecipeNotFound},
			http.StatusConflict: {
				apitypes.CodeBusy, apitypes.CodeModelPinned, apitypes.CodePrepJobRunning,
				apitypes.CodeModelIsDraft, apitypes.CodeModelNotSupported, apitypes.CodeModelWontFit,
			},
			http.StatusUnprocessableEntity: {apitypes.CodeEngineUnknown, apitypes.CodeLaunchRefused},
			http.StatusServiceUnavailable:  {apitypes.CodeNoFreePort},
		},
	},
	"DELETE /api/v1/fleet/instances/{id}": {
		id: "instanceStop", summary: "Stop an instance, or cancel its load while it is queued.",
		note: "Without the query parameter, the call starts the stop and returns at once: the answer is 202 " +
			"while the instance stops, and 200 when it has ended. With \"while\" set to \"queued\", the call " +
			"stops a load only while it is still queued and its unload has not started. In any other state " +
			"it changes nothing and returns the instance as it is.",
		needs: []string{fleetFeature},
		query: []Parameter{
			{Name: "while", Description: "Set it to \"queued\" to cancel only a load that is still queued.", Type: "string"},
		},
		answers: map[int]any{http.StatusOK: apitypes.Instance{}, http.StatusAccepted: apitypes.Instance{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeInstanceNotFound}},
	},
	"GET /api/v1/fleet/instances/{id}/log": {
		id: "instanceLog", summary: "Read the last lines of the engine log of an instance.",
		note:  "The engine key is masked in the lines.",
		needs: []string{fleetFeature},
		query: []Parameter{
			{Name: "lines", Description: "A whole number from 1 to 2000. Without it, the answer has 200 lines.", Type: "integer"},
		},
		answers: map[int]any{http.StatusOK: apitypes.InstanceLogResponse{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeInstanceNotFound}},
	},
	"GET /api/v1/fleet/policy": {
		id: "fleetPolicy", summary: "Read when the fleet unloads a model by itself.",
		needs:   []string{fleetFeature},
		answers: map[int]any{http.StatusOK: apitypes.FleetPolicy{}},
	},
	"PUT /api/v1/fleet/policy": {
		id: "fleetPolicyPut", summary: "Save when the fleet unloads a model by itself.",
		note: "The request replaces the whole policy. A field that is left out turns idle unload off, " +
			"or empties the list of pinned models.",
		needs:   []string{fleetFeature},
		body:    apitypes.FleetPolicy{},
		answers: map[int]any{http.StatusOK: apitypes.FleetPolicy{}},
		errors:  map[int][]string{http.StatusBadRequest: {apitypes.CodeInvalidRequest}},
	},
	"POST /api/v1/chat/completions": {
		id: "chatCompletions", summary: "Send a chat completion through the gateway. It can load the model first.",
		note: "The request goes through the gateway, as a client of the gateway's API does. " +
			"Without a model field, the request goes to the one loaded model. With more than one model loaded it " +
			"gets 400 invalid_request, and with none loaded it gets 503 no_model_running. " +
			"A request that names a model which is not loaded loads it when load on demand is on, as it is by " +
			"default, and the model's engine is on the list of on-demand engines, which is basalt by default. " +
			"The loaded model stops first, once no request for it is in flight. A loaded model that is pinned " +
			"does not stop: the request gets 503 model_load_failed with failure_class model_pinned, which tells this " +
			"refusal from a failed load, and no Retry-After. The loaded model keeps running. " +
			"A model of another engine gets " +
			"409 model_not_on_demand, and nothing starts or stops. " +
			"A request without stream waits for a set time for the load, then gets 503 model_loading with " +
			"Retry-After. A load that fails gets 503 model_load_failed, with failure_class, failure_code and " +
			"failed_at. A 503 model_busy means that the loaded model is in use or is being swapped: send the request again. " +
			"A stream waits for the load and sends comment lines while it waits. " +
			"A stream that succeeds ends with the event \"[DONE]\". A stream whose load fails has status 200, " +
			"and its last event is an error in the shape of GatewayError, with no \"[DONE]\" after it. " +
			"Without stream, the answer is one JSON object. " +
			"The gateway passes every other field of the body to the engine. The body can be up to 64 MiB. " +
			"An error of the gateway or of an engine has the shape of the OpenAI API, with an error object that " +
			"holds a message, and not the error body of this API.",
		needs:         []string{"chat"},
		body:          apitypes.ChatRequest{},
		bodyByGateway: true,
		answers:       map[int]any{http.StatusOK: nil},
		stream:        &Stream{Event: apitypes.ChatChunk{}, AlsoJSON: true},
		gatewayErrors: true,
	},
}
