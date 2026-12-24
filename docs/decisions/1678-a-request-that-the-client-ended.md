# D1678: A request that the client ended has a status of its own in the log

Date: 2026-12-24

## Decision

The request log of the control API gives a request the status 499 and the code
`client_closed` when its client left and the work ended for that reason. The level
is info. The answer on the wire does not change, and the API description does not
name the code.

## Why

An error line says that Spork failed. A client that gives up is not a failure of
Spork, and such lines hide the real ones.

## Rejected

- Status 200, as the gateway logs a caller that left before the reply. The control
  API has no byte count beside the status, so the line would read as a success.
- Another status in `writeFailure`. Every caller would need the request, and nobody
  reads the answer.
