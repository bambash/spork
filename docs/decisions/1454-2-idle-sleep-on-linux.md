# D1454-2: Spork offers idle sleep on Linux, and hides the other two Linux settings of Basalt

Date: 2026-12-22

## Decision

Adds to D34 and D1460. On Linux the settings form offers `idle-sleep` of Basalt as an advanced
setting that is off by default. On any other system the setting stays closed.

`model-cache-mib` and `shared-expert-arena` stay closed on every system.

## Why

`idle-sleep` frees the GPU memory of a model between requests, and the conversations stay. Spork
changes no system setting for it and asks for no administrator right. A driver that cannot do it
leaves the engine awake, so the setting is safe to offer. At this date, Spork has no measurement
of it, also not under WSL2.

`model-cache-mib` parks a model when Basalt changes from one model to another. Spork starts one
process for each model, so the setting does nothing. `shared-expert-arena` takes a path, and Spork
has no rule for a path in a recipe. Its help text asks for a file on `/dev/shm` that the engine maps.

## Rejected

- **All three settings on Linux.** A setting that does nothing misleads the person who turns it on.
- **Show the setting on every system with a note.** On Windows it can never work.
- **Turn idle sleep on by default.** Its use of RAM and its wake time are not measured.
