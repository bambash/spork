# D104: A queued instance replaces the loaded model

Date: 2026-12-21

## Decision

A person replaces the loaded model through a queued instance on the start route. The fleet checks the request first, and then waits for the replies of the old model while the gateway holds it. The unload comes after the wait, and a cancel before it unloads nothing. Rejected: a swap route with its own object, and a wait without a hold.

## Why

The queued instance needs no new route, and the existing lists and events show it. A wait without a hold can last for ever, because new requests extend it.
