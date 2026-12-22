# D116: Owner-only proof before a gateway key is written

Date: 2026-12-22

## Decision

Adds to D98. Spork writes a gateway key into a settings file only after it proved that a file in that folder can be owner only. Without the proof, Apply is refused before the key exists. No confirmation goes around it.

## Why

A key in a file that other accounts can read is no secret. A list of file systems gets old, and a new file shows what the volume does. `spork launch` needs no key in a file.
