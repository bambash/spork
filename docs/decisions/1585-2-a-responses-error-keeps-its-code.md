# D1585-2: An error of /v1/responses keeps the code of the engine

Date: 2026-12-24

## Decision

Adds to D1516-2 and D1585. The gateway changes no byte of a reply of `/v1/responses`, failed or
good. The error of the engine has a code already, so D1516-2 does not apply to it.

The gateway reads a failure on this route only for the log and the usage record. Each of these gets
the status 500 and the code `engine_error` (D1585) when its error has the code `server_error`, its
message does not start with a text that refuses the request, and it is one of these:

- A reply with a status of 500 or more, other than 503, and the type `server_error`.
- The event `response.failed` of a stream whose status is not 400 to 499.

A reply with the status 503 keeps its status and gets no code.

## Why

The OpenAI API has a closed list of codes for the error of a response. `server_error` is in it, and
`engine_error` is not. A client with strict types cannot read an event with another code. The code
`server_error` is stable, so a client has a value to test.

Basalt answers a busy GPU and a starting engine on this route with the same 503 as a failed engine,
and with no `Retry-After`. The record keeps the status 503 and claims no engine failure.

## Rejected

- The code `engine_error` in place of `server_error`: it can break a client with strict types.
- A further field with the code of Spork: the event holds the whole response so far, and the gateway
  would write all of it again for a field that no client library reads.
- The new code only for a reply that is no stream: one route would have two codes for one failure.
