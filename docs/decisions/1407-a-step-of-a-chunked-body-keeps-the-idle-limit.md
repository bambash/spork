# D1407: A step of a chunked body keeps the idle limit

Date: 2026-12-22

## Decision

Adds to D121. A chunked body is read in steps of at most 64 KiB, and the idle limit of 30 seconds is the time of one step. For a reply that the stop of Spork cuts, and that cannot end with an error event, the control log keeps `reply_aborted` and the gateway log has `gateway_stopping`.

## Why

One step in 30 seconds is about 2.2 KiB per second, and a body needs an average of 64 KiB per second to stay within its total time. A smaller step costs every fast chunked body more reads. The control API sees only a broken connection, and the gateway log names the cause of the same request.

## Rejected

- A smaller step: every fast chunked body pays for more reads.
- A step that shrinks for a slow body: it adds a second rule for a body that is already far below the average rate of the total time.
- A way to pass the code of the gateway to the control log: the gateway log has the cause of the same request.
