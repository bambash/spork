# API reference

This page describes the gateway API, which programs use to reach a model, and lists the control API
of the workbench, which can change.

## The gateway API

The gateway serves the OpenAI API and the Anthropic API on one port, `127.0.0.1:7775` by default.
The routes, the authentication, the model name rule, and the error codes on this page stay the same
within the 0.x releases. The fields of a request and of a reply are those of the engine: the gateway
passes them through unchanged.

The one exception is the code `engine_error`, which the gateway adds to some engine failures that have
no code, and the message that goes with it. The **Errors** section says which ones.

### Routes

| Method | Path | API | Key scope |
|---|---|---|---|
| `POST` | `/v1/chat/completions` | OpenAI | `inference` |
| `POST` | `/v1/completions` | OpenAI | `inference` |
| `POST` | `/v1/responses` | OpenAI | `inference` |
| `POST` | `/v1/embeddings` | OpenAI | `inference` |
| `POST` | `/v1/messages` | Anthropic | `inference` |
| `POST` | `/v1/messages/count_tokens` | Anthropic | `inference` |
| `GET` | `/v1/models` | OpenAI | `inference+models` |
| `GET` | `/health` | Spork | No key |

The gateway answers every other path itself, with `not_found`, and sends it to no engine. A route
that the engine of the model lacks gets the answer of that engine. Basalt, for example, has no
embeddings route.

`/health` answers `{"status": "ok", "instances": <n>}`, where `<n>` is the number of loaded models.

### Authentication

- While no API key exists, a request from this machine needs no key.
- Once a key exists, every request needs one, except `/health`.
- While the gateway listens on a network address, every request needs a key, except `/health`.

Send the key as `Authorization: Bearer <key>` or as `x-api-key: <key>`. A key starts with
`spork_`.

A key of the scope `inference` reaches a loaded model. A key of the scope
`inference+models` also lists the models and starts a load on demand.

The gateway removes your key before it passes a request on, and adds the key of the engine.

### Request rules

- The body is a JSON object, at most 64 MiB. Send `Content-Type: application/json`.
- The gateway reads a body with `Transfer-Encoding: chunked` in steps of at most 64 KiB, and each
  step has 30 seconds. A step is one read of at most 64 KiB, and it can end before that when less has arrived. A step that takes longer gets
  `request_timeout`, even while bytes arrive.
- The request head has at most 100 header lines.
- The gateway passes only the query name `beta` to an engine. It drops every other name. It also
  drops a whole pair that holds a `;`, so `?beta=true;x=1` sends no query.
- A request from a web page is refused: the gateway answers no `OPTIONS` request and refuses a
  foreign `Origin`.
- The `Host` header must name an address that the gateway holds. On a network address, the gateway
  also holds each address in `network.addresses`. Use the IP address of the machine, not a host name.

### The model name rule

The `model` field at the top level of the body picks the model:

- A loaded model answers to its served name and to its model ID.
- The served name comes from the name of the model file or folder: lower case letters, digits, and
dots, with single dashes, at most 64 characters.
- You can give a model a short name. The gateway accepts it beside the served name and the model ID.
- A name that fits more than one model gets `model_ambiguous`. Send the model ID. A loaded model still
  answers to its served name, unless another listed model has that name as its short name.
- From version 0.7.0, add a colon and the name of a recipe to choose the launch settings:
  `coder:long`. The gateway tries the whole text as a model name first, and then splits it at the
  last colon.
- The first part of a split name resolves by the rules above, except that the served name of a
  loaded model does not count. Two models with one served name give `model_ambiguous` for
  `same:long`, even when one of them is loaded.
- A loaded model answers a name without a recipe, whatever its recipe. It answers a name with a
  recipe when it was loaded with that recipe.
- A name without a recipe takes the model as it is loaded. When the model is not loaded, Spork loads
  it with its saved settings.
- A request can reach a model when the model is loaded, when a load of it runs while load on demand
  is on, or when load on demand can load it. For such a model, a recipe that the model does not have
  gets 404 `recipe_not_found`. For any other model, a name with a recipe gets the same answer as the
  plain name.
- The gateway removes no provider prefix. Configure a proxy to send the name without its prefix.
- While a swap stops the loaded model, a request for it waits, and Spork loads the model again. You get
  503 `model_busy` with `Retry-After` instead in these cases:
  - Your key has the scope `inference`.
  - Load on demand does not load the model: it is off, or the engine of the model does not load on demand.
  - The name is a served name that two models share.
- The `model` field of a reply comes from the engine. It is normally the served name, also when you send
  a short name.
- A request without a `model` field goes to the one loaded model. With more than one loaded model,
  it gets `invalid_request`.
- A `model` value longer than 4,096 bytes in the request, with its quotes and escapes, matches no
  model.

`GET /v1/models` lists the loaded models and every model that loads on demand. Each entry has the
`id` to send, `object`, `created`, and `owned_by`.

The `id` of an entry is:

- The short name, when the owner set one and no other model has it.
- Else the served name, when no other model has it.
- Else the model ID.

The served name and the model ID still resolve.

A model whose architecture the engine does not know is left out while it is not loaded. It is listed again when it is loaded.

- An entry of a model in the model library also has `state` (`loaded` or `not_loaded`), `engine`,
  and `format`.
- A loaded model that the model library does not list has `state` set to `loaded`, and no `engine`
  or `format`. When Spork cannot read the model library, every loaded model gets such an entry.

