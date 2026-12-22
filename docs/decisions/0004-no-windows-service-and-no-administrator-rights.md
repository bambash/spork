# D4: No Windows service and no administrator rights

Date: 2026-12-18

## Decision

No Windows service and no administrator rights.

## Why

Engines need the user's session, folders and tokens. A per-user process is simpler to install, update and remove.
