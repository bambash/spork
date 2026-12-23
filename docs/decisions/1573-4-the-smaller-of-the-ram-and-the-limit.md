# D1573-4: The RAM of a load is the smaller of the RAM and the memory limit

Date: 2026-12-23

## Decision

Adds to D102. On Linux, Spork reads the memory limit of its own control group and of each parent of
that group (cgroup v2), up to the root. The vitals give the smaller of the RAM of the system and that
limit, for the total and for the available RAM. The fit and the check of a load on demand (D1508) use
the vitals.

Clean file cache counts as free memory of a group. Shared memory does not. A limit of zero counts as
no limit. A limit at or above the RAM of the system is no limit.

A group whose `memory.max` cannot be read has no limit. A group whose `memory.max` is a limit, but whose
`memory.current` or `memory.stat` cannot be read, still bounds the total RAM, and its available RAM is
the limit: the vitals give the smaller of the RAM that Linux reports and that limit. A file that does
not parse is an error, and Spork then knows no limit.

Spork only reads. It sets no limit and writes no systemd unit. On cgroup v1, Spork knows no limit and
uses the RAM of the system.

## Why

The engine is a child of Spork, so a limit on the unit that runs Spork holds for the engine too. In the
first trial of an RTX Spark under WSL2 (reported in #570), Linux reported 17,691 MiB available before the
first load. The unit that ran the daemon and the engine had a memory limit of 6,946 to 7,400 MiB. That
limit is the size of the unit, not a measured free number. Before this decision, Spork read only the
numbers of Linux, so it counted the larger number.

On cgroup v2, Basalt counts the available RAM by the same rule, so Spork and the engine read the same
number. On cgroup v1, Spork knows no limit, and Basalt reads its own v1 limit.

## Rejected

- A limit as a new limit of the fit: it is the same RAM, and a person would read two rows for it.
- `memory.high`: the kernel slows a group above it and does not end it.
