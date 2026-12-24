# D1585: A stream that the engine failed in is recorded as failed

Date: 2026-12-24

## Decision

Adds to D1458 and D1516-2. When the gateway finds an engine failure by the rule of D1516-2 in a
stream that sent the status 200, the log and the usage record get the status 500 and the code
`engine_error`. The client still sees the status 200 and the error event.

The usage record holds the code of the gateway for each request that failed. The code is always
one of the codes of the gateway. The record holds no code and no text of the engine.

A refusal of the request inside a stream is no engine failure. Its record keeps the status 200
and has no code.

## Why

The status 200 made a failed stream look like a good reply in the request log, and the totals did
not count it as an error. D1458 already records the status of the failure for a stream that waited
for a load.

## Rejected

- The status 200 with the code beside it: the hourly totals count errors by the status, so they
  need a new saved field to count such a stream.
- The code `engine_error` only, with no other code of the gateway: the record of a reply that
  broke off, or of a failed load, would still not say why.
