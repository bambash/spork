# D72: Extra archives of an install

Date: 2026-12-21

## Decision

An install can carry extra archives of the same release. Each is checked by size and SHA-256 and unpacked beside the program. An engine can require files beside the program after the unpack; a miss is `runtime_library_missing`.

## Why

Upstream ships the CUDA runtime as a second archive (FN-50).
