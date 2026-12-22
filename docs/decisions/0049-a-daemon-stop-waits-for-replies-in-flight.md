# D49: A daemon stop waits for replies in flight

Date: 2026-12-19

## Decision

A stop of the daemon lets the gateway replies in flight end first, two minutes by default, and takes no new request meanwhile; then it cuts the rest, and a cut stream ends with an error event with the code `gateway_stopping` in the shape of its API. The daemon does the wait, so every caller of the stop route gets it. A signal waits for nothing.

## Why

A restart cut streamed replies with no completion marker, and a client could not tell a stop from a network fault. A wait in the daemon keeps the rule in one place, and a stop by the system must not hang for minutes.
