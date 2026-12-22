# D81: Each engine start has its own process group

Date: 2026-12-21

## Decision

Each engine start of the fleet runs in a group of its own: a named job object on Windows that allows no breakaway and does not end its processes when its last handle closes, and the process group of the first process on Linux. The state file keeps the group in the process identity, and a record without a group stops as before. A stop ends what is left of the group, also after the first process has ended by itself, and a new daemon does the same for an engine that ended while no daemon ran. Spork ends a member only with proof checked on the handle that ends it: the member is in the job and is not older than the first process, or, on Linux, the daemon still holds the uncollected entry of the leader. A stop never ends the whole job at once. A group that is not proven empty keeps the place taken: an asked stop reports `stop_failed`, and an engine that ended by itself keeps its code with the stop note. A group that no stop can reach any more (its name is gone, or a Linux group after a daemon restart) frees the place, and a restored instance says that Spork could not check for processes that the engine started. A start that cannot make or join a job runs without a group and logs a warning. A failed resume of the suspended first process ends it, and the start runs again without a group.

## Why

A worker process can keep GPU memory after its first process has ended, and two engines must never hold memory at once. A process without proof can belong to someone else. A place that no check can free would block every later load.
