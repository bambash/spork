# D25: Process ID and creation time identify a process

Date: 2026-12-19

## Decision

A process is known by its ID and its creation time together. The creation time is saved as text.

## Why

Windows reuses process IDs, so an ID alone can name a stranger. A creation time is larger than 2^53, so a reader that holds JSON numbers as floating point would change it.
