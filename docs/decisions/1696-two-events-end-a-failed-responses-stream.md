# D1696: Two events end a failed stream of /v1/responses

Date: 2026-12-24

## Decision

Changes D1458 and D1585-2 for one route. The limit of D1585-2 for a stream after a load on demand,
or when Spork stops during a reply, no longer holds.

On `/v1/responses`, the gateway ends a failed stream with the event `error` and then the event
`response.failed` of the Responses API. This covers an error of the engine after a load on
demand, a load that fails, an engine that cannot be reached after the load, and a stop of Spork
before the reply ends. Nothing follows the two events.

- The `error` event has the documented fields at its root: `type`, `sequence_number`, `code`,
  `message` and `param`. It repeats the error in an `error` object, which also holds the fields
  of a failed load.
- The response in `response.failed` holds `object`, `status` and `error` with a code and a
  message. It has no ID, no time, no model and no output, in every case.
- The numbers follow the last sequence number that the client got. They are 0 and 1 when it got
  none.
- In the `error` event, a code of the engine stays. Without one, a failure has the code
  `server_error`, and a refused request has the code `null`.
- In `response.failed`, the codes `rate_limit_exceeded` and `invalid_prompt` of the engine stay.
  Every other case has `server_error`, a refused request too.
- No code of the gateway is in either event, `engine_error` included.
- The log and the usage record do not change. The gateway does not read its own events as a
  failure of the engine.

An error that the engine writes into its own stream, and a reply with an error status and no
load on demand, follow D1585-2 as before. The other routes do not change.

## Why

A client of the Responses API reads events by their type. The old event had no type, so it was
none of the events of that API.

No single event reaches every client. An agent client that Spork sets up drops the `error` event
and reads `response.failed`. A client library raises for the `error` object, and raises nothing
for `response.failed`.

The gateway knows no response when the engine sent no event. It says what it knows, and it
invents no identity. A client that checks every field of a response has read the `error` event
by then.

The list of codes for a failed response has none for a refused request. Basalt sends
`server_error` for its own refusals in a stream, so a client of this route already gets that
code.

## Rejected

- The `error` event alone: an agent client that Spork sets up drops it, and reports a closed
  stream with no reason.
- `response.failed` alone: a client library yields it as an event and raises nothing, so a
  program can take a cut reply for a whole one.
- The `error` event with its root fields only: the same client library then raises nothing.
- An invented ID, time or model in the response: they would name a response that never existed.
- The ID of the engine's own response after a stop: the gateway would read and keep it for each
  stream, for one rare case.
- No `response.failed` for a refused request: the agent client would lose the reason.
- `invalid_prompt` for each refused request: the gateway does not know that the prompt is the
  cause.
- The codes of the gateway in the events: the list of the API for a failed response is closed.
