# D75: The verdict uses recent vitals samples

Date: 2026-12-21

## Decision

The verdict uses the vitals samples of the last 60 seconds, and none from before the last instance ended: the least free RAM, free disk and commit limit, and the most commit charge. The GPU share and the Windows RAM come from the newest sample, which must be at most 10 seconds old. A start keeps that reading in memory when it takes the place. The kept reading is dropped when no instance may run, and it is never written to disk.

## Why

The label does not change while a person reads it, and the worst reading errs toward tight. A reading taken while a model is loaded would hold that model's memory.
