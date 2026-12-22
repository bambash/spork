# D101: An unknown architecture is refused before a start

Date: 2026-12-21

## Decision

Adds to D80. A start or a swap to a model whose architecture the engine copy does not know is refused with 409 `model_not_supported`, before the place is reserved. Spork reads the program files of the copy and runs nothing. It says that the copy cannot load the model only when a name that every release holds is found in the files, and the model's name is absent from all of them. Every other result is silent. `ignore_unsupported` skips the check at a start. A load on demand never skips it.

## Why

A table by version is wrong for a fork and for each release after the release of Spork. A wrong "cannot run" hides a model that works, so every doubt is silent.
