# D46: Managed Basalt installs

Date: 2026-12-19

## Decision

Spork installs Basalt into `engines\basalt\<version>`, adds the folder to `engines.dirs` and records the copy as managed. The Python environment is made after the copy is in that folder. The default can change while a model runs: it applies at the next start. `enginemgr` imports the Basalt adapter for its channel.

## Why

`engines.dirs` is already the one list that a start reads, so a managed copy needs no second path. A virtual environment holds absolute paths and does not survive a move. An update must not stop a running model, and the owner wants one click to update. The checks of a release are the adapter's knowledge, and `enginemgr` sits above the adapters in section 2.2. Supersedes the rule of 4.3 that the switch waits until no model runs.
