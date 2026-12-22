# D126: A load that a pin refuses has no Retry-After

Date: 2026-12-22

## Decision

Adds to D119. A load on demand that the pin of the loaded model refuses answers 503 `model_load_failed` with the class and the code `model_pinned`, and with no `Retry-After`. Rejected: 409 with a code of its own, and a longer `Retry-After`.

## Why

A retry fails until a person removes the pin or unloads the model. The code stays, because clients read it, and the class says what to do.
