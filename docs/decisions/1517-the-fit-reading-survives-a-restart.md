# D1517: The fit reading survives a restart of the daemon

Date: 2026-12-23

## Decision

Changes D75, D76 and D90. The state file of the fleet holds the machine reading that a start kept.
It holds numbers and the name of the memory rules only. A daemon that starts again uses the reading
while an instance of the file may still run, and drops it otherwise.

The verdict of one library model finds the copy of its engine when none is kept, as the catalog
routes do. The list of the library still searches for none.

## Why

A daemon that took over a loaded engine had no reading for the whole life of that engine, so no
model had a label. A reading taken while the model is loaded would hold the memory of that model.
The reading from before the load is the right one, and it does not change with a restart.

The search is for one engine. After a search finds a copy, the daemon keeps it. A list of every model still probes no engine.

## Rejected

- **A reading worked out from the samples of now, less the loaded model.** The memory of the loaded
  model is not known exactly, so the label would rest on a guess.
- **A search in the list of the library.** The list would then probe engines at request time (D76).
- **A start that waits for a sample.** A load would wait for the label of other models (D90).