When Spork knows them,
it adds `context_length`, `context_window`, `max_output_tokens`, `max_completion_tokens`,
`architecture`, `top_provider`, and the reasoning keys. A fact that Spork does not know is left out.

- `recipes` lists the names of the recipes of the model. It is absent when the model has none.
- `recipe` is the recipe that the model is loaded with. It is absent for a load without one.
- `known_failures` lists the codes of the failures that the catalog of Spork records for the model on the kind of GPU memory of this machine. It is absent when there is none. The code `long_prompt` means that the model answers short prompts and fails on a long one.

The context keys describe the model as it is loaded, or its saved settings. They do not describe
each recipe. A model that the list does not show gets no `recipes` and no `recipe` key.

### Load on demand

A request for a model that is not loaded, of an engine in `gateway.on_demand_engines`, loads the
model and waits. When another model is loaded, Spork swaps the models: it waits up to 30 seconds for
the requests in flight, unloads the loaded model, and loads the requested one. If a
reply still runs then, the request gets the error `model_busy`, and the loaded model stays.

A request with a recipe follows the same rules. The table shows what Spork does:

| Loaded now | Request | Result |
|---|---|---|
| `coder` with any settings | `coder` | The loaded model answers. |
| `coder` with the recipe `long` | `coder:long` | The loaded model answers. |
| `coder` with other settings | `coder:long` | Spork unloads `coder` and loads it with `long`. |
| Another model | `coder:long` | Spork swaps the models. |

The pin, the memory fit, and the wait for replies apply to each of these swaps. The fit check uses
the settings of the recipe.

A swap never unloads a pinned model.

Before the swap waits for replies, Spork checks the memory fit of the requested model with its launch
settings:

| Fit label | Result |
|---|---|
| **Will not fit** | The request gets `model_load_failed` with the class `model_wont_fit`. The loaded model stays, and it answers requests all the time. |
| Any other label, or no label | The swap goes on. |

When no model is loaded, Spork loads the requested model without this check.

Spork also checks the requested model for a known failure on the kind of GPU memory of this machine. When the catalog has one and another model is loaded, the request gets `model_load_failed` with the class `model_known_failure`, and the loaded model stays. When no model is loaded, Spork loads the requested model.

While the model loads:

- A request with `"stream": true` gets the status 200 at once, a comment line
  `: spork is loading the model` every 5 seconds, and then the reply.
- Another request waits up to 2 minutes, then gets `model_loading` with `Retry-After: 10`.
- A request that waits for a load, or for a replacement of the model, holds its body for the whole
  wait. The body counts against the 256 MiB of request bodies. A replacement can wait up to 30 minutes.

When the load fails:

- A stream has its status 200 already. Its last event holds the error with the code
  `model_load_failed`: a `data:` line in the OpenAI API, and an `event: error` in the Anthropic API.
  No `[DONE]` follows, so read the events of a stream, not its status alone, to find a failure.
- On `/v1/responses`, the stream ends with an `error` event and a `response.failed` event. See **Errors**.
- Another request gets the status 503 with the same error.
- Each request that waits for the same load gets the same error.
- If the load replaced a model, Spork loads that model again, and that model does not answer the request.

A client that goes away does not stop the load.

### Streaming

A stream passes through as the engine sends it, one whole event at a time. When a client closes
the connection, the gateway closes the connection to the engine, which stops the generation.

A chat request can hold `return_progress: true`, which Spork passes to the engine. An engine that
supports it sends `prompt_progress` chunks before the first token. Spork does not check support.

When Spork stops while a reply runs, it waits for the time of `spork stop --wait`, and then cuts the
reply. A cut stream ends with one last event that holds an error with the code `gateway_stopping`:
a `data:` line in the OpenAI API, and an `event: error` in the Anthropic API. On `/v1/responses`, it ends with an `error` event and a `response.failed` event, as **Errors** shows.

### Errors

The gateway writes its own errors in the shape of the API of the path. An error of the engine passes
through with its status, and its message passes through too, unless the gateway replaces it as
described below.

The gateway adds the code `engine_error` to an error of the engine that has no code, when all of
these hold: the reply has the status 500 or more, or it is an error event of a stream whose status
is not 400 to 499; the type is `server_error` or `api_error`; the message does not start with a
refusal of the request; and a 503 has no `Retry-After` header. The message is then the text of the
engine when that text is plain: at most 160 characters, with no slash, backslash, quote, backquote,
control character, or non-ASCII character. Otherwise the message says what happened, in the words
of Spork.

The gateway writes the whole error again when it adds the code. Its keys are sorted, and its spacing
changes. Every other reply passes unchanged.

An error of `/v1/responses` that has a code keeps it, and the gateway changes nothing in it. The OpenAI
API has a fixed list of codes for a failed response, and a client can refuse a code that is not in the
list. Basalt sends the code `server_error` there, and a failed stream ends with the event
`response.failed`.

An error with no code gets `engine_error`, as on the other routes.

Basalt sends the same code when it refuses a request after the stream has started. Read the message
before you send the request again.

A stream of `/v1/responses` ends with two events of the gateway in these cases:

- The engine answers with an error after a load on demand.
- The load on demand fails.
- Spork cannot reach the engine after the load.
- Spork stops before the reply ends.

There are two events because some clients act only on the first one, and others only on the second one.

The first event is `error`:

```json
{"type": "error", "sequence_number": 0, "code": "server_error", "message": "...", "param": null,
 "error": {"type": "server_error", "code": "server_error", "message": "...", "param": null}}
```

