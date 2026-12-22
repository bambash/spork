# D1458: A failed load in a stream is an event

Date: 2026-12-22

## Decision

Adds to D42. A stream that waits for a load on demand gets the status 200 before the load has
an outcome. When the load fails, the last event of the stream holds the error, in the form of
the API of the path, and no end marker follows. The same holds for an error of the engine, or
of the connection to it, after the load. A request without a stream gets its status only when
the load has an outcome, or when its wait ends.

The log and the usage record hold the status of the failure, not the 200 that the stream sent.
A load that fails after its instance exists is recorded for the model that failed. A load that
ends before it has an instance is in the log only. Every request that waits for the load gets
the same error. The model that comes back never answers a request that named the other model.

## Why

A swap waits up to 30 seconds for replies, and a load can take minutes. A client that gets no
byte in that time gives up. The OpenAI and Anthropic APIs both send an error in a stream as an
event, so their clients report it. A client that reads the status alone cannot see the failure,
so the log and the usage record must show it.

## Rejected

- Send the head of a stream only after the load: clients with a header timeout give up.
- Hold the head for a few seconds: the status then depends on how fast the load fails.
- End the failed stream with `[DONE]`: that marks a whole reply.
