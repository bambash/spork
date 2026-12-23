# D1516: A failure inside a request stands beside the state ready

Date: 2026-12-23

## Decision

When the engine of a loaded model fails inside a request and its server goes on, the instance
keeps the state `ready` and gets the field `engine_fault`. The field says whether the engine is
stopped, starts again or serves again, how often it failed since the load, and what it said.

Spork does not start the engine again. It keeps sending requests to it. The next request
starts the engine.

Spork reads the engine log after each request, and asks the health route only after the log
shows a failure. A reported error counts only when the engine then stops. While the engine loads
the model again, Spork keeps asking, so the phase `serving` shows when the load ends, even with
no request in flight. A stopped engine is asked only for a request.

A daemon that takes the engine over replays the log. The count of the state file is the lower
bound of the count after the take-over, because a failure that ended through a health answer
has no line in the log.

Spork stores the text of the engine only when the text has no path separator, no quote, no
control or non-ASCII character, and at most 160 characters. Otherwise it stores no text.

A noticed failure changes no known failure of the catalog and does not name one. D1517-2 stays
as it is: a person records and removes an entry after a measurement.

## Why

- Basalt starts its engine again at the next request, and at no other time. A state that takes
  no requests would keep the engine down.
- The process that Spork watches does not end, so its end tells nothing.
- The server prints the same error line for errors that the engine survives.
- A part of a text with a path removed can still name a folder or mislead.

## Rejected

- The state `starting` or `failed` while the engine is stopped: the gateway refuses requests in both.
- A restart by Spork: the engine already does it, and two owners of a restart can collide.
- A question to the health route at a fixed interval: it costs work on an idle machine, and it
  gives no cause.
- A line in the catalog written by Spork: one failure does not prove its cause.
