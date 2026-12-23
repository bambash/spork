# D1573-4: The RAM of a load is the smaller of the RAM and the memory limit

Date: 2026-12-23

## Decision

Adds to D102. On Linux, Spork reads the memory limit of its own process and of each group above
it, up to the root of the cgroup tree (cgroup v2). The vitals give the smaller of the RAM of the
system and that limit, for the total and for the available RAM. The fit and the check of a load
on demand (D1508) use the vitals.

Clean file cache counts as free memory of a group. Shared memory does not. A limit of zero counts
as no limit. A limit at or above the RAM of the system is no limit. A group whose memory files
cannot be read has no known limit.

Spork only reads. It sets no limit and writes no systemd unit. On cgroup v1, Spork reads no limit
and uses the RAM of the system.

## Why

The engine is a child of Spork, so a limit on the unit that runs Spork holds for the engine too.
Under WSL2 on an RTX Spark, a unit with `MemoryMax` left Spork to count about 17 GiB of available
RAM, while the engine could use about 7 GiB. Basalt applies the same rule when it sizes its RAM, so
Spork and the engine read the same number.

## Rejected

- A limit as a new limit of the fit: it is the same RAM, and a person would read two rows for it.
- `memory.high`: the kernel slows a group above it and does not end it.