The second event is `response.failed`. Its `response` has no other fields:

```json
{"type": "response.failed", "sequence_number": 1,
 "response": {"object": "response", "status": "failed", "error": {"code": "server_error", "message": "..."}}}
```

| Field | Value |
|---|---|
| `sequence_number` | The numbers after the last event of the engine. They are `0` and `1` when the engine sent no event. |
| `code` of `error` | The code of the engine when it sent one. Otherwise `server_error` for a failure, and `null` for a refused request. |
| `code` of `response.failed` | `rate_limit_exceeded` or `invalid_prompt` when the engine sent that code. Otherwise `server_error`, also for a refused request. |

In both events, `server_error` takes the place of `engine_error` and of the codes in the table below. The log and the request log of Spork keep those codes.

On the other routes, a stream gets an error of the engine as its last event after a load on demand.

OpenAI paths:

```json
{"error": {"message": "...", "type": "invalid_request_error", "param": null, "code": "model_not_found"}}
```

`type` is `server_error` for a status of 500 or more, and `invalid_request_error` otherwise.

Anthropic paths:

```json
{"type": "error", "error": {"type": "not_found_error", "message": "...", "code": "model_not_found"}}
```

`type` follows the status: `authentication_error` (401), `permission_error` (403),
`not_found_error` (404), `request_too_large` (413), `overloaded_error` (503), `api_error` (other
5xx), and `invalid_request_error` otherwise.

| Code | Status | Meaning |
|---|---|---|
| `invalid_request` | 400 | The body is not a JSON object, the `model` field is not text, the body nests deeper than 128 levels, or more than one model is loaded and the body names none. |
| `invalid_api_key` | 401 | The request needs a valid key. |
| `key_scope` | 403 | The key may not list the models or start a load. |
| `forbidden_host` | 403 | The `Host` header names an address that the gateway does not hold. An address in `network.addresses` counts as held on a network address. |
| `forbidden_origin` | 403 | The request comes from a web page. |
| `not_found` | 404 | The gateway has no such route. |
| `model_not_found` | 404 | No loaded model has the name in the `model` field, and Spork does not load the model for this request. With load on demand off, this includes a loaded model that the request names with a recipe it was not loaded with. |
| `recipe_not_found` | 404 | The model is loaded, or a load of it runs, or load on demand can load it, and the model has no recipe with the name after the last colon. Nothing loads or stops, and there is no `Retry-After`. |
| `method_not_allowed` | 405 | The route takes another method. The `Allow` header names it. |
| `request_timeout` | 408 | The body arrived too slowly, or no byte arrived for 30 seconds. A body gets 30 seconds, plus 1 second for each 64 KiB that arrived. |
| `model_not_on_demand` | 409 | The model is not loaded with the recipe that the request names, and its engine does not load on demand. This includes a loaded model that the request names with another recipe, and a model whose load under way has another recipe. |
| `model_ambiguous` | 409 | More than one model has the name in the `model` field. The message lists up to five model IDs, unless the key has the scope `inference`. Send one of them. Nothing loads or stops, and there is no `Retry-After`. |
| `body_too_large` | 413 | The body is larger than 64 MiB. |
| `unsupported_media_type` | 415 | The body is not sent as `application/json`. |
| `headers_too_many` | 431 | The request has more than 100 header lines. |
| `keys_unreadable` | 500 | Spork could not read its key file. The daemon log has the details. |
| `upstream_unreachable` | 502 | Spork could not reach the engine. |
| `engine_error` | 500 or more, or an error event of a stream | The engine failed during the request, and the request was not refused. Send the request again once, after a short wait. If the engine stopped, the request waits for the model to load again. A 503 with `Retry-After` gets no code, because the engine is starting or paused. An error of `/v1/responses` has this code in the reply only when the engine sent none. See **Errors**. |
| `no_model_running` | 503 | No model is loaded. |
| `model_loading` | 503 | The model is still loading. |
| `model_busy` | 503 | A swap of the model is about to happen, another load has the place, or the loaded model still answers another request. |
| `model_load_failed` | 503 | The load on demand failed, a model conversion runs, the loaded model is pinned, the requested model does not fit, the requested model has a known failure, or Spork could not confirm that an earlier engine ended. The error adds `failure_class`, `failure_code`, and `failed_at` when Spork can name the failure. The class `model_pinned` means that the loaded model is pinned; it has no `failed_at`. The class `model_wont_fit` means that the requested model has the fit label **Will not fit**, so Spork did not unload the loaded model; it has no `failed_at`. The class `model_known_failure` means that the requested model has a known failure on the kind of GPU memory of this machine, so Spork did not unload the loaded model; it has no `failed_at`. The class `prep_running` means that a model conversion runs. The class `model_not_supported` means that the engine does not know the architecture of the model. The class `stop_unconfirmed` means that Spork could not confirm that an earlier engine ended; it has no `failed_at`. |
| `gateway_stopping` | 503 | Spork is stopping. |
| `gateway_busy` | 503 | The request bodies in flight leave no room within 256 MiB. A body larger than 1 MiB can use only 224 MiB of it. Send the request again after the time in `Retry-After`. |

`model_loading`, `model_busy`, `model_load_failed`, `gateway_stopping`, and `gateway_busy` carry `Retry-After: 10`.
`model_load_failed` has no `Retry-After` while Spork remembers the failure: it answers the same at
once until something changes, for at most 15 minutes. The class `out_of_memory` is the exception:
Spork remembers it for 5 minutes, and `Retry-After` holds the seconds that are left.

