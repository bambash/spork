# D1585-2: An error of /v1/responses keeps its code

Date: 2026-12-24

## Decision

Adds to D1516-2 and D1585. The gateway changes no byte of an error of `/v1/responses` that has a
code. An error with no code gets the code `engine_error`, as D1516-2 says.

The gateway also reads a failure on this route for the log and the usage record. Each case below
gets the code `engine_error` there. A stream that sent the status 200 gets the status 500 in the
record (D1585). A whole reply keeps its own status. The cases are:

- A reply with a status of 500 or more, other than 503, and an error with the code `server_error`
  and the type `server_error` or `api_error`. A message that starts with a text that refuses the
  request is no failure.
- The event `response.failed` of a stream whose status is not 400 to 499, with the code
  `server_error`. A message that starts with a text that refuses the request is no failure.

A reply with the status 503 keeps its status. Its record gets no code when the error has the code
`server_error`, because that is how a busy GPU or a starting engine answers on this route. A 503
with no code gets the code `engine_error` as on the other routes, as D1516-2 says.

The limits of the record are these. After a load on demand, or when Spork stops during a reply, a
stream of this route can end with a `data:` event that holds the error, not with `response.failed`
(D1458). This decision does not change that. A `response.failed` event larger than 1 MiB passes
without being read, so its record keeps the status 200.

## Why

The OpenAI API has a closed list of codes for the error of a response. `server_error` is in it, and
`engine_error` is not. A client with strict types cannot read an event with another code, so the
gateway never replaces `server_error`. An error with no code has no value from the list to protect,
so it gets `engine_error` on this route as on the others.

Basalt answers a busy GPU and a starting engine on this route with a 503 that has the same code
`server_error` as a failed engine, and no `Retry-After`. The record keeps the status 503 and claims
no engine failure for it.

## Rejected

- The code `engine_error` in place of `server_error`: it can break a client with strict types.
- A further field with the code of Spork in a `response.failed` event: the event holds the whole
  response so far, and the gateway would write all of it again for a field that no client library
  reads.
- The new code only for a reply that is no stream: one route would have two codes for one failure.
- No coding on this route at all: an error with no code would stay without a code, and a failed
  stream would be recorded as 200.
