# D111: One memory budget for request bodies

Date: 2026-12-22

## Decision

The gateway holds a request body once, as a list of chunks that one budget of 256 MiB charges for all requests together. The scan reads the `model` and `stream` fields from the chunks and copies no text longer than 4 KiB. A chunk goes back to the budget when the gateway has sent it to the engine, and the rest goes back when the request ends. A request that does not fit gets 503 with `gateway_busy` at once and does not wait.

## Why

A body that is read into one buffer and decoded again copies a prompt about three times. A limit for each request does not bound the memory of many requests. A wait for free budget holds connections, and requests can wait for each other.