`model_load_failed` with the class `prep_running` carries `Retry-After: 60`. Spork does not know when
a conversion ends, and a conversion can run for an hour.

`model_load_failed` with the class `model_not_supported` carries no `Retry-After`. The engine does
not know the architecture of the model, so the same answer comes until the engine is updated.

`model_load_failed` with the class `model_pinned` carries no `Retry-After`. The same answer comes until
a person unpins or unloads the loaded model.

`model_load_failed` with the class `model_wont_fit` carries no `Retry-After`. The message gives the
reason and the next step. The same answer comes until a person changes the launch settings of the
requested model or unloads the loaded model.

`model_load_failed` with the class `model_known_failure` carries no `Retry-After`. The same answer comes until a person loads the requested model or unloads the loaded model.

`model_load_failed` with the class `stop_unconfirmed` carries no `Retry-After`. The same answer comes until
an unload of the earlier model works. The answer names no model.

## The control API

The workbench and the `spork` command use the control API. **It is not stable.** A route, a field,
or a code can change in any release. To script Spork, prefer the `spork` command and its `--json`
output.

The control API is on the control listener, `127.0.0.1:8765` by default, under `/api/v1`. It takes
and gives JSON.

An error has the shape
`{"error": {"code": "...", "message": "...", "detail": {}}}`, where `code` is the stable part.
Live data comes as server-sent events from `/api/v1/events`.

In network mode, another device reaches the control API over HTTPS only. Use `https://` with the
same address and port.

| Code | Status | Meaning |
|---|---|---|
| `https_required` | 403 | A plain HTTP request from another device. A page load is redirected to `https://`. Other requests get this error. Spork also answers it when the certificate is not ready. |
| `forbidden_host` | 403 | The `Host` header is not `127.0.0.1`, an IPv4 address of this machine that Spork names, or an address in `network.addresses`. A host name gets this error. |
| `local_session_required` | 403 | A second line behind `https_required`. A normal request does not get it. |
| `file_busy` | 503 | Another writer holds the config file. Send the request again. Only `PUT /api/v1/settings/control`, `PUT /api/v1/settings/updates`, and `PUT /api/v1/settings/chat` answer it. |
| `request_timeout` | 408 | The body did not arrive within 30 seconds. The answer closes the connection. The chat route has the limits of the gateway. |

Every route needs `Authorization: Bearer` with the admin token or the credential of a workbench session, except
where the table below says otherwise. The wire types are in
[`internal/api/apitypes`](../internal/api/apitypes) and in the generated
[`web/src/api/types.gen.ts`](../web/src/api/types.gen.ts). The routes are in
[`internal/api/routes.go`](../internal/api/routes.go).

The **Access** column says who can call a route:

- **None**: The route needs no credential.
- **Session**: The route takes the admin token or the credential of a workbench session.
- **Session, HTTPS**: The same as **Session**. The route checks a second time that a session of another device uses HTTPS.
- **Admin token**: The route takes the admin token only.

