# D88: Basalt on Linux and WSL2

Date: 2026-12-21

## Decision

Basalt supports Linux x86-64/WSL2 from source builds. The RTX Spark product target and the API schema stay unchanged.

## Why

Upstream publishes Linux x86-64 archives and WSL2 guidance (FN-49). Spork's adapter and installer were Windows-only. No release of Spork is built for Linux, and nothing is measured there yet.
