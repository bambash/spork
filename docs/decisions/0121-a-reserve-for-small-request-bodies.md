# D121: A reserve for small request bodies

Date: 2026-12-22

## Decision

Changes D111. One eighth of the budget, 32 MiB, is only for bodies of at most 1 MiB. A body from which no byte arrives for 30 seconds ends with 408. Rejected: a share for each key, and a second budget.

## Why

A few large bodies could fill the whole budget, so the reserve keeps a part that they cannot use. While no key exists, there is no key to count. A second budget raises the memory that the gateway can hold.