In network mode, another device needs HTTPS for every route. See [the control API](#the-control-api).

| Area | Method | Path | Access |
|---|---|---|---|
| Daemon | `POST` | `/api/v1/daemon/stop` | Session |
| Daemon | `GET` | `/api/v1/events` | Session |
| Daemon | `GET` | `/api/v1/meta` | Session |
| Daemon | `GET` | `/api/v1/ping` | None |
| Sign-in | `POST` | `/api/v1/auth/logout` | Session |
| Sign-in | `POST` | `/api/v1/auth/nonce` | Admin token |
| Sign-in | `DELETE` | `/api/v1/auth/password` | Session, HTTPS |
| Sign-in | `POST` | `/api/v1/auth/password` | None |
| Sign-in | `PUT` | `/api/v1/auth/password` | Session, HTTPS |
| Sign-in | `POST` | `/api/v1/auth/session` | None |
| Machine | `GET` | `/api/v1/machine` | Session |
| Machine | `GET` | `/api/v1/vitals` | Session |
| Machine | `GET` | `/api/v1/vitals/history` | Session |
| Models | `GET` | `/api/v1/models` | Session |
| Models | `GET` | `/api/v1/models/fit` | Session |
| Models | `DELETE` | `/api/v1/models/{id}/facts` | Session |
| Models | `GET` | `/api/v1/models/{id}/facts` | Session |
| Models | `PUT` | `/api/v1/models/{id}/facts` | Session |
| Models | `POST` | `/api/v1/models/{id}/fit` | Session |
| Models | `DELETE` | `/api/v1/models/{id}/recipes/{name}` | Session |
| Models | `PUT` | `/api/v1/models/{id}/recipes/{name}` | Session |
| Models | `DELETE` | `/api/v1/models/{id}/settings` | Session |
| Models | `GET` | `/api/v1/models/{id}/settings` | Session |
| Models | `PUT` | `/api/v1/models/{id}/settings` | Session |
| Models | `PUT` | `/api/v1/models/{id}/settings/proposal` | Session |
| Library | `GET` | `/api/v1/library/notes` | Session |
| Library | `GET` | `/api/v1/library/storage` | Session |
| Library | `POST` | `/api/v1/library/{id}/delete` | Session |
| Library | `POST` | `/api/v1/library/{id}/delete/preview` | Session |
| Model preparation | `GET` | `/api/v1/prep` | Session |
| Model preparation | `GET` | `/api/v1/prep/jobs` | Session |
| Model preparation | `POST` | `/api/v1/prep/jobs` | Session |
| Model preparation | `POST` | `/api/v1/prep/jobs/{id}/cancel` | Session |
| Model preparation | `POST` | `/api/v1/prep/plan` | Session |
| Engines | `GET` | `/api/v1/engines` | Session |
| Engines | `POST` | `/api/v1/engines/{engine}/default` | Session |
| Engines | `DELETE` | `/api/v1/engines/{engine}/installations/{id}` | Session, HTTPS |
| Engines | `POST` | `/api/v1/engines/{engine}/installations/{id}/check` | Session |
| Engines | `GET` | `/api/v1/engines/{engine}/installs` | Session |
| Engines | `POST` | `/api/v1/engines/{engine}/installs` | Session, HTTPS |
| Engines | `DELETE` | `/api/v1/engines/{engine}/installs/{job}` | Session, HTTPS |
| Engines | `GET` | `/api/v1/engines/{engine}/releases` | Session |
| Engines | `GET` | `/api/v1/engines/{engine}/repository` | Session |
| Engines | `PUT` | `/api/v1/engines/{engine}/repository` | Session, HTTPS |
| Fleet | `GET` | `/api/v1/fleet` | Session |
| Fleet | `POST` | `/api/v1/fleet/instances` | Session |
| Fleet | `DELETE` | `/api/v1/fleet/instances/{id}` | Session |
| Fleet | `GET` | `/api/v1/fleet/instances/{id}/log` | Session |
| Fleet | `GET` | `/api/v1/fleet/policy` | Session |
| Fleet | `PUT` | `/api/v1/fleet/policy` | Session |
| Chat | `POST` | `/api/v1/chat/completions` | Session |
| Chat | `DELETE` | `/api/v1/chats` | Session |
| Chat | `GET` | `/api/v1/chats` | Session |
| Chat | `POST` | `/api/v1/chats` | Session |
| Chat | `DELETE` | `/api/v1/chats/{id}` | Session |
| Chat | `GET` | `/api/v1/chats/{id}` | Session |
| Chat | `PUT` | `/api/v1/chats/{id}` | Session |
| Gateway | `GET` | `/api/v1/gateway/keys` | Session |
| Gateway | `POST` | `/api/v1/gateway/keys` | Session, HTTPS |
| Gateway | `DELETE` | `/api/v1/gateway/keys/{id}` | Session, HTTPS |
| Gateway | `GET` | `/api/v1/settings/gateway` | Session |
| Gateway | `PUT` | `/api/v1/settings/gateway` | Session, HTTPS |
| Settings | `GET` | `/api/v1/settings/chat` | Session |
| Settings | `PUT` | `/api/v1/settings/chat` | Session |
| Settings | `GET` | `/api/v1/settings/control` | Session |
| Settings | `PUT` | `/api/v1/settings/control` | Session, HTTPS |
| Settings | `GET` | `/api/v1/settings/engines` | Session |
| Settings | `PUT` | `/api/v1/settings/engines` | Session, HTTPS |
| Settings | `GET` | `/api/v1/settings/models` | Session |
| Settings | `PUT` | `/api/v1/settings/models` | Session |
| Settings | `GET` | `/api/v1/settings/updates` | Session |
| Settings | `PUT` | `/api/v1/settings/updates` | Session |
| Doctor | `GET` | `/api/v1/doctor` | Session |
| Doctor | `POST` | `/api/v1/doctor/fixes/{id}/apply` | Session, HTTPS |
| Doctor | `POST` | `/api/v1/doctor/fixes/{id}/preview` | Session, HTTPS |
| Doctor | `POST` | `/api/v1/doctor/fixes/{id}/undo` | Session, HTTPS |
| Usage | `POST` | `/api/v1/usage/clear` | Session |
| Usage | `GET` | `/api/v1/usage/history` | Session |
| Usage | `GET` | `/api/v1/usage/requests` | Session |
| Bench | `GET` | `/api/v1/bench` | Session |
| Bench | `POST` | `/api/v1/bench` | Session |
| Bench | `POST` | `/api/v1/bench/report` | Session |
| Bench | `GET` | `/api/v1/bench/{id}` | Session |
| Bench | `POST` | `/api/v1/bench/{id}/cancel` | Session |
| Hugging Face | `GET` | `/api/v1/hub/card` | Session |
| Hugging Face | `GET` | `/api/v1/hub/downloads` | Session |
| Hugging Face | `POST` | `/api/v1/hub/downloads` | Session |
| Hugging Face | `POST` | `/api/v1/hub/downloads/{id}/cancel` | Session |
| Hugging Face | `POST` | `/api/v1/hub/downloads/{id}/pause` | Session |
| Hugging Face | `POST` | `/api/v1/hub/downloads/{id}/resume` | Session |
| Hugging Face | `POST` | `/api/v1/hub/downloads/{id}/retry` | Session |
| Hugging Face | `GET` | `/api/v1/hub/repo` | Session |
| Hugging Face | `GET` | `/api/v1/hub/search` | Session |
| Catalog | `GET` | `/api/v1/catalog` | Session |
| Catalog | `GET` | `/api/v1/catalog/fit` | Session |
| Catalog | `GET` | `/api/v1/catalog/fit/{id}` | Session |
| Integrations | `GET` | `/api/v1/integrations` | Session |
| Integrations | `POST` | `/api/v1/integrations/{id}/apply` | Session, HTTPS |
| Integrations | `POST` | `/api/v1/integrations/{id}/preview` | Session, HTTPS |
| Integrations | `POST` | `/api/v1/integrations/{id}/test` | Session, HTTPS |
| Integrations | `POST` | `/api/v1/integrations/{id}/undo` | Session, HTTPS |
| Notifications | `DELETE` | `/api/v1/notifications` | Session |
| Notifications | `GET` | `/api/v1/notifications` | Session |
| Notifications | `POST` | `/api/v1/notifications/read` | Session |
| Notifications | `DELETE` | `/api/v1/notifications/{id}` | Session |
| Notifications | `POST` | `/api/v1/notifications/{id}/read` | Session |
| Setup | `GET` | `/api/v1/setup` | Session |
| Setup | `PUT` | `/api/v1/setup` | Session |

Notes on these routes:

- The one-time code is the secret of `POST /api/v1/auth/session`, and the password is the secret of
  `POST /api/v1/auth/password`.
- `POST /api/v1/chat/completions` gives its errors in the shape of the OpenAI API. Its body can have up to
  64 MiB, and the body of every other route up to 1 MiB.
- The conversation routes have [their own errors](#errors-of-the-conversation-routes).
- `/api/v1/setup` holds the choices of the first-run setup only.

A route of a service that this daemon does not have answers 503 with the code `not_available`.

Each model, except a file of an unknown type, states `served_name`, the name under which an engine serves it, and `alias`, the short name that the owner set.
Two models can have the same `served_name`.
`alias` is absent when the model has no short name, and a draft never has one.

The facts of a model (`/api/v1/models/{id}/facts`) hold two names for the request:

- `owner.alias` is the short name that the owner sets. A `PUT` without the field clears it, because
  a `PUT` replaces every owner fact. The name has these rules:
  - 1 to 64 lower case letters, digits, dots or dashes.
  - It starts and ends with a letter or a digit.
  - A draft takes no short name, and no other model can have the name.
- `request_name` is the name that a request sends for the model: the short name, else the served
  name, else the model ID. The answer of each route holds it.

From version 0.7.0, the recipes of a model (`/api/v1/models/{id}/recipes/{name}`) are named sets of
launch settings.
A recipe is saved with the settings of the model, and a clear of the saved settings keeps it. The
name has these rules:

- 1 to 32 lower case letters, digits, dots or dashes.
- It starts and ends with a letter or a digit.

A model has 16 recipes at most, and a recipe needs at least one launch setting. A `PUT` replaces
the recipe with that name, and a `DELETE` removes it. Both answer the settings of the model.

A start takes its settings from the first of these that is set:

1. The `options` of the request.
2. The recipe that the request names.
3. The saved settings of the model.
4. The proposed settings of the model.

A recipe is not merged with the saved settings or the proposed settings. A recipe that does not hold a setting of the proposal, such as the RAM cap `resident-budget-gib` on an RTX Spark, starts the model without it ([FN-39](field-notes.md)).

| Code | Status | Meaning |
|---|---|---|
| `recipe_invalid` | 400 | The name is not a recipe name, the recipe has no launch settings, or the model has 16 recipes already. The detail `field` is `name` or `options`. Nothing is saved. |
| `recipe_not_found` | 404 | The model has no recipe with this name. A `DELETE` of the recipe, or a start that names it in `recipe`, gets this code. The detail `recipe` names the recipe. Nothing is deleted, and a start neither starts nor stops a model. |

A change that needs the prep state, the engine records, the saved launch settings, the facts, the setup choices or the download list while Spork cannot read that file answers 503 with the code `state_unreadable`. `detail.file` names the file. Nothing changes.

While the prep state cannot be read, `GET /api/v1/prep`, `GET /api/v1/prep/jobs`, `POST /api/v1/prep/plan`, and `POST /api/v1/prep/jobs/{id}/cancel` answer the same way. They do not show an empty list.

`GET /api/v1/usage/history` answers the same way while Spork cannot read a day of the span.

`POST /api/v1/usage/clear` answers 503 with the code `usage_not_cleared` when a file of the history stays. `detail.files` names each file that stays. The request log is empty, and Spork deletes each day that it can.

The same code comes when Spork cannot list the folder of the history. `detail.files` is then an empty list. The request log is empty, and no day is deleted.

While the download list cannot be read, `GET` and `POST /api/v1/hub/downloads`, the actions on a download, and the preview and the delete of a model (`POST /api/v1/library/{id}/delete/preview` and `POST /api/v1/library/{id}/delete`) answer the same way.

A request with a session of another device, a sign-in with the password, and a sign-in with a login code of another device (`POST /api/v1/auth/session`) answer the same way while Spork cannot read the password file. No session ends.

A start of a model, and a load of a model on demand, answer the same way while Spork cannot read the saved launch settings of the model. The gateway sends a `Retry-After` with that answer. A read of the launch settings or of the facts of a model answers the same way while its file cannot be read.

`POST /api/v1/fleet/instances` takes `replace`, the ID of the loaded instance. Spork answers 202 with the state `queued`, waits until the replies end, unloads that model, and loads the new one.

`recipe` in the same body names a recipe of the model. Do not send it together with `options`. An unknown recipe answers 404 `recipe_not_found`, and nothing stops.

A plain `DELETE` on the new ID ends the load. After the unload has started, the unload still finishes, and no model is loaded.

`DELETE /api/v1/fleet/instances/{id}?while=queued` cancels a queued load only before Spork starts to unload the old model:

| State of the load | Answer | Result |
|---|---|---|
| `queued`, and `replaces.unload` is `not_started` | 202, with the state `stopping` | The load is canceled. This load unloads nothing. |
| `queued`, and `replaces.unload` is `started` or `done` | 200, with the state `queued` | Nothing is canceled. Spork loads the new model. |
| Any other state | The instance as it is: 202 for `stopping`, 200 for the others | Nothing changes. |

Any other value of `while`, a repeated parameter, and a query that cannot be read answer 400 `invalid_request` and stop nothing.

| Code | Status | Meaning |
|---|---|---|
| `busy` | 409 | Another instance has the place, or Spork could not confirm that an earlier engine ended. A replacement is refused with it when the named instance is not the loaded one. The detail `instance` is the ID of the instance. The detail `reason` is `stop_unconfirmed` when Spork could not confirm that an earlier engine ended. A queued replacement that fails later with this code has no detail. |
| `model_pinned` | 409 | The loaded model is pinned. A replacement needs `replace_pinned`. |
| `model_wont_fit` | 409 | The model does not fit with these launch settings. The message gives the reason and the next step. The detail `limit` names the binding limit, when there is one. |

A queued load that waits longer than 30 minutes fails with the failure code `replies_running`. Spork unloads nothing for it. The field `replaces.unload` says how far the unload of the replaced model is:

| Value | Meaning |
|---|---|
| `not_started` | This load did not unload the model. The model may have ended by itself, or a person unloaded it. |
| `started` | The unload runs. A cancel does not undo it. |
| `done` | Spork unloaded the model for this load. |

`started` also stays on a failed load whose unload was not confirmed.

An instance in the state `stopped` has a `failure` only with one of these codes:

| Code | Meaning |
|---|---|
| `daemon_restarted` | A new daemon found the engine of an earlier one and stopped it. |
| `ended_while_away` | The engine ended while no daemon ran, or a process that Spork left running has ended. |
| `left_running` | A new daemon found a process that it could not prove to be its engine, and left it running. The process can still hold memory. The message names its process ID. It does not block a load. |
| `stop_failed` | Spork could not confirm that the engine ended. No other model loads until a stop confirms it. |

An instance in the state `stopped` or `failed` has the field `stop_unconfirmed` while Spork cannot confirm that its engine ended. Spork then starts no model.

| Field | Meaning |
|---|---|
| `retrying` | A stop of the instance runs again now. |
| `message` | The cause, the processes that may still run, how to check them, and the next step. |

When no process that Spork recorded for the instance runs, `message` keeps the count of a group that still runs, and leaves out any other part of the cause that holds a number. The log of Spork has the whole cause.

`DELETE /api/v1/fleet/instances/{id}` tries the stop again and answers 200. The field is left out once a stop works. Spork ends only a process that it can prove is its own.

An instance has the field `engine_fault` after its engine failed inside a request. The state stays `ready`, because the next request starts the engine again. That request waits for the whole load.

| Field | Meaning |
|---|---|
| `phase` | `stopped`: the engine does not run, and the next request starts it. `starting`: the engine loads the model again. `serving`: the engine answers again. |
| `count` | The failures that Spork noticed since the load. |
| `last_at` | When Spork noticed the last failure. |
| `message` | The text of the engine. It is empty when the text could hold a path or a part of a request. |
| `advice` | The next step, from the second failure on. Otherwise null. |

After the instance ends, the phase stays `stopped`, and no request starts the engine.

Spork notices this for Basalt.

After a restart of the daemon, an instance can have the state `starting` with a `ready_at`. Spork then cannot read the key file of the running engine, and `detail` says so. The instance becomes `ready` when the file can be read.

### The description of the control API

[`internal/api/openapi.json`](../internal/api/openapi.json) describes every route of the control API in
OpenAPI 3.1, with the types, the permission and the error codes of each route. It is generated from the Go code,
and CI compares the table of the routes on this page with it.
The gateway API is not part of it.

### Fields of the workbench address

`GET` and `PUT /api/v1/settings/control` read and save the workbench address. A change takes effect
at the next start of Spork. A `PUT` without `addresses` keeps the saved list, and `addresses` is `[]`
when the list is empty.

| Field | Meaning |
|---|---|
| `addresses` | `network.addresses`: the other IPv4 addresses at which other devices reach this machine, such as the address of Windows in front of WSL2. Each is a private address, and there are at most 8. A `PUT` with a list that the rules refuse gets `400`, the code of the rule, such as `invalid_address`, and the detail `field` set to `addresses`. Nothing is saved. |

### Fields of the request log

`GET /api/v1/usage/requests` returns the last requests that reached a model. Spork keeps them in memory only.

| Field | Meaning |
|---|---|
| `status` | The status of the reply. A reply that broke off has `502`. A stream in which the engine failed has `500`, although the client got the status `200`. |
| `code` | The code of the gateway for a request that failed, such as `engine_error`. The field is empty for a request with no such code. The code `reply_aborted` means that the reply broke off. On `/v1/responses`, the reply can hold another code, such as `server_error`. |
| `key_name` | The name of the API key of the request. The field is empty for a request without a key. |
| `key_id` | The ID of that key. The field is empty for a request without a key. A revoked key keeps its ID here. The log never holds the value of a key. |

### Fields of the usage history

`GET /api/v1/usage/history` returns two lists for the span:

- `hours`: the totals of each model in each hour, over all API keys.
- `keys`: the totals of each API key over the whole span, over all models. The rows add up to the totals of `hours`.

A row of `keys` has the counts of a row of `hours`, and `key_id`:

| `key_id` | Meaning |
|---|---|
| An ID | The ID of the API key. A revoked key keeps its ID. |
| `""` | The requests without a key. |
| `null` | The requests that an earlier version saved. That version did not record the key. |

The fields below are in both lists. They count replies without token counts, and streamed replies with a speed. An hour that an older build wrote has `0` in each of them.

| Field | Meaning |
|---|---|
| `uncounted_requests` | The requests with a status below 400 and no usage object, except a token count request (`/v1/messages/count_tokens`). Their tokens are in no total. |
| `decode_requests` | The streamed replies that `decode_tokens` and `decode_seconds` cover. |
| `decode_tokens` | The output tokens after the first token of each of those replies. |
| `decode_seconds` | The time from the first token to the end of each of those replies. In hours from an earlier version, the time can include the reading of the prompt. |

The reply speed is `decode_tokens` divided by `decode_seconds`, over any set of hours. Divide the sums once. Do not average the speeds of the hours.

A reply whose first token is a tool call has no speed. It adds to neither `decode_tokens` nor `decode_seconds`.

### Fields of the machine profile

`GET /api/v1/machine` names the system and the kind of memory with these fields. `os` and `memory_kind` are always present. A reader treats any `memory_kind` other than `unified` and `discrete` as `unknown`.

| Field | Meaning |
|---|---|
| `os` | The system: `windows` or `linux`, or another name of the system. |
| `architecture` | The processor architecture of the system, such as `arm64` or `amd64`. It is missing when Spork cannot read it. |
| `memory_kind` | `unified`: the CPU and the GPU share one memory. `discrete`: the GPU has its own memory. `unknown`: Spork cannot tell. |
| `linux` | On Linux only: `distribution`, `version`, `kernel`, and `wsl2`. A text is empty when Spork cannot read it. `kernel` holds the version numbers only. |
| `devices_read_at` | Present only when `nvidia-smi` did not answer in time. The GPU and the other devices then come from an earlier read, and this is the time of that read. |

### Fields of the machine of a benchmark

The `machine` of a benchmark holds these fields. The first five are always present. A text is empty, and a size is `0`, when Spork could not read it.

A field that is missing was not recorded. A benchmark that an older version saved has none of the last five fields.

| Field | Meaning |
|---|---|
| `maker` | The company that made the machine. |
| `product` | The product name of the machine, as its firmware gives it. |
| `gpu` | The name of the GPU that Spork uses. |
| `driver_version` | The version of the NVIDIA driver. |
| `gpu_memory_share_bytes` | The memory of the GPU, in bytes. |
| `os` | The system: `windows` or `linux`, or another name of the system. |
| `arch` | The processor architecture of the system, such as `arm64` or `amd64`. |
| `wsl2` | `true` on Linux under WSL2, and `false` on another system. It is missing when Spork did not read the Linux kernel. |
| `ram_bytes` | The RAM that the system sees, in bytes. On an RTX Spark, it does not include the GPU share. Under WSL2, it is the RAM of WSL2. |
| `memory_kind` | `unified`: the CPU and the GPU share one memory. `discrete`: the GPU has its own memory. `unknown`: Spork cannot tell. |

### Errors of the device report route

`POST /api/v1/bench/report` takes `{"runs": [...]}`, a list of saved benchmark IDs. These are the errors of this route:

| Code | Status | Meaning |
|---|---|---|
| `invalid_json` | 400 | The body is not JSON, is empty, or has a field that the route does not know. |
| `bench_report_too_many` | 400 | The body names more than 10 benchmarks. A repeated ID counts once. |
| `bench_not_found` | 404 | An ID names no saved benchmark. |
| `bench_not_done` | 409 | An ID names a benchmark that did not finish. |
| `body_too_large` | 413 | The body is larger than 1 MiB. |
| `internal_error` | 500 | Spork could not read a saved benchmark. The daemon log has the details. |
| `not_available` | 503 | This daemon runs without the bench. |

The table does not list the sign-in refusal, which any route can give.

### Errors of the conversation routes

The conversation routes answer these codes. A route that changes a conversation changes nothing when it refuses.

| Code | Status | Meaning |
|---|---|---|
| `chat_not_found` | 404 | No conversation has this ID. Spork answers it for every ID that it did not make. |
| `chat_revision_stale` | 409 | The save names a revision that is not the current one. The detail `revision` holds the current one. |
| `chat_history_off` | 409 | `chat.keep_history` is off, so Spork saves no conversation. Reading and deleting still work. |
| `chat_store_full` | 409 | The store holds 500 conversations. Spork never deletes one by itself. The detail `limit` holds 500. |
| `chat_too_large` | 413 | The conversation is too large. The detail holds `limit_bytes` (983040) or `limit_messages` (1000). |
| `chat_title_too_long` | 400 | The title has more than 200 characters. The detail holds `field` and `limit`. |
| `invalid_request` | 400 | A field breaks a rule, such as an empty title or a reply without an end. The detail holds `field`, and `index` for a message. A setting is named by `settings.instructions`, `settings.temperature`, or `settings.max_tokens`. |
| `body_too_large` | 413 | The body is larger than 1 MiB. |

`settings` holds `instructions` (at most 20,000 characters), `temperature` (0 to 2, or null), and `max_tokens` (1 to 4194304, or null). A `PUT` without `settings` keeps the stored ones.
