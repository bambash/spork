# D123: Query names that the gateway passes

Date: 2026-12-22

## Decision

The gateway passes a query name to an engine only when it is on a list. The list holds `beta`. Other names are dropped and not refused.

## Why

A client can put a key in the address, and an engine can log it. A refusal would break a client that adds a name of its own.
