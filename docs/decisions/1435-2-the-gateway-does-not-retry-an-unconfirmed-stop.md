# D1435-2: The gateway does not retry an unconfirmed stop

Date: 2026-12-22

## Decision

Adds to D1435. While the end of an earlier engine is not confirmed, the gateway refuses every
load on demand at once. The answer is 503 `model_load_failed` with the class
`stop_unconfirmed` and no `Retry-After`. The model of that engine gets the same answer. The
gateway does not try the stop again.

## Why

Nothing changes until an unload works, so a wait or an automatic retry does not help the
client. A stop signals processes, and a person decides when to try it again.

## Rejected

- The code `model_busy`. It says that another load has the place, and clients retry it.
- A new stop for each request. A client could make Spork signal processes many times.
