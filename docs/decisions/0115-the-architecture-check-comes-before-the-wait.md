# D115: The architecture check comes before the wait

Date: 2026-12-22

## Decision

Adds to D101. A load on demand finds its engine copy and checks the architecture before the gateway waits for the replies of the loaded model. Only the copy that the start takes can refuse the load; the copy that the model list assumes cannot. The start checks again.

## Why

A drain holds new requests back from the loaded model for up to 30 seconds, and a refusal after it disturbs replies for nothing. A search for a copy can take seconds, so the gateway reads the place again after it.
