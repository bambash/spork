# D1435-2: The gateway does not retry an unconfirmed stop

Date: 2026-12-22

## Decision

Adds to D1435. While the end of an earlier engine is not confirmed, the gateway starts no load
on demand. A request for such a load gets 503 `model_load_failed` with the class
`stop_unconfirmed` and no `Retry-After`. A stream whose head has been sent gets the same error as
its last event. The model of that engine gets the same answer. The gateway does not try the stop
again.

## Why

Nothing changes until an unload works, so a wait or a retry by the gateway does not help the
client. The gateway signals no process, so it never asks for the stop again.

## Rejected

- The code `model_busy`. It says that another load has the place, and clients retry it.
- A new stop for each request. A client could make Spork signal processes many times.
