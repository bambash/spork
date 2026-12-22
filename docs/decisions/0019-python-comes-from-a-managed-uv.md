# D19: Python comes from a managed uv

Date: 2026-12-18

## Decision

Engines that need Python get it from a Spork-managed `uv`.

## Why

The system Python is not Spork's to change, and may be missing or x64.
