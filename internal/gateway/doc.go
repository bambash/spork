// Package gateway is the data plane: the one port through which a client
// that speaks the OpenAI API or the Anthropic API reaches a loaded model.
//
// The gateway reads the "model" field of a request, picks the ready
// instance that serves that name, and passes the request on to the engine
// of that instance. It streams the reply back as it arrives.
//
// These rules hold for every request, and each has a test:
//
//   - The credentials of the caller never reach the engine, and the key of
//     the engine never reaches the caller, a log line or an error text.
//   - Only the paths of the engine contract are forwarded. The gateway
//     answers every other request itself.
//   - A header that belongs to one connection is not forwarded, in either
//     direction.
//   - No Access-Control header of an engine reaches the caller.
//   - A stream is passed on as it arrives, one whole event at a time. It
//     ends when either side ends, or when the stop of Spork cuts it: then
//     its last event is an error with the code gateway_stopping.
//   - A request body has a size limit and two time limits. The total time
//     grows with the bytes that arrive. The idle limit, DefaultBodyIdle, ends
//     a body that sends nothing. A chunked body is read in steps, and the idle
//     limit is then the time of one step. Both limits answer 408 with the code
//     request_timeout. A reply has no time limit, and it is never held whole.
//   - The gateway holds a body once, in chunks, and frees each chunk when the
//     gateway has sent it to the engine. All bodies together have at most
//     256 MiB. One eighth of that, 32 MiB, is a reserve for bodies of at most
//     1 MiB, so a larger body can use only 224 MiB. Over its limit, a request
//     gets 503 with the code gateway_busy. A request that waits for a load or a
//     replacement holds its body for the whole wait, and the wait counts
//     against the 256 MiB.
//   - No prompt and no reply is logged.
//
// Loopback is not private. The public handler checks the Host and Origin
// headers and the content type, because any page in the browser of the
// user can send a request to a loopback port. On loopback the gateway holds
// both 127.0.0.1 and [::1] with its port, so no other program can answer
// for the name localhost.
//
// With gateway.lan the gateway can bind an address that other machines
// reach: one address of the machine, or 0.0.0.0. On 0.0.0.0 it also holds
// [::1], and its Host check admits 127.0.0.1, [::1], localhost and each
// address of the machine at the time of the bind, with the port. It admits
// no host name.
//
// API keys guard the public listener. A key is "spork_" and 32 random bytes;
// the store keeps a salted SHA-256 of it, never the key. A request sends it
// as Authorization: Bearer or as x-api-key. While no key exists, a request
// on loopback needs none; once a key exists, every request but /health
// needs one. On an address that other machines reach every request but
// /health needs a key, also while none exists. A key of the scope inference
// reaches a loaded model; listing the models and loading one on demand
// need the scope inference+models. The internal handler needs no key.
//
// When Options.Targets is a *Demand, a request whose model field names a
// servable model that is not loaded loads it first, when the engine of the
// model is one of DemandOptions.OnDemandEngines. A request for a model of
// another engine that is not loaded gets 409 with the code
// model_not_on_demand at once, and nothing starts, stops or drains, unless
// a load of that model runs already: then it waits for it. The fleet has one
// place, so the load stops the model that runs, but only after the gateway
// requests for it have ended. A streaming request gets keep-alive comments
// while it waits; any other request waits for a set time and then gets 503
// with Retry-After. A client that goes away does not cancel the load. A
// load that fails gets 503 with the code model_load_failed and the failure
// class of the fleet. A stream has its status by then, so it gets that error
// as its last event. A load that a model conversion refuses gets the class
// prep_running and Retry-After of 60 seconds. A load that the pin of the loaded
// model refuses gets the class model_pinned and no Retry-After. One that the
// fit check refuses gets the class model_wont_fit and no Retry-After, and the
// loaded model stays. One that a known failure of the model refuses gets the
// class model_known_failure, by the same rules. While the fleet remembers that
// the last load of the model failed and nothing has changed, a request for it
// gets that answer at
// once, without Retry-After, and nothing is loaded or unloaded. A refusal of
// the class out_of_memory is the exception: it has a Retry-After with the
// seconds until the next try. A request for the loaded model, or with no model
// field, is routed as before.
//
// A name after the last colon, such as coder:long, names a recipe of the model
// before the colon. The whole text is tried as a model name first, and the
// first part of a split name resolves without the served name of a loaded
// instance. The loaded model answers a name without a recipe whatever its
// recipe, and a name with a recipe when it was loaded with that recipe. Another
// recipe of the loaded model is a swap, by the rules of a load on demand.
//
// A request can reach a model when the model is loaded, when a load of it runs
// while load on demand is on, or when load on demand can load it. For such a
// model, a recipe that it does not have gets 404 recipe_not_found. For any
// other model, a name with a recipe gets the answer of the plain name, and no
// load starts with the recipe. The gateway strips no provider prefix. The fleet
// remembers a failed load for the pair of model and recipe.
//
// The daemon stops the gateway in two steps. Demand.BeginStop makes every
// request for a model get 503 with the code gateway_stopping and
// Retry-After, ends each wait for a load with that answer, and starts no
// load; the model list and the health route still answer. The requests in
// flight go on until Demand.CutAll. Then a stream ends with an error event
// in the shape of its API after its last whole event, a reply of which no
// byte was sent gets 503, and any other reply loses its connection. A reply
// that the engine sent whole is never written into. Demand.Total counts the
// requests in flight, and DemandOptions.Changed hears each change of the
// count of an instance.
//
// The package starts no process and imports no service above it. The fleet
// is a Targets value, or a Fleet inside a Demand, that the daemon passes in.
package gateway
